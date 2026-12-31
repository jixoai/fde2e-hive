// FDE2E Hive web —— /authorize 授权确认页单测
// 覆盖：标题与权限项；只有点击「允许」才 POST consent 并整页回跳（附 sso_code）；
// 渲染后不自动调用 consent；「取消」→ POST deny → hive /login?auth=denied；
// 403/400 可读错误不跳转；redirectTo 无效错误态；切换账号/使用其他账号登录链接。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { AuthorizePage } from "@/routes/authorize-page";
import { EntryProvider } from "@/lib/entry-context";
import { makeMe } from "@/test/list-harness";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const TARGET = "https://hive.fde2e.com/users?x=1";

function LocationStub({ label }: { label: string }) {
  const location = useLocation();
  return <div>{`${label}:${location.pathname}${location.search}`}</div>;
}

function renderPage(options: {
  path?: string;
  consent?: (init: RequestInit) => Response;
  deny?: (init: RequestInit) => Response;
}) {
  const me = makeMe({ id: "acc-a", username: "alice", displayName: "Alice" });
  const calls: Array<{ url: string; init: RequestInit }> = [];
  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    const url =
      typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const requestInit = (init ?? {}) as RequestInit;
    calls.push({ url, init: requestInit });
    if (url === "/api/auth/me") return json(me);
    if (url === "/api/auth/sso/consent") {
      return options.consent ? options.consent(requestInit) : json({ ssoCode: "sso-abc" });
    }
    if (url === "/api/auth/sso/consent/deny") {
      return options.deny ? options.deny(requestInit) : json({ ok: true });
    }
    return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="accounts">
        <MemoryRouter initialEntries={[options.path ?? `/authorize?redirectTo=${encodeURIComponent(TARGET)}`]}>
          <Routes>
            <Route path="/authorize" element={<AuthorizePage />} />
            <Route path="/switch-account" element={<LocationStub label="switch-account" />} />
            <Route path="/login" element={<LocationStub label="login" />} />
            <Route path="/" element={<LocationStub label="home" />} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
  return { calls };
}

afterEach(() => {
  vi.unstubAllGlobals();
  externalNav.assign.mockReset();
  externalNav.replace.mockReset();
});

describe("AuthorizePage", () => {
  it("渲染标题、当前授权账户与权限项", async () => {
    renderPage({});
    expect(await screen.findByText("授权 Hive 使用你的 FDE2E 账号")).toBeInTheDocument();
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(screen.getByText("当前授权账户")).toBeInTheDocument();
    expect(screen.getByText("查看你的名字与用户名")).toBeInTheDocument();
    expect(screen.getByText("以这个账号登录 Hive 管理端")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "允许" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "取消" })).toBeInTheDocument();
  });

  it("不点击「允许」不调用 consent（渲染后无自动签发）", async () => {
    const { calls } = renderPage({});
    expect(await screen.findByText("授权 Hive 使用你的 FDE2E 账号")).toBeInTheDocument();
    expect(calls.some(({ url }) => url.includes("/sso/consent"))).toBe(false);
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("点击「允许」→ POST /api/auth/sso/consent {redirectTo} → 整页回跳附 sso_code", async () => {
    const { calls } = renderPage({});
    fireEvent.click(await screen.findByRole("button", { name: "允许" }));
    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://hive.fde2e.com/users?x=1&sso_code=sso-abc",
    );
    const consentCall = calls.find(({ url }) => url === "/api/auth/sso/consent");
    expect(consentCall?.init.method).toBe("POST");
    expect(JSON.parse(String(consentCall?.init.body))).toEqual({ redirectTo: TARGET });
  });

  it("「取消」→ POST /api/auth/sso/consent/deny {redirectTo} → 回 hive 登录页 ?auth=denied", async () => {
    const { calls } = renderPage({});
    fireEvent.click(await screen.findByRole("button", { name: "取消" }));
    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    expect(externalNav.assign).toHaveBeenCalledWith("https://hive.fde2e.com/login?auth=denied");
    const denyCall = calls.find(({ url }) => url === "/api/auth/sso/consent/deny");
    expect(denyCall?.init.method).toBe("POST");
    expect(JSON.parse(String(denyCall?.init.body))).toEqual({ redirectTo: TARGET });
    expect(calls.some(({ url }) => url === "/api/auth/sso/consent")).toBe(false);
  });

  it("403（非 internal 账号）→ 显示「当前账号不能进入 Hive 管理端」，不跳转", async () => {
    renderPage({
      consent: () => json({ code: "E_FORBIDDEN", message: "当前账号不能进入 Hive 管理端" }, 403),
    });
    fireEvent.click(await screen.findByRole("button", { name: "允许" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(screen.getByText("当前账号不能进入 Hive 管理端")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
    // 失败后可重试（按钮恢复可用）
    expect(screen.getByRole("button", { name: "允许" })).toBeEnabled();
  });

  it("400 → 显示「授权链接无效或已过期，请重新登录」，不跳转", async () => {
    renderPage({
      consent: () => json({ code: "E_VALIDATION", message: "redirectTo 不合法" }, 400),
    });
    fireEvent.click(await screen.findByRole("button", { name: "允许" }));
    expect(await screen.findByText("授权链接无效或已过期，请重新登录")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("redirectTo 缺失或非法（外部站点）→ 授权请求无效错误态 + 返回首页", async () => {
    renderPage({ path: "/authorize" });
    expect(await screen.findByText("授权请求无效")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "返回首页" })).toHaveAttribute("href", "/");
  });

  it("redirectTo 指向外部站点 → 授权请求无效（不渲染允许/取消）", async () => {
    renderPage({
      path: `/authorize?redirectTo=${encodeURIComponent("https://evil.example/phish")}`,
    });
    expect(await screen.findByText("授权请求无效")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "允许" })).toBeNull();
  });

  it("「切换账号」→ /switch-account?redirectTo=…；「使用其他账号登录」→ /login?redirectTo=…", async () => {
    renderPage({});
    fireEvent.click(await screen.findByRole("button", { name: "切换账号" }));
    expect(
      await screen.findByText(`switch-account:/switch-account?redirectTo=${encodeURIComponent(TARGET)}`),
    ).toBeInTheDocument();
  });

  it("「使用其他账号登录」→ /login 保留 redirectTo", async () => {
    renderPage({});
    fireEvent.click(await screen.findByRole("button", { name: "使用其他账号登录" }));
    expect(
      await screen.findByText(`login:/login?redirectTo=${encodeURIComponent(TARGET)}`),
    ).toBeInTheDocument();
  });

  it("相对 redirectTo=/users → 授权页绝对化为 hive origin 后签发与回跳", async () => {
    const { calls } = renderPage({
      path: `/authorize?redirectTo=${encodeURIComponent("/users?x=1")}`,
    });
    fireEvent.click(await screen.findByRole("button", { name: "允许" }));
    await waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    const consentCall = calls.find(({ url }) => url === "/api/auth/sso/consent");
    expect(JSON.parse(String(consentCall?.init.body))).toEqual({
      redirectTo: "https://hive.fde2e.com/users?x=1",
    });
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://hive.fde2e.com/users?x=1&sso_code=sso-abc",
    );
  });
});
