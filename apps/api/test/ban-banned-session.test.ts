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
 * 复核 F4 回归：ban 无会话层兜底。
 * 实证手法（报告 §2 F4）：ban 后把旧会话行按原样插回 → `GET /api/auth/me` 曾 200（且 banned=true）。
 * 修复后：请求层一律拒 banned 会话（401），ban 与会话吊销单事务原子。
 */

const PASSWORD = "{{SECRET_h5k2vq9t}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "banadmin");
  adminClient = new TestClient(t.app, { ip: "10.21.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

async function createMember(username: string): Promise<{ id: string; password: string }> {
  const created = await adminClient.post("/api/admin/accounts", { username, password: PASSWORD });
  expect(created.status).toBe(200);
  return { id: String(asRecord(asRecord(created.body).account).id), password: PASSWORD };
}

describe("F4：ban 的会话层兜底与原子性", () => {
  it("ban 后旧会话 401（行被插回也不放行）、登录 403、审计留痕", async () => {
    const member = await createMember("banuser01");
    const client = new TestClient(t.app, { ip: "10.21.1.1" });
    expect((await loginAs(client, "banuser01", member.password)).status).toBe(200);
    expect((await client.get("/api/auth/me")).status).toBe(200);

    const before = await t.pool.query(
      `SELECT id, token, "expiresAt" FROM session WHERE "userId" = $1`,
      [member.id],
    );
    expect(before.rowCount).toBe(1);
    const oldSession = before.rows[0] as { id: string; token: string; expiresAt: Date };

    const banned = await adminClient.post(`/api/admin/accounts/${member.id}/ban`, { reason: "违规" });
    expect(banned.status).toBe(200);

    // 单事务原子：ban 提交即会话已吊销
    const after = await t.pool.query(`SELECT count(*)::int AS n FROM session WHERE "userId" = $1`, [
      member.id,
    ]);
    expect(after.rows[0]?.n).toBe(0);

    // 复核手法：把旧会话行按原样插回（模拟「ban 已提交、DELETE 未达」的竞态/多实例场景）
    await t.pool.query(
      `INSERT INTO session (id, "expiresAt", token, "createdAt", "updatedAt", "userId")
       VALUES ($1, $2, $3, now(), now(), $4)`,
      [oldSession.id, oldSession.expiresAt, oldSession.token, member.id],
    );
    const me = await client.get("/api/auth/me");
    expect(me.status).toBe(401);
    expect(asRecord(me.body).code).toBe("E_ACCOUNT_BANNED");
    const deniedAudit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'authz.denied' AND user_id = $1 AND meta->>'reason' = 'banned'`,
      [member.id],
    );
    expect(deniedAudit.rowCount).toBeGreaterThanOrEqual(1);

    // 重新登录也被拒（引擎会话层 + 路由 banned 检查）
    const relogin = await new TestClient(t.app, { ip: "10.21.1.2" }).post("/api/auth/login", {
      username: "banuser01",
      password: member.password,
    });
    expect(relogin.status).toBe(403);
    expect(asRecord(relogin.body).code).toBe("E_ACCOUNT_BANNED");

    const banAudit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'account.ban' AND user_id = $1`,
      [member.id],
    );
    expect(banAudit.rowCount).toBe(1);
    expect(asRecord(banAudit.rows[0]?.meta).revokedSessions).toBe(1);

    // 清理手工插入的会话行后解禁：登录恢复、审计落 account.unban
    await t.pool.query(`DELETE FROM session WHERE "userId" = $1`, [member.id]);
    const unbanned = await adminClient.post(`/api/admin/accounts/${member.id}/unban`);
    expect(unbanned.status).toBe(200);
    const memberClient = new TestClient(t.app, { ip: "10.21.1.3" });
    expect((await loginAs(memberClient, "banuser01", member.password)).status).toBe(200);
    const unbanAudit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'account.unban' AND user_id = $1`,
      [member.id],
    );
    expect(unbanAudit.rows[0]?.n).toBe(1);
  });

  it("原子性：会话吊销失败时封禁整体回滚（不产生「已禁但会话未吊」中间态）", async () => {
    const member = await createMember("banuser02");
    const client = new TestClient(t.app, { ip: "10.21.2.1" });
    expect((await loginAs(client, "banuser02", member.password)).status).toBe(200);

    const trigger = "fail_session_delete";
    await t.pool.query(
      `CREATE OR REPLACE FUNCTION ${trigger}_fn() RETURNS trigger AS $$
       BEGIN RAISE EXCEPTION 'induced failure for test'; END; $$ LANGUAGE plpgsql`,
    );
    await t.pool.query(
      `CREATE TRIGGER ${trigger} BEFORE DELETE ON session FOR EACH ROW EXECUTE FUNCTION ${trigger}_fn()`,
    );
    let status = 0;
    try {
      const res = await adminClient.post(`/api/admin/accounts/${member.id}/ban`);
      status = res.status;
    } finally {
      await t.pool.query(`DROP TRIGGER IF EXISTS ${trigger} ON session`);
      await t.pool.query(`DROP FUNCTION IF EXISTS ${trigger}_fn()`);
    }
    expect(status).toBe(500);

    // 封禁被回滚：banned 仍为 false，且会话行未被删（原子性 → 无中间态）
    const userRow = await t.pool.query(`SELECT banned FROM "user" WHERE id = $1`, [member.id]);
    expect(userRow.rows[0]?.banned).toBe(false);
    const sessions = await t.pool.query(
      `SELECT count(*)::int AS n FROM session WHERE "userId" = $1`,
      [member.id],
    );
    expect(sessions.rows[0]?.n).toBe(1);
    expect((await client.get("/api/auth/me")).status).toBe(200);
  });
});
