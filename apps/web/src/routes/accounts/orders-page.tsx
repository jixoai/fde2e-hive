// FDE2E Hive web —— accounts 用户端「订单」/orders（feat-account-orders W2/W3）
//
// 只列当前登录用户自己的订单（GET /api/me/orders；服务端按账号与会话绑定）。
// 设计原型：design/accounts-domains/orders/README.md + orders.html（消费级白话行卡）：
// - 桌面四列（主信息 / 状态与时间 / 金额 / 动作）、平板两列、390 单列；
// - 状态中文标签（待支付/排队中/已支付/已取消/已过期）走 lib/status 单源；
// - 金额「应付/实付 + 原价 + 幸运红包/手续费尾数」；时间（创建/到账/取消/过期/剩余倒计时）；
// - pending：「继续支付」外链 checkoutUrl（首个可支付用实心主按钮）+「取消订单」；
//   queued：仅「取消订单」+ 排队提示；credited/cancelled/expired：无动作；
// - 取消确认 AlertDialog（「再想想」/ danger「取消订单」），成功后 toast + invalidate 即时刷新；
// - 五态：加载骨架 / 空态引导 / 错误可重试 / 未登录由 RequireAuth 守卫 / 成功列表。
import { useEffect, useMemo, useState } from "react";
import { Link } from "react-router";
import { useQueries } from "@tanstack/react-query";
import {
  ClockIcon,
  CoinsIcon,
  ExternalLinkIcon,
  HomeIcon,
  LayoutGridIcon,
  ReceiptTextIcon,
} from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import type { MeOrder } from "@/lib/api";
import { safeExternalHref } from "@/lib/app-entry";
import { errorInfo, errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  MY_ORDERS_PAGE_SIZE,
  myOrdersQueryOptions,
  useCancelMyOrder,
  useMyOrders,
} from "@/lib/hooks";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";
import { formatCents } from "@/routes/pay/pay-format";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

/** 商品分类 slug → 消费级人话（chat-points 为 Chat 积分；未知分类原样展示）。 */
const CATEGORY_LABELS: Record<string, string> = {
  "chat-points": "Chat 积分",
};

function categoryLabel(category: string): string {
  const key = category.trim().toLowerCase();
  return CATEGORY_LABELS[key] ?? category;
}

/** 订单主金额：锁定应付/实付优先，其次 PAY 原价，最后商品原价。 */
function orderAmount(order: MeOrder): number {
  return order.payableCents ?? order.requestedCents ?? order.priceCents;
}

/** 订单行四列网格（桌面）/ 两列（平板）/ 单列（390）；可访问性由 article aria-label 承担。 */
const ROW_GRID =
  "grid grid-cols-1 gap-3 md:grid-cols-[minmax(0,1fr)_auto] md:gap-x-5 md:gap-y-3 xl:grid-cols-[minmax(0,1fr)_184px_176px_124px] xl:gap-5";
const CELL_MAIN = "col-start-1 row-start-1 flex min-w-0 items-center gap-3";
const CELL_META =
  "col-start-1 row-start-2 flex min-w-0 flex-col items-start gap-1 md:col-start-1 md:row-start-2 xl:col-start-2 xl:row-start-1";
const CELL_AMOUNT =
  "col-start-1 row-start-3 flex min-w-0 flex-col items-start gap-0.5 text-left tabular-nums md:col-start-2 md:row-start-1 md:items-end md:text-right xl:col-start-3 xl:row-start-1";
const CELL_ACTIONS =
  "col-start-1 row-start-4 flex min-w-0 flex-row flex-wrap items-center gap-2 md:col-start-2 md:row-start-2 md:flex-nowrap md:justify-end xl:col-start-4 xl:row-start-1 xl:flex-col xl:items-stretch";

function OrderIconTile({ size = "md" }: { size?: "md" | "sm" }) {
  return (
    <span
      aria-hidden="true"
      className={cn(
        "glass-control flex shrink-0 items-center justify-center bg-(--glass-control) text-foreground",
        size === "sm" ? "size-8 rounded-lg" : "size-10 rounded-xl",
      )}
    >
      <CoinsIcon className={size === "sm" ? "size-4" : "size-5"} aria-hidden="true" />
    </span>
  );
}

/**
 * 剩余时间（pending 倒计时）：每秒重算一次，卸载/到期/切换订单时清理定时器。
 * 目标时间已过 → 显示「剩余 00:00」，由 15s 轮询把状态刷新为已过期。
 */
function RemainingTime({ expiresAt }: { expiresAt: string }) {
  const target = useMemo(() => new Date(expiresAt).getTime(), [expiresAt]);
  const [now, setNow] = useState(() => Date.now());

  useEffect(() => {
    setNow(Date.now());
    if (!Number.isFinite(target) || target <= Date.now()) return undefined;
    const timer = window.setInterval(() => {
      const current = Date.now();
      setNow(current);
      if (current >= target) window.clearInterval(timer);
    }, 1_000);
    return () => window.clearInterval(timer);
  }, [target]);

  if (!Number.isFinite(target)) return null;
  const remainingSec = Math.max(0, Math.floor((target - now) / 1_000));
  const minutes = String(Math.floor(remainingSec / 60)).padStart(2, "0");
  const seconds = String(remainingSec % 60).padStart(2, "0");
  return (
    <span className="inline-flex items-center gap-1 text-xs tabular-nums text-warning-soft-foreground">
      <ClockIcon className="size-3" aria-hidden="true" />
      剩余 {minutes}:{seconds}
    </span>
  );
}

function OrderAmountBlock({ order }: { order: MeOrder }) {
  const amount = orderAmount(order);
  const original = order.requestedCents ?? order.priceCents;
  const tail =
    order.tailCents ?? (order.payableCents !== undefined ? order.payableCents - original : 0);
  const showBreak = order.requestedCents !== undefined && tail !== 0;
  const muted = order.status === "cancelled" || order.status === "expired";
  const label = order.status === "credited" ? "实付" : "应付";

  return (
    <>
      <span className="flex items-baseline gap-1.5">
        <span className="text-xs text-muted-foreground">{label}</span>
        <span
          className={cn(
            "text-base font-semibold tabular-nums whitespace-nowrap",
            muted && "font-medium text-muted-foreground",
          )}
        >
          {formatCents(amount)}
        </span>
      </span>
      {showBreak ? (
        <span className="flex flex-wrap items-center gap-x-2 gap-y-0.5 text-xs md:justify-end">
          <span
            className={cn(
              "whitespace-nowrap text-muted-foreground",
              tail < 0 && "line-through",
            )}
          >
            原价 {formatCents(order.requestedCents)}
          </span>
          <span
            className={cn(
              "whitespace-nowrap",
              tail < 0 ? "text-success-soft-foreground" : "text-warning-soft-foreground",
            )}
          >
            {tail < 0 ? "幸运红包" : "手续费"} {tail < 0 ? "−" : "+"}
            {formatCents(Math.abs(tail))}
          </span>
        </span>
      ) : null}
    </>
  );
}

function OrderRow({
  order,
  primary,
  onCancel,
}: {
  order: MeOrder;
  primary: boolean;
  onCancel: (order: MeOrder) => void;
}) {
  const meta = toneFor("order", order.status);
  const checkoutHref =
    order.status === "pending" && order.canPay && order.checkoutUrl
      ? safeExternalHref(order.checkoutUrl)
      : null;
  const canCancel =
    order.canCancel && (order.status === "pending" || order.status === "queued");
  const hasActions = Boolean(checkoutHref) || canCancel;

  return (
    <article
      aria-label={`${order.productName}，${meta.label}`}
      className={cn(ROW_GRID, "py-4 first:pt-0 last:pb-0")}
    >
      <div className={CELL_MAIN}>
        <OrderIconTile />
        <div className="flex min-w-0 flex-col gap-0.5">
          <span className="text-base leading-snug font-semibold break-words">
            {order.productName}
          </span>
          <span className="text-xs text-muted-foreground break-words">
            {categoryLabel(order.productCategory)}
          </span>
        </div>
      </div>

      <div className={CELL_META}>
        <StatusBadge tone={meta.tone} label={meta.label} description={meta.description} />
        {order.status === "pending" && order.expiresAt ? (
          <RemainingTime expiresAt={order.expiresAt} />
        ) : null}
        {order.status === "queued" ? (
          <span className="text-xs text-info-soft-foreground break-words">
            收银正忙，稍后为你分配
          </span>
        ) : null}
        <span className="text-xs tabular-nums text-muted-foreground break-words">
          创建 {formatDateTime(order.createdAt)}
        </span>
        {order.status === "credited" && order.creditedAt ? (
          <span className="text-xs tabular-nums text-muted-foreground break-words">
            到账 {formatDateTime(order.creditedAt)}
          </span>
        ) : null}
        {order.status === "cancelled" && order.cancelledAt ? (
          <span className="text-xs tabular-nums text-muted-foreground break-words">
            取消 {formatDateTime(order.cancelledAt)}
          </span>
        ) : null}
        {order.status === "expired" && order.expiresAt ? (
          <span className="text-xs tabular-nums text-muted-foreground break-words">
            过期 {formatDateTime(order.expiresAt)}
          </span>
        ) : null}
      </div>

      <div className={CELL_AMOUNT}>
        <OrderAmountBlock order={order} />
      </div>

      {hasActions ? (
        <div className={CELL_ACTIONS}>
          {checkoutHref ? (
            <a
              href={checkoutHref}
              target="_blank"
              rel="noopener noreferrer"
              aria-label={`继续支付：${order.productName}`}
              className={buttonVariants({
                variant: primary ? "default" : "outline",
                className: cn(TOUCH_BUTTON, "max-md:flex-1 xl:w-full"),
              })}
            >
              <ExternalLinkIcon data-icon="inline-start" />
              继续支付
            </a>
          ) : null}
          {canCancel ? (
            <Button
              variant="outline"
              aria-label={`取消订单：${order.productName}`}
              className={cn(TOUCH_BUTTON, "max-md:flex-1 xl:w-full")}
              onClick={() => onCancel(order)}
            >
              取消订单
            </Button>
          ) : null}
        </div>
      ) : null}
    </article>
  );
}

/** 与订单行同形的 5 行加载骨架（role=status / aria-busy）。 */
function OrdersSkeleton() {
  return (
    <section aria-label="订单列表">
      <Card data-glass="flat">
        <CardContent
          role="status"
          aria-busy="true"
          aria-label="正在加载订单"
          className="flex flex-col divide-y"
        >
          {[0, 1, 2, 3, 4].map((index) => (
            <div key={index} aria-hidden="true" className={cn(ROW_GRID, "py-4 first:pt-0 last:pb-0")}>
              <div className={CELL_MAIN}>
                <Skeleton className="size-10 shrink-0 rounded-xl" />
                <div className="flex min-w-0 flex-1 flex-col gap-2">
                  <Skeleton className="h-4 w-24 max-w-full" />
                  <Skeleton className="h-3 w-16" />
                </div>
              </div>
              <div className={CELL_META}>
                <Skeleton className="h-5 w-16 rounded-full" />
                <Skeleton className="h-3 w-24" />
                <Skeleton className="h-3 w-20" />
              </div>
              <div className={CELL_AMOUNT}>
                <Skeleton className="h-4 w-16" />
                <Skeleton className="h-3 w-20" />
              </div>
              <div className={CELL_ACTIONS}>
                <Skeleton className="h-9 w-full md:w-28 xl:w-full" />
              </div>
            </div>
          ))}
        </CardContent>
      </Card>
    </section>
  );
}

export function AccountOrdersPage() {
  const [pageCount, setPageCount] = useState(1);
  const firstQuery = useMyOrders({ limit: MY_ORDERS_PAGE_SIZE, offset: 0 });
  const extraQueries = useQueries({
    queries: Array.from({ length: pageCount - 1 }, (_, index) =>
      myOrdersQueryOptions({
        limit: MY_ORDERS_PAGE_SIZE,
        offset: (index + 1) * MY_ORDERS_PAGE_SIZE,
      }),
    ),
  });

  const [cancelTarget, setCancelTarget] = useState<MeOrder | null>(null);
  const [cancelOpen, setCancelOpen] = useState(false);
  const [cancelError, setCancelError] = useState<string | null>(null);
  const cancelMutation = useCancelMyOrder();

  /* 已加载页扁平合并（按 id 去重，保留服务端倒序）；不丢已加载项。 */
  const lists = [
    ...(firstQuery.data ? [firstQuery.data] : []),
    ...extraQueries.map((query) => query.data).filter((data) => data !== undefined),
  ];
  const seen = new Set<string>();
  const items: MeOrder[] = [];
  for (const list of lists) {
    for (const order of list.items) {
      if (seen.has(order.id)) continue;
      seen.add(order.id);
      items.push(order);
    }
  }
  const total = firstQuery.data?.total ?? 0;
  const isLoadingMore = extraQueries.some((query) => query.isPending);
  const showLoadMore = items.length > 0 && items.length < total && !isLoadingMore;

  /* 每视图最多 1 个实心主按钮：第一张可支付的待支付订单用 primary，其余 outline。 */
  const firstPayableId = items.find(
    (order) =>
      order.status === "pending" &&
      order.canPay &&
      Boolean(order.checkoutUrl) &&
      safeExternalHref(order.checkoutUrl ?? "") !== null,
  )?.id;

  const openCancel = (order: MeOrder) => {
    setCancelTarget(order);
    setCancelError(null);
    setCancelOpen(true);
  };

  const closeCancel = (nextOpen: boolean) => {
    if (!nextOpen && cancelMutation.isPending) return;
    setCancelOpen(nextOpen);
    if (!nextOpen) setCancelError(null);
  };

  const confirmCancel = () => {
    const target = cancelTarget;
    if (!target) return;
    setCancelError(null);
    cancelMutation.mutate(
      { id: target.id, amountCents: orderAmount(target) },
      {
        onSuccess: () => {
          setCancelOpen(false);
        },
        onError: (error) => {
          setCancelError(errorMessage(error));
        },
      },
    );
  };

  const loadMore = () => {
    const failed = extraQueries.find((query) => query.isError);
    if (failed) {
      void failed.refetch();
      return;
    }
    setPageCount((count) => count + 1);
  };

  const initialLoading = firstQuery.isPending && items.length === 0;
  const initialError = firstQuery.isError && items.length === 0;
  const isEmpty = !initialLoading && !initialError && items.length === 0;

  const errorDetails = firstQuery.isError ? errorInfo(firstQuery.error) : null;
  const targetAmount = cancelTarget ? orderAmount(cancelTarget) : 0;

  return (
    <div className="flex flex-col gap-4" data-app="accounts" data-screen="orders">
      <PageHeader title="订单" />

      {initialLoading ? (
        <OrdersSkeleton />
      ) : initialError ? (
        <ErrorState
          title="订单加载失败"
          message={errorDetails?.message ?? "服务暂时不可用"}
          hint="你的订单没有被修改。"
          code={errorDetails?.code}
          onRetry={() => void firstQuery.refetch()}
        />
      ) : isEmpty ? (
        <EmptyState
          icon={<ReceiptTextIcon />}
          title="还没有订单"
          description="在 Chat 充值积分后，订单会出现在这里。"
          action={
            <Button className={TOUCH_BUTTON} render={<Link to="/apps" />} nativeButton={false}>
              <LayoutGridIcon data-icon="inline-start" />
              去看看我的应用
            </Button>
          }
          secondaryAction={
            <Button
              variant="outline"
              className={TOUCH_BUTTON}
              render={<Link to="/" />}
              nativeButton={false}
            >
              <HomeIcon data-icon="inline-start" />
              返回首页
            </Button>
          }
        />
      ) : (
        <>
          <section aria-label="订单列表">
            <Card data-glass="flat">
              <CardContent className="flex flex-col divide-y">
                {items.map((order) => (
                  <OrderRow
                    key={order.id}
                    order={order}
                    primary={order.id === firstPayableId}
                    onCancel={openCancel}
                  />
                ))}
              </CardContent>
            </Card>
          </section>
          {showLoadMore ? (
            <div className="flex justify-center">
              <Button
                variant="outline"
                className={cn(TOUCH_BUTTON, "max-md:w-full")}
                onClick={loadMore}
              >
                加载更多
              </Button>
            </div>
          ) : null}
        </>
      )}

      <AlertDialog open={cancelOpen} onOpenChange={closeCancel}>
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>取消订单？</AlertDialogTitle>
          </AlertDialogHeader>
          {cancelTarget ? (
            <div className="flex items-center gap-3 rounded-lg bg-muted/50 p-3">
              <OrderIconTile size="sm" />
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="text-sm font-semibold break-words">
                  {cancelTarget.productName}
                </span>
                <span className="text-xs text-muted-foreground">
                  {categoryLabel(cancelTarget.productCategory)}
                </span>
              </div>
              <span className="text-sm font-semibold tabular-nums whitespace-nowrap">
                应付 {formatCents(targetAmount)}
              </span>
            </div>
          ) : null}
          <AlertDialogDescription>
            取消后，锁定的 {formatCents(targetAmount)} 会立即释放，收银台链接同时失效。
          </AlertDialogDescription>
          {cancelError ? (
            <Alert variant="destructive">
              <AlertDescription>{cancelError}</AlertDescription>
            </Alert>
          ) : null}
          <AlertDialogFooter>
            <AlertDialogCancel
              className={TOUCH_BUTTON}
              disabled={cancelMutation.isPending}
            >
              再想想
            </AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              className={TOUCH_BUTTON}
              disabled={cancelMutation.isPending || !cancelTarget}
              onClick={confirmCancel}
            >
              {cancelMutation.isPending ? <Spinner data-icon="inline-start" /> : null}
              取消订单
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
