// FDE2E Hive web —— 总览页单测（身份一行/上手路径/指标升格/配额分型；最近活动人话且可点）
import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { DashboardPage } from "@/routes/dashboard-page";
import { json, makeMe, mountApi, renderPage, type ApiHandler } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const TUNNEL_OPTIONS = {
  siteDomain: "site.fde2e.com",
  serviceSlugs: ["web"],
  maxActiveChannels: 5,
  dailyCreateLimit: 10,
  expiresDays: 30,
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13600, tls: true },
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  username: "alice",
  example: "web-alice.site.fde2e.com",
};

function handler(
  overrides: {
    domainTotal?: number;
    tokenTotal?: number;
    tunnelTotal?: number;
    activeTotal?: number;
    me?: { role: string };
  } = {},
): ApiHandler {
  return (url) => {
    if (url.startsWith("/api/auth/me")) return json(makeMe(overrides.me));
    if (url.startsWith("/api/tunnels/options")) return json(TUNNEL_OPTIONS);
    if (url.startsWith("/api/tunnels")) {
      const status = new URL(url, "http://localhost").searchParams.get("status");
      return json({
        total: status === "active" ? (overrides.activeTotal ?? 1) : (overrides.tunnelTotal ?? 2),
        page: 1,
        pageSize: 1,
        items: [],
      });
    }
    if (url.startsWith("/api/domains")) {
      return json({ total: overrides.domainTotal ?? 0, page: 1, pageSize: 1, items: [] });
    }
    if (url.startsWith("/api/accounts/sub")) {
      return json({ total: 3, page: 1, pageSize: 1, limit: 5, items: [] });
    }
    if (url.startsWith("/api/tokens")) {
      return json({ total: overrides.tokenTotal ?? 0, items: [] });
    }
    if (url.startsWith("/api/audit")) {
      return json({
        total: 1,
        items: [
          {
            id: "201",
            type: "login.ok",
            actor: { id: "user-1", username: "alice" },
            ip: "203.0.113.7",
            meta: {},
            createdAt: "2026-11-09T08:00:00.000Z",
          },
        ],
      });
    }
    throw new Error(`unexpected request: ${url}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("DashboardPage", () => {
  it("身份一行（技术信息折叠）+ 有值指标升格 + 配额分型 + 最近活动可点", async () => {
    mountApi(handler());
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("欢迎回来，Alice")).toBeInTheDocument();

    /* 身份一行：人话角色 + 作用域；原始标识在「技术信息」里 */
    expect(screen.getByText("普通用户")).toBeInTheDocument();
    expect(screen.getByText("作用域：我的资产")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "技术信息" })).toBeInTheDocument();

    /* 指标：只有有值的资源升格（通道 2 / 子账号 3）；零值收敛成一句「尚未创建」 */
    expect(await screen.findByText("2")).toBeInTheDocument();
    expect(screen.getByText("3")).toBeInTheDocument();
    expect(screen.getByText(/尚未创建：/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "域名" })).toHaveAttribute("href", "/domains");
    // API 令牌属管理面：普通账号不再出现令牌入口/引导
    expect(screen.queryByRole("link", { name: "API 令牌" })).toBeNull();

    /* 配额：生效通道 1 / 5，24h 创建上限；子账号 3 / 5；无 TURN 占位 */
    expect(await screen.findByLabelText("生效通道配额")).toBeInTheDocument();
    expect(screen.getByText("1 / 5")).toBeInTheDocument();
    expect(screen.getByText(/24 小时滚动最多创建 10 条/)).toBeInTheDocument();
    expect(screen.getByText("3 / 5")).toBeInTheDocument();
    expect(screen.getByText(/每个主账号最多开通 5 个子账号/)).toBeInTheDocument();
    expect(screen.queryByText(/TURN/)).toBeNull();
    expect(screen.queryByText("三步接入")).toBeNull();

    /* 最近活动：人话事件 + 每条指向审计日志；列表语义完整（list > listitem） */
    expect(await screen.findByText("登录成功")).toBeInTheDocument();
    const recentList = screen.getByRole("list");
    expect(within(recentList).getAllByRole("listitem")).toHaveLength(1);
    /* 时间展示走共享 `lib/format`：分钟精度（本地时区，不铺 ISO/Invalid Date） */
    expect(within(recentList).getByText(/\d{4}-\d{2}-\d{2} \d{2}:\d{2}/)).toBeInTheDocument();
    // 审计属管理面：普通账号不出现审计入口
    expect(screen.queryByText("查看审计日志")).toBeNull();
  });

  it("非空指标直接给计数（不再显示空态引导）", async () => {
    mountApi(handler({ domainTotal: 4, tokenTotal: 6 }));
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("4")).toBeInTheDocument();
    // API 令牌属管理面：普通账号不显示令牌指标
    expect(screen.queryByText("6")).toBeNull();
    expect(screen.getByText("2")).toBeInTheDocument();
    expect(screen.queryByText("三步接入")).not.toBeInTheDocument();
  });

  it("新账户（核心资源全 0）→ 普通账号两步接入", async () => {
    mountApi(handler({ domainTotal: 0, tokenTotal: 0, tunnelTotal: 0, activeTotal: 0 }));
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("两步接入")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "去申请域名" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "去创建通道" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "去创建令牌" })).toBeNull();
    const stepCard = screen.getByText("两步接入").closest('[data-slot="card"]') as HTMLElement;
    expect(within(stepCard).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.queryByText("关键指标")).toBeNull();
    expect(screen.queryByText(/TURN/)).toBeNull();
  });

  it("管理员：令牌指标与三步接入可见", async () => {
    mountApi(
      handler({
        domainTotal: 1,
        tokenTotal: 6,
        tunnelTotal: 2,
        activeTotal: 1,
        me: { role: "admin" },
      }),
    );
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("6")).toBeInTheDocument();
    expect(screen.getByText("API 令牌")).toBeInTheDocument();
    expect(screen.getByText("查看审计日志").closest("a")).toHaveAttribute("href", "/audit");
  });
});
