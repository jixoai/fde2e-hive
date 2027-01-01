// FDE2E Hive web —— API 客户端单测（错误信封 / 429 Retry-After / 401 判定 / cookie 凭据）
import { afterEach, describe, expect, it, vi } from "vitest";

import { ApiError, api, apiFetch, isUnauthenticated } from "@/lib/api";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";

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

  it("URL 令牌模式：apiFetch 自动注入 X-Hive-Token，tokenValidate 走 GET /api/auth/token/validate 且令牌不在 URL/body", async () => {
    setActiveUrlToken("tok-tab-a");
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ account: { id: "a1", displayName: "小蜂", username: "agt" }, mustChangePassword: false, tokenLogin: true, audience: "hive" }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await api.tokenValidate();
    expect(result.tokenLogin).toBe(true);
    expect(result.audience).toBe("hive");
    const [url, init] = fetchMock.mock.calls.at(-1) as [string, RequestInit];
    expect(url).toBe("/api/auth/token/validate");
    expect(init.method ?? "GET").toBe("GET");
    expect(init.body).toBeUndefined();
    expect(new Headers(init.headers).get("X-Hive-Token")).toBe("tok-tab-a");
    expect(url).not.toContain("tok-tab-a");
    expect(JSON.stringify(init)).not.toContain("tok-tab-a");
    resetUrlTokenForTests();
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
      await api.login({ identifier: "a", password: "b" });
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

  it("uploadAvatar：PUT 原始 WebP Blob 且显式 Content-Type 不被 JSON 覆盖", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        ok: true,
        avatarUrl: "/api/avatars/u-self",
        avatarUpdatedAt: "2026-12-31T10:00:00.000Z",
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const blob = new Blob([new Uint8Array(1024)], { type: "image/webp" });
    const result = await api.uploadAvatar(blob);
    expect(result.avatarUrl).toBe("/api/avatars/u-self");
    const [url, init] = fetchMock.mock.calls.at(-1) as [string, RequestInit];
    expect(url).toBe("/api/me/avatar");
    expect(init.method).toBe("PUT");
    expect(init.body).toBe(blob);
    const headers = new Headers(init.headers);
    expect(headers.get("Content-Type")).toBe("image/webp");
    expect(headers.get("Accept")).toBe("application/json");
  });

  it("removeAvatar：DELETE /api/me/avatar 返回 null 头像字段", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ ok: true, avatarUrl: null, avatarUpdatedAt: null }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await api.removeAvatar();
    expect(result).toEqual({ ok: true, avatarUrl: null, avatarUpdatedAt: null });
    const [url, init] = fetchMock.mock.calls.at(-1) as [string, RequestInit];
    expect(url).toBe("/api/me/avatar");
    expect(init.method).toBe("DELETE");
  });
});

describe("accounts 多账户与授权端点", () => {
  it("myAccounts：GET /api/auth/accounts 解析 {items}", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({
        items: [{ accountId: "a1", username: "alice", displayName: "Alice", active: true }],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    const result = await api.myAccounts();
    expect(result.items).toEqual([
      { accountId: "a1", username: "alice", displayName: "Alice", active: true },
    ]);
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/accounts");
    expect(init.credentials).toBe("include");
  });

  it("switchAccount：POST /api/auth/switch {accountId}", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: true }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(api.switchAccount("a2")).resolves.toEqual({ ok: true });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/switch");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ accountId: "a2" });
  });

  it("ssoConsent：POST /api/auth/sso/consent {redirectTo} → {ssoCode}", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ssoCode: "sso-1" }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(api.ssoConsent("https://hive.fde2e.com/users")).resolves.toEqual({
      ssoCode: "sso-1",
    });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/sso/consent");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ redirectTo: "https://hive.fde2e.com/users" });
  });

  it("ssoConsentDeny：POST /api/auth/sso/consent/deny {redirectTo} → {ok:true}", async () => {
    fetchMock.mockResolvedValueOnce(jsonResponse({ ok: true }));
    vi.stubGlobal("fetch", fetchMock);
    await expect(api.ssoConsentDeny("https://hive.fde2e.com/users")).resolves.toEqual({ ok: true });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/sso/consent/deny");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ redirectTo: "https://hive.fde2e.com/users" });
  });

  it("旧 sso 签发方法已删除：api 的 sso 方法仅剩 exchange / consent / consentDeny", () => {
    expect(Object.keys(api).filter((key) => key.startsWith("sso")).sort()).toEqual([
      "ssoConsent",
      "ssoConsentDeny",
      "ssoExchange",
    ]);
  });
});

describe("用户订单 API（/api/me/orders）", () => {
  afterEach(() => {
    fetchMock.mockReset();
  });

  it("myOrders：GET /api/me/orders，limit/offset 用 URLSearchParams 编码；不传参数时无查询串", async () => {
    fetchMock.mockResolvedValueOnce(
      jsonResponse({ items: [], total: 0, limit: 20, offset: 0 }),
    );
    vi.stubGlobal("fetch", fetchMock);

    await api.myOrders({ limit: 20, offset: 40 });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/me/orders?limit=20&offset=40");
    expect(init.method ?? "GET").toBe("GET");
    expect(init.credentials).toBe("include");

    fetchMock.mockResolvedValueOnce(
      jsonResponse({ items: [], total: 0, limit: 20, offset: 0 }),
    );
    await api.myOrders();
    expect(fetchMock.mock.calls[1][0]).toBe("/api/me/orders");

    fetchMock.mockResolvedValueOnce(
      jsonResponse({ items: [], total: 0, limit: 20, offset: 0 }),
    );
    await api.myOrders({ offset: 20 });
    expect(fetchMock.mock.calls[2][0]).toBe("/api/me/orders?offset=20");
  });

  it("cancelMyOrder：POST /api/me/orders/:id/cancel（id 编码），返回 { order }", async () => {
    const order = {
      id: "ro/1",
      productId: "prod-1",
      productName: "100 积分",
      productCategory: "chat-points",
      creditsCents: 10000,
      priceCents: 1000,
      status: "cancelled",
      createdAt: "2026-12-31T06:08:00.000Z",
      canCancel: false,
      canPay: false,
    };
    fetchMock.mockResolvedValueOnce(jsonResponse({ order }));
    vi.stubGlobal("fetch", fetchMock);

    const result = await api.cancelMyOrder("ro/1");
    expect(result).toEqual({ order });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/me/orders/ro%2F1/cancel");
    expect(init.method).toBe("POST");
    expect(init.credentials).toBe("include");
  });

  it("错误映射：409 E_CONFLICT / 404 E_NOT_FOUND 映射为 ApiError（code/status/message）", async () => {
    vi.stubGlobal("fetch", fetchMock);

    fetchMock.mockResolvedValueOnce(
      jsonResponse({ code: "E_CONFLICT", message: "充值订单已支付，正在入账，不能取消" }, 409),
    );
    await expect(api.cancelMyOrder("ro-1")).rejects.toMatchObject({
      name: "ApiError",
      code: "E_CONFLICT",
      status: 409,
      message: "充值订单已支付，正在入账，不能取消",
    });

    fetchMock.mockResolvedValueOnce(
      jsonResponse({ code: "E_NOT_FOUND", message: "订单不存在" }, 404),
    );
    await expect(api.cancelMyOrder("ro-2")).rejects.toMatchObject({
      name: "ApiError",
      code: "E_NOT_FOUND",
      status: 404,
      message: "订单不存在",
    });

    fetchMock.mockResolvedValueOnce(
      jsonResponse({ code: "E_FORBIDDEN", message: "用户订单仅支持浏览器会话" }, 403),
    );
    await expect(api.myOrders({ limit: 20 })).rejects.toMatchObject({
      name: "ApiError",
      code: "E_FORBIDDEN",
      status: 403,
    });
  });
});
