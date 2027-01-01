// FDE2E Hive web —— 侧栏「AI 员工直达」关系门单测（change feat-agent-default-quick-access）
//
// 锁定：hive 侧栏按 `GET /api/agent-quick-access` 返回是否有挂靠来显隐「员工管理」组的
// 「AI 员工直达」条目——有挂靠的非 admin 也能看到该组（仅此一项），无挂靠或查询失败时
// 该条目隐藏且不崩溃；accounts 入口不请求该端点、不受影响。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AppSidebar } from "@/components/blocks/app-sidebar";
import { SidebarProvider } from "@/components/ui/sidebar";
import type { Account } from "@/lib/api";
import { EntryProvider } from "@/lib/entry-context";
import { json, makeMe, mountApi } from "@/test/list-harness";

function renderSidebar(
  entry: "hive" | "accounts",
  account: Account,
  isAdmin = false,
  handler?: Parameters<typeof mountApi>[0],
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
          <SidebarProvider>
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
});
