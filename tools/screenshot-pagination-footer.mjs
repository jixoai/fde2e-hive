/**
 * 列表分页统一为沉浸式标准 Footer（change feat-hive-pagination-footer）截图矩阵
 *
 * 用法（两棵 worktree 各起 dev server，端口在 PORT.md 登记的 13660/13662 段内）：
 *   before（origin/main 快照）：pnpm --filter @fde2e-hive/web exec vite --port 13662 --strictPort
 *   after（本分支）：pnpm --filter @fde2e-hive/web exec vite --port 13660 --strictPort
 *   SHOT_SET=before|after node tools/screenshot-pagination-footer.mjs
 *
 * 环境变量：SHOT_SET=before|after；SCREENSHOT_BASE_URL（默认 before=13662 / after=13660）；
 * SHOT_OUT_DIR（默认 主仓 .agents/reports/hive/hive-pagination-footer）。
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 所有 API 走 mock（确定性 fixture），不触真实后端/生产。
 *
 * 代表页面矩阵（1440×900 / 390×844 × dark / light）：
 *   tunnels（DataPagination 页面）/ domains（同页双列表活动切换）/ audit（手写分页 → PaginationFooter）/
 *   admin-accounts（/users 手写分页）/ agent-attachments（admin 11 条 1 页显示范围计数）/ pay-orders（limit/offset 无总数契约）。
 * 采样：footer sticky/位置/高度、页脚内按钮 44px、无横向溢出、pageErrors、页码链接、footer 是否在视口内贴底。
 */
import { mkdir, readFile, writeFile } from "node:fs/promises";
import { execSync } from "node:child_process";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const worktreeRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const mainRepoRoot = path.resolve(worktreeRoot, "../..");
const shotSet = process.env.SHOT_SET === "before" ? "before" : "after";
const outRoot =
  process.env.SHOT_OUT_DIR ??
  path.join(mainRepoRoot, ".agents/reports/hive/hive-pagination-footer");
const outDir = path.join(outRoot, shotSet);
const baseUrl =
  process.env.SCREENSHOT_BASE_URL ??
  (shotSet === "before" ? "http://localhost:13662" : "http://localhost:13660");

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

// —— 固定 fixtures（确定性；不触真实后端）——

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
  "skills:read", "skills:manage", "bugtracker:read", "bugtracker:triage", "bugtracker:manage",
  "contact:read", "contact:write", "contact:manage",
  "sms:read", "sms:write", "sms:send", "sms:admin",
  "agent-attachment:self",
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

const ACCOUNTS_ITEMS = Array.from({ length: 24 }, (_, index) =>
  index < 3
    ? account({
        id: ["acct-ops", "acct-platform", "acct-ci"][index],
        username: ["ops-wang", "platform", "ci-bot"][index],
        displayName: ["王小明", "FDE2E 平台主账号", "CI 机器人"][index],
        email: `${["ops-wang", "platform", "ci-bot"][index]}@users.hive.internal`,
        role: ["ops", "admin", "ci"][index],
      })
    : account({
        id: `acct-extra-${index}`,
        username: `staff-${String(index - 2).padStart(2, "0")}`,
        displayName: `员工 ${String(index - 2).padStart(2, "0")}`,
        email: `staff-${String(index - 2).padStart(2, "0")}@users.hive.internal`,
        role: "user",
      }),
);
const ACCOUNTS = { total: 45, page: 1, pageSize: 20, items: ACCOUNTS_ITEMS };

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
  tunnelFixture({ id: "e2", label: "omni", fqdn: "omni-hiveadmin.site.fde2e.com", url: "https://omni-hiveadmin.site.fde2e.com", mode: "tunnel", protocol: "http", targetUrl: null, targetHost: "127.0.0.1", targetPort: 8788, headerNames: [], client: "frpc" }),
];

const TUNNELS_OPTIONS = {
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
const TUNNELS_BANDWIDTH = {
  limitKbps: 20000,
  allocatedKbps: 8000,
  fixedKbps: 8000,
  elasticPoolKbps: 8000,
  elasticWeightTotal: 2,
  turnKbps: 4000,
  availableKbps: 8000,
};

const DOMAINS_RAM = [
  { id: "ram-1", name: "短信主账号", description: "运营与通知共用", accessKeyIdMask: "LTAI••••••••7X2Q", status: "active" },
];
const DOMAINS_CHANNEL = {
  id: "ch-1",
  name: "主域名通道",
  provider: "aliyun",
  ramAccountId: "ram-1",
  ramAccountName: "短信主账号",
  ramAccountStatus: "active",
  accessKeyIdMask: "LTAI••••••••7X2Q",
  secretsConfigured: true,
  endpoint: "https://alidns.aliyuncs.com/",
  status: "active",
  priority: 100,
  lastCheckedAt: "2026-12-28T08:00:00.000Z",
  lastCheckOk: true,
  createdAt: "2026-12-20T08:00:00.000Z",
  updatedAt: "2026-12-28T08:00:00.000Z",
};
const DOMAINS_DOMAINS = [
  { domainName: "example.com", domainId: "d-1", channelId: "ch-1", channelName: "主域名通道" },
  { domainName: "other.example", domainId: "d-2", channelId: "ch-1", channelName: "主域名通道" },
];
const DOMAINS_RECORDS = [
  { recordId: "r-1", domainName: "example.com", rr: "www", type: "A", value: "203.0.113.10", ttl: 600, priority: 0, line: "default", status: "ENABLE" },
  { recordId: "r-2", domainName: "example.com", rr: "@", type: "MX", value: "10 mail.example.com", ttl: 600, priority: 10, line: "default", status: "ENABLE" },
];

const AUDIT_EVENTS = Array.from({ length: 3 }, (_, index) => ({
  id: `10${index + 1}`,
  type: ["login.ok", "capability.grant", "domain.apply"][index],
  actor: { id: `user-${index + 1}`, username: ["alice", "bob", "alice"][index] },
  ip: "203.0.113.7",
  meta: [{ fqdn: "app-alice.site.fde2e.com" }, { capability: "tunnels:read" }, { fqdn: "shop.site.fde2e.com" }][index],
  createdAt: `2026-11-0${9 - index}T08:30:00.000Z`,
}));

const ATTACHMENTS = Array.from({ length: 11 }, (_, index) => ({
  id: `att-${index + 1}`,
  agentAccountId: `agent-${index + 1}`,
  agentUsername: `apple-agent-${index + 1}`,
  agentDisplayName: `Apple ${index + 1}`,
  mentorAccountId: "mentor-1",
  mentorUsername: "mentor",
  mentorDisplayName: "Mentor",
  mentorActorKind: "human",
  mentorActorKindLabel: "人类",
  expiresAt: null,
  revokedAt: null,
  createdAt: "2026-12-20T10:12:00.000Z",
  status: "active",
  statusLabel: "已挂靠",
  token: null,
}));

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
const PAY_ORDERS = Array.from({ length: 20 }, (_, index) => ({
  id: `33333333-3333-3333-3333-${String(index + 1).padStart(12, "0")}`,
  appId: PAY_APP.id,
  channelId: PAY_CHANNEL.id,
  channelKind: "static_qr_alipay",
  merchantOrderNo: `XM-2026-${String(index + 1).padStart(4, "0")}`,
  idempotencyKey: `idem-${index + 1}`,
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
}));

function json(route, body, status = 200) {
  return route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
}

function mockHandler() {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    const method = request.method();

    if (p === "/api/auth/me") {
      return json(route, {
        account: ME,
        mustChangePassword: false,
        capabilities: CAPABILITIES,
        primaryEmail: ME.email,
        emails: [],
        sessionAudience: "hive",
        tokenLogin: false,
      });
    }
    if (p === "/api/notifications" || p === "/api/notifications/unread") return json(route, { items: [], unread: 0 });
    if (p === "/api/oauth/consents") return json(route, { items: [] });
    if (p === "/api/agent-quick-access") return json(route, { items: [] });
    if (p === "/api/capabilities/catalog") return json(route, { groups: [] });

    if (p === "/api/tunnels/options") return json(route, TUNNELS_OPTIONS);
    if (p === "/api/tunnels/bandwidth") return json(route, TUNNELS_BANDWIDTH);
    if (p === "/api/tunnels" && method === "GET") {
      const page = Number(url.searchParams.get("page") ?? "1");
      return json(route, { items: TUNNELS, total: 45, page, pageSize: 20 });
    }

    if (p === "/api/domains/ram-accounts") return json(route, { items: DOMAINS_RAM });
    if (p === "/api/domains/channels") return json(route, { items: [DOMAINS_CHANNEL] });
    if (p === "/api/domains" && method === "GET") {
      const page = Number(url.searchParams.get("page") ?? "1");
      return json(route, { items: DOMAINS_DOMAINS, total: 25, page, pageSize: 20 });
    }
    if (/^\/api\/domains\/[^/]+\/records$/.test(p)) {
      const page = Number(url.searchParams.get("page") ?? "1");
      return json(route, { items: DOMAINS_RECORDS, total: 25, page, pageSize: 20 });
    }

    if (p === "/api/admin/accounts" && method === "GET") {
      const page = Number(url.searchParams.get("page") ?? "1");
      return json(route, { ...ACCOUNTS, page });
    }
    if (p === "/api/admin/mail/health") {
      return json(route, { enabled: true, engineOk: true, spfOk: true, dmarcOk: true, relayConfigured: false, pendingJobs: 0, failedJobs: 0, mxHost: "mail.fde2e.com" });
    }
    if (p === "/api/audit") return json(route, { total: 45, items: AUDIT_EVENTS });
    if (p === "/api/admin/agent-attachments" && method === "GET") {
      return json(route, { total: ATTACHMENTS.length + 0, page: 1, pageSize: 20, items: ATTACHMENTS });
    }
    if (/^\/api\/admin\/agent-attachments\/[^/]+\/token$/.test(p)) return json(route, { ok: true });
    if (p === "/api/pay/apps" && method === "GET") return json(route, { items: [PAY_APP], total: 1 });
    if (p === "/api/pay/channels" && method === "GET") return json(route, { items: [PAY_CHANNEL], total: 1 });
    if (p === "/api/pay/products" && method === "GET") return json(route, { items: [], total: 0, limit: 20, offset: 0 });
    if (p === "/api/pay/orders" && method === "GET") {
      const offset = Number(url.searchParams.get("offset") ?? "0");
      return json(route, { items: PAY_ORDERS, total: PAY_ORDERS.length, limit: 20, offset });
    }
    if (p === "/api/pay/events/stream") {
      return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": keep-alive\n\n" });
    }
    if (p === "/api/pay/audit") return json(route, { total: 0, items: [] });
    if (p === "/api/mail/webmail/session") return json(route, {});
    if (p.startsWith("/api/")) return json(route, {});
    return json(route, {});
  };
}

const STATES = {
  tunnels: {
    path: "/tunnels",
    readyText: "shop-hiveadmin.site.fde2e.com",
    note: "隧道列表（DataPagination 页面）：分页从 ListPageLayout footer 迁到壳层 footer（范围计数 + 每页 Select + 页码窗口 + 上下页）",
  },
  domains: {
    path: "/domains",
    readyText: "203.0.113.10",
    note: "域名工作台（同页双列表）：单层壳层页脚（活动列表＝解析记录/域名列表按指针切换）",
  },
  audit: {
    path: "/audit",
    readyText: "共 45 条",
    note: "审计日志（手写分页 → PaginationFooter）：范围计数 + 每页 Select + 页码窗口进壳层页脚",
  },
  "admin-accounts": {
    path: "/users",
    readyText: "王小明",
    note: "员工列表（手写第 x/y 页 + 图标按钮 → PaginationFooter）：范围计数 + 每页 Select + 页码窗口",
  },
  "agent-attachments": {
    path: "/agent-attachments",
    noSizeSelect: true,
    readyText: "Apple 1",
    note: "AI 员工挂靠（admin，11 条 1 页）：旧 total>20 才出现分页 → 现 1 页也显示范围计数并进壳层页脚",
  },
  "pay-orders": {
    path: "/pay/orders",
    noSizeSelect: true,
    readyText: "XM-2026-0001",
    note: "交易订单（limit/offset 无全局总数契约）：页脚保留「第 a–b 条（本页）」+ hasNext，无每页 Select，数字页码真实链接",
  },
};

const MATRIX = [
  { viewport: { label: "1440", width: 1440, height: 900 }, theme: "dark" },
  { viewport: { label: "1440", width: 1440, height: 900 }, theme: "light" },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark" },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "light" },
];

async function sample(page) {
  return page.evaluate(() => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const round = (value) => Math.round(value * 10) / 10;
    const appFooter = document.querySelector('[data-slot="app-footer"]');
    const pageFooter = document.querySelector('[data-slot="page-footer"]');
    const paginationFooter = document.querySelector('[data-slot="pagination-footer"]');
    const pagination = document.querySelector('[data-slot="pagination"]');
    const legacyInline = document.querySelector('[data-slot="list-page-footer"]');
    const main = document.querySelector('[data-slot="sidebar-inset"]');
    const footerRect = appFooter?.getBoundingClientRect();
    const appFooterStyle = appFooter ? window.getComputedStyle(appFooter) : null;
    const footerButtons = Array.from(
      (paginationFooter ?? appFooter ?? document).querySelectorAll("button, a[href]"),
    ).filter((el) => {
      const rect = el.getBoundingClientRect();
      return rect.width > 1 && rect.height > 1;
    });
    const buttonInfo = footerButtons.map((el) => {
      const rect = el.getBoundingClientRect();
      return {
        label: normalize(el.getAttribute("aria-label") || el.textContent),
        height: round(rect.height),
        disabled: el.disabled === true || el.getAttribute("aria-disabled") === "true",
        href: el.getAttribute("href"),
      };
    });
    const pageLinks = Array.from((pagination ?? document).querySelectorAll("a[data-slot='pagination-link']")).map((a) => ({
      label: normalize(a.getAttribute("aria-label") || a.textContent),
      href: a.getAttribute("href"),
      active: a.getAttribute("aria-current") === "page",
      hiddenOnNarrow: a.closest("li")?.className?.includes("hidden") ?? false,
      width: round(a.getBoundingClientRect().width),
      height: round(a.getBoundingClientRect().height),
    }));
    const selectWrap = paginationFooter?.querySelector('[data-slot="pagination-page-size"]');
    const selectRect = selectWrap?.getBoundingClientRect();
    const compact = paginationFooter?.querySelector('[data-slot="pagination-compact"]');
    const rangeEl = paginationFooter?.querySelector('[data-slot="pagination-range"]');
    const scrollable = document.documentElement.scrollHeight > window.innerHeight + 4;
    const docStyle = window.getComputedStyle(document.querySelector(".app-content-safe") ?? document.body);
    return {
      footerVisible: Boolean(appFooter) && footerRect.width > 1 && footerRect.height > 1,
      footerSticky: appFooter?.className?.includes("sticky") ?? false,
      footerBottom0: appFooter?.className?.includes("bottom-0") ?? false,
      footerGlass: appFooter?.className?.includes("glass-panel") ?? false,
      footerHeight: footerRect ? round(footerRect.height) : null,
      footerTop: footerRect ? round(footerRect.top) : null,
      footerBottom: footerRect ? round(footerRect.bottom) : null,
      viewportHeight: window.innerHeight,
      footerInViewportBottom: footerRect ? Math.abs(footerRect.bottom - window.innerHeight) <= 1 : false,
      footerStylePosition: appFooterStyle?.position ?? null,
      hasFooterAttr: main?.getAttribute("data-has-footer") ?? null,
      paginationFooterPresent: Boolean(paginationFooter),
      paginationFooterInAppFooter: Boolean(appFooter && paginationFooter && appFooter.contains(paginationFooter)),
      pageFooterPresent: Boolean(pageFooter),
      inShellFooterSlot: Boolean(
        pageFooter && pageFooter.closest('[data-slot="page-footer-slot"]') !== null,
      ),
      legacyInlinePagination: Boolean(legacyInline),
      paginationNavPresent: Boolean(pagination),
      rangeText: normalize(rangeEl?.textContent),
      rangeLive: rangeEl?.getAttribute("aria-live") ?? null,
      selectWrapClasses: selectWrap?.className ?? null,
      selectVisible: Boolean(selectRect && selectRect.width > 1 && selectRect.height > 1),
      selectHiddenOnNarrow: selectWrap ? (selectWrap.className.includes("hidden") && selectWrap.className.includes("md:flex")) : null,
      compactText: normalize(compact?.textContent),
      compactHiddenOnDesktop: compact ? compact.closest("li")?.className?.includes("md:hidden") : null,
      footerButtons: buttonInfo,
      footerButtonMinHeight: buttonInfo.length ? Math.min(...buttonInfo.map((b) => b.height)) : null,
      pageLinks,
      overflowOk: document.documentElement.scrollWidth <= window.innerWidth,
      scrollWidth: document.documentElement.scrollWidth,
      innerWidth: window.innerWidth,
      scrollHeight: document.documentElement.scrollHeight,
      scrollable,
      contentPadBottom: docStyle.paddingBottom,
      footerCount: document.querySelectorAll('[data-slot="app-footer"]').length,
      paginationFooterCount: document.querySelectorAll('[data-slot="pagination-footer"]').length,
    };
  });
}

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
    for (const [stateName, stateDef] of Object.entries(STATES)) {
      const context = await browser.newContext({
        viewport: { width: row.viewport.width, height: row.viewport.height },
        colorScheme: row.theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, row.theme);
      await context.route("**/api/**", mockHandler());
      const page = await context.newPage();
      const cdp = await context.newCDPSession(page);
      await cdp.send("Emulation.setEmulatedMedia", {
        features: [
          { name: "prefers-reduced-transparency", value: "no-preference" },
          { name: "prefers-reduced-motion", value: "no-preference" },
        ],
      });
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        await page.goto(`${baseUrl}${stateDef.path}`, { waitUntil: "domcontentloaded" });
        await page.getByText(stateDef.readyText).filter({ visible: true }).first().waitFor({ timeout: 15_000 });
        await page.waitForTimeout(400);
        if (stateDef.scrollToBottom) {
          await page.evaluate(() => window.scrollTo(0, document.documentElement.scrollHeight));
          await page.waitForTimeout(250);
        }
        const sampled = await sample(page);
        const fileName = `${stateName}__${row.viewport.label}__${row.theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: false });
        const narrow = row.viewport.width < 768;
        if (shotSet === "after") {
          if (!sampled.paginationFooterPresent || !sampled.paginationFooterInAppFooter || !sampled.inShellFooterSlot) {
            failures.push(`${stateName}@${row.viewport.label}/${row.theme} 页脚未进壳层 app-footer（app-footer=${sampled.footerVisible} pagination=${sampled.paginationFooterPresent} slot=${sampled.inShellFooterSlot}）`);
          }
          if (!sampled.footerSticky || !sampled.footerBottom0 || !sampled.footerGlass) {
            failures.push(`${stateName}@${row.viewport.label}/${row.theme} 壳层页脚非 sticky bottom-0 glass-panel（sticky=${sampled.footerSticky} bottom0=${sampled.footerBottom0} glass=${sampled.footerGlass}）`);
          }
          if (!sampled.footerInViewportBottom) {
            failures.push(`${stateName}@${row.viewport.label}/${row.theme} 页脚未贴视口底（footerBottom=${sampled.footerBottom} viewport=${sampled.viewportHeight}）`);
          }
          if (!sampled.overflowOk) {
            failures.push(`${stateName}@${row.viewport.label}/${row.theme} 横向溢出 ${sampled.scrollWidth}>${sampled.innerWidth}`);
          }
          if (sampled.legacyInlinePagination) {
            failures.push(`${stateName}@${row.viewport.label}/${row.theme} 仍存在内联 list-page-footer`);
          }
          if (sampled.footerCount !== 1 || sampled.paginationFooterCount !== 1) {
            failures.push(`${stateName}@${row.viewport.label}/${row.theme} 双层 footer（app-footer=${sampled.footerCount} pagination-footer=${sampled.paginationFooterCount}）`);
          }
          const hasSizeSelect = stateDef.noSizeSelect !== true;
          if (narrow) {
            if (hasSizeSelect && (sampled.selectVisible || !sampled.selectHiddenOnNarrow)) {
              failures.push(`${stateName}@${row.viewport.label}/${row.theme} 窄屏每页 Select 未隐藏（${sampled.selectWrapClasses}）`);
            }
            const pageLinksVisible = sampled.pageLinks.filter((l) => !l.hiddenOnNarrow && l.width > 1);
            if (pageLinksVisible.length > 0) {
              failures.push(`${stateName}@${row.viewport.label}/${row.theme} 窄屏仍显示数字页码（${pageLinksVisible.length}）`);
            }
            if (!sampled.compactText) {
              failures.push(`${stateName}@${row.viewport.label}/${row.theme} 窄屏缺页数指示`);
            }
            if ((sampled.footerButtonMinHeight ?? 0) < 44) {
              failures.push(`${stateName}@${row.viewport.label}/${row.theme} 页脚按钮触控高度 ${sampled.footerButtonMinHeight}px < 44px（${sampled.footerButtons.map((b) => `${b.label}=${b.height}`).join(", ")}）`);
            }
          } else {
            if (hasSizeSelect && !sampled.selectVisible) {
              failures.push(`${stateName}@${row.viewport.label}/${row.theme} 桌面缺每页 Select`);
            }
            if (!hasSizeSelect && sampled.selectVisible) {
              failures.push(`${stateName}@${row.viewport.label}/${row.theme} 固定每页大小不应出现 Select`);
            }
            const visibleLinks = sampled.pageLinks.filter((l) => l.width > 1);
            if (visibleLinks.length === 0) {
              failures.push(`${stateName}@${row.viewport.label}/${row.theme} 桌面缺数字页码窗口`);
            }
            for (const link of visibleLinks) {
              if (!link.href || !/^\//.test(link.href)) {
                failures.push(`${stateName}@${row.viewport.label}/${row.theme} 页码链接非真实 href（${link.label}=${link.href}）`);
              }
            }
          }
        }
        if (pageErrors.length > 0) {
          failures.push(`${stateName}@${row.viewport.label}/${row.theme} pageerror: ${pageErrors[0]}`);
        }
        entries.push({
          set: shotSet,
          state: stateName,
          path: stateDef.path,
          viewport: row.viewport.label,
          theme: row.theme,
          file: `${shotSet}/${fileName}`,
          pageErrors,
          note: stateDef.note,
          ...sampled,
        });
        console.log(`[shot] ${shotSet}/${fileName}`);
      } catch (error) {
        failures.push(
          `${stateName}@${row.viewport.label}/${row.theme} 截图失败: ${error instanceof Error ? error.message : error}`,
        );
        console.error(`[fail] ${stateName}@${row.viewport.label}/${row.theme}`, error);
      } finally {
        await context.close();
      }
    }
  }
} finally {
  await browser.close();
}

const manifestPath = path.join(outRoot, "manifest.json");
let previous = {};
try {
  previous = JSON.parse(await readFile(manifestPath, "utf8"));
} catch {
  // 首次运行
}
const sets = { ...previous.sets, [shotSet]: entries };
const git = (cmd) =>
  execSync(`git -C ${worktreeRoot} ${cmd}`, { encoding: "utf8", maxBuffer: 32 * 1024 * 1024 }).trim();
const headSha = git("rev-parse --short HEAD");
const baseSha = git("merge-base HEAD origin/main").slice(0, 8);
const setBinding = {
  ...(previous.setBinding ?? {}),
  /* before 组绑定基点提交（origin/main 快照），after 组绑定本分支 HEAD（commit 时间晚于 PNG mtime 的检验用）。 */
  [shotSet]: { head: shotSet === "before" ? baseSha : headSha, base: baseSha, at: new Date().toISOString() },
};
await writeFile(
  manifestPath,
  JSON.stringify(
    {
      page: "列表分页统一为沉浸式标准 Footer（PaginationFooter）",
      change: "feat-hive-pagination-footer",
      baseUrl,
      head: headSha,
      base: baseSha,
      cleanWorktree: git("status --porcelain") === "",
      setBinding,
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
