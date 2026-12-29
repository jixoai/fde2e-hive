// FDE2E Hive web —— hive 域 sso_code 换取会话门单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import { SsoExchangeGate } from "@/routes/sso-exchange-gate";
import { EntryProvider } from "@/lib/entry-context";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderGate(url: string) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="hive">
        <MemoryRouter initialEntries={[url]}>
          <Routes>
            <Route
              path="/users"
              element={
                <SsoExchangeGate>
                  <div>users-page</div>
                </SsoExchangeGate>
              }
            />
            <Route path="/" element={<div>home-page</div>} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("SsoExchangeGate", () => {
  it("带 sso_code 时调 POST /api/auth/sso/exchange {code}，成功后清除 URL 并渲染页面", async () => {
    fetchMock.mockResolvedValueOnce(
      json({ account: { id: "u1", username: "admin", displayName: "管理员" }, mustChangePassword: false }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderGate("/users?sso_code=code-1&keep=1");

    expect(await screen.findByText("users-page")).toBeInTheDocument();
    const [url, init] = fetchMock.mock.calls[0] as [string, RequestInit];
    expect(url).toBe("/api/auth/sso/exchange");
    expect(init.method).toBe("POST");
    expect(JSON.parse(String(init.body))).toEqual({ code: "code-1" });
  });

  it("换取失败：可读错误态 + 重新登录入口，不渲染目标页", async () => {
    fetchMock.mockResolvedValueOnce(json({ code: "E_UNAUTHENTICATED", message: "登录凭证已失效" }, 401));
    vi.stubGlobal("fetch", fetchMock);
    renderGate("/users?sso_code=code-2");

    expect(await screen.findByText("无法进入 Hive 管理端")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重新登录" })).toBeInTheDocument();
    expect(screen.queryByText("users-page")).toBeNull();
  });

  it("无 sso_code 时直接渲染子页面，不发换取请求", () => {
    renderGate("/users");
    expect(screen.getByText("users-page")).toBeInTheDocument();
    expect(fetchMock).not.toHaveBeenCalled();
  });
});
