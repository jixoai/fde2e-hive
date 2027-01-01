// FDE2E Hive web —— 管理端 · 应用目录页单测（状态切换 / beta 名单 / 应用授权）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AdminAppsPage } from "@/routes/admin/apps-catalog-page";
import type { AdminApp } from "@/lib/api";
import { splitDialogSummary } from "@/test/dialog-layout";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const APP: AdminApp = {
  key: "chat",
  name: "Chat",
  description: "对话应用",
  category: "product",
  state: "beta",
  visibleRealms: ["internal", "external"],
  defaultTemplateId: "tpl-1",
  allowedCapabilities: ["chat.basic"],
  betaSubjectCount: 1,
  authorizationCount: 1,
  entryRoute: "/apps/chat",
};

const ACCOUNTS = [
  { id: "u1", username: "linxiao", displayName: "林晓", email: "a@fde2e.com", role: null, banned: false, createdVia: "internal", mustChangePassword: false, initialPasswordExpiresAt: null, createdAt: "2026-12-01T00:00:00.000Z", banReason: null, banExpires: null, capabilities: [] },
];

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>
        <AdminAppsPage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const fetchMock = vi.fn<typeof fetch>();

function bodyOf(url: string, method: string) {
  const call = fetchMock.mock.calls.find(
    ([input, init]) =>
      String(input) === url && ((init as RequestInit | undefined)?.method ?? "GET") === method,
  );
  return call ? JSON.parse(String((call[1] as RequestInit).body ?? "null")) : null;
}

function mockApi(overrides: {
  statePatch?: () => Response;
  betaAdd?: () => Response;
  betaRemove?: () => Response;
  authGrant?: () => Response;
  authRevoke?: () => Response;
} = {}) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url === "/api/admin/apps" && method === "GET") return Promise.resolve(json({ items: [APP] }));
    if (url === "/api/admin/apps/chat" && method === "PATCH") {
      return Promise.resolve(overrides.statePatch?.() ?? json({ app: { ...APP, state: "public_off" } }));
    }
    if (url === "/api/admin/apps/chat/beta-subjects" && method === "GET") {
      return Promise.resolve(json({ items: [{ appKey: "chat", subjectType: "account", subjectId: "u1", username: "linxiao", displayName: "林晓", createdAt: "2026-12-01T00:00:00.000Z" }] }));
    }
    if (url === "/api/admin/apps/chat/beta-subjects" && method === "POST") {
      return Promise.resolve(overrides.betaAdd?.() ?? json({ ok: true }));
    }
    if (url.startsWith("/api/admin/apps/chat/beta-subjects/") && method === "DELETE") {
      return Promise.resolve(overrides.betaRemove?.() ?? json({ ok: true }));
    }
    if (url === "/api/admin/apps/chat/authorizations" && method === "GET") {
      return Promise.resolve(json({ items: [{ id: "a1", appKey: "chat", subjectType: "account", accountId: "u1", status: "active", source: "admin" }] }));
    }
    if (url === "/api/admin/apps/chat/authorizations" && method === "POST") {
      return Promise.resolve(overrides.authGrant?.() ?? json({ ok: true }));
    }
    if (url === "/api/admin/apps/chat/authorizations" && method === "DELETE") {
      return Promise.resolve(overrides.authRevoke?.() ?? json({ ok: true }));
    }
    if (url.startsWith("/api/admin/accounts?")) return Promise.resolve(json({ total: ACCOUNTS.length, page: 1, pageSize: 100, items: ACCOUNTS }));
    if (url.startsWith("/api/admin/customers?")) return Promise.resolve(json({ total: 0, page: 1, pageSize: 100, items: [] }));
    if (url.startsWith("/api/admin/orgs?")) return Promise.resolve(json({ total: 1, page: 1, pageSize: 100, items: [{ id: "o1", name: "远山设计", role: "owner", status: "active", seatLimit: 5, seatsUsed: 1 }] }));
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
}

async function openManage() {
  renderPage();
  expect(await screen.findByText("Chat")).toBeInTheDocument();
  fireEvent.click(screen.getByRole("button", { name: "管理应用" }));
  return await screen.findByRole("dialog", { name: /管理应用「Chat」/ });
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("AdminAppsPage", () => {
  it("分类与状态枚举中文映射：不渲染英文分类名", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getAllByText("产品应用").length).toBeGreaterThan(0);
    expect(screen.getByText("尝鲜名单")).toBeInTheDocument();
    expect(screen.queryByText("product")).toBeNull();
    expect(screen.queryByText("beta")).toBeNull();
  });

  it("停止服务：必须勾选二次确认，PATCH body {state} 切换后刷新", async () => {
    mockApi();
    const dialog = await openManage();
    fireEvent.click(within(dialog).getByRole("radio", { name: /停止服务/ }));
    expect(within(dialog).getByText("停止服务影响")).toBeInTheDocument();
    const confirmButton = within(dialog).getByRole("button", { name: "停止服务" }) as HTMLButtonElement;
    expect(confirmButton.disabled).toBe(true);

    fireEvent.click(within(dialog).getByRole("checkbox", { name: /我了解停止服务的影响/ }));
    await waitFor(() => expect(confirmButton.disabled).toBe(false));
    fireEvent.click(confirmButton);

    await waitFor(() => {
      expect(bodyOf("/api/admin/apps/chat", "PATCH")).toEqual({ state: "public_off" });
    });
  });

  it("切换状态：选择公开后 PATCH body {state}", async () => {
    mockApi({ statePatch: () => json({ app: { ...APP, state: "public_on" } }) });
    const dialog = await openManage();
    fireEvent.click(within(dialog).getByRole("radio", { name: /公开/ }));
    fireEvent.click(within(dialog).getByRole("button", { name: "切换状态" }));
    await waitFor(() => {
      expect(bodyOf("/api/admin/apps/chat", "PATCH")).toEqual({ state: "public_on" });
    });
  });

  it("beta 名单：展示名单、添加主体 POST {subjectType,subjectId}、移除 DELETE path", async () => {
    mockApi();
    const dialog = await openManage();
    expect(await within(dialog).findByText("林晓")).toBeInTheDocument();

    /* 添加：选择账号 u1 后加入名单 */
    const subjectTrigger = within(dialog).getByLabelText("名单对象");
    fireEvent.pointerDown(subjectTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(subjectTrigger);
    const option = await screen.findByRole("option", { name: /林晓/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    fireEvent.click(within(dialog).getByRole("button", { name: "加入名单" }));

    await waitFor(() => {
      expect(bodyOf("/api/admin/apps/chat/beta-subjects", "POST")).toEqual({
        subjectType: "account",
        subjectId: "u1",
      });
    });

    /* 移除：DELETE /beta-subjects/account/u1 */
    fireEvent.click(within(dialog).getByRole("button", { name: "移除" }));
    await waitFor(() => {
      const call = fetchMock.mock.calls.find(
        ([input, init]) =>
          String(input) === "/api/admin/apps/chat/beta-subjects/account/u1" &&
          (init as RequestInit | undefined)?.method === "DELETE",
      );
      expect(call).toBeTruthy();
    });
  });

  it("应用授权：展示名单、授予 POST {accountId}、重复 409 可读展示", async () => {
    mockApi({
      authGrant: () =>
        json({ code: "E_CONFLICT", message: "该主体已开通此应用" }, 409),
    });
    const dialog = await openManage();
    expect(await within(dialog).findByText("应用授权")).toBeInTheDocument();
    /* 授权名单行（与 beta 名单同名主体各出现一次） */
    expect(within(dialog).getAllByText("林晓").length).toBeGreaterThanOrEqual(1);

    const grantTrigger = within(dialog).getByLabelText("授权对象");
    fireEvent.pointerDown(grantTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(grantTrigger);
    const option = await screen.findByRole("option", { name: /林晓/ });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);
    fireEvent.click(within(dialog).getByRole("button", { name: "开通应用" }));

    await waitFor(() => {
      expect(bodyOf("/api/admin/apps/chat/authorizations", "POST")).toEqual({ accountId: "u1" });
    });
    expect(await within(dialog).findByText("该主体已开通此应用")).toBeInTheDocument();
  });

  it("应用授权回收：确认后 DELETE body {accountId}", async () => {
    mockApi();
    const dialog = await openManage();
    fireEvent.click(await within(dialog).findByRole("button", { name: "回收授权" }));
    const alert = await screen.findByRole("alertdialog");
    expect(within(alert).getByText("回收应用授权？")).toBeInTheDocument();
    fireEvent.click(within(alert).getByRole("button", { name: "回收授权" }));

    await waitFor(() => {
      expect(bodyOf("/api/admin/apps/chat/authorizations", "DELETE")).toEqual({ accountId: "u1" });
    });
  });

  it("授权名单为组织时回收发送 {orgId}", async () => {
    fetchMock.mockImplementation((input, init) => {
      const url = String(input);
      const method = (init as RequestInit | undefined)?.method ?? "GET";
      if (url === "/api/admin/apps" && method === "GET") return Promise.resolve(json({ items: [APP] }));
      if (url === "/api/admin/apps/chat/beta-subjects") return Promise.resolve(json({ items: [] }));
      if (url === "/api/admin/apps/chat/authorizations" && method === "GET") {
        return Promise.resolve(json({ items: [{ id: "a2", appKey: "chat", subjectType: "org", orgId: "o1", status: "active", source: "admin" }] }));
      }
      if (url === "/api/admin/apps/chat/authorizations" && method === "DELETE") return Promise.resolve(json({ ok: true }));
      if (url.startsWith("/api/admin/accounts?")) return Promise.resolve(json({ total: 0, page: 1, pageSize: 100, items: [] }));
      if (url.startsWith("/api/admin/customers?")) return Promise.resolve(json({ total: 0, page: 1, pageSize: 100, items: [] }));
      if (url.startsWith("/api/admin/orgs?")) return Promise.resolve(json({ total: 1, page: 1, pageSize: 100, items: [{ id: "o1", name: "远山设计", role: "owner", status: "active", seatLimit: 5, seatsUsed: 1 }] }));
      return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
    });
    vi.stubGlobal("fetch", fetchMock);
    const dialog = await openManage();
    fireEvent.click(await within(dialog).findByRole("button", { name: "回收授权" }));
    const alert = await screen.findByRole("alertdialog");
    fireEvent.click(within(alert).getByRole("button", { name: "回收授权" }));
    await waitFor(() => {
      expect(bodyOf("/api/admin/apps/chat/authorizations", "DELETE")).toEqual({ orgId: "o1" });
    });
  });
});

describe("AdminAppsPage 触控面（390）", () => {
  it("页头刷新/分类页签/管理按钮带 44px 触控类", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("max-md:h-11");
    expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("pointer-coarse:h-11");
    const tab = screen.getByRole("tab", { name: "全部" });
    expect(tab.className).toContain("max-md:min-h-11");
    expect(tab.className).toContain("pointer-coarse:min-h-11");
    const manage = screen.getByRole("button", { name: "管理应用" });
    expect(manage.className).toContain("max-md:h-11");
  });
describe("AdminAppsPage · 管理应用对话框三段标准布局", () => {
  it("管理应用对话框为 split 三段：header 固定、DialogBody 唯一滚动、footer 固定", async () => {
    mockApi();
    const dialog = await openManage();
    const info = splitDialogSummary(dialog);
    expect(info.isSplit).toBe(true);
    expect(info.headerHasPadding).toBe(true);
    expect(info.bodyIsScrollContainer).toBe(true);
    expect(info.footerFixed).toBe(true);
    expect(info.footerNoNegativeMargin).toBe(true);
    expect(info.allOk).toBe(true);
  });
});

});
