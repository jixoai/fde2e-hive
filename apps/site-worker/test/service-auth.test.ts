import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import { createTestContext, resetSiteDatabase, signedHeaders, type TestContext } from "./helpers.ts";

/**
 * 服务令牌签名（change tenant-domains §4）：合法签名通过；篡改 method/path/body、
 * 过期时间戳、错误密钥、缺头全部 401；站点 Host 不得访问管理 API；缺 SERVICE_SECRET → 503。
 */
describe("服务令牌签名（HMAC）", () => {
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

  const routeBody = {
    host: "app-signer.site.fde2e.com",
    targetKind: "upstream",
    target: "http://127.0.0.1:15445",
    domainId: "11111111-1111-4111-8111-111111111111",
  };

  async function postRoute(body: unknown, headers: Record<string, string>) {
    return context.app.request("http://127.0.0.1:15440/api/routes", {
      method: "POST",
      headers: { host: "127.0.0.1:15440", "content-type": "application/json", ...headers },
      body: JSON.stringify(body),
    });
  }

  it("合法签名通过（201）", async () => {
    const raw = JSON.stringify(routeBody);
    const response = await postRoute(routeBody, signedHeaders("POST", "/api/routes", raw));
    expect(response.status).toBe(201);
  });

  it("缺签名头 → 401", async () => {
    const response = await postRoute(routeBody, {});
    expect(response.status).toBe(401);
    expect(((await response.json()) as { code: string }).code).toBe("E_UNAUTHENTICATED");
  });

  it("过期时间戳 → 401（时间窗 ±300s）", async () => {
    const raw = JSON.stringify(routeBody);
    const response = await postRoute(
      routeBody,
      signedHeaders("POST", "/api/routes", raw, { timestampMs: Date.now() - 301_000 }),
    );
    expect(response.status).toBe(401);
    expect(((await response.json()) as { reason: string }).reason).toBe("expired");
  });

  it("body 被篡改 → 401", async () => {
    const raw = JSON.stringify(routeBody);
    const headers = signedHeaders("POST", "/api/routes", raw);
    const tampered = { ...routeBody, target: "http://127.0.0.1:15446" };
    const response = await postRoute(tampered, headers);
    expect(response.status).toBe(401);
    expect(((await response.json()) as { reason: string }).reason).toBe("bad_signature");
  });

  it("method/path 不匹配 → 401", async () => {
    const raw = JSON.stringify(routeBody);
    // 用 POST /api/routes 的签名发到 GET /api/routes
    const headers = signedHeaders("POST", "/api/routes", raw);
    const response = await context.app.request("http://127.0.0.1:15440/api/routes", {
      method: "GET",
      headers: { host: "127.0.0.1:15440", ...headers },
    });
    expect(response.status).toBe(401);
  });

  it("错误密钥 → 401", async () => {
    const raw = JSON.stringify(routeBody);
    const response = await postRoute(
      routeBody,
      signedHeaders("POST", "/api/routes", raw, { secret: "wrong-secret-wrong-secret-wrong" }),
    );
    expect(response.status).toBe(401);
  });

  it("站点 Host 访问管理 API → 404（泛域不暴露管理面）", async () => {
    const raw = JSON.stringify(routeBody);
    const response = await postRoute(routeBody, {
      ...signedHeaders("POST", "/api/routes", raw),
      host: "app-signer.site.fde2e.com",
    });
    expect(response.status).toBe(404);
  });

  it("未配置 SERVICE_SECRET → 503", async () => {
    const noSecret = createTestContext({ serviceSecret: null });
    try {
      const raw = JSON.stringify(routeBody);
      const response = await noSecret.app.request("http://127.0.0.1:15440/api/routes", {
        method: "POST",
        headers: { host: "127.0.0.1:15440", "content-type": "application/json" },
        body: raw,
      });
      expect(response.status).toBe(503);
      expect(((await response.json()) as { code: string }).code).toBe("E_UNAVAILABLE");
    } finally {
      await noSecret.close();
    }
  });
});
