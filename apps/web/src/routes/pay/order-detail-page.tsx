// FDE2E Hive web —— 交易订单详情 `/pay/orders/:id`（feat-hive-pay W5）
//
// 分区：订单概要（商户单号 / 应用 / 渠道 / 商品 / 状态徽章 / 金额三栏与来源）→
// 关键时间与回调地址 → 事件列表（含撤销标记 revoked）→ 确认记录（对账结果）→ 操作区：
// 关闭订单（pay:operate）、人工认款（pay:reconcile + operate+，带确认与 operation_id 幂等键、
// expectedVersion 乐观锁）、撤销确认（pay:reconcile，需原因并带 operation_id）。
// 收银台 token 明文不在任何 DTO 中，界面只提示「已生成/不可回显」。
// 五态：骨架 / 空（不存在或无权看）/ 错 / 权限不足 / 成功。
import { useEffect, useMemo, useState } from "react";
import { Link, useParams } from "react-router";
import {
  ArrowLeftIcon,
  CheckCircle2Icon,
  ReceiptTextIcon,
  RefreshCcwIcon,
  Undo2Icon,
  XCircleIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import type { PayBasis, PayChannelEntry, PayCheckoutStatus, PayEvent, PayOrder, PayPaymentStatus } from "@/lib/pay-api";
import {
  useClosePayOrder,
  usePayApps,
  usePayChannels,
  usePayEntries,
  usePayEvents,
  usePayOrder,
  useReconcilePayOrder,
  useReversePayOrder,
} from "@/routes/pay/pay-hooks";
import {
  AmountTriple,
  PayCardsSkeleton,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
  newOperationId,
  PAY_TOUCH_BUTTON,
  roleAtLeast,
} from "@/routes/pay/pay-shared";
import {
  formatCents,
  PAY_BASIS,
  PAY_CHANNEL_KIND,
  PAY_CHECKOUT_STATUS,
  PAY_EVENT_TYPE,
  PAY_PAYMENT_STATUS,
  yuanToCents,
} from "@/routes/pay/pay-format";

function FieldRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-1 text-sm">
      <span className="text-xs text-muted-foreground">{label}</span>
      <span className="min-w-0 break-words">{children}</span>
    </div>
  );
}

export function OrderDetailPage() {
  const { id } = useParams<{ id: string }>();
  if (!id) {
    return (
      <EmptyState
        icon={<ReceiptTextIcon />}
        title="缺少订单标识"
        description="请从交易订单列表进入订单详情。"
        action={<Button render={<Link to="/pay/orders" />} nativeButton={false}>返回订单列表</Button>}
      />
    );
  }
  return <OrderDetailView id={id} />;
}

function ReconcileDialog({
  order,
  open,
  onOpenChange,
  onDone,
}: {
  order: PayOrder;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const entriesQuery = usePayEntries({ limit: 200 }, open);
  const reconcile = useReconcilePayOrder();
  const [entryId, setEntryId] = useState("");
  const [receivedYuan, setReceivedYuan] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [operationId, setOperationId] = useState(() => newOperationId("reconcile"));

  useEffect(() => {
    if (open) {
      setEntryId("");
      setReceivedYuan("");
      setError(null);
      setOperationId(newOperationId("reconcile"));
    }
  }, [open]);

  const candidates = useMemo(
    () =>
      (entriesQuery.data?.items ?? []).filter(
        (entry) => entry.state !== "allocated" && entry.state !== "ignored",
      ),
    [entriesQuery.data],
  );

  const submit = () => {
    const trimmed = entryId.trim();
    if (!trimmed) {
      setError("请选择或填写要关联的渠道流水 ID");
      return;
    }
    const received = receivedYuan.trim() ? yuanToCents(receivedYuan) : null;
    if (receivedYuan.trim() && received === null) {
      setError("实收金额格式不正确（例如 12.34）");
      return;
    }
    setError(null);
    reconcile.mutate(
      {
        id: order.id,
        entryId: trimmed,
        operationId,
        expectedVersion: order.version,
        receivedCents: received ?? undefined,
      },
      {
        onSuccess: (result) => {
          toast.success(
            result.result.replayed
              ? "已重放同一认款操作（幂等）"
              : `人工认款成功：订单版本 v${result.result.order.version}`,
          );
          onOpenChange(false);
          onDone();
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>人工认款</DialogTitle>
          <DialogDescription>将订单与一条渠道流水关联并确认收款；订单版本变化时请刷新后重试。</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Field>
            <FieldLabel htmlFor="pay-reconcile-entry">渠道流水</FieldLabel>
            {candidates.length > 0 ? (
              <Select
                value={entryId || "__none__"}
                onValueChange={(next) => setEntryId(!next || next === "__none__" ? "" : next)}
                items={[
                  { value: "__none__", label: "手动填写流水 ID" },
                  ...candidates.map((entry: PayChannelEntry) => ({
                    value: entry.id,
                    label: `${formatCents(entry.amountCents)} · ${entry.externalTxnId}`,
                  })),
                ]}
              >
                <SelectTrigger id="pay-reconcile-entry" aria-label="选择渠道流水" className={`w-full ${PAY_TOUCH_BUTTON}`}>
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="__none__">手动填写流水 ID</SelectItem>
                    {candidates.map((entry) => (
                      <SelectItem key={entry.id} value={entry.id}>
                        {formatCents(entry.amountCents)} · {entry.externalTxnId}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            ) : null}
            <Input
              id="pay-reconcile-entry-input"
              aria-label="流水 ID"
              className={`font-mono ${PAY_TOUCH_BUTTON}`}
              value={entryId}
              placeholder="选择或粘贴渠道流水标识"
              onChange={(event) => setEntryId(event.target.value)}
            />
            <FieldDescription>选择一条未分配的渠道流水；没有候选时可直接粘贴流水 ID。</FieldDescription>
          </Field>
          <Field>
            <FieldLabel htmlFor="pay-reconcile-received">实收金额（元，可选）</FieldLabel>
            <Input
              id="pay-reconcile-received"
              className={PAY_TOUCH_BUTTON}
              inputMode="decimal"
              value={receivedYuan}
              placeholder={`缺省取流水金额`}
              onChange={(event) => setReceivedYuan(event.target.value)}
            />
          </Field>
          {error ? <FieldError>{error}</FieldError> : null}
        </div>
        <DialogFooter>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => onOpenChange(false)} disabled={reconcile.isPending}>
            取消
          </Button>
          <Button className={PAY_TOUCH_BUTTON} onClick={submit} disabled={reconcile.isPending}>
            {reconcile.isPending ? <Spinner data-icon="inline-start" /> : <CheckCircle2Icon data-icon="inline-start" />}
            确认认款
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function ReverseDialog({
  order,
  open,
  onOpenChange,
  onDone,
}: {
  order: PayOrder;
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onDone: () => void;
}) {
  const reverse = useReversePayOrder();
  const [reason, setReason] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [operationId, setOperationId] = useState(() => newOperationId("reverse"));

  useEffect(() => {
    if (open) {
      setReason("");
      setError(null);
      setOperationId(newOperationId("reverse"));
    }
  }, [open]);

  const submit = () => {
    if (!reason.trim()) {
      setError("请填写撤销原因");
      return;
    }
    setError(null);
    reverse.mutate(
      { id: order.id, reason: reason.trim(), operationId },
      {
        onSuccess: () => {
          toast.success("已撤销确认，订单进入争议状态");
          onOpenChange(false);
          onDone();
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>撤销收款确认</DialogTitle>
          <DialogDescription>撤销后订单变为「已撤销/争议」，原确认通知不再重试或补发。</DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Field data-invalid={error ? true : undefined}>
            <FieldLabel htmlFor="pay-reverse-reason">撤销原因</FieldLabel>
            <Textarea
              id="pay-reverse-reason"
              className={PAY_TOUCH_BUTTON}
              value={reason}
              placeholder="例如：买家申请退款或金额不符"
              aria-invalid={error ? true : undefined}
              onChange={(event) => setReason(event.target.value)}
            />
            <FieldDescription>必填；将记入审计与争议记录。</FieldDescription>
          </Field>
          {error ? <FieldError>{error}</FieldError> : null}
        </div>
        <DialogFooter>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => onOpenChange(false)} disabled={reverse.isPending}>
            取消
          </Button>
          <Button variant="destructive" className={PAY_TOUCH_BUTTON} onClick={submit} disabled={reverse.isPending}>
            {reverse.isPending ? <Spinner data-icon="inline-start" /> : <Undo2Icon data-icon="inline-start" />}
            撤销确认
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function OrderDetailView({ id }: { id: string }) {
  const orderQuery = usePayOrder(id);
  const eventsQuery = usePayEvents({ orderId: id }, true);
  const appsQuery = usePayApps();
  const channelsQuery = usePayChannels();
  const { can } = useCapabilities();
  const canReconcile = can("pay:reconcile");
  const closeOrder = useClosePayOrder();
  const [closeOpen, setCloseOpen] = useState(false);
  const [reconcileOpen, setReconcileOpen] = useState(false);
  const [reverseOpen, setReverseOpen] = useState(false);

  if (orderQuery.isPending) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="order-detail">
        <PageHeader eyebrow="业务 · 交易 · 订单" title="订单详情" description="加载中…" />
        <PayCardsSkeleton label="订单详情加载中" count={3} />
      </div>
    );
  }
  if (isPayForbidden(orderQuery.error)) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="order-detail">
        <PageHeader eyebrow="业务 · 交易 · 订单" title="订单详情" description="订单对所属应用的归属账号、被分配成员与管理员可见。" />
        <PayForbidden description="当前账号未被分配到该订单所属应用，也没有全局交易权限。" />
      </div>
    );
  }
  if (orderQuery.isError || !orderQuery.data) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="order-detail">
        <PageHeader eyebrow="业务 · 交易 · 订单" title="订单详情" description="无法加载订单。" />
        <PayPanelError title="订单详情暂时无法加载" error={orderQuery.error} onRetry={() => void orderQuery.refetch()} />
      </div>
    );
  }

  const order = orderQuery.data.order;
  const orderApp = (appsQuery.data?.items ?? []).find((app) => app.id === order.appId);
  const appName = orderApp?.name ?? order.appId;
  // App-scoped writes (close order, retry/resend notification) require the app
  // role to be operate+: the server enforces the role after the global gate.
  const canOperate = roleAtLeast(orderApp?.myRole, "operate") || can("pay:admin");
  const channelName = (channelsQuery.data?.items ?? []).find((ch) => ch.id === order.channelId)?.label ?? order.channelId;
  const events: PayEvent[] = eventsQuery.data?.items ?? [];
  const payableStatusAllowed = order.paymentStatus === "UNPAID" || order.paymentStatus === "DISPUTED";
  const canClose = order.paymentStatus === "UNPAID" && order.checkoutStatus === "OPEN";
  const canReverse = order.paymentStatus === "CONFIRMED";
  const reconcileAllowed = payableStatusAllowed && (canReconcile || false);
  const reverseAllowed = canReverse && canReconcile;
  const closeAllowed = canClose && canOperate;

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="order-detail">
      <PageHeader
        eyebrow="业务 · 交易 · 订单"
        title={order.merchantOrderNo}
        description={`${appName} · ${order.productName || "未命名商品"}`}
        actions={
          <>
            <Button variant="outline" className={PAY_TOUCH_BUTTON} render={<Link to="/pay/orders" />} nativeButton={false}>
              <ArrowLeftIcon data-icon="inline-start" />
              返回列表
            </Button>
            <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => {
              void orderQuery.refetch();
              void eventsQuery.refetch();
            }}>
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
          </>
        }
      />

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="flex flex-col gap-1">
              <CardTitle>订单概要</CardTitle>
              <CardDescription>金额与交易来源。</CardDescription>
            </div>
            <div className="flex flex-wrap items-center gap-2">
              <PayStatusBadge meta={PAY_PAYMENT_STATUS[order.paymentStatus as PayPaymentStatus] ?? { tone: "neutral", label: order.paymentStatus }} raw={order.paymentStatus} />
              <PayStatusBadge meta={PAY_CHECKOUT_STATUS[order.checkoutStatus as PayCheckoutStatus] ?? { tone: "neutral", label: order.checkoutStatus }} raw={order.checkoutStatus} />
            </div>
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          <AmountTriple
            requestedCents={order.requestedCents}
            payableCents={order.payableCents}
            receivedCents={order.receivedCents}
            basis={order.basis}
          />
          <div className="grid gap-4 sm:grid-cols-2 lg:grid-cols-3">
            <FieldRow label="订单 ID">
              <span className="font-mono text-xs break-all">{order.id}</span>
            </FieldRow>
            <FieldRow label="商户单号">
              <span className="font-mono text-xs break-all">{order.merchantOrderNo}</span>
            </FieldRow>
            <FieldRow label="应用">
              <Link to={`/pay/apps/${order.appId}`} className="inline-flex max-md:min-h-11 max-md:items-center pointer-coarse:min-h-11 hover:underline">{appName}</Link>
            </FieldRow>
            <FieldRow label="渠道">
              <Link to={`/pay/channels/${order.channelId}`} className="inline-flex max-md:min-h-11 max-md:items-center pointer-coarse:min-h-11 hover:underline">{channelName}</Link>
              <span className="ml-1 text-xs text-muted-foreground">（{PAY_CHANNEL_KIND[order.channelKind as keyof typeof PAY_CHANNEL_KIND]?.label ?? order.channelKind}）</span>
            </FieldRow>
            <FieldRow label="订单版本">v{order.version}</FieldRow>
            {order.basis !== "NONE" || order.receivedCents != null ? (
              <FieldRow label="来源">
                {order.basis in PAY_BASIS ? PAY_BASIS[order.basis as PayBasis].label : order.basis}
              </FieldRow>
            ) : null}
            <FieldRow label="创建时间">{formatDateTime(order.createdAt)}</FieldRow>
            <FieldRow label="过期时间">{formatDateTime(order.expiresAt)}</FieldRow>
            <FieldRow label="支付时间">{formatDateTime(order.paidAt)}</FieldRow>
            <FieldRow label="确认时间">{formatDateTime(order.confirmedAt)}</FieldRow>
            <FieldRow label="关闭时间">{formatDateTime(order.closedAt)}</FieldRow>
            <FieldRow label="请求标识">
              {order.idempotencyKey ? (
                <span className="font-mono text-xs break-all">{order.idempotencyKey}</span>
              ) : "—"}
            </FieldRow>
            <FieldRow label="通知地址">{order.notifyUrl || "—"}</FieldRow>
            <FieldRow label="回跳地址">{order.returnUrl || "—"}</FieldRow>
            <FieldRow label="备注">{order.note || "—"}</FieldRow>
          </div>
          <p className="text-xs text-muted-foreground">收银台令牌只在下单响应中返回，控制台不回显。</p>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <ReceiptTextIcon className="size-4 text-muted-foreground" />
            操作
          </CardTitle>
          <CardDescription>关闭、人工认款与撤销确认。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              className={PAY_TOUCH_BUTTON}
              disabled={!closeAllowed}
              onClick={() => setCloseOpen(true)}
            >
              <XCircleIcon data-icon="inline-start" />
              关闭订单
            </Button>
            <Button
              variant="outline"
              className={PAY_TOUCH_BUTTON}
              disabled={!reconcileAllowed}
              onClick={() => setReconcileOpen(true)}
            >
              <CheckCircle2Icon data-icon="inline-start" />
              人工认款
            </Button>
            <Button
              variant="destructive"
              className={PAY_TOUCH_BUTTON}
              disabled={!reverseAllowed}
              onClick={() => setReverseOpen(true)}
            >
              <Undo2Icon data-icon="inline-start" />
              撤销确认
            </Button>
          </div>
          {!closeAllowed || !reconcileAllowed || !reverseAllowed ? (
            <p className="text-xs text-muted-foreground">
              {!canOperate
                ? "当前账号没有操作该应用订单的权限，无法关单。"
                : canClose
                  ? ""
                  : "只有待支付且待结算的订单可以关闭。"}
              {!reconcileAllowed
                ? "人工认款需要「人工对账」能力，且订单当前为待支付或已撤销/争议。"
                : ""}
              {!reverseAllowed ? "撤销确认需要订单处于已确认状态且具备「人工对账」能力。" : ""}
            </p>
          ) : null}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle>事件</CardTitle>
          <CardDescription>订单事件时间线。</CardDescription>
        </CardHeader>
        <CardContent>
          {eventsQuery.isPending ? (
            <PayCardsSkeleton label="事件加载中" count={2} />
          ) : eventsQuery.isError ? (
            <PayPanelError title="订单事件暂时无法加载" error={eventsQuery.error} onRetry={() => void eventsQuery.refetch()} />
          ) : events.length === 0 ? (
            <p className="text-sm text-muted-foreground">还没有事件；确认收款或撤销后会生成对应事件。</p>
          ) : (
            <ul className="flex flex-col gap-3">
              {events.map((event) => (
                <li key={event.id} className="flex flex-col gap-1 border-b border-border pb-3 last:border-0 last:pb-0">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-sm font-medium">
                      {PAY_EVENT_TYPE[event.eventType as keyof typeof PAY_EVENT_TYPE] ?? event.eventType}
                      <span className="ml-2 font-mono text-xs font-normal text-muted-foreground">v{event.orderVersion}</span>
                    </span>
                    <div className="flex flex-wrap items-center gap-2">
                      {event.revoked ? <StatusBadge tone="danger" label="已撤销" description="事件已撤销，不可重试/补发。" /> : <StatusBadge tone="success" label="有效" />}
                      <span className="text-xs text-muted-foreground">{formatDateTime(event.occurredAt, { seconds: true })}</span>
                    </div>
                  </div>
                  <span className="font-mono text-xs text-muted-foreground break-all">事件 {event.id}</span>
                </li>
              ))}
            </ul>
          )}
        </CardContent>
      </Card>

      <ConfirmDestructive
        open={closeOpen}
        onOpenChange={setCloseOpen}
        title="关闭该订单？"
        description={`订单 ${order.merchantOrderNo} 将变为已关闭并释放应付金额槽位；已确认或已争议的订单不可关单，买家将无法继续支付。`}
        confirmLabel="关闭订单"
        confirmWord={order.merchantOrderNo}
        pending={closeOrder.isPending}
        onConfirm={() => {
          closeOrder.mutate(order.id, {
            onSuccess: () => {
              setCloseOpen(false);
              toast.success("订单已关闭");
              void orderQuery.refetch();
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
      <ReconcileDialog
        order={order}
        open={reconcileOpen}
        onOpenChange={setReconcileOpen}
        onDone={() => {
          void orderQuery.refetch();
          void eventsQuery.refetch();
        }}
      />
      <ReverseDialog
        order={order}
        open={reverseOpen}
        onOpenChange={setReverseOpen}
        onDone={() => {
          void orderQuery.refetch();
          void eventsQuery.refetch();
        }}
      />
    </div>
  );
}
