// FDE2E Hive web —— 「AI 员工直达」导航静默缓存与页面响亮态隔离集成测试
// （change feat-agent-default-quick-access，复核 P1-1）
//
// 同一 QueryClient、全局 staleTime 10s：先挂载侧栏（导航版静默 query 遇到 403/500 并缓存
// `{items:[]}`），再挂载 AgentQuickAccessPage 时页面必须真实请求并显示权限不足 / 可重试错误态，
// 而不是读导航的静默成功缓存渲染「还没有挂靠的 AI 员工」空态。
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { render, screen } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import { AppSidebar } from "@/components/blocks/app-sidebar";
import { SidebarProvider } from "@/components/ui/sidebar";
import { EntryProvider } from "@/lib/entry-context";
import { AgentQuickAccessPage } from "@/routes/agent-quick-access-page";
import { json, makeMe, mountApi } from "@/test/list-harness";

function renderWithClient(client: QueryClient, ui: React.ReactNode) {
  return render(
    <QueryClientProvider client={client}>
      <EntryProvider entry="hive">
        <MemoryRouter initialEntries={["/agent-quick-access"]}>{ui}</MemoryRouter>
      </EntryProvider>
    </QueryClientProvider>,
  );
}

function newSharedClient() {
  return new QueryClient({
    defaultOptions: {
      queries: { retry: false, staleTime: 10_000 },
      mutations: { retry: false },
    },
  });
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("AgentQuickAccess 导航静默缓存与页面态隔离", () => {
  it("侧栏先遇到 403，随后打开页面仍显示权限不足态（不是空态）", async () => {
    const account = makeMe({ realm: "internal", role: "user" }).account;
    const requests: string[] = [];
    mountApi((url) => {
      requests.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal", role: "user" }));
      if (url.startsWith("/api/agent-quick-access")) {
        return json({ code: "E_FORBIDDEN", message: "该功能仅对内部账号开放" }, 403);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    const client = newSharedClient();
    const sidebar = renderWithClient(
      client,
      <SidebarProvider>
        <AppSidebar account={account} isAdmin={false} />
      </SidebarProvider>,
    );
    // 等侧栏的静默查询完成（吞错为空列表）并隐藏菜单项
    await new Promise((resolve) => setTimeout(resolve, 30));
    expect(screen.queryByRole("link", { name: "AI 员工直达" })).toBeNull();
    const navCalls = requests.filter((url) => url.startsWith("/api/agent-quick-access")).length;
    expect(navCalls).toBe(1);
    sidebar.unmount();

    renderWithClient(client, <AgentQuickAccessPage />);
    expect(await screen.findByText("没有访问权限")).toBeInTheDocument();
    expect(screen.queryByText("还没有挂靠的 AI 员工")).toBeNull();
    // 页面使用独立 queryKey，真实发起了第二次请求
    const pageCalls = requests.filter((url) => url.startsWith("/api/agent-quick-access")).length;
    expect(pageCalls).toBe(2);
  });

  it("侧栏先遇到 500，随后打开页面仍显示可重试错误态（不是空态）", async () => {
    const account = makeMe({ realm: "internal", role: "user" }).account;
    const requests: string[] = [];
    mountApi((url) => {
      requests.push(url);
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal", role: "user" }));
      if (url.startsWith("/api/agent-quick-access")) {
        return json({ code: "E_INTERNAL", message: "服务暂时不可用" }, 500);
      }
      throw new Error(`unexpected request: ${url}`);
    });
    const client = newSharedClient();
    const sidebar = renderWithClient(
      client,
      <SidebarProvider>
        <AppSidebar account={account} isAdmin={false} />
      </SidebarProvider>,
    );
    await new Promise((resolve) => setTimeout(resolve, 30));
    sidebar.unmount();

    renderWithClient(client, <AgentQuickAccessPage />);
    expect(await screen.findByText("AI 员工直达加载失败")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
    expect(screen.queryByText("还没有挂靠的 AI 员工")).toBeNull();
  });

  it("侧栏成功缓存有挂靠时，页面独立请求并渲染列表（不互相污染）", async () => {
    const account = makeMe({ realm: "internal", role: "user" }).account;
    const item = {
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
    mountApi((url) => {
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal", role: "user" }));
      if (url.startsWith("/api/agent-quick-access")) return json({ items: [item] });
      throw new Error(`unexpected request: ${url}`);
    });
    const client = newSharedClient();
    const sidebar = renderWithClient(
      client,
      <SidebarProvider>
        <AppSidebar account={account} isAdmin={false} />
      </SidebarProvider>,
    );
    expect(await screen.findByRole("link", { name: "AI 员工直达" })).toBeInTheDocument();
    sidebar.unmount();
    renderWithClient(client, <AgentQuickAccessPage />);
    expect(await screen.findByText("Apple")).toBeInTheDocument();
  });
});
