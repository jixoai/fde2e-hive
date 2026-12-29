// FDE2E Hive web —— 路由守卫测（hive 未登录跳 accounts / accounts 未登录落 /login / 强改密门 / 非 admin 权限态）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { RequireAdmin, RequireAuth } from "@/routes/guards";
import { EntryProvider } from "@/lib/entry-context";
import type { MeResponse } from "@/lib/api";

const ME: MeResponse = {
  account: {
    id: "u1",
    username: "admin1",
    displayName: "管理员",
    email: "admin1@users.hive.internal",
    role: "admin",
    banned: false,
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-09T00:00:00.000Z",
    realm: "internal",
    actorKind: "human",
  },
  mustChangePassword: false,
  capabilities: [],
  primaryEmail: "admin1@fde2e.com",
  emails: [],
};

function meResponse(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function renderGuarded(
  meBody: MeResponse | { code: string; message: string },
  status = 200,
  options: { admin?: boolean; entry?: "hive" | "accounts"; path?: string } = {},
) {
  const fetchMock = vi.fn<typeof fetch>().mockResolvedValue(meResponse(meBody, status));
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false } },
  });
  const entry = options.entry ?? "hive";
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry={entry}>
        <MemoryRouter initialEntries={[options.path ?? "/secret"]}>
          <Routes>
            <Route
              path="/secret"
              element={
                <RequireAuth>
                  {options.admin ? (
                    <RequireAdmin>{<div>admin-content</div>}</RequireAdmin>
                  ) : (
                    <div>secret-content</div>
                  )}
                </RequireAuth>
              }
            />
            <Route path="/login" element={<div>login-stub</div>} />
            <Route path="/change-password" element={<div>change-password-stub</div>} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  externalNav.replace.mockReset();
});

describe("RequireAuth", () => {
  it("hive 入口未登录（401）→ 整页跳 accounts 登录并带当前 hive URL", async () => {
    renderGuarded({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401, { entry: "hive" });
    expect(await screen.findByText("正在前往 FDE2E 登录")).toBeInTheDocument();
    expect(externalNav.replace).toHaveBeenCalledWith(
      `https://accounts.fde2e.com/login?redirectTo=${encodeURIComponent(`${window.location.origin}/secret`)}`,
    );
  });

  it("accounts 入口未登录 → 跳 /login（不跨域）", async () => {
    renderGuarded({ code: "E_UNAUTHENTICATED", message: "请先登录" }, 401, { entry: "accounts" });
    expect(await screen.findByText("login-stub")).toBeInTheDocument();
    expect(externalNav.replace).not.toHaveBeenCalled();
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
  it("hive 入口非 admin → 权限不足态，归位到我的 FDE2E 账号（不重复品牌头于 inline）", async () => {
    renderGuarded({ ...ME, account: { ...ME.account, role: "user" } }, 200, { admin: true });
    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /回到我的 FDE2E 账号/ })).toBeInTheDocument();
    expect(screen.getByText("Hive 管理端")).toBeInTheDocument();
  });

  it("admin → 放行", async () => {
    renderGuarded(ME, 200, { admin: true });
    expect(await screen.findByText("admin-content")).toBeInTheDocument();
  });

  it("inline 变体：就地渲染权限态，不输出品牌头", async () => {
    const fetchMock = vi
      .fn<typeof fetch>()
      .mockResolvedValue(meResponse({ ...ME, account: { ...ME.account, role: "user" } }));
    vi.stubGlobal("fetch", fetchMock);
    const queryClient = new QueryClient({ defaultOptions: { queries: { retry: false } } });
    render(
      <QueryClientProvider client={queryClient}>
        <EntryProvider entry="hive">
          <MemoryRouter initialEntries={["/users"]}>
            <RequireAdmin variant="inline">
              <div>admin-content</div>
            </RequireAdmin>
          </MemoryRouter>
        </EntryProvider>
      </QueryClientProvider>,
    );

    expect(await screen.findByText("需要管理员权限")).toBeInTheDocument();
    expect(screen.queryByText("Hive 管理端")).not.toBeInTheDocument();
  });
});
