// FDE2E Hive web —— 注册表单/注册页组件测（open 模式可用性预检、邀请模式、closed 关闭态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

import { RegisterForm, buildRegisterSchema } from "@/components/blocks/register-form";
import { RegisterPage } from "@/routes/register-page";
import type { RegistrationPolicy } from "@/lib/api";

const POLICY: RegistrationPolicy = {
  mode: "open",
  usernamePattern: "^[a-z0-9]{3,30}$",
  usernameMinLength: 3,
  usernameMaxLength: 30,
};

function renderWithProviders(ui: React.ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

function LocationStub({ label }: { label: string }) {
  const location = useLocation();
  return <div>{`${label}:${location.pathname}${location.search}`}</div>;
}

/** 带路由的注册表单装配：断言注册成功后保留 redirectTo 的落点（/authorize、/change-password）。 */
function renderRoutedForm(initialPath: string, mode: "open" | "invite" = "open") {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={[initialPath]}>
        <Routes>
          <Route path="/register" element={<RegisterForm mode={mode} policy={POLICY} />} />
          <Route path="/authorize" element={<LocationStub label="authorize" />} />
          <Route path="/change-password" element={<LocationStub label="change-password" />} />
          <Route path="/" element={<LocationStub label="home" />} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const fetchMock = vi.fn<typeof fetch>();

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("buildRegisterSchema", () => {
  it("用户名规则＝^[a-z0-9]{3,30}$（大小写敏感拒大写）", () => {
    const schema = buildRegisterSchema(POLICY, false);
    const base = { inviteCode: "", displayName: "", password: "correct-horse-battery", confirmPassword: "correct-horse-battery" };
    expect(schema.safeParse({ ...base, username: "abc123" }).success).toBe(true);
    expect(schema.safeParse({ ...base, username: "ab" }).success).toBe(false);
    expect(schema.safeParse({ ...base, username: "Abc" }).success).toBe(false);
    expect(schema.safeParse({ ...base, username: "a_b" }).success).toBe(false);
  });

  it("两次密码不一致拒绝；邀请注册模式必填邀请码", () => {
    const schema = buildRegisterSchema(POLICY, true);
    const invalid = schema.safeParse({
      inviteCode: "",
      username: "abc123",
      displayName: "",
      password: "correct-horse-battery",
      confirmPassword: "correct-horse-battery",
    });
    expect(invalid.success).toBe(false);
    const mismatch = schema.safeParse({
      inviteCode: "CODE-1",
      username: "abc123",
      displayName: "",
      password: "correct-horse-battery",
      confirmPassword: "another-battery-99",
    });
    expect(mismatch.success).toBe(false);
  });
});

describe("RegisterForm（open）", () => {
  it("实时可用性预检：输入合法用户名后提示「用户名可用」", async () => {
    fetchMock.mockResolvedValue(
      new Response(JSON.stringify({ username: "freeman", available: true, reason: null }), {
        status: 200,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(<RegisterForm mode="open" policy={POLICY} />);

    const username = screen.getByLabelText("用户名");
    username.focus();
    fireEvent.change(username, { target: { value: "freeman" } });

    await waitFor(
      () => {
        expect(screen.getByText(/用户名可用/)).toBeInTheDocument();
      },
      { timeout: 3000 },
    );
    const called = String(fetchMock.mock.calls[0]?.[0] ?? "");
    expect(called).toContain("/api/auth/username-available?username=freeman");
  });

  it("提交撞名（409 E_USERNAME_TAKEN）→ 字段级错误", async () => {
    fetchMock.mockImplementation(async (input) => {
      const url = String(input);
      if (url.includes("username-available")) {
        return new Response(JSON.stringify({ username: "taken", available: false, reason: "taken" }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      return new Response(
        JSON.stringify({ code: "E_USERNAME_TAKEN", message: "该用户名已被占用，请更换" }),
        { status: 409, headers: { "Content-Type": "application/json" } },
      );
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(<RegisterForm mode="open" policy={POLICY} />);

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "taken" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.change(screen.getByLabelText("确认密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.click(screen.getByRole("button", { name: /创建账号/ }));

    await waitFor(
      () => {
        expect(screen.getAllByText("该用户名已被占用，请更换").length).toBeGreaterThan(0);
      },
      { timeout: 3000 },
    );
  });

  it("注册成功带 redirectTo → /authorize?redirectTo=<编码目标>（保留 redirectTo，不调用 sso/）", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    const calls: string[] = [];
    fetchMock.mockImplementation(async (input) => {
      const url = String(input);
      calls.push(url);
      if (url.includes("username-available")) {
        return new Response(JSON.stringify({ username: "newuser", available: true, reason: null }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url === "/api/auth/register/open") {
        return new Response(
          JSON.stringify({
            account: { id: "acc-new", username: "newuser", displayName: "newuser", mustChangePassword: false },
            mustChangePassword: false,
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(JSON.stringify({ code: "E_NOT_FOUND", message: "not found" }), {
        status: 404,
        headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    renderRoutedForm(`/register?redirectTo=${encodeURIComponent(target)}`);

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "newuser" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.change(screen.getByLabelText("确认密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.click(screen.getByRole("button", { name: /创建账号/ }));

    expect(
      await screen.findByText(`authorize:/authorize?redirectTo=${encodeURIComponent(target)}`),
    ).toBeInTheDocument();
    expect(calls.some((url) => url.includes("/api/auth/sso/"))).toBe(false);
    expect(screen.queryByText(/^home:/)).toBeNull();
  });

  it("注册成功 mustChangePassword 且带 redirectTo → /change-password?redirectTo=<编码目标>", async () => {
    const target = "https://hive.fde2e.com/tunnels";
    const calls: string[] = [];
    fetchMock.mockImplementation(async (input) => {
      const url = String(input);
      calls.push(url);
      if (url.includes("username-available")) {
        return new Response(JSON.stringify({ username: "newuser", available: true, reason: null }), {
          status: 200,
          headers: { "Content-Type": "application/json" },
        });
      }
      if (url === "/api/auth/register/open") {
        return new Response(
          JSON.stringify({
            account: { id: "acc-new", username: "newuser", displayName: "newuser", mustChangePassword: true },
            mustChangePassword: true,
          }),
          { status: 200, headers: { "Content-Type": "application/json" } },
        );
      }
      return new Response(JSON.stringify({ code: "E_NOT_FOUND", message: "not found" }), {
        status: 404,
        headers: { "Content-Type": "application/json" },
      });
    });
    vi.stubGlobal("fetch", fetchMock);
    renderRoutedForm(`/register?redirectTo=${encodeURIComponent(target)}`);

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "newuser" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.change(screen.getByLabelText("确认密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.click(screen.getByRole("button", { name: /创建账号/ }));

    expect(
      await screen.findByText(
        `change-password:/change-password?redirectTo=${encodeURIComponent(target)}`,
      ),
    ).toBeInTheDocument();
    expect(calls.some((url) => url.includes("/api/auth/sso/"))).toBe(false);
  });
});

describe("RegisterPage（策略三态）", () => {
  it("策略 closed → 关闭态说明", async () => {
    fetchMock.mockResolvedValue(
      new Response(
        JSON.stringify({
          mode: "closed",
          usernamePattern: "^[a-z0-9]{3,30}$",
          usernameMinLength: 3,
          usernameMaxLength: 30,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(<RegisterPage />);
    expect(await screen.findByText("注册未开放")).toBeInTheDocument();
    /* Base UI Button（render=Link, nativeButton=false）按按钮语义渲染，仍保留 href 导航目标。 */
    const loginAction = screen.getByRole("button", { name: /返回登录/ });
    expect(loginAction).toHaveAttribute("href", "/login");
  });

  it("策略 invite → 呈现邀请注册的邀请码字段", async () => {
    fetchMock.mockResolvedValue(
      new Response(
        JSON.stringify({
          mode: "invite",
          usernamePattern: "^[a-z0-9]{3,30}$",
          usernameMinLength: 3,
          usernameMaxLength: 30,
        }),
        { status: 200, headers: { "Content-Type": "application/json" } },
      ),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWithProviders(<RegisterPage />);
    expect(await screen.findByLabelText("邀请码")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /兑换邀请并注册/ })).toBeInTheDocument();
  });
});
