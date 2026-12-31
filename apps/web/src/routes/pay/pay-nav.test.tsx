// FDE2E Hive web —— 交易模块子导航单测（fix-hive-pay-nav）
//
// 覆盖：子导航页签链接与深链 href（含商品）、对账页签按 pay:reconcile/pay:admin 显示、
// 详情页激活所属页签、总览指标卡可点击跳转对应列表/筛选列表。
import { afterEach, describe, expect, it, vi } from "vitest";
import { screen, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import { renderPage } from "@/test/list-harness";
import { mountPayApi } from "@/routes/pay/pay-test-fixtures";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

function renderPay(route: string) {
  return renderPage(
    <Routes>
      <Route path="/pay/*" element={<PayApp />} />
    </Routes>,
    { route },
  );
}

afterEach(() => {
  vi.unstubAllGlobals();
  window.localStorage.clear();
});

describe("交易模块子导航", () => {
  it("pay:read：八个页签中显示七个（不含对账中心），链接为深链", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay");

    const nav = await screen.findByRole("tablist", { name: "交易模块视图" });
    const links = within(nav).getAllByRole("tab");
    const labels = links.map((node) => node.textContent?.trim());
    expect(labels).toEqual(["总览", "应用", "商品", "渠道", "订单", "通知投递", "交易系统"]);
    expect(within(nav).queryByRole("tab", { name: "对账中心" })).not.toBeInTheDocument();
    const hrefs = links.map((node) => node.getAttribute("href"));
    expect(hrefs).toEqual([
      "/pay",
      "/pay/apps",
      "/pay/products",
      "/pay/channels",
      "/pay/orders",
      "/pay/notifications",
      "/pay/system",
    ]);
  });

  it("pay:reconcile + pay:operate：显示对账中心页签并指向 /pay/reconciliation", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate", "pay:reconcile"] });
    renderPay("/pay");

    const nav = await screen.findByRole("tablist", { name: "交易模块视图" });
    const recon = within(nav).getByRole("tab", { name: "对账中心" });
    expect(recon).toHaveAttribute("href", "/pay/reconciliation");
  });

  it("仅 pay:reconcile（缺 pay:operate）：隐藏对账中心页签（与服务端口径一致）", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:reconcile"] });
    renderPay("/pay");

    const nav = await screen.findByRole("tablist", { name: "交易模块视图" });
    expect(within(nav).queryByRole("tab", { name: "对账中心" })).not.toBeInTheDocument();
  });

  it("应用详情页：子导航「应用」为激活态", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/apps/11111111-1111-1111-1111-111111111111");

    const nav = await screen.findByRole("tablist", { name: "交易模块视图" });
    expect(within(nav).getByRole("tab", { name: "应用" })).toHaveAttribute("aria-selected", "true");
  });

  it("pay:admin：显示对账中心页签（admin 直通）", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate", "pay:reconcile", "pay:secrets", "pay:admin"] });
    renderPay("/pay");

    const nav = await screen.findByRole("tablist", { name: "交易模块视图" });
    expect(within(nav).getByRole("tab", { name: "对账中心" })).toBeInTheDocument();
  });

  it("渠道详情页：子导航「渠道」为激活态（aria-selected=true）", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/channels/22222222-2222-2222-2222-222222222222");

    const nav = await screen.findByRole("tablist", { name: "交易模块视图" });
    const channels = within(nav).getByRole("tab", { name: "渠道" });
    const overview = within(nav).getByRole("tab", { name: "总览" });
    expect(channels).toHaveAttribute("aria-selected", "true");
    expect(overview).not.toHaveAttribute("aria-selected", "true");
  });

  it("订单详情页：子导航「订单」为激活态", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/orders/33333333-3333-3333-3333-333333333333");

    const nav = await screen.findByRole("tablist", { name: "交易模块视图" });
    expect(within(nav).getByRole("tab", { name: "订单" })).toHaveAttribute("aria-selected", "true");
  });
});

describe("交易总览事实链接行", () => {
  it("四条事实链接行整行可跳转对应列表/筛选列表，且不是大字指标卡", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay");

    const expectations: Array<[string, string]> = [
      ["交易应用", "/pay/apps"],
      ["交易渠道", "/pay/channels"],
      ["待支付订单", "/pay/orders?status=UNPAID"],
      ["终止的通知投递", "/pay/notifications?status=dead"],
    ];
    for (const [title, href] of expectations) {
      const text = await screen.findByText(title);
      const link = text.closest("a");
      expect(link, `${title} 事实行应为链接`).not.toBeNull();
      expect(link).toHaveAttribute("href", href);
      // 快照计数不再做成大字指标卡：整行链接内不含 text-2xl，也不包在 Card 内。
      expect(link!.className).not.toContain("text-2xl");
      expect(link!.querySelector(".text-2xl")).toBeNull();
      expect(link!.querySelector('[data-slot="card"]')).toBeNull();
    }
  });
});
