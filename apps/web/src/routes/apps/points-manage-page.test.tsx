// FDE2E Hive web —— 积分管理页单测（加载/统计渲染/账户搜索/流水筛选/空态/错误重试/403 权限）
import { afterEach, describe, expect, it, vi } from "vitest";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { MemoryRouter } from "react-router";

import type {
  PointsAccount,
  PointsAccountsPage,
  PointsStats,
  PointsTransaction,
  PointsTransactionsPage,
} from "@/lib/api";
import { PointsManagePage } from "@/routes/apps/points-manage-page";
import { PageChromeProvider } from "@/components/blocks/page-chrome";
import { ChromeTitleProbe } from "@/test/list-harness";

function json(body: unknown, status = 200): Response {
  return new Response(JSON.stringify(body), {
    status,
    headers: { "Content-Type": "application/json" },
  });
}

function utcDayKey(date: Date): string {
  const y = date.getUTCFullYear();
  const m = String(date.getUTCMonth() + 1).padStart(2, "0");
  const d = String(date.getUTCDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

function daysAgoUtc(days: number): string {
  return utcDayKey(new Date(Date.now() - days * 24 * 60 * 60 * 1000));
}

const STATS: PointsStats = {
  accountsTotal: 3,
  accountsBound: 2,
  totalPointsCents: 12345,
  transferredInCents: 20000,
  transferredOutCents: 7655,
  transactionsTotal: 4,
  series: [
    { day: daysAgoUtc(1), count: 2, inflowCents: 15000, outflowCents: 4000 },
    { day: daysAgoUtc(0), count: 3, inflowCents: 5000, outflowCents: 3655 },
  ],
  rangeSummary: { count: 5, inflowCents: 20000, outflowCents: 7655 },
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
    transferredInCents: 0,
    transferredOutCents: 0,
    transactionCount: 0,
    updatedAt: "2026-12-28T00:00:00.000Z",
  },
];

const TRANSACTIONS: PointsTransaction[] = [
  {
    id: "ledger-1",
    accountId: "acct-1",
    accountUsername: "alice",
    accountDisplayName: "Alice",
    deltaCents: -500,
    balanceAfterCents: 10050,
    counterpartyAccountId: "acct-2",
    counterpartyUsername: "bob",
    reason: "transfer",
    refId: "intent-1",
    memo: "测试转入",
    createdAt: "2026-12-28T00:00:00.000Z",
  },
  {
    id: "ledger-2",
    accountId: "acct-2",
    accountUsername: "bob",
    accountDisplayName: "Bob",
    deltaCents: 500,
    balanceAfterCents: 500,
    counterpartyAccountId: "acct-1",
    counterpartyUsername: "alice",
    reason: "payment",
    refId: "order-9",
    memo: "订单支付",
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
        <PageChromeProvider>
          <ChromeTitleProbe />
          <PointsManagePage />
        </PageChromeProvider>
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
      if (url.includes("bucket=day")) return Promise.resolve(json(stats));
      const { series: _series, rangeSummary: _rangeSummary, ...base } = stats;
      return Promise.resolve(json(base));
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
          json({ code: "E_INTERNAL", message: "积分流水暂时不可用" }, overrides.transactionsStatus),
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

  it("统计与账户表渲染：金额以整数积分展示，不含 key 字段", async () => {
    mountApi();
    renderPage();

    expect(await screen.findByText("积分管理")).toBeInTheDocument();
    expect(await screen.findByText("账户数")).toBeInTheDocument();
    expect(screen.getByText("已绑定")).toBeInTheDocument();
    expect(screen.getByText("12,345 积分")).toBeInTheDocument();
    expect(screen.getAllByText("20,000 积分").length).toBeGreaterThan(0);
    expect(screen.getByText("7,655 积分")).toBeInTheDocument();
    expect(screen.getAllByText("流水数").length).toBeGreaterThan(0);
    // 当前快照计数是普通事实行（<dl> + dt/dd），不是大字 KPI 卡
    const facts = screen.getByRole("region", { name: "积分统计" });
    expect(facts.querySelector("dl")).not.toBeNull();
    expect(facts.querySelectorAll('[data-slot="card"]')).toHaveLength(0);
    expect(facts.querySelectorAll(".text-2xl")).toHaveLength(0);
    expect(within(facts).getByText("账户数").tagName).toBe("DT");
    expect(within(facts).getByText("3").closest("dd")).not.toBeNull();

    expect(await screen.findByText("alice")).toBeInTheDocument();
    expect(screen.getByText("普通组")).toBeInTheDocument();
    expect(screen.getByText("10,050 积分")).toBeInTheDocument();
    expect(screen.getByText("9,950 积分")).toBeInTheDocument();
    expect(screen.queryByText("公钥指纹")).toBeNull();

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

  it("积分流水：类型筛选进入 transactions 请求，展示 delta/余额/对方/备注", async () => {
    mountApi();
    renderPage();
    await screen.findByText("alice");

    fireEvent.click(screen.getByRole("tab", { name: "积分流水" }));
    expect(await screen.findByText("测试转入")).toBeInTheDocument();
    expect(screen.getByText("order-9")).toBeInTheDocument();
    expect(screen.getByText("-500 积分")).toBeInTheDocument();
    expect(screen.getByText("500 积分")).toBeInTheDocument();
    expect(screen.getAllByText("bob").length).toBeGreaterThan(0);
    expect(document.body.textContent ?? "").not.toContain("$");
    expect(document.body.textContent ?? "").not.toContain("USD");

    const reasonTrigger = screen.getByLabelText("按流水类型筛选");
    fireEvent.pointerDown(reasonTrigger, { button: 0, ctrlKey: false });
    fireEvent.click(reasonTrigger);
    const payment = await screen.findByRole("option", { name: "支付" });
    fireEvent.pointerDown(payment, { button: 0, ctrlKey: false });
    fireEvent.pointerUp(payment, { button: 0, ctrlKey: false });
    fireEvent.click(payment);

    await waitFor(() => {
      expect(
        calls().some(
          (url) => url.includes("/api/apps/points/transactions?") && url.includes("reason=payment"),
        ),
      ).toBe(true);
    });
  });

  it("可溯源统计卡：请求 bucket=day 的 7 日窗口，迷你图 + 点击展开按天明细", async () => {
    mountApi();
    renderPage();
    await screen.findByText("积分管理");

    const trigger = await screen.findByRole("button", { name: /近 7 天积分流水：点击查看统计明细/ });
    const statsCalls = calls()
      .filter((url) => url.startsWith("/api/apps/points/stats"))
      .map((url) => new URL(url, "http://localhost"));
    expect(statsCalls.length).toBeGreaterThan(0);
    const dayCall = statsCalls.find((url) => url.searchParams.get("bucket") === "day");
    expect(dayCall).toBeDefined();
    const from = Date.parse(dayCall!.searchParams.get("from")!);
    const to = Date.parse(dayCall!.searchParams.get("to")!);
    expect(to - from).toBeGreaterThanOrEqual(6 * 24 * 60 * 60 * 1000);
    expect(to - from).toBeLessThan(7 * 24 * 60 * 60 * 1000);
    expect(screen.getByRole("img", { name: "近 7 天积分流水迷你柱状图" })).toBeInTheDocument();
    expect(screen.getAllByText("5").length).toBeGreaterThan(0);

    fireEvent.click(trigger);
    const dialog = await screen.findByRole("dialog");
    expect(within(dialog).getByRole("img", { name: "近 7 天积分流水详细图表" })).toBeInTheDocument();
    const table = within(dialog).getByRole("table", { name: "按天明细" });
    expect(within(table).getAllByRole("row")).toHaveLength(8);
    const todayRow = within(table)
      .getAllByRole("row")
      .find((row) => within(row).queryByText(daysAgoUtc(0)))!;
    const cells = within(todayRow).getAllByRole("cell").map((cell) => cell.textContent);
    // 日期 / 笔数 / 转入（与卡片同格式化）/ 转出
    expect(cells).toEqual([daysAgoUtc(0), "3", "5,000 积分", "3,655 积分"]);
    fireEvent.click(within(dialog).getByRole("button", { name: "关闭" }));
  });

  it("后端无 series（旧接口）：不渲染统计卡", async () => {
    mountApi({
      stats: {
        accountsTotal: 3,
        accountsBound: 2,
        totalPointsCents: 12345,
        transferredInCents: 20000,
        transferredOutCents: 7655,
        transactionsTotal: 4,
      },
    });
    renderPage();
    expect(await screen.findByText("账户数")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /近 7 天积分流水：点击查看统计明细/ })).toBeNull();
    expect(screen.queryByRole("img", { name: "近 7 天积分流水迷你柱状图" })).toBeNull();
  });

  it("空态：无账户时给出引导与清除搜索动作", async () => {
    mountApi({
      accounts: { items: [], total: 0, page: 1, pageSize: 20 },
    });
    renderPage();

    expect(await screen.findByText("还没有积分账户")).toBeInTheDocument();
    expect(screen.getByText(/用户绑定 Magpie Key 并产生流水后/)).toBeInTheDocument();
  });

  it("错误态：统计失败仅行内提示（非卡片），账户与流水仍可用；重试重新请求", async () => {
    mountApi({ statsStatus: 500 });
    renderPage();

    const notice = await screen.findByText(/积分统计暂时无法加载/);
    expect(notice.closest('[data-slot="card"]')).toBeNull();
    // 其余功能仍可用：账户列表与 Tabs 渲染，未因统计失败整页报错
    expect(await screen.findByText("alice")).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "账户积分" })).toBeInTheDocument();
    expect(screen.getByRole("tab", { name: "积分流水" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /近 7 天积分流水：点击查看统计明细/ })).toBeNull();
    expect(calls().some((url) => url.startsWith("/api/apps/points/accounts"))).toBe(true);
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
