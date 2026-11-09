import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import type { Hono } from "hono";
import { turnCredentialPassword } from "../src/turn/credential.ts";
import type { WorkerEnv } from "../src/http/serviceAuth.ts";
import {
  TEST_TURN_SECRET,
  createTestApp,
  errorOf,
  requestJson,
  resetTestDatabase,
  signedHeaders,
  signedRequest,
  type TestApp,
} from "./helpers.ts";

type Json = Record<string, unknown>;

let t: TestApp;

beforeAll(async () => {
  t = await createTestApp();
});
afterAll(async () => {
  await t.close();
});
beforeEach(async () => {
  await resetTestDatabase(t.pool);
});

function issue(
  body: Json = { account: "u_demo" },
  app: Hono<WorkerEnv> = t.app,
) {
  return signedRequest(app, "POST", "/v1/turn-credentials", { body });
}

function issueResult(res: { body: unknown }): Json {
  return res.body as Json;
}

describe("T3.1 POST /v1/turn-credentials（签发 / 审计 / 配额 / 封禁）", () => {
  it("合法签发：username=expiry:sub、密码与独立 HMAC 一致、入库并审计（无明文）", async () => {
    const before = Math.floor(Date.now() / 1000);
    const res = await issue();
    expect(res.status).toBe(200);
    const body = issueResult(res);
    expect(body.username).toMatch(/^\d+:u_demo$/);
    expect(body.credential).toBe(turnCredentialPassword(TEST_TURN_SECRET, String(body.username)));
    expect(body.iceServers).toHaveLength(2);
    expect(body.quota).toMatchObject({ concurrentLimit: 8, concurrentUsed: 1, dailyLimit: 200, dailyUsed: 1 });
    const expiresAt = Math.floor(new Date(String(body.expiresAt)).getTime() / 1000);
    expect(expiresAt - before).toBeGreaterThanOrEqual(3599);
    expect(expiresAt - before).toBeLessThanOrEqual(3601);

    const rows = await t.pool.query(
      `SELECT account_id, sub, username, expires_at, issued_by, via FROM turn_credentials`,
    );
    expect(rows.rowCount).toBe(1);
    expect(rows.rows[0]).toMatchObject({
      account_id: "u_demo",
      sub: "u_demo",
      username: body.username,
      issued_by: "webrtc-test",
      via: "api",
    });

    const events = await t.pool.query(
      `SELECT type, account_id, service, meta FROM webrtc_events WHERE type = 'turn.credential.issue'`,
    );
    expect(events.rowCount).toBe(1);
    const event = events.rows[0] as { meta: Json };
    expect(JSON.stringify(event.meta)).not.toContain("credential");
    expect(JSON.stringify(event.meta)).not.toContain("password");
    expect(event.meta).toMatchObject({ sub: "u_demo", via: "api", ttlSeconds: 3600 });
  });

  it("自定义 sub / ttl / via 生效", async () => {
    const before = Math.floor(Date.now() / 1000);
    const res = await issue({ account: "u_acct", sub: "sub_01", ttlSeconds: 600, via: "omni" });
    expect(res.status).toBe(200);
    const body = issueResult(res);
    expect(body.username).toMatch(/^\d+:sub_01$/);
    const expiresAt = Math.floor(new Date(String(body.expiresAt)).getTime() / 1000);
    expect(expiresAt - before).toBeGreaterThanOrEqual(599);
    expect(expiresAt - before).toBeLessThanOrEqual(601);
    const row = await t.pool.query(`SELECT sub, via FROM turn_credentials`);
    expect(row.rows[0]).toMatchObject({ sub: "sub_01", via: "omni" });
  });

  it("签名错误 / 时间窗越界 / nonce 重放 → 401 且不签发", async () => {
    const rawBody = JSON.stringify({ account: "u_demo" });
    const headers = signedHeaders({
      method: "POST",
      pathWithQuery: "/v1/turn-credentials",
      body: rawBody,
    });
    headers["x-fde2e-signature"] = "0".repeat(64);
    const badSig = await requestJson(t.app, "POST", "/v1/turn-credentials", {
      body: { account: "u_demo" },
      headers,
    });
    expect(badSig.status).toBe(401);
    expect(errorOf(badSig.body).code).toBe("E_SERVICE_UNAUTHENTICATED");
    expect(errorOf(badSig.body).reason).toBe("invalid");

    const oldHeaders = signedHeaders({
      method: "POST",
      pathWithQuery: "/v1/turn-credentials",
      body: rawBody,
      timestamp: Math.floor(Date.now() / 1000) - 1_000,
    });
    const old = await requestJson(t.app, "POST", "/v1/turn-credentials", {
      body: { account: "u_demo" },
      headers: oldHeaders,
    });
    expect(old.status).toBe(401);
    expect(errorOf(old.body).reason).toBe("timestamp_out_of_window");

    const replayHeaders = signedHeaders({
      method: "POST",
      pathWithQuery: "/v1/turn-credentials",
      body: rawBody,
    });
    const first = await requestJson(t.app, "POST", "/v1/turn-credentials", {
      body: { account: "u_demo" },
      headers: replayHeaders,
    });
    expect(first.status).toBe(200);
    const second = await requestJson(t.app, "POST", "/v1/turn-credentials", {
      body: { account: "u_demo" },
      headers: replayHeaders,
    });
    expect(second.status).toBe(401);
    expect(errorOf(second.body).reason).toBe("nonce_replayed");

    const count = await t.pool.query(`SELECT count(*)::int AS n FROM turn_credentials`);
    expect((count.rows[0] as { n: number }).n).toBe(1);
  });

  it("参数非法 → 400，不签发", async () => {
    for (const body of [
      { account: "bad:name" },
      { account: "" },
      { account: "u_demo", ttlSeconds: 299 },
      { account: "u_demo", ttlSeconds: 86_401 },
      { account: "u_demo", sub: "bad sub" },
    ]) {
      const res = await issue(body);
      expect(res.status).toBe(400);
      expect(errorOf(res.body).code).toBe("E_VALIDATION");
    }
    const count = await t.pool.query(`SELECT count(*)::int AS n FROM turn_credentials`);
    expect((count.rows[0] as { n: number }).n).toBe(0);
  });

  it("并发额度：第 3 次 429 + Retry-After；过期凭证不占额度", async () => {
    await signedRequest(t.app, "PUT", "/v1/admin/quotas/u_quota", {
      body: { concurrentLimit: 2 },
    });
    expect((await issue({ account: "u_quota", ttlSeconds: 600 })).status).toBe(200);
    expect((await issue({ account: "u_quota", ttlSeconds: 600 })).status).toBe(200);
    const third = await issue({ account: "u_quota", ttlSeconds: 600 });
    expect(third.status).toBe(429);
    expect(errorOf(third.body).code).toBe("E_TURN_CONCURRENT_QUOTA");
    expect(Number(third.headers.get("retry-after"))).toBeGreaterThanOrEqual(1);

    // 过期凭证不算并发（直接插入一条已过期行，额度 1 仍可签发）
    await resetTestDatabase(t.pool);
    await t.pool.query(
      `INSERT INTO turn_credentials (account_id, sub, username, expires_at, issued_by, via)
       VALUES ($1, 'u_old', '1:u_old', now() - interval '1 hour', 'webrtc-test', 'api')`,
      ["u_expired"],
    );
    await signedRequest(t.app, "PUT", "/v1/admin/quotas/u_expired", {
      body: { concurrentLimit: 1 },
    });
    expect((await issue({ account: "u_expired" })).status).toBe(200);
  });

  it("日额度：第 3 次 429 + Retry-After；denied 审计落库", async () => {
    await signedRequest(t.app, "PUT", "/v1/admin/quotas/u_daily", {
      body: { dailyLimit: 2 },
    });
    expect((await issue({ account: "u_daily" })).status).toBe(200);
    expect((await issue({ account: "u_daily" })).status).toBe(200);
    const third = await issue({ account: "u_daily" });
    expect(third.status).toBe(429);
    expect(errorOf(third.body).code).toBe("E_TURN_DAILY_QUOTA");
    expect(Number(third.headers.get("retry-after"))).toBeGreaterThan(0);

    const denied = await t.pool.query(
      `SELECT meta FROM webrtc_events WHERE type = 'turn.credential.denied'`,
    );
    expect(denied.rowCount).toBe(1);
    expect((denied.rows[0] as { meta: Json }).meta).toMatchObject({ reason: "daily_quota" });
  });

  it("封禁 → 403；解封 → 恢复签发；两动作有审计", async () => {
    await signedRequest(t.app, "POST", "/v1/admin/accounts/u_ban/ban", {
      body: { reason: "abuse" },
    });
    const banned = await issue({ account: "u_ban" });
    expect(banned.status).toBe(403);
    expect(errorOf(banned.body).code).toBe("E_TURN_BANNED");

    await signedRequest(t.app, "POST", "/v1/admin/accounts/u_ban/unban", { body: {} });
    expect((await issue({ account: "u_ban" })).status).toBe(200);

    const events = await t.pool.query(
      `SELECT type FROM webrtc_events WHERE type IN ('turn.account.ban','turn.account.unban') ORDER BY id`,
    );
    expect(events.rows.map((row) => (row as { type: string }).type)).toEqual([
      "turn.account.ban",
      "turn.account.unban",
    ]);
  });

  it("审计写入失败 → 签发整体回滚（fail-closed，无未审计凭证）", async () => {
    await t.pool.query(
      `CREATE OR REPLACE FUNCTION test_deny_webrtc_event() RETURNS trigger AS $$
       BEGIN RAISE EXCEPTION 'audit down'; END;
       $$ LANGUAGE plpgsql`,
    );
    await t.pool.query(
      `CREATE TRIGGER test_deny_webrtc_event BEFORE INSERT ON webrtc_events
       FOR EACH ROW EXECUTE FUNCTION test_deny_webrtc_event()`,
    );
    try {
      const res = await issue();
      expect(res.status).toBe(500);
      const count = await t.pool.query(`SELECT count(*)::int AS n FROM turn_credentials`);
      expect((count.rows[0] as { n: number }).n).toBe(0);
    } finally {
      await t.pool.query(`DROP TRIGGER IF EXISTS test_deny_webrtc_event ON webrtc_events`);
      await t.pool.query(`DROP FUNCTION IF EXISTS test_deny_webrtc_event()`);
    }
  });
});
