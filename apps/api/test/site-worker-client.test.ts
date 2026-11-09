import { createSiteWorkerClient, ServiceNotConfiguredError, SiteWorkerRequestError } from "../src/domain/siteWorker.ts";
import {
  SERVICE_SIGN_HEADER,
  SERVICE_TS_HEADER,
  verifyServiceRequest,
} from "@fde2e-hive/shared";
import { describe, expect, it, vi } from "vitest";

const SECRET = "{{SECRET_2m4x9kqa}}";

function config(overrides: Record<string, unknown> = {}) {
  return {
    serviceSecret: SECRET,
    siteWorkerUrl: "http://127.0.0.1:15440",
    siteWorkerTimeoutMs: 1000,
    ...overrides,
  };
}

describe("hive → site-worker 服务客户端（HMAC）", () => {
  it("upsert 使用正确签名（method/path/body hash/ts 可被服务端复算）", async () => {
    const fetchMock = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      const requestPath = new URL(String(url)).pathname;
      const headers = new Headers(init?.headers);
      const body = String(init?.body ?? "");
      const verified = verifyServiceRequest({
        secret: SECRET,
        method: init?.method ?? "GET",
        path: requestPath,
        body,
        timestampHeader: headers.get(SERVICE_TS_HEADER),
        signatureHeader: headers.get(SERVICE_SIGN_HEADER),
      });
      expect(verified.ok).toBe(true);
      expect(JSON.parse(body)).toEqual({
        host: "app-alice.site.fde2e.com",
        targetKind: "upstream",
        target: "http://127.0.0.1:8080",
        domainId: null,
      });
      return new Response(
        JSON.stringify({
          route: {
            host: "app-alice.site.fde2e.com",
            targetKind: "upstream",
            target: "http://127.0.0.1:8080",
            status: "active",
            version: 1,
            domainId: null,
            createdAt: new Date().toISOString(),
            updatedAt: new Date().toISOString(),
            revokedAt: null,
          },
        }),
        { status: 201, headers: { "content-type": "application/json" } },
      );
    });
    const client = createSiteWorkerClient(config(), fetchMock as unknown as typeof fetch);
    const route = await client.upsertRoute({
      host: "app-alice.site.fde2e.com",
      targetKind: "upstream",
      target: "http://127.0.0.1:8080",
    });
    expect(route.host).toBe("app-alice.site.fde2e.com");
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });

  it("GET 列表签名 path 含查询串；DELETE 签名 host 路径", async () => {
    const seen: string[] = [];
    const fetchMock = vi.fn(async (url: string | URL | Request, init?: RequestInit) => {
      const parsed = new URL(String(url));
      seen.push(`${init?.method} ${parsed.pathname}${parsed.search}`);
      const headers = new Headers(init?.headers);
      const verified = verifyServiceRequest({
        secret: SECRET,
        method: init?.method ?? "GET",
        path: `${parsed.pathname}${parsed.search}`,
        body: String(init?.body ?? ""),
        timestampHeader: headers.get(SERVICE_TS_HEADER),
        signatureHeader: headers.get(SERVICE_SIGN_HEADER),
      });
      expect(verified.ok).toBe(true);
      return new Response(
        JSON.stringify(
          init?.method === "DELETE"
            ? { ok: true, revoked: true, route: null }
            : { items: [] },
        ),
        { status: 200, headers: { "content-type": "application/json" } },
      );
    });
    const client = createSiteWorkerClient(config(), fetchMock as unknown as typeof fetch);
    await client.listRoutes({ status: "active", host: "app-alice.site.fde2e.com" });
    await client.revokeRoute("app-alice.site.fde2e.com");
    expect(seen[0]).toBe(
      "GET /api/routes?status=active&host=app-alice.site.fde2e.com",
    );
    expect(seen[1]).toBe("DELETE /api/routes/app-alice.site.fde2e.com");
  });

  it("未配置 SERVICE_SECRET → ServiceNotConfiguredError", async () => {
    const client = createSiteWorkerClient(config({ serviceSecret: null }));
    await expect(
      client.upsertRoute({
        host: "app-alice.site.fde2e.com",
        targetKind: "upstream",
        target: "http://127.0.0.1:8080",
      }),
    ).rejects.toBeInstanceOf(ServiceNotConfiguredError);
  });

  it("非 2xx → SiteWorkerRequestError（保留 code/status）；网络失败 → status 0", async () => {
    const conflictFetch = vi.fn(async () =>
      new Response(JSON.stringify({ code: "E_ROUTE_CONFLICT", message: "冲突" }), {
        status: 409,
        headers: { "content-type": "application/json" },
      }),
    );
    const client = createSiteWorkerClient(
      config(),
      conflictFetch as unknown as typeof fetch,
    );
    await expect(
      client.upsertRoute({
        host: "app-alice.site.fde2e.com",
        targetKind: "upstream",
        target: "http://127.0.0.1:8080",
      }),
    ).rejects.toMatchObject({ status: 409, code: "E_ROUTE_CONFLICT" });

    const failingFetch = vi.fn(async () => {
      throw new Error("ECONNREFUSED");
    });
    const failingClient = createSiteWorkerClient(
      config(),
      failingFetch as unknown as typeof fetch,
    );
    await expect(
      failingClient.revokeRoute("app-alice.site.fde2e.com"),
    ).rejects.toMatchObject({ status: 0, code: "E_UNAVAILABLE" });
    expect(new SiteWorkerRequestError(0, "E_UNAVAILABLE", "x").status).toBe(0);
  });
});
