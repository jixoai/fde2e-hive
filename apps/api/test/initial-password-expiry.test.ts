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
  const admin = await createAdminAccount(t, "expiryadmin");
  adminClient = new TestClient(t.app, { ip: "10.4.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

describe("T4.4 初始密码过期", () => {
  it("过期登录 → 403 E_INITIAL_PASSWORD_EXPIRED + 审计 + 不留下有效会话", async () => {
    const created = await adminClient.post("/api/admin/accounts", { username: "expireduser1" });
    const initialPassword = String(asRecord(created.body).initialPassword);
    const userId = String(asRecord(asRecord(created.body).account).id);
    await t.pool.query(
      `UPDATE "user" SET "initialPasswordExpiresAt" = now() - interval '1 hour' WHERE id = $1`,
      [userId],
    );

    const client = new TestClient(t.app, { ip: "10.4.0.2" });
    const res = await loginAs(client, "expireduser1", initialPassword);
    expect(res.status).toBe(403);
    expect(asRecord(res.body).code).toBe("E_INITIAL_PASSWORD_EXPIRED");

    // 登录被拒后不得残留可用会话（引擎已建会话被吊销）
    const sessions = await t.pool.query(`SELECT count(*)::int AS n FROM session WHERE "userId" = $1`, [
      userId,
    ]);
    expect(sessions.rows[0]?.n).toBe(0);

    const audit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'login.fail' AND user_id = $1`,
      [userId],
    );
    expect(JSON.stringify(audit.rows)).toContain("initial_password_expired");
  });

  it("管理员重置初始密码 → 重走强改密；旧密码与新会话均失效", async () => {
    const created = await adminClient.post("/api/admin/accounts", { username: "resetuser1" });
    const firstPassword = String(asRecord(created.body).initialPassword);
    const userId = String(asRecord(asRecord(created.body).account).id);

    // 先用初始密码登录（未过期），拿到会话
    const client = new TestClient(t.app, { ip: "10.4.0.3" });
    expect((await loginAs(client, "resetuser1", firstPassword)).status).toBe(200);
    expect((await client.get("/api/auth/me")).status).toBe(200);

    // 管理员重置
    const reset = await adminClient.post(`/api/admin/accounts/${userId}/reset-initial-password`);
    expect(reset.status).toBe(200);
    const newPassword = String(asRecord(reset.body).initialPassword);
    expect(newPassword).toHaveLength(16);
    expect(newPassword).not.toBe(firstPassword);

    const row = await t.pool.query(
      `SELECT "mustChangePassword", "initialPasswordExpiresAt" FROM "user" WHERE id = $1`,
      [userId],
    );
    const dbRow = row.rows[0] as Record<string, unknown>;
    expect(dbRow.mustChangePassword).toBe(true);
    expect(new Date(String(dbRow.initialPasswordExpiresAt)).getTime()).toBeGreaterThan(Date.now());

    // 重置吊销全部会话：旧会话失效
    expect((await client.get("/api/auth/me")).status).toBe(401);

    // 旧（第一）初始密码失效；新初始密码可登录且带强改密旗标
    const oldTry = new TestClient(t.app, { ip: "10.4.0.4" });
    expect((await loginAs(oldTry, "resetuser1", firstPassword)).status).toBe(401);
    const freshTry = new TestClient(t.app, { ip: "10.4.0.5" });
    const freshLogin = await loginAs(freshTry, "resetuser1", newPassword);
    expect(freshLogin.status).toBe(200);
    expect(asRecord(freshLogin.body).mustChangePassword).toBe(true);

    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'password.reset' AND user_id = $1`,
      [userId],
    );
    expect(audit.rows[0]?.n).toBe(1);
    // 审计不含明文新初始密码
    const leak = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE meta::text LIKE $1`,
      [`%${newPassword}%`],
    );
    expect(leak.rows[0]?.n).toBe(0);
  });

  it("重置的初始密码同样受 TTL 约束（可配 1h）", async () => {
    const settings = await adminClient.put("/api/admin/settings/auth", { initialPasswordTtlHours: 1 });
    expect(settings.status).toBe(200);
    const created = await adminClient.post("/api/admin/accounts", { username: "ttluser1" });
    const userId = String(asRecord(asRecord(created.body).account).id);
    const row = await t.pool.query(
      `SELECT "initialPasswordExpiresAt" FROM "user" WHERE id = $1`,
      [userId],
    );
    const expires = new Date(String((row.rows[0] as Record<string, unknown>).initialPasswordExpiresAt));
    const hours = (expires.getTime() - Date.now()) / 3_600_000;
    expect(hours).toBeGreaterThan(0.9);
    expect(hours).toBeLessThan(1.1);
    await adminClient.put("/api/admin/settings/auth", { initialPasswordTtlHours: 72 });
  });
});
