// FDE2E Hive web —— API 客户端单测（错误信封 / 429 Retry-After / 401 判定 / cookie 凭据）
import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError, api, apiFetch, isUnauthenticated } from "@/lib/api";

const fetchMock = vi.fn<typeof fetch>();

function jsonResponse(body: unknown, status = 200, headers: Record<string, string> = {}): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json", ...headers },
  });
}

describe("apiFetch", () => {
  afterEach(() => {
    fetchMock.mockReset();
  });

  it("成功响应解析为 JSON，并带上 cookie 凭据", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ mode: "open" }));
    vi.stubGlobal("fetch", fetchMock);
    const result = await apiFetch<{ mode: string }>("/api/auth/registration-policy");
    expect(result).toEqual({ mode: "open" });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/registration-policy");
    expect(init.credentials).toBe("include");
  });

  it("错误信封映射为 ApiError（code/message/status）", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ code: "E_USERNAME_TAKEN", message: "该用户名已被占用，请更换" }, 409),
    );
    vi.stubGlobal("fetch", fetchMock);
    const promise = api.registerOpen({ username: "taken", password: "correct-horse-battery" });
    await expect(promise).rejects.toMatchObject({
      name: "ApiError",
      code: "E_USERNAME_TAKEN",
      status: 409,
      message: "该用户名已被占用，请更换",
    });
  });

  it("429 解析 Retry-After 秒数", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ code: "E_RATE_LIMITED", message: "请求过于频繁，请稍后再试" }, 429, {
        "Retry-After": "42",
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    try {
      await api.login({ identifier: "a", password: "b", loginType: "user" });
      expect.unreachable("应抛出");
    } catch (error) {
      expect(error).toBeInstanceOf(ApiError);
      const apiError = error as ApiError;
      expect(apiError.code).toBe("E_RATE_LIMITED");
      expect(apiError.retryAfterSec).toBe(42);
    }
  });

  it("401 判定为未登录", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401),
    );
    vi.stubGlobal("fetch", fetchMock);
    try {
      await api.me();
      expect.unreachable("应抛出");
    } catch (error) {
      expect(isUnauthenticated(error)).toBe(true);
    }
  });

  it("非 JSON 错误体回退为状态码文案", async () => {
    fetchMock.mockResolvedValueOnce(new Response("bad gateway", { status: 502 }));
    vi.stubGlobal("fetch", fetchMock);
    try {
      await api.me();
      expect.unreachable("应抛出");
    } catch (error) {
      expect(error).toBeInstanceOf(ApiError);
      expect((error as ApiError).status).toBe(502);
      expect((error as ApiError).message).toContain("502");
    }
  });
});
