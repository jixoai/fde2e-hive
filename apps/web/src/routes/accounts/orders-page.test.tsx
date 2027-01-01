// FDE2E Hive web —— accounts 用户端「订单」页单测（feat-account-orders W3）
//
// 覆盖：加载骨架 / 空态引导 / 错误可重试 / 混合五态（状态标签、金额与尾数、时间、排队提示） /
// pending 继续支付外链与首个实心主按钮 / queued 仅取消 / 已支付等无动作 /
// 取消确认对话框（再想想、确认调用、toast、invalidate 刷新）/ 取消 409 可读错误且不丢列表 /
// 加载更多 / canPay=false 或缺 checkoutUrl 不显示继续支付 / 可见文案无内部术语。
import { afterEach, describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { MemoryRouter } from "react-router";
import { toast } from "sonner";

import type { MeOrder } from "@/lib/api";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { AccountOrdersPage } from "@/routes/accounts/orders-page";
import { ChromeTitleProbe } from "@/test/list-harness";

vi.mock("sonner", () => ({ toast: { success: vi.fn(), error: vi.fn() } }));

const fetchMock = vi.fn<typeof fetch>();

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const FUTURE = new Date(Date.now() + 4 * 60 * 1000 + 32 * 1000).toISOString();

function makeOrder(overrides: Partial<MeOrder> = {}): MeOrder {
  return {
    id: "ro-1",
    productId: "prod-1",
    productName: "100 积分",
    productCategory: "chat-points",
    creditsCents: 10000,
    priceCents: 1000,
    requestedCents: 1000,
    payableCents: 999,
    tailCents: -1,
    status: "pending",
    createdAt: "2026-12-31T06:08:00.000Z",
    expiresAt: FUTURE,
    checkoutUrl: "https://pay.fde2e.com/checkout/ct_9f2a1c7b2e4d6a90b3c1",
    canCancel: true,
    canPay: true,
    ...overrides,
  };
}

function listResponse(items: MeOrder[], total = items.length, limit = 20, offset = 0) {
  return json({ items, total, limit, offset });
}

function renderOrders() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/orders"]}>
        <PageChromeProvider>
          <ChromeTitleProbe />
          <AccountOrdersPage />
        </PageChromeProvider>
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function urlOf(input: RequestInfo | URL): string {
  return typeof input === "string"
    ? input
    : input instanceof URL
      ? input.toString()
      : input.url;
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
  vi.mocked(toast.success).mockReset();
  vi.mocked(toast.error).mockReset();
});

describe("accounts 订单页", () => {
  it("加载中：同形骨架 aria-busy，页头标题「订单」", async () => {
    fetchMock.mockImplementation(() => new Promise<Response>(() => undefined));
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(screen.getByRole("heading", { name: "订单" })).toBeInTheDocument();
    const status = screen.getByRole("status", { name: "正在加载订单" });
    expect(status).toHaveAttribute("aria-busy", "true");
    expect(status.querySelectorAll("[data-slot='skeleton']").length).toBeGreaterThan(0);
  });

  it("空态：还没有订单 + 去看看我的应用 / 返回首页 引导", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (urlOf(input).startsWith("/api/me/orders")) return listResponse([]);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("还没有订单")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "加载更多" })).toBeNull();
    /* Button 组合 Link（render + nativeButton=false）把 role 设为 button；跳转仍走 href。 */
    const apps = screen.getByRole("button", { name: "去看看我的应用" });
    expect(apps).toHaveAttribute("href", "/apps");
    const home = screen.getByRole("button", { name: "返回首页" });
    expect(home).toHaveAttribute("href", "/");
  });

  it("错误态：订单加载失败 + 可重试（点击重新请求）", async () => {
    let calls = 0;
    fetchMock.mockImplementation(async (input) => {
      if (urlOf(input).startsWith("/api/me/orders")) {
        calls += 1;
        if (calls === 1) {
          return json({ code: "E_UNAVAILABLE", message: "服务暂时不可用，请稍后重试" }, 500);
        }
        return listResponse([]);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("订单加载失败")).toBeInTheDocument();
    const retry = screen.getByRole("button", { name: "重试" });
    fireEvent.click(retry);
    await waitFor(() => expect(calls).toBe(2));
    expect(await screen.findByText("还没有订单")).toBeInTheDocument();
  });

  it("混合五态：中文状态标签、金额与原价/尾数文案、时间与排队提示", async () => {
    const orders: MeOrder[] = [
      makeOrder({ id: "ro-1", productName: "100 积分", status: "pending" }),
      makeOrder({
        id: "ro-2",
        productName: "500 积分",
        status: "queued",
        requestedCents: 5000,
        payableCents: 5001,
        tailCents: 1,
        checkoutUrl: undefined,
        canPay: false,
        canCancel: true,
        expiresAt: undefined,
      }),
      makeOrder({
        id: "ro-3",
        productName: "200 积分",
        status: "credited",
        creditedAt: "2026-12-29T13:17:00.000Z",
        checkoutUrl: undefined,
        canPay: false,
        canCancel: false,
      }),
      makeOrder({
        id: "ro-4",
        productName: "300 积分",
        status: "cancelled",
        cancelledAt: "2026-12-28T02:09:00.000Z",
        checkoutUrl: undefined,
        canPay: false,
        canCancel: false,
      }),
      makeOrder({
        id: "ro-5",
        productName: "800 积分",
        status: "expired",
        requestedCents: 1000,
        payableCents: 1000,
        tailCents: 0,
        checkoutUrl: undefined,
        canPay: false,
        canCancel: false,
        expiresAt: "2026-12-26T02:11:00.000Z",
      }),
    ];
    fetchMock.mockImplementation(async (input) => {
      if (urlOf(input).startsWith("/api/me/orders")) return listResponse(orders);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("100 积分")).toBeInTheDocument();
    for (const label of ["待支付", "排队中", "已支付", "已取消", "已过期"]) {
      expect(screen.getByText(label)).toBeInTheDocument();
    }
    /* 分类次级文字（chat-points → Chat 积分，消费级白话） */
    expect(screen.getAllByText("Chat 积分")).toHaveLength(5);
    expect(screen.queryByText("chat-points")).toBeNull();

    /* 待支付：应付 ¥9.99 / 原价 ¥10.00 / 幸运红包 −¥0.01 / 剩余倒计时 */
    const pendingRow = screen.getByRole("article", { name: "100 积分，待支付" });
    expect(within(pendingRow).getByText("应付")).toBeInTheDocument();
    expect(within(pendingRow).getByText("¥9.99")).toBeInTheDocument();
    expect(within(pendingRow).getByText("原价 ¥10.00")).toBeInTheDocument();
    expect(within(pendingRow).getByText("幸运红包 −¥0.01")).toBeInTheDocument();
    expect(within(pendingRow).getByText(/剩余 \d{2}:\d{2}/)).toBeInTheDocument();

    /* 排队中：应付 ¥50.01 / 原价 ¥50.00 / 手续费 +¥0.01 / 排队提示 */
    const queuedRow = screen.getByRole("article", { name: "500 积分，排队中" });
    expect(within(queuedRow).getByText("应付")).toBeInTheDocument();
    expect(within(queuedRow).getByText("¥50.01")).toBeInTheDocument();
    expect(within(queuedRow).getByText("原价 ¥50.00")).toBeInTheDocument();
    expect(within(queuedRow).getByText("手续费 +¥0.01")).toBeInTheDocument();
    expect(within(queuedRow).getByText("收银正忙，稍后为你分配")).toBeInTheDocument();

    /* 已支付：实付 ¥9.99 + 到账时间 */
    const creditedRow = screen.getByRole("article", { name: "200 积分，已支付" });
    expect(within(creditedRow).getByText("实付")).toBeInTheDocument();
    expect(within(creditedRow).getByText("¥9.99")).toBeInTheDocument();
    expect(within(creditedRow).getByText(/^到账 /)).toBeInTheDocument();
    expect(within(creditedRow).getByText(/^创建 /)).toBeInTheDocument();

    /* 已取消：应付金额 + 取消时间 */
    const cancelledRow = screen.getByRole("article", { name: "300 积分，已取消" });
    expect(within(cancelledRow).getByText("应付")).toBeInTheDocument();
    expect(within(cancelledRow).getByText(/^取消 /)).toBeInTheDocument();

    /* 已过期：无尾数时只显示应付金额 + 过期时间 */
    const expiredRow = screen.getByRole("article", { name: "800 积分，已过期" });
    expect(within(expiredRow).getByText("¥10.00")).toBeInTheDocument();
    expect(within(expiredRow).queryByText(/^原价 /)).toBeNull();
    expect(within(expiredRow).queryByText(/幸运红包|手续费/)).toBeNull();
    expect(within(expiredRow).getByText(/^过期 /)).toBeInTheDocument();
  });

  it("pending：「继续支付」外链 checkoutUrl（target=_blank + noopener）、首个实心主按钮、其余 outline；queued 仅「取消订单」；已支付/已取消/已过期无动作", async () => {
    const orders: MeOrder[] = [
      makeOrder({
        id: "ro-1",
        productName: "100 积分",
        checkoutUrl: "https://pay.fde2e.com/checkout/ct_first",
      }),
      makeOrder({
        id: "ro-2",
        productName: "600 积分",
        checkoutUrl: "https://pay.fde2e.com/checkout/ct_second",
      }),
      makeOrder({
        id: "ro-3",
        productName: "500 积分",
        status: "queued",
        checkoutUrl: undefined,
        canPay: false,
        canCancel: true,
      }),
      makeOrder({
        id: "ro-4",
        productName: "200 积分",
        status: "credited",
        checkoutUrl: undefined,
        canPay: false,
        canCancel: false,
      }),
      makeOrder({
        id: "ro-5",
        productName: "300 积分",
        status: "cancelled",
        checkoutUrl: undefined,
        canPay: false,
        canCancel: false,
      }),
      makeOrder({
        id: "ro-6",
        productName: "800 积分",
        status: "expired",
        checkoutUrl: undefined,
        canPay: false,
        canCancel: false,
      }),
    ];
    fetchMock.mockImplementation(async (input) => {
      if (urlOf(input).startsWith("/api/me/orders")) return listResponse(orders);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("100 积分")).toBeInTheDocument();

    const payLinks = screen.getAllByRole("link", { name: /^继续支付：/ });
    expect(payLinks).toHaveLength(2);
    const firstPay = screen.getByRole("link", { name: "继续支付：100 积分" });
    expect(firstPay).toHaveAttribute("href", "https://pay.fde2e.com/checkout/ct_first");
    expect(firstPay).toHaveAttribute("target", "_blank");
    expect(firstPay.getAttribute("rel")).toContain("noopener");
    expect(firstPay.getAttribute("rel")).toContain("noreferrer");
    /* 每视图 ≤1 个实心主按钮：仅第一张可支付的 pending 用主按钮，其余 outline */
    expect(firstPay.className).toContain("bg-primary");
    const secondPay = screen.getByRole("link", { name: "继续支付：600 积分" });
    expect(secondPay).toHaveAttribute("href", "https://pay.fde2e.com/checkout/ct_second");
    expect(secondPay.className).not.toContain("bg-primary");
    expect(secondPay.className).toContain("border-border");

    /* pending 两张都带可区分的「取消订单」按钮；queued 只有取消 */
    const pendingRow = screen.getByRole("article", { name: "100 积分，待支付" });
    expect(
      within(pendingRow).getByRole("button", { name: "取消订单：100 积分" }),
    ).toBeInTheDocument();
    const queuedRow = screen.getByRole("article", { name: "500 积分，排队中" });
    expect(
      within(queuedRow).getByRole("button", { name: "取消订单：500 积分" }),
    ).toBeInTheDocument();
    expect(within(queuedRow).queryByRole("link")).toBeNull();

    /* 已支付/已取消/已过期：无任何动作按钮或链接 */
    for (const name of ["200 积分，已支付", "300 积分，已取消", "800 积分，已过期"]) {
      const row = screen.getByRole("article", { name });
      expect(within(row).queryByRole("button")).toBeNull();
      expect(within(row).queryByRole("link")).toBeNull();
    }

    /* 取消按钮 aria-label 带商品名可区分 */
    expect(screen.getByRole("button", { name: "取消订单：100 积分" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "取消订单：600 积分" })).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "取消订单：500 积分" })).toBeInTheDocument();
    expect(screen.getAllByRole("button", { name: /^取消订单：/ })).toHaveLength(3);
  });

  it("pending 但 canPay=false 或缺 checkoutUrl：不显示「继续支付」，仍可取消", async () => {
    const orders: MeOrder[] = [
      makeOrder({ id: "ro-1", productName: "100 积分", canPay: false }),
      makeOrder({
        id: "ro-2",
        productName: "200 积分",
        canPay: true,
        checkoutUrl: undefined,
      }),
      makeOrder({
        id: "ro-3",
        productName: "300 积分",
        canPay: true,
        checkoutUrl: "javascript:alert(1)",
      }),
    ];
    fetchMock.mockImplementation(async (input) => {
      if (urlOf(input).startsWith("/api/me/orders")) return listResponse(orders);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("100 积分")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /^继续支付：/ })).toBeNull();
    expect(screen.getAllByRole("button", { name: /^取消订单：/ })).toHaveLength(3);
  });

  it("取消流程：确认对话框（再想想不调用 / 确认调用 POST + toast + invalidate 即时刷新）", async () => {
    const pathCalls: string[] = [];
    let cancelled = false;
    fetchMock.mockImplementation(async (input, init) => {
      const url = urlOf(input);
      if (url === "/api/me/orders/ro-1/cancel" && init?.method === "POST") {
        cancelled = true;
        return json({
          order: makeOrder({
            id: "ro-1",
            status: "cancelled",
            cancelledAt: "2026-12-31T06:10:00.000Z",
            checkoutUrl: undefined,
            canPay: false,
            canCancel: false,
          }),
        });
      }
      if (url.startsWith("/api/me/orders")) {
        pathCalls.push(url);
        return listResponse([
          cancelled
            ? makeOrder({
                id: "ro-1",
                status: "cancelled",
                cancelledAt: "2026-12-31T06:10:00.000Z",
                checkoutUrl: undefined,
                canPay: false,
                canCancel: false,
              })
            : makeOrder(),
        ]);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("待支付")).toBeInTheDocument();
    expect(pathCalls).toHaveLength(1);

    fireEvent.click(screen.getByRole("button", { name: "取消订单：100 积分" }));
    let dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText("取消订单？")).toBeInTheDocument();
    expect(within(dialog).getByText("100 积分")).toBeInTheDocument();
    expect(within(dialog).getByText("应付 ¥9.99")).toBeInTheDocument();
    expect(
      within(dialog).getByText("取消后，锁定的 ¥9.99 会立即释放，收银台链接同时失效。"),
    ).toBeInTheDocument();

    /* 再想想：关闭对话框、不调用取消端点、不 toast */
    fireEvent.click(within(dialog).getByRole("button", { name: "再想想" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(cancelled).toBe(false);
    expect(toast.success).not.toHaveBeenCalled();

    /* 确认取消 */
    fireEvent.click(screen.getByRole("button", { name: "取消订单：100 积分" }));
    dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "取消订单" }));

    await waitFor(() => expect(cancelled).toBe(true));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(toast.success).toHaveBeenCalledWith("订单已取消", {
      description: "锁定的 ¥9.99 已释放",
    });
    /* 成功后 invalidate：列表被重新拉取，行状态/动作即时更新 */
    await waitFor(() => expect(pathCalls.length).toBeGreaterThanOrEqual(2));
    expect(await screen.findByText("已取消")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /^继续支付：/ })).toBeNull();
    expect(screen.queryByRole("button", { name: /^取消订单：/ })).toBeNull();
    expect(screen.getByText("¥9.99")).toBeInTheDocument();
    expect(screen.getByText(/^取消 /)).toBeInTheDocument();
  });

  it("取消失败（409）：对话框保留并显示可读错误，列表不消失、不 toast 成功", async () => {
    fetchMock.mockImplementation(async (input, init) => {
      const url = urlOf(input);
      if (url === "/api/me/orders/ro-1/cancel" && init?.method === "POST") {
        return json(
          { code: "E_CONFLICT", message: "充值订单已支付，正在入账，不能取消" },
          409,
        );
      }
      if (url.startsWith("/api/me/orders")) return listResponse([makeOrder()]);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("待支付")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "取消订单：100 积分" }));
    const dialog = await screen.findByRole("alertdialog");
    fireEvent.click(within(dialog).getByRole("button", { name: "取消订单" }));

    expect(await within(dialog).findByText("充值订单已支付，正在入账，不能取消")).toBeInTheDocument();
    expect(screen.getByRole("alertdialog")).toBeInTheDocument();
    expect(toast.error).toHaveBeenCalledWith("充值订单已支付，正在入账，不能取消");
    expect(toast.success).not.toHaveBeenCalled();
    /* 列表仍在，行仍为待支付并保留动作（对话框打开时底层页面 aria-hidden，按 DOM 取行） */
    const row = document.querySelector<HTMLElement>('article[aria-label="100 积分，待支付"]');
    expect(row).not.toBeNull();
    expect(within(row!).getByText("100 积分")).toBeInTheDocument();
    expect(within(row!).getByText("待支付")).toBeInTheDocument();
    expect(row!.querySelector('button[aria-label="取消订单：100 积分"]')).not.toBeNull();
  });

  it("加载更多：已加载 < total 时显示，点击取下一页并追加，达到 total 后消失", async () => {
    const all: MeOrder[] = Array.from({ length: 25 }, (_, index) =>
      makeOrder({
        id: `ro-${index + 1}`,
        productName: `商品 ${index + 1}`,
        status: index === 0 ? "pending" : "credited",
        checkoutUrl: index === 0 ? "https://pay.fde2e.com/checkout/ct_first" : undefined,
        canPay: index === 0,
        canCancel: index === 0,
        creditedAt: index === 0 ? undefined : "2026-12-29T13:17:00.000Z",
      }),
    );
    const requests: string[] = [];
    fetchMock.mockImplementation(async (input) => {
      const url = urlOf(input);
      if (url.startsWith("/api/me/orders")) {
        requests.push(url);
        const parsed = new URL(url, "https://accounts.test");
        const limit = Number(parsed.searchParams.get("limit") ?? "20");
        const offset = Number(parsed.searchParams.get("offset") ?? "0");
        return listResponse(all.slice(offset, offset + limit), all.length, limit, offset);
      }
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("商品 1")).toBeInTheDocument();
    expect(screen.getAllByRole("article")).toHaveLength(20);
    expect(screen.queryByText("商品 21")).toBeNull();
    const loadMore = screen.getByRole("button", { name: "加载更多" });

    fireEvent.click(loadMore);
    await waitFor(() => expect(screen.getByText("商品 25")).toBeInTheDocument());
    expect(screen.getAllByRole("article")).toHaveLength(25);
    expect(screen.getByText("商品 1")).toBeInTheDocument();
    expect(requests.some((url) => url.includes("offset=20"))).toBe(true);
    await waitFor(() =>
      expect(screen.queryByRole("button", { name: "加载更多" })).toBeNull(),
    );
  });

  it("可见文案不含内部术语（pay:read / 交易 / 支付渠道 / 商品管理 / emoji / 可见 ·）", async () => {
    fetchMock.mockImplementation(async (input) => {
      if (urlOf(input).startsWith("/api/me/orders")) return listResponse([makeOrder()]);
      return json({ code: "E_NOT_FOUND", message: "not found" }, 404);
    });
    vi.stubGlobal("fetch", fetchMock);
    renderOrders();

    expect(await screen.findByText("100 积分")).toBeInTheDocument();
    const text = document.body.textContent ?? "";
    for (const forbidden of ["pay:read", "交易", "支付渠道", "商品管理", "realm", "actor_kind"]) {
      expect(text).not.toContain(forbidden);
    }
    expect(text).not.toContain(" · ");
    expect(text).not.toMatch(/\p{Extended_Pictographic}/u);
    /* 页头无 eyebrow、无主按钮（0–1 主按钮规则：首屏主按钮只在第一张待支付行内） */
    expect(document.querySelector(".eyebrow")).toBeNull();
    expect(document.querySelector("[data-slot='page-header'] [data-variant='default']")).toBeNull();
  });
});
