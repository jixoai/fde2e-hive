// FDE2E Hive web —— 通知投递 `/pay/notifications`（feat-hive-pay W6）
//
// 结构：PageHeader → 筛选（状态 queued/leased/succeeded/dead；应用）→ 桌面 Table /
// 移动卡片 → 空态。每行：投递号 / 订单 / 目标 URL 主机 / 状态 / attempt / 下次尝试 /
// 上次 HTTP 状态 + 上次错误 → 操作：重试（POST .../retry）、补发（POST .../resend，
// 带确认对话框；已撤销事件不可补发——后端 409，前端以提示文案说明，事件撤销态从行内
// 不直接可得，故确认文案写明限制）。
// 五态：骨架 / 空 / 错 / 权限不足 / 成功。
import { useState } from "react";
import { Link, useSearchParams } from "react-router";
import { BellRingIcon, RefreshCcwIcon, SendIcon } from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button } from "@/components/ui/button";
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
import { useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import type { PayDelivery, PayDeliveryStatus } from "@/lib/pay-api";
import {
  usePayApps,
  usePayNotifications,
  useResendPayNotification,
  useRetryPayNotification,
} from "@/routes/pay/pay-hooks";
import {
  PAY_TABLE_SECONDARY,
  PAY_TABLE_TERTIARY,
  PAY_TABLE_TH,
  PAY_TABLE_WRAP,
  PAY_TOUCH_BUTTON,
  PAY_TOUCH_LINK,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  canOperateWithRole,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import { PAY_DELIVERY_STATUS, PAY_DELIVERY_STATUS_VALUES } from "@/routes/pay/pay-format";

const ALL = "__all__";

function urlHost(raw: string): string {
  try {
    return new URL(raw).host;
  } catch {
    return raw;
  }
}

function deliveryStatusMeta(status: string) {
  return (
    PAY_DELIVERY_STATUS[status as PayDeliveryStatus] ?? { tone: "neutral" as const, label: status }
  );
}

export function NotificationsPage() {
  const isMobile = useIsMobile(1024);
  const [params, setParams] = useSearchParams();
  const { can } = useCapabilities();
  const status = (params.get("status") ?? "") as PayDeliveryStatus | "";
  const appId = params.get("appId") ?? "";

  const appsQuery = usePayApps();
  const query = usePayNotifications({
    status: status || undefined,
    appId: appId || undefined,
    limit: 100,
  });
  const retry = useRetryPayNotification();
  const resend = useResendPayNotification();
  const [resendTarget, setResendTarget] = useState<PayDelivery | null>(null);

  const apps = appsQuery.data?.items ?? [];
  const appName = (id: string) => apps.find((app) => app.id === id)?.name ?? id;
  const items = query.data?.items ?? [];
  const forbidden = isPayForbidden(query.error) || isPayForbidden(appsQuery.error);

  const commit = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    setParams(next, { replace: true });
  };

  const hasFilter = Boolean(status || appId);
  const clearFilters = () => {
    const next = new URLSearchParams(params);
    next.delete("status");
    next.delete("appId");
    setParams(next, { replace: true });
  };

  const doRetry = (delivery: PayDelivery) => {
    retry.mutate(delivery.id, {
      onSuccess: (result) => {
        toast.success(`已重新排队投递（状态 ${result.delivery.status}，第 ${result.delivery.attempt} 次尝试）`);
        void query.refetch();
      },
      onError: (err) => toast.error(errorMessage(err)),
    });
  };

  const header = (
    <PageHeader
      eyebrow="业务 · 收款"
      title="通知投递"
      description="失败按退避自动重试；接收端拒绝的投递会终止，可人工重试或补发。"
      actions={
        <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => void query.refetch()}>
          <RefreshCcwIcon data-icon="inline-start" />
          刷新
        </Button>
      }
    />
  );

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="notifications">
        <PageHeader eyebrow="业务 · 收款" title="通知投递" description="回调通知的投递状态与重试/补发。" />
        <PayForbidden description="查看通知投递需要「查看收款」能力，或被分配到对应收款应用。" />
      </div>
    );
  }

  const toolbar = (
    <Toolbar>
      <Select
        value={status || ALL}
        onValueChange={(next) => commit({ status: next === ALL ? null : next })}
        items={[
          { value: ALL, label: "全部状态" },
          ...PAY_DELIVERY_STATUS_VALUES.map((value) => ({
            value,
            label: PAY_DELIVERY_STATUS[value].label,
          })),
        ]}
      >
        <SelectTrigger aria-label="按投递状态筛选" className={`w-40 ${PAY_TOUCH_BUTTON}`}>
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            <SelectItem value={ALL}>全部状态</SelectItem>
            {PAY_DELIVERY_STATUS_VALUES.map((value) => (
              <SelectItem key={value} value={value}>{PAY_DELIVERY_STATUS[value].label}</SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>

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

      {hasFilter ? (
        <Button variant="ghost" size="sm" className={PAY_TOUCH_BUTTON} onClick={clearFilters}>清除筛选</Button>
      ) : null}
    </Toolbar>
  );

  const actionsFor = (delivery: PayDelivery) => {
    const succeeded = delivery.status === "succeeded";
    const leased = delivery.status === "leased";
    const role = apps.find((app) => app.id === delivery.appId)?.myRole;
    const canOperateDelivery = canOperateWithRole(can, role);
    return (
      <div className="flex flex-wrap justify-end gap-1.5">
        <Button
          variant="outline"
          size="sm"
          className={PAY_TOUCH_BUTTON}
          disabled={!canOperateDelivery || succeeded || leased || retry.isPending}
          onClick={() => doRetry(delivery)}
        >
          <RefreshCcwIcon data-icon="inline-start" />
          重试
        </Button>
        <Button
          variant="outline"
          size="sm"
          className={PAY_TOUCH_BUTTON}
          disabled={!canOperateDelivery || resend.isPending}
          onClick={() => setResendTarget(delivery)}
        >
          <SendIcon data-icon="inline-start" />
          补发
        </Button>
      </div>
    );
  };

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="notifications">
      <ListPageLayout
        header={header}
        toolbar={toolbar}
        isEmpty={!query.isPending && !query.isError && items.length === 0}
      >
        {query.isPending ? (
          isMobile ? (
            <MobileCardSkeleton rows={4} />
          ) : (
            <div className={PAY_TABLE_WRAP}>
              <Table>
                <TableCaption className="sr-only">通知投递列表加载中</TableCaption>
                <TableHeader className={PAY_TABLE_TH}>
                  <TableRow>
                    <TableHead scope="col">投递</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_SECONDARY}>订单 / 应用</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_SECONDARY}>目标主机</TableHead>
                    <TableHead scope="col">状态</TableHead>
                    <TableHead scope="col">尝试</TableHead>
                    <TableHead scope="col" className={PAY_TABLE_TERTIARY}>下次尝试</TableHead>
                    <TableHead scope="col" className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  <TableSkeletonRows
                    rows={4}
                    columns={7}
                    columnClassName={(index) => (index === 1 || index === 2 ? PAY_TABLE_SECONDARY : index === 5 ? PAY_TABLE_TERTIARY : undefined)}
                  />
                </TableBody>
              </Table>
            </div>
          )
        ) : query.isError ? (
          <PayPanelError
            title="通知投递暂时无法加载"
            error={query.error}
            onRetry={() => void query.refetch()}
          />
        ) : items.length === 0 ? (
          <EmptyState
            icon={<BellRingIcon />}
            title={hasFilter ? "没有匹配的通知投递" : "还没有通知投递"}
            description={
              hasFilter
                ? "调整筛选条件，或清除后查看全部投递。"
                : "订单确认或撤销会写入事件并生成首条回调投递；投递记录会出现在这里。"
            }
            action={
              hasFilter ? (
                <Button variant="outline" onClick={clearFilters}>清除筛选</Button>
              ) : (
                <Button variant="outline" render={<Link to="/pay/orders" />} nativeButton={false}>查看订单</Button>
              )
            }
          />
        ) : isMobile ? (
          <MobileCardList>
            {items.map((delivery) => (
              <Item key={delivery.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <ItemTitle className="min-w-0 max-w-full truncate">
                      <Link to={`/pay/orders/${delivery.orderId}`} className={`block min-w-0 truncate hover:underline ${PAY_TOUCH_LINK}`}>
                        投递 #{delivery.deliveryNo}
                      </Link>
                    </ItemTitle>
                    <PayStatusBadge meta={deliveryStatusMeta(delivery.status)} raw={delivery.status} />
                  </div>
                  <ItemDescription>
                    {appName(delivery.appId)} · {urlHost(delivery.targetUrl)}
                  </ItemDescription>
                  <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                    <span>尝试 {delivery.attempt} 次</span>
                    <span>上次 HTTP {delivery.lastStatus ?? "—"}</span>
                    <span>下次 {formatDateTime(delivery.nextAttemptAt)}</span>
                  </div>
                  {delivery.lastError ? (
                    <span className="text-xs text-danger break-words">{delivery.lastError}</span>
                  ) : null}
                </ItemContent>
                <ItemActions>{actionsFor(delivery)}</ItemActions>
              </Item>
            ))}
          </MobileCardList>
        ) : (
          <div className={PAY_TABLE_WRAP}>
            <Table className="min-w-0">
              <TableCaption className="sr-only">通知投递列表</TableCaption>
              <TableHeader className={PAY_TABLE_TH}>
                <TableRow>
                  <TableHead scope="col">投递</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_SECONDARY}>订单 / 应用</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_SECONDARY}>目标主机</TableHead>
                  <TableHead scope="col">状态</TableHead>
                  <TableHead scope="col">尝试</TableHead>
                  <TableHead scope="col" className={PAY_TABLE_TERTIARY}>下次尝试</TableHead>
                  <TableHead scope="col" className="text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {items.map((delivery) => (
                  <TableRow key={delivery.id} className="group">
                    <TableCell>
                      <div className="flex max-w-36 flex-col gap-0.5">
                        <Link to={`/pay/orders/${delivery.orderId}`} className="font-medium hover:underline">
                          投递 #{delivery.deliveryNo}
                        </Link>
                        <span className="truncate font-mono text-xs text-muted-foreground" title={delivery.id}>{delivery.id}</span>
                        {delivery.lastError ? (
                          <span className="max-w-60 truncate text-xs text-danger" title={delivery.lastError}>
                            {delivery.lastError}
                          </span>
                        ) : null}
                      </div>
                    </TableCell>
                    <TableCell className={PAY_TABLE_SECONDARY}>
                      <div className="flex flex-col gap-0.5">
                        <span>{appName(delivery.appId)}</span>
                        <span className="font-mono text-xs text-muted-foreground">{delivery.orderId.slice(0, 8)}…</span>
                      </div>
                    </TableCell>
                    <TableCell className={`${PAY_TABLE_SECONDARY} max-w-40 truncate font-mono text-xs`} title={delivery.targetUrl}>{urlHost(delivery.targetUrl)}</TableCell>
                    <TableCell>
                      <div className="flex flex-col gap-0.5">
                        <PayStatusBadge meta={deliveryStatusMeta(delivery.status)} raw={delivery.status} />
                        <span className="text-xs text-muted-foreground">上次 HTTP {delivery.lastStatus ?? "—"}</span>
                      </div>
                    </TableCell>
                    <TableCell className="tabular-nums">{delivery.attempt}</TableCell>
                    <TableCell className={`${PAY_TABLE_TERTIARY} tabular-nums text-muted-foreground`}>
                      {formatDateTime(delivery.nextAttemptAt)}
                    </TableCell>
                    <TableCell className="text-right">{actionsFor(delivery)}</TableCell>
                  </TableRow>
                ))}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>

      <ConfirmDestructive
        open={resendTarget !== null}
        onOpenChange={(open) => {
          if (!open) setResendTarget(null);
        }}
        title="补发通知？"
        description={
          resendTarget
            ? `将为事件 ${resendTarget.eventId.slice(0, 8)}… 创建一条新的投递并重新排队；每事件每小时最多 3 次；已撤销事件不可补发。`
            : ""
        }
        confirmLabel="补发通知"
        pending={resend.isPending}
        onConfirm={() => {
          if (!resendTarget) return;
          resend.mutate(resendTarget.id, {
            onSuccess: (result) => {
              toast.success(`已创建补发投递 #${result.delivery.deliveryNo}`);
              setResendTarget(null);
              void query.refetch();
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
      {query.data ? (
        <p className="text-xs text-muted-foreground">当前显示 {items.length} 条投递</p>
      ) : null}
    </div>
  );
}
