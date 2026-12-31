// FDE2E Hive web —— 交易页测试装配：能力 / 夹具 / API 分发
//
// 所有 `/pay` 页面测试共用：`/api/auth/me` 固定给能力集，其余按 URL 分派到固定夹具；
// 未匹配的 URL 直接抛错，防止页面发出后端没有的接口（契约漂移会被测试抓住）。
import type { PayApp, PayAssignment, PayChannel, PayChannelEntry, PayDelivery, PayOrder, PayOrderStats, PayProduct } from "@/lib/pay-api";
import { json, makeMe, mountApi } from "@/test/list-harness";

/** 当前 UTC 日 key（YYYY-MM-DD），与后端 UTC 日分桶口径一致。 */
function todayUtcKey(): string {
  const now = new Date();
  return `${now.getUTCFullYear()}-${String(now.getUTCMonth() + 1).padStart(2, "0")}-${String(now.getUTCDate()).padStart(2, "0")}`;
}

export const PAY_ORDER_STATS: PayOrderStats = {
  summary: { created: 3, confirmed: 1, unpaid: 1, disputed: 1 },
  series: [{ day: todayUtcKey(), created: 3, confirmed: 1, unpaid: 1, disputed: 1 }],
};

export const PAY_APP: PayApp = {
  id: "11111111-1111-1111-1111-111111111111",
  appid: "app_AbCdEfGhIjKlMnOpQrStUv",
  name: "小满的空间",
  ownerAccountId: "u-self",
  status: "active",
  apiSecretPrefix: "pp_api_abcd",
  apiSecretFingerprint: "fp-api-1234567890abcdef",
  webhookKeyFingerprint: "fp-wh-1234567890abcdef",
  notificationOrigin: "https://example.com",
  returnOrigin: null,
  epayPid: "1001",
  brand: { displayName: "小满", primaryColor: "#54d2a4" },
  revision: 2,
  createdAt: "2026-12-20T08:00:00.000Z",
  updatedAt: "2026-12-21T09:00:00.000Z",
  myRole: "manage",
};

export const PAY_CHANNEL: PayChannel = {
  id: "22222222-2222-2222-2222-222222222222",
  ownerAccountId: "u-self",
  kind: "static_qr_alipay",
  label: "小满的支付宝收款码",
  status: "active",
  configMeta: {
    appId: "2021000000000000",
    endpoint: "https://openapi.alipay.com",
    qrCodeId: "qr-abc",
    qrFingerprint: "fp-qr-123",
    qrKind: "alipay_url",
    alipayKeyReady: true,
    qrPayloadPresent: true,
  },
  scanIntervalSeconds: 60,
  cooldownMs: 300000,
  payWindowSeconds: 600,
  revision: 1,
  lastScanAt: "2026-12-21T09:30:00.000Z",
  lastScanOk: true,
  lastScanError: null,
  lastScanAttemptAt: "2026-12-21T09:30:00.000Z",
  createdAt: "2026-12-20T08:10:00.000Z",
  updatedAt: "2026-12-21T09:30:00.000Z",
};

export const PAY_ORDER: PayOrder = {
  id: "33333333-3333-3333-3333-333333333333",
  appId: PAY_APP.id,
  channelId: PAY_CHANNEL.id,
  channelKind: "static_qr_alipay",
  merchantOrderNo: "XM-2026-0001",
  idempotencyKey: "idem-1",
  requestedCents: 1000,
  payableCents: 1023,
  receivedCents: null,
  paymentStatus: "UNPAID",
  checkoutStatus: "OPEN",
  basis: "NONE",
  version: 1,
  createdAt: "2026-12-21T10:00:00.000Z",
  expiresAt: "2026-12-21T10:05:00.000Z",
  closedAt: null,
  paidAt: null,
  confirmedAt: null,
  productName: "小满会员月卡",
  note: null,
  notifyUrl: "https://example.com/pay/notify",
  returnUrl: null,
  metadata: {},
};

export const PAY_ENTRY: PayChannelEntry = {
  id: "44444444-4444-4444-4444-444444444444",
  channelId: PAY_CHANNEL.id,
  externalTxnId: "ALI-TXN-0001",
  amountCents: 1023,
  occurredAt: "2026-12-21T10:01:00.000Z",
  direction: "income",
  payer: "张**",
  memo: "支付宝交易",
  rawRef: {},
  state: "candidate",
  firstSeenAt: "2026-12-21T10:01:05.000Z",
  lastSeenAt: "2026-12-21T10:01:05.000Z",
};

export const PAY_DELIVERY: PayDelivery = {
  id: "55555555-5555-5555-5555-555555555555",
  eventId: "66666666-6666-6666-6666-666666666666",
  appId: PAY_APP.id,
  orderId: PAY_ORDER.id,
  deliveryNo: 1,
  keyId: "77777777-7777-7777-7777-777777777777",
  targetUrl: "https://example.com/pay/notify",
  status: "dead",
  attempt: 8,
  nextAttemptAt: "2026-12-21T10:10:00.000Z",
  leasedUntil: null,
  lastStatus: 500,
  lastError: "HTTP 500",
  ack: null,
  createdAt: "2026-12-21T10:02:00.000Z",
  updatedAt: "2026-12-21T10:05:00.000Z",
};

export const PAY_ASSIGNMENT: PayAssignment = {
  appId: PAY_APP.id,
  accountId: "u-other",
  role: "read",
  grantedBy: "u-self",
  createdAt: "2026-12-20T09:00:00.000Z",
};

export const PAY_PRODUCT: PayProduct = {
  id: "88888888-8888-8888-8888-888888888888",
  appId: PAY_APP.id,
  appName: PAY_APP.name,
  appid: PAY_APP.appid,
  category: "chat-points",
  name: "100 积分",
  description: "100 积分充值",
  thumbnailUrl: "https://example.com/thumb.png",
  priceCents: 1000,
  creditsCents: 100,
  status: "listed",
  sortOrder: 0,
  qrPoolCount: 2,
  qrPoolAvailable: 1,
  createdAt: "2026-12-20T08:20:00.000Z",
  updatedAt: "2026-12-21T09:40:00.000Z",
};

type Cap = { capability: string; source: string; expiresAt: string | null };

export function cap(name: string): Cap {
  return { capability: name, source: "manual", expiresAt: null };
}

export type PayFixtures = {
  apps?: PayApp[];
  products?: PayProduct[];
  channels?: PayChannel[];
  orders?: PayOrder[];
  events?: Array<{ id: string; appId: string; orderId: string; eventType: string; orderVersion: number; payload: unknown; occurredAt: string; revoked: boolean }>;
  entries?: PayChannelEntry[];
  candidates?: PayChannelEntry[];
  exceptions?: PayChannelEntry[];
  deliveries?: PayDelivery[];
  assignments?: PayAssignment[];
  bindings?: Array<{ appId: string; channelId: string; mode: string; weight: number; enabled: boolean; createdAt: string }>;
  systemStatus?: unknown;
  orderStats?: PayOrderStats;
  audit?: { total: number; items: unknown[] };
};

type Handler = (url: URL, init: RequestInit) => Response | null;

export function mountPayApi(options: {
  capabilities?: string[];
  fixtures?: PayFixtures;
  override?: Handler;
  /** 让某个路径返回错误（{code,message,status}）；键为 pathname 或 pathname+method。 */
  errors?: Record<string, { code: string; message: string; status?: number }>;
}) {
  const fixtures = options.fixtures ?? {};
  const capabilities = options.capabilities ?? ["pay:read"];
  const requests: Array<{ path: string; method: string; search: string; body: unknown }> = [];

  const api = mountApi((raw, init) => {
    const url = new URL(raw, "http://localhost");
    const method = init.method ?? "GET";
    let body: unknown;
    if (typeof init.body === "string" && init.body.length > 0) {
      try {
        body = JSON.parse(init.body);
      } catch {
        body = init.body;
      }
    }
    requests.push({ path: url.pathname, method, search: url.search, body });

    const errKey = `${method} ${url.pathname}`;
    const err = options.errors?.[errKey] ?? options.errors?.[url.pathname];
    if (err) return json({ code: err.code, message: err.message }, err.status ?? 500);

    if (options.override) {
      const override = options.override(url, init);
      if (override) return override;
    }

    if (url.pathname === "/api/auth/me") {
      return json({ ...makeMe(), capabilities: capabilities.map(cap) });
    }

    const apps = fixtures.apps ?? [PAY_APP];
    const products = fixtures.products ?? [PAY_PRODUCT];
    const channels = fixtures.channels ?? [PAY_CHANNEL];
    const orders = fixtures.orders ?? [PAY_ORDER];
    const entries = fixtures.entries ?? [];
    const deliveries = fixtures.deliveries ?? [PAY_DELIVERY];

    if (url.pathname === "/api/pay/apps" && method === "GET") {
      return json({ items: apps, total: apps.length });
    }
    if (url.pathname === "/api/pay/apps" && method === "POST") {
      return json(
        {
          app: { ...PAY_APP, id: "new-app-id", name: (body as { name?: string })?.name ?? PAY_APP.name },
          apiSecret: "pp_api_new_secret_value",
          webhookKeyId: "wk-new-id",
          webhookSecret: "pp_wh_new_secret_value",
        },
        201,
      );
    }
    const appDetail = /^\/api\/pay\/apps\/([^/]+)$/.exec(url.pathname);
    if (appDetail && method === "GET") {
      const found = apps.find((app) => app.id === appDetail[1]) ?? apps[0];
      return json({ app: found });
    }
    if (appDetail && method === "PUT") {
      return json({ app: { ...(apps[0] ?? PAY_APP), ...(body as object) } });
    }
    if (appDetail && method === "DELETE") {
      return json({ ok: true });
    }
    const secretView = /^\/api\/pay\/apps\/([^/]+)\/secrets\/(api|webhook|epay)\/(view|rotate)$/.exec(url.pathname);
    if (secretView && method === "POST") {
      const kind = secretView[2];
      const secret =
        kind === "api" ? "pp_api_secret_view_value" : kind === "webhook" ? "pp_wh_secret_value" : '{"v1Key":"x"}';
      return json({
        kind,
        secret,
        expiresInSeconds: 60,
        ...(kind === "webhook" ? { keyId: "wk-live", fingerprint: "fp-wh" } : {}),
      });
    }
    const appChannels = /^\/api\/pay\/apps\/([^/]+)\/channels$/.exec(url.pathname);
    if (appChannels) {
      if (method === "PUT") {
        const payload = body as { bindings?: Array<{ channelId: string; mode?: string; weight?: number; enabled?: boolean }> };
        return json({
          items: (payload.bindings ?? []).map((binding) => ({
            appId: appChannels[1],
            channelId: binding.channelId,
            mode: binding.mode ?? "fixed",
            weight: binding.weight ?? 1,
            enabled: binding.enabled ?? true,
            createdAt: "2026-12-21T10:00:00.000Z",
          })),
        });
      }
      return json({ items: fixtures.bindings ?? [] });
    }
    const appAssignments = /^\/api\/pay\/apps\/([^/]+)\/assignments$/.exec(url.pathname);
    if (appAssignments) {
      if (method === "PUT") {
        const payload = body as { assignments?: Array<{ accountId: string; role: string }> };
        return json({
          items: (payload.assignments ?? []).map((item) => ({
            appId: appAssignments[1],
            accountId: item.accountId,
            role: item.role,
            createdAt: "2026-12-21T10:00:00.000Z",
          })),
        });
      }
      return json({ items: fixtures.assignments ?? [] });
    }

    if (url.pathname === "/api/pay/products" && method === "GET") {
      let filtered = products;
      const appId = url.searchParams.get("appId");
      const category = url.searchParams.get("category");
      const status = url.searchParams.get("status");
      if (appId) filtered = filtered.filter((product) => product.appId === appId);
      if (category) filtered = filtered.filter((product) => product.category === category);
      if (status) filtered = filtered.filter((product) => product.status === status);
      const limit = Number(url.searchParams.get("limit") ?? 50);
      const offset = Number(url.searchParams.get("offset") ?? 0);
      return json({ items: filtered.slice(offset, offset + limit), total: filtered.length, limit, offset });
    }
    if (url.pathname === "/api/pay/products" && method === "POST") {
      const payload = (body ?? {}) as Partial<PayProduct>;
      return json(
        {
          product: {
            ...PAY_PRODUCT,
            ...payload,
            id: "new-product-id",
            appName: apps.find((app) => app.id === payload.appId)?.name ?? PAY_PRODUCT.appName,
            appid: apps.find((app) => app.id === payload.appId)?.appid ?? PAY_PRODUCT.appid,
            description: payload.description ?? "",
            status: payload.status ?? "listed",
            sortOrder: payload.sortOrder ?? 0,
            qrPoolCount: 0,
            qrPoolAvailable: 0,
          },
        },
        201,
      );
    }
    const productDetail = /^\/api\/pay\/products\/([^/]+)$/.exec(url.pathname);
    if (productDetail && method === "GET") {
      const found = products.find((product) => product.id === productDetail[1]) ?? products[0];
      if (!found) return json({ code: "E_NOT_FOUND", message: "商品不存在" }, 404);
      return json({ product: found });
    }
    if (productDetail && method === "PUT") {
      const current = products.find((product) => product.id === productDetail[1]) ?? products[0] ?? PAY_PRODUCT;
      const patch = (body ?? {}) as Partial<PayProduct>;
      return json({
        product: {
          ...current,
          ...patch,
          thumbnailUrl: patch.thumbnailUrl === "" ? null : patch.thumbnailUrl,
          creditsCents: patch.creditsCents === -1 ? null : patch.creditsCents,
        },
      });
    }
    if (productDetail && method === "DELETE") {
      return json({ ok: true });
    }

    if (url.pathname === "/api/pay/channels" && method === "GET") {
      return json({ items: channels, total: channels.length });
    }
    if (url.pathname === "/api/pay/channels" && method === "POST") {
      return json({ channel: { ...PAY_CHANNEL, id: "new-channel-id", label: (body as { label?: string })?.label ?? PAY_CHANNEL.label } }, 201);
    }
    const channelDetail = /^\/api\/pay\/channels\/([^/]+)$/.exec(url.pathname);
    if (channelDetail && method === "GET") {
      const found = channels.find((ch) => ch.id === channelDetail[1]) ?? channels[0];
      return json({ channel: found });
    }
    if (channelDetail && method === "PUT") {
      return json({ channel: { ...(channels[0] ?? PAY_CHANNEL), ...(body as object) } });
    }
    if (channelDetail && method === "DELETE") {
      return json({ ok: true });
    }
    const channelCheck = /^\/api\/pay\/channels\/([^/]+)\/check$/.exec(url.pathname);
    if (channelCheck && method === "POST") {
      return json({ result: { ok: true, latencyMs: 123, sampleRows: 2, traceId: "trace-1" } });
    }

    if (url.pathname === "/api/pay/orders" && method === "GET") {
      return json({ items: orders, total: orders.length, limit: 20, offset: 0 });
    }
    if (url.pathname === "/api/pay/stats/orders" && method === "GET") {
      const stats = fixtures.orderStats ?? PAY_ORDER_STATS;
      // bucket 缺省时响应不含 series（与后端契约一致）。
      if (url.searchParams.get("bucket") !== "day") {
        return json({ summary: stats.summary });
      }
      return json(stats);
    }
    const orderDetail = /^\/api\/pay\/orders\/([^/]+)$/.exec(url.pathname);
    if (orderDetail && method === "GET") {
      const found = orders.find((order) => order.id === orderDetail[1]) ?? orders[0];
      return json({ order: found });
    }
    const orderClose = /^\/api\/pay\/orders\/([^/]+)\/close$/.exec(url.pathname);
    if (orderClose && method === "POST") {
      return json({ order: { ...(orders[0] ?? PAY_ORDER), checkoutStatus: "CLOSED" } });
    }
    const orderReconcile = /^\/api\/pay\/orders\/([^/]+)\/reconcile$/.exec(url.pathname);
    if (orderReconcile && method === "POST") {
      const order = orders[0] ?? PAY_ORDER;
      return json({
        result: {
          order: { ...order, paymentStatus: "CONFIRMED", basis: "MANUAL", receivedCents: 1023, version: order.version + 1 },
          reconciliation: {
            id: "recon-1",
            orderId: order.id,
            entryId: (body as { entryId?: string })?.entryId ?? "entry-1",
            basis: "manual",
            resolvedAt: "2026-12-21T10:06:00.000Z",
            operationId: (body as { operationId?: string })?.operationId ?? "op-1",
            status: "active",
            createdAt: "2026-12-21T10:06:00.000Z",
            updatedAt: "2026-12-21T10:06:00.000Z",
          },
          eventId: "evt-1",
          replayed: false,
        },
      });
    }
    const orderReverse = /^\/api\/pay\/orders\/([^/]+)\/reverse$/.exec(url.pathname);
    if (orderReverse && method === "POST") {
      const order = orders[0] ?? PAY_ORDER;
      return json({
        result: {
          order: { ...order, paymentStatus: "DISPUTED", version: order.version + 1 },
          reconciliation: {
            id: "recon-1",
            orderId: order.id,
            entryId: "entry-1",
            basis: "manual",
            resolvedAt: "2026-12-21T10:06:00.000Z",
            operationId: "op-1",
            disputeReason: (body as { reason?: string })?.reason ?? "退款",
            status: "reversed",
            createdAt: "2026-12-21T10:06:00.000Z",
            updatedAt: "2026-12-21T10:07:00.000Z",
          },
          replayed: false,
        },
      });
    }

    if (url.pathname === "/api/pay/entries" && method === "GET") {
      return json({ items: entries });
    }
    if (url.pathname === "/api/pay/events" && method === "GET") {
      return json({ items: fixtures.events ?? [] });
    }
    if (url.pathname === "/api/pay/reconciliation/candidates" && method === "GET") {
      return json({ items: fixtures.candidates ?? [PAY_ENTRY] });
    }
    if (url.pathname === "/api/pay/reconciliation/exceptions" && method === "GET") {
      return json({ items: fixtures.exceptions ?? [] });
    }

    if (url.pathname === "/api/pay/notifications" && method === "GET") {
      return json({ items: deliveries });
    }
    const notificationAction = /^\/api\/pay\/notifications\/([^/]+)\/(retry|resend)$/.exec(url.pathname);
    if (notificationAction && method === "POST") {
      const delivery = deliveries[0] ?? PAY_DELIVERY;
      if (notificationAction[2] === "retry") {
        return json({ delivery: { ...delivery, status: "queued", attempt: delivery.attempt + 1 } });
      }
      return json({ delivery: { ...delivery, id: "delivery-new", deliveryNo: delivery.deliveryNo + 1, status: "queued", attempt: 0 } });
    }

    if (url.pathname === "/api/pay/system/status" && method === "GET") {
      return json(
        fixtures.systemStatus ?? {
          status: "ok",
          db: "ok",
          summary: { apps: apps.length, channels: channels.length, assignedApps: 0, openOrdersSampled: orders.length },
          time: "2026-12-21T10:00:00.000Z",
        },
      );
    }
    if (url.pathname === "/api/pay/jobs" && method === "POST") {
      return json(
        {
          job: {
            id: "job-1",
            kind: "scan_channel",
            channelId: (body as { channelId?: string })?.channelId ?? PAY_CHANNEL.id,
            requestedBy: "u-self",
            status: "queued",
            createdAt: "2026-12-21T10:00:00.000Z",
            startedAt: null,
            finishedAt: null,
            error: null,
          },
        },
        201,
      );
    }
    const jobGet = /^\/api\/pay\/jobs\/([^/]+)$/.exec(url.pathname);
    if (jobGet && method === "GET") {
      return json({
        job: {
          id: jobGet[1],
          kind: "scan_channel",
          channelId: PAY_CHANNEL.id,
          status: "done",
          createdAt: "2026-12-21T10:00:00.000Z",
          startedAt: "2026-12-21T10:00:01.000Z",
          finishedAt: "2026-12-21T10:00:02.000Z",
          error: null,
        },
      });
    }
    if (url.pathname === "/api/pay/audit" && method === "GET") {
      return json(
        fixtures.audit ?? {
          total: 1,
          items: [
            {
              id: "1",
              type: "pay.app.created",
              actor: { id: "u-self", username: "alice" },
              ip: null,
              meta: { summary: "创建交易应用" },
              createdAt: "2026-12-21T09:00:00.000Z",
            },
          ],
        },
      );
    }

    throw new Error(`unexpected request: ${method} ${url.pathname}`);
  });

  return { ...api, requests };
}
