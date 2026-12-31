// FDE2E Hive web —— 总览页单测（身份一行 / 上手路径 / 指标升格 / 带宽配额；最近活动可点）
import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";

import { DashboardPage } from "@/routes/dashboard-page";
import { json, makeMe, mountApi, renderPage, type ApiHandler } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const ENDPOINT_OPTIONS = {
  siteDomain: "site.fde2e.com",
  labelPattern: "^[a-z0-9][a-z0-9-]{1,30}$",
  maxLabelLength: 31,
  reservedLabels: ["www", "api"],
  modes: ["proxy", "tunnel"],
  protocols: ["http", "https", "tcp"],
  pathModes: ["prefix", "strip"],
  defaultBandwidthKbps: 4000,
  minBandwidthKbps: 1000,
  maxBandwidthKbps: 100000,
  accountBandwidthKbps: 20000,
  turnBandwidthKbps: 4000,
  allocatedKbps: 4000,
  availableKbps: 12000,
  maxHeaders: 20,
  maxHeaderValueBytes: 4096,
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13600, tls: true },
  username: "alice",
  example: "my-app.site.fde2e.com",
};

function handler(
  overrides: {
    tunnelTotal?: number;
    activeTotal?: number;
    tokenTotal?: number;
    me?: { role: string };
  } = {},
): ApiHandler {
  return (url) => {
    if (url.startsWith("/api/auth/me")) return json(makeMe(overrides.me));
    if (url.startsWith("/api/tunnels/options")) return json(ENDPOINT_OPTIONS);
    if (url.startsWith("/api/tunnels/bandwidth")) {
      return json({ limitKbps: 20000, allocatedKbps: 4000, turnKbps: 4000, availableKbps: 12000 });
    }
    if (url.startsWith("/api/tunnels")) {
      const status = new URL(url, "http://localhost").searchParams.get("status");
      return json({
        total: status === "active" ? (overrides.activeTotal ?? 0) : (overrides.tunnelTotal ?? 0),
        page: 1,
        pageSize: 1,
        items: [],
      });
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
  it("身份一行（技术信息折叠）+ 有值指标升格 + 带宽配额 + 最近活动可点", async () => {
    mountApi(handler({ tunnelTotal: 2, activeTotal: 1 }));
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("欢迎回来，Alice")).toBeInTheDocument();
    expect(screen.getByText("普通用户")).toBeInTheDocument();
    expect(screen.getByText("作用域：我的资产")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "技术信息" })).toBeInTheDocument();

    /* 指标：隧道 2（其中 1 个生效中）+ 子账号 3；零值收敛为「尚未创建」 */
    expect(await screen.findByText("2")).toBeInTheDocument();
    expect(screen.getByText("其中 1 个生效中")).toBeInTheDocument();
    expect(screen.getByText("3")).toBeInTheDocument();
    // 快照计数是普通事实行（同区块 <dl>），不是大字 KPI 卡
    const metrics = screen.getByRole("region", { name: "关键指标" });
    expect(metrics.querySelector("dl")).not.toBeNull();
    expect(metrics.querySelectorAll('[data-slot="card"]')).toHaveLength(0);
    expect(metrics.querySelectorAll(".text-2xl")).toHaveLength(0);
    // API 令牌属管理面：普通账号不出现令牌入口
    expect(screen.queryByRole("link", { name: "API 令牌" })).toBeNull();

    /* 配额：带宽 4 / 16 Mbps（TURN 预留已扣除）；子账号 3 / 5 */
    expect(await screen.findByLabelText("隧道带宽（Mbps）配额")).toBeInTheDocument();
    expect(screen.getByText("4 / 16")).toBeInTheDocument();
    expect(screen.getByText(/TURN 预留 4 Mbps/)).toBeInTheDocument();
    expect(screen.getByText("3 / 5")).toBeInTheDocument();
    expect(screen.queryByText("三步接入")).toBeNull();

    /* 最近活动：人话事件 + 列表语义完整 */
    expect(await screen.findByText("登录成功")).toBeInTheDocument();
    const recentList = screen.getByRole("list");
    expect(within(recentList).getAllByRole("listitem")).toHaveLength(1);
    expect(within(recentList).getByText(/\d{4}-\d{2}-\d{2} \d{2}:\d{2}/)).toBeInTheDocument();
    expect(screen.queryByText("查看审计日志")).toBeNull();
  });

  it("新账户（隧道与令牌全 0）→ 普通账号两步接入", async () => {
    mountApi(handler({ tunnelTotal: 0, activeTotal: 0, tokenTotal: 0 }));
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("两步接入")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "去创建隧道" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "去领取凭证" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "去创建令牌" })).toBeNull();
    const stepCard = screen.getByText("两步接入").closest('[data-slot="card"]') as HTMLElement;
    expect(within(stepCard).getAllByRole("listitem")).toHaveLength(2);
    expect(screen.queryByText("关键指标")).toBeNull();
  });

  it("管理员：令牌指标与三步接入可见", async () => {
    mountApi(
      handler({
        tunnelTotal: 1,
        activeTotal: 1,
        tokenTotal: 6,
        me: { role: "admin" },
      }),
    );
    renderPage(<DashboardPage />, { route: "/" });

    expect(await screen.findByText("6")).toBeInTheDocument();
    expect(screen.getByText("API 令牌")).toBeInTheDocument();
    expect(screen.queryByText("查看审计日志")).toBeInTheDocument();
    const metrics = screen.getByRole("region", { name: "关键指标" });
    expect(metrics.querySelectorAll(".text-2xl")).toHaveLength(0);
  });
});
