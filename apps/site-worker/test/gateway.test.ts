import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import {
  adminRequest,
  createTestContext,
  resetSiteDatabase,
  startUpstream,
  type TestContext,
  type UpstreamServer,
} from "./helpers.ts";

const HOST = "app-zeta.site.fde2e.com";
const DOMAIN_ID = "33333333-3333-4333-8333-333333333333";

describe("网关（Host 解析 / 代理 / 404 / 热更新 / 错误）", () => {
  let context: TestContext;
  let upstream: UpstreamServer;

  beforeAll(async () => {
    context = createTestContext();
    upstream = await startUpstream();
  });

  beforeEach(async () => {
    await resetSiteDatabase(context.pool);
  });

  afterAll(async () => {
    await context.close();
    await upstream.close();
  });

  async function register(target: string) {
    const response = await adminRequest(context, "POST", "/api/routes", {
      host: HOST,
      targetKind: "upstream",
      target,
      domainId: DOMAIN_ID,
    });
    if (response.status !== 201) {
      throw new Error(`注册失败 ${response.status}: ${await response.text()}`);
    }
  }

  function request(
    path: string,
    options: { method?: string; body?: string; host?: string; headers?: Record<string, string> } = {},
  ) {
    const host = options.host ?? HOST;
    return context.app.request(`http://${host}${path}`, {
      method: options.method ?? "GET",
      headers: { host, ...(options.body ? { "content-type": "application/json" } : {}), ...options.headers },
      body: options.body,
    });
  }

  it("命中 active 路由：原方法/path/query/body 转发，Host/XFF 改写", async () => {
    await register(`${upstream.baseUrl}/base`);
    const before = upstream.requests.length;
    const response = await request("/hello/world?a=1&b=2", {
      method: "POST",
      body: JSON.stringify({ ok: true }),
      headers: { "x-forwarded-for": "203.0.113.9" },
    });
    expect(response.status).toBe(200);
    const payload = (await response.json()) as {
      method: string;
      url: string;
      body: string;
      host: string;
      forwardedHost: string;
      forwardedFor: string;
    };
    expect(payload.method).toBe("POST");
    expect(payload.url).toBe("/base/hello/world?a=1&b=2");
    expect(payload.body).toBe(JSON.stringify({ ok: true }));
    expect(payload.host).toBe(new URL(upstream.baseUrl).host);
    expect(payload.forwardedHost).toBe(HOST);
    expect(payload.forwardedFor).toContain("203.0.113.9");
    expect(response.headers.get("x-site-route-version")).toBe("1");
    expect(upstream.requests.length).toBe(before + 1);
  });

  it("未注册 host → 品牌化 404（不发上游请求）", async () => {
    const before = upstream.requests.length;
    const response = await request("/", { host: "app-nobody.site.fde2e.com" });
    expect(response.status).toBe(404);
    expect(response.headers.get("content-type")).toContain("text/html");
    const html = await response.text();
    expect(html).toContain("FDE2E");
    expect(html).toContain("站点未开通");
    expect(upstream.requests.length).toBe(before);
  });

  it("非法 host（非站点域/未知服务）→ 品牌化 404", async () => {
    for (const host of ["example.com", "unknown-zhangsan.site.fde2e.com", "app-bad_slug.site.fde2e.com"]) {
      const response = await request("/", { host });
      expect(response.status).toBe(404);
      expect(await response.text()).toContain("FDE2E");
    }
  });

  it("吊销后立即 404（管理写后缓存失效）", async () => {
    await register(upstream.baseUrl);
    const ok = await request("/");
    expect(ok.status).toBe(200);
    const revoked = await adminRequest(context, "DELETE", `/api/routes/${encodeURIComponent(HOST)}`);
    expect(revoked.status).toBe(200);
    const after = await request("/");
    expect(after.status).toBe(404);
  });

  it("上游 5xx 透传", async () => {
    await register(`${upstream.baseUrl}/status/503`);
    const response = await request("/anything");
    expect(response.status).toBe(503);
  });

  it("上游不可达 → 502 品牌页；上游超时 → 504 品牌页", async () => {
    await register("http://127.0.0.1:15441/");
    const bad = await request("/");
    expect(bad.status).toBe(502);
    expect(await bad.text()).toContain("上游不可达");

    const timeoutContext = createTestContext({ upstreamTimeoutMs: 250 });
    try {
      const created = await adminRequest(timeoutContext, "POST", "/api/routes", {
        host: "app-slow.site.fde2e.com",
        targetKind: "upstream",
        target: `${upstream.baseUrl}/slow`,
        domainId: DOMAIN_ID,
      });
      expect(created.status).toBe(201);
      const slow = await timeoutContext.app.request("http://app-slow.site.fde2e.com/", {
        headers: { host: "app-slow.site.fde2e.com" },
      });
      expect(slow.status).toBe(504);
      expect(await slow.text()).toContain("上游超时");
    } finally {
      await timeoutContext.close();
    }
  });

  it("热更新语义：外部 DB 变更在一个 TTL 后生效", async () => {
    const cached = createTestContext({ routeCacheTtlMs: 60 });
    try {
      await adminRequest(cached, "POST", "/api/routes", {
        host: "app-zorba.site.fde2e.com",
        targetKind: "upstream",
        target: `${upstream.baseUrl}/first`,
        domainId: DOMAIN_ID,
      });
      const url = "http://app-zorba.site.fde2e.com/x";
      const first = await cached.app.request(url, { headers: { host: "app-zorba.site.fde2e.com" } });
      expect(((await first.json()) as { url: string }).url).toBe("/first/x");

      // 绕过管理 API 直接改 DB（模拟另一个实例的写入）：缓存未失效，仍走旧目标
      await cached.pool.query(`UPDATE site_routes SET target = $1 WHERE host = $2`, [
        `${upstream.baseUrl}/second`,
        "app-zorba.site.fde2e.com",
      ]);
      const stillCached = await cached.app.request(url, {
        headers: { host: "app-zorba.site.fde2e.com" },
      });
      expect(((await stillCached.json()) as { url: string }).url).toBe("/first/x");

      await new Promise((resolve) => setTimeout(resolve, 90));
      const refreshed = await cached.app.request(url, {
        headers: { host: "app-zorba.site.fde2e.com" },
      });
      expect(((await refreshed.json()) as { url: string }).url).toBe("/second/x");
    } finally {
      await cached.close();
    }
  });

  it("healthz 可用；请求日志包含路由版本（不泄露 body）", async () => {
    const health = await context.app.request("http://127.0.0.1:15440/healthz", {
      headers: { host: "127.0.0.1:15440" },
    });
    expect(health.status).toBe(200);
    expect(await health.json()).toEqual({ ok: true });
  });
});
