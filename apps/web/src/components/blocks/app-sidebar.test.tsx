// FDE2E Hive web —— 侧栏「AI 员工直达」关系门单测（change feat-agent-default-quick-access）
//
// 锁定：hive 侧栏按 `GET /api/agent-quick-access` 返回是否有挂靠来显隐「员工管理」组的
// 「AI 员工直达」条目——有挂靠的非 admin 也能看到该组（仅此一项），无挂靠或查询失败时
// 该条目隐藏且不崩溃；accounts 入口不请求该端点、不受影响。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AppSidebar } from "@/components/blocks/app-sidebar";
import { SidebarProvider } from "@/components/ui/sidebar";
import type { Account } from "@/lib/api";
import { EntryProvider } from "@/lib/entry-context";
import { json, makeMe, mountApi, mountMobileViewport, resetViewport } from "@/test/list-harness";

function renderSidebar(
  entry: "hive" | "accounts",
  account: Account,
  isAdmin = false,
  handler?: Parameters<typeof mountApi>[0],
  options: { collapsed?: boolean } = {},
) {
  mountApi(handler ?? ((url) => {
    if (url.startsWith("/api/auth/me")) return json({ ...makeMe(account), capabilities: [] });
    if (url.startsWith("/api/agent-quick-access")) return json({ items: [] });
    throw new Error(`unexpected request: ${url}`);
  }));
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <EntryProvider entry={entry}>
        <MemoryRouter initialEntries={["/agent-quick-access"]}>
          <SidebarProvider defaultOpen={options.collapsed !== true}>
            <AppSidebar account={account} isAdmin={isAdmin} />
          </SidebarProvider>
        </MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

const QUICK_ITEM = {
  id: "att-quick-1",
  agentAccountId: "agent-1",
  agentUsername: "apple-agent",
  agentDisplayName: "Apple",
  createdAt: "2026-12-20T10:12:00.000Z",
  expiresAt: null,
  quickLoginToken: "hive_tok",
  quickLoginTokenPrefix: "hive_tok",
  quickLoginTokenExpiresAt: null,
};

afterEach(() => {
  vi.unstubAllGlobals();
  resetViewport();
  window.localStorage.clear();
});

describe("AppSidebar AI 员工直达关系门", () => {
  it("有挂靠的 non-admin internal：员工管理组只显示「AI 员工直达」", async () => {
    const account = makeMe({ realm: "internal", role: "user" }).account;
    renderSidebar("hive", account, false, (url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal", role: "user" }));
      if (url.startsWith("/api/agent-quick-access")) return json({ items: [QUICK_ITEM] });
      throw new Error(`unexpected request: ${url}`);
    });
    expect(await screen.findByRole("link", { name: "AI 员工直达" })).toBeInTheDocument();
    expect(screen.getByText("员工管理")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "员工列表" })).toBeNull();
    expect(screen.queryByRole("link", { name: "能力分配" })).toBeNull();
  });

  it("无挂靠的 non-admin internal：不出现员工管理组与直达条目", async () => {
    const account = makeMe({ realm: "internal", role: "user" }).account;
    renderSidebar("hive", account, false);
    // 等待 quick-access 请求完成后断言隐藏
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByRole("link", { name: "AI 员工直达" })).toBeNull();
    expect(screen.queryByText("员工管理")).toBeNull();
  });

  it("查询失败（503）时静默隐藏，不崩溃", async () => {
    const account = makeMe({ realm: "internal", role: "user" }).account;
    renderSidebar("hive", account, false, (url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal", role: "user" }));
      if (url.startsWith("/api/agent-quick-access")) return json({ code: "E_INTERNAL", message: "x" }, 503);
      throw new Error(`unexpected request: ${url}`);
    });
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.queryByRole("link", { name: "AI 员工直达" })).toBeNull();
    expect(screen.queryByText("员工管理")).toBeNull();
    expect(screen.getByRole("complementary", { name: "侧栏" })).toBeInTheDocument();
  });

  it("admin 无挂靠：员工管理组只有四个既有条目", async () => {
    const account = makeMe({ realm: "internal", role: "admin" }).account;
    renderSidebar("hive", account, true, (url) => {
      if (url.startsWith("/api/auth/me")) return json({ ...makeMe({ realm: "internal", role: "admin" }), capabilities: [] });
      if (url.startsWith("/api/agent-quick-access")) return json({ items: [] });
      throw new Error(`unexpected request: ${url}`);
    });
    expect(await screen.findByRole("link", { name: "员工列表" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "能力分配" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "AI 员工直达" })).toBeNull();
  });

  it("admin 有挂靠：员工管理组含四个条目 + AI 员工直达", async () => {
    const account = makeMe({ realm: "internal", role: "admin" }).account;
    renderSidebar("hive", account, true, (url) => {
      if (url.startsWith("/api/auth/me")) return json({ ...makeMe({ realm: "internal", role: "admin" }), capabilities: [] });
      if (url.startsWith("/api/agent-quick-access")) return json({ items: [QUICK_ITEM] });
      throw new Error(`unexpected request: ${url}`);
    });
    expect(await screen.findByRole("link", { name: "AI 员工直达" })).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "员工列表" })).toBeInTheDocument();
  });

  it("accounts 入口不请求 /api/agent-quick-access", async () => {
    const calls: string[] = [];
    const account = makeMe({ realm: "internal", role: "user" }).account;
    renderSidebar("accounts", account, false, (url) => {
      calls.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal", role: "user" }));
      throw new Error(`unexpected request: ${url}`);
    });
    await screen.findByRole("complementary", { name: "侧栏" });
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(calls.some((url) => url.startsWith("/api/agent-quick-access"))).toBe(false);
  });

  it("accounts 入口收起态：品牌图不再被 SidebarMenuButton 的 overflow-hidden 二次裁剪（含直接壳层与折叠）", async () => {
    const account = makeMe({ realm: "external", role: "user" }).account;
    const { container } = renderSidebar("accounts", account, false, undefined, { collapsed: true });
    await screen.findByRole("complementary", { name: "侧栏" });
    const root = container.querySelector('[data-slot="sidebar"]');
    expect(root?.getAttribute("data-collapsible")).toBe("icon");
    const img = container.querySelector('img[data-slot="account-brand-mark"]');
    expect(img).not.toBeNull();
    /* 直接壳层＝侧栏品牌按钮：旧代码 class 有 overflow-hidden（收起态 size-8 与图标同盒 → 裁掉超椭圆四角）。 */
    const button = img?.closest('[data-slot="sidebar-menu-button"]');
    expect(button).not.toBeNull();
    expect(button?.className).not.toContain("overflow-hidden");
    expect(button?.className).toContain("overflow-visible");
    /* img 到直接壳层之间不存在任何 overflow-hidden 容器。 */
    const chain: Element[] = [];
    for (let node = img?.parentElement ?? null; node && node !== button; node = node.parentElement) {
      chain.push(node);
    }
    expect(chain.every((node) => !node.className.includes("overflow-hidden"))).toBe(true);
    /* 收起态文字显式隐藏（避免 visible 溢出），展开态仍显示。 */
    const text = button?.querySelector("span.group-data-\\[collapsible\\=icon\\]\\:hidden");
    expect(text).not.toBeNull();
  });

  it("accounts 入口收起态：品牌链接保有人可读可访问名（FDE2E 账号）", async () => {
    const account = makeMe({ realm: "external", role: "user" }).account;
    renderSidebar("accounts", account, false, undefined, { collapsed: true });
    await screen.findByRole("complementary", { name: "侧栏" });
    /* 收起态品牌文字被 group-data-[collapsible=icon]:hidden 隐藏后，链接不得变成无名链接。 */
    const brandLink = screen.getByRole("link", { name: "FDE2E 账号" });
    expect(brandLink).toHaveAttribute("aria-label", "FDE2E 账号");
    expect(brandLink).toHaveAccessibleName("FDE2E 账号");
    expect(brandLink).toHaveAttribute("href", "/");
    /* role name 唯一（不出现第二个同名 link）。 */
    expect(screen.getAllByRole("link", { name: "FDE2E 账号" })).toHaveLength(1);
  });

  it("accounts 入口展开态：品牌链接可访问名仍由品牌文案承担（不叠 aria-label）", async () => {
    const account = makeMe({ realm: "external", role: "user" }).account;
    const { container } = renderSidebar("accounts", account, false);
    await screen.findByRole("complementary", { name: "侧栏" });
    const brandLink = container.querySelector('a[data-slot="sidebar-menu-button"]');
    expect(brandLink).not.toBeNull();
    expect(brandLink).not.toHaveAttribute("aria-label");
    expect(brandLink).toHaveAccessibleName(/FDE2E/);
    expect(brandLink).toHaveAccessibleName(/account\.fde2e\.com/);
  });

  it("accounts 入口移动抽屉打开（state=collapsed + isMobile=true，如 1280 收起后缩到 390）：不叠 aria-label，名称含账号文案", async () => {
    const account = makeMe({ realm: "external", role: "user" }).account;
    mountMobileViewport();
    const { container } = renderSidebar("accounts", account, false, undefined, { collapsed: true });
    /* 抽屉初始关闭：用侧栏快捷键（Ctrl+B）打开移动抽屉；state 仍为 collapsed（defaultOpen=false）。 */
    fireEvent.keyDown(document, { key: "b", ctrlKey: true });
    const brandLink = await screen.findByRole("link", { name: /account\.fde2e\.com/ });
    /* 移动抽屉内可见品牌文字，不得叠桌面收起态专用的 aria-label。 */
    expect(brandLink).not.toHaveAttribute("aria-label");
    expect(brandLink).toHaveAccessibleName(/FDE2E/);
    expect(brandLink).toHaveAccessibleName(/account\.fde2e\.com/);
    expect(brandLink).toHaveAttribute("href", "/");
    expect(brandLink.closest('[data-slot="sidebar"]')?.getAttribute("data-mobile")).toBe("true");
    /* 移动抽屉不产生「仅桌面收起态」的可访问名：FDE2E 账号 的 role name 不存在。 */
    expect(screen.queryByRole("link", { name: "FDE2E 账号" })).toBeNull();
    /* 可见文字仍显示（不是仅图标态）。 */
    expect(container.ownerDocument.body.textContent).toContain("account.fde2e.com");
  });

  it("hive 入口收起态：品牌位保持 SidebarMenuButton 原语 overflow-hidden（仅 accounts 覆盖）", async () => {
    const account = makeMe({ realm: "internal", role: "admin" }).account;
    const { container } = renderSidebar("hive", account, true, undefined, { collapsed: true });
    await screen.findByRole("complementary", { name: "侧栏" });
    const brand = container.querySelector('[data-slot="brand-mark"]');
    const button = brand?.closest('[data-slot="sidebar-menu-button"]');
    expect(brand).not.toBeNull();
    expect(button?.className).toContain("overflow-hidden");
    expect(button?.className).not.toContain("overflow-visible");
  });
});
