// FDE2E Hive web —— 交易总览 `/pay`（feat-hive-pay W4/W6）
//
// 目的：一屏看清交易模块运行状态（系统健康 + 应用/渠道/待支付/待处理通知计数）
// 与最近订单，缺资源时直接给创建入口。数据只用既有端点：
// `/api/pay/system/status`、`/api/pay/apps`、`/api/pay/channels`、
// `/api/pay/orders?status=UNPAID&limit=50`、`/api/pay/notifications?status=...`。
// 五态：加载骨架 / 空态引导 / 错误可重试 / 权限不足 / 成功。
import type * as React from "react";
import { useMemo } from "react";
import { Link } from "react-router";
import {
  ActivityIcon,
  BellRingIcon,
  ChevronRightIcon,
  CreditCardIcon,
  RefreshCcwIcon,
  WalletIcon,
} from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import {
  ChartStatCard,
  buildStatWindow,
  utcDayStartMs,
  type StatSeriesSpec,
} from "@/components/blocks/stat-card-chart";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useCapabilities } from "@/lib/capability-gate";
import {
  usePayApps,
  usePayChannels,
  usePayNotifications,
  usePayOrderStats,
  usePayOrders,
  usePaySystemStatus,
} from "@/routes/pay/pay-hooks";
import { AmountTriple, PAY_TOUCH_BUTTON, PayCardsSkeleton, PayForbidden, PayPanelError, PayStatusBadge, isPayForbidden } from "@/routes/pay/pay-shared";
import {
  PAY_DELIVERY_STATUS,
  PAY_PAYMENT_STATUS,
  safeMetaText,
} from "@/routes/pay/pay-format";

type MetricValue = number | string | null;

const ORDER_STATS_DAYS = 7;
const DAY_MS = 24 * 60 * 60 * 1000;

/** 近 7 天订单统计卡：已确认 success / 待支付 brand / 争议 danger 堆叠；按天表 新增/已确认/待支付/争议。 */
const ORDER_STATS_SPEC: StatSeriesSpec = {
  series: [
    { key: "confirmed", label: "已确认", color: "var(--color-success)" },
    { key: "unpaid", label: "待支付", color: "var(--color-brand-600)" },
    { key: "disputed", label: "争议", color: "var(--color-danger)" },
  ],
  columns: [
    { key: "created", label: "新增" },
    { key: "confirmed", label: "已确认" },
    { key: "unpaid", label: "待支付" },
    { key: "disputed", label: "争议" },
  ],
};

const ORDER_STATS_ZERO = { total: 0, created: 0, confirmed: 0, unpaid: 0, disputed: 0 };

/** 普通事实链接行（快照计数不做大字统计卡）：标签 + 数值 + hint + chevron，整行跳转列表。 */
function FactLinkRow({
  title,
  icon,
  value,
  hint,
  loading,
  to,
}: {
  title: string;
  icon: React.ReactNode;
  value: MetricValue;
  hint: React.ReactNode;
  loading: boolean;
  to: string;
}) {
  return (
    <Link
      to={to}
      className="group flex min-w-0 items-center gap-3 px-4 py-3 transition-colors outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring"
    >
      <span className="shrink-0 text-muted-foreground">{icon}</span>
      <span className="flex min-w-0 flex-1 flex-col gap-0.5">
        <span className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5">
          <span className="text-xs text-muted-foreground">{title}</span>
          {loading ? (
            <Skeleton className="h-4 w-10" />
          ) : value === null ? (
            <span className="text-sm text-muted-foreground">暂时无法加载</span>
          ) : (
            <span className="text-sm font-medium tabular-nums">{value}</span>
          )}
        </span>
        <span className="text-xs text-muted-foreground">{hint}</span>
      </span>
      <ChevronRightIcon
        className="size-4 shrink-0 text-muted-foreground transition-transform group-hover:translate-x-0.5"
        aria-hidden="true"
      />
    </Link>
  );
}

function OrderStatsCardSkeleton() {
  return (
    <Card size="sm" className="p-0" aria-hidden="true">
      <CardContent className="flex flex-col gap-3 p-4">
        <span className="text-sm text-muted-foreground">加载中…</span>
        <Skeleton className="h-6 w-24" />
        <Skeleton className="h-10 w-full" />
      </CardContent>
    </Card>
  );
}

export function OverviewPage() {
  const { can } = useCapabilities();
  const isAdmin = can("pay:admin");
  const canOperate = can("pay:operate");

  const statusQuery = usePaySystemStatus();
  const appsQuery = usePayApps();
  const channelsQuery = usePayChannels();
  const unpaidQuery = usePayOrders({ status: "UNPAID", limit: 50 });
  const deadQuery = usePayNotifications({ status: "dead", limit: 50 });
  const recentQuery = usePayOrders({ limit: 5 });
  // 统计卡窗口与图表窗口同一边界（UTC 日）：同一个挂载时刻 now 同时派生
  // from（UTC 日零点 - 6 天）与 to（挂载时刻，不含边界），避免跨 UTC 午夜后
  // refetch 时请求窗口与图表窗口脱节导致汇总合计 ≠ 柱子合计。
  const statsWindow = useMemo(() => {
    const now = new Date();
    const end = utcDayStartMs(now);
    return {
      from: new Date(end - (ORDER_STATS_DAYS - 1) * DAY_MS).toISOString(),
      to: now.toISOString(),
      end: now,
    };
  }, []);
  const orderStatsQuery = usePayOrderStats({
    bucket: "day",
    from: statsWindow.from,
    to: statsWindow.to,
  });
  const orderStatsPoints = useMemo(
    () =>
      buildStatWindow(
        orderStatsQuery.data?.series,
        ORDER_STATS_DAYS,
        statsWindow.end,
        ORDER_STATS_ZERO,
        (bucket) => ({
          total: bucket.created,
          created: bucket.created,
          confirmed: bucket.confirmed,
          unpaid: bucket.unpaid,
          disputed: bucket.disputed,
        }),
      ),
    [orderStatsQuery.data?.series, statsWindow.end],
  );

  const loading = statusQuery.isPending || appsQuery.isPending || channelsQuery.isPending;
  const forbidden = isPayForbidden(statusQuery.error) || isPayForbidden(appsQuery.error);

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="overview">
        <PageHeader eyebrow="业务 · 交易" title="交易" description="交易应用、渠道、订单、对账与通知投递的运行总览。" />
        <PayForbidden />
      </div>
    );
  }

  const summary = statusQuery.data?.summary ?? {};
  const apps = appsQuery.data?.items ?? [];
  const channels = channelsQuery.data?.items ?? [];
  const unpaid = unpaidQuery.data?.items ?? [];
  const dead = deadQuery.data?.items ?? [];
  const recentOrders = recentQuery.data?.items ?? [];
  const statusOk = statusQuery.data?.status === "ok" && statusQuery.data?.db === "ok";
  const noResources = !loading && apps.length === 0 && channels.length === 0 && !appsQuery.isError && !channelsQuery.isError;

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="overview">
      <PageHeader
        eyebrow="业务 · 交易"
        title="交易"
        description="交易应用、渠道、订单、对账与通知投递的运行总览。"
        actions={
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => {
            void statusQuery.refetch();
            void appsQuery.refetch();
            void channelsQuery.refetch();
            void unpaidQuery.refetch();
            void deadQuery.refetch();
            void recentQuery.refetch();
            void orderStatsQuery.refetch();
          }}>
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
        }
      />

      {statusQuery.isError ? (
        <PayPanelError
          title="交易系统状态暂时无法加载"
          error={statusQuery.error}
          onRetry={() => void statusQuery.refetch()}
        />
      ) : (
        <Card size="sm">
          <CardContent className="flex flex-wrap items-center gap-2 text-sm">
            {statusQuery.isPending ? (
              <Skeleton className="h-5 w-40" />
            ) : (
              <>
                <StatusBadge
                  tone={statusOk ? "success" : "danger"}
                  label={statusOk ? "系统正常" : "系统降级"}
                  description={statusOk ? "控制面与数据库均正常。" : `数据库状态：${safeMetaText(statusQuery.data?.db)}`}
                />
                <span className="text-muted-foreground">
                  服务器时间 {formatDateTime(statusQuery.data?.time)}（{formatRelative(statusQuery.data?.time)}）
                </span>
                <span className="text-xs text-muted-foreground">
                  数据库：{statusQuery.data?.db === "ok" ? "正常" : safeMetaText(statusQuery.data?.db)}
                </span>
              </>
            )}
          </CardContent>
        </Card>
      )}

      {noResources ? (
        <EmptyState
          icon={<WalletIcon />}
          title="还没有交易应用和渠道"
          description="先创建一个交易渠道（支付宝个人收款码配置），再创建交易应用并绑定渠道；买家付款后由查账任务自动匹配订单。"
          action={
            canOperate ? (
              <Button className={PAY_TOUCH_BUTTON} render={<Link to="/pay/channels" />} nativeButton={false}>
                <CreditCardIcon data-icon="inline-start" />
                创建交易渠道
              </Button>
            ) : (
              <Button className={PAY_TOUCH_BUTTON} render={<Link to="/pay/orders" />} nativeButton={false}>
                查看交易订单
              </Button>
            )
          }
          secondaryAction={
            canOperate ? (
              <Button variant="outline" className={PAY_TOUCH_BUTTON} render={<Link to="/pay/apps" />} nativeButton={false}>
                创建交易应用
              </Button>
            ) : undefined
          }
        />
      ) : (
        <>
          <section aria-label="交易指标" className="flex flex-col gap-3">
            <div className="flex flex-col divide-y divide-border overflow-hidden rounded-xl border border-border bg-card">
              <FactLinkRow
                title="交易应用"
                to="/pay/apps"
                icon={<WalletIcon className="size-4" />}
                value={appsQuery.isPending ? null : appsQuery.isError ? null : (summary.apps as number | undefined) ?? apps.length}
                hint={
                  typeof summary.assignedApps === "number" && (summary.assignedApps as number) > 0
                    ? `含被分配的 ${summary.assignedApps} 个应用`
                    : isAdmin
                      ? "全部应用"
                      : "当前可见的应用"
                }
                loading={loading}
              />
              <FactLinkRow
                title="交易渠道"
                to="/pay/channels"
                icon={<CreditCardIcon className="size-4" />}
                value={channelsQuery.isPending ? null : channelsQuery.isError ? null : (summary.channels as number | undefined) ?? channels.length}
                hint="支付宝个人收款码渠道"
                loading={loading}
              />
              <FactLinkRow
                title="待支付订单"
                to="/pay/orders?status=UNPAID"
                icon={<ActivityIcon className="size-4" />}
                value={unpaidQuery.isPending ? null : unpaidQuery.isError ? null : unpaid.length}
                hint="最近 50 笔内状态为待支付的订单"
                loading={unpaidQuery.isPending}
              />
              <FactLinkRow
                title="终止的通知投递"
                to="/pay/notifications?status=dead"
                icon={<BellRingIcon className="size-4" />}
                value={deadQuery.isPending ? null : deadQuery.isError ? null : dead.length}
                hint="重试耗尽或接收端拒绝；需人工补发"
                loading={deadQuery.isPending}
              />
            </div>

            {orderStatsQuery.isPending ? (
              <OrderStatsCardSkeleton />
            ) : orderStatsQuery.isError ? (
              <div role="status" className="text-xs text-muted-foreground">
                近 7 天订单暂时无法加载
              </div>
            ) : orderStatsPoints ? (
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]">
                <ChartStatCard
                  label="近 7 天订单"
                  value={orderStatsQuery.data.summary.created}
                  sub={
                    <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                      <span>已确认 {orderStatsQuery.data.summary.confirmed}</span>
                      <span>待支付 {orderStatsQuery.data.summary.unpaid}</span>
                      <span>争议 {orderStatsQuery.data.summary.disputed}</span>
                    </span>
                  }
                  points={orderStatsPoints}
                  spec={ORDER_STATS_SPEC}
                  detailSummary={
                    <span>
                      共 {orderStatsQuery.data.summary.created} 笔 · 已确认{" "}
                      {orderStatsQuery.data.summary.confirmed} · 待支付{" "}
                      {orderStatsQuery.data.summary.unpaid} · 争议{" "}
                      {orderStatsQuery.data.summary.disputed}
                    </span>
                  }
                  emptyHint="窗口内没有订单"
                />
              </div>
            ) : null}
          </section>

          <div className="grid gap-4 lg:grid-cols-2">
            <Card>
              <CardHeader>
                <CardTitle>最近订单</CardTitle>
                <CardDescription>最近 5 笔订单。</CardDescription>
                <CardAction>
                  <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to="/pay/orders" />} nativeButton={false}>
                    全部订单
                  </Button>
                </CardAction>
              </CardHeader>
              <CardContent>
                {recentQuery.isPending ? (
                  <PayCardsSkeleton label="最近订单加载中" count={3} />
                ) : recentQuery.isError ? (
                  <PayPanelError
                    title="最近订单暂时无法加载"
                    error={recentQuery.error}
                    onRetry={() => void recentQuery.refetch()}
                  />
                ) : recentOrders.length === 0 ? (
                  <p className="text-sm text-muted-foreground">
                    还没有订单。应用对接下单后，订单会出现在这里。
                  </p>
                ) : (
                  <ul className="flex flex-col gap-3">
                    {recentOrders.map((order) => (
                      <li key={order.id} className="flex flex-col gap-1 border-b border-border pb-3 last:border-0 last:pb-0">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <Link
                            to={`/pay/orders/${order.id}`}
                            className={`font-mono text-sm font-medium break-all hover:underline ${PAY_TOUCH_BUTTON}`}
                          >
                            {order.merchantOrderNo}
                          </Link>
                          <PayStatusBadge meta={PAY_PAYMENT_STATUS[order.paymentStatus] ?? { tone: "neutral", label: order.paymentStatus }} raw={order.paymentStatus} />
                        </div>
                        <AmountTriple
                          compact
                          requestedCents={order.requestedCents}
                          payableCents={order.payableCents}
                          receivedCents={order.receivedCents}
                          basis={order.basis}
                        />
                        <span className="text-xs text-muted-foreground">
                          {order.productName || "未命名商品"} · 创建于 {formatDateTime(order.createdAt)}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </CardContent>
            </Card>

            <Card>
              <CardHeader>
                <CardTitle>待处理通知</CardTitle>
                <CardDescription>终止的投递需要人工重试或补发。</CardDescription>
                <CardAction>
                  <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to="/pay/notifications" />} nativeButton={false}>
                    全部通知
                  </Button>
                </CardAction>
              </CardHeader>
              <CardContent>
                {deadQuery.isPending ? (
                  <PayCardsSkeleton label="通知加载中" count={3} />
                ) : deadQuery.isError ? (
                  <PayPanelError
                    title="通知投递暂时无法加载"
                    error={deadQuery.error}
                    onRetry={() => void deadQuery.refetch()}
                  />
                ) : dead.length === 0 ? (
                  <p className="text-sm text-muted-foreground">没有需要处理的通知投递。</p>
                ) : (
                  <ul className="flex flex-col gap-3">
                    {dead.map((delivery) => (
                      <li key={delivery.id} className="flex flex-col gap-1 border-b border-border pb-3 last:border-0 last:pb-0">
                        <div className="flex flex-wrap items-center justify-between gap-2">
                          <Link to={`/pay/orders/${delivery.orderId}`} className={`font-mono text-sm font-medium break-all hover:underline ${PAY_TOUCH_BUTTON}`}>
                            投递 #{delivery.deliveryNo} · 订单 {delivery.orderId.slice(0, 8)}…
                          </Link>
                          <PayStatusBadge meta={PAY_DELIVERY_STATUS[delivery.status] ?? { tone: "neutral", label: delivery.status }} raw={delivery.status} />
                        </div>
                        <span className="text-xs text-muted-foreground">
                          已尝试 {delivery.attempt} 次 · 上次状态 {delivery.lastStatus ?? "—"}
                          {delivery.lastError ? ` · ${delivery.lastError}` : ""}
                        </span>
                      </li>
                    ))}
                  </ul>
                )}
              </CardContent>
            </Card>
          </div>
        </>
      )}

      {appsQuery.isError && !forbidden && !statusQuery.isError ? (
        <PayPanelError
          title="交易应用暂时无法加载"
          error={appsQuery.error}
          onRetry={() => void appsQuery.refetch()}
        />
      ) : null}
      {channelsQuery.isError && !forbidden ? (
        <PayPanelError
          title="交易渠道暂时无法加载"
          error={channelsQuery.error}
          onRetry={() => void channelsQuery.refetch()}
        />
      ) : null}


    </div>
  );
}
