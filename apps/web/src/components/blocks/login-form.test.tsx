// FDE2E Hive web —— 登录表单单测（统一登录不区分 realm；带 redirectTo 时去 /authorize 授权确认，不自动签发）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

const externalNav = vi.hoisted(() => ({
  assign: vi.fn(),
  replace: vi.fn(),
}));
vi.mock("@/lib/external-nav", () => ({
  assignExternal: externalNav.assign,
  replaceExternal: externalNav.replace,
}));

import { LoginForm } from "@/components/blocks/login-form";

function LocationStub({ label }: { label: string }) {
  const location = useLocation();
  return <div>{`${label}:${location.pathname}${location.search}`}</div>;
}

function renderForm(initialPath = "/login") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <Routes>
          <Route path="/login" element={<LoginForm />} />
          <Route path="/" element={<div>home-page</div>} />
          <Route path="/change-password" element={<LocationStub label="change-password-page" />} />
          <Route path="/authorize" element={<LocationStub label="authorize-page" />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const fetchMock = vi.fn<typeof fetch>();

afterEach(() => {
  fetchMock.mockReset();
  externalNav.assign.mockReset();
  externalNav.replace.mockReset();
  vi.unstubAllGlobals();
});

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function okLoginResponse(mustChangePassword = false) {
  return json({
    account: { id: "acc-1", username: "zhangsan", displayName: "张三", mustChangePassword },
    mustChangePassword,
  });
}

describe("LoginForm 统一登录（不区分 realm）", () => {
  it("标题为「登录 FDE2E」，单一表单：用户名+密码、忘记密码、Passkey；无 realm 切换/身份选择器", () => {
    renderForm();
    expect(screen.getByText("登录 FDE2E")).toBeInTheDocument();
    expect(screen.getByLabelText("用户名")).toBeInTheDocument();
    expect(screen.getByLabelText("密码")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "忘记密码？" })).toHaveAttribute("href", "/forgot-password");
    expect(screen.getByRole("button", { name: /使用通行密钥（Passkey）登录/ })).toBeInTheDocument();
    expect(screen.queryByRole("tab")).toBeNull();
    expect(screen.queryByRole("tablist")).toBeNull();
    expect(screen.queryByText(/用户登录|企业账号登录/)).toBeNull();
    expect(screen.queryByText(/Hive 账号|Hive 密码|登录 Hive/)).toBeNull();
  });

  it("密码输入框支持可见/隐藏切换：默认 password，点击切换 text 且保留已输入值", () => {
    renderForm();
    const password = screen.getByLabelText("密码");
    expect(password).toHaveAttribute("type", "password");
    fireEvent.change(password, { target: { value: "my-secret-pass" } });

    const toggle = screen.getByRole("button", { name: "显示密码" });
    expect(toggle).toHaveAttribute("aria-pressed", "false");
    expect(toggle).toHaveAttribute("aria-controls", "password");
    expect(toggle.className).toContain("max-md:size-11");

    fireEvent.click(toggle);
    expect(password).toHaveAttribute("type", "text");
    expect(password).toHaveValue("my-secret-pass");
    const hide = screen.getByRole("button", { name: "隐藏密码" });
    expect(hide).toHaveAttribute("aria-pressed", "true");

    fireEvent.click(hide);
    expect(password).toHaveAttribute("type", "password");
    expect(password).toHaveValue("my-secret-pass");
    expect(screen.getByRole("button", { name: "显示密码" })).toHaveAttribute("aria-pressed", "false");
  });

  it("登录提交不携带 loginType，成功后归位首页", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse());
    vi.stubGlobal("fetch", fetchMock);
    renderForm();

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "zhangsan" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "ordinary-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    await waitFor(() => expect(screen.getByText("home-page")).toBeInTheDocument());
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/login");
    expect(JSON.parse(String(init.body))).toEqual({
      identifier: "zhangsan",
      password: "ordinary-pass-123",
    });
  });

  it("mustChangePassword=true → /change-password", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse(true));
    vi.stubGlobal("fetch", fetchMock);
    renderForm();

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "zhangsan" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "ordinary-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    await waitFor(() => expect(screen.getByText("change-password-page:/change-password")).toBeInTheDocument());
  });

  it("mustChangePassword=true 且带 redirectTo → /change-password 保留编码后的绝对 hive target", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse(true));
    vi.stubGlobal("fetch", fetchMock);
    renderForm(`/login?redirectTo=${encodeURIComponent("/users?x=1")}`);

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "admin-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    const expected = `/change-password?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users?x=1")}`;
    await waitFor(() => expect(screen.getByText(`change-password-page:${expected}`)).toBeInTheDocument());
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("相对 redirectTo=/users：登录成功后去 /authorize?redirectTo=<绝对 hive URL>，不自动签发跳转", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse());
    vi.stubGlobal("fetch", fetchMock);
    renderForm("/login?redirectTo=%2Fusers");

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "admin-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    const expected = `/authorize?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users")}`;
    await waitFor(() => expect(screen.getByText(`authorize-page:${expected}`)).toBeInTheDocument());
    expect(externalNav.assign).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes("/api/auth/sso/"))).toBe(false);
  });

  it("带合法 redirectTo：登录成功后去 /authorize 授权确认页，不调用已删除的 sso 签发接口、不自动跳转", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse());
    vi.stubGlobal("fetch", fetchMock);
    const redirectTo = "https://hive.fde2e.com/users?search=alice";
    renderForm(`/login?redirectTo=${encodeURIComponent(redirectTo)}`);

    expect(screen.getByText("登录后返回 hive.fde2e.com")).toBeInTheDocument();

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "admin" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "admin-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    const expected = `/authorize?redirectTo=${encodeURIComponent(redirectTo)}`;
    await waitFor(() => expect(screen.getByText(`authorize-page:${expected}`)).toBeInTheDocument());
    expect(externalNav.assign).not.toHaveBeenCalled();
    expect(fetchMock.mock.calls.some(([input]) => String(input).includes("/api/auth/sso/"))).toBe(false);
  });

  it("非法 redirectTo（外部站点）被拒绝：不出现 hive 上下文、不回跳", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse());
    vi.stubGlobal("fetch", fetchMock);
    renderForm("/login?redirectTo=https%3A%2F%2Fevil.example%2F");

    expect(screen.queryByText("登录后返回 hive.fde2e.com")).toBeNull();
    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "zhangsan" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "pass-123456" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    await waitFor(() => expect(screen.getByText("home-page")).toBeInTheDocument());
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

});
