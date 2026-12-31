// FDE2E Hive web —— hive 域独立登录页（Hive 管理端品牌 + 「使用 FDE2E 账户登录」）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter, Route, Routes, useLocation } from "react-router";

const externalNav = vi.hoisted(() => ({ replace: vi.fn(), assign: vi.fn() }));
vi.mock("@/lib/external-nav", () => ({
  replaceExternal: externalNav.replace,
  assignExternal: externalNav.assign,
}));

import { HiveLoginPage } from "@/routes/hive-login-page";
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

function PathStub({ label }: { label: string }) {
  const location = useLocation();
  return <div>{`${label}:${location.pathname}${location.search}`}</div>;
}

function renderPage(options: {
  path?: string;
  me?: MeResponse | null;
  status?: number;
} = {}) {
  const meBody = options.me === undefined ? null : options.me;
  const status = options.status ?? (meBody === null ? 401 : 200);
  const fetchMock = vi.fn<typeof fetch>(async (input) => {
    const url = typeof input === "string" ? input : input instanceof URL ? input.toString() : input.url;
    if (url.startsWith("/api/auth/me")) {
      return meResponse(meBody ?? { code: "E_UNAUTHENTICATED", message: "请先登录" }, status);
    }
    return meResponse({ code: "E_NOT_FOUND", message: "not found" }, 404);
  });
  vi.stubGlobal("fetch", fetchMock);
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry="hive">
        <MemoryRouter initialEntries={[options.path ?? "/login"]}>
          <Routes>
            <Route path="/login" element={<HiveLoginPage />} />
            <Route path="/users" element={<PathStub label="users-page" />} />
            <Route path="/change-password" element={<PathStub label="change-password" />} />
            <Route path="/" element={<PathStub label="home-page" />} />
          </Routes>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  externalNav.replace.mockReset();
  externalNav.assign.mockReset();
});

describe("HiveLoginPage", () => {
  it("渲染 Hive 管理端品牌与「使用 FDE2E 账户登录」；无密码输入", async () => {
    renderPage();
    expect(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" })).toBeInTheDocument();
    expect(screen.getAllByText("Hive 管理端").length).toBeGreaterThan(0);
    expect(screen.getByRole("heading", { name: "登录 Hive 管理端" })).toBeInTheDocument();
    expect(screen.queryByLabelText("密码")).toBeNull();
    expect(screen.queryByRole("textbox")).toBeNull();
  });

  it("点击主按钮 → 外部跳转到 accounts 登录页，redirectTo 为 https://hive.fde2e.com/", async () => {
    renderPage();
    fireEvent.click(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" }));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://account.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F",
    );
  });

  it("带相对 redirectTo=/users?x=1 → 归一为绝对 hive URL 并携带", async () => {
    renderPage({ path: `/login?redirectTo=${encodeURIComponent("/users?x=1")}` });
    fireEvent.click(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" }));
    expect(externalNav.assign).toHaveBeenCalledWith(
      `https://account.fde2e.com/login?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users?x=1")}`,
    );
  });

  it("带绝对 redirectTo=https://hive.fde2e.com/users?x=1 → 原样携带", async () => {
    const target = "https://hive.fde2e.com/users?x=1";
    renderPage({ path: `/login?redirectTo=${encodeURIComponent(target)}` });
    fireEvent.click(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" }));
    expect(externalNav.assign).toHaveBeenCalledWith(
      `https://account.fde2e.com/login?redirectTo=${encodeURIComponent(target)}`,
    );
  });

  it("非法 redirectTo（外部站点）被忽略，回落 https://hive.fde2e.com/", async () => {
    renderPage({ path: `/login?redirectTo=${encodeURIComponent("https://evil.example/")}` });
    fireEvent.click(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" }));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://account.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F",
    );
  });

  it("?auth=denied 显示「已取消授权，未授予访问」提示，主按钮仍可重新发起", async () => {
    renderPage({ path: "/login?auth=denied" });
    expect(await screen.findByText("已取消授权，未授予访问")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "使用 FDE2E 账户登录" }));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://account.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F",
    );
  });

  it("无 auth=denied 时不显示取消提示", async () => {
    renderPage();
    await screen.findByRole("button", { name: "使用 FDE2E 账户登录" });
    expect(screen.queryByText("已取消授权，未授予访问")).toBeNull();
  });

  it("已登录访问登录页 → 重定向回首页，不显示登录按钮", async () => {
    renderPage({ me: ME });
    expect(await screen.findByText("home-page:/")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "使用 FDE2E 账户登录" })).toBeNull();
  });

  it("已登录带合法相对 redirectTo → 站内导航到目标", async () => {
    renderPage({
      me: ME,
      path: `/login?redirectTo=${encodeURIComponent("/users?x=1")}`,
    });
    expect(await screen.findByText("users-page:/users?x=1")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("已登录且 mustChangePassword → 优先 /change-password（带合法 redirectTo 时保留编码后的绝对 hive target）", async () => {
    renderPage({
      me: { ...ME, mustChangePassword: true, account: { ...ME.account, mustChangePassword: true } },
    });
    expect(await screen.findByText("change-password:/change-password")).toBeInTheDocument();
  });

  it("已登录且 mustChangePassword、带 redirectTo → /change-password 保留 redirectTo", async () => {
    renderPage({
      me: { ...ME, mustChangePassword: true, account: { ...ME.account, mustChangePassword: true } },
      path: `/login?redirectTo=${encodeURIComponent("/users?x=1")}`,
    });
    const expected = `/change-password?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users?x=1")}`;
    expect(await screen.findByText(`change-password:${expected}`)).toBeInTheDocument();
  });

  it("会话受众不匹配（hive 域残留 accounts 受众会话）→ 展示登录卡、不归位首页、不跳 /change-password", async () => {
    renderPage({ me: { ...ME, sessionAudience: "accounts" } });
    expect(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" })).toBeInTheDocument();
    expect(screen.queryByText("home-page:/")).not.toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });

  it("会话受众不匹配时点击主按钮 → 前往 accounts 登录页（redirectTo 为 hive URL），经授权换取 hive 会话", async () => {
    renderPage({ me: { ...ME, sessionAudience: "accounts" } });
    fireEvent.click(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" }));
    expect(externalNav.assign).toHaveBeenCalledWith(
      "https://account.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F",
    );
  });

  it("会话受众不匹配且带 redirectTo=/users → 按钮携带绝对 hive URL 回跳目标", async () => {
    renderPage({
      me: { ...ME, sessionAudience: "accounts" },
      path: `/login?redirectTo=${encodeURIComponent("/users")}`,
    });
    fireEvent.click(await screen.findByRole("button", { name: "使用 FDE2E 账户登录" }));
    expect(externalNav.assign).toHaveBeenCalledWith(
      `https://account.fde2e.com/login?redirectTo=${encodeURIComponent("https://hive.fde2e.com/users")}`,
    );
  });

  it("已登录且 redirectTo 为归一化后 // 逃逸路径 → 拒绝并回首页（不站内跳转）", async () => {
    renderPage({
      me: ME,
      path: `/login?redirectTo=${encodeURIComponent("/..//evil.com")}`,
    });
    expect(await screen.findByText("home-page:/")).toBeInTheDocument();
    expect(externalNav.assign).not.toHaveBeenCalled();
  });
});
