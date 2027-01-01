// FDE2E Hive web —— /switch-account 页单测（列表/切换/带 redirectTo 去授权/空态/错误重试/使用其他账号登录）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

import { SwitchAccountPage } from "@/routes/switch-account-page";
import { LoginPage } from "@/routes/login-page";
import { RedirectIfAuthenticated, RequireAuth } from "@/routes/guards";
import { EntryProvider } from "@/lib/entry-context";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeTitleProbe, makeMe } from "@/test/list-harness";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const ACCOUNTS = {
  items: [
    { accountId: "acc-a", username: "alice", displayName: "Alice", active: false },
    { accountId: "acc-b", username: "bob", displayName: "Bob", active: true },
  ],
};

function LocationStub({ label }: { label: string }) {
  const location = useLocation();
  return <div>{`${label}:${location.pathname}${location.search}`}</div>;
}

const REGISTRATION_POLICY = {
  mode: "open",
  usernamePattern: "^[a-z0-9]{3,30}$",
  usernameMinLength: 3,
  usernameMaxLength: 30,
};

function LocationProbe() {
  const location = useLocation();
  return <div>{`probe:${location.pathname}${location.search}`}</div>;
}

/**
 * 挂真实守卫（RequireAuth + RedirectIfAuthenticated）与真实 LoginPage：
 * /switch-account 必已登录，点「登录账号」/「使用其他账号登录」必须看到登录表单，
 * 而不是被 RedirectIfAuthenticated 弹回 / 或 /authorize（死路）。
 */
function renderGuarded(options: { path: string; accounts: { items: unknown[] } }) {
  const me = makeMe({ id: "acc-b", username: "bob", displayName: "Bob" });
  const fetchMock = vi.fn<typeof fetch>(async (input) => {
    const url =
      typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (url === "/api/auth/accounts") return json(options.accounts);
    if (url === "/api/auth/me") return json(me);
    if (url === "/api/auth/registration-policy") return json(REGISTRATION_POLICY);
    return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="accounts">
        <MemoryRouter initialEntries={[options.path]}>
          <Routes>
            <Route
              path="/switch-account"
              element={
                <RequireAuth>
                  <>
                    <SwitchAccountPage />
                    <LocationProbe />
                  </>
                </RequireAuth>
              }
            />
            <Route
              path="/login"
              element={
                <RedirectIfAuthenticated>
                  <>
                    <LoginPage />
                    <LocationProbe />
                  </>
                </RedirectIfAuthenticated>
              }
            />
            <Route path="/" element={<LocationStub label="home" />} />
            <Route path="/authorize" element={<LocationStub label="authorize" />} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

function renderPage(options: {
  path?: string;
  handler?: (url: string, init: RequestInit) => Response | Promise<Response>;
}) {
  const me = makeMe({ id: "acc-b", username: "bob", displayName: "Bob" });
  const calls: Array<{ url: string; init: RequestInit }> = [];
  const fetchMock = vi.fn<typeof fetch>(async (input, init) => {
    const url =
      typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    const requestInit = (init ?? {}) as RequestInit;
    calls.push({ url, init: requestInit });
    if (options.handler) return options.handler(url, requestInit);
    if (url === "/api/auth/accounts") return json(ACCOUNTS);
    if (url === "/api/auth/me") return json(me);
    if (url === "/api/auth/switch") return json({ ok: true });
    return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="accounts">
        <MemoryRouter initialEntries={[options.path ?? "/switch-account"]}>
          <PageChromeProvider>
            <ChromeTitleProbe />
            <Routes>
              <Route path="/switch-account" element={<SwitchAccountPage />} />
              <Route path="/" element={<LocationStub label="home" />} />
              <Route path="/login" element={<LocationStub label="login" />} />
              <Route path="/authorize" element={<LocationStub label="authorize" />} />
            </Routes>
          </PageChromeProvider>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
  return { calls };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("SwitchAccountPage", () => {
  it("加载骨架后有「切换账号」标题与两个挂载账户，当前账户带「当前」徽标", async () => {
    renderPage({});
    expect(screen.getByRole("heading", { name: "切换账号" })).toBeInTheDocument();
    expect(await screen.findByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(screen.getByText("Bob")).toBeInTheDocument();
    expect(screen.getByText("bob")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Bob/ })).toHaveTextContent("当前");
  });

  it("点击另一账户 → POST /api/auth/switch {accountId} → 成功回首页", async () => {
    const { calls } = renderPage({});
    fireEvent.click(await screen.findByRole("button", { name: /Alice/ }));
    await waitFor(() => expect(screen.getByText("home:/")).toBeInTheDocument());
    const switchCall = calls.find(({ url }) => url === "/api/auth/switch");
    expect(switchCall).toBeTruthy();
    expect(switchCall?.init.method).toBe("POST");
    expect(JSON.parse(String(switchCall?.init.body))).toEqual({ accountId: "acc-a" });
  });

  it("带 redirectTo → 切换成功后去 /authorize?redirectTo=<编码绝对 hive URL>", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    const { calls } = renderPage({
      path: `/switch-account?redirectTo=${encodeURIComponent(target)}`,
    });
    fireEvent.click(await screen.findByRole("button", { name: /Alice/ }));
    await waitFor(() =>
      expect(
        screen.getByText(`authorize:/authorize?redirectTo=${encodeURIComponent(target)}`),
      ).toBeInTheDocument(),
    );
    const switchCall = calls.find(({ url }) => url === "/api/auth/switch");
    expect(JSON.parse(String(switchCall?.init.body))).toEqual({ accountId: "acc-a" });
  });

  it("空态：无挂载账户显示引导与「登录账号」按钮，挂真实守卫 → 看到登录表单（不是 /）", async () => {
    renderGuarded({ path: "/switch-account", accounts: { items: [] } });
    expect(await screen.findByText("还没有已挂载的账号")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "登录账号" }));
    expect(await screen.findByText("登录 FDE2E")).toBeInTheDocument();
    expect(screen.queryByText(/^home:/)).toBeNull();
    expect(await screen.findByText("probe:/login")).toBeInTheDocument();
  });

  it("空态（带 redirectTo）：登录账号保留 redirectTo 并进入登录表单", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderGuarded({
      path: `/switch-account?redirectTo=${encodeURIComponent(target)}`,
      accounts: { items: [] },
    });
    expect(await screen.findByText("还没有已挂载的账号")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "登录账号" }));
    expect(await screen.findByText("登录 FDE2E")).toBeInTheDocument();
    expect(screen.queryByText(/^authorize:/)).toBeNull();
    expect(
      await screen.findByText(`probe:/login?redirectTo=${encodeURIComponent(target)}`),
    ).toBeInTheDocument();
    expect(screen.getByText("登录后返回 hive.fde2e.com")).toBeInTheDocument();
  });

  it("错误态：加载失败显示可读错误与重试，重试后恢复列表", async () => {
    let fail = true;
    renderPage({
      handler: (url) => {
        if (url === "/api/auth/accounts") {
          if (fail) return json({ code: "E_UNAVAILABLE", message: "服务暂时不可用" }, 503);
          return json(ACCOUNTS);
        }
        if (url === "/api/auth/me") return json(makeMe());
        return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
      },
    });
    expect(await screen.findByText("账号列表加载失败")).toBeInTheDocument();
    fail = false;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    expect(await screen.findByText("Alice")).toBeInTheDocument();
  });

  it("「使用其他账号登录」直连导航 → /login；带 redirectTo 时保留编码后的 redirectTo", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderPage({ path: `/switch-account?redirectTo=${encodeURIComponent(target)}` });
    await screen.findByText("Alice");
    fireEvent.click(screen.getByRole("button", { name: /使用其他账号登录/ }));
    expect(
      await screen.findByText(`login:/login?redirectTo=${encodeURIComponent(target)}`),
    ).toBeInTheDocument();
  });

  it("「使用其他账号登录」挂真实守卫（无 redirectTo）：看到登录表单，不被弹回 /", async () => {
    renderGuarded({ path: "/switch-account", accounts: ACCOUNTS });
    expect(await screen.findByText("Alice")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /使用其他账号登录/ }));
    expect(await screen.findByText("登录 FDE2E")).toBeInTheDocument();
    expect(screen.queryByText("home:/")).toBeNull();
    expect(await screen.findByText("probe:/login")).toBeInTheDocument();
  });

  it("「使用其他账号登录」挂真实守卫（带 redirectTo）：登录表单保留 redirectTo，不弹回 /authorize", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderGuarded({
      path: `/switch-account?redirectTo=${encodeURIComponent(target)}`,
      accounts: ACCOUNTS,
    });
    expect(await screen.findByText("Alice")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: /使用其他账号登录/ }));
    expect(await screen.findByText("登录 FDE2E")).toBeInTheDocument();
    expect(screen.queryByText(/^authorize:/)).toBeNull();
    expect(
      await screen.findByText(`probe:/login?redirectTo=${encodeURIComponent(target)}`),
    ).toBeInTheDocument();
    expect(screen.getByText("登录后返回 hive.fde2e.com")).toBeInTheDocument();
  });

  it("切换失败：就地 Alert 可读错误，不跳转", async () => {
    renderPage({
      handler: (url) => {
        if (url === "/api/auth/accounts") return json(ACCOUNTS);
        if (url === "/api/auth/me") return json(makeMe());
        if (url === "/api/auth/switch") {
          return json({ code: "E_NOT_FOUND", message: "目标账户不可用" }, 404);
        }
        return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
      },
    });
    fireEvent.click(await screen.findByRole("button", { name: /Alice/ }));
    expect(await screen.findByText("切换失败")).toBeInTheDocument();
    expect(screen.getByText("目标账户不可用")).toBeInTheDocument();
    expect(screen.queryByText(/^home:/)).toBeNull();
  });
});
