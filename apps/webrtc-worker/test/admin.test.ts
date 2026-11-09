import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import {
  createTestApp,
  errorOf,
  requestJson,
  resetTestDatabase,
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

describe("T4 管理 API 与观测", () => {
  it("配额读取（默认值）与更新（审计 turn.quota.update）", async () => {
    const initial = await signedRequest(t.app, "GET", "/v1/admin/quotas/u_admin");
    expect(initial.status).toBe(200);
    expect(initial.body).toMatchObject({
      accountId: "u_admin",
      concurrentLimit: 8,
      dailyLimit: 200,
      concurrentUsed: 0,
      dailyUsed: 0,
      bannedAt: null,
      banReason: null,
    });

    const updated = await signedRequest(t.app, "PUT", "/v1/admin/quotas/u_admin", {
      body: { concurrentLimit: 3, dailyLimit: 50 },
    });
    expect(updated.status).toBe(200);
    expect(updated.body).toMatchObject({ concurrentLimit: 3, dailyLimit: 50 });

    const events = await t.pool.query(
      `SELECT type, meta FROM webrtc_events WHERE type = 'turn.quota.update'`,
    );
    expect(events.rowCount).toBe(1);
    expect((events.rows[0] as { meta: Json }).meta).toMatchObject({
      concurrentLimit: 3,
      dailyLimit: 50,
    });
  });

  it("用量统计：签发/拒绝/活跃/按天/最近事件", async () => {
    await signedRequest(t.app, "PUT", "/v1/admin/quotas/u_usage", {
      body: { dailyLimit: 1 },
    });
    expect((await signedRequest(t.app, "POST", "/v1/turn-credentials", { body: { account: "u_usage" } })).status).toBe(200);
    expect((await signedRequest(t.app, "POST", "/v1/turn-credentials", { body: { account: "u_usage" } })).status).toBe(429);

    const since = new Date(Date.now() - 60_000).toISOString();
    const res = await signedRequest(
      t.app,
      "GET",
      `/v1/admin/usage?account=u_usage&since=${encodeURIComponent(since)}`,
    );
    expect(res.status).toBe(200);
    const body = res.body as {
      totals: Json;
      byDay: Json[];
      recent: Json[];
    };
    expect(body.totals).toMatchObject({
      issued: 1,
      denied: 1,
      activeCredentials: 1,
      accounts: 1,
    });
    expect(body.byDay).toHaveLength(1);
    // 事件含 quota.update + issue + denied（同一时间窗内）
    expect(body.recent).toHaveLength(3);
    expect(body.recent[0]?.type).toBe("turn.credential.denied");
  });

  it("活跃凭证列表：含 username/expiresAt，绝不含密码", async () => {
    await signedRequest(t.app, "POST", "/v1/turn-credentials", {
      body: { account: "u_list", sub: "sub_1" },
    });
    const res = await signedRequest(t.app, "GET", "/v1/admin/credentials?account=u_list");
    expect(res.status).toBe(200);
    const items = (res.body as { items: Json[] }).items;
    expect(items).toHaveLength(1);
    expect(items[0]).toMatchObject({ accountId: "u_list", sub: "sub_1", issuedBy: "webrtc-test" });
    expect(items[0]?.username).toMatch(/^\d+:sub_1$/);
    expect(JSON.stringify(res.body)).not.toContain("credential");
    expect(JSON.stringify(res.body)).not.toContain("password");
  });

  it("无服务令牌 / 非法时间范围 → 401 / 400", async () => {
    const unauthorized = await requestJson(t.app, "GET", "/v1/admin/quotas/u_admin");
    expect(unauthorized.status).toBe(401);
    expect(errorOf(unauthorized.body).code).toBe("E_SERVICE_UNAUTHENTICATED");

    const future = new Date(Date.now() + 60_000).toISOString();
    const past = new Date(Date.now() - 60_000).toISOString();
    const bad = await signedRequest(t.app, "GET", `/v1/admin/usage?since=${future}&until=${past}`);
    expect(bad.status).toBe(400);
    expect(errorOf(bad.body).code).toBe("E_VALIDATION");
  });
});
