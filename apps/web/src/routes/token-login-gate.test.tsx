// FDE2E Hive web —— URL 令牌登录门单测（change feat-token-in-url-auth）
//
// 覆盖：?token= / #token= 读取后令牌保留在地址栏（首个 fetch 前地址栏仍有 ?token=）；
// 校验请求是 GET /api/auth/token/validate 且令牌只在 X-Hive-Token 头，绝不出现在请求
// URL/查询/body；成功后 /api/auth/me 也带头且地址栏保留 ?token=；SPA 内导航后地址栏保留
// 令牌并保留其它 query/hash；出错/限流/重试；无令牌时不调校验、不带头；不落
// localStorage/sessionStorage/history state；重新登录清本标签令牌；不重复校验。
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor, fireEvent } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useNavigate } from "react-router";

import { EntryProvider } from "@/lib/entry-context";
import type { MeResponse } from "@/lib/api";
import { json, makeMe, mountApi } from "@/test/list-harness";
import { getActiveUrlToken } from "@/lib/url-token";
import { resetTokenLoginGateForTests, TokenLoginGate } from "@/routes/token-login-gate";

const TOKEN = "hive_secret_token_value_1234567890";

type Captured = { url: string; init: RequestInit; headerToken: string | null; body: string | null };

function capture(bodies: Captured[], url: string, init: RequestInit) {
  const headers = new Headers(init.headers);
  bodies.push({
    url,
    init,
    headerToken: headers.get("X-Hive-Token"),
    body: typeof init.body === "string" ? init.body : null,
  });
}

function NavButton() {
  const navigate = useNavigate();
  return (
    <button type="button" onClick={() => navigate("/mailboxes?tab=2#top")}>
      去邮箱
    </button>
  );
}

function renderGate(initialPath: string, options: { entry?: "hive" | "accounts"; withNav?: boolean } = {}) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  const entry = options.entry ?? "hive";
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <Routes>
          <Route
            path="*"
            element={
              <EntryProvider entry={entry}>
                <TokenLoginGate>
                  <div>目标页</div>
                  {options.withNav ? <NavButton /> : null}
                </TokenLoginGate>
              </EntryProvider>
            }
          />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function tokenLoginMe(): MeResponse {
  const me = makeMe({ displayName: "小蜂", actorKind: "agent" });
  me.tokenLogin = true;
  return me;
}

function validateOk() {
  return json({
    account: makeMe({ displayName: "小蜂", actorKind: "agent" }).account,
    mustChangePassword: false,
    tokenLogin: true,
    audience: "hive",
  });
}

beforeEach(() => {
  window.history.replaceState({}, "", "/");
  resetTokenLoginGateForTests();
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
  window.sessionStorage.clear();
  window.history.replaceState({}, "", "/");
  resetTokenLoginGateForTests();
});

describe("TokenLoginGate", () => {
  it("?token= 保留在地址栏；校验为 GET /api/auth/token/validate 且令牌只在 X-Hive-Token 头；成功进入目标页", async () => {
    window.history.replaceState({}, "", "/mail?token=" + TOKEN);
    const bodies: Captured[] = [];
    const locationAtFirstFetch: Array<{ search: string; pathname: string }> = [];
    mountApi((url, init) => {
      if (locationAtFirstFetch.length === 0) {
        locationAtFirstFetch.push({ search: window.location.search, pathname: window.location.pathname });
      }
      capture(bodies, url, init);
      if (url === "/api/auth/token/validate") return validateOk();
      if (url.startsWith("/api/auth/me")) return json(tokenLoginMe());
      throw new Error(`unexpected request: ${url}`);
    });

    renderGate("/mail?token=" + TOKEN);
    await screen.findByText("目标页");

    // 地址栏保留 token（首个 fetch 发出时仍是 ?token=）。
    expect(locationAtFirstFetch[0]).toEqual({ pathname: "/mail", search: "?token=" + TOKEN });
    expect(window.location.pathname).toBe("/mail");
    expect(window.location.search).toBe("?token=" + TOKEN);

    const validate = bodies.find((b) => b.url === "/api/auth/token/validate");
    expect(validate).toBeTruthy();
    expect(validate?.init.method ?? "GET").toBe("GET");
    expect(validate?.headerToken).toBe(TOKEN);
    expect(validate?.body).toBeNull();
    // 令牌绝不出现在任何请求 URL 查询或 body。
    for (const b of bodies) {
      expect(b.url).not.toContain(TOKEN);
      expect(String(b.body ?? "")).not.toContain(TOKEN);
    }
    // 所有请求都带 X-Hive-Token 头（含 /api/auth/me）。
    for (const b of bodies) {
      expect(b.headerToken).toBe(TOKEN);
    }
    // 不落存储；令牌不进 history state。
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);
    expect(JSON.stringify(window.history.state ?? {})).not.toContain(TOKEN);
    // 只校验一次。
    expect(bodies.filter((b) => b.url === "/api/auth/token/validate").length).toBe(1);
    expect(getActiveUrlToken()).toBe(TOKEN);
  });

  it("#token= 同样被读取，地址栏 hash 保留", async () => {
    window.history.replaceState({}, "", "/#token=" + TOKEN);
    const bodies: Captured[] = [];
    mountApi((url, init) => {
      capture(bodies, url, init);
      if (url === "/api/auth/token/validate") return validateOk();
      if (url.startsWith("/api/auth/me")) return json(tokenLoginMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/#token=" + TOKEN);
    await screen.findByText("目标页");
    expect(window.location.hash).toBe("#token=" + TOKEN);
    expect(bodies.some((b) => b.url === "/api/auth/token/validate" && b.headerToken === TOKEN)).toBe(true);
  });

  it("#token= 保持在 hash 中，不被补成双份 query", async () => {
    window.history.replaceState({}, "", "/#token=" + TOKEN);
    mountApi((url) => {
      if (url === "/api/auth/token/validate") return validateOk();
      if (url.startsWith("/api/auth/me")) return json(tokenLoginMe());
      return json({});
    });
    renderGate("/#token=" + TOKEN);
    await screen.findByText("目标页");
    // 校验成功后的地址栏保留 effect：hash 已带 token 时不追加 query。
    expect(window.location.search).toBe("");
    expect(window.location.hash).toBe("#token=" + TOKEN);
  });

  it("SPA 内导航后地址栏保留 ?token= 并保留其它 query/hash", async () => {
    // jsdom URL 从 "/" 起，初始 entry 带 token；模拟内部导航去 /mailboxes?tab=2#top。
    window.history.replaceState({}, "", "/users?token=" + TOKEN);
    mountApi((url) => {
      if (url === "/api/auth/token/validate") return validateOk();
      if (url.startsWith("/api/auth/me")) return json(tokenLoginMe());
      return json({});
    });
    renderGate("/users?token=" + TOKEN, { withNav: true });
    await screen.findByText("目标页");
    // 用真实 location 驱动：直接改地址栏模拟导航（MemoryRouter 与 window.location 独立）。
    window.history.replaceState(window.history.state, "", "/mailboxes?tab=2#top");
    fireEvent.click(screen.getByRole("button", { name: "去邮箱" }));
    await waitFor(() => {
      expect(window.location.pathname).toBe("/mailboxes");
    });
    await waitFor(() => {
      expect(window.location.search).toContain("tab=2");
      expect(window.location.search).toContain("token=" + TOKEN);
      expect(window.location.hash).toBe("#top");
    });
  });

  it("失效令牌：显示「登录链接已失效或已过期」与重新登录入口，文案不回显令牌", async () => {
    window.history.replaceState({}, "", "/mail?token=" + TOKEN);
    mountApi((url) => {
      if (url === "/api/auth/token/validate") {
        return json({ code: "E_INVALID_CREDENTIALS", message: "登录链接已失效或已过期" }, 401);
      }
      if (url.startsWith("/api/auth/me")) {
        return json({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/mail?token=" + TOKEN);
    expect((await screen.findAllByText("登录链接已失效或已过期")).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "重新登录" })).toBeInTheDocument();
    expect(document.body.textContent).not.toContain(TOKEN);
    // 不剥离地址栏令牌（用户可刷新/复制重试）
    expect(window.location.search).toBe("?token=" + TOKEN);
  });

  it("重新登录：清除本标签令牌并跳登录页", async () => {
    window.history.replaceState({}, "", "/mail?token=" + TOKEN);
    mountApi((url) => {
      if (url === "/api/auth/token/validate") {
        return json({ code: "E_INVALID_CREDENTIALS", message: "登录链接已失效或已过期" }, 401);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/mail?token=" + TOKEN, { entry: "accounts" });
    await screen.findAllByText("登录链接已失效或已过期");
    fireEvent.click(screen.getByRole("button", { name: "重新登录" }));
    // 清本标签令牌并退出令牌模式，渲染登录路由子页。
    await waitFor(() => expect(getActiveUrlToken()).toBeNull());
    expect(await screen.findByText("目标页")).toBeInTheDocument();
  });

  it("限流：显示尝试过于频繁并给出重试按钮（重试再次调用校验端点）", async () => {
    window.history.replaceState({}, "", "/mail?token=" + TOKEN);
    let validateCalls = 0;
    mountApi((url) => {
      if (url === "/api/auth/token/validate") {
        validateCalls += 1;
        return json({ code: "E_RATE_LIMITED", message: "尝试过于频繁，请稍后再试" }, 429);
      }
      if (url.startsWith("/api/auth/me")) return json({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401);
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/mail?token=" + TOKEN);
    expect((await screen.findAllByText("尝试过于频繁，请稍后再试")).length).toBeGreaterThan(0);
    const retry = screen.getByRole("button", { name: "重试" });
    expect(retry).toBeInTheDocument();
    fireEvent.click(retry);
    await waitFor(() => expect(validateCalls).toBe(2));
  });

  it("无令牌时直接渲染子路由，不发校验请求也不注入 X-Hive-Token", async () => {
    const calls: Array<{ url: string; headerToken: string | null }> = [];
    mountApi((url, init) => {
      calls.push({ url, headerToken: new Headers(init.headers).get("X-Hive-Token") });
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/mail");
    expect(await screen.findByText("目标页")).toBeInTheDocument();
    await waitFor(() => expect(calls.some((c) => c.url === "/api/auth/token/validate")).toBe(false));
    for (const c of calls) expect(c.headerToken).toBeNull();
  });
});
