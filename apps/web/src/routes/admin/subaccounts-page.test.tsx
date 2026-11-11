// FDE2E Hive web —— 子账号页单测（权限不足态 / 搜索回写 URL / 一次性初始密码 / 作用域自适应）
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";

import { SubAccountsPage } from "@/routes/admin/subaccounts-page";
import {
  json,
  makeMe,
  mountApi,
  mountMobileViewport,
  renderPage,
  resetViewport,
  type ApiHandler,
} from "@/test/list-harness";
import type { MeResponse } from "@/lib/api";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const SUB_ACCOUNT = {
  id: "s1",
  username: "bob",
  displayName: "Bob",
  email: "bob@users.hive.internal",
  role: null,
  banned: false,
  kind: "sub",
  parentAccountId: "u-self",
  parentUsername: "alice",
  createdVia: "internal",
  mustChangePassword: true,
  initialPasswordExpiresAt: null,
  createdAt: "2026-11-02T10:00:00.000Z",
};

function handler(overrides: { me?: MeResponse; list?: () => Response } = {}): ApiHandler {
  return (url, init) => {
    if (url.startsWith("/api/auth/me")) return json(overrides.me ?? makeMe());
    if (url.startsWith("/api/accounts/sub") && init.method === "POST") {
      return json({
        account: { ...SUB_ACCOUNT, id: "s-new", username: "newuser" },
        initialPassword: "InitPass123",
        generated: true,
        parentAccountId: "u-self",
      });
    }
    if (url.startsWith("/api/accounts/sub")) {
      return overrides.list?.() ?? json({ total: 1, page: 1, pageSize: 20, limit: 5, items: [SUB_ACCOUNT] });
    }
    if (url.startsWith("/api/admin/accounts")) {
      return json({ total: 0, page: 1, pageSize: 100, items: [] });
    }
    throw new Error(`unexpected request: ${url}`);
  };
}

afterEach(() => {
  vi.unstubAllGlobals();
  resetViewport();
  window.localStorage.clear();
});

describe("SubAccountsPage", () => {
  it("子账号访问：权限不足态（官方 Empty + 归位动作），不发列表请求", async () => {
    const api = mountApi(handler({ me: makeMe({ kind: "sub", username: "bob" }) }));
    renderPage(<SubAccountsPage />, { route: "/subaccounts" });

    expect(await screen.findByText("子账号不能管理子账号")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "返回总览" })).toBeInTheDocument();
    expect(api.calls.some((url) => url.startsWith("/api/accounts/sub"))).toBe(false);
  });

  it("搜索回写 URL（防抖 400ms 后带 search 请求）", async () => {
    const api = mountApi(handler());
    renderPage(<SubAccountsPage />, { route: "/subaccounts" });

    await screen.findByText("bob");
    fireEvent.change(screen.getByRole("textbox", { name: "搜索子账号" }), {
      target: { value: "abc" },
    });

    await waitFor(
      () => {
        expect(api.calls.some((url) => url.includes("search=abc"))).toBe(true);
      },
      { timeout: 4000 },
    );
  }, 20000);

  it("空态：开通子账号后一次性初始密码只显示一次", async () => {
    mountApi(handler({ list: () => json({ total: 0, page: 1, pageSize: 20, limit: 5, items: [] }) }));
    renderPage(<SubAccountsPage />, { route: "/subaccounts" });

    expect(await screen.findByText("还没有子账号")).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "开通子账号" })[0]);

    const dialog = await screen.findByRole("dialog");
    fireEvent.change(within(dialog).getByLabelText("用户名"), { target: { value: "newuser" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "开通子账号" }));

    expect(await screen.findByText("子账号已创建")).toBeInTheDocument();
    expect(screen.getByText("仅显示一次")).toBeInTheDocument();
    expect(screen.getByDisplayValue("InitPass123")).toBeInTheDocument();
  }, 20000);

  it("作用域=我的资产：admin 亦限定到自身（parentAccountId=self）", async () => {
    const api = mountApi(handler({ me: makeMe({ role: "admin", username: "admin1" }) }));
    renderPage(<SubAccountsPage />, { route: "/subaccounts", isAdmin: true, scope: "mine" });

    await waitFor(() => {
      expect(api.calls.some((url) => url.includes("parentAccountId=u-self"))).toBe(true);
    });
  });

  it("作用域=全站：不带 parentAccountId（全库）", async () => {
    const api = mountApi(handler({ me: makeMe({ role: "admin", username: "admin1" }) }));
    renderPage(<SubAccountsPage />, { route: "/subaccounts", isAdmin: true, scope: "all" });

    await screen.findByText("bob");
    // 子账号状态沿用 account 语义映射：待改初始密码 = warning（不再用中性 outline 冒充）。
    expect(screen.getByText("待改初始密码")).toHaveAttribute("data-tone", "warning");
    expect(api.calls.some((url) => url.includes("parentAccountId="))).toBe(false);
  }, 20000);

  it("注册方式英文枚举经中文映射呈现（internal → 管理员代开）", async () => {
    mountApi(handler());
    renderPage(<SubAccountsPage />, { route: "/subaccounts" });

    expect(await screen.findByText("管理员代开")).toBeInTheDocument();
    expect(screen.queryByText("internal")).toBeNull();
  });

  it("390 窄屏：渲染卡片列表（官方 Item 行），不渲染表格", async () => {
    mountMobileViewport();
    mountApi(handler());
    renderPage(<SubAccountsPage />, { route: "/subaccounts" });

    expect(await screen.findByText("bob")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="item"]')).not.toBeNull();
    expect(document.querySelector('[data-slot="table"]')).toBeNull();
  }, 20000);
});
