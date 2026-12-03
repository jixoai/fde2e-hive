// FDE2E Hive web —— OIDC API 客户端契约单测（路径/方法/载荷/凭据）
import { afterEach, describe, expect, it, vi } from "vitest";

import { api } from "@/lib/api";

const fetchMock = vi.fn<typeof fetch>();

function jsonResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

function lastCall(): [string, RequestInit] {
  return fetchMock.mock.calls.at(-1) as [string, RequestInit];
}

describe("OIDC API client", () => {
  it("oauthConsents GET /api/oauth/consents", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    await api.oauthConsents();
    const [url, init] = lastCall();
    expect(url).toBe("/api/oauth/consents");
    expect(init.method ?? "GET").toBe("GET");
    expect(init.credentials).toBe("include");
  });

  it("adminOIDCClients GET /api/admin/oauth/clients", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ total: 0, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    await api.adminOIDCClients();
    const [url] = lastCall();
    expect(url).toBe("/api/admin/oauth/clients");
  });

  it("adminCreateOIDCClient POST 完整输入", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ client: {}, secret: "s" }));
    vi.stubGlobal("fetch", fetchMock);
    const input = {
      clientId: "echo-web",
      name: "Echo Web",
      kind: "public" as const,
      redirectUris: ["https://echo.example.com/callback"],
      postLogoutRedirectUris: [],
      scopes: ["openid", "profile"],
      requirePkce: true,
    };
    await api.adminCreateOIDCClient(input);
    const [url, init] = lastCall();
    expect(url).toBe("/api/admin/oauth/clients");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual(input);
  });

  it("adminUpdateOIDCClient PATCH 指定 clientId", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ client: {} }));
    vi.stubGlobal("fetch", fetchMock);
    await api.adminUpdateOIDCClient("echo-web", { disabled: false });
    const [url, init] = lastCall();
    expect(url).toBe("/api/admin/oauth/clients/echo-web");
    expect(init.method).toBe("PATCH");
    expect(JSON.parse(String(init.body))).toEqual({ disabled: false });
  });

  it("停用/轮换/撤销路径与动词", async () => {
    fetchMock.mockImplementation(() =>
      Promise.resolve(jsonResponse({ ok: true, client: {}, secret: "s" })),
    );
    vi.stubGlobal("fetch", fetchMock);

    await api.adminDisableOIDCClient("echo-web");
    expect(lastCall()[0]).toBe("/api/admin/oauth/clients/echo-web/disable");
    expect(lastCall()[1].method).toBe("POST");

    await api.adminRotateOIDCClientSecret("echo-web");
    expect(lastCall()[0]).toBe("/api/admin/oauth/clients/echo-web/rotate-secret");
    expect(lastCall()[1].method).toBe("POST");

    await api.oauthConsentRevoke("echo-web");
    expect(lastCall()[0]).toBe("/api/oauth/consents/echo-web");
    expect(lastCall()[1].method).toBe("DELETE");
  });

  it("路径参数做 URL 编码", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: true }));
    vi.stubGlobal("fetch", fetchMock);
    await api.oauthConsentRevoke("a b/c");
    expect(lastCall()[0]).toBe("/api/oauth/consents/a%20b%2Fc");
  });
});
