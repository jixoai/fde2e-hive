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
 * 复核 F5 回归：强改密门可被「空转」满足（新旧密码相同即解锁）。
 * 复核手法（报告 §2 F5）：门内会话 `POST /api/auth/password {old,new 同串}` 曾 200 且旗标清除。
 */

const INITIAL = "{{SECRET_t8w3rn5m}}";
const CHANGED = "{{SECRET_x2q7jd4p}}";

let t: TestApp;
let adminClient: TestClient;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "pwadmin");
  adminClient = new TestClient(t.app, { ip: "10.51.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

describe("F5：改密拒绝「新旧相同」", () => {
  it("同密码改密 → 400 且强改密门保持关闭状态；换新密码才解锁", async () => {
    const created = await adminClient.post("/api/admin/accounts", {
      username: "pwuser01",
      password: INITIAL,
    });
    expect(created.status).toBe(200);
    const userId = String(asRecord(asRecord(created.body).account).id);

    const client = new TestClient(t.app, { ip: "10.51.1.1" });
    const login = await loginAs(client, "pwuser01", INITIAL);
    expect(login.status).toBe(200);
    expect(asRecord(login.body).mustChangePassword).toBe(true);

    // 空转尝试：新旧相同 → 拒绝（曾 200 解锁）
    const same = await client.post("/api/auth/password", {
      oldPassword: INITIAL,
      newPassword: INITIAL,
    });
    expect(same.status).toBe(400);
    expect(asRecord(same.body).code).toBe("E_VALIDATION");
    expect(String(asRecord(same.body).message)).toContain("相同");

    // 旗标未被清除：门仍生效（业务接口 403 E_PASSWORD_CHANGE_REQUIRED）
    const me = await client.get("/api/auth/me");
    expect(me.status).toBe(200);
    expect(asRecord(me.body).mustChangePassword).toBe(true);
    const gated = await client.get("/api/admin/accounts");
    expect(gated.status).toBe(403);
    expect(asRecord(gated.body).code).toBe("E_PASSWORD_CHANGE_REQUIRED");

    // 初始密码仍然有效（没有被偷偷改掉）
    const reLogin = await new TestClient(t.app, { ip: "10.51.1.2" }).post("/api/auth/login", {
      username: "pwuser01",
      password: INITIAL,
    });
    expect(reLogin.status).toBe(200);

    // 真正换新密码 → 解锁（门放行，落到角色拒绝而非强改密拒绝）
    const changed = await client.post("/api/auth/password", {
      oldPassword: INITIAL,
      newPassword: CHANGED,
    });
    expect(changed.status).toBe(200);
    expect(asRecord(changed.body).mustChangePassword).toBe(false);
    const afterGate = await client.get("/api/admin/accounts");
    expect(afterGate.status).toBe(403);
    expect(asRecord(afterGate.body).code).toBe("E_FORBIDDEN");

    // 旧密码失效、新密码可登录
    const oldLogin = await new TestClient(t.app, { ip: "10.51.1.3" }).post("/api/auth/login", {
      username: "pwuser01",
      password: INITIAL,
    });
    expect(oldLogin.status).toBe(401);
    const newLogin = await new TestClient(t.app, { ip: "10.51.1.4" }).post("/api/auth/login", {
      username: "pwuser01",
      password: CHANGED,
    });
    expect(newLogin.status).toBe(200);

    // 旗标与过期时间已清、审计落行
    const row = await t.pool.query(
      `SELECT "mustChangePassword", "initialPasswordExpiresAt" FROM "user" WHERE id = $1`,
      [userId],
    );
    expect(row.rows[0]).toMatchObject({ mustChangePassword: false, initialPasswordExpiresAt: null });
    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'password.change' AND user_id = $1`,
      [userId],
    );
    expect(audit.rows[0]?.n).toBe(1);
  });
});
