// FDE2E Hive web —— 管理端 · 应用管理页 /apps/manage 单测（原 /apps 管理用例迁移：状态切换 / beta 名单 / 应用授权 / 图标 / 390 触控 / 对话框 split）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { AdminAppsManagePage } from "@/routes/admin/apps-manage-page";
import type { AdminApp } from "@/lib/api";
import { ChromeTitleProbe } from "@/test/list-harness";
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
        <PageChromeProvider>
          <ChromeTitleProbe />
          <AdminAppsManagePage />
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

const CATALOG_APPS: AdminApp[] = [
  APP,
  { ...APP, key: "tokenapi", name: "TokenAPI", description: "模型调用接入服务", defaultTemplateId: null },
  { ...APP, key: "dive", name: "Dive 远程配置", description: "远程配置设备注册与同步", defaultTemplateId: null },
  { ...APP, key: "bugsink", name: "Bugsink", description: "错误追踪与事件归集", category: "integration" },
  { ...APP, key: "skills", name: "Skills", description: "技能库管理", category: "integration" },
  { ...APP, key: "magpie", name: "Magpie 服务", description: "AI 服务绑定与转发", category: "integration" },
  { ...APP, key: "models", name: "模型管理", description: "模型配置档管理", category: "integration" },
  { ...APP, key: "contact", name: "联系线索", description: "官网联系表单与线索收件箱", category: "module", visibleRealms: ["internal"] },
  { ...APP, key: "tunnels", name: "隧道", description: "隧道自助接入", category: "access", visibleRealms: ["internal"] },
  { ...APP, key: "domains", name: "域名", description: "域名自助接入", category: "access", visibleRealms: ["internal"] },
  { ...APP, key: "webrtc", name: "WebRTC", description: "实时音视频自助接入", category: "access", visibleRealms: ["internal"] },
  { ...APP, key: "pay", name: "交易", description: "应用、渠道、订单、对账与通知交易模块", category: "module" },
];

const fetchMock = vi.fn<typeof fetch>();

function bodyOf(url: string, method: string) {
  const call = fetchMock.mock.calls.find(
    ([input, init]) =>
      String(input) === url && ((init as RequestInit | undefined)?.method ?? "GET") === method,
  );
  return call ? JSON.parse(String((call[1] as RequestInit).body ?? "null")) : null;
}

function mockApi(overrides: {
  apps?: AdminApp[];
  statePatch?: () => Response;
  betaAdd?: () => Response;
  betaRemove?: () => Response;
  authGrant?: () => Response;
  authRevoke?: () => Response;
} = {}) {
  fetchMock.mockImplementation((input, init) => {
    const url = String(input);
    const method = (init as RequestInit | undefined)?.method ?? "GET";
    if (url === "/api/admin/apps" && method === "GET") {
      return Promise.resolve(json({ items: overrides.apps ?? [APP] }));
    }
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

describe("AdminAppsManagePage（/apps/manage）", () => {
  it("页头注册标题「应用管理」，分类与状态枚举中文映射：不渲染英文分类名", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByRole("heading", { level: 1, name: "应用管理" })).toBeInTheDocument();
    expect(screen.getAllByText("产品应用").length).toBeGreaterThan(0);
    expect(screen.getByText("尝鲜名单")).toBeInTheDocument();
    expect(screen.queryByText("product")).toBeNull();
    expect(screen.queryByText("beta")).toBeNull();
  });

  it("分类筛选可切到「接入应用」并回「全部」", async () => {
    mockApi({ apps: CATALOG_APPS });
    renderPage();
    expect(await screen.findByText("TokenAPI")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("tab", { name: "接入应用" }));
    expect(await screen.findByText("隧道")).toBeInTheDocument();
    expect(screen.queryByText("TokenAPI")).toBeNull();
    fireEvent.click(screen.getByRole("tab", { name: "全部" }));
    expect(await screen.findByText("TokenAPI")).toBeInTheDocument();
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

  it("API 失败：错误态可重试，不伪造数据", async () => {
    fetchMock.mockResolvedValueOnce(json({ code: "E_NOT_FOUND", message: "not implemented" }, 404));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();
    expect(await screen.findByText("应用管理暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });
});

describe("AdminAppsManagePage 应用图标（原 12 卡管理页）", () => {
  it("12 张应用卡每张都渲染 AppIcon（data-slot=app-icon 与卡片数一致，位于标题前）", async () => {
    mockApi({ apps: CATALOG_APPS });
    renderPage();
    expect(await screen.findByText("TokenAPI")).toBeInTheDocument();
    const cards = document.querySelectorAll('[data-slot="card"]');
    const icons = document.querySelectorAll('[data-slot="app-icon"]');
    expect(cards.length).toBe(CATALOG_APPS.length);
    expect(icons.length).toBe(CATALOG_APPS.length);
    /* 每张卡的 CardHeader 内都有图标，且图标位于 CardTitle 之前（装饰性 aria-hidden）。 */
    for (const card of cards) {
      const icon = card.querySelector('[data-slot="card-header"] [data-slot="app-icon"]');
      const title = card.querySelector('[data-slot="card-title"]');
      expect(icon).not.toBeNull();
      expect(title).not.toBeNull();
      expect(icon?.getAttribute("aria-hidden")).toBe("true");
      expect(
        icon && title ? icon.compareDocumentPosition(title) & Node.DOCUMENT_POSITION_FOLLOWING : 0,
      ).toBeTruthy();
    }
  });

  it("已收录图标库 key 渲染官方母图 img，未收录 key 回退 lucide 字形 svg", async () => {
    mockApi({ apps: CATALOG_APPS });
    renderPage();
    expect(await screen.findByText("TokenAPI")).toBeInTheDocument();
    const iconOf = (name: string) => {
      const card = screen.getByText(name).closest('[data-slot="card"]');
      expect(card).not.toBeNull();
      return card?.querySelector('[data-slot="app-icon"]') ?? null;
    };
    /* 图标库在册 key（chat / tokenapi / dive / skills）：<img> 走官方名称路由，无字形。 */
    for (const [name, key] of [
      ["Chat", "chat"],
      ["TokenAPI", "tokenapi"],
      ["Dive 远程配置", "dive"],
      ["Skills", "skills"],
    ] as const) {
      const icon = iconOf(name);
      const img = icon?.querySelector("img");
      expect(img?.getAttribute("src")).toBe(`https://center.fde2e.com/icons/${key}/64.png`);
      expect(icon?.querySelector("svg")).toBeNull();
    }
    /* 未收录 key（bugsink / magpie / models / contact / tunnels / domains / webrtc / pay）：纯字形兜底。 */
    for (const name of ["Bugsink", "Magpie 服务", "模型管理", "联系线索", "隧道", "域名", "WebRTC", "交易"]) {
      const icon = iconOf(name);
      expect(icon?.querySelector("img")).toBeNull();
      expect(icon?.querySelector("svg")).not.toBeNull();
    }
    /* 全部图标节点计数：4 个 img + 8 个 svg = 12 张卡。 */
    expect(document.querySelectorAll('[data-slot="app-icon"] img').length).toBe(4);
    expect(document.querySelectorAll('[data-slot="app-icon"] svg').length).toBe(8);
  });
});

describe("AdminAppsManagePage 触控面（390）", () => {
  it("页头刷新/管理按钮带 44px 触控类；分类筛选使用 PageTabs（<md h-12、触发 h-full、外层滚动）", async () => {
    mockApi();
    renderPage();
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("max-md:h-11");
    expect(screen.getByRole("button", { name: /刷新/ }).className).toContain("pointer-coarse:h-11");
    const tab = screen.getByRole("tab", { name: "全部" });
    /* PageTabs 标准几何：<md h-12、触发 h-full（47px≥44）；列表自身无 overflow（line 下划线不被裁）。 */
    expect(tab.className).toContain("h-full");
    const list = tab.closest('[data-slot="tabs-list"]');
    expect(list?.className ?? "").toContain("max-md:h-12");
    expect(list?.className ?? "").not.toContain("h-auto");
    expect(tab.closest('[data-slot="page-tabs-scroll"]')).not.toBeNull();
    const manage = screen.getByRole("button", { name: "管理应用" });
    expect(manage.className).toContain("max-md:h-11");
    expect(manage.className).toContain("pointer-coarse:h-11");
  });
});

describe("AdminAppsManagePage · 管理应用对话框三段标准布局", () => {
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
