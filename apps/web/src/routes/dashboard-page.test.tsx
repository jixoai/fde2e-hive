// FDE2E Hive web —— 总览页单测（身份/指标/配额取现有端点；最近活动复用 RecentActivity）
import { afterEach, describe, expect, it, vi } from "vitest";
import { screen } from "@testing-library/react";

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

function handler(overrides: { domainTotal?: number; tokenTotal?: number } = {}): ApiHandler {
  return (url) => {
    if (url.startsWith("/api/auth/me")) return json(makeMe());
    if (url.startsWith("/api/tunnels/options")) return json(TUNNEL_OPTIONS);
    if (url.startsWith("/api/tunnels")) {
      const status = new URL(url, "http://localhost").searchParams.get("status");
      return json({ total: status === "active" ? 1 : 2, page: 1, pageSize: 1, items: [] });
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
  it("渲染身份、现有端点指标与配额；最近活动显示审计事件", async () => {
    mountApi(handler());
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("欢迎回来，Alice")).toBeInTheDocument();
    expect(screen.getByText("身份与能力")).toBeInTheDocument();

    /* 指标：域名 0（空态引导）/ 通道 2 / 子账号 3 / 令牌 0（空态引导） */
    expect(await screen.findByText("还没有域名 · 申请域名")).toBeInTheDocument();
    expect(screen.getByText("2")).toBeInTheDocument();
    expect(screen.getByText("3")).toBeInTheDocument();
    expect(screen.getByText("还没有令牌 · 创建令牌")).toBeInTheDocument();

    /* 配额：生效通道 1 / 5，24h 创建上限；子账号 3 / 5 */
    expect(await screen.findByLabelText("生效通道配额")).toBeInTheDocument();
    expect(screen.getByText("1 / 5")).toBeInTheDocument();
    expect(screen.getByText(/24 小时滚动最多创建 10 条/)).toBeInTheDocument();
    expect(screen.getByText("3 / 5")).toBeInTheDocument();
    expect(screen.getByText(/每个主账号最多开通 5 个子账号/)).toBeInTheDocument();

    /* 无数据源：TURN 日额度保持显式「待接入」；最近活动复用主线组件渲染真实事件 */
    expect(screen.getByText("TURN 日额度 · 待接入")).toBeInTheDocument();
    expect(await screen.findByText("登录成功")).toBeInTheDocument();
    expect(screen.getByText("查看审计日志").closest("a")).toHaveAttribute("href", "/audit");
  });

  it("非空指标直接给计数（不再显示空态引导）", async () => {
    mountApi(handler({ domainTotal: 4, tokenTotal: 2 }));
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("4")).toBeInTheDocument();
    expect(screen.queryByText("还没有域名 · 申请域名")).not.toBeInTheDocument();
    expect(screen.queryByText("还没有令牌 · 创建令牌")).not.toBeInTheDocument();
  });
});
