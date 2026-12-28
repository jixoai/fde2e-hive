// FDE2E Hive web —— 登录表单双模式单测（用户登录 / 企业账号登录）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import { LoginForm } from "@/components/blocks/login-form";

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

function okLoginResponse() {
  return new Response(
    JSON.stringify({
      account: { id: "acc-1", username: "zhangsan", displayName: "张三", kind: "user" },
      mustChangePassword: false,
    }),
    { status: 200, headers: { "Content-Type": "application/json" } },
  );
}

describe("LoginForm 双模式", () => {
  it("默认 Tab 为「用户登录」：用户名+密码、loginType=user，无邮箱验证码与忘记密码入口", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse());
    vi.stubGlobal("fetch", fetchMock);
    renderForm();

    const userTab = screen.getByRole("tab", { name: "用户登录" });
    expect(userTab).toHaveAttribute("aria-selected", "true");
    expect(screen.getByRole("tab", { name: "企业账号登录" })).toHaveAttribute("aria-selected", "false");

    expect(screen.getByLabelText("用户名")).toBeInTheDocument();
    expect(screen.queryByText(/忘记密码/)).toBeNull();
    expect(screen.queryByRole("button", { name: "使用邮箱验证码登录" })).toBeNull();
    expect(screen.queryByText(/zhangsan@fde2e.com/)).toBeNull();

    fireEvent.change(screen.getByLabelText("用户名"), { target: { value: "zhangsan" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "ordinary-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    await waitFor(() => {
      expect(screen.getByText("home-page")).toBeInTheDocument();
    });
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/login");
    expect(JSON.parse(String(init.body))).toEqual({
      identifier: "zhangsan",
      password: "ordinary-pass-123",
      loginType: "user",
    });
  });

  it("切到「企业账号登录」：loginType=enterprise，保留邮箱验证码登录与忘记密码入口", async () => {
    fetchMock.mockResolvedValueOnce(okLoginResponse());
    vi.stubGlobal("fetch", fetchMock);
    renderForm();

    fireEvent.mouseDown(screen.getByRole("tab", { name: "企业账号登录" }));
    fireEvent.click(screen.getByRole("tab", { name: "企业账号登录" }));

    await waitFor(() => {
      expect(screen.getByLabelText("用户名或邮箱")).toBeInTheDocument();
    });
    expect(screen.getByText(/忘记密码/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "使用邮箱验证码找回" })).toHaveAttribute(
      "href",
      "/forgot-password",
    );

    fireEvent.change(screen.getByLabelText("用户名或邮箱"), { target: { value: "boss@fde2e.com" } });
    fireEvent.change(screen.getByLabelText("密码"), { target: { value: "enterprise-pass-123" } });
    fireEvent.click(screen.getByRole("button", { name: "登录" }));

    await waitFor(() => {
      expect(screen.getByText("home-page")).toBeInTheDocument();
    });
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(JSON.parse(String(init.body))).toEqual({
      identifier: "boss@fde2e.com",
      password: "enterprise-pass-123",
      loginType: "enterprise",
    });
  });

  it("企业账号模式可切换邮箱验证码登录，发送验证码后出现 6 位输入", async () => {
    fetchMock.mockResolvedValueOnce(
      new Response(JSON.stringify({ ok: true, expiresInSeconds: 600 }), {
        status: 202,
        headers: { "Content-Type": "application/json" },
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderForm();

    fireEvent.mouseDown(screen.getByRole("tab", { name: "企业账号登录" }));
    fireEvent.click(screen.getByRole("tab", { name: "企业账号登录" }));
    fireEvent.click(await screen.findByRole("button", { name: "使用邮箱验证码登录" }));

    expect(screen.getByLabelText("邮箱")).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: "boss@fde2e.com" } });
    fireEvent.click(screen.getByRole("button", { name: "发送验证码" }));

    expect(await screen.findByLabelText("6 位验证码")).toBeInTheDocument();
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/email/start");
    expect(JSON.parse(String(init.body))).toEqual({ email: "boss@fde2e.com" });
  });

  it("切回「用户登录」时隐藏企业专属入口", async () => {
    renderForm();
    fireEvent.mouseDown(screen.getByRole("tab", { name: "企业账号登录" }));
    fireEvent.click(screen.getByRole("tab", { name: "企业账号登录" }));
    await waitFor(() => expect(screen.getByText(/忘记密码/)).toBeInTheDocument());

    fireEvent.mouseDown(screen.getByRole("tab", { name: "用户登录" }));
    fireEvent.click(screen.getByRole("tab", { name: "用户登录" }));
    await waitFor(() => expect(screen.getByLabelText("用户名")).toBeInTheDocument());
    expect(screen.queryByText(/忘记密码/)).toBeNull();
    expect(screen.queryByRole("button", { name: "使用邮箱验证码登录" })).toBeNull();
  });
});
