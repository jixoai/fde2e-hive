import { afterAll, beforeAll, describe, expect, it } from "vitest";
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
 * R3 定向复验遗留回归（F-R3-1 / F-R3-2）：
 * - 邀请码含控制字符（U+0000 等）曾落到 PG `22021 invalid byte sequence`，被核销异常分类
 *   误判成 503 E_UNAVAILABLE；现由输入侧 `safeText` 拦为 400 E_VALIDATION。
 * - `displayName` 含 U+0000 曾 500（PG 22021）；同口径拦为 400 E_VALIDATION。
 * 断言同时覆盖：不建号、不消耗邀请、不产生 invite.reject 审计（根本没进核销路径）。
 */

const PASSWORD = "{{SECRET_x3q8m1vt}}";

let t: TestApp;
let adminClient: TestClient;
let inviteId: string;
let inviteCode: string;

async function setMode(mode: "open" | "invite"): Promise<void> {
  await t.pool.query(`UPDATE settings SET value = $1::jsonb WHERE key = 'auth.registration_mode'`, [
    JSON.stringify(mode),
  ]);
}

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "ctrladmin");
  adminClient = new TestClient(t.app, { ip: "10.93.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
  const created = await adminClient.post("/api/admin/invites", { note: "控制字符回归", maxUses: 5 });
  expect(created.status).toBe(200);
  const invite = asRecord(asRecord(created.body).invite);
  inviteId = String(invite.id);
  inviteCode = String(invite.code);
});

afterAll(async () => {
  await t.close();
});

describe("F-R3-1/F-R3-2：文本参数控制字符 → 400 E_VALIDATION（不落 PG 22021）", () => {
  it("邀请码含 U+0000 / ESC / DEL → 400 E_VALIDATION，不建号、不消耗邀请、无 invite.reject", async () => {
    await setMode("invite");
    const badCodes = [
      `${inviteCode}\u0000`,
      `\u0000${inviteCode}`,
      `INV\u001bCODE`,
      `INV\u007fCODE`,
    ];
    let index = 0;
    for (const badCode of badCodes) {
      index += 1;
      const res = await new TestClient(t.app, { ip: `10.93.1.${index}` }).post(
        "/api/auth/register/invite",
        { inviteCode: badCode, username: `ctrlbad${index}`, password: PASSWORD },
      );
      expect(res.status).toBe(400);
      const body = asRecord(res.body);
      expect(body.code).toBe("E_VALIDATION");
      expect(String(body.message)).toContain("邀请码包含非法字符");
    }

    const users = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" WHERE username LIKE 'ctrlbad%'`,
    );
    expect(users.rows[0]?.n).toBe(0);
    const used = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [inviteId]);
    expect(used.rows[0]?.used_count).toBe(0);
    const rejects = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'invite.reject' AND ip::text LIKE '10.93.1.%'`,
    );
    expect(rejects.rows[0]?.n).toBe(0);
  });

  it("邀请注册 displayName 含 U+0000 → 400 E_VALIDATION，不建号、不消耗邀请", async () => {
    await setMode("invite");
    const res = await new TestClient(t.app, { ip: "10.93.2.1" }).post("/api/auth/register/invite", {
      inviteCode,
      username: "ctrldisplay1",
      password: PASSWORD,
      displayName: "Alice\u0000Evil",
    });
    expect(res.status).toBe(400);
    const body = asRecord(res.body);
    expect(body.code).toBe("E_VALIDATION");
    expect(String(body.message)).toContain("显示名包含非法字符");

    const users = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" WHERE username = 'ctrldisplay1'`,
    );
    expect(users.rows[0]?.n).toBe(0);
    const used = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [inviteId]);
    expect(used.rows[0]?.used_count).toBe(0);
  });

  it("开放注册 displayName 含 U+0000 → 400（不得 500）；合法中文/空格 displayName 不回归", async () => {
    await setMode("open");
    const client = new TestClient(t.app, { ip: "10.93.3.1" });
    const bad = await client.post("/api/auth/register/open", {
      username: "ctrlopen1",
      password: PASSWORD,
      displayName: "张三\u0000A",
    });
    expect(bad.status).toBe(400);
    expect(asRecord(bad.body).code).toBe("E_VALIDATION");
    const users = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" WHERE username = 'ctrlopen1'`,
    );
    expect(users.rows[0]?.n).toBe(0);

    // 防护不过宽：多字节/空格等正常文本照常放行
    const ok = await new TestClient(t.app, { ip: "10.93.3.2" }).post("/api/auth/register/open", {
      username: "ctrlopen2",
      password: PASSWORD,
      displayName: "张三 A",
    });
    expect(ok.status).toBe(200);
    expect(asRecord(asRecord(ok.body).account).displayName).toBe("张三 A");
  });
});
