// FDE2E Hive web —— 积分管理 /apps/points（管理员；契约 trade-points-p2p §4）
//
// 三块：统计卡（账户数/已绑定/积分总量/累计转入/累计转出/交易数）、账户积分表（搜索/分页）、
// 交易记录表（类型/状态筛选/搜索/分页）。金额字段均为整数分，按 USD 展示（文案称「积分」）。
// 五态：加载骨架 / 空态 / 错误（可重试）/ 无权限（403）/ 成功；只展示契约列出的公开摘要字段，
// 不显示私钥、交易密码或密文内容。
import type * as React from "react";
import { useState } from "react";
import {
  ArrowLeftRightIcon,
  RefreshCcwIcon,
  SearchIcon,
  ShieldAlertIcon,
  UsersIcon,
} from "lucide-react";

import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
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
  type PointsTransactionKind,
  type PointsTransactionStatus,
} from "@/lib/api";
import { errorInfo } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useDebouncedValue } from "@/lib/hooks";
import { DEFAULT_PAGE_SIZE } from "@/lib/list-params";
import { toneFor } from "@/lib/status";
import {
  usePointsAccounts,
  usePointsStats,
  usePointsTransactions,
} from "@/routes/apps/points/points-hooks";

const PAGE_TITLE = "积分管理";
const PAGE_DESC =
  "查看全站账户积分、公钥绑定状态与交易记录（转账 / 支付），核对累计转入转出与统计；金额按 USD 展示。";

type TypeFilter = "all" | PointsTransactionKind;
type StatusFilter = "all" | PointsTransactionStatus;

const TYPE_OPTIONS: Array<{ value: TypeFilter; label: string }> = [
  { value: "all", label: "全部类型" },
  { value: "transfer", label: "转账" },
  { value: "payment", label: "支付" },
];

const STATUS_OPTIONS: Array<{ value: StatusFilter; label: string }> = [
  { value: "all", label: "全部状态" },
  { value: "pending", label: "待确认" },
  { value: "completed", label: "已完成" },
  { value: "cancelled", label: "已取消" },
  { value: "expired", label: "已过期" },
];

function centsToDollars(cents: number): string {
  return (cents / 100).toFixed(2);
}

function formatCents(cents: number): string {
  return `$${centsToDollars(cents)}`;
}

function transactionKindLabel(kind: PointsTransactionKind): string {
  return kind === "payment" ? "支付" : "转账";
}

function isForbiddenError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

function PointsPermissionDenied() {
  return (
    <EmptyState
      icon={<ShieldAlertIcon />}
      title="权限不足"
      description="积分管理仅管理员可访问；当前账号没有查看积分账户与交易记录的权限，请联系管理员确认角色。"
    />
  );
}

// ---------------------------------------------------------------------------
// Stats
// ---------------------------------------------------------------------------

function StatCard({
  label,
  value,
  detail,
}: {
  label: string;
  value: string | number;
  detail?: string;
}) {
  return (
    <Card>
      <CardContent className="flex flex-col gap-1">
        <span className="text-xs text-muted-foreground">{label}</span>
        <span className="text-2xl font-semibold tabular-nums text-foreground">{value}</span>
        {detail ? <span className="text-xs text-muted-foreground">{detail}</span> : null}
      </CardContent>
    </Card>
  );
}

function StatsSkeleton() {
  return (
    <div
      role="status"
      aria-label="积分统计加载中"
      className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3"
    >
      {Array.from({ length: 6 }).map((_, index) => (
        <Card key={index}>
          <CardContent className="flex flex-col gap-2">
            <Skeleton className="h-4 w-20" />
            <Skeleton className="h-7 w-24" />
          </CardContent>
        </Card>
      ))}
    </div>
  );
}

function StatsCards({ stats }: { stats: PointsStats }) {
  const unbound = Math.max(0, stats.accountsTotal - stats.accountsBound);
  return (
    <section aria-label="积分统计" className="flex flex-col gap-3">
      <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
        <StatCard label="账户数" value={stats.accountsTotal} />
        <StatCard label="已绑定" value={stats.accountsBound} detail={`未绑定 ${unbound}`} />
        <StatCard label="积分总量" value={formatCents(stats.totalPointsCents)} detail="USD" />
        <StatCard label="累计转入" value={formatCents(stats.transferredInCents)} />
        <StatCard label="累计转出" value={formatCents(stats.transferredOutCents)} />
        <StatCard
          label="交易数"
          value={stats.transactionsTotal}
          detail={`待确认 ${stats.pendingIntents} · 已支付订单 ${stats.ordersPaid} · 已交付 ${stats.ordersDelivered}`}
        />
      </div>
    </section>
  );
}

// ---------------------------------------------------------------------------
// Accounts panel
// ---------------------------------------------------------------------------

const ACCOUNT_COLUMNS = 9;

function AccountFingerprint({ account }: { account: PointsAccount }) {
  if (!account.keyRegistered) {
    return <span className="text-muted-foreground">未设置</span>;
  }
  if (!account.keyFingerprint) {
    return <span className="text-muted-foreground">—</span>;
  }
  return <span className="font-mono text-xs">{account.keyFingerprint}</span>;
}

function AccountsPanel() {
  const [searchInput, setSearchInput] = useState("");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const search = useDebouncedValue(searchInput.trim(), 400);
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
  const hrefFor = (nextPage: number, nextPageSize: number) => {
    const params = new URLSearchParams();
    if (search) params.set("q", search);
    params.set("page", String(nextPage));
    params.set("pageSize", String(nextPageSize));
    return `/apps/points?${params.toString()}`;
  };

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
              setPage(1);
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
                  积分
                </TableHead>
                <TableHead scope="col">公钥指纹</TableHead>
                <TableHead scope="col" className="text-right">
                  累计转入
                </TableHead>
                <TableHead scope="col" className="text-right">
                  累计转出
                </TableHead>
                <TableHead scope="col" className="text-right">
                  交易数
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
                        : "用户绑定 Magpie Key 并产生交易后，会在此展示积分与累计流水。"
                    }
                    action={
                      filtersActive ? (
                        <Button
                          variant="outline"
                          onClick={() => {
                            setSearchInput("");
                            setPage(1);
                          }}
                        >
                          清除搜索
                        </Button>
                      ) : undefined
                    }
                  />
                </TableStateRow>
              ) : (
                items.map((account) => {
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
                        {formatCents(account.balanceCents)}
                      </TableCell>
                      <TableCell>
                        <AccountFingerprint account={account} />
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCents(account.transferredInCents)}
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCents(account.transferredOutCents)}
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

      <DataPagination
        page={page}
        pageSize={pageSize}
        total={total}
        hrefFor={hrefFor}
        onPageChange={setPage}
        onPageSizeChange={(size) => {
          setPageSize(size);
          setPage(1);
        }}
      />
    </div>
  );
}

// ---------------------------------------------------------------------------
// Transactions panel
// ---------------------------------------------------------------------------

const TRANSACTION_COLUMNS = 7;

function TransactionsPanel() {
  const [typeFilter, setTypeFilter] = useState<TypeFilter>("all");
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [searchInput, setSearchInput] = useState("");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const search = useDebouncedValue(searchInput.trim(), 400);
  const query = usePointsTransactions({
    type: typeFilter === "all" ? undefined : typeFilter,
    status: statusFilter === "all" ? undefined : statusFilter,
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
        title="交易记录暂时无法加载"
        message={info.message}
        hint={info.hint}
        code={info.code}
        onRetry={() => void query.refetch()}
      />
    );
  }

  const filtersActive =
    typeFilter !== "all" || statusFilter !== "all" || Boolean(search);
  const clearFilters = () => {
    setTypeFilter("all");
    setStatusFilter("all");
    setSearchInput("");
    setPage(1);
  };
  const hrefFor = (nextPage: number, nextPageSize: number) => {
    const params = new URLSearchParams();
    if (typeFilter !== "all") params.set("type", typeFilter);
    if (statusFilter !== "all") params.set("status", statusFilter);
    if (search) params.set("q", search);
    params.set("page", String(nextPage));
    params.set("pageSize", String(nextPageSize));
    return `/apps/points?${params.toString()}`;
  };

  return (
    <div className="flex flex-col gap-3">
      <Toolbar>
        <InputGroup className="max-w-xs">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            placeholder="搜索用户名、显示名或备注"
            aria-label="搜索交易记录"
            value={searchInput}
            onChange={(event) => {
              setSearchInput(event.target.value);
              setPage(1);
            }}
          />
        </InputGroup>
        <Select
          value={typeFilter}
          onValueChange={(value) => {
            setTypeFilter((value ?? "all") as TypeFilter);
            setPage(1);
          }}
          items={TYPE_OPTIONS}
        >
          <SelectTrigger size="sm" className="w-32" aria-label="按交易类型筛选">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {TYPE_OPTIONS.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Select
          value={statusFilter}
          onValueChange={(value) => {
            setStatusFilter((value ?? "all") as StatusFilter);
            setPage(1);
          }}
          items={STATUS_OPTIONS}
        >
          <SelectTrigger size="sm" className="w-32" aria-label="按交易状态筛选">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {STATUS_OPTIONS.map((option) => (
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
          <CardTitle>交易记录</CardTitle>
        </CardHeader>
        <CardContent>
          <Table className="min-w-3xl">
            <TableCaption className="sr-only">交易记录列表</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead scope="col">时间</TableHead>
                <TableHead scope="col">类型</TableHead>
                <TableHead scope="col">发起人 → 对方</TableHead>
                <TableHead scope="col" className="text-right">
                  金额
                </TableHead>
                <TableHead scope="col">状态</TableHead>
                <TableHead scope="col">备注</TableHead>
                <TableHead scope="col">订单 ref</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {query.isPending ? (
                <TableSkeletonRows rows={5} columns={TRANSACTION_COLUMNS} />
              ) : items.length === 0 ? (
                <TableStateRow columns={TRANSACTION_COLUMNS}>
                  <EmptyState
                    icon={<ArrowLeftRightIcon />}
                    title={filtersActive ? "没有匹配的交易记录" : "还没有交易记录"}
                    description={
                      filtersActive
                        ? "当前筛选没有命中；清除筛选可看到全部交易记录。"
                        : "用户在 chat 发起转账或支付后，会在此展示类型、双方、金额与状态。"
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
                  const statusMeta = toneFor("points-transaction", transaction.status);
                  return (
                    <TableRow key={transaction.id}>
                      <TableCell className="text-xs text-muted-foreground">
                        {formatDateTime(transaction.createdAt)}
                      </TableCell>
                      <TableCell>
                        <Badge variant="outline">
                          {transactionKindLabel(transaction.kind)}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-col gap-0.5">
                          <span className="font-medium">
                            {transaction.fromUsername} → {transaction.toUsername}
                          </span>
                          {(transaction.fromDisplayName || transaction.toDisplayName) &&
                          (transaction.fromDisplayName !== transaction.fromUsername ||
                            transaction.toDisplayName !== transaction.toUsername) ? (
                            <span className="text-xs text-muted-foreground">
                              {transaction.fromDisplayName} → {transaction.toDisplayName}
                            </span>
                          ) : null}
                        </div>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">
                        {formatCents(transaction.amountCents)}
                      </TableCell>
                      <TableCell>
                        <StatusBadge
                          tone={statusMeta.tone}
                          label={statusMeta.label}
                          description={statusMeta.description}
                        />
                      </TableCell>
                      <TableCell className="max-w-56 truncate" title={transaction.memo || undefined}>
                        {/^order:[0-9a-f-]{36}$/i.test(transaction.memo || "")
                          ? "—"
                          : transaction.memo || "—"}
                      </TableCell>
                      <TableCell>
                        {transaction.refOrderId ? (
                          <span className="font-mono text-xs">{transaction.refOrderId}</span>
                        ) : (
                          <span className="text-muted-foreground">—</span>
                        )}
                      </TableCell>
                    </TableRow>
                  );
                })
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>

      <DataPagination
        page={page}
        pageSize={pageSize}
        total={total}
        hrefFor={hrefFor}
        onPageChange={setPage}
        onPageSizeChange={(size) => {
          setPageSize(size);
          setPage(1);
        }}
      />
    </div>
  );
}

// ---------------------------------------------------------------------------
// Page
// ---------------------------------------------------------------------------

export function PointsManagePage() {
  const [tab, setTab] = useState<"accounts" | "transactions">("accounts");
  const stats = usePointsStats();
  const forbidden = isForbiddenError(stats.error);
  const statsError = stats.isError ? errorInfo(stats.error) : null;

  let body: React.ReactNode;
  if (forbidden) {
    body = <PointsPermissionDenied />;
  } else if (statsError) {
    body = (
      <ErrorState
        title="积分统计暂时无法加载"
        message={statsError.message}
        hint={statsError.hint}
        code={statsError.code}
        onRetry={() => void stats.refetch()}
      />
    );
  } else if (stats.data) {
    body = (
      <>
        <StatsCards stats={stats.data} />
        <Tabs
          value={tab}
          onValueChange={(value) =>
            setTab(value === "transactions" ? "transactions" : "accounts")
          }
        >
          <TabsList variant="line" aria-label="积分管理视图" className="max-w-full">
            <TabsTrigger value="accounts">账户积分</TabsTrigger>
            <TabsTrigger value="transactions">交易记录</TabsTrigger>
          </TabsList>
          <TabsContent value="accounts" className="mt-1">
            <AccountsPanel />
          </TabsContent>
          <TabsContent value="transactions" className="mt-1">
            <TransactionsPanel />
          </TabsContent>
        </Tabs>
      </>
    );
  } else {
    body = <StatsSkeleton />;
  }

  return (
    <div className="flex flex-col gap-4" data-app="points">
      <PageHeader
        title={PAGE_TITLE}
        description={PAGE_DESC}
        actions={<Badge variant="outline">仅管理员可见</Badge>}
      />
      {body}
    </div>
  );
}
