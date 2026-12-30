// FDE2E Hive web —— 交易总览 `/pay`（feat-hive-pay W4/W6）
//
// 目的：一屏看清交易模块运行状态（系统健康 + 应用/渠道/待支付/待处理通知计数）
// 与最近订单，缺资源时直接给创建入口。数据只用既有端点：
// `/api/pay/system/status`、`/api/pay/apps`、`/api/pay/channels`、
// `/api/pay/orders?status=UNPAID&limit=50`、`/api/pay/notifications?status=...`。
// 五态：加载骨架 / 空态引导 / 错误可重试 / 权限不足 / 成功。
import type * as React from "react";
import { Link } from "react-router";
import {
  ActivityIcon,
  BellRingIcon,
  CreditCardIcon,
  RefreshCcwIcon,
  WalletIcon,
} from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useCapabilities } from "@/lib/capability-gate";
import {
  usePayApps,
  usePayChannels,
  usePayNotifications,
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

function MetricCard({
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
  /** 目标列表页；提供时整卡为链接（键盘焦点环 + hover 反馈）。 */
  to: string;
}) {
  const card = (
    <Card size="sm" className="h-full transition-colors group-hover/card:bg-muted/40">
      <CardHeader>
        <CardDescription>{title}</CardDescription>
        <CardAction>{icon}</CardAction>
      </CardHeader>
      <CardContent className="flex flex-col gap-1">
        {loading ? (
          <Skeleton className="h-8 w-16" />
        ) : value === null ? (
          <span className="text-sm text-muted-foreground">暂时无法加载</span>
        ) : (
          <span className="text-2xl font-semibold tabular-nums">{value}</span>
        )}
        <span className="text-xs text-muted-foreground">{hint}</span>
      </CardContent>
    </Card>
  );
  return (
    <Link
      to={to}
      className="group/card block min-w-0 rounded-xl outline-none focus-visible:ring-3 focus-visible:ring-ring/50"
    >
      {card}
    </Link>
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
          <section aria-label="交易指标" className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
            <MetricCard
              title="交易应用"
              to="/pay/apps"
              icon={<WalletIcon className="text-muted-foreground" />}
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
            <MetricCard
              title="交易渠道"
              to="/pay/channels"
              icon={<CreditCardIcon className="text-muted-foreground" />}
              value={channelsQuery.isPending ? null : channelsQuery.isError ? null : (summary.channels as number | undefined) ?? channels.length}
              hint="支付宝个人收款码渠道"
              loading={loading}
            />
            <MetricCard
              title="待支付订单"
              to="/pay/orders?status=UNPAID"
              icon={<ActivityIcon className="text-muted-foreground" />}
              value={unpaidQuery.isPending ? null : unpaidQuery.isError ? null : unpaid.length}
              hint="最近 50 笔内状态为待支付的订单"
              loading={unpaidQuery.isPending}
            />
            <MetricCard
              title="终止的通知投递"
              to="/pay/notifications?status=dead"
              icon={<BellRingIcon className="text-muted-foreground" />}
              value={deadQuery.isPending ? null : deadQuery.isError ? null : dead.length}
              hint="重试耗尽或接收端拒绝；需人工补发"
              loading={deadQuery.isPending}
            />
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
