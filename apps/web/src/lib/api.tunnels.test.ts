// FDE2E Hive web —— 官方通道 API 客户端单测（URL/方法/载荷）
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

describe("tunnel API client", () => {
  it("createTunnel POST /api/tunnels", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ channel: { id: "c1" }, token: "tok", frpcToml: "x" }, 201),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await api.createTunnel({
      serviceSlug: "app",
      targetHost: "127.0.0.1",
      targetPort: 8788,
    });
    expect(result.token).toBe("tok");
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/tunnels");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({
      serviceSlug: "app",
      targetHost: "127.0.0.1",
      targetPort: 8788,
    });
  });

  it("tunnels GET 构造分页/状态/全库查询", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ total: 0, page: 1, pageSize: 20, items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    await api.tunnels({ page: 2, pageSize: 10, status: "active", all: true, userId: "u1" });
    const [url] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/tunnels?page=2&pageSize=10&status=active&all=true&userId=u1");
  });

  it("revokeTunnel DELETE /api/tunnels/:id", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: true, revoked: true, channel: {} }));
    vi.stubGlobal("fetch", fetchMock);
    await api.revokeTunnel("00000000-0000-4000-8000-000000000001");
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/tunnels/00000000-0000-4000-8000-000000000001");
    expect(init.method).toBe("DELETE");
  });
});
