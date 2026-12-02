// FDE2E Hive web —— 路由守卫测（未登录跳转 / 强改密门重定向 / 非 admin 403 空态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

import { RequireAdmin, RequireAuth } from "@/routes/guards";
import type { MeResponse } from "@/lib/api";

const ME: MeResponse = {
  account: {
    id: "u1",
    username: "admin1",
    displayName: "管理员",
    email: "admin1@users.hive.internal",
    role: "admin",
    banned: false,
    kind: "personal",
    parentAccountId: null,
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-09T00:00:00.000Z",
  },
  mustChangePassword: false,
  capabilities: [],
  primaryEmail: "admin1@fde2e.com",
  emails: [],
};

function meResponse(body: MeResponse | { code: string; message: string }, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderGuarded(meBody: MeResponse | { code: string; message: string }, status = 200, admin = false) {
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(meResponse(meBody, status));
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/secret"]}>
        <Routes>
          <Route
            path="/secret"
            element={
              <RequireAuth>
                {admin ? <RequireAdmin>{<div>admin-content</div>}</RequireAdmin> : <div>secret-content</div>}
              </RequireAuth>
            }
          />
          <Route path="/login" element={<div>login-stub</div>} />
          <Route path="/change-password" element={<div>change-password-stub</div>} />
        </Routes>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
});

describe("RequireAuth", () => {
  it("未登录（401）→ 跳转 /login", async () => {
    renderGuarded({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401);
    expect(await screen.findByText("login-stub")).toBeInTheDocument();
  });

  it("mustChangePassword=true → 重定向 /change-password", async () => {
    renderGuarded({ ...ME, mustChangePassword: true, account: { ...ME.account, mustChangePassword: true } });
    expect(await screen.findByText("change-password-stub")).toBeInTheDocument();
  });

  it("已登录且无强改密 → 渲染受保护内容", async () => {
    renderGuarded(ME);
    expect(await screen.findByText("secret-content")).toBeInTheDocument();
  });
});

describe("RequireAdmin", () => {
  it("非 admin → 403 空态（默认 page 变体带品牌头）", async () => {
    renderGuarded({ ...ME, account: { ...ME.account, role: "user" } }, 200, true);
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(screen.getByText("FDE2E Hive")).toBeInTheDocument();
  });

  it("admin → 放行", async () => {
    renderGuarded(ME, 200, true);
    expect(await screen.findByText("admin-content")).toBeInTheDocument();
  });

  it("inline 变体：就地渲染 403 空态，不重复品牌头（避免与 AppShell 顶栏双头）", async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValue(meResponse({ ...ME, account: { ...ME.account, role: "user" } }));
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <MemoryRouter initialEntries={["/users"]}>
          <RequireAdmin variant="inline">
            <div>admin-content</div>
          </RequireAdmin>
        </MemoryRouter>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(screen.queryByText("FDE2E Hive")).not.toBeInTheDocument();
  });
});
