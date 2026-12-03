// FDE2E Hive web —— 找回密码页单测（两步流程/载荷/校验/成功跳转）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import { ForgotPasswordPage } from "@/routes/forgot-password-page";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/forgot-password"]}>
        <Routes>
          <Route path="/forgot-password" element={<ForgotPasswordPage />} />
          <Route path="/login" element={<div>login-page</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("ForgotPasswordPage", () => {
  it("发送验证码：反枚举提示 + 进入验证码步骤", async () => {
    fetchMock.mockResolvedValue(json({ ok: true, expiresInSeconds: 600 }, 202));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: "owner@fde2e.com" } });
    fireEvent.click(screen.getByRole("button", { name: "发送验证码" }));

    expect(await screen.findByText(/验证码已发送至 owner@fde2e.com/)).toBeInTheDocument();
    expect(screen.getByLabelText("验证码")).toBeInTheDocument();
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/password/email/start");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ email: "owner@fde2e.com" });
  });

  it("重置成功：verify 载荷正确并回到登录页", async () => {
    fetchMock.mockImplementation((input) => {
      const url = String(input);
      if (url.includes("/password/email/start")) return Promise.resolve(json({ ok: true, expiresInSeconds: 600 }, 202));
      return Promise.resolve(json({ ok: true }));
    });
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: "owner@fde2e.com" } });
    fireEvent.click(screen.getByRole("button", { name: "发送验证码" }));
    fireEvent.change(await screen.findByLabelText("验证码"), { target: { value: "123456" } });
    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.change(screen.getByLabelText("确认新密码"), {
      target: { value: "correct-horse-battery" },
    });
    fireEvent.click(screen.getByRole("button", { name: "重置密码" }));

    expect(await screen.findByText("login-page")).toBeInTheDocument();
    const verifyCall = fetchMock.mock.calls.find(([input]) =>
      String(input).includes("/password/email/verify"),
    );
    expect(verifyCall).toBeTruthy();
    expect(JSON.parse(String(verifyCall?.[1]?.body))).toEqual({
      email: "owner@fde2e.com",
      code: "123456",
      newPassword: "correct-horse-battery",
    });
  });

  it("密码不一致：就地报错且不发 verify", async () => {
    fetchMock.mockResolvedValue(json({ ok: true, expiresInSeconds: 600 }, 202));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    fireEvent.change(screen.getByLabelText("邮箱"), { target: { value: "owner@fde2e.com" } });
    fireEvent.click(screen.getByRole("button", { name: "发送验证码" }));
    fireEvent.change(await screen.findByLabelText("验证码"), { target: { value: "123456" } });
    fireEvent.change(screen.getByLabelText("新密码"), { target: { value: "correct-horse-battery" } });
    fireEvent.change(screen.getByLabelText("确认新密码"), { target: { value: "different-password" } });
    fireEvent.click(screen.getByRole("button", { name: "重置密码" }));

    expect(await screen.findByText("两次输入的密码不一致")).toBeInTheDocument();
    await waitFor(() => {
      expect(
        fetchMock.mock.calls.some(([input]) => String(input).includes("/password/email/verify")),
      ).toBe(false);
    });
  });
});
