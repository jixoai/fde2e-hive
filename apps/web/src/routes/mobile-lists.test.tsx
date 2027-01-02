// FDE2E Hive web —— 390 断点卡片化单测（账户管理 / 邀请注册 / API 令牌）
//
// 断言两件事：① `useIsMobile` 为真时渲染官方 Item 卡片列表、**不渲染**表格 DOM；
// ② ≥768 时回到表格（caption + th scope 语义完整）。断点切换只有一个渲染分支，
// 避免「表格与卡片双 DOM」的重复语义与重复焦点。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { AdminAccountsPage } from "@/routes/admin/accounts-page";
import { AdminOrgsPage } from "@/routes/admin/orgs-page";
import { AdminOrgDetailPage } from "@/routes/admin/org-detail-page";
import { AdminOrgCreationRequestsPage } from "@/routes/admin/org-creation-requests-page";
import { AdminInviteRegistrationsPage } from "@/routes/admin/invite-registrations-page";
import { AccountPage } from "@/routes/account-page";
import { TokensPage } from "@/routes/tokens-page";
import type { AccountsPage, ApiToken, InviteRegistrationsPage } from "@/lib/api";
import { json, makeMe, mountApi, renderPage } from "@/test/list-harness";

const mobile = vi.hoisted(() => ({ value: false }));
vi.mock("@/hooks/use-mobile", () => ({ useIsMobile: () => mobile.value }));
vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const ACCOUNTS: AccountsPage = {
  total: 2,
  page: 1,
  pageSize: 20,
  items: [
    {
      id: "u1",
      username: "alice",
      displayName: "Alice",
      email: "alice@users.hive.internal",
      role: null,
      banned: false,
      kind: "personal",
      parentAccountId: null,
      createdVia: "internal",
      mustChangePassword: false,
      initialPasswordExpiresAt: null,
      createdAt: "2026-11-01T08:00:00.000Z",
      banReason: null,
      banExpires: null,
      capabilities: [{ capability: "chat.basic", source: "manual", expiresAt: null }],
    },
    {
      id: "u2",
      username: "bob",
      displayName: "Bob",
      email: "bob@users.hive.internal",
      role: null,
      banned: true,
      kind: "personal",
      parentAccountId: null,
      createdVia: "open",
      mustChangePassword: false,
      initialPasswordExpiresAt: null,
      createdAt: "2026-11-02T08:00:00.000Z",
      banReason: "违反使用条款",
      banExpires: null,
      capabilities: [],
    },
  ],
};

const INVITE_REGISTRATIONS: InviteRegistrationsPage = {
  total: 1,
  page: 1,
  pageSize: 20,
  items: [
    {
      id: "i1",
      code: "HIVE-AAAA-0001",
      createdBy: "u-admin",
      note: "发给市场部",
      maxUses: 3,
      usedCount: 1,
      grants: ["chat.basic"],
      expiresAt: "2026-12-01T00:00:00.000Z",
      revokedAt: null,
      createdAt: "2026-11-01T08:00:00.000Z",
      status: "active",
    },
  ],
};

const TOKEN: ApiToken = {
  id: "tk-1",
  name: "CI 部署",
  start: "hive_ci",
  scopes: ["domains:read"],
  expiresAt: "2027-02-01T00:00:00.000Z",
  createdAt: "2026-11-01T10:00:00.000Z",
  lastRequest: null,
};

function handler(url: string) {
  if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
  if (url.startsWith("/api/admin/accounts")) return json(ACCOUNTS);
  if (url.startsWith("/api/admin/invite-registrations")) return json(INVITE_REGISTRATIONS);
  if (url.startsWith("/api/tokens")) return json({ total: 1, items: [TOKEN] });
  throw new Error(`unexpected request: ${url}`);
}

afterEach(() => {
  mobile.value = false;
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("390 断点卡片化", () => {
  it("账户管理：<768 渲染卡片列表且无表格 DOM，行操作菜单可达", async () => {
    mobile.value = true;
    mountApi(handler);
    renderPage(<AdminAccountsPage />, { route: "/users", isAdmin: true });

    expect(await screen.findByText("alice")).toBeInTheDocument();
    /* 分页页脚内含 pagination 的 <ul>（隐式 list 角色），卡片列表以 data-slot 定位避免二义。 */
    const list = document.querySelector<HTMLElement>('[data-slot="mobile-card-list"]');
    expect(list).not.toBeNull();
    expect(within(list!).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.getByText("已禁用")).toBeInTheDocument();
    expect(screen.getByText("开放注册")).toBeInTheDocument();

    const trigger = screen.getByRole("button", { name: "员工 alice 的更多操作" });
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    expect(await screen.findByRole("menuitem", { name: "查看详情" })).toBeInTheDocument();
    /* Esc 关闭菜单，焦点归还触发行按钮（design §3.4）。 */
    fireEvent.keyDown(document.body, { key: "Escape" });
    await waitFor(() => expect(screen.queryByRole("menuitem", { name: "查看详情" })).toBeNull());
    expect(trigger).toHaveFocus();
  });

  it("账户管理：≥768 回到表格并带 caption/scope 语义", async () => {
    mountApi(handler);
    renderPage(<AdminAccountsPage />, { route: "/users", isAdmin: true });

    const table = await screen.findByRole("table");
    expect(within(table).getByText("全站员工列表")).toBeInTheDocument();
    for (const header of within(table).getAllByRole("columnheader")) {
      expect(header).toHaveAttribute("scope", "col");
    }
    expect(screen.queryByRole("list")).toBeNull();
  });

  it("邀请注册：<768 卡片内复制与吊销菜单可达", async () => {
    mobile.value = true;
    mountApi(handler);
    renderPage(<AdminInviteRegistrationsPage />, { route: "/invite-registrations", isAdmin: true });

    expect(await screen.findByText("HIVE-••••-0001")).toBeInTheDocument();
    const list = document.querySelector<HTMLElement>('[data-slot="mobile-card-list"]');
    expect(list).not.toBeNull();
    expect(within(list!).getAllByRole("listitem")).toHaveLength(1);
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.getByText("使用 1 / 3")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制邀请码" })).toBeInTheDocument();
    expect(
      screen.getByRole("button", { name: "打开邀请注册操作菜单" }),
    ).toBeInTheDocument();
  });

  it("API 令牌：<768 卡片展示作用域与到期，操作菜单可达", async () => {
    mobile.value = true;
    mountApi(handler);
    renderPage(<TokensPage />, { route: "/tokens" });

    expect(await screen.findByText("CI 部署")).toBeInTheDocument();
    const list = screen.getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
    expect(screen.queryByRole("table")).toBeNull();
    /* 一级视图是人话作用域；原始标识只留在 title。 */
    expect(screen.getByText("读取域名")).toBeInTheDocument();
    expect(screen.queryByText("domains:read")).toBeNull();
    expect(screen.getByTitle("读取域名 · 技术标识 domains:read")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "令牌 CI 部署 的更多操作" })).toBeInTheDocument();
  });

  it("账号信息：显示名字与用户名，不展示 realm/角色/能力等内部术语", async () => {
    mobile.value = true;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        return json({
          ...makeMe({ role: "admin", realm: "internal", actorKind: "human" }),
          capabilities: [{ capability: "chat.basic", source: "manual", expiresAt: null }],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AccountPage />, { route: "/account" });

    expect(await screen.findByText("账号信息")).toBeInTheDocument();
    expect(screen.getByText("Alice")).toBeInTheDocument();
    expect(screen.getByText("alice")).toBeInTheDocument();
    expect(screen.queryByText(/管理员|普通用户|人类员工|AI 员工|外部|内部/)).toBeNull();
    expect(screen.queryByText("基础对话")).toBeNull();
  });
});

describe("管理端 390 触控热区与卡片化（C P1-7）", () => {
  it("组织审核：<768 卡片化且页签/行内按钮带触控热区类", async () => {
    mobile.value = true;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return json({
          total: 1,
          page: 1,
          pageSize: 20,
          items: [
            {
              id: "oreq-1",
              name: "远山设计",
              note: "团队协作",
              status: "pending",
              rejectReason: null,
              orgId: null,
              createdAt: "2026-12-29T09:00:00.000Z",
              reviewedAt: null,
              requesterName: "林晓",
              requesterUsername: "linxiao",
              requesterEmail: null,
            },
          ],
        });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AdminOrgCreationRequestsPage />, { route: "/org-requests", isAdmin: true });

    expect(await screen.findByText("远山设计")).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    /* 页签走 PageTabs 标准：列表 h-8 + max-md:h-12（48px），触发 h-full（47px ≥44）、shrink-0。 */
    const requestTabs = screen.getByRole("tablist", { name: "申请状态" });
    expect(requestTabs.className).toContain("h-8");
    expect(requestTabs.className).toContain("max-md:h-12");
    expect(requestTabs.className).not.toContain("h-auto");
    expect(requestTabs.className).not.toContain("flex-wrap");
    expect(requestTabs.closest('[data-slot="page-tabs-scroll"]')?.className).toContain("overflow-x-auto");
    for (const tab of screen.getAllByRole("tab")) {
      expect(tab.className).toContain("h-full");
      expect(tab.className).toContain("shrink-0");
    }
    const approve = screen.getByRole("button", { name: /批准/ });
    expect(approve.className).toContain("max-md:h-11");
    expect(approve.className).toContain("pointer-coarse:h-11");
  });

  it("组织列表：行「管理组织」链接与页头按钮带触控热区类", async () => {
    mobile.value = true;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url.startsWith("/api/admin/orgs?")) {
        return json({
          total: 1,
          page: 1,
          pageSize: 50,
          items: [
            {
              id: "o1",
              name: "远山设计",
              slug: "yuanshan",
              status: "active",
              ownerAccountId: "o-owner",
              ownerUsername: "linxiao",
              ownerDisplayName: "林晓",
              seatLimit: 5,
              seatsUsed: 3,
            },
          ],
        });
      }
      if (url.startsWith("/api/admin/org-creation-requests?")) {
        return json({ total: 0, page: 1, pageSize: 100, items: [] });
      }
      if (url.startsWith("/api/admin/customers?")) {
        return json({ total: 0, page: 1, pageSize: 100, items: [] });
      }
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AdminOrgsPage />, { route: "/orgs", isAdmin: true });

    expect(await screen.findByText("远山设计")).toBeInTheDocument();
    const manage = screen.getByText("管理组织").closest("a");
    expect(manage?.className).toContain("max-md:h-11");
    expect(manage?.className).toContain("pointer-coarse:h-11");
    const createButton = screen.getByRole("button", { name: /创建组织/ });
    expect(createButton.className).toContain("max-md:h-11");
    expect(createButton.className).toContain("pointer-coarse:h-11");
  });

  it("组织详情：RowActions 与弹层 Input 带 44px 触控类", async () => {
    mobile.value = true;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/admin/orgs/org-ys") {
        return json({
          org: {
            id: "org-ys",
            name: "远山设计",
            slug: "yuanshan",
            status: "active",
            ownerAccountId: "u-owner",
            ownerUsername: "linxiao",
            ownerDisplayName: "林晓",
            seatLimit: 5,
            seatsUsed: 1,
          },
          members: [
            { accountId: "u-owner", username: "linxiao", displayName: "林晓", role: "owner", status: "active", joinedAt: "2026-12-01T00:00:00.000Z" },
            { accountId: "u-m1", username: "suhe", displayName: "苏禾", role: "member", status: "active", joinedAt: "2026-12-02T00:00:00.000Z" },
          ],
          invitations: [],
          grants: [],
          authorizations: [],
        });
      }
      if (url.startsWith("/api/admin/permission-templates")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(
      <Routes>
        <Route path="/orgs/:id" element={<AdminOrgDetailPage />} />
      </Routes>,
      { route: "/orgs/org-ys", isAdmin: true },
    );

    expect(await screen.findByRole("heading", { name: "远山设计" })).toBeInTheDocument();
    const rowAction = screen.getByRole("button", { name: "操作成员 suhe" });
    expect(rowAction.className).toContain("max-md:size-11");
    expect(rowAction.className).toContain("pointer-coarse:size-11");

    fireEvent.click(screen.getAllByRole("button", { name: /添加成员/ })[0]);
    const dialog = await screen.findByRole("dialog", { name: "添加成员" });
    const input = within(dialog).getByLabelText("用户名");
    expect(input.className).toContain("max-md:min-h-11");
    expect(input.className).toContain("pointer-coarse:min-h-11");
  });

  it("组织详情：<768 成员改为卡片列表（无表格），页签带触控热区类", async () => {
    mobile.value = true;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ role: "admin" }));
      if (url === "/api/admin/orgs/org-ys") {
        return json({
          org: {
            id: "org-ys",
            name: "远山设计",
            slug: "yuanshan",
            status: "active",
            ownerAccountId: "u-owner",
            ownerUsername: "linxiao",
            ownerDisplayName: "林晓",
            seatLimit: 5,
            seatsUsed: 1,
          },
          members: [
            { accountId: "u-owner", username: "linxiao", displayName: "林晓", role: "owner", status: "active", joinedAt: "2026-12-01T00:00:00.000Z" },
          ],
          invitations: [],
          grants: [],
          authorizations: [],
        });
      }
      if (url.startsWith("/api/admin/permission-templates")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(
      <Routes>
        <Route path="/orgs/:id" element={<AdminOrgDetailPage />} />
      </Routes>,
      { route: "/orgs/org-ys", isAdmin: true },
    );

    expect(await screen.findByRole("heading", { name: "远山设计" })).toBeInTheDocument();
    expect(screen.queryByRole("table")).toBeNull();
    const orgTabs = screen.getByRole("tablist", { name: "组织页面" });
    expect(orgTabs.className).toContain("h-8");
    expect(orgTabs.className).toContain("max-md:h-12");
    expect(orgTabs.closest('[data-slot="page-tabs-scroll"]')?.className).toContain("overflow-x-auto");
    for (const tab of screen.getAllByRole("tab")) {
      expect(tab.className).toContain("h-full");
      expect(tab.className).toContain("shrink-0");
    }
  });
});
