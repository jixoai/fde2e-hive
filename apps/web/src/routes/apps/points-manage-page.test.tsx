// FDE2E Hive web —— 积分管理页单测（加载/统计渲染/账户搜索/交易筛选/空态/错误重试/403 权限）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import type {
  PointsAccount,
  PointsAccountsPage,
  PointsStats,
  PointsTransaction,
  PointsTransactionsPage,
} from "@/lib/api";
import { PointsManagePage } from "@/routes/apps/points-manage-page";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

const STATS: PointsStats = {
  accountsTotal: 3,
  accountsBound: 2,
  totalPointsCents: 12345,
  transferredInCents: 20000,
  transferredOutCents: 7655,
  transactionsTotal: 4,
  pendingIntents: 1,
  ordersPaid: 2,
  ordersDelivered: 1,
};

const ACCOUNTS: PointsAccount[] = [
  {
    accountId: "acct-1",
    username: "alice",
    displayName: "Alice",
    role: "user",
    status: "active",
    groupKey: "normal",
    groupName: "普通组",
    balanceCents: 10050,
    keyRegistered: true,
    keyFingerprint: "fp-alice-1234567890",
    transferredInCents: 20000,
    transferredOutCents: 9950,
    transactionCount: 3,
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
  {
    accountId: "acct-2",
    username: "bob",
    displayName: "Bob",
    role: "user",
    status: "active",
    groupKey: "vip",
    groupName: "VIP 组",
    balanceCents: 0,
    keyRegistered: false,
    keyFingerprint: null,
    transferredInCents: 0,
    transferredOutCents: 0,
    transactionCount: 0,
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
];

const TRANSACTIONS: PointsTransaction[] = [
  {
    id: "intent-1",
    kind: "transfer",
    status: "completed",
    fromAccountId: "acct-1",
    fromUsername: "alice",
    fromDisplayName: "Alice",
    toAccountId: "acct-2",
    toUsername: "bob",
    toDisplayName: "Bob",
    amountCents: 500,
    memo: "测试转入",
    createdAt: "2026-12-28T00:00:00.000Z",
    completedAt: "2026-12-28T00:01:00.000Z",
  },
  {
    id: "intent-2",
    kind: "payment",
    status: "pending",
    fromAccountId: "acct-2",
    fromUsername: "bob",
    fromDisplayName: "Bob",
    toAccountId: "acct-1",
    toUsername: "alice",
    toDisplayName: "Alice",
    amountCents: 1200,
    memo: "订单支付",
    refOrderId: "order-9",
    createdAt: "2026-12-28T00:02:00.000Z",
  },
];

const fetchMock = vi.fn<typeof fetch>();

function renderPage() {
  const queryClient = new QueryClient({
    defaultOptions: { queries: { retry: false }, mutations: { retry: false } },
  });
  return render(
    <QueryClientProvider client={queryClient}>
      <MemoryRouter initialEntries={["/apps/points"]}>
        <PointsManagePage />
      </MemoryRouter>
    </QueryClientProvider>,
  );
}

function calls() {
  return fetchMock.mock.calls.map((call) => String(call[0]));
}

function mountApi(
  overrides?: {
    stats?: PointsStats;
    accounts?: PointsAccountsPage;
    transactions?: PointsTransactionsPage;
    statsStatus?: number;
    accountsStatus?: number;
    transactionsStatus?: number;
  },
) {
  const stats = overrides?.stats ?? STATS;
  const accounts =
    overrides?.accounts ?? { items: ACCOUNTS, total: ACCOUNTS.length, page: 1, pageSize: 20 };
  const transactions =
    overrides?.transactions ??
    { items: TRANSACTIONS, total: TRANSACTIONS.length, page: 1, pageSize: 20 };
  fetchMock.mockImplementation((input) => {
    const url = String(input);
    if (url.startsWith("/api/apps/points/stats")) {
      if (overrides?.statsStatus && overrides.statsStatus >= 400) {
        return Promise.resolve(
          json(
            { code: overrides.statsStatus === 403 ? "E_FORBIDDEN" : "E_INTERNAL", message: "积分统计暂时不可用" },
            overrides.statsStatus,
          ),
        );
      }
      return Promise.resolve(json(stats));
    }
    if (url.startsWith("/api/apps/points/accounts")) {
      if (overrides?.accountsStatus && overrides.accountsStatus >= 400) {
        return Promise.resolve(json({ code: "E_INTERNAL", message: "账户暂时不可用" }, overrides.accountsStatus));
      }
      return Promise.resolve(json(accounts));
    }
    if (url.startsWith("/api/apps/points/transactions")) {
      if (overrides?.transactionsStatus && overrides.transactionsStatus >= 400) {
        return Promise.resolve(
          json({ code: "E_INTERNAL", message: "交易记录暂时不可用" }, overrides.transactionsStatus),
        );
      }
      return Promise.resolve(json(transactions));
    }
    return Promise.resolve(json({ code: "E_NOT_FOUND", message: "not found" }, 404));
  });
  vi.stubGlobal("fetch", fetchMock);
}

afterEach(() => {
  fetchMock.mockReset();
  vi.unstubAllGlobals();
});

describe("PointsManagePage", () => {
  it("加载态：统计请求未返回时展示统计骨架", async () => {
    fetchMock.mockImplementation(() => new Promise(() => undefined));
    vi.stubGlobal("fetch", fetchMock);
    renderPage();

    expect(screen.getByLabelText("积分统计加载中")).toBeInTheDocument();
    await waitFor(() => expect(fetchMock).toHaveBeenCalled());
  });

  it("统计与账户表渲染：金额以整数积分展示，未注册公钥显示未设置", async () => {
    mountApi();
    renderPage();

    expect(await screen.findByText("积分管理")).toBeInTheDocument();
    expect(await screen.findByText("账户数")).toBeInTheDocument();
    expect(screen.getByText("已绑定")).toBeInTheDocument();
    expect(screen.getByText("12,345 积分")).toBeInTheDocument();
    expect(screen.getAllByText("20,000 积分").length).toBeGreaterThan(0);
    expect(screen.getByText("7,655 积分")).toBeInTheDocument();
    expect(screen.getAllByText("交易数").length).toBeGreaterThan(0);

    expect(await screen.findByText("alice")).toBeInTheDocument();
    expect(screen.getByText("普通组")).toBeInTheDocument();
    expect(screen.getByText("fp-alice-1234567890")).toBeInTheDocument();
    expect(screen.getByText("未设置")).toBeInTheDocument();
    expect(screen.getByText("10,050 积分")).toBeInTheDocument();
    expect(screen.getByText("9,950 积分")).toBeInTheDocument();

    const bodyText = document.body.textContent ?? "";
    expect(bodyText).not.toContain("$");
    expect(bodyText).not.toContain("USD");
  });

  it("账户搜索：输入经防抖后带 q 请求 accounts", async () => {
    mountApi();
    renderPage();
    await screen.findByText("alice");

    fireEvent.change(screen.getByLabelText("搜索积分账户"), {
      target: { value: "bob" },
    });

    await waitFor(
      () => {
        expect(calls().some((url) => url.includes("/api/apps/points/accounts?") && url.includes("q=bob"))).toBe(true);
      },
      { timeout: 2500 },
    );
  });

  it("交易记录：类型与状态筛选进入 transactions 请求", async () => {
    mountApi();
    renderPage();
    await screen.findByText("alice");

    fireEvent.click(screen.getByRole("tab", { name: "交易记录" }));
    expect(await screen.findByText("alice → bob")).toBeInTheDocument();
    expect(screen.getByText("order-9")).toBeInTheDocument();
    expect(screen.getByText("500 积分")).toBeInTheDocument();
    expect(screen.getByText("1,200 积分")).toBeInTheDocument();
    expect(document.body.textContent ?? "").not.toContain("$");
    expect(document.body.textContent ?? "").not.toContain("USD");

    const typeTrigger = screen.getByLabelText("按交易类型筛选");
    fireEvent.pointerDown(typeTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(typeTrigger);
    const payment = await screen.findByRole("option", { name: "支付" });
    fireEvent.pointerDown(payment, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(payment, { button: 0, ctrlKey: false });
    fireEvent.click(payment);

    await waitFor(() => {
      expect(
        calls().some(
          (url) => url.includes("/api/apps/points/transactions?") && url.includes("type=payment"),
        ),
      ).toBe(true);
    });

    const statusTrigger = screen.getByLabelText("按交易状态筛选");
    fireEvent.pointerDown(statusTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(statusTrigger);
    const completed = await screen.findByRole("option", { name: "已完成" });
    fireEvent.pointerDown(completed, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(completed, { button: 0, ctrlKey: false });
    fireEvent.click(completed);

    await waitFor(() => {
      expect(
        calls().some(
          (url) =>
            url.includes("/api/apps/points/transactions?") &&
            url.includes("status=completed") &&
            url.includes("type=payment"),
        ),
      ).toBe(true);
    });
  });

  it("空态：无账户时给出引导与清除搜索动作", async () => {
    mountApi({
      accounts: { items: [], total: 0, page: 1, pageSize: 20 },
    });
    renderPage();

    expect(await screen.findByText("还没有积分账户")).toBeInTheDocument();
    expect(screen.getByText(/用户绑定 Magpie Key 并产生交易后/)).toBeInTheDocument();
  });

  it("错误态：统计失败展示重试，点击重试重新请求", async () => {
    mountApi({ statsStatus: 500 });
    renderPage();

    expect(await screen.findByText("积分统计暂时无法加载")).toBeInTheDocument();
    const before = calls().length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(calls().length).toBeGreaterThan(before));
  });

  it("403 无权限态：统计返回 403 时展示权限不足且不渲染表", async () => {
    mountApi({ statsStatus: 403 });
    renderPage();

    expect(await screen.findByText("权限不足")).toBeInTheDocument();
    expect(screen.getByText(/仅管理员可访问/)).toBeInTheDocument();
    expect(screen.queryByRole("tab", { name: "账户积分" })).toBeNull();
  });

  it("账户子面板错误可重试", async () => {
    mountApi({ accountsStatus: 500 });
    renderPage();

    expect(await screen.findByText("积分账户暂时无法加载")).toBeInTheDocument();
    const before = calls().length;
    fireEvent.click(screen.getByRole("button", { name: "重试" }));
    await waitFor(() => expect(calls().length).toBeGreaterThan(before));
  });
});
