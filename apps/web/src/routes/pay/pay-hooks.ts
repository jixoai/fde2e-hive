// FDE2E Hive web —— 交易 TanStack Query hooks（所有写操作成功后失效 ["pay"] 或对应子域）
//
// 实时主通道：`GET /api/pay/events/stream`（SSE，事件名 change），由 PG NOTIFY 驱动，
// 覆盖独立调度进程（`hive serve pay`）写入的变化；EventSource 不可用或断线时，页面用 15s
// 轮询作断线兜底（`PayRealtimeContext` 下发兜底间隔；SSE 连通时为 false）。
import { createContext, useContext, useEffect, useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";

import { withUrlTokenQuery } from "@/lib/url-token";
import {
  PAY_EVENTS_STREAM_URL,
  payApi,
  type PayAppChannelPutBinding,
  type PayAppCreateInput,
  type PayAppUpdateInput,
  type PayAssignmentPutItem,
  type PayChannelCreateInput,
  type PayChannelUpdateInput,
  type PayOrderQuery,
  type PayOrderStatsQuery,
  type PayProductQuery,
  type PayProductCreateInput,
  type PayProductUpdateInput,
  type PayDeliveryStatus,
  type PayEntryState,
  type PaySecretKind,
} from "@/lib/pay-api";

export type PayRealtimeStatus = "connecting" | "open" | "reconnecting" | "unsupported";

/** 断线兜底轮询间隔（ms）；SSE 连通时页面传 false 关闭轮询。 */
export const PAY_FALLBACK_POLL_MS = 15_000;

/** SSE 连接状态 → query refetchInterval 兜底值。 */
export function payRealtimeFallbackInterval(status: PayRealtimeStatus): number | false {
  return status === "open" ? false : PAY_FALLBACK_POLL_MS;
}

/** 由 PayApp 容器下发的兜底轮询间隔（默认 15s，离线/测试环境兜底）。 */
export const PayRealtimeContext = createContext<number | false>(PAY_FALLBACK_POLL_MS);

function usePayFallbackInterval(): number | false {
  return useContext(PayRealtimeContext);
}

const PAY_INVALIDATE_DEBOUNCE_MS = 250;
const PAY_MAX_RETRY_DELAY_MS = 15_000;

export const payQueryKeys = {
  all: ["pay"] as const,
  apps: ["pay", "apps"] as const,
  app: (id: string) => ["pay", "apps", id] as const,
  appChannels: (id: string) => ["pay", "apps", id, "channels"] as const,
  appAssignments: (id: string) => ["pay", "apps", id, "assignments"] as const,
  products: (query: PayProductQuery) =>
    [
      "pay",
      "products",
      query.appId ?? "",
      query.category ?? "",
      query.status ?? "",
      query.limit ?? 0,
      query.offset ?? 0,
    ] as const,
  product: (id: string) => ["pay", "products", id] as const,
  channels: ["pay", "channels"] as const,
  channel: (id: string) => ["pay", "channels", id] as const,
  orders: (query: PayOrderQuery) =>
    [
      "pay",
      "orders",
      query.appId ?? "",
      query.channelId ?? "",
      query.status ?? "",
      query.checkoutStatus ?? "",
      query.limit ?? 0,
      query.offset ?? 0,
    ] as const,
  order: (id: string) => ["pay", "orders", "detail", id] as const,
  orderStats: (query: PayOrderStatsQuery) =>
    ["pay", "orders", "stats", query.bucket ?? "", query.from, query.to] as const,
  events: (query: { orderId?: string; appId?: string }) =>
    ["pay", "events", query.orderId ?? "", query.appId ?? ""] as const,
  entries: (query: { channelId?: string; state?: string }) =>
    ["pay", "entries", query.channelId ?? "", query.state ?? ""] as const,
  reconCandidates: ["pay", "reconciliation", "candidates"] as const,
  reconExceptions: ["pay", "reconciliation", "exceptions"] as const,
  notifications: (query: { appId?: string; eventId?: string; status?: string; limit?: number }) =>
    ["pay", "notifications", query.appId ?? "", query.eventId ?? "", query.status ?? "", query.limit ?? 0] as const,
  systemStatus: ["pay", "system", "status"] as const,
  job: (id: string) => ["pay", "jobs", id] as const,
  audit: (page: number, pageSize: number) => ["pay", "audit", page, pageSize] as const,
};

function usePayMutation<TInput, TResult>(
  mutationFn: (input: TInput) => Promise<TResult>,
  invalidate: readonly unknown[] = payQueryKeys.all,
) {
  const queryClient = useQueryClient();
  return useMutation({
    mutationFn,
    onSuccess: () => void queryClient.invalidateQueries({ queryKey: invalidate }),
  });
}

// —— 应用 ——

export function usePayApps() {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.apps,
    queryFn: () => payApi.listApps(),
  });
}

export function usePayApp(id: string | null) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.app(id ?? ""),
    queryFn: () => payApi.getApp(id ?? ""),
    enabled: Boolean(id),
  });
}

export function useCreatePayApp() {
  return usePayMutation((input: PayAppCreateInput) => payApi.createApp(input));
}

export function useUpdatePayApp() {
  return usePayMutation((input: { id: string; patch: PayAppUpdateInput }) =>
    payApi.updateApp(input.id, input.patch),
  );
}

export function useDeletePayApp() {
  return usePayMutation((id: string) => payApi.deleteApp(id));
}

export function useViewPaySecret() {
  return usePayMutation((input: { id: string; kind: PaySecretKind }) =>
    payApi.viewSecret(input.id, input.kind),
  );
}

export function useRotatePaySecret() {
  return usePayMutation((input: { id: string; kind: PaySecretKind }) =>
    payApi.rotateSecret(input.id, input.kind),
  );
}

export function usePayAppChannels(id: string | null, enabled = true) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.appChannels(id ?? ""),
    queryFn: () => payApi.listAppChannels(id ?? ""),
    enabled: Boolean(id) && enabled,
  });
}

export function usePutPayAppChannels() {
  return usePayMutation((input: { id: string; bindings: PayAppChannelPutBinding[] }) =>
    payApi.putAppChannels(input.id, input.bindings),
  );
}

export function usePayAppAssignments(id: string | null, enabled = true) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.appAssignments(id ?? ""),
    queryFn: () => payApi.listAppAssignments(id ?? ""),
    enabled: Boolean(id) && enabled,
  });
}

export function usePutPayAppAssignments() {
  return usePayMutation((input: { id: string; assignments: PayAssignmentPutItem[] }) =>
    payApi.putAppAssignments(input.id, input.assignments),
  );
}

// —— 商品 ——

export function usePayProducts(query: PayProductQuery) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.products(query),
    queryFn: () => payApi.listProducts(query),
  });
}

export function usePayProduct(id: string | null) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.product(id ?? ""),
    queryFn: () => payApi.getProduct(id ?? ""),
    enabled: Boolean(id),
  });
}

export function useCreatePayProduct() {
  return usePayMutation((input: PayProductCreateInput) => payApi.createProduct(input));
}

export function useUpdatePayProduct() {
  return usePayMutation((input: { id: string; patch: PayProductUpdateInput }) =>
    payApi.updateProduct(input.id, input.patch),
  );
}

export function useDeletePayProduct() {
  return usePayMutation((id: string) => payApi.deleteProduct(id));
}

// —— 渠道 ——

export function usePayChannels() {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.channels,
    queryFn: () => payApi.listChannels(),
  });
}

export function usePayChannel(id: string | null) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.channel(id ?? ""),
    queryFn: () => payApi.getChannel(id ?? ""),
    enabled: Boolean(id),
  });
}

export function useCreatePayChannel() {
  return usePayMutation((input: PayChannelCreateInput) => payApi.createChannel(input));
}

export function useUpdatePayChannel() {
  return usePayMutation((input: { id: string; patch: PayChannelUpdateInput }) =>
    payApi.updateChannel(input.id, input.patch),
  );
}

export function useDeletePayChannel() {
  return usePayMutation((id: string) => payApi.deleteChannel(id));
}

export function useCheckPayChannel() {
  return usePayMutation((id: string) => payApi.checkChannel(id), payQueryKeys.all);
}

// —— 订单 / 流水 / 事件 / 对账 ——

export function usePayOrders(query: PayOrderQuery) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.orders(query),
    queryFn: () => payApi.listOrders(query),
  });
}

export function usePayOrder(id: string | null) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.order(id ?? ""),
    queryFn: () => payApi.getOrder(id ?? ""),
    enabled: Boolean(id),
  });
}

export function useClosePayOrder() {
  return usePayMutation((id: string) => payApi.closeOrder(id));
}

export function usePayOrderStats(query: PayOrderStatsQuery) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.orderStats(query),
    queryFn: () => payApi.orderStats(query),
  });
}

export function useReconcilePayOrder() {
  return usePayMutation((input: {
    id: string;
    entryId: string;
    operationId: string;
    expectedVersion: number;
    receivedCents?: number;
  }) =>
    payApi.reconcileOrder(input.id, {
      entryId: input.entryId,
      operationId: input.operationId,
      expectedVersion: input.expectedVersion,
      receivedCents: input.receivedCents,
    }),
  );
}

export function useReversePayOrder() {
  return usePayMutation((input: { id: string; reason: string; operationId?: string }) =>
    payApi.reverseOrder(input.id, { reason: input.reason, operationId: input.operationId }),
  );
}

export function usePayEntries(
  query: { channelId?: string; state?: PayEntryState | ""; limit?: number } = {},
  enabled = true,
) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.entries({ channelId: query.channelId, state: query.state }),
    queryFn: () => payApi.listEntries(query),
    enabled,
  });
}

export function usePayEvents(query: { orderId?: string; appId?: string } = {}, enabled = true) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.events(query),
    queryFn: () => payApi.listEvents(query),
    enabled,
  });
}

export function usePayReconCandidates(enabled = true) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.reconCandidates,
    queryFn: () => payApi.reconCandidates(),
    enabled,
  });
}

export function usePayReconExceptions(enabled = true) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.reconExceptions,
    queryFn: () => payApi.reconExceptions(),
    enabled,
  });
}

// —— 通知 ——

export function usePayNotifications(
  query: { appId?: string; eventId?: string; status?: string; limit?: number } = {},
) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.notifications(query),
    queryFn: () => payApi.listNotifications({ ...query, status: query.status as PayDeliveryStatus | "" | undefined }),
  });
}

export function useRetryPayNotification() {
  return usePayMutation((id: string) => payApi.retryNotification(id));
}

export function useResendPayNotification() {
  return usePayMutation((id: string) => payApi.resendNotification(id));
}

// —— 系统 ——

export function usePaySystemStatus() {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.systemStatus,
    queryFn: () => payApi.systemStatus(),
  });
}

export function useCreatePayJob() {
  return usePayMutation((input: { kind: "scan_channel"; channelId: string }) =>
    payApi.createJob(input),
  );
}

export function usePayJob(id: string | null, enabled = true) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.job(id ?? ""),
    queryFn: () => payApi.getJob(id ?? ""),
    enabled: Boolean(id) && enabled,
  });
}

export function usePayAudit(page: number, pageSize: number, enabled = true) {
  const fallback = usePayFallbackInterval();
  return useQuery({
    refetchInterval: fallback,
    queryKey: payQueryKeys.audit(page, pageSize),
    queryFn: () => payApi.listAudit({ page, pageSize }),
    enabled,
  });
}

/**
 * 交易变更事件流（SSE）。事件名 `change`；`onmessage` 也接同一处理器，兼容
 * 服务端不带 event 名的写法。断线指数退避（1s → 2s → … → 15s 封顶）。
 * 返回连接状态供 PayApp 设置轮询兜底；`unsupported` 时仅轮询兜底。
 */
export function usePayEventStream(enabled = true): PayRealtimeStatus {
  const queryClient = useQueryClient();
  const [status, setStatus] = useState<PayRealtimeStatus>(() =>
    typeof EventSource === "undefined" ? "unsupported" : "connecting",
  );

  useEffect(() => {
    if (typeof EventSource === "undefined") {
      setStatus("unsupported");
      return;
    }
    if (!enabled) {
      setStatus("connecting");
      return;
    }

    let disposed = false;
    let source: EventSource | null = null;
    let retryTimer: number | null = null;
    let invalidateTimer: number | null = null;
    let attempt = 0;

    const scheduleInvalidate = () => {
      if (invalidateTimer !== null) return;
      invalidateTimer = window.setTimeout(() => {
        invalidateTimer = null;
        if (!disposed) void queryClient.invalidateQueries({ queryKey: payQueryKeys.all });
      }, PAY_INVALIDATE_DEBOUNCE_MS);
    };

    const handleChange = () => scheduleInvalidate();

    const scheduleRetry = () => {
      if (disposed || retryTimer !== null) return;
      const delay = Math.min(PAY_MAX_RETRY_DELAY_MS, 1000 * 2 ** attempt);
      attempt += 1;
      retryTimer = window.setTimeout(() => {
        retryTimer = null;
        connect();
      }, delay);
    };

    const connect = () => {
      if (disposed) return;
      setStatus(attempt > 0 ? "reconnecting" : "connecting");
      const next = new EventSource(withUrlTokenQuery(PAY_EVENTS_STREAM_URL), {
        withCredentials: true,
      });
      source = next;
      next.onopen = () => {
        if (disposed) return;
        attempt = 0;
        setStatus("open");
        // 首次连接/重连都失效一次，补齐断线期间漏掉的变更。
        scheduleInvalidate();
      };
      next.onmessage = handleChange;
      next.addEventListener("change", handleChange);
      next.onerror = () => {
        if (disposed) return;
        setStatus("reconnecting");
        next.close();
        if (source === next) source = null;
        scheduleRetry();
      };
    };

    connect();

    return () => {
      disposed = true;
      if (retryTimer !== null) window.clearTimeout(retryTimer);
      if (invalidateTimer !== null) window.clearTimeout(invalidateTimer);
      source?.close();
    };
  }, [enabled, queryClient]);

  return status;
}
