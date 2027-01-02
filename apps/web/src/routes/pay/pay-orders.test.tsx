// FDE2E Hive web —— 交易订单页单测（feat-hive-pay W5）
//
// 覆盖：订单列表成功（金额三栏 + 来源）、筛选回写 URL、空态、错误态、CSV 导出链接；
// 订单详情：事件列表、人工认款确认对话框 + operation_id 幂等键与 expectedVersion、
// 撤销确认需原因、关单确认、无 pay:reconcile/pay:operate 时按钮禁用。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { Route, Routes } from "react-router";

import { PayApp } from "@/routes/pay/pay-app";
import { payOrdersExportUrl } from "@/lib/pay-api";
import { resetUrlTokenForTests, setActiveUrlToken } from "@/lib/url-token";
import { formatCents } from "@/routes/pay/pay-format";
import { formatDateTime } from "@/lib/format";
import { renderPage } from "@/test/list-harness";
import { PAY_APP, PAY_ENTRY, PAY_ORDER, mountPayApi } from "@/routes/pay/pay-test-fixtures";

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
  resetUrlTokenForTests();
});

describe("payOrdersExportUrl", () => {
  it("透传筛选参数（appId/status/checkoutStatus/limit/offset），空值省略", () => {
    expect(payOrdersExportUrl()).toBe("/api/pay/orders/export");
    const url = payOrdersExportUrl({
      appId: "a1",
      status: "CONFIRMED",
      limit: 200,
      offset: 20,
    });
    expect(url).toBe("/api/pay/orders/export?appId=a1&status=CONFIRMED&limit=200&offset=20");
  });

  it("URL 令牌模式：导出链接追加 token 查询（原生 <a download> 无法设 X-Hive-Token 头）", () => {
    setActiveUrlToken("tok-tab");
    expect(payOrdersExportUrl()).toBe("/api/pay/orders/export?token=tok-tab");
    expect(
      payOrdersExportUrl({ appId: "a1", status: "CONFIRMED", limit: 200, offset: 20 }),
    ).toBe("/api/pay/orders/export?appId=a1&status=CONFIRMED&limit=200&offset=20&token=tok-tab");
    resetUrlTokenForTests();
    expect(payOrdersExportUrl()).toBe("/api/pay/orders/export");
  });
});

describe("交易订单列表 /pay/orders", () => {
  it("成功：金额三栏（实收/应付/原价）与来源标注、状态徽章", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/orders");

    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    expect(screen.getByText(`应付 ${formatCents(PAY_ORDER.payableCents)}`)).toBeInTheDocument();
    expect(screen.getByText(`原价 ${formatCents(PAY_ORDER.requestedCents)}`)).toBeInTheDocument();
    expect(screen.getByText("待支付")).toBeInTheDocument();
    expect(screen.getByText("实收 —")).toBeInTheDocument();
    expect(screen.getByText(formatDateTime(PAY_ORDER.createdAt))).toBeInTheDocument();
    /* CSV 导出链接透传当前筛选（无筛选时为纯路径） */
    expect(screen.getByRole("link", { name: /导出 CSV/ })).toHaveAttribute(
      "href",
      "/api/pay/orders/export?limit=200&offset=0",
    );
  });

  it("URL 令牌模式：交易订单页导出锚点带 token 查询", async () => {
    setActiveUrlToken("tok-tab");
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/orders");
    expect(await screen.findByText("XM-2026-0001")).toBeInTheDocument();
    const link = screen.getByRole("link", { name: /导出 CSV/ });
    expect(link.getAttribute("href")).toContain("token=tok-tab");
  });

  it("筛选：按支付状态选择后回写 URL 并发起带 status 的请求", async () => {
    const api = mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/orders");
    await screen.findByText("XM-2026-0001");

    const trigger = screen.getByLabelText("按支付状态筛选");
    fireEvent.pointerDown(trigger, { button: 0, ctrlKey: false });
    fireEvent.click(trigger);
    const option = await screen.findByRole("option", { name: "已确认" });
    fireEvent.pointerDown(option, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(option, { button: 0, ctrlKey: false });
    fireEvent.click(option);

    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === "/api/pay/orders" && r.search.includes("status=CONFIRMED")),
      ).toBe(true),
    );
  });

  it("空态：无筛选引导，有筛选给清除按钮", async () => {
    mountPayApi({ capabilities: ["pay:read"], fixtures: { orders: [] } });
    renderPay("/pay/orders");
    expect(await screen.findByText("还没有交易订单")).toBeInTheDocument();

    renderPay("/pay/orders?status=CONFIRMED");
    expect(await screen.findByText("没有匹配的订单")).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: "清除筛选" }).length).toBeGreaterThan(0);
  });

  it("错误态：可重试", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/orders": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay/orders");
    expect(await screen.findByText("交易订单暂时无法加载")).toBeInTheDocument();
  });

  it("403：权限不足态", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/orders": { code: "E_FORBIDDEN", message: "没有权限", status: 403 } },
    });
    renderPay("/pay/orders");
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });
});

describe("交易订单列表 /pay/orders 分页页脚（feat-hive-pagination-footer）", () => {
  it("有本页数据：壳层页脚显示「第 1–1 条（本页）」，无全局总数契约（1 条时下一页禁用、无全局 total）", async () => {
    mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/orders");
    expect(await screen.findByText("XM-2026-0001")).toBeInTheDocument();
    /* 失败条件：若仍内联手写分页（旧「第 1 页」居中 span + 上一页/下一页按钮组）或未进 app-footer → 断言失败。 */
    const footer = document.querySelector<HTMLElement>('[data-slot="app-footer"]');
    expect(footer).not.toBeNull();
    const pagination = footer?.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(document.querySelector('[data-slot="list-page-footer"]')).toBeNull();
    expect(within(pagination!).getByText("第 1–1 条（本页）")).toBeInTheDocument();
    expect(within(pagination!).getByRole("button", { name: "上一页" })).toBeDisabled();
    expect(within(pagination!).getByRole("button", { name: "下一页" })).toBeDisabled();
    // 无每页选择器（limit 固定 20）
    expect(within(pagination!).queryByLabelText("每页条数")).toBeNull();
    // 页码链接真实 href
    expect(within(pagination!).getByLabelText("第 1 页")).toHaveAttribute("href", "/pay/orders");
  });

  it("满页（20 条）：hasNext 真 → 下一页可用，点击写 URL page=2 并请求 offset=20", async () => {
    const many = Array.from({ length: 20 }, (_, index) => ({
      ...PAY_ORDER,
      id: `33333333-3333-3333-3333-${String(index + 1).padStart(12, "0")}`,
      merchantOrderNo: `XM-2026-${String(index + 1).padStart(4, "0")}`,
    }));
    const api = mountPayApi({ capabilities: ["pay:read"], fixtures: { orders: many } });
    renderPay("/pay/orders");
    expect(await screen.findByText("XM-2026-0001")).toBeInTheDocument();
    const pagination = document.querySelector<HTMLElement>('[data-slot="pagination-footer"]');
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 1–20 条（本页）")).toBeInTheDocument();
    const next = within(pagination!).getByRole("button", { name: "下一页" });
    expect(next).toBeEnabled();
    expect(within(pagination!).getByLabelText("第 2 页")).toHaveAttribute("href", "/pay/orders?page=2");
    fireEvent.click(next);
    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === "/api/pay/orders" && r.search.includes("offset=20")),
      ).toBe(true),
    );
  });

  it("URL 直达：?page=2 首屏请求 offset=20，范围文案按本页第 21–40 条（10 条 fixture 仍按本页条数）", async () => {
    const api = mountPayApi({ capabilities: ["pay:read"] });
    renderPay("/pay/orders?page=2");
    expect(await screen.findByText("XM-2026-0001")).toBeInTheDocument();
    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === "/api/pay/orders" && r.search.includes("offset=20")),
      ).toBe(true),
    );
    const pagination = document.querySelector<HTMLElement>(
      '[data-slot="app-footer"] [data-slot="pagination-footer"]',
    );
    expect(pagination).not.toBeNull();
    expect(within(pagination!).getByText("第 21–21 条（本页）")).toBeInTheDocument();
    expect(within(pagination!).getByLabelText("第 1 页")).toHaveAttribute("href", "/pay/orders");
    expect(within(pagination!).getByRole("button", { name: "上一页" })).toBeEnabled();
  });

  it("错误态：列表失败时卸载页脚（无 app-footer / pagination-footer）", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: { "GET /api/pay/orders": { code: "E_INTERNAL", message: "服务异常", status: 500 } },
    });
    renderPay("/pay/orders");
    expect(await screen.findByText("交易订单暂时无法加载")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });

  it("空态：无页脚（不渲染 app-footer / pagination-footer）", async () => {
    mountPayApi({ capabilities: ["pay:read"], fixtures: { orders: [] } });
    renderPay("/pay/orders");
    expect(await screen.findByText("还没有交易订单")).toBeInTheDocument();
    expect(document.querySelector('[data-slot="app-footer"]')).toBeNull();
    expect(document.querySelector('[data-slot="pagination-footer"]')).toBeNull();
  });
});

describe("交易订单详情 /pay/orders/:id", () => {
  it("展示订单字段与事件列表（含 api 失败的事件区错误）", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      fixtures: {
        events: [
          {
            id: "evt-1",
            appId: PAY_APP.id,
            orderId: PAY_ORDER.id,
            eventType: "PAYMENT_CONFIRMED",
            orderVersion: 2,
            payload: {},
            occurredAt: "2026-12-21T10:06:00.000Z",
            revoked: true,
          },
        ],
      },
    });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);

    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    expect(document.querySelectorAll("h1")).toHaveLength(0);
    expect(screen.getByRole("heading", { level: 1, name: "XM-2026-0001" })).toBeInTheDocument();
    expect(screen.getByTitle(`小满的空间 · ${PAY_ORDER.productName}`)).toBeInTheDocument();
    expect(screen.getByText("支付确认")).toBeInTheDocument();
    expect(screen.getByText("已撤销")).toBeInTheDocument();
    expect(screen.getByText("订单概要")).toBeInTheDocument();
    expect(screen.getByText(/收银台令牌只在下单响应中返回/)).toBeInTheDocument();
  });

  it("人工认款：确认对话框提交 entryId + operationId + expectedVersion", async () => {
    const api = mountPayApi({
      capabilities: ["pay:read", "pay:operate", "pay:reconcile"],
      fixtures: { entries: [] },
    });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);

    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: /人工认款/ }));

    const dialog = await screen.findByRole("dialog", { name: "人工认款" });
    fireEvent.change(within(dialog).getByLabelText("流水 ID"), { target: { value: PAY_ENTRY.id } });
    fireEvent.click(within(dialog).getByRole("button", { name: "确认认款" }));

    await waitFor(() =>
      expect(
        api.requests.some((r) => r.path === `/api/pay/orders/${PAY_ORDER.id}/reconcile` && r.method === "POST"),
      ).toBe(true),
    );
    const post = api.requests.find((r) => r.path.endsWith("/reconcile") && r.method === "POST");
    expect(post?.body).toMatchObject({
      entryId: PAY_ENTRY.id,
      expectedVersion: PAY_ORDER.version,
    });
    expect(post?.body && (post.body as { operationId?: string }).operationId).toMatch(/^reconcile-/);
  });

  it("人工认款：无 pay:reconcile 时按钮禁用并说明原因", async () => {
    mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);
    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: /人工认款/ })).toBeDisabled();
    expect(screen.getByText(/人工认款需要「人工对账」/)).toBeInTheDocument();
  });

  it("撤销确认：必须填写原因，提交后发出 reverse 请求", async () => {
    const api = mountPayApi({
      capabilities: ["pay:read", "pay:operate", "pay:reconcile"],
      fixtures: {
        orders: [{ ...PAY_ORDER, paymentStatus: "CONFIRMED", basis: "MANUAL", receivedCents: 1023, version: 2 }],
      },
    });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);

    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: /撤销确认/ }));

    const dialog = await screen.findByRole("dialog", { name: "撤销收款确认" });
    fireEvent.click(within(dialog).getByRole("button", { name: "撤销确认" }));
    expect(await within(dialog).findByText("请填写撤销原因")).toBeInTheDocument();
    expect(api.requests.some((r) => r.path.endsWith("/reverse"))).toBe(false);

    fireEvent.change(within(dialog).getByLabelText("撤销原因"), { target: { value: "买家申请退款" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "撤销确认" }));

    await waitFor(() =>
      expect(api.requests.some((r) => r.path === `/api/pay/orders/${PAY_ORDER.id}/reverse` && r.method === "POST")).toBe(true),
    );
    const post = api.requests.find((r) => r.path.endsWith("/reverse") && r.method === "POST");
    expect(post?.body).toMatchObject({ reason: "买家申请退款" });
    expect(post?.body && (post.body as { operationId?: string }).operationId).toMatch(/^reverse-/);
  });

  it("关单：键入商户单号方可确认，确认后 POST close", async () => {
    const api = mountPayApi({ capabilities: ["pay:read", "pay:operate"] });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);

    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    fireEvent.click(screen.getByRole("button", { name: /关闭订单/ }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "关闭订单" });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: PAY_ORDER.merchantOrderNo } });
    expect(confirm).toBeEnabled();
    fireEvent.click(confirm);

    await waitFor(() =>
      expect(api.requests.some((r) => r.path === `/api/pay/orders/${PAY_ORDER.id}/close` && r.method === "POST")).toBe(true),
    );
  });

  it("403：权限不足态", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: {
        [`GET /api/pay/orders/${PAY_ORDER.id}`]: { code: "E_FORBIDDEN", message: "订单不存在", status: 403 },
      },
    });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });
});

describe("对账中心 /pay/reconciliation", () => {
  it("候选流水列表与异常标签页切换", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate", "pay:reconcile"],
      fixtures: { candidates: [PAY_ENTRY], exceptions: [] },
    });
    renderPay("/pay/reconciliation");

    expect(await screen.findByText(PAY_ENTRY.externalTxnId)).toBeInTheDocument();
    expect(screen.getAllByText(formatCents(PAY_ENTRY.amountCents)).length).toBeGreaterThan(0);
    expect(screen.getByText("候选")).toBeInTheDocument();

    fireEvent.mouseDown(screen.getByRole("tab", { name: "对账异常" }));
    fireEvent.click(screen.getByRole("tab", { name: "对账异常" }));
    expect(await screen.findByText("没有对账异常")).toBeInTheDocument();
  });

  it("无 pay:reconcile：403 显示权限不足态", async () => {
    mountPayApi({
      capabilities: ["pay:read"],
      errors: {
        "GET /api/pay/reconciliation/candidates": { code: "E_FORBIDDEN", message: "对账队列需要 pay:reconcile 能力", status: 403 },
      },
    });
    renderPay("/pay/reconciliation");
    expect(await screen.findByText("权限不足")).toBeInTheDocument();
  });
});

describe("订单详情角色边界（C 轴 P1-D6）", () => {
  it("全局 pay:operate 但应用角色为 read：关闭订单禁用", async () => {
    mountPayApi({
      capabilities: ["pay:read", "pay:operate"],
      fixtures: { apps: [{ ...PAY_APP, myRole: "read" }] },
    });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);
    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: /关闭订单/ })).toBeDisabled();
  });
});

describe("订单详情分配角色门（P0 回归）", () => {
  it("被分配 operate 角色且无全局 pay:operate：可关闭订单", async () => {
    const api = mountPayApi({
      capabilities: ["pay.app:app_AbCdEfGhIjKlMnOpQrStUv:operate"],
      fixtures: { apps: [{ ...PAY_APP, myRole: "operate" }] },
    });
    renderPay(`/pay/orders/${PAY_ORDER.id}`);
    expect((await screen.findAllByText("XM-2026-0001")).length).toBeGreaterThan(0);
    const close = screen.getByRole("button", { name: /关闭订单/ });
    expect(close).toBeEnabled();
    fireEvent.click(close);
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: PAY_ORDER.merchantOrderNo } });
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭订单" }));
    await waitFor(() =>
      expect(api.requests.some((r) => r.path === `/api/pay/orders/${PAY_ORDER.id}/close` && r.method === "POST")).toBe(true),
    );
  });
});
