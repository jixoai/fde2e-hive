import { afterAll, beforeAll, beforeEach, describe, expect, it } from "vitest";
import {
  adminRequest,
  createTestContext,
  resetSiteDatabase,
  startUpstream,
  type TestContext,
  type UpstreamServer,
} from "./helpers.ts";

const HOST = "chat-channel.site.fde2e.com";

describe("channel 路由（Host 保真 / 流式代理）", () => {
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
      targetKind: "channel",
      target,
      domainId: null,
    });
    if (response.status !== 201) throw new Error(`注册失败 ${response.status}: ${await response.text()}`);
  }

  function request(
    path: string,
    options: { method?: string; body?: string; headers?: Record<string, string> } = {},
  ) {
    return context.app.request(`http://${HOST}${path}`, {
      method: options.method ?? "GET",
      headers: {
        host: HOST,
        ...(options.body ? { "content-type": "application/json" } : {}),
        ...options.headers,
      },
      body: options.body,
    });
  }

  it("Host 保真：frps vhost 收到原始站点 Host（不是目标 host）", async () => {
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
    // 关键断言：channel 分支不改写 Host（upstream 分支才改写为目标 host）
    expect(payload.host).toBe(HOST);
    expect(payload.forwardedHost).toBe(HOST);
    expect(payload.forwardedFor).toContain("203.0.113.9");
    expect(response.headers.get("x-site-route-version")).toBe("1");
    expect(upstream.requests.length).toBe(before + 1);
  });

  it("upstream 路由仍改写 Host（既有行为不回归）", async () => {
    const upstreamHost = "app-zeta.site.fde2e.com";
    await adminRequest(context, "POST", "/api/routes", {
      host: upstreamHost,
      targetKind: "upstream",
      target: upstream.baseUrl,
      domainId: null,
    });
    const response = await context.app.request(`http://${upstreamHost}/`, {
      method: "GET",
      headers: { host: upstreamHost },
    });
    expect(response.status).toBe(200);
    const payload = (await response.json()) as { host: string };
    expect(payload.host).toBe(new URL(upstream.baseUrl).host);
  });

  it("channel 上游不可达 → 502 品牌页", async () => {
    await register("http://127.0.0.1:15441/");
    const response = await request("/");
    expect(response.status).toBe(502);
    expect(await response.text()).toContain("FDE2E");
  });

  it("channel 吊销后立即 404", async () => {
    await register(upstream.baseUrl);
    expect((await request("/")).status).toBe(200);
    const revoked = await adminRequest(context, "DELETE", `/api/routes/${encodeURIComponent(HOST)}`);
    expect(revoked.status).toBe(200);
    const after = await request("/");
    expect(after.status).toBe(404);
    expect(await after.text()).toContain("站点未开通");
  });
});
