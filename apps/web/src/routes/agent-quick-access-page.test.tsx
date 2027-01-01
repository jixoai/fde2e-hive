// FDE2E Hive web —— 「AI 员工直达」页面单测（change feat-agent-default-quick-access）
//
// 覆盖五态（加载骨架 / 空态引导 / 可重试错误 / 权限不足 403 / 成功）与成功态的三条直达
// 链接（FDE2E 账号 / Hive 管理端 / 工作邮箱，新标签页 + rel noopener noreferrer）、
// 复制按钮、令牌可见于 href、移动端卡片与 44px 触控。
import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, waitFor } from "@testing-library/react";

import type { AgentQuickAccessItem } from "@/lib/api";
import { AgentQuickAccessPage } from "@/routes/agent-quick-access-page";
import {
  json,
  makeMe,
  mountApi,
  mountMobileViewport,
  renderPage,
  resetViewport,
  type ApiHandler,
} from "@/test/list-harness";

const TOKEN = "hive_derived_quick_access_token_0123456789abcdef";

const ITEM: AgentQuickAccessItem = {
  id: "att-quick-1",
  agentAccountId: "agent-1",
  agentUsername: "apple-agent",
  agentDisplayName: "Apple",
  createdAt: "2026-12-20T10:12:00.000Z",
  expiresAt: null,
  quickLoginToken: TOKEN,
  quickLoginTokenPrefix: TOKEN.slice(0, 12),
  quickLoginTokenExpiresAt: "2027-01-20T10:12:00.000Z",
};

function handler(overrides: {
  items?: AgentQuickAccessItem[];
  status?: number;
  pending?: boolean;
  onRequest?: (url: string, init: RequestInit) => void;
} = {}): ApiHandler {
  return (url, init) => {
    overrides.onRequest?.(url, init);
    if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
    if (url.startsWith("/api/agent-quick-access")) {
      if (overrides.pending) return new Promise<Response>(() => undefined) as unknown as Response;
      if (overrides.status) {
        return json({ code: "E_FORBIDDEN", message: "该功能仅对内部账号开放" }, overrides.status);
      }
      return json({ items: overrides.items ?? [ITEM] });
    }
    throw new Error(`unexpected request: ${url}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  resetViewport();
  window.localStorage.clear();
});

describe("AgentQuickAccessPage", () => {
  it("成功态：展示 AI 员工与三条直达链接（新标签页 + rel）且令牌在 href 中", async () => {
    mountApi(handler());
    renderPage(<AgentQuickAccessPage />, { route: "/agent-quick-access" });
    expect(await screen.findByText("Apple")).toBeInTheDocument();
    expect(screen.getByText("apple-agent")).toBeInTheDocument();
    expect(screen.getByText(`共 1 个 AI 员工`)).toBeInTheDocument();

    const expected = [
      { label: "FDE2E 账号", url: `https://account.fde2e.com/?token=${TOKEN}` },
      { label: "Hive 管理端", url: `https://hive.fde2e.com/?token=${TOKEN}` },
      { label: "工作邮箱", url: `https://hive.fde2e.com/mail?token=${TOKEN}` },
    ];
    for (const { label, url } of expected) {
      const link = screen.getByRole("link", { name: label });
      expect(link).toHaveAttribute("href", url);
      expect(link).toHaveAttribute("target", "_blank");
      expect(link).toHaveAttribute("rel", "noopener noreferrer");
      expect(link.getAttribute("href")).toContain(TOKEN);
    }
    expect(screen.getByText(/链接包含访问令牌并保留在地址栏中，请妥善保管、勿公开分享/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制FDE2E 账号直达链接" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制Hive 管理端直达链接" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "复制工作邮箱直达链接" })).toBeInTheDocument();
  });

  it("空态：还没有挂靠的 AI 员工 + 引导 /agent-attachments", async () => {
    mountApi(handler({ items: [] }));
    renderPage(<AgentQuickAccessPage />, { route: "/agent-quick-access" });
    expect(await screen.findByText("还没有挂靠的 AI 员工")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: "管理挂靠关系" });
    expect(link).toHaveAttribute("href", "/agent-attachments");
  });

  it("错误态：显示可重试错误，重试重新请求", async () => {
    let calls = 0;
    mountApi((url) => {
      if (url.startsWith("/api/agent-quick-access")) {
        calls += 1;
        if (calls === 1) return json({ code: "E_INTERNAL", message: "服务暂时不可用" }, 500);
        return json({ items: [ITEM] });
      }
      if (url.startsWith("/api/auth/me")) return json(makeMe({ realm: "internal" }));
      throw new Error(`unexpected request: ${url}`);
    });
    renderPage(<AgentQuickAccessPage />, { route: "/agent-quick-access" });
    expect(await screen.findByText("AI 员工直达加载失败")).toBeInTheDocument();
    screen.getByRole("button", { name: "重试" }).click();
    expect(await screen.findByText("Apple")).toBeInTheDocument();
    await waitFor(() => expect(calls).toBeGreaterThanOrEqual(2));
  });

  it("权限不足态（403）：不渲染列表与链接", async () => {
    mountApi(handler({ status: 403 }));
    renderPage(<AgentQuickAccessPage />, { route: "/agent-quick-access" });
    expect(await screen.findByText("没有访问权限")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "FDE2E 账号" })).toBeNull();
    expect(screen.queryByText("Apple")).toBeNull();
  });

  it("加载态：请求未返回时显示骨架（无列表/错误/空态）", async () => {
    mountApi(handler({ pending: true }));
    renderPage(<AgentQuickAccessPage />, { route: "/agent-quick-access" });
    expect(await screen.findByText("正在准备直达链接")).toBeInTheDocument();
    expect(screen.queryByText("还没有挂靠的 AI 员工")).toBeNull();
    expect(screen.queryByText("AI 员工直达加载失败")).toBeNull();
    expect(screen.queryByRole("link", { name: "FDE2E 账号" })).toBeNull();
  });

  it("移动端 390：卡片列表、无表格 DOM、链接与复制按钮带 44px 触控类", async () => {
    mountMobileViewport();
    mountApi(handler());
    renderPage(<AgentQuickAccessPage />, { route: "/agent-quick-access" });
    expect(await screen.findByText("Apple")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="mobile-card-list"]')).not.toBeNull();
    expect(document.querySelector('[data-slot="table"]')).toBeNull();
    for (const label of ["FDE2E 账号", "Hive 管理端", "工作邮箱"]) {
      const link = screen.getByRole("link", { name: label });
      expect(link.className).toContain("max-md:h-11");
      expect(link.className).toContain("pointer-coarse:h-11");
    }
    const copy = screen.getByRole("button", { name: "复制FDE2E 账号直达链接" });
    expect(copy.className).toContain("max-md:h-11");
    expect(copy.className).toContain("pointer-coarse:h-11");
  });
});
