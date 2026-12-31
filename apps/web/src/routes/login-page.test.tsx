// FDE2E Hive web —— /login 页单测（多账户选择器：有挂载账户先选账户，可切换登录表单/添加账号）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

import { LoginPage } from "@/routes/login-page";
import { EntryProvider } from "@/lib/entry-context";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const POLICY = {
  mode: "open",
  usernamePattern: "^[a-z]{3,}$",
  usernameMinLength: 3,
  usernameMaxLength: 32,
};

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

function renderPage(options: {
  accounts?: unknown | null;
  accountsStatus?: number;
  path?: string;
}) {
  const calls: string[] = [];
  const fetchMock = vi.fn<typeof fetch>(async (input) => {
    const url =
      typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    calls.push(url);
    if (url === "/api/auth/registration-policy") return json(POLICY);
    if (url === "/api/auth/accounts") {
      if (options.accounts === undefined) return json(ACCOUNTS);
      if (options.accounts === null) return json({ code: "E_UNAVAILABLE", message: "不可用" }, 503);
      return json(options.accounts);
    }
    if (url === "/api/auth/switch") return json({ ok: true });
    if (url === "/api/auth/login") {
      return json({ account: { id: "acc-c", username: "carol", displayName: "Carol" }, mustChangePassword: false });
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
        <MemoryRouter initialEntries={[options.path ?? "/login"]}>
          <Routes>
            <Route path="/login" element={<LoginPage />} />
            <Route path="/" element={<LocationStub label="home" />} />
            <Route path="/authorize" element={<LocationStub label="authorize" />} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
  return { calls };
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("LoginPage 多账户选择", () => {
  it("有挂载账户：展示「选择账号」与账户列表（当前徽标），而非登录表单", async () => {
    renderPage({});
    expect(await screen.findByText("选择账号")).toBeInTheDocument();
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("Bob")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Bob/ })).toHaveTextContent("当前");
    expect(screen.queryByLabelText("密码")).toBeNull();
  });

  it("选择账户 → POST /api/auth/switch → 成功后回首页", async () => {
    const { calls } = renderPage({});
    fireEvent.click(await screen.findByRole("button", { name: /Alice/ }));
    await waitFor(() => expect(screen.getByText("home:/")).toBeInTheDocument());
    expect(calls).toContain("/api/auth/switch");
  });

  it("带 redirectTo：选择账户 → 切换后去 /authorize?redirectTo=<编码目标>", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderPage({ path: `/login?redirectTo=${encodeURIComponent(target)}` });
    fireEvent.click(await screen.findByRole("button", { name: /Alice/ }));
    await waitFor(() =>
      expect(
        screen.getByText(`authorize:/authorize?redirectTo=${encodeURIComponent(target)}`),
      ).toBeInTheDocument(),
    );
  });

  it("「使用其他账号登录」→ 切到登录表单，保留 redirectTo", async () => {
    const target = "https://hive.fde2e.com/users";
    renderPage({ path: `/login?redirectTo=${encodeURIComponent(target)}` });
    fireEvent.click(await screen.findByRole("button", { name: /使用其他账号登录/ }));
    expect(await screen.findByText("登录 FDE2E")).toBeInTheDocument();
    expect(screen.getByText("登录后返回 hive.fde2e.com")).toBeInTheDocument();
    // 再登录成功 → 去 /authorize（不自动签发）
    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "carol" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "pass-123456" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));
    await waitFor(() =>
      expect(
        screen.getByText(`authorize:/authorize?redirectTo=${encodeURIComponent(target)}`),
      ).toBeInTheDocument(),
    );
  });

  it("无挂载账户（空列表）→ 直接显示登录表单", async () => {
    renderPage({ accounts: { items: [] } });
    expect(await screen.findByText("登录 FDE2E")).toBeInTheDocument();
    expect(screen.queryByText("选择账号")).toBeNull();
  });

  it("accounts 接口失败 → 当作无挂载账户，显示登录表单（页面可用）", async () => {
    renderPage({ accounts: null });
    expect(await screen.findByText("登录 FDE2E")).toBeInTheDocument();
  });
});
