// FDE2E Hive web —— accounts 用户端页面（首页/我的应用/我的组织/关联的应用）空态与错误态单测
import { afterEach, describe, expect, it, vi } from "vitest";
import { render, screen } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";

import { AccountsHomePage } from "@/routes/accounts/accounts-home-page";
import { MyAppsPage } from "@/routes/accounts/my-apps-page";
import { MyOrgsPage } from "@/routes/orgs/orgs-pages";
import { makeMe } from "@/test/list-harness";

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), { status, headers: { "Content-Type": "application/json" } });
}

function renderWith(ui: React.ReactNode) {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter>{ui}</MemoryRouter>
    </QueryClientProvider>,
  );
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("accounts 用户端页面", () => {
  it("我的应用：只渲染服务端返回的可用应用；空列表给引导空态", async () => {
    fetchMock.mockResolvedValueOnce(json({ items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);
    expect(await screen.findByText("还没有可用应用")).toBeInTheDocument();
    expect(screen.queryByText(/联系管理员开通/)).toBeNull();
  });

  it("我的应用：可用应用带打开入口；停止服务应用给状态入口", async () => {
    fetchMock.mockResolvedValueOnce(
      json({
        items: [
          { key: "chat", name: "Chat", state: "public_on", entryUrl: "https://chat.fde2e.com" },
          { key: "tunnels", name: "隧道与域名自助", state: "public_off" },
        ],
      }),
    );
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);
    expect(await screen.findByText("Chat")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "打开" })).toBeInTheDocument();
    expect(screen.getByText("隧道与域名自助")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "查看状态" })).toBeInTheDocument();
  });

  it("我的应用：接口失败 -> 可重试错误态", async () => {
    fetchMock.mockResolvedValueOnce(json({ code: "E_INTERNAL", message: "服务异常" }, 500));
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyAppsPage />);
    expect(await screen.findByText("应用暂时无法加载")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "重试" })).toBeInTheDocument();
  });

  it("我的组织：空列表给创建组织主操作", async () => {
    fetchMock.mockResolvedValueOnce(json({ items: [] }));
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<MyOrgsPage />);
    expect(await screen.findByText("还没有组织")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "创建组织" }).length).toBeGreaterThan(0);
  });

  it("首页：展示账号与应用空态（不造假数据）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (String(input).startsWith("/api/auth/me")) return json(makeMe({ displayName: "Alice" }));
      if (String(input).startsWith("/api/me/apps")) return json({ items: [] });
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderWith(<AccountsHomePage />);
    expect(await screen.findByText("你好，Alice")).toBeInTheDocument();
    expect(await screen.findByText("还没有可用应用")).toBeInTheDocument();
  });
});
