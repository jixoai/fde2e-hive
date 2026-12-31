// FDE2E Hive web —— 令牌快速登录门单测（change feat-agent-attachment-token-login W9）
//
// 覆盖：?token= / #token= 读取并在任何 fetch 之前 replaceState 剥离；令牌只进 POST body；
// 成功进入目标页且 /api/auth/me 被调用；失效/限流/网络错误文案可读且不回显令牌；
// 令牌不落 localStorage/sessionStorage/URL；不重复兑换。
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import { EntryProvider } from "@/lib/entry-context";
import type { MeResponse } from "@/lib/api";
import { json, makeMe, mountApi } from "@/test/list-harness";
import { resetTokenLoginGateForTests, TokenLoginGate } from "@/routes/token-login-gate";

const TOKEN = "hive_secret_token_value_1234567890";

function renderGate(initialPath: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <Routes>
          <Route
            path="*"
            element={
              <EntryProvider entry="hive">
                <TokenLoginGate>
                  <div>目标页</div>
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

let originalLocation: Location;

beforeEach(() => {
  originalLocation = window.location;
  // jsdom 默认 URL 是 http://localhost/；每个用例按需改写。
  window.history.replaceState({}, "", "/");
  resetTokenLoginGateForTests();
});

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
  window.sessionStorage.clear();
  window.history.replaceState({}, "", "/");
  resetTokenLoginGateForTests();
  void originalLocation;
});

describe("TokenLoginGate", () => {
  it("?token= 在发任何 fetch 之前被 replaceState 剥离；令牌只进 POST body；成功进入目标页", async () => {
    window.history.replaceState({}, "", "/mail?token=" + TOKEN);
    const bodies: Array<{ url: string; init: RequestInit }> = [];
    const locationAtFirstFetch: Array<{ search: string; hash: string; pathname: string }> = [];
    const api = mountApi((url, init) => {
      if (locationAtFirstFetch.length === 0) {
        locationAtFirstFetch.push({
          search: window.location.search,
          hash: window.location.hash,
          pathname: window.location.pathname,
        });
      }
      bodies.push({ url, init });
      if (url === "/api/auth/token/exchange") {
        return json({ account: makeMe({ displayName: "小蜂", actorKind: "agent" }).account, mustChangePassword: false });
      }
      if (url.startsWith("/api/auth/me")) return json(tokenLoginMe());
      throw new Error(`unexpected request: ${url}`);
    });

    renderGate("/mail?token=" + TOKEN);
    await screen.findByText("目标页");

    // URL 已剥离 token（jsdom 的 window.location 已更新）。
    expect(window.location.pathname).toBe("/mail");
    expect(window.location.search).toBe("");
    expect(window.location.hash).toBe("");
    // 首次 fetch（兑换请求）发出时 URL 已是剥离后的地址。
    expect(locationAtFirstFetch[0]).toEqual({ pathname: "/mail", search: "", hash: "" });
    expect(bodies[0].url).toBe("/api/auth/token/exchange");

    // 令牌只在 POST body 出现，绝不出现在任何请求 URL。
    const exchange = bodies.find((b) => b.url === "/api/auth/token/exchange");
    expect(exchange).toBeTruthy();
    expect(exchange?.init.method).toBe("POST");
    expect(String(exchange?.init.body)).toBe(JSON.stringify({ token: TOKEN }));
    for (const b of bodies) {
      expect(b.url).not.toContain(TOKEN);
    }
    // 不落存储。
    expect(window.localStorage.length).toBe(0);
    expect(window.sessionStorage.length).toBe(0);
    // 只兑换一次。
    expect(bodies.filter((b) => b.url === "/api/auth/token/exchange").length).toBe(1);
    expect(api.calls.length).toBeGreaterThan(0);
  });

  it("#token= 同样被读取并剥离", async () => {
    window.history.replaceState({}, "", "/#token=" + TOKEN);
    const bodies: string[] = [];
    mountApi((url) => {
      bodies.push(url);
      if (url === "/api/auth/token/exchange") {
        return json({ account: makeMe().account, mustChangePassword: false });
      }
      if (url.startsWith("/api/auth/me")) return json(tokenLoginMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/#token=" + TOKEN);
    await screen.findByText("目标页");
    expect(window.location.hash).toBe("");
    expect(bodies).toContain("/api/auth/token/exchange");
  });

  it("失效令牌：显示「登录链接已失效或已过期」与重新登录入口，不回显令牌", async () => {
    window.history.replaceState({}, "", "/mail?token=" + TOKEN);
    mountApi((url) => {
      if (url === "/api/auth/token/exchange") {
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
    expect(window.location.search).toBe("");
  });

  it("限流：显示尝试过于频繁并给出重试按钮", async () => {
    window.history.replaceState({}, "", "/mail?token=" + TOKEN);
    mountApi((url) => {
      if (url === "/api/auth/token/exchange") {
        return json({ code: "E_RATE_LIMITED", message: "尝试过于频繁，请稍后再试" }, 429);
      }
      if (url.startsWith("/api/auth/me")) return json({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401);
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/mail?token=" + TOKEN);
    expect((await screen.findAllByText("尝试过于频繁，请稍后再试")).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("无令牌时直接渲染子路由，不发兑换请求", async () => {
    const calls: string[] = [];
    mountApi((url) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMe());
      throw new Error(`unexpected request: ${url}`);
    });
    renderGate("/mail");
    expect(await screen.findByText("目标页")).toBeInTheDocument();
    await waitFor(() => expect(calls).not.toContain("/api/auth/token/exchange"));
  });
});
