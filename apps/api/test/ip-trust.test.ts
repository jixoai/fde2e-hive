import { afterAll, beforeAll, describe, expect, it } from "vitest";
import { sanitizeIp } from "../src/domain/audit.ts";
import {
  asRecord,
  createAdminAccount,
  createTestApp,
  loginAs,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

/**
 * 复核 F1/F2/F3 回归（对抗式交叉复核报告 §1）：
 * 复现手法取自报告探针 3/4（畸形 XFF `1.2.3.4.5` 超领 + 轮换 XFF 绕限流）。
 */

const PASSWORD = "{{SECRET_p4ya2rqp}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "trustadmin");
  adminClient = new TestClient(t.app, { ip: "10.9.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

describe("F1：畸形 XFF 不再能让核销失败（超领根治）", () => {
  it("sanitizeIp 只接受合法 IPv4/IPv6（形状像 IP 的畸形值落 null）", () => {
    expect(sanitizeIp("1.2.3.4.5")).toBeNull();
    expect(sanitizeIp("999.1.1.1")).toBeNull();
    expect(sanitizeIp("[::1]:80")).toBeNull();
    expect(sanitizeIp("not-an-ip")).toBeNull();
    expect(sanitizeIp("")).toBeNull();
    expect(sanitizeIp(null)).toBeNull();
    expect(sanitizeIp(" 10.0.0.1 ")).toBe("10.0.0.1");
    expect(sanitizeIp("2001:db8::1")).toBe("2001:db8::1");
  });

  it("单次码 + 畸形 XFF（1.2.3.4.5）：建号即核销，重复请求被拒（不再超领）", async () => {
    await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" });
    const created = await adminClient.post("/api/admin/invites", { note: "F1 回归", maxUses: 1 });
    expect(created.status).toBe(200);
    const invite = asRecord(asRecord(created.body).invite);
    const code = String(invite.code);

    // 复核手法：畸形 XFF 曾确定性让 `invite_redemptions.ip` 写入失败（22P02）→ 超领
    const badIpClient = new TestClient(t.app, { ip: "1.2.3.4.5" });
    const first = await badIpClient.post("/api/auth/register/invite", {
      inviteCode: code,
      username: "overred1",
      password: PASSWORD,
    });
    expect(first.status).toBe(200);
    const overredId = String(asRecord(asRecord(first.body).account).id);

    const inviteRow = await t.pool.query(
      `SELECT used_count, max_uses FROM invites WHERE id = $1`,
      [String(invite.id)],
    );
    expect(inviteRow.rows[0]).toMatchObject({ used_count: 1, max_uses: 1 });

    const redemption = await t.pool.query(
      `SELECT count(*)::int AS n FROM invite_redemptions WHERE invite_id = $1 AND user_id = $2`,
      [String(invite.id), overredId],
    );
    expect(redemption.rows[0]?.n).toBe(1);

    // 审计不丢行（F2）：畸形 IP 落 NULL，行为事实仍在
    for (const type of ["invite.redeem", "register.invite"]) {
      const audit = await t.pool.query(
        `SELECT ip FROM auth_events WHERE type = $1 AND user_id = $2`,
        [type, overredId],
      );
      expect(audit.rowCount).toBe(1);
      expect(audit.rows[0]?.ip).toBeNull();
    }

    // 第二笔必须被拒（该码已消耗），且不再建号
    const second = await badIpClient.post("/api/auth/register/invite", {
      inviteCode: code,
      username: "overred2",
      password: PASSWORD,
    });
    expect(second.status).toBe(400);
    expect(asRecord(second.body).code).toBe("E_INVITE_INVALID");
    const users = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" WHERE username IN ('overred1','overred2')`,
    );
    expect(users.rows[0]?.n).toBe(1);
    const inviteAfter = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [
      String(invite.id),
    ]);
    expect(inviteAfter.rows[0]?.used_count).toBe(1);
  });

  it("畸形 XFF 的登录失败仍落审计行（F2 复核手法：auditprobe 计数 1）", async () => {
    const client = new TestClient(t.app, { ip: "1.2.3.4.5" });
    const res = await client.post("/api/auth/login", {
      username: "auditprobe1",
      password: PASSWORD,
    });
    expect(res.status).toBe(401);
    const audit = await t.pool.query(
      `SELECT ip FROM auth_events WHERE type = 'login.fail' AND meta->>'username' = 'auditprobe1'`,
    );
    expect(audit.rowCount).toBe(1);
    expect(audit.rows[0]?.ip).toBeNull();
  });
});

describe("F3：轮换 XFF 不能绕过限流（trustProxy 收口）", () => {
  it("受信边缘姿态（trustProxy=true）：XFF 前缀轮换 62 连发 → 60 放行 + 2 × 429", async () => {
    const edgeIp = "10.11.12.13";
    const client = new TestClient(t.app);
    let ok = 0;
    let blocked = 0;
    for (let i = 0; i < 62; i += 1) {
      // 攻击者只能伪造前缀；受信反代追加的是最后一段
      const res = await client.get("/api/auth/username-available?username=probeuser", {
        ip: `${i}.${i}.${i}.${i}, ${edgeIp}`,
      });
      if (res.status === 200) ok += 1;
      else if (res.status === 429) blocked += 1;
      else throw new Error(`unexpected status ${res.status}`);
    }
    expect(ok).toBe(60);
    expect(blocked).toBe(2);
  });

  it("受信边缘姿态：登录 30 连发（每次换 XFF 前缀 + 换用户名）→ 10 × 401 + 20 × 429", async () => {
    const edgeIp = "10.11.12.14";
    const client = new TestClient(t.app);
    const statuses: number[] = [];
    for (let i = 0; i < 30; i += 1) {
      const res = await client.post(
        "/api/auth/login",
        { username: `rotuser${i}`, password: PASSWORD },
        { ip: `${200 + i}.1.1.1, ${edgeIp}` },
      );
      statuses.push(res.status);
    }
    expect(statuses.filter((status) => status === 401).length).toBe(10);
    expect(statuses.filter((status) => status === 429).length).toBe(20);
    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'login.rate_limited' AND meta->>'scope' = 'ip'`,
    );
    expect(Number(audit.rows[0]?.n)).toBeGreaterThanOrEqual(20);
  });
});

describe("F3：默认姿态（trustProxy=false）只信 socket，XFF 完全不可用", () => {
  let t2: TestApp;

  beforeAll(async () => {
    t2 = await createTestApp({ trustProxy: false });
    await resetTestDatabase(t2.pool);
  });

  afterAll(async () => {
    await t2.close();
  });

  it("轮换 XFF 62 连发（同一 socket）→ 60 放行 + 2 × 429", async () => {
    const socketIp = "10.13.13.13";
    const client = new TestClient(t2.app, {
      env: { incoming: { socket: { remoteAddress: socketIp } } },
    });
    let ok = 0;
    let blocked = 0;
    for (let i = 0; i < 62; i += 1) {
      const res = await client.get("/api/auth/username-available?username=probeuser", {
        ip: `${i}.${i}.${i}.${i}`,
      });
      if (res.status === 200) ok += 1;
      else if (res.status === 429) blocked += 1;
      else throw new Error(`unexpected status ${res.status}`);
    }
    expect(ok).toBe(60);
    expect(blocked).toBe(2);
  });
});
