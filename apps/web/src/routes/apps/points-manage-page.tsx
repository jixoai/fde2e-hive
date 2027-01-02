// FDE2E Hive web —— 积分管理 /apps/points（管理员；零存储通讯契约 §2）
//
// 三块：事实行（账户数/已绑定/积分总量/累计转入/累计转出/流水数——当前快照计数不做大字 KPI 卡）
// + 可溯源统计卡「近 7 天积分流水」（后端 bucket=day 时序）；账户积分表（搜索/分页）、
// 积分流水表（类型/搜索/账号筛选/分页）。金额字段均为整数分，按整数积分展示（千分位 +「积分」）。
// 五态：加载骨架 / 空态 / 错误（可重试）/ 无权限（403）/ 成功；只展示契约列出的公开摘要字段。
import { useEffect, useMemo, useRef, useState } from "react";
import { useSearchParams } from "react-router";
import { useUrlPagination } from "@/lib/list-params";
import {
  ArrowLeftRightIcon,
  RefreshCcwIcon,
  SearchIcon,
  ShieldAlertIcon,
  UsersIcon,
} from "lucide-react";

import { PaginationFooter } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import {
  ChartStatCard,
  buildStatWindow,
  utcDayStartMs,
  type StatSeriesSpec,
} from "@/components/blocks/stat-card-chart";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  ApiError,
  type PointsAccount,
  type PointsStats,
  type PointsTransaction,
  type PointsTransactionReason,
} from "@/lib/api";
import { errorInfo } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useDebouncedValue } from "@/lib/hooks";
import { toneFor } from "@/lib/status";
import {
  usePointsAccounts,
  usePointsStats,
  usePointsTransactions,
} from "@/routes/apps/points/points-hooks";

const PAGE_TITLE = "积分管理";
type ReasonFilter = "all" | PointsTransactionReason;

const REASON_OPTIONS: Array<{ value: ReasonFilter; label: string }> = [
  { value: "all", label: "全部类型" },
  { value: "transfer", label: "转账" },
  { value: "payment", label: "支付" },
  { value: "recharge", label: "充值" },
];

function formatPoints(cents: number): string {
  return `${Math.trunc(cents).toLocaleString("zh-CN")} 积分`;
}

function formatSignedPoints(cents: number): string {
  const value = Math.trunc(cents);
  if (value > 0) return `+${value.toLocaleString("zh-CN")} 积分`;
  return `${value.toLocaleString("zh-CN")} 积分`;
}

function isForbiddenError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

function PointsPermissionDenied() {
  return (
    <EmptyState
      icon={<ShieldAlertIcon />}
      title="权限不足"
      description="积分管理仅管理员可访问；当前账号没有查看积分账户与流水的权限，请联系管理员确认角色。"
    />
  );
}

// ---------------------------------------------------------------------------
// Stats
// ---------------------------------------------------------------------------

const POINTS_STATS_DAYS = 7;
const POINTS_STATS_DAY_MS = 24 * 60 * 60 * 1000;

/** 近 7 天积分流水：转入 success / 转出 brand 堆叠；按天表 日期/笔数/转入/转出。 */
const POINTS_STATS_SPEC: StatSeriesSpec = {
  series: [
    { key: "inflowCents", label: "转入", color: "var(--color-success)" },
    { key: "outflowCents", label: "转出", color: "var(--color-brand-600)" },
  ],
  columns: [
    { key: "count", label: "笔数" },
    { key: "inflowCents", label: "转入", format: formatPoints },
    { key: "outflowCents", label: "转出", format: formatPoints },
  ],
};

const POINTS_STATS_ZERO = { total: 0, count: 0, inflowCents: 0, outflowCents: 0 };

/** 事实行（当前快照计数不是历史时序：标签 + 正常字号数值 + 口径，不做大字 KPI 卡）。 */
function FactItem({
  label,
  value,
  detail,
}: {
  label: string;
  value: string | number;
  detail?: string;
}) {
  return (
    <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 rounded-lg bg-muted/40 px-3 py-2">
      <dt className="text-xs text-muted-foreground">{label}</dt>
      <dd className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
        <span className="text-sm font-medium tabular-nums text-foreground">{value}</span>
        {detail ? <span className="text-xs text-muted-foreground">{detail}</span> : null}
      </dd>
    </div>
  );
}

function StatsSkeleton() {
  return (
    <div role="status" aria-label="积分统计加载中" className="flex flex-col gap-3">
      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
        {Array.from({ length: 6 }).map((_, index) => (
          <div key={index} className="flex flex-col gap-1.5 rounded-lg bg-muted/40 px-3 py-2">
            <Skeleton className="h-3 w-16" />
            <Skeleton className="h-4 w-20" />
          </div>
        ))}
      </div>
    </div>
  );
}

function StatsCards({ stats }: { stats: PointsStats }) {
  const unbound = Math.max(0, stats.accountsTotal - stats.accountsBound);
  return (
    <section aria-label="积分统计" className="flex flex-col gap-3">
      <dl className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3">
        <FactItem label="账户数" value={stats.accountsTotal} />
        <FactItem label="已绑定" value={stats.accountsBound} detail={`未绑定 ${unbound}`} />
        <FactItem label="积分总量" value={formatPoints(stats.totalPointsCents)} />
        <FactItem label="累计转入" value={formatPoints(stats.transferredInCents)} />
        <FactItem label="累计转出" value={formatPoints(stats.transferredOutCents)} />
        <FactItem label="流水数" value={stats.transactionsTotal} />
      </dl>
    </section>
  );
}

// ---------------------------------------------------------------------------
// Accounts panel
// ---------------------------------------------------------------------------

const ACCOUNT_COLUMNS = 8;

function AccountsPanel() {
  const [searchInput, setSearchInput] = useState("");
  const search = useDebouncedValue(searchInput.trim(), 400);
  /* 分页以 URL 为单一真相（page/pageSize；默认值不写 URL）：PaginationFooter 真实链接可分享/直开。 */
  const { page, pageSize, setPage, setPageSize, resetPage, hrefFor } = useUrlPagination({
    basePath: "/apps/points",
    /* 账户页签是默认视图：链接不保留 tab；页码/每页大小与 URL 一致。 */
    extraParams: () => ({ tab: null }),
  });
  const initialSearch = useRef(search);
  useEffect(() => {
    if (initialSearch.current === search) return;
    initialSearch.current = search;
    resetPage();
  }, [search, resetPage]);
  const query = usePointsAccounts({ q: search || undefined, page, pageSize });
  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;

  if (isForbiddenError(query.error)) return <PointsPermissionDenied />;
  if (query.isError) {
    const info = errorInfo(query.error);
    return (
      <ErrorState
        title="积分账户暂时无法加载"
        message={info.message}
        hint={info.hint}
        code={info.code}
        onRetry={() => void query.refetch()}
      />
    );
  }

  const filtersActive = Boolean(search);

  return (
    <div className="flex flex-col gap-3">
      <Toolbar>
        <InputGroup className="max-w-xs">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            placeholder="搜索用户名或显示名"
            aria-label="搜索积分账户"
            value={searchInput}
            onChange={(event) => {
              setSearchInput(event.target.value);
              resetPage();
            }}
          />
        </InputGroup>
        <Button
          variant="outline"
          className="ml-auto"
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {query.isFetching ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCcwIcon data-icon="inline-start" />
          )}
          刷新
        </Button>
      </Toolbar>

      <Card>
        <CardHeader>
          <CardTitle>账户积分</CardTitle>
        </CardHeader>
        <CardContent>
          <Table className="min-w-3xl">
            <TableCaption className="sr-only">账户积分列表</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead scope="col">用户</TableHead>
                <TableHead scope="col">状态</TableHead>
                <TableHead scope="col">分组</TableHead>
                <TableHead scope="col" className="text-right">
                  余额
                </TableHead>
                <TableHead scope="col" className="text-right">
                  累计转入
                </TableHead>
                <TableHead scope="col" className="text-right">
                  累计转出
                </TableHead>
                <TableHead scope="col" className="text-right">
                  流水数
                </TableHead>
                <TableHead scope="col">更新时间</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {query.isPending ? (
                <TableSkeletonRows rows={5} columns={ACCOUNT_COLUMNS} />
              ) : items.length === 0 ? (
                <TableStateRow columns={ACCOUNT_COLUMNS}>
                  <EmptyState
                    icon={<UsersIcon />}
                    title={filtersActive ? "没有匹配的积分账户" : "还没有积分账户"}
                    description={
                      filtersActive
                        ? "当前搜索没有命中；清除搜索可看到全部账户。"
                        : "用户绑定 Magpie Key 并产生流水后，会在此展示积分与累计流水。"
                    }
                    action={
                      filtersActive ? (
                        <Button
                          variant="outline"
                          onClick={() => {
                            setSearchInput("");
                            resetPage();
                          }}
                        >
                          清除搜索
                        </Button>
                      ) : undefined
                    }
                  />
                </TableStateRow>
              ) : (
                items.map((account: PointsAccount) => {
                  const statusMeta = toneFor("account", account.status);
                  return (
                    <TableRow key={account.accountId}>
                      <TableCell>
                        <div className="flex flex-col gap-0.5">
                          <span className="font-medium">{account.username}</span>
                          <span className="text-xs text-muted-foreground">
                            {account.displayName}
                          </span>
                        </div>
                      </TableCell>
                      <TableCell>
                        <StatusBadge
                          tone={statusMeta.tone}
                          label={statusMeta.label}
                          description={statusMeta.description}
                        />
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline">
                          {account.groupName || account.groupKey || "—"}
                        </Badge>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatPoints(account.balanceCents)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatPoints(account.transferredInCents)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatPoints(account.transferredOutCents)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {account.transactionCount}
                      </TableCell>
                      <TableCell className="text-xs text-muted-foreground">
                        {formatDateTime(account.updatedAt)}
                      </TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {!query.isError ? (
        <PaginationFooter
          page={page}
          pageSize={pageSize}
          total={total}
          hrefFor={hrefFor}
          onPageChange={setPage}
          onPageSizeChange={setPageSize}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Transactions panel
// ---------------------------------------------------------------------------

const TRANSACTION_COLUMNS = 8;

function TransactionsPanel() {
  const [reasonFilter, setReasonFilter] = useState<ReasonFilter>("all");
  const [searchInput, setSearchInput] = useState("");
  const search = useDebouncedValue(searchInput.trim(), 400);
  const { page, pageSize, setPage, setPageSize, resetPage, hrefFor } = useUrlPagination({
    basePath: "/apps/points",
    /* 交易流水页签不是默认视图：真实链接带 tab=transactions，直开即落到同一页签的同一页。 */
    extraParams: () => ({ tab: "transactions" }),
  });
  const initialFilter = useRef({ reasonFilter, search });
  useEffect(() => {
    const last = initialFilter.current;
    if (last.reasonFilter === reasonFilter && last.search === search) return;
    initialFilter.current = { reasonFilter, search };
    resetPage();
  }, [reasonFilter, search, resetPage]);
  const query = usePointsTransactions({
    reason: reasonFilter === "all" ? undefined : reasonFilter,
    q: search || undefined,
    page,
    pageSize,
  });
  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;

  if (isForbiddenError(query.error)) return <PointsPermissionDenied />;
  if (query.isError) {
    const info = errorInfo(query.error);
    return (
      <ErrorState
        title="积分流水暂时无法加载"
        message={info.message}
        hint={info.hint}
        code={info.code}
        onRetry={() => void query.refetch()}
      />
    );
  }

  const filtersActive = reasonFilter !== "all" || Boolean(search);
  const clearFilters = () => {
    setReasonFilter("all");
    setSearchInput("");
    resetPage();
  };

  return (
    <div className="flex flex-col gap-3">
      <Toolbar>
        <InputGroup className="max-w-xs">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            placeholder="搜索用户名、对方或备注"
            aria-label="搜索积分流水"
            value={searchInput}
            onChange={(event) => {
              setSearchInput(event.target.value);
              resetPage();
            }}
          />
        </InputGroup>
        <Select
          value={reasonFilter}
          onValueChange={(value) => {
            setReasonFilter((value ?? "all") as ReasonFilter);
            resetPage();
          }}
          items={REASON_OPTIONS}
        >
          <SelectTrigger size="sm" className="w-32" aria-label="按流水类型筛选">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {REASON_OPTIONS.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Button
          variant="outline"
          className="ml-auto"
          disabled={query.isFetching}
          onClick={() => void query.refetch()}
        >
          {query.isFetching ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCcwIcon data-icon="inline-start" />
          )}
          刷新
        </Button>
      </Toolbar>

      <Card>
        <CardHeader>
          <CardTitle>积分流水</CardTitle>
        </CardHeader>
        <CardContent>
          <Table className="min-w-3xl">
            <TableCaption className="sr-only">积分流水列表</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead scope="col">时间</TableHead>
                <TableHead scope="col">账号</TableHead>
                <TableHead scope="col">对方</TableHead>
                <TableHead scope="col" className="text-right">
                  变动
                </TableHead>
                <TableHead scope="col" className="text-right">
                  变动后余额
                </TableHead>
                <TableHead scope="col">类型</TableHead>
                <TableHead scope="col">引用 ref</TableHead>
                <TableHead scope="col">备注</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {query.isPending ? (
                <TableSkeletonRows rows={5} columns={TRANSACTION_COLUMNS} />
              ) : items.length === 0 ? (
                <TableStateRow columns={TRANSACTION_COLUMNS}>
                  <EmptyState
                    icon={<ArrowLeftRightIcon />}
                    title={filtersActive ? "没有匹配的积分流水" : "还没有积分流水"}
                    description={
                      filtersActive
                        ? "当前筛选没有命中；清除筛选可看到全部流水。"
                        : "用户在 chat 发起转账、支付或充值后，会在此展示积分变动。"
                    }
                    action={
                      filtersActive ? (
                        <Button variant="outline" onClick={clearFilters}>
                          清除筛选
                        </Button>
                      ) : undefined
                    }
                  />
                </TableStateRow>
              ) : (
                items.map((transaction: PointsTransaction) => {
                  const reasonMeta = toneFor("points-transaction", transaction.reason);
                  return (
                    <TableRow key={transaction.id}>
                      <TableCell className="text-xs text-muted-foreground">
                        {formatDateTime(transaction.createdAt)}
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-0.5">
                          <span className="font-medium">{transaction.accountUsername}</span>
                          <span className="text-xs text-muted-foreground">
                            {transaction.accountDisplayName}
                          </span>
                        </div>
                      </TableCell>
                      <TableCell className="text-xs">
                        {transaction.counterpartyUsername || (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatSignedPoints(transaction.deltaCents)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatPoints(transaction.balanceAfterCents)}
                      </TableCell>
                      <TableCell>
                        <StatusBadge
                          tone={reasonMeta.tone}
                          label={reasonMeta.label}
                          description={reasonMeta.description}
                        />
                      </TableCell>
                      <TableCell>
                        {transaction.refId ? (
                          <span className="font-mono text-xs">{transaction.refId}</span>
                        ) : (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </TableCell>
                      <TableCell
                        className="max-w-56 truncate"
                        title={transaction.memo || undefined}
                      >
                        {transaction.memo || "—"}
                      </TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      {!query.isError ? (
        <PaginationFooter
          page={page}
          pageSize={pageSize}
          total={total}
          hrefFor={hrefFor}
          onPageChange={setPage}
          onPageSizeChange={setPageSize}
        />
      ) : null}
    </div>
  );
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

export function PointsManagePage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const tab: "accounts" | "transactions" =
    searchParams.get("tab") === "transactions" ? "transactions" : "accounts";
  /* 页签切换写入 URL（默认 accounts 省略 tab）并回到第 1 页，保证页脚真实链接直开落到同一页签/同一页。 */
  const setTab = (next: "accounts" | "transactions") => {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        if (next === "transactions") params.set("tab", "transactions");
        else params.delete("tab");
        params.delete("page");
        params.delete("pageSize");
        return params;
      },
      { replace: true },
    );
  };
  // 统计卡窗口与图表窗口同一边界（UTC 日）：同一个挂载时刻 now 同时派生
  // from（UTC 日零点 - 6 天）与 to（挂载时刻，不含边界），既拿基础汇总也拿 series/rangeSummary。
  const statsWindow = useMemo(() => {
    const now = new Date();
    const end = utcDayStartMs(now);
    return {
      from: new Date(end - (POINTS_STATS_DAYS - 1) * POINTS_STATS_DAY_MS).toISOString(),
      to: now.toISOString(),
      end: now,
    };
  }, []);
  const stats = usePointsStats({
    bucket: "day",
    from: statsWindow.from,
    to: statsWindow.to,
  });
  const statsSeries = stats.data?.series;
  const statsPoints = useMemo(
    () =>
      buildStatWindow(
        statsSeries,
        POINTS_STATS_DAYS,
        statsWindow.end,
        POINTS_STATS_ZERO,
        (bucket) => ({
          total: bucket.count,
          count: bucket.count,
          inflowCents: bucket.inflowCents,
          outflowCents: bucket.outflowCents,
        }),
      ),
    [statsSeries, statsWindow.end],
  );
  const forbidden = isForbiddenError(stats.error);
  const statsError = stats.isError ? errorInfo(stats.error) : null;

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="points">
        <PageHeader title={PAGE_TITLE} />
        <PointsPermissionDenied />
      </div>
    );
  }

  return (
    <div className="flex flex-col gap-4" data-app="points">
      <PageHeader title={PAGE_TITLE} />
      {statsError ? (
        <div role="status" className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
          积分统计暂时无法加载（{statsError.message}）；账户积分与流水仍可使用。
          <Button variant="outline" size="xs" onClick={() => void stats.refetch()}>
            重试
          </Button>
        </div>
      ) : stats.data ? (
        <>
          <StatsCards stats={stats.data} />
          {stats.data.rangeSummary && statsPoints ? (
            <div className="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]">
              <ChartStatCard
                label="近 7 天积分流水"
                value={stats.data.rangeSummary.count}
                sub={
                  <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                    <span>转入 {formatPoints(stats.data.rangeSummary.inflowCents)}</span>
                    <span>转出 {formatPoints(stats.data.rangeSummary.outflowCents)}</span>
                  </span>
                }
                points={statsPoints}
                spec={POINTS_STATS_SPEC}
                detailSummary={
                  <span>
                    共 {stats.data.rangeSummary.count} 笔 · 转入{" "}
                    {formatPoints(stats.data.rangeSummary.inflowCents)} · 转出{" "}
                    {formatPoints(stats.data.rangeSummary.outflowCents)}
                  </span>
                }
                emptyHint="窗口内没有积分流水"
              />
            </div>
          ) : null}
        </>
      ) : (
        <StatsSkeleton />
      )}
      <Tabs
        value={tab}
        onValueChange={(value) =>
          setTab(value === "transactions" ? "transactions" : "accounts")
        }
      >
        <TabsList variant="line" aria-label="积分管理视图" className="max-w-full">
          <TabsTrigger value="accounts">账户积分</TabsTrigger>
          <TabsTrigger value="transactions">积分流水</TabsTrigger>
        </TabsList>
        <TabsContent value="accounts" className="mt-1">
          <AccountsPanel />
        </TabsContent>
        <TabsContent value="transactions" className="mt-1">
          <TransactionsPanel />
        </TabsContent>
      </Tabs>
    </div>
  );
}
