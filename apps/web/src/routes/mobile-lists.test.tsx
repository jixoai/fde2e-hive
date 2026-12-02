// FDE2E Hive web —— 390 断点卡片化单测（账户管理 / 邀请注册 / API 令牌）
//
// 断言两件事：① `useIsMobile` 为真时渲染官方 Item 卡片列表、**不渲染**表格 DOM；
// ② ≥768 时回到表格（caption + th scope 语义完整）。断点切换只有一个渲染分支，
// 避免「表格与卡片双 DOM」的重复语义与重复焦点。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { AdminAccountsPage } from "@/routes/admin/accounts-page";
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
    const list = screen.getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.queryByRole("table")).toBeNull();
    expect(screen.getByText("已禁用")).toBeInTheDocument();
    expect(screen.getByText("开放注册")).toBeInTheDocument();

    const trigger = screen.getByRole("button", { name: "账户 alice 的更多操作" });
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
    expect(within(table).getByText("全站账户列表")).toBeInTheDocument();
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
    const list = screen.getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(1);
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

  it("我的账户：能力清单人话化、有效期/未知能力可读，列表项带 listitem 语义", async () => {
    mobile.value = true;
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) {
        return json({
          ...makeMe({ role: "admin" }),
          capabilities: [
            { capability: "chat.basic", source: "manual", expiresAt: null },
            { capability: "files.read", source: "invite", expiresAt: "2099-01-01T00:00:00.000Z" },
            { capability: "ops.custom", source: "manual", expiresAt: null },
            { capability: "ops.legacy", source: "manual", expiresAt: "2020-01-01T00:00:00.000Z" },
          ],
        });
      }
      if (url.startsWith("/api/audit")) return json({ total: 0, items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AccountPage />, { route: "/account" });

    expect(await screen.findByText("基础对话")).toBeInTheDocument();
    expect(screen.getByText("读取文件")).toBeInTheDocument();
    expect(screen.getByText(/有效期至 2099-01-01/)).toBeInTheDocument();
    expect(screen.getByText(/已过期（2020-01-01/)).toBeInTheDocument();
    /* 未知能力不伪装：原文 +「未知能力」标注。 */
    expect(screen.getByText("ops.custom")).toBeInTheDocument();
    expect(screen.getByText("ops.legacy")).toBeInTheDocument();
    expect(screen.getAllByText("未知能力")).toHaveLength(2);

    const list = screen.getByRole("list");
    expect(within(list).getAllByRole("listitem")).toHaveLength(4);
  });
});
