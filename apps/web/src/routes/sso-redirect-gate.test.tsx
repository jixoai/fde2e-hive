// FDE2E Hive web —— accounts 域已登录 redirectTo 自动签发 sso_code 门单测
import { StrictMode } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { SsoRedirectGate } from "@/routes/sso-redirect-gate";
import { EntryProvider } from "@/lib/entry-context";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderGate(target: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="accounts">
        <MemoryRouter initialEntries={["/"]}>
          <Routes>
            <Route path="/" element={<SsoRedirectGate target={target} />} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  externalNav.assign.mockReset();
});

describe("SsoRedirectGate", () => {
  it("成功：调 POST /api/auth/sso/issue {redirectTo}，并整页回跳 target 附 sso_code", async () => {
    fetchMock.mockResolvedValueOnce(json({ ssoCode: "sso-xyz" }));
    vi.stubGlobal("fetch", fetchMock);
    const target = "https://hive.fde2e.com/users?x=1";
    renderGate(target);

    expect(await screen.findByText("正在前往 Hive 管理端")).toBeInTheDocument();
    await vi.waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://hive.fde2e.com/users?x=1&sso_code=sso-xyz",
    );
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/sso/issue");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ redirectTo: target });
  });

  it("相对 hive target 也绝对化后再签发与回跳", async () => {
    fetchMock.mockResolvedValueOnce(json({ ssoCode: "sso-rel" }));
    vi.stubGlobal("fetch", fetchMock);
    renderGate("/users?x=1");

    await vi.waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    const [, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(JSON.parse(String(init.body))).toEqual({ redirectTo: "https://hive.fde2e.com/users?x=1" });
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://hive.fde2e.com/users?x=1&sso_code=sso-rel",
    );
  });

  it("403：显示「当前账号不能进入 Hive 管理端」可读错误，不跳转", async () => {
    fetchMock.mockResolvedValueOnce(
      json({ code: "E_FORBIDDEN", message: "当前账号不能签发 sso_code" }, 403),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderGate("https://hive.fde2e.com/");

    expect(await screen.findByText("当前账号不能进入 Hive 管理端")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /返回首页/ })).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("400：参数/回跳链接无效的人话错误，不显示权限文案、不跳转", async () => {
    fetchMock.mockResolvedValueOnce(json({ code: "E_VALIDATION", message: "redirectTo 不合法" }, 400));
    vi.stubGlobal("fetch", fetchMock);
    renderGate("https://hive.fde2e.com/");

    expect(await screen.findByText("登录链接无效")).toBeInTheDocument();
    expect(screen.queryByText("当前账号不能进入 Hive 管理端")).toBeNull();
    expect(screen.getByText("回跳地址不合法")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("其它错误（500）→ 可读错误卡，不跳转", async () => {
    fetchMock.mockResolvedValueOnce(json({ code: "E_UNAVAILABLE", message: "服务暂时不可用" }, 503));
    vi.stubGlobal("fetch", fetchMock);
    renderGate("https://hive.fde2e.com/");

    expect(await screen.findByText("无法进入 Hive 管理端")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("StrictMode 双调用只签发一次", async () => {
    fetchMock.mockResolvedValue(json({ ssoCode: "sso-once" }));
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({
      defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
    });
    render(
      <StrictMode>
        <QueryClientProvider client={queryClient}>
          <EntryProvider entry="accounts">
            <MemoryRouter initialEntries={["/"]}>
              <Routes>
                <Route
                  path="/"
                  element={<SsoRedirectGate target="https://hive.fde2e.com/users" />}
                />
              </Routes>
            </MemoryRouter>
          </EntryProvider>
        </QueryClientProvider>
      </StrictMode>,
    );
    await vi.waitFor(() => expect(externalNav.assign).toHaveBeenCalledTimes(1));
    expect(fetchMock).toHaveBeenCalledTimes(1);
  });
});
