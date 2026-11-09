import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import {
  adminRequest,
  createTestContext,
  resetSiteDatabase,
  type TestContext,
} from "./helpers.ts";

const HOST = "app-routes.site.fde2e.com";
const DOMAIN_A = "11111111-1111-4111-8111-111111111111";
const DOMAIN_B = "22222222-2222-4222-8222-222222222222";

describe("路由管理 API（注册/幂等/冲突/吊销/审计）", () => {
  let context: TestContext;

  beforeAll(() => {
    context = createTestContext();
  });

  beforeEach(async () => {
    await resetSiteDatabase(context.pool);
  });

  afterAll(async () => {
    await context.close();
  });

  function body(overrides: Record<string, unknown> = {}) {
    return {
      host: HOST,
      targetKind: "upstream",
      target: "http://127.0.0.1:15445/app",
      domainId: DOMAIN_A,
      ...overrides,
    };
  }

  it("注册成功 201；相同内容重复注册 200 且 version 不变", async () => {
    const first = await adminRequest(context, "POST", "/api/routes", body());
    expect(first.status).toBe(201);
    const firstBody = (await first.json()) as { route: { version: number }; created: boolean };
    expect(firstBody.created).toBe(true);
    expect(firstBody.route.version).toBe(1);

    const second = await adminRequest(context, "POST", "/api/routes", body());
    expect(second.status).toBe(200);
    const secondBody = (await second.json()) as { route: { version: number }; changed: boolean };
    expect(secondBody.changed).toBe(false);
    expect(secondBody.route.version).toBe(1);

    const rule = await context.pool.query<{ n: string }>(
      `SELECT count(*)::text AS n FROM site_routes WHERE host = $1`,
      [HOST],
    );
    expect(rule.rows[0]?.n).toBe("1");
  });

  it("内容变更 → version 递增并允许域名 ID 不变", async () => {
    await adminRequest(context, "POST", "/api/routes", body());
    const updated = await adminRequest(
      context,
      "POST",
      "/api/routes",
      body({ target: "http://127.0.0.1:15445/app-v2" }),
    );
    expect(updated.status).toBe(200);
    const payload = (await updated.json()) as { route: { version: number; target: string } };
    expect(payload.route.version).toBe(2);
    expect(payload.route.target).toContain("app-v2");
  });

  it("跨 domain 冲突 → 409；replace=true 可接管", async () => {
    await adminRequest(context, "POST", "/api/routes", body());
    const conflict = await adminRequest(
      context,
      "POST",
      "/api/routes",
      body({ domainId: DOMAIN_B, target: "http://127.0.0.1:15445/other" }),
    );
    expect(conflict.status).toBe(409);
    expect(((await conflict.json()) as { code: string }).code).toBe("E_ROUTE_CONFLICT");

    const original = await adminRequest(context, "GET", `/api/routes?host=${HOST}`);
    const originalBody = (await original.json()) as { items: Array<{ domainId: string; target: string }> };
    expect(originalBody.items[0]?.domainId).toBe(DOMAIN_A);
    expect(originalBody.items[0]?.target).toContain("/app");

    const takeover = await adminRequest(
      context,
      "POST",
      "/api/routes",
      body({ domainId: DOMAIN_B, target: "http://127.0.0.1:15445/other", replace: true }),
    );
    expect(takeover.status).toBe(200);
    const takeoverBody = (await takeover.json()) as { route: { domainId: string; version: number } };
    expect(takeoverBody.route.domainId).toBe(DOMAIN_B);
    expect(takeoverBody.route.version).toBe(2);
  });

  it("吊销幂等：active → revoked（version+1）；重复吊销 200 revoked=false", async () => {
    await adminRequest(context, "POST", "/api/routes", body());
    const revoked = await adminRequest(context, "DELETE", `/api/routes/${encodeURIComponent(HOST)}`);
    expect(revoked.status).toBe(200);
    const revokedBody = (await revoked.json()) as {
      revoked: boolean;
      route: { status: string; version: number; revokedAt: string | null };
    };
    expect(revokedBody.revoked).toBe(true);
    expect(revokedBody.route.status).toBe("revoked");
    expect(revokedBody.route.version).toBe(2);
    expect(revokedBody.route.revokedAt).not.toBeNull();

    const again = await adminRequest(context, "DELETE", `/api/routes/${encodeURIComponent(HOST)}`);
    expect(again.status).toBe(200);
    expect(((await again.json()) as { revoked: boolean }).revoked).toBe(false);

    const activeList = await adminRequest(context, "GET", "/api/routes?status=active");
    expect(((await activeList.json()) as { total: number }).total).toBe(0);
    const revokedList = await adminRequest(context, "GET", "/api/routes?status=revoked");
    expect(((await revokedList.json()) as { total: number }).total).toBe(1);
  });

  it("非法 host / 非法目标 → 400", async () => {
    const badHost = await adminRequest(context, "POST", "/api/routes", body({ host: "not-a-site.com" }));
    expect(badHost.status).toBe(400);
    const badTarget = await adminRequest(
      context,
      "POST",
      "/api/routes",
      body({ target: "file:///etc/passwd" }),
    );
    expect(badTarget.status).toBe(400);
    const badSlug = await adminRequest(
      context,
      "POST",
      "/api/routes",
      body({ host: "unknown-zhangsan.site.fde2e.com" }),
    );
    expect(badSlug.status).toBe(400);
  });

  it("写操作落路由事件审计（create/update/revoke/conflict）", async () => {
    await adminRequest(context, "POST", "/api/routes", body());
    await adminRequest(context, "POST", "/api/routes", body({ target: "http://127.0.0.1:15445/v2" }));
    await adminRequest(
      context,
      "POST",
      "/api/routes",
      body({ domainId: DOMAIN_B, target: "http://127.0.0.1:15445/x" }),
    );
    await adminRequest(context, "DELETE", `/api/routes/${encodeURIComponent(HOST)}`);
    const events = await context.pool.query<{ type: string }>(
      `SELECT type FROM site_route_events ORDER BY id`,
    );
    const types = events.rows.map((row) => row.type);
    expect(types).toContain("route.create");
    expect(types).toContain("route.update");
    expect(types).toContain("route.conflict");
    expect(types).toContain("route.revoke");
  });
});
