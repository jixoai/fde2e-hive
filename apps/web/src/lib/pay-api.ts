// FDE2E Hive web —— 交易控制面 API（/api/pay/*，feat-hive-pay W 切片）
//
// 契约单源：`server/internal/httpapi/pay.go` 的 DTO 与 `server/api/openapi.json`
// 的 `pay-*` operation。所有金额为整数分（*Cents），展示层统一走 `formatCents`。
// 只调用既有端点；不造后端未提供的接口。
import { ApiError, apiFetch, type ApiErrorPayload, type AuditEvent } from "@/lib/api";
import { withUrlTokenQuery } from "@/lib/url-token";

export type PayAppStatus = "active" | "paused" | "disabled";
export type PayRole = "read" | "operate" | "manage";
export type PaySecretKind = "api" | "webhook" | "epay";
export type PayBindingMode = "fixed" | "random" | "weighted";
export type PayChannelKind = "static_qr_alipay" | "alipay_merchant";
export type PayPaymentStatus = "UNPAID" | "CONFIRMED" | "DISPUTED";
export type PayCheckoutStatus = "OPEN" | "EXPIRED" | "CLOSED";
export type PayBasis = "NONE" | "INFERRED" | "MANUAL";
export type PayEntryState = "unassigned" | "candidate" | "allocated" | "conflict" | "ignored";
export type PayDeliveryStatus = "queued" | "leased" | "succeeded" | "dead";
export type PayJobStatus = "queued" | "running" | "done" | "failed";
export type PayEventType = "PAYMENT_CONFIRMED" | "PAYMENT_DISPUTED" | "REFUND_UPDATED";
export type PayProductStatus = "listed" | "unlisted";

/** `GET /api/pay/products` 的行（对齐 payProductDTO；二维码池计数为动态投影，不可写）。 */
export type PayProduct = {
  id: string;
  appId: string;
  appName?: string;
  appid?: string;
  category: string;
  name: string;
  description: string;
  thumbnailUrl?: string | null;
  priceCents: number;
  creditsCents?: number | null;
  status: PayProductStatus;
  sortOrder: number;
  qrPoolCount: number;
  qrPoolAvailable: number;
  createdAt: string;
  updatedAt: string;
};

export type PayProductQuery = {
  appId?: string;
  category?: string;
  status?: PayProductStatus | "";
  limit?: number;
  offset?: number;
};

export type PayProductList = {
  items: PayProduct[];
  /** 后端返回本页条数（不是全局总数）；分页据此推断是否有下一页。 */
  total: number;
  limit: number;
  offset: number;
};

export type PayProductCreateInput = {
  appId: string;
  category: string;
  name: string;
  description?: string;
  thumbnailUrl?: string;
  priceCents: number;
  creditsCents?: number;
  status?: PayProductStatus;
  sortOrder?: number;
};

export type PayProductUpdateInput = {
  category?: string;
  name?: string;
  description?: string;
  /** 空串清空缩略图。 */
  thumbnailUrl?: string;
  priceCents?: number;
  /** 负数清空到账积分。 */
  creditsCents?: number;
  status?: PayProductStatus;
  sortOrder?: number;
};

/** `GET /api/pay/apps` 的行（对齐 payAppDTO）。 */
export type PayApp = {
  id: string;
  appid: string;
  name: string;
  ownerAccountId: string;
  status: PayAppStatus;
  apiSecretPrefix: string;
  apiSecretFingerprint: string;
  webhookKeyFingerprint: string;
  notificationOrigin?: string | null;
  returnOrigin?: string | null;
  epayPid?: string | null;
  brand: Record<string, unknown>;
  revision: number;
  createdAt: string;
  updatedAt: string;
  /** 当前账号在该应用的角色（owner/分配；admin 为 manage）。 */
  myRole: PayRole | string;
};

export type PayAppList = { items: PayApp[]; total: number };
export type PayAppOutput = { app: PayApp };

export type PayAppCreateInput = {
  name: string;
  notificationOrigin?: string;
  returnOrigin?: string;
  brand?: Record<string, unknown>;
};

export type PayAppCreated = {
  app: PayApp;
  apiSecret: string;
  webhookKeyId: string;
  webhookSecret: string;
};

export type PayAppUpdateInput = {
  name?: string;
  status?: PayAppStatus;
  notificationOrigin?: string;
  returnOrigin?: string;
  epayPid?: string;
  epayConfig?: Record<string, string>;
  clearEpayConfig?: boolean;
  brand?: Record<string, unknown>;
};

export type PaySecretView = {
  kind: PaySecretKind;
  secret: string;
  keyId?: string;
  expiresInSeconds: number;
  fingerprint?: string;
};

export type PayAppChannelBinding = {
  appId: string;
  channelId: string;
  mode: PayBindingMode;
  weight: number;
  enabled: boolean;
  createdAt: string;
};

export type PayAppChannelPutBinding = {
  channelId: string;
  mode?: PayBindingMode;
  weight?: number;
  enabled?: boolean;
};

export type PayAssignment = {
  appId: string;
  accountId: string;
  role: PayRole;
  grantedBy?: string | null;
  createdAt: string;
};

export type PayAssignmentPutItem = { accountId: string; role: PayRole };

export type PayChannelConfigInput = {
  alipayAppId: string;
  privateKeyPem: string;
  alipayPublicKeyPem: string;
  qrCodePayload: string;
  /** 按金额收款码库：金额分（十进制字符串）→ 收款码内容；可选，密封存储。 */
  amountQrCodes?: Record<string, string>;
  endpoint?: string;
  appCertSn?: string;
  alipayRootCertSn?: string;
  expectedAlipayCertSn?: string;
};

export type PayChannel = {
  id: string;
  ownerAccountId: string;
  kind: PayChannelKind;
  label: string;
  status: PayAppStatus;
  configMeta: Record<string, unknown>;
  scanIntervalSeconds: number;
  cooldownMs: number;
  payWindowSeconds: number;
  revision: number;
  lastScanAt?: string | null;
  lastScanOk?: boolean | null;
  lastScanError?: string | null;
  lastScanAttemptAt?: string | null;
  createdAt: string;
  updatedAt: string;
};

export type PayChannelList = { items: PayChannel[]; total: number };

export type PayChannelCreateInput = {
  kind: PayChannelKind;
  label: string;
  config: PayChannelConfigInput;
  scanIntervalSeconds?: number;
  cooldownMs?: number;
  payWindowSeconds?: number;
};

export type PayChannelUpdateInput = {
  label?: string;
  status?: PayAppStatus;
  /** 局部更新：省略或留空的配置字段保持已存密文；amountQrCodes 省略保留、{} 清空。 */
  config?: Partial<PayChannelConfigInput>;
  scanIntervalSeconds?: number;
  cooldownMs?: number;
  payWindowSeconds?: number;
};

export type PayChannelCheckResult = {
  ok: boolean;
  errorKind?: string;
  error?: string;
  latencyMs: number;
  sampleRows: number;
  traceId?: string;
};

export type PayOrder = {
  id: string;
  appId: string;
  channelId: string;
  channelKind: string;
  merchantOrderNo: string;
  idempotencyKey?: string | null;
  requestedCents: number;
  payableCents: number;
  receivedCents?: number | null;
  paymentStatus: PayPaymentStatus;
  checkoutStatus: PayCheckoutStatus;
  basis: PayBasis;
  version: number;
  createdAt: string;
  expiresAt: string;
  closedAt?: string | null;
  paidAt?: string | null;
  confirmedAt?: string | null;
  productName?: string | null;
  note?: string | null;
  notifyUrl?: string | null;
  returnUrl?: string | null;
  metadata?: unknown;
};

export type PayOrderQuery = {
  appId?: string;
  channelId?: string;
  status?: PayPaymentStatus | "";
  checkoutStatus?: PayCheckoutStatus | "";
  limit?: number;
  offset?: number;
};

export type PayOrderList = {
  items: PayOrder[];
  /** 后端返回本页条数（不是全局总数）；分页据此推断是否有下一页。 */
  total: number;
  limit: number;
  offset: number;
};

/** `GET /api/pay/stats/orders` 的窗口汇总（created = confirmed + unpaid + disputed）。 */
export type PayOrderStatsSummary = {
  created: number;
  confirmed: number;
  unpaid: number;
  disputed: number;
};

/** 按 UTC 日分桶的一日计数（空桶省略、按 day 升序）。 */
export type PayOrderStatsDayBucket = PayOrderStatsSummary & { day: string };

export type PayOrderStatsQuery = {
  bucket?: "day";
  from: string;
  to: string;
};

/** 订单时序统计响应；`bucket` 缺省时后端不返回 `series`。 */
export type PayOrderStats = {
  summary: PayOrderStatsSummary;
  series?: PayOrderStatsDayBucket[];
};

export type PayReconcileResult = {
  order: PayOrder;
  reconciliation: PayReconciliation;
  eventId?: string;
  replayed: boolean;
};

export type PayReconciliation = {
  id: string;
  orderId: string;
  entryId: string;
  basis: string;
  actorAccountId?: string | null;
  resolvedAt: string;
  operationId?: string | null;
  reverseOperationId?: string | null;
  disputeReason?: string | null;
  status: "active" | "reversed" | string;
  reversedBy?: string | null;
  reversedAt?: string | null;
  createdAt: string;
  updatedAt: string;
};

export type PayChannelEntry = {
  id: string;
  channelId: string;
  externalTxnId: string;
  amountCents: number;
  occurredAt: string;
  direction?: string | null;
  payer?: string | null;
  memo?: string | null;
  rawRef: Record<string, string>;
  state: PayEntryState;
  firstSeenAt: string;
  lastSeenAt: string;
};

export type PayEvent = {
  id: string;
  appId: string;
  orderId: string;
  eventType: PayEventType | string;
  orderVersion: number;
  payload: unknown;
  occurredAt: string;
  revoked: boolean;
};

export type PayDelivery = {
  id: string;
  eventId: string;
  appId: string;
  orderId: string;
  deliveryNo: number;
  keyId?: string;
  notifyFormat?: "webhook" | "epay_v1" | "epay_v2" | string;
  targetUrl: string;
  status: PayDeliveryStatus;
  attempt: number;
  nextAttemptAt: string;
  leasedUntil?: string | null;
  lastStatus?: number | null;
  lastError?: string | null;
  ack?: unknown;
  createdAt: string;
  updatedAt: string;
};

export type PaySystemStatus = {
  status: "ok" | "degraded" | string;
  db: "ok" | "error" | string;
  summary: Record<string, unknown>;
  time: string;
};

export type PayJob = {
  id: string;
  kind: string;
  channelId?: string | null;
  requestedBy?: string | null;
  status: PayJobStatus;
  createdAt: string;
  startedAt?: string | null;
  finishedAt?: string | null;
  error?: string | null;
};

export type PayAuditPage = { total: number; items: AuditEvent[] };

function joinQuery(params: Record<string, string | number | undefined | null>): string {
  const query = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value === undefined || value === null || value === "") continue;
    query.set(key, String(value));
  }
  const text = query.toString();
  return text ? `?${text}` : "";
}

/**
 * 订单导出不是 JSON（CSV 附件）：返回可用作浏览器原生下载的链接。
 * URL 令牌模式下原生下载锚点无法设 X-Hive-Token 头，必须带 token 查询参数。
 */
export function payOrdersExportUrl(query: PayOrderQuery = {}): string {
  return withUrlTokenQuery(`/api/pay/orders/export${joinQuery({
    appId: query.appId,
    channelId: query.channelId,
    status: query.status,
    checkoutStatus: query.checkoutStatus,
    limit: query.limit,
    offset: query.offset,
  })}`);
}

/** 导出错误体仍是 `{code,message}` 信封（与 contact 导出同口径）。 */
export function payErrorFromResponse(response: Response, payload: Partial<ApiErrorPayload>): ApiError {
  const retryAfter = Number(response.headers.get("Retry-After"));
  return new ApiError(
    response.status,
    payload.code ?? "E_INTERNAL",
    payload.message ?? `请求失败（${response.status}）`,
    Number.isFinite(retryAfter) && retryAfter > 0 ? retryAfter : null,
  );
}

export const payApi = {
  // —— 应用 ——
  listApps: () => apiFetch<PayAppList>("/api/pay/apps"),
  createApp: (input: PayAppCreateInput) =>
    apiFetch<PayAppCreated>("/api/pay/apps", { method: "POST", body: JSON.stringify(input) }),
  getApp: (id: string) => apiFetch<PayAppOutput>(`/api/pay/apps/${encodeURIComponent(id)}`),
  updateApp: (id: string, input: PayAppUpdateInput) =>
    apiFetch<PayAppOutput>(`/api/pay/apps/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteApp: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/pay/apps/${encodeURIComponent(id)}`, { method: "DELETE" }),
  viewSecret: (id: string, kind: PaySecretKind) =>
    apiFetch<PaySecretView>(
      `/api/pay/apps/${encodeURIComponent(id)}/secrets/${encodeURIComponent(kind)}/view`,
      { method: "POST" },
    ),
  rotateSecret: (id: string, kind: PaySecretKind) =>
    apiFetch<PaySecretView>(
      `/api/pay/apps/${encodeURIComponent(id)}/secrets/${encodeURIComponent(kind)}/rotate`,
      { method: "POST" },
    ),
  listAppChannels: (id: string) =>
    apiFetch<{ items: PayAppChannelBinding[] }>(
      `/api/pay/apps/${encodeURIComponent(id)}/channels`,
    ),
  putAppChannels: (id: string, bindings: PayAppChannelPutBinding[]) =>
    apiFetch<{ items: PayAppChannelBinding[] }>(
      `/api/pay/apps/${encodeURIComponent(id)}/channels`,
      { method: "PUT", body: JSON.stringify({ bindings }) },
    ),
  listAppAssignments: (id: string) =>
    apiFetch<{ items: PayAssignment[] }>(
      `/api/pay/apps/${encodeURIComponent(id)}/assignments`,
    ),
  putAppAssignments: (id: string, assignments: PayAssignmentPutItem[]) =>
    apiFetch<{ items: PayAssignment[] }>(
      `/api/pay/apps/${encodeURIComponent(id)}/assignments`,
      { method: "PUT", body: JSON.stringify({ assignments }) },
    ),

  // —— 商品 ——
  listProducts: (query: PayProductQuery = {}) =>
    apiFetch<PayProductList>(
      `/api/pay/products${joinQuery({
        appId: query.appId,
        category: query.category,
        status: query.status,
        limit: query.limit,
        offset: query.offset,
      })}`,
    ),
  getProduct: (id: string) =>
    apiFetch<{ product: PayProduct }>(`/api/pay/products/${encodeURIComponent(id)}`),
  createProduct: (input: PayProductCreateInput) =>
    apiFetch<{ product: PayProduct }>("/api/pay/products", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  updateProduct: (id: string, input: PayProductUpdateInput) =>
    apiFetch<{ product: PayProduct }>(`/api/pay/products/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteProduct: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/pay/products/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),

  // —— 渠道 ——
  listChannels: () => apiFetch<PayChannelList>("/api/pay/channels"),
  createChannel: (input: PayChannelCreateInput) =>
    apiFetch<{ channel: PayChannel }>("/api/pay/channels", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  getChannel: (id: string) =>
    apiFetch<{ channel: PayChannel }>(`/api/pay/channels/${encodeURIComponent(id)}`),
  updateChannel: (id: string, input: PayChannelUpdateInput) =>
    apiFetch<{ channel: PayChannel }>(`/api/pay/channels/${encodeURIComponent(id)}`, {
      method: "PUT",
      body: JSON.stringify(input),
    }),
  deleteChannel: (id: string) =>
    apiFetch<{ ok: boolean }>(`/api/pay/channels/${encodeURIComponent(id)}`, {
      method: "DELETE",
    }),
  checkChannel: (id: string) =>
    apiFetch<{ result: PayChannelCheckResult }>(
      `/api/pay/channels/${encodeURIComponent(id)}/check`,
      { method: "POST" },
    ),

  // —— 订单 / 流水 / 事件 / 对账 ——
  listOrders: (query: PayOrderQuery = {}) =>
    apiFetch<PayOrderList>(
      `/api/pay/orders${joinQuery({
        appId: query.appId,
        channelId: query.channelId,
        status: query.status,
        checkoutStatus: query.checkoutStatus,
        limit: query.limit,
        offset: query.offset,
      })}`,
    ),
  getOrder: (id: string) =>
    apiFetch<{ order: PayOrder }>(`/api/pay/orders/${encodeURIComponent(id)}`),
  orderStats: (query: PayOrderStatsQuery) =>
    apiFetch<PayOrderStats>(
      `/api/pay/stats/orders${joinQuery({
        bucket: query.bucket,
        from: query.from,
        to: query.to,
      })}`,
    ),
  closeOrder: (id: string) =>
    apiFetch<{ order: PayOrder }>(`/api/pay/orders/${encodeURIComponent(id)}/close`, {
      method: "POST",
    }),
  reconcileOrder: (
    id: string,
    input: { entryId: string; operationId: string; expectedVersion: number; receivedCents?: number },
  ) =>
    apiFetch<{ result: PayReconcileResult }>(
      `/api/pay/orders/${encodeURIComponent(id)}/reconcile`,
      { method: "POST", body: JSON.stringify(input) },
    ),
  reverseOrder: (id: string, input: { reason: string; operationId?: string }) =>
    apiFetch<{ result: PayReconcileResult }>(
      `/api/pay/orders/${encodeURIComponent(id)}/reverse`,
      { method: "POST", body: JSON.stringify(input) },
    ),
  listEntries: (query: { channelId?: string; state?: PayEntryState | ""; limit?: number } = {}) =>
    apiFetch<{ items: PayChannelEntry[] }>(
      `/api/pay/entries${joinQuery({
        channelId: query.channelId,
        state: query.state,
        limit: query.limit,
      })}`,
    ),
  listEvents: (query: { appId?: string; orderId?: string; limit?: number } = {}) =>
    apiFetch<{ items: PayEvent[] }>(
      `/api/pay/events${joinQuery({
        appId: query.appId,
        orderId: query.orderId,
        limit: query.limit,
      })}`,
    ),
  reconCandidates: () => apiFetch<{ items: PayChannelEntry[] }>("/api/pay/reconciliation/candidates"),
  reconExceptions: () => apiFetch<{ items: PayChannelEntry[] }>("/api/pay/reconciliation/exceptions"),

  // —— 通知 ——
  listNotifications: (query: {
    appId?: string;
    eventId?: string;
    status?: PayDeliveryStatus | "";
    limit?: number;
  } = {}) =>
    apiFetch<{ items: PayDelivery[] }>(
      `/api/pay/notifications${joinQuery({
        appId: query.appId,
        eventId: query.eventId,
        status: query.status,
        limit: query.limit,
      })}`,
    ),
  retryNotification: (id: string) =>
    apiFetch<{ delivery: PayDelivery }>(
      `/api/pay/notifications/${encodeURIComponent(id)}/retry`,
      { method: "POST" },
    ),
  resendNotification: (id: string) =>
    apiFetch<{ delivery: PayDelivery }>(
      `/api/pay/notifications/${encodeURIComponent(id)}/resend`,
      { method: "POST" },
    ),

  // —— 系统 ——
  systemStatus: () => apiFetch<PaySystemStatus>("/api/pay/system/status"),
  createJob: (input: { kind: "scan_channel"; channelId: string }) =>
    apiFetch<{ job: PayJob }>("/api/pay/jobs", {
      method: "POST",
      body: JSON.stringify(input),
    }),
  getJob: (id: string) => apiFetch<{ job: PayJob }>(`/api/pay/jobs/${encodeURIComponent(id)}`),
  listAudit: (query: { page?: number; pageSize?: number } = {}) =>
    apiFetch<PayAuditPage>(
      `/api/pay/audit${joinQuery({ page: query.page ?? 1, pageSize: query.pageSize ?? 20 })}`,
    ),
};

/** 交易控制面实时事件流（SSE，事件名 ready/change）；PG NOTIFY 驱动，覆盖独立调度进程写入。 */
export const PAY_EVENTS_STREAM_URL = "/api/pay/events/stream";
