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

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "inviteadmin");
  adminClient = new TestClient(t.app, { ip: "10.2.0.1" });
  const login = await loginAs(adminClient, admin.username, admin.password);
  expect(login.status).toBe(200);
  // 切到邀请模式（design §1.2：策略可变、管理员可改）
  const settings = await adminClient.put("/api/admin/settings/auth", { registrationMode: "invite" });
  expect(settings.status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

const PASSWORD = "{{SECRET_hi2h7zll}}";

async function createInvite(body: Record<string, unknown>): Promise<{ id: string; code: string }> {
  const res = await adminClient.post("/api/admin/invites", body);
  expect(res.status).toBe(200);
  const invite = asRecord(asRecord(res.body).invite);
  return { id: String(invite.id), code: String(invite.code) };
}

describe("T3.2 邀请注册", () => {
  it("有效码：建号 + used_count+1 + 核销记录 + grants 落能力集 + 审计", async () => {
    const invite = await createInvite({ note: "首批", maxUses: 2, grants: ["studio.pro", "ai.basic"] });
    const client = new TestClient(t.app, { ip: "10.2.1.1" });
    const res = await client.post("/api/auth/register/invite", {
      inviteCode: invite.code.toLowerCase(), // 输入容忍大小写
      username: "invited01",
      password: PASSWORD,
    });
    expect(res.status).toBe(200);
    const account = asRecord(asRecord(res.body).account);
    expect(account.createdVia).toBe("invite");
    expect(client.cookieNames().some((name) => name.includes("session_token"))).toBe(true);

    const inviteRow = await t.pool.query(
      `SELECT used_count, max_uses FROM invites WHERE id = $1`,
      [invite.id],
    );
    expect(inviteRow.rows[0]).toMatchObject({ used_count: 1, max_uses: 2 });

    const redemption = await t.pool.query(
      `SELECT count(*)::int AS n FROM invite_redemptions WHERE invite_id = $1 AND user_id = $2`,
      [invite.id, account.id],
    );
    expect(redemption.rows[0]?.n).toBe(1);

    const caps = await t.pool.query(
      `SELECT capability, source FROM account_capabilities WHERE user_id = $1 ORDER BY capability`,
      [account.id],
    );
    expect(caps.rows).toEqual([
      { capability: "ai.basic", source: "invite" },
      { capability: "studio.pro", source: "invite" },
    ]);

    const me = await client.get("/api/auth/me");
    const meCaps = (asRecord(me.body).capabilities ?? []) as Array<Record<string, unknown>>;
    expect(meCaps.map((cap) => cap.capability).sort()).toEqual(["ai.basic", "studio.pro"]);

    for (const type of ["invite.redeem", "register.invite"]) {
      const audit = await t.pool.query(
        `SELECT count(*)::int AS n FROM auth_events WHERE type = $1 AND user_id = $2`,
        [type, account.id],
      );
      expect(audit.rows[0]?.n).toBe(1);
    }
    // 邀请核销不占用预留审计：审计里绝不应出现明文邀请码
    const leak = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE meta::text LIKE $1`,
      [`%${invite.code}%`],
    );
    expect(leak.rows[0]?.n).toBe(0);
  });

  it("四态拒用（不存在/已吊销/已过期/用尽）→ 统一 400 E_INVITE_INVALID 文案", async () => {
    const messages: string[] = [];
    // 每次尝试用独立 IP，避免触发注册限流（5/h/IP）干扰四态断言
    const clientFor = (suffix: number) => new TestClient(t.app, { ip: `10.2.2.${suffix}` });
    const client = clientFor(1);

    const none = await client.post("/api/auth/register/invite", {
      inviteCode: "ZZZZ-ZZZZ-ZZZZ-ZZZZ",
      username: "invnone1",
      password: PASSWORD,
    });

    const revokeTarget = await createInvite({ note: "待吊销" });
    expect((await adminClient.post(`/api/admin/invites/${revokeTarget.id}/revoke`)).status).toBe(200);
    const revoked = await clientFor(2).post("/api/auth/register/invite", {
      inviteCode: revokeTarget.code,
      username: "invrevoke1",
      password: PASSWORD,
    });

    const expired = await createInvite({ note: "将过期" });
    await t.pool.query(`UPDATE invites SET expires_at = now() - interval '1 hour' WHERE id = $1`, [
      expired.id,
    ]);
    const expiredRes = await clientFor(3).post("/api/auth/register/invite", {
      inviteCode: expired.code,
      username: "invexpire1",
      password: PASSWORD,
    });

    const exhausted = await createInvite({ note: "单次" });
    const used = await clientFor(4).post("/api/auth/register/invite", {
      inviteCode: exhausted.code,
      username: "invused1",
      password: PASSWORD,
    });
    expect(used.status).toBe(200);
    const exhaustedRes = await clientFor(5).post("/api/auth/register/invite", {
      inviteCode: exhausted.code,
      username: "invused2",
      password: PASSWORD,
    });

    for (const res of [none, revoked, expiredRes, exhaustedRes]) {
      expect(res.status).toBe(400);
      const body = asRecord(res.body);
      expect(body.code).toBe("E_INVITE_INVALID");
      messages.push(String(body.message));
    }
    // 统一文案防枚举
    expect(new Set(messages).size).toBe(1);

    // 失败路径不得消耗邀请：四态中的三张码 used_count 均保持 0（exhausted 为 1）
    const rows = await t.pool.query(
      `SELECT id, used_count FROM invites WHERE id = ANY($1::uuid[])`,
      [[revokeTarget.id, expired.id]],
    );
    for (const row of rows.rows) expect(row.used_count).toBe(0);
    // 不存在/吊销等失败均不得产生核销记录
    const userCount = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" WHERE username IN ('invnone1','invrevoke1','invexpire1')`,
    );
    expect(userCount.rows[0]?.n).toBe(0);
  });

  it("并发双击同一码（maxUses=1）→ 只成功一次", async () => {
    const invite = await createInvite({ note: "并发" });
    const a = new TestClient(t.app, { ip: "10.2.1.3" });
    const b = new TestClient(t.app, { ip: "10.2.1.4" });
    const [first, second] = await Promise.all([
      a.post("/api/auth/register/invite", {
        inviteCode: invite.code,
        username: "raceuser1",
        password: PASSWORD,
      }),
      b.post("/api/auth/register/invite", {
        inviteCode: invite.code,
        username: "raceuser2",
        password: PASSWORD,
      }),
    ]);
    const statuses = [first.status, second.status].sort((x, y) => x - y);
    expect(statuses).toEqual([200, 400]);

    const inviteRow = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [invite.id]);
    expect(inviteRow.rows[0]?.used_count).toBe(1);
    const redemptions = await t.pool.query(
      `SELECT count(*)::int AS n FROM invite_redemptions WHERE invite_id = $1`,
      [invite.id],
    );
    expect(redemptions.rows[0]?.n).toBe(1);
    const accounts = await t.pool.query(
      `SELECT count(*)::int AS n FROM "user" WHERE username IN ('raceuser1','raceuser2')`,
    );
    expect(accounts.rows[0]?.n).toBe(1);
  });

  it("撞名走邀请注册 → 409，且邀请预占被回滚（used_count 不增）", async () => {
    const invite = await createInvite({ note: "撞名" });
    const client = new TestClient(t.app, { ip: "10.2.1.5" });
    const res = await client.post("/api/auth/register/invite", {
      inviteCode: invite.code,
      username: "invited01", // 已存在
      password: PASSWORD,
    });
    expect(res.status).toBe(409);
    expect(asRecord(res.body).code).toBe("E_USERNAME_TAKEN");
    const inviteRow = await t.pool.query(`SELECT used_count FROM invites WHERE id = $1`, [invite.id]);
    expect(inviteRow.rows[0]?.used_count).toBe(0);
  });
});
