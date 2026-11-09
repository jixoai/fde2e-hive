import { afterAll, beforeAll, describe, expect, it } from "vitest";
import {
  asRecord,
  createTestApp,
  resetTestDatabase,
  TestClient,
  type TestApp,
} from "./helpers.ts";

let t: TestApp;

beforeAll(async () => {
  t = await createTestApp();
  await resetTestDatabase(t.pool);
});

afterAll(async () => {
  await t.close();
});

const PASSWORD = "{{SECRET_1zn4jnwt}}";

describe("T3.1 开放注册", () => {
  it("注册成功：建号即会话（cookie）+ createdVia=open + 审计 register.open", async () => {
    const client = new TestClient(t.app, { ip: "10.1.0.1" });
    const res = await client.post("/api/auth/register/open", {
      username: "alice001",
      password: PASSWORD,
      displayName: "Alice",
    });
    expect(res.status).toBe(200);
    const body = asRecord(res.body);
    const account = asRecord(body.account);
    expect(body.mustChangePassword).toBe(false);
    expect(account.username).toBe("alice001");
    expect(account.createdVia).toBe("open");
    expect(account.displayName).toBe("Alice");
    expect(account.email).toBe("alice001@users.hive.internal");
    expect(res.setCookies.length).toBeGreaterThan(0);
    expect(client.cookieNames().some((name) => name.includes("session_token"))).toBe(true);

    const me = await client.get("/api/auth/me");
    expect(me.status).toBe(200);
    const meBody = asRecord(me.body);
    expect(asRecord(meBody.account).username).toBe("alice001");
    expect(meBody.mustChangePassword).toBe(false);
    expect(meBody.capabilities).toEqual([]);

    const row = await t.pool.query(
      `SELECT "createdVia", kind, "mustChangePassword", "initialPasswordExpiresAt" FROM "user" WHERE username = $1`,
      ["alice001"],
    );
    expect(row.rows[0]).toMatchObject({
      createdVia: "open",
      kind: "personal",
      mustChangePassword: false,
      initialPasswordExpiresAt: null,
    });

    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'register.open' AND user_id = $1`,
      [account.id],
    );
    expect(audit.rows[0]?.n).toBe(1);
  });

  it("撞名（含大小写变体）→ 409 E_USERNAME_TAKEN", async () => {
    const client = new TestClient(t.app, { ip: "10.1.0.2" });
    const res = await client.post("/api/auth/register/open", {
      username: "Alice001",
      password: PASSWORD,
    });
    expect(res.status).toBe(409);
    expect(asRecord(res.body).code).toBe("E_USERNAME_TAKEN");
    const count = await t.pool.query(`SELECT count(*)::int AS n FROM "user" WHERE username = 'alice001'`);
    expect(count.rows[0]?.n).toBe(1);
  });

  it("非法/保留用户名 → 400 E_USERNAME_INVALID，不建号", async () => {
    const client = new TestClient(t.app, { ip: "10.1.0.3" });
    for (const username of ["ab", "user_name", "admin", "z".repeat(40)]) {
      const res = await client.post("/api/auth/register/open", { username, password: PASSWORD });
      expect(res.status).toBe(400);
      expect(asRecord(res.body).code).toBe("E_USERNAME_INVALID");
    }
    const res = await client.post("/api/auth/register/open", { username: "okname1", password: "short" });
    expect(res.status).toBe(400);
    expect(asRecord(res.body).code).toBe("E_VALIDATION");
  });

  it("策略门：mode=invite 时开放注册 403；mode=closed 时邀请口也 403", async () => {
    const client = new TestClient(t.app, { ip: "10.1.0.4" });
    await t.pool.query(`UPDATE settings SET value = '"invite"' WHERE key = 'auth.registration_mode'`);
    const open = await client.post("/api/auth/register/open", { username: "blocked01", password: PASSWORD });
    expect(open.status).toBe(403);
    expect(asRecord(open.body).code).toBe("E_REGISTRATION_CLOSED");

    await t.pool.query(`UPDATE settings SET value = '"closed"' WHERE key = 'auth.registration_mode'`);
    const invite = await client.post("/api/auth/register/invite", {
      username: "blocked02",
      password: PASSWORD,
      inviteCode: "AAAA-BBBB-CCCC-DDDD",
    });
    expect(invite.status).toBe(403);
    expect(asRecord(invite.body).code).toBe("E_REGISTRATION_CLOSED");

    const policy = await client.get("/api/auth/registration-policy");
    expect(asRecord(policy.body).mode).toBe("closed");

    await t.pool.query(`UPDATE settings SET value = '"open"' WHERE key = 'auth.registration_mode'`);
  });

  it("username-available 预检：可用/已占用/保留字/非法", async () => {
    const client = new TestClient(t.app, { ip: "10.1.0.5" });
    const free = await client.get("/api/auth/username-available?username=freeguy01");
    expect(free.status).toBe(200);
    expect(asRecord(free.body)).toMatchObject({ available: true, reason: null });

    const taken = await client.get("/api/auth/username-available?username=ALICE001");
    expect(asRecord(taken.body)).toMatchObject({ available: false, reason: "taken" });

    const reserved = await client.get("/api/auth/username-available?username=admin");
    expect(asRecord(reserved.body)).toMatchObject({ available: false, reason: "reserved" });

    const invalid = await client.get("/api/auth/username-available?username=a_b");
    expect(asRecord(invalid.body)).toMatchObject({ available: false, reason: "format" });
  });

  it("注册限流：同 IP 第 6 次 → 429 E_RATE_LIMITED", async () => {
    const client = new TestClient(t.app, { ip: "10.1.9.9" });
    for (let i = 0; i < 5; i += 1) {
      const res = await client.post("/api/auth/register/open", {
        username: `rlopen${i}`,
        password: PASSWORD,
      });
      expect(res.status).toBe(200);
    }
    const blocked = await client.post("/api/auth/register/open", {
      username: "rlopen6",
      password: PASSWORD,
    });
    expect(blocked.status).toBe(429);
    expect(asRecord(blocked.body).code).toBe("E_RATE_LIMITED");
    expect(blocked.headers.get("retry-after")).toBeTruthy();
  });
});

describe("T2.2 契约面负例", () => {
  it("引擎原生端点不可达（404/405）", async () => {
    const client = new TestClient(t.app, { ip: "10.1.1.1" });
    for (const [method, path] of [
      ["POST", "/api/auth/sign-up/email"],
      ["POST", "/api/auth/sign-in/username"],
      ["POST", "/api/auth/admin/create-user"],
      ["POST", "/api/auth/change-password"],
      ["GET", "/api/auth/list-sessions"],
    ] as const) {
      const res = await client.request(method, path, { body: {} });
      expect([404, 405]).toContain(res.status);
    }
  });

  it("跨源非 GET → 403 E_ORIGIN_FORBIDDEN；同源 Host 放行", async () => {
    const evil = new TestClient(t.app, { ip: "10.1.1.2", origin: "http://evil.example" });
    const blocked = await evil.post("/api/auth/login", { username: "alice001", password: PASSWORD });
    expect(blocked.status).toBe(403);
    expect(asRecord(blocked.body).code).toBe("E_ORIGIN_FORBIDDEN");

    const sameHost = new TestClient(t.app, { ip: "10.1.1.3", origin: "http://localhost" });
    const allowed = await sameHost.post("/api/auth/login", { username: "alice001", password: PASSWORD });
    expect(allowed.status).toBe(200);
  });

  it("登出：审计 logout；随后 /me → 401", async () => {
    const client = new TestClient(t.app, { ip: "10.1.1.4" });
    const login = await client.post("/api/auth/login", { username: "alice001", password: PASSWORD });
    expect(login.status).toBe(200);
    const logout = await client.post("/api/auth/logout");
    expect(logout.status).toBe(200);
    const me = await client.get("/api/auth/me");
    expect(me.status).toBe(401);
    expect(asRecord(me.body).code).toBe("E_UNAUTHENTICATED");
    const audit = await t.pool.query(
      `SELECT count(*)::int AS n FROM auth_events WHERE type = 'logout'`,
    );
    expect(audit.rows[0]?.n).toBeGreaterThanOrEqual(1);
  });
});
