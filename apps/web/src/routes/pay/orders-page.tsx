// FDE2E Hive web —— 交易订单列表 `/pay/orders`（feat-hive-pay W5）
//
// 筛选：应用（appId）、支付状态（paymentStatus）、结算状态（checkoutStatus）、渠道（channelId）
// 全部回写 URL（可分享/可回退）；后端 `/api/pay/orders` 只支持 appId/channelId/status/
// checkoutStatus/limit/offset（不支持关键字/日期，故不造前端假筛选）。
// 金额三栏（实收/应付/原价）+ 来源标注；状态徽章；CSV 导出（透传当前筛选）；
// 桌面 Table / 移动卡片；五态齐备（加载/空/错/权限不足/成功）。
import { useMemo } from "react";
import { Link, useSearchParams } from "react-router";
import { DownloadIcon, ReceiptTextIcon, RefreshCcwIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button, buttonVariants } from "@/components/ui/button";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import { formatDateTime } from "@/lib/format";
import type { PayCheckoutStatus, PayPaymentStatus } from "@/lib/pay-api";
import { payOrdersExportUrl } from "@/lib/pay-api";
import { usePayApps, usePayChannels, usePayOrders } from "@/routes/pay/pay-hooks";
import {
  AmountTriple,
  PAY_TABLE_SECONDARY,
  PAY_TABLE_TERTIARY,
  PAY_TABLE_TH,
  PAY_TABLE_WRAP,
  PAY_TOUCH_BUTTON,
  PAY_TOUCH_LINK,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import {
  PAY_CHECKOUT_STATUS,
  PAY_CHECKOUT_STATUS_VALUES,
  PAY_PAYMENT_STATUS,
  PAY_PAYMENT_STATUS_VALUES,
} from "@/routes/pay/pay-format";

const PAGE_SIZE = 20;
const ALL = "__all__";

function parsePositiveInt(raw: string | null): number {
  const value = Number(raw);
  return Number.isInteger(value) && value > 0 ? value : 1;
}

function parsePaymentStatus(raw: string | null): PayPaymentStatus | "" {
  return raw && (PAY_PAYMENT_STATUS_VALUES as readonly string[]).includes(raw)
    ? (raw as PayPaymentStatus)
    : "";
}

function parseCheckoutStatus(raw: string | null): PayCheckoutStatus | "" {
  return raw && (PAY_CHECKOUT_STATUS_VALUES as readonly string[]).includes(raw)
    ? (raw as PayCheckoutStatus)
    : "";
}

export function OrdersPage() {
  const isMobile = useIsMobile(1024);
  const [params, setParams] = useSearchParams();
  const page = parsePositiveInt(params.get("page"));
  const appId = params.get("appId") ?? "";
  const channelId = params.get("channelId") ?? "";
  const status = parsePaymentStatus(params.get("status"));
  const checkoutStatus = parseCheckoutStatus(params.get("checkoutStatus"));

  const appsQuery = usePayApps();
  const channelsQuery = usePayChannels();
  const ordersQuery = usePayOrders({
    appId: appId || undefined,
    channelId: channelId || undefined,
    status: status || undefined,
    checkoutStatus: checkoutStatus || undefined,
    limit: PAGE_SIZE,
    offset: (page - 1) * PAGE_SIZE,
  });

  const apps = useMemo(() => appsQuery.data?.items ?? [], [appsQuery.data]);
  const channels = useMemo(() => channelsQuery.data?.items ?? [], [channelsQuery.data]);
  const appName = (id: string) => apps.find((app) => app.id === id)?.name ?? id;
  const items = ordersQuery.data?.items ?? [];
  const forbidden =
    isPayForbidden(ordersQuery.error) || isPayForbidden(appsQuery.error);

  const commit = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    /* 任意筛选变化回到第 1 页。 */
    if (!("page" in patch)) next.delete("page");
    setParams(next, { replace: true });
  };

  const hasFilter = Boolean(appId || channelId || status || checkoutStatus);
  const clearFilters = () => {
    const next = new URLSearchParams(params);
    next.delete("appId");
    next.delete("channelId");
    next.delete("status");
    next.delete("checkoutStatus");
    next.delete("page");
    setParams(next, { replace: true });
  };

  const hasNext = items.length >= PAGE_SIZE;
  const exportHref = payOrdersExportUrl({
    appId: appId || undefined,
    channelId: channelId || undefined,
    status: status || undefined,
    checkoutStatus: checkoutStatus || undefined,
    limit: 200,
    offset: 0,
  });

  const header = (
    <PageHeader
      eyebrow="业务 · 交易"
      title="交易订单"
      description="筛选与分页回写链接，导出 CSV 复用当前筛选。"
      actions={
        <>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => void ordersQuery.refetch()}>
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
          <a className={buttonVariants({ variant: "default", className: PAY_TOUCH_BUTTON })} href={exportHref} download>
            <DownloadIcon data-icon="inline-start" />
            导出 CSV
          </a>
        </>
      }
    />
  );

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="orders">
        <PageHeader eyebrow="业务 · 交易" title="交易订单" description="查看交易订单、金额三栏与来源标注。" />
        <PayForbidden description="查看交易订单需要「查看交易」能力，或被分配到订单所属应用。" />
      </div>
    );
  }

  const toolbar = (
    <Toolbar>
      <Select
        value={appId || ALL}
        onValueChange={(next) => commit({ appId: next === ALL ? null : next })}
        items={[
          { value: ALL, label: "全部应用" },
          ...apps.map((app) => ({ value: app.id, label: app.name })),
        ]}
      >
        <SelectTrigger aria-label="按应用筛选" className={`w-44 ${PAY_TOUCH_BUTTON}`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={ALL}>全部应用</SelectItem>
            {apps.map((app) => (
              <SelectItem key={app.id} value={app.id}>{app.name}</SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>

      <Select
        value={channelId || ALL}
        onValueChange={(next) => commit({ channelId: next === ALL ? null : next })}
        items={[
          { value: ALL, label: "全部渠道" },
          ...channels.map((channel) => ({ value: channel.id, label: channel.label })),
        ]}
      >
        <SelectTrigger aria-label="按渠道筛选" className={`w-44 ${PAY_TOUCH_BUTTON}`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={ALL}>全部渠道</SelectItem>
            {channels.map((channel) => (
              <SelectItem key={channel.id} value={channel.id}>{channel.label}</SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>

      <Select
        value={status || ALL}
        onValueChange={(next) => commit({ status: next === ALL ? null : next })}
        items={[
          { value: ALL, label: "全部支付状态" },
          ...PAY_PAYMENT_STATUS_VALUES.map((value) => ({
            value,
            label: PAY_PAYMENT_STATUS[value].label,
          })),
        ]}
      >
        <SelectTrigger aria-label="按支付状态筛选" className={`w-40 ${PAY_TOUCH_BUTTON}`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={ALL}>全部支付状态</SelectItem>
            {PAY_PAYMENT_STATUS_VALUES.map((value) => (
              <SelectItem key={value} value={value}>{PAY_PAYMENT_STATUS[value].label}</SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>

      <Select
        value={checkoutStatus || ALL}
        onValueChange={(next) => commit({ checkoutStatus: next === ALL ? null : next })}
        items={[
          { value: ALL, label: "全部结算状态" },
          ...PAY_CHECKOUT_STATUS_VALUES.map((value) => ({
            value,
            label: PAY_CHECKOUT_STATUS[value].label,
          })),
        ]}
      >
        <SelectTrigger aria-label="按结算状态筛选" className={`w-40 ${PAY_TOUCH_BUTTON}`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={ALL}>全部结算状态</SelectItem>
            {PAY_CHECKOUT_STATUS_VALUES.map((value) => (
              <SelectItem key={value} value={value}>{PAY_CHECKOUT_STATUS[value].label}</SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>

      {hasFilter ? (
        <Button variant="ghost" size="sm" className={PAY_TOUCH_BUTTON} onClick={clearFilters}>
          清除筛选
        </Button>
      ) : null}
    </Toolbar>
  );

  const emptyView = (
    <EmptyState
      icon={<ReceiptTextIcon />}
      title={hasFilter ? "没有匹配的订单" : "还没有交易订单"}
      description={
        hasFilter
          ? "调整筛选条件，或清除后查看全部订单。"
          : "应用通过网关下单后，订单会出现在这里；买家付款后由查账任务自动匹配确认。"
      }
      action={
        hasFilter ? (
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={clearFilters}>清除筛选</Button>
        ) : (
          <Button variant="outline" className={PAY_TOUCH_BUTTON} render={<Link to="/pay/apps" />} nativeButton={false}>
            查看交易应用
          </Button>
        )
      }
    />
  );

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="orders">
      <ListPageLayout
        header={header}
        toolbar={toolbar}
        isEmpty={!ordersQuery.isPending && !ordersQuery.isError && items.length === 0}
        footer={
          items.length > 0 ? (
            <div className="flex flex-wrap items-center justify-between gap-2 px-1">
              <p className="text-sm text-muted-foreground" aria-live="polite">
                第 {(page - 1) * PAGE_SIZE + 1}–{(page - 1) * PAGE_SIZE + items.length} 条（本页）
              </p>
              <div className="flex items-center gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  className={PAY_TOUCH_BUTTON}
                  disabled={page <= 1 || ordersQuery.isFetching}
                  onClick={() => {
                    const next = new URLSearchParams(params);
                    if (page <= 2) next.delete("page");
                    else next.set("page", String(page - 1));
                    setParams(next, { replace: true });
                  }}
                >
                  上一页
                </Button>
                <span className="text-sm tabular-nums text-muted-foreground">第 {page} 页</span>
                <Button
                  variant="outline"
                  size="sm"
                  className={PAY_TOUCH_BUTTON}
                  disabled={!hasNext || ordersQuery.isFetching}
                  onClick={() => {
                    const next = new URLSearchParams(params);
                    next.set("page", String(page + 1));
                    setParams(next, { replace: true });
                  }}
                >
                  下一页
                </Button>
              </div>
            </div>
          ) : undefined
        }
      >
        {ordersQuery.isPending ? (
          isMobile ? (
            <MobileCardSkeleton rows={4} />
          ) : (
            <div className={PAY_TABLE_WRAP}>
              <Table>
                <TableCaption className="sr-only">交易订单列表加载中</TableCaption>
                <TableHeader className={PAY_TABLE_TH}>
                  <TableRow>
                    <TableHead scope="col">商户单号</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_SECONDARY}>应用 / 商品</TableHead>
                    <TableHead scope="col">金额（实收 / 应付 / 原价）</TableHead>
                    <TableHead scope="col">支付状态</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_SECONDARY}>结算状态</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_TERTIARY}>创建时间</TableHead>
                    <TableHead scope="col" className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableSkeletonRows
                    rows={4}
                    columns={7}
                    columnClassName={(index) => (index === 1 || index === 4 || index === 5 ? PAY_TABLE_SECONDARY : undefined)}
                  />
                </TableBody>
              </Table>
            </div>
          )
        ) : ordersQuery.isError ? (
          <PayPanelError
            title="交易订单暂时无法加载"
            error={ordersQuery.error}
            onRetry={() => void ordersQuery.refetch()}
          />
        ) : items.length === 0 ? (
          emptyView
        ) : isMobile ? (
          <MobileCardList>
            {items.map((order) => (
              <Item key={order.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <ItemTitle className="min-w-0 max-w-full truncate font-mono">
                      <Link to={`/pay/orders/${order.id}`} className={`block min-w-0 truncate hover:underline ${PAY_TOUCH_LINK}`}>
                        {order.merchantOrderNo}
                      </Link>
                    </ItemTitle>
                    <PayStatusBadge meta={PAY_PAYMENT_STATUS[order.paymentStatus as PayPaymentStatus] ?? { tone: "neutral", label: order.paymentStatus }} raw={order.paymentStatus} />
                    <StatusBadgeSmall value={order.checkoutStatus} />
                  </div>
                  <ItemDescription>
                    {appName(order.appId)} · {order.productName || "未命名商品"}
                  </ItemDescription>
                  <AmountTriple
                    compact
                    requestedCents={order.requestedCents}
                    payableCents={order.payableCents}
                    receivedCents={order.receivedCents}
                    basis={order.basis}
                  />
                  <span className="text-xs text-muted-foreground">创建于 {formatDateTime(order.createdAt)}</span>
                </ItemContent>
                <ItemActions>
                  <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to={`/pay/orders/${order.id}`} />} nativeButton={false}>
                    详情
                  </Button>
                </ItemActions>
              </Item>
            ))}
          </MobileCardList>
        ) : (
          <div className={PAY_TABLE_WRAP}>
            <Table className="min-w-0">
              <TableCaption className="sr-only">交易订单列表</TableCaption>
              <TableHeader className={PAY_TABLE_TH}>
                <TableRow>
                  <TableHead scope="col">商户单号</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_SECONDARY}>应用 / 商品</TableHead>
                  <TableHead scope="col">金额（实收 / 应付 / 原价）</TableHead>
                  <TableHead scope="col">支付状态</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_SECONDARY}>结算状态</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_TERTIARY}>创建时间</TableHead>
                  <TableHead scope="col" className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((order) => (
                  <TableRow key={order.id} className="group">
                    <TableCell className="font-mono text-xs">
                      <Link to={`/pay/orders/${order.id}`} className="block max-w-36 truncate font-medium hover:underline" title={order.merchantOrderNo}>
                        {order.merchantOrderNo}
                      </Link>
                    </TableCell>
                    <TableCell className={PAY_TABLE_SECONDARY}>
                      <div className="flex max-w-40 flex-col gap-0.5">
                        <span className="truncate font-medium">{appName(order.appId)}</span>
                        <span className="truncate text-xs text-muted-foreground">{order.productName || "未命名商品"}</span>
                      </div>
                    </TableCell>
                    <TableCell>
                      <AmountTriple
                        compact
                        requestedCents={order.requestedCents}
                        payableCents={order.payableCents}
                        receivedCents={order.receivedCents}
                        basis={order.basis}
                      />
                    </TableCell>
                    <TableCell>
                      <PayStatusBadge meta={PAY_PAYMENT_STATUS[order.paymentStatus as PayPaymentStatus] ?? { tone: "neutral", label: order.paymentStatus }} raw={order.paymentStatus} />
                    </TableCell>
                    <TableCell className={PAY_TABLE_SECONDARY}>
                      <StatusBadgeSmall value={order.checkoutStatus} />
                    </TableCell>
                    <TableCell className={`${PAY_TABLE_TERTIARY} tabular-nums text-muted-foreground`}>
                      {formatDateTime(order.createdAt)}
                    </TableCell>
                    <TableCell className="text-right">
                      <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} render={<Link to={`/pay/orders/${order.id}`} />} nativeButton={false}>
                        详情
                      </Button>
                    </TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>
    </div>
  );
}

function StatusBadgeSmall({ value }: { value: string }) {
  const meta =
    PAY_CHECKOUT_STATUS[value as PayCheckoutStatus] ?? { tone: "neutral" as const, label: value };
  return <PayStatusBadge meta={meta} raw={value} />;
}
