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
let adminId: string;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
  const admin = await createAdminAccount(t, "internaladmin");
  adminId = admin.id;
  adminClient = new TestClient(t.app, { ip: "10.3.0.1" });
  expect((await loginAs(adminClient, admin.username, admin.password)).status).toBe(200);
});

afterAll(async () => {
  await t.close();
});

describe("T3.3 内部开号（管理面）", () => {
  it("系统生成初始密码：16 字符、只随响应返回一次；旗标 72h + mustChangePassword", async () => {
    const before = new Date();
    const res = await adminClient.post("/api/admin/accounts", { username: "staffuser1", displayName: "员工一号" });
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    expect(body.generated).toBe(true);
    const initialPassword = String(body.initialPassword);
    expect(initialPassword).toHaveLength(16);
    const account = asRecord(body.account);
    expect(account.mustChangePassword).toBe(true);
    expect(account.createdVia).toBe("internal");
    expect(account.displayName).toBe("员工一号");

    const row = await t.pool.query(
      `SELECT "mustChangePassword", "initialPasswordExpiresAt", "createdVia", "createdBy", kind FROM "user" WHERE username = $1`,
      ["staffuser1"],
    );
    const dbRow = row.rows[0] as Record<string, unknown>;
    expect(dbRow.mustChangePassword).toBe(true);
    expect(dbRow.createdVia).toBe("internal");
    expect(dbRow.createdBy).toBe(adminId);
    const expiry = new Date(String(dbRow.initialPasswordExpiresAt));
    const hours = (expiry.getTime() - before.getTime()) / 3_600_000;
    expect(hours).toBeGreaterThan(71.5);
    expect(hours).toBeLessThan(72.5);
    expect(dbRow.kind).toBe("personal");

    // 审计：不含明文初始密码
    const audit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'account.create' AND user_id = $1`,
      [account.id],
    );
    expect(audit.rowCount).toBe(1);
    expect(JSON.stringify(audit.rows[0])).not.toContain(initialPassword);
  });

  it("管理员指定密码：generated=false 且回显即所设", async () => {
    const res = await adminClient.post("/api/admin/accounts", {
      username: "staffuser2",
      password: "{{SECRET_k65j5tqq}}",
    });
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    expect(body.generated).toBe(false);
    expect(body.initialPassword).toBe("{{SECRET_k65j5tqq}}");
  });

  it("子账号容器（schema 就绪）：kind=sub + parentAccountId 落库；父账号不存在拒", async () => {
    const parent = await adminClient.post("/api/admin/accounts", { username: "parentacct1" });
    expect(parent.status).toBe(200);
    const parentId = String(asRecord(asRecord(parent.body).account).id);
    const sub = await adminClient.post("/api/admin/accounts", {
      username: "subacct01",
      kind: "sub",
      parentAccountId: parentId,
    });
    expect(sub.status).toBe(200);
    const subAccount = asRecord(asRecord(sub.body).account);
    expect(subAccount.kind).toBe("sub");
    expect(subAccount.parentAccountId).toBe(parentId);
    const row = await t.pool.query(
      `SELECT kind, "parentAccountId" FROM "user" WHERE username = 'subacct01'`,
    );
    expect(row.rows[0]).toMatchObject({ kind: "sub", parentAccountId: parentId });

    const badParent = await adminClient.post("/api/admin/accounts", {
      username: "subacct02",
      kind: "sub",
      parentAccountId: "no-such-account",
    });
    expect(badParent.status).toBe(400);
  });

  it("内部开号撞名/保留名/密码过短 → 409/400，不建号", async () => {
    const dup = await adminClient.post("/api/admin/accounts", { username: "staffuser1" });
    expect(dup.status).toBe(409);
    expect(asRecord(dup.body).code).toBe("E_USERNAME_TAKEN");
    const reserved = await adminClient.post("/api/admin/accounts", { username: "admin" });
    expect(reserved.status).toBe(400);
    expect(asRecord(reserved.body).code).toBe("E_USERNAME_INVALID");
    const short = await adminClient.post("/api/admin/accounts", { username: "shortpw1", password: "abc" });
    expect(short.status).toBe(400);
    expect(asRecord(short.body).code).toBe("E_VALIDATION");
  });
});

describe("T4.2 首登强改密门 + T4.3 改密", () => {
  it("首登 → 门拦截业务接口（403 E_PASSWORD_CHANGE_REQUIRED）；me 放行；改密后放行", async () => {
    const created = await adminClient.post("/api/admin/accounts", { username: "staffgate1" });
    const initialPassword = String(asRecord(created.body).initialPassword);
    const staff = new TestClient(t.app, { ip: "10.3.0.2" });
    const login = await loginAs(staff, "staffgate1", initialPassword);
    expect(login.status).toBe(200);
    expect(asRecord(login.body).mustChangePassword).toBe(true);

    // me 放行（且回显强改密状态）
    const me = await staff.get("/api/auth/me");
    expect(me.status).toBe(200);
    expect(asRecord(me.body).mustChangePassword).toBe(true);

    // 业务接口（管理面）被拦
    const gated = await staff.get("/api/admin/accounts");
    expect(gated.status).toBe(403);
    expect(asRecord(gated.body).code).toBe("E_PASSWORD_CHANGE_REQUIRED");

    // 强改密门全放行路径：logout 亦可（改密前登出 → 重新登录继续强改密流程）
    expect((await staff.post("/api/auth/logout")).status).toBe(200);
    expect((await staff.get("/api/auth/me")).status).toBe(401);
    const relogin = await loginAs(staff, "staffgate1", initialPassword);
    expect(relogin.status).toBe(200);
    expect(asRecord(relogin.body).mustChangePassword).toBe(true);

    // 旧密码错误拒
    const wrong = await staff.post("/api/auth/password", {
      oldPassword: "wrong-password-000",
      newPassword: "{{SECRET_oeha2ukm}}",
    });
    expect(wrong.status).toBe(400);
    expect(asRecord(wrong.body).code).toBe("E_PASSWORD_INVALID");

    // 改密成功（初始密码作为当前密码）
    const changed = await staff.post("/api/auth/password", {
      oldPassword: initialPassword,
      newPassword: "{{SECRET_oeha2ukm}}",
    });
    expect(changed.status).toBe(200);
    expect(asRecord(changed.body).mustChangePassword).toBe(false);

    const row = await t.pool.query(
      `SELECT "mustChangePassword", "initialPasswordExpiresAt" FROM "user" WHERE username = $1`,
      ["staffgate1"],
    );
    expect(row.rows[0]).toMatchObject({ mustChangePassword: false, initialPasswordExpiresAt: null });

    // 门已放行：同一调用不再被门拦截（改为普通权限判定 403 E_FORBIDDEN）
    const released = await staff.get("/api/admin/accounts");
    expect(released.status).toBe(403);
    expect(asRecord(released.body).code).toBe("E_FORBIDDEN");

    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'password.change'`,
    );
    expect(audit.rows[0]?.n).toBe(1);
  });

  it("改密全吊销他端：另一端会话 401，当前端轮换后仍有效", async () => {
    const created = await adminClient.post("/api/admin/accounts", { username: "staffrevoke1" });
    const initialPassword = String(asRecord(created.body).initialPassword);

    const clientA = new TestClient(t.app, { ip: "10.3.0.3" });
    const clientB = new TestClient(t.app, { ip: "10.3.0.4" });
    expect((await loginAs(clientA, "staffrevoke1", initialPassword)).status).toBe(200);
    expect((await loginAs(clientB, "staffrevoke1", initialPassword)).status).toBe(200);
    expect((await clientA.get("/api/auth/me")).status).toBe(200);
    expect((await clientB.get("/api/auth/me")).status).toBe(200);

    const changed = await clientA.post("/api/auth/password", {
      oldPassword: initialPassword,
      newPassword: "{{SECRET_bcpzc7oi}}",
    });
    expect(changed.status).toBe(200);

    expect((await clientB.get("/api/auth/me")).status).toBe(401);
    expect((await clientA.get("/api/auth/me")).status).toBe(200);

    // 新密码可登录、旧（初始）密码不可
    const fresh = new TestClient(t.app, { ip: "10.3.0.5" });
    expect((await loginAs(fresh, "staffrevoke1", "{{SECRET_bcpzc7oi}}")).status).toBe(200);
    const oldTry = new TestClient(t.app, { ip: "10.3.0.6" });
    const oldLogin = await loginAs(oldTry, "staffrevoke1", initialPassword);
    expect(oldLogin.status).toBe(401);
    expect(asRecord(oldLogin.body).code).toBe("E_INVALID_CREDENTIALS");
  });
});
