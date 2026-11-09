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

describe("T4.1 登录限流（design §5）", () => {
  it("登录 10/15min/IP：第 11 次 429 + 审计 login.rate_limited(scope=ip)", async () => {
    const ip = "10.7.7.7";
    const client = new TestClient(t.app, { ip });
    for (let i = 0; i < 10; i += 1) {
      const res = await client.post("/api/auth/login", {
        username: `ghostuser${i}`, // 每次换用户名，仅消耗 IP 桶
        password: "{{SECRET_7p3sm5wv}}",
      });
      expect(res.status).toBe(401);
      expect(asRecord(res.body).code).toBe("E_INVALID_CREDENTIALS");
    }
    const blocked = await client.post("/api/auth/login", {
      username: "ghostuser10",
      password: "{{SECRET_7p3sm5wv}}",
    });
    expect(blocked.status).toBe(429);
    expect(asRecord(blocked.body).code).toBe("E_RATE_LIMITED");
    expect(blocked.headers.get("retry-after")).toBeTruthy();

    const audit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'login.rate_limited'`,
    );
    expect(audit.rowCount).toBeGreaterThanOrEqual(1);
    expect(JSON.stringify(audit.rows)).toContain('"scope":"ip"');

    // 同 IP 的注册口不受登录桶影响（分桶独立）；换 IP 的登录不受影响
    const otherIp = new TestClient(t.app, { ip: "10.7.7.8" });
    const other = await otherIp.post("/api/auth/login", {
      username: "ghostuser11",
      password: "{{SECRET_7p3sm5wv}}",
    });
    expect(other.status).toBe(401);
  });

  it("登录 5/15min/用户名：第 6 次（换 IP）429 + 审计 scope=username", async () => {
    for (let i = 0; i < 5; i += 1) {
      const client = new TestClient(t.app, { ip: `10.7.8.${i + 1}` });
      const res = await client.post("/api/auth/login", {
        username: "sameuser01",
        password: "{{SECRET_7p3sm5wv}}",
      });
      expect(res.status).toBe(401);
    }
    const blocked = new TestClient(t.app, { ip: "10.7.8.9" });
    const res = await blocked.post("/api/auth/login", {
      username: "sameuser01",
      password: "{{SECRET_7p3sm5wv}}",
    });
    expect(res.status).toBe(429);
    expect(asRecord(res.body).code).toBe("E_RATE_LIMITED");

    const audit = await t.pool.query(
      `SELECT meta FROM auth_events WHERE type = 'login.rate_limited' AND meta::text LIKE '%sameuser01%'`,
    );
    expect(audit.rowCount).toBe(1);
  });

  it("登录失败统一文案（不泄露账号存在性）", async () => {
    const client = new TestClient(t.app, { ip: "10.7.9.1" });
    const missing = await client.post("/api/auth/login", {
      username: "neverexist99",
      password: "{{SECRET_7p3sm5wv}}",
    });
    const wrongFormat = await client.post("/api/auth/login", {
      username: "a_b",
      password: "{{SECRET_7p3sm5wv}}",
    });
    expect(missing.status).toBe(401);
    expect(wrongFormat.status).toBe(401);
    expect(asRecord(missing.body).message).toBe(asRecord(wrongFormat.body).message);
    expect(asRecord(missing.body).code).toBe("E_INVALID_CREDENTIALS");
  });
});
