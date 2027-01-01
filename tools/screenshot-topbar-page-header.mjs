/**
 * 顶栏页面身份整合（change feat-hive-topbar-page-header）截图矩阵
 *
 * 用法（两棵 worktree 各自起 dev server）：
 *   本分支 after：hive 15434 / accounts 15436（VITE_ENTRY=accounts）
 *   before（origin/main 41522687）：hive 15435 / accounts 15436
 *   SHOT_SET=before|after node tools/screenshot-topbar-page-header.mjs
 *
 * 环境变量：
 *   SHOT_SET=before|after
 *   HIVE_BASE_URL（默认 after=http://localhost:15434 / before=http://localhost:15435）
 *   ACCOUNTS_BASE_URL（默认 http://localhost:15436）
 *   SHOT_OUT_DIR（默认 主仓 .agents/reports/hive/hive-topbar-page-header）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 */
import { mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const worktreeRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const mainRepoRoot = path.resolve(worktreeRoot, "../..");
const shotSet = process.env.SHOT_SET === "before" ? "before" : "after";
const outRoot =
  process.env.SHOT_OUT_DIR ??
  path.join(mainRepoRoot, ".agents/reports/hive/hive-topbar-page-header");
const outDir = path.join(outRoot, shotSet);
const hiveBase = process.env.HIVE_BASE_URL ?? (shotSet === "before" ? "http://localhost:15435" : "http://localhost:15434");
const accountsBase = process.env.ACCOUNTS_BASE_URL ?? "http://localhost:15436";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/private/tmp/hive-audit-tools/node_modules/playwright-core",
  path.join(mainRepoRoot, "node_modules/playwright-core"),
].filter(Boolean);
let playwright;
for (const candidate of playwrightCandidates) {
  try {
    playwright = require(candidate);
    break;
  } catch {
    // continue
  }
}
if (!playwright) throw new Error("找不到 playwright-core；设置 PLAYWRIGHT_CORE_PATH");
const { chromium } = playwright;

const chromeCandidates = [
  process.env.CHROME_PATH,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  `${process.env.HOME}/Library/Caches/ms-playwright/chromium-1259/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`,
].filter(Boolean);

// —— 固定 fixture（确定性；不触真实后端）——

const ME = {
  id: "acct-admin",
  username: "hiveadmin",
  displayName: "Hive 管理员",
  email: "hiveadmin@users.hive.internal",
  role: "admin",
  realm: "internal",
  banned: false,
  kind: "personal",
  parentAccountId: null,
  createdVia: "internal",
  mustChangePassword: false,
  initialPasswordExpiresAt: null,
  createdAt: "2026-10-01T02:00:00.000Z",
};

const CAPABILITIES = [
  "pay:read", "pay:operate", "pay:secrets", "pay:reconcile", "pay:admin",
  "tunnels:read", "tunnels:write", "domains:read", "domains:write",
  "webrtc:read", "mail.basic", "tokens:read", "audit:read",
  "capabilities:write", "accounts:read",
].map((capability) => ({ capability, source: "manual", expiresAt: null }));

function account(overrides) {
  return {
    role: null,
    banned: false,
    kind: "sub",
    parentAccountId: "acct-platform",
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-10-08T09:00:00.000Z",
    banReason: null,
    banExpires: null,
    capabilities: [],
    ...overrides,
  };
}

const ACCOUNTS = {
  total: 3,
  page: 1,
  pageSize: 50,
  items: [
    account({ id: "acct-ops", username: "ops-wang", displayName: "王小明", email: "ops-wang@users.hive.internal", role: "ops" }),
    account({ id: "acct-platform", username: "platform", displayName: "FDE2E 平台主账号", email: "platform@users.hive.internal", role: "admin", kind: "personal", parentAccountId: null }),
    account({ id: "acct-ci", username: "ci-bot", displayName: "CI 机器人", email: "ci-bot@users.hive.internal", role: "ci" }),
  ],
};

const DIRECT = [
  { capability: "domains:read", source: "manual", expiresAt: null },
  { capability: "domains:write", source: "manual", expiresAt: null },
  { capability: "tunnels:write", source: "manual", expiresAt: null },
  { capability: "tunnels:release", source: "manual", expiresAt: null },
  { capability: "invites:read", source: "plan", expiresAt: "2027-03-01T00:00:00.000Z" },
  { capability: "chat.basic", source: "manual", expiresAt: null },
  { capability: "files.read", source: "invite", expiresAt: "2026-01-01T00:00:00.000Z" },
];

const CAP_RESPONSE = {
  items: DIRECT,
  effective: [
    ...DIRECT,
    { capability: "accounts:read", source: "parent", expiresAt: null, inheritedFromParent: true },
    { capability: "audit:read", source: "parent", expiresAt: null, inheritedFromParent: true },
    { capability: "capabilities:write", source: "parent", expiresAt: null, inheritedFromParent: true },
  ],
  parentAccountId: "acct-platform",
  inheritedFromParent: true,
};

const ORGS = {
  total: 3,
  page: 1,
  pageSize: 50,
  items: [
    { id: "org-ys", name: "远山设计", slug: "yuanshan", status: "active", ownerAccountId: "u-owner", ownerUsername: "linxiao", ownerDisplayName: "林晓", seatLimit: 5, seatsUsed: 2, memberCount: 2 },
    { id: "org-qx", name: "栖霞科技", slug: "qixia", status: "active", ownerAccountId: "u-2", ownerUsername: "qixia", ownerDisplayName: "周汽", seatLimit: 10, seatsUsed: 4, memberCount: 4 },
    { id: "org-hy", name: "禾木商贸", slug: "hemu", status: "suspended", ownerAccountId: "u-3", ownerUsername: "hemu", ownerDisplayName: "何木", seatLimit: 3, seatsUsed: 3, memberCount: 3 },
  ],
};

const ORG_DETAIL = {
  org: ORGS.items[0],
  members: [
    { accountId: "u-owner", username: "linxiao", displayName: "林晓", role: "owner", status: "active", joinedAt: "2026-12-01T00:00:00.000Z" },
    { accountId: "u-m1", username: "meng", displayName: "孟", role: "member", status: "active", joinedAt: "2026-12-02T00:00:00.000Z" },
  ],
  invitations: [
    { id: "inv-1", target: "newbie", role: "member", status: "active", expiresAt: "2027-12-30T00:00:00.000Z", createdAt: "2026-12-20T00:00:00.000Z" },
  ],
  grants: [
    { slug: "chat.basic", name: "基础对话", source: "template", templateId: null, appKey: null, grantedAt: "2026-12-01T00:00:00.000Z" },
  ],
  authorizations: [],
};

const OPTIONS = {
  siteDomain: "site.fde2e.com",
  labelPattern: "^[a-z0-9][a-z0-9-]{1,30}$",
  maxLabelLength: 31,
  reservedLabels: ["www", "api"],
  modes: ["proxy", "tunnel"],
  protocols: ["http", "https", "tcp"],
  pathModes: ["prefix", "strip"],
  bandwidthModes: ["fixed", "elastic"],
  defaultBandwidthKbps: 4000,
  minBandwidthKbps: 1000,
  maxBandwidthKbps: 100000,
  defaultBandwidthWeight: 1,
  maxBandwidthWeight: 100,
  accountBandwidthKbps: 20000,
  turnBandwidthKbps: 4000,
  allocatedKbps: 8000,
  fixedAllocatedKbps: 8000,
  elasticPoolKbps: 8000,
  elasticWeightTotal: 2,
  availableKbps: 8000,
  maxHeaders: 20,
  maxHeaderValueBytes: 4096,
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13600, tls: true },
  username: "hiveadmin",
  labelSuffix: "-hiveadmin",
  example: "my-app-hiveadmin.site.fde2e.com",
};

const BANDWIDTH = {
  limitKbps: 20000,
  allocatedKbps: 8000,
  fixedKbps: 8000,
  elasticPoolKbps: 8000,
  elasticWeightTotal: 2,
  turnKbps: 4000,
  availableKbps: 8000,
};

function tunnelFixture(overrides) {
  return {
    id: "e1",
    userId: "acct-admin",
    username: "hiveadmin",
    label: "shop",
    fqdn: "shop-hiveadmin.site.fde2e.com",
    url: "https://shop-hiveadmin.site.fde2e.com",
    mode: "proxy",
    protocol: "https",
    status: "active",
    targetUrl: "https://api.example.com/base",
    upstreamPathMode: "prefix",
    targetHost: null,
    targetPort: null,
    headerNames: ["x-api-key"],
    client: "",
    bandwidthMode: "fixed",
    bandwidthWeight: 1,
    bandwidthKbps: 4000,
    effectiveBandwidthKbps: 4000,
    expiresAt: null,
    createdAt: "2026-11-01T10:00:00.000Z",
    revokedAt: null,
    lastSeenAt: null,
    ...overrides,
  };
}

const TUNNELS = [
  tunnelFixture(),
  tunnelFixture({
    id: "e2",
    label: "omni",
    fqdn: "omni-hiveadmin.site.fde2e.com",
    url: "https://omni-hiveadmin.site.fde2e.com",
    mode: "tunnel",
    protocol: "http",
    targetUrl: null,
    targetHost: "127.0.0.1",
    targetPort: 8788,
    headerNames: [],
    client: "frpc",
  }),
];

const PAY_APP = {
  id: "11111111-1111-1111-1111-111111111111",
  appid: "app_AbCdEfGhIjKlMnOpQrStUv",
  name: "小满的空间",
  ownerAccountId: "acct-admin",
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

const PAY_CHANNEL = {
  id: "22222222-2222-2222-2222-222222222222",
  ownerAccountId: "acct-admin",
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

const PAY_ORDER = {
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

const PAY_ORDER_STATS = {
  summary: { created: 3, confirmed: 1, unpaid: 1, disputed: 1 },
  series: [{ day: "2026-12-21", created: 3, confirmed: 1, unpaid: 1, disputed: 1 }],
};

const WEBMAIL = {
  session: {
    address: "chenyu@fde2e.com",
    displayName: "陈屿",
    status: "active",
    followsHive: true,
    quota: { usedBytes: 1_800_000_000, limitBytes: 5_000_000_000 },
    capabilities: { send: true, attachments: true, search: true },
  },
  mailboxes: [
    { id: "inbox", name: "收件箱", role: "inbox", unreadEmails: 1, totalEmails: 1 },
    { id: "drafts", name: "草稿", role: "drafts", unreadEmails: 0, totalEmails: 0 },
    { id: "sent", name: "已发送", role: "sent", unreadEmails: 0, totalEmails: 0 },
    { id: "trash", name: "已删除", role: "trash", unreadEmails: 0, totalEmails: 0 },
  ],
  emails: [
    {
      id: "e1",
      threadId: "t1",
      subject: "Q4 客户旅程复盘：三个需要你拍板的点",
      preview: "附件里有走查记录，优先看第 2 页的转化断点。",
      from: [{ name: "林晚", email: "linwan@fde2e.com" }],
      to: [{ name: "陈屿", email: "chenyu@fde2e.com" }],
      receivedAt: "2026-12-02T09:06:00.000Z",
      sentAt: "2026-12-02T09:06:00.000Z",
      size: 18400,
      hasAttachment: true,
      unread: true,
      starred: false,
      mailboxIds: ["inbox"],
    },
    {
      id: "e2",
      threadId: "t2",
      subject: "12 月值班表",
      preview: "本周五晚由周启值班。",
      from: [{ name: "周启", email: "zhouqi@fde2e.com" }],
      to: [{ name: "陈屿", email: "chenyu@fde2e.com" }],
      receivedAt: "2026-12-01T08:00:00.000Z",
      sentAt: "2026-12-01T08:00:00.000Z",
      size: 5200,
      hasAttachment: false,
      unread: false,
      starred: false,
      mailboxIds: ["inbox"],
    },
  ],
};

const ACCOUNTS_HOME_APPS = {
  items: [
    { key: "hive", name: "Hive", category: "module", state: "public_on", entryUrl: "/" },
    { key: "chat", name: "Chat", state: "public_on", entryUrl: "/apps/chat" },
  ],
};

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

function mockHandler(entry) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    const method = request.method();

    if (p === "/api/auth/me") {
      if (entry === "accounts") {
        return json(route, {
          account: { ...ME, id: "acct-admin", realm: "internal", role: "admin" },
          mustChangePassword: false,
          capabilities: [],
          orgCount: 1,
          orgRequestCount: 0,
        });
      }
      return json(route, { account: ME, mustChangePassword: false, capabilities: CAPABILITIES });
    }
    if (p === "/api/notifications" || p === "/api/notifications/unread") return json(route, { items: [], unread: 0 });
    if (p === "/api/oauth/consents") return json(route, { items: [] });
    if (p === "/api/me/apps") return json(route, ACCOUNTS_HOME_APPS);
    if (p === "/api/me/orgs") return json(route, { items: [], total: 0 });
    if (p === "/api/me/org-creation-requests") return json(route, { items: [], total: 0 });
    if (p === "/api/admin/orgs") return json(route, ORGS);
    if (/^\/api\/admin\/orgs\/[^/]+$/.test(p)) return json(route, ORG_DETAIL);
    if (p === "/api/admin/org-creation-requests") return json(route, { items: [{ id: "req-1", name: "新星工作室", status: "pending", createdAt: "2026-12-28T00:00:00.000Z", requesterName: "新星", requesterUsername: "xinxing" }], total: 1, page: 1, pageSize: 100 });
    if (p === "/api/admin/customers") return json(route, { items: [], total: 0, page: 1, pageSize: 50 });
    if (p === "/api/admin/permission-templates") return json(route, { items: [] });
    if (p === "/api/admin/apps") return json(route, { items: [] });
    if (p === "/api/admin/accounts" && method === "GET") return json(route, ACCOUNTS);
    if (/^\/api\/admin\/accounts\/[^/]+\/capabilities(\/[^/]+)?$/.test(p)) return json(route, CAP_RESPONSE);
    if (p === "/api/tunnels/options") return json(route, OPTIONS);
    if (p === "/api/tunnels/bandwidth") return json(route, BANDWIDTH);
    if (p === "/api/tunnels" && method === "GET") {
      return json(route, { items: TUNNELS, total: TUNNELS.length, page: 1, pageSize: 20 });
    }
    if (p === "/api/pay/apps" && method === "GET") return json(route, { items: [PAY_APP], total: 1 });
    if (/^\/api\/pay\/apps\/[^/]+$/.test(p) && method === "GET") return json(route, { app: PAY_APP });
    if (p === "/api/pay/apps" && method === "GET") return json(route, { items: [PAY_APP], total: 1 });
    if (/^\/api\/pay\/apps\/[^/]+\/(channels|assignments)$/.test(p)) return json(route, { items: [] });
    if (p === "/api/pay/channels" && method === "GET") return json(route, { items: [PAY_CHANNEL], total: 1 });
    if (p === "/api/pay/products" && method === "GET") return json(route, { items: [], total: 0, limit: 20, offset: 0 });
    if (p === "/api/pay/orders" && method === "GET") return json(route, { items: [PAY_ORDER], total: 1, limit: 20, offset: 0 });
    if (/^\/api\/pay\/orders\/[^/]+$/.test(p) && method === "GET") return json(route, { order: PAY_ORDER });
    if (p === "/api/pay/stats/orders") {
      if (url.searchParams.get("bucket") !== "day") return json(route, { summary: PAY_ORDER_STATS.summary });
      return json(route, PAY_ORDER_STATS);
    }
    if (p === "/api/pay/notifications") return json(route, { items: [] });
    if (p === "/api/pay/entries") return json(route, { items: [] });
    if (p === "/api/pay/events") return json(route, { items: [] });
    if (p === "/api/pay/reconciliation/candidates" || p === "/api/pay/reconciliation/exceptions") return json(route, { items: [] });
    if (p === "/api/pay/system/status") return json(route, { status: "ok", db: "ok", summary: { apps: 1, channels: 1, assignedApps: 0, openOrdersSampled: 1 }, time: "2026-12-21T10:00:00.000Z" });
    if (p === "/api/pay/audit") return json(route, { total: 0, items: [] });
    if (p === "/api/pay/events/stream") {
      return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": keep-alive\n\n" });
    }
    if (p === "/api/mail/webmail/session") return json(route, WEBMAIL.session);
    if (p === "/api/mail/webmail/mailboxes") return json(route, { mailboxes: WEBMAIL.mailboxes });
    if (p === "/api/mail/webmail/identities") {
      return json(route, { identities: [{ id: "i1", name: "陈屿", email: WEBMAIL.session.address, textSignature: "\n-- \n陈屿 · FDE2E" }] });
    }
    if (p === "/api/mail/webmail/emails") {
      return json(route, { emails: WEBMAIL.emails, total: WEBMAIL.emails.length, position: 0, queryState: "q1" });
    }
    if (p === "/api/mail/webmail/emails/e1") {
      return json(route, {
        email: {
          ...WEBMAIL.emails[0],
          cc: [],
          textBody: "陈屿，上午好。附件里有走查记录，优先看第 2 页的转化断点。",
          htmlBody: "<p>陈屿，上午好。附件里有走查记录，<strong>优先看第 2 页的转化断点</strong>。</p>",
          attachments: [],
          remoteImages: { blockedCount: 0, allowed: false },
          messageId: "msg-e1",
          references: [],
        },
      });
    }
    if (p === "/api/mail/webmail/events") {
      return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": keep-alive\n\n" });
    }
    if (p.startsWith("/api/mail/webmail/")) return json(route, {});
    return json(route, {});
  };
}

// —— 状态与矩阵 ——
// readyText 用于等待主内容出现；topbarTitle 用于验证顶栏标题（after 语义）。
const STATES = {
  orgs: {
    entry: "hive",
    path: "/orgs",
    readyText: "远山设计",
    note: "组织列表：页面身份在顶栏（企业管理 › 组织列表），操作与搜索/刷新同处 Toolbar 一行",
  },
  "org-detail": {
    entry: "hive",
    path: "/orgs/org-ys",
    readyText: "返回组织列表",
    note: "组织详情：注册标题「远山设计」替换路由默认「组织详情」，面包屑为 企业管理",
  },
  capabilities: {
    entry: "hive",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    note: "能力分配：顶栏身份（员工管理 › 能力分配），内容区无标题行",
  },
  tunnels: {
    entry: "hive",
    path: "/tunnels",
    readyText: "shop-hiveadmin.site.fde2e.com",
    note: "隧道：顶栏（应用 › 隧道），配额带 + Toolbar（搜索/筛选/创建隧道同处一行）",
  },
  pay: {
    entry: "hive",
    path: "/pay",
    readyText: "系统正常",
    note: "交易总览：顶栏（应用 › 交易）+ PayNav 子页签；刷新操作在内容区操作条",
  },
  "pay-order": {
    entry: "hive",
    path: "/pay/orders/33333333-3333-3333-3333-333333333333",
    readyText: "订单概要",
    note: "订单详情：顶栏标题为商户单号 XM-2026-0001 + 动态 meta（应用 · 商品）",
  },
  mail: {
    entry: "hive",
    path: "/mail",
    readyText: "已全部加载",
    note: "工作邮箱：例外布局三栏全高工作区（顶栏 应用 › 邮件；正文主题降 h2，邮件列表/读信窗首屏可见）",
  },
  "accounts-home": {
    entry: "accounts",
    path: "/",
    readyText: "我的应用",
    note: "accounts 入口首页：顶栏无作用域切换器，标题「首页」（无 首页 › 首页 重复），hero 用户名降 h2",
  },
};

const MATRIX = [
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "dark", states: ["orgs", "org-detail", "capabilities", "tunnels", "pay", "pay-order", "mail", "accounts-home"] },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "dark", states: ["orgs", "capabilities", "tunnels", "pay"] },
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "light", states: ["orgs", "capabilities", "tunnels", "pay", "mail", "accounts-home"] },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark", states: ["orgs", "capabilities", "tunnels", "pay", "mail", "accounts-home"] },
];

async function launchBrowser() {
  let lastError;
  for (const executablePath of chromeCandidates) {
    try {
      return await chromium.launch({ executablePath, headless: true });
    } catch (error) {
      lastError = error;
    }
  }
  throw lastError;
}

await mkdir(outDir, { recursive: true });
const browser = await launchBrowser();
const entries = [];
const failures = [];

try {
  for (const row of MATRIX) {
    for (const stateName of row.states) {
      const stateDef = STATES[stateName];
      if (!stateDef) continue;
      const base = stateDef.entry === "accounts" ? accountsBase : hiveBase;
      const context = await browser.newContext({
        viewport: { width: row.viewport.width, height: row.viewport.height },
        colorScheme: row.theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, row.theme);
      await context.route("**/api/**", mockHandler(stateDef.entry));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        await page.goto(`${base}${stateDef.path}`, { waitUntil: "domcontentloaded" });
        await page.getByText(stateDef.readyText).first().waitFor({ timeout: 15_000 });
        await page.waitForTimeout(400);
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.waitForTimeout(200);
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        /* 结构采样：唯一 h1 的位置、内容区是否仍有面包屑/标题、顶栏高度与 main 命名。 */
        const dom = await page.evaluate(() => {
          const header = document.querySelector("[data-slot='app-topbar']") ?? document.querySelector("header");
          const h1s = Array.from(document.querySelectorAll("h1"));
          const main = document.querySelector("main");
          const h1 = h1s[0] ?? null;
          /* 内容区＝`<main>` 去掉顶栏（SidebarInset 本体是 main，header 在其内）。 */
          const headerInMain = Boolean(header && main && main.contains(header));
          const headerH1 = header?.querySelectorAll("h1").length ?? 0;
          const mainH1 = main?.querySelectorAll("h1").length ?? 0;
          const contentH1Count = headerInMain ? Math.max(0, mainH1 - headerH1) : mainH1;
          const mainBreadcrumbs = main
            ? Array.from(main.querySelectorAll('[data-slot="breadcrumb"]')).filter(
                (node) => !(header && header.contains(node)),
              ).length
            : 0;
          return {
            h1Count: h1s.length,
            h1Text: h1?.textContent?.trim() ?? null,
            h1InHeader: Boolean(h1 && header && header.contains(h1)),
            h1InsideButtonOrLink: Boolean(h1 && h1.closest("button, a")),
            contentH1Count,
            contentBreadcrumb: mainBreadcrumbs > 0,
            mainLabelledBy: main?.getAttribute("aria-labelledby") ?? null,
            headerHeight: header ? Math.round(header.getBoundingClientRect().height) : null,
            headerHasBreadcrumb: Boolean(header?.querySelector('[data-slot="breadcrumb"]')),
            headerHasScopeSwitcher: Boolean(header?.querySelector('[aria-label="切换作用域"]')),
            headerRole: header?.getAttribute("role") || header?.tagName.toLowerCase(),
            pageMeta: header?.querySelector('[data-slot="page-meta"]')?.textContent?.trim() ?? null,
          };
        });
        const overflowOk = overflow.doc <= overflow.win;
        if (!overflowOk) failures.push(`${stateName}@${row.viewport.label} 横向溢出 ${overflow.doc}>${overflow.win}`);
        if (pageErrors.length > 0) failures.push(`${stateName}@${row.viewport.label} pageerror: ${pageErrors[0]}`);
        const fileName = `${stateName}__${row.viewport.label}__${row.theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
        entries.push({
          set: shotSet,
          state: stateName,
          entry: stateDef.entry,
          path: stateDef.path,
          viewport: row.viewport.label,
          theme: row.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          dom,
          note: stateDef.note,
        });
        console.log(`[shot] ${shotSet}/${fileName}`);
      } catch (error) {
        failures.push(`${stateName}@${row.viewport.label} 截图失败: ${error instanceof Error ? error.message : error}`);
        console.error(`[fail] ${stateName}@${row.viewport.label}`, error);
      } finally {
        await context.close();
      }
    }
  }
} finally {
  await browser.close();
}

// 合并 manifest（保留另一组结果）
const manifestPath = path.join(outRoot, "manifest.json");
let previous = {};
try {
  previous = JSON.parse(await readFile(manifestPath, "utf8"));
} catch {
  // 首次运行
}
const sets = { ...previous.sets, [shotSet]: entries };
await writeFile(
  manifestPath,
  JSON.stringify(
    {
      page: "顶栏页面身份整合（跨页）",
      change: "feat-hive-topbar-page-header",
      baseUrl: { hive: hiveBase, accounts: accountsBase },
      generatedAt: new Date().toISOString(),
      entries: Object.values(sets).flat(),
      sets,
      failures,
    },
    null,
    2,
  ),
);
console.log(`[shot] 完成 ${entries.length} 张 → ${outDir}；失败 ${failures.length}`);
if (failures.length > 0) {
  console.error(failures.join("\n"));
  process.exit(1);
}
