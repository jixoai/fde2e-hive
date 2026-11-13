// FDE2E Hive web —— 我的 WebRTC API 客户端单测（URL/方法/凭据）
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

describe("webrtc API client", () => {
  it("webrtcIce GET /api/webrtc/ice（无参数、带 cookie 凭据）", async () => {
    const quota = {
      bandwidthKbps: 2000,
      accountBandwidthKbps: 20000,
      allocatedKbps: 4000,
      availableKbps: 14000,
      activeCredentials: 1,
    };
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        iceServers: [{ urls: ["stun:webrtc.fde2e.com:3478"] }],
        ttl: 3600,
        expiresAt: "2026-11-09T09:00:00.000Z",
        quota,
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await api.webrtcIce();
    expect(result.ttl).toBe(3600);
    /* 带宽是唯一限制：不再有 used/limit/concurrent* 字段。 */
    expect(result.quota).toEqual(quota);

    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/webrtc/ice");
    expect(init.method ?? "GET").toBe("GET");
    expect(init.credentials).toBe("include");
  });
});
