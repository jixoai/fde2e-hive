/**
 * Dialog 三段标准布局 · before/after 截图矩阵（change feat-hive-dialog-layout-standard）
 *
 * 同一组代表对话框（8 类）× {1440,390} × {dark,light}：
 *   1. permission-templates 编辑模板（表单，长内容滚动）
 *   2. permission-templates 套用模板（Steps 3 步向导）
 *   3. oidc-clients 注册向导（Steps 2 步向导）
 *   4. domains 新建解析记录（表单）
 *   5. aliyun-ram 新增 RAM 账户（表单）
 *   6. sms 新建上游通道（表单）
 *   7. invite-registrations 创建邀请注册（双栏：表单 + 权限选择器）
 *   8. pay 使用帮助（长文档 + 提示词）
 *
 * 用法（两棵 worktree 各自起 dev server，端口 15498/15499）：
 *   SHOT_SET=before SCREENSHOT_BASE_URL=http://localhost:15499 node tools/screenshot-dialog-layout.mjs  # origin/main 基线（base 提交，manifest 记录 head/base）
 *   SHOT_SET=after  SCREENSHOT_BASE_URL=http://localhost:15498 node tools/screenshot-dialog-layout.mjs  # 本分支
 *
 * 产物落主仓 `.agents/reports/hive/hive-dialog-layout-standard/{before,after}/`（SHOT_OUT_DIR 覆盖），
 * 并合并写 `manifest.json`。所有 API 走 mock（确定性数据），不触真实后端/生产。
 */
import { mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { execSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const worktreeRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const mainRepoRoot = path.resolve(worktreeRoot, "../..");
const shotSet = process.env.SHOT_SET === "before" ? "before" : "after";
const outRoot =
  process.env.SHOT_OUT_DIR ??
  path.join(mainRepoRoot, ".agents/reports/hive/hive-dialog-layout-standard");
const outDir = path.join(outRoot, shotSet);
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15498";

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

// —— 固定 fixtures（确定性；与页面数据形状一致；不触真实后端）——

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
  actorKind: "human",
  avatarUrl: null,
  avatarUpdatedAt: null,
};

const CAPS = [
  "pay:read", "pay:operate", "pay:secrets", "pay:reconcile", "pay:admin",
  "tunnels:read", "tunnels:write", "domains:read", "domains:write",
  "webrtc:read", "mail.basic", "tokens:read", "audit:read",
  "capabilities:write", "accounts:read",
  "sms:read", "sms:write", "sms:send", "sms:admin",
  "tokenapi:read",
].map((capability) => ({ capability, source: "manual", expiresAt: null }));

function account(over) {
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
    ...over,
  };
}

const ACCOUNTS = {
  total: 3,
  page: 1,
  pageSize: 100,
  items: [
    account({ id: "u1", username: "linxiao", displayName: "林晓", email: "linxiao@users.hive.internal" }),
    account({ id: "u2", username: "chenyu", displayName: "陈屿", email: "chenyu@users.hive.internal", kind: "personal", parentAccountId: null }),
  ],
};

const CUSTOMERS = {
  total: 1,
  page: 1,
  pageSize: 100,
  items: [{ id: "c1", username: "suqing", displayName: "苏晴", banned: false, kind: "enterprise", orgCount: 1, createdAt: "2026-12-02T00:00:00.000Z" }],
};

const ORGS = { total: 1, page: 1, pageSize: 100, items: [{ id: "o1", name: "远山设计", role: "owner", status: "active", seatLimit: 5, seatsUsed: 1 }] };

const TEMPLATES = [
  { id: "tpl-1", name: "客户默认", description: "外部客户默认能力包", scope: "external", slugs: ["chat.basic", "domains:read"], builtin: false },
  { id: "tpl-seed", name: "内部种子", description: "种子模板", scope: "both", slugs: ["tunnels:read"], builtin: true },
];

const CATALOG = {
  groups: [
    { id: "domains", name: "域名" },
    { id: "tunnels", name: "隧道" },
    { id: "chat", name: "对话" },
  ],
  items: [
    { slug: "domains:read", name: "查看域名", group: "domains", risk: "read", description: "读取域名列表、DNS 记录与到期时间" },
    { slug: "domains:write", name: "申请与修改", group: "domains", risk: "write", description: "新增域名、修改解析与回源配置" },
    { slug: "domains:release", name: "释放域名", group: "domains", risk: "danger", description: "将域名从组织中彻底移除，解析立即失效" },
    { slug: "tunnels:read", name: "查看隧道", group: "tunnels", risk: "read", description: "查看隧道列表与配置" },
    { slug: "tunnels:write", name: "管理隧道", group: "tunnels", risk: "write", description: "创建、修改与删除隧道" },
    { slug: "chat.basic", name: "基础对话", group: "chat", risk: "write", description: "对话能力" },
  ],
};

const DOMAINS_RAM = [
  { id: "ram-1", name: "短信主账号", description: "运营与通知共用", accessKeyIdMask: "LTAI••••••••7X2Q", status: "active" },
  { id: "ram-2", name: "备用账号", description: "灰度与灾备", accessKeyIdMask: "LTAI••••••••3K9P", status: "disabled" },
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

const DOMAINS = [{ domainName: "example.com", domainId: "d-1", channelId: "ch-1", channelName: "主域名通道" }];

const DNS_RECORDS = [
  { recordId: "r-1", domainName: "example.com", rr: "www", type: "A", value: "203.0.113.10", ttl: 600, priority: 0, line: "default", status: "ENABLE" },
  { recordId: "r-2", domainName: "example.com", rr: "@", type: "MX", value: "mail.example.com", ttl: 600, priority: 10, line: "default", status: "ENABLE" },
];

const ALIYUN_RAM = [
  {
    id: "ram-1", name: "短信主账号", description: "运营与通知短信共用", accessKeyIdMask: "LTAI••••••••7X2Q",
    secretsConfigured: true, status: "active",
    usedBy: [{ service: "sms", resource: "channel", count: 2 }, { service: "domain", resource: "channel", count: 1 }],
    usageCount: 3, lastCheckedAt: "2026-12-28T08:00:00.000Z", lastCheckOk: true,
    createdAt: "2026-12-20T08:00:00.000Z", updatedAt: "2026-12-28T08:00:00.000Z",
  },
  { ...{ id: "ram-2", name: "备用账号", description: "灰度与灾备", accessKeyIdMask: "LTAI••••••••3K9P", secretsConfigured: true, status: "disabled", usedBy: [], usageCount: 0, lastCheckedAt: "2026-12-27T03:00:00.000Z", lastCheckOk: false, createdAt: "2026-12-21T08:00:00.000Z", updatedAt: "2026-12-27T03:00:00.000Z" } },
];

const SMS_GROUP = {
  id: "g-1", slug: "ops", name: "运营短信", description: "运营组", status: "active",
  channelCount: 1, signatureCount: 1, templateCount: 1,
  createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z",
};
const SMS_CHANNEL = {
  id: "c-1", groupId: "g-1", name: "阿里云", provider: "aliyun", region: "cn-hangzhou",
  endpoint: "https://dysmsapi.aliyuncs.com/", ramAccountId: "ram-1", ramAccountName: "短信主账号",
  ramAccountStatus: "active", config: { defaultSignName: "Hive" }, secretsConfigured: true,
  accessKeyIdMask: "AKID••••7890", status: "active", priority: 100,
  createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z",
};
const SMS_TEMPLATE = {
  id: "t-1", groupId: "g-1", name: "登录验证码", description: "", category: "otp",
  content: "【Hive】您的验证码是{{code}}，5分钟内有效。",
  variables: [{ key: "code", required: true, maxLength: 6 }],
  status: "approved", providerRefs: { aliyun: { templateCode: "SMS_1" } }, version: 1,
  createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z",
};
const SMS_SIGNATURE = {
  id: "s-1", groupId: "g-1", name: "Hive", provider: "aliyun", status: "submitted", notes: "",
  createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z",
};
const SMS_RAM_ACCOUNTS = [{ id: "ram-1", name: "短信主账号", description: "运营与通知共用", accessKeyIdMask: "AKID••••7890", status: "active" }];
const SMS_USAGE = {
  summary: { total: 46, sent: 0, delivered: 44, failed: 1, deliveryFailed: 1, segments: 48 },
  items: [],
  series: [{ day: "2026-12-28", total: 46, sent: 0, delivered: 44, failed: 1, deliveryFailed: 1, segments: 48 }],
};

const OIDC_CLIENTS = [
  {
    clientId: "echo-web", name: "Echo Web", kind: "public", realmScope: "internal",
    redirectUris: ["https://echo.example.com/v1/auth/oidc/hive/callback"],
    postLogoutRedirectUris: [], scopes: ["openid", "profile", "email"],
    requirePkce: true, hasSecret: false, disabled: false,
    createdAt: "2026-12-01T08:00:00.000Z", updatedAt: "2026-12-01T08:00:00.000Z", createdBy: "hiveadmin",
  },
];

const INVITES = {
  total: 1, page: 1, pageSize: 20,
  items: [
    { id: "i1", code: "HIVE-AAAA-0001", status: "active", maxUses: 1, usedCount: 0, expiresAt: "2027-12-01T00:00:00.000Z", createdAt: "2026-12-01T00:00:00.000Z", note: "运营同事", grants: [] },
  ],
};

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
  configMeta: { appId: "2021000000000000", endpoint: "https://openapi.alipay.com", qrCodeId: "qr-abc", qrFingerprint: "fp-qr-123", qrKind: "alipay_url", alipayKeyReady: true, qrPayloadPresent: true },
  scanIntervalSeconds: 60, cooldownMs: 300000, payWindowSeconds: 600, revision: 1,
  lastScanAt: "2026-12-21T09:30:00.000Z", lastScanOk: true, lastScanError: null, lastScanAttemptAt: "2026-12-21T09:30:00.000Z",
  createdAt: "2026-12-20T08:10:00.000Z", updatedAt: "2026-12-21T09:30:00.000Z",
};
const PAY_ORDER = {
  id: "33333333-3333-3333-3333-333333333333",
  appId: PAY_APP.id, channelId: PAY_CHANNEL.id, channelKind: "static_qr_alipay",
  merchantOrderNo: "XM-2026-0001", idempotencyKey: "idem-1",
  requestedCents: 1000, payableCents: 1023, receivedCents: null,
  paymentStatus: "UNPAID", checkoutStatus: "OPEN", basis: "NONE", version: 1,
  createdAt: "2026-12-21T10:00:00.000Z", expiresAt: "2026-12-21T10:05:00.000Z",
  closedAt: null, paidAt: null, confirmedAt: null,
  productName: "小满会员月卡", note: null, notifyUrl: "https://example.com/pay/notify", returnUrl: null, metadata: {},
};
const PAY_PRODUCT = {
  id: "44444444-4444-4444-4444-444444444444", appId: PAY_APP.id, appName: PAY_APP.name, appid: PAY_APP.appid,
  category: "chat-points", name: "500 积分", description: "500 积分充值", thumbnailUrl: null,
  priceCents: 5000, creditsCents: 500, status: "listed", sortOrder: 1, qrPoolCount: 0, qrPoolAvailable: 0,
  createdAt: "2026-12-20T08:20:00.000Z", updatedAt: "2026-12-20T08:20:00.000Z",
};

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

function mockHandler(state) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    const method = request.method();

    if (p === "/api/auth/me") {
      return json(route, {
        account: ME,
        mustChangePassword: false,
        capabilities: CAPS,
        primaryEmail: ME.email,
        emails: [],
        sessionAudience: "hive",
      });
    }
    if (p === "/api/notifications" || p === "/api/notifications/unread") return json(route, { items: [], unread: 0 });
    if (p === "/api/oauth/consents") return json(route, { items: [] });
    if (p === "/api/admin/permission-templates" && method === "GET") return json(route, { items: TEMPLATES });
    if (p === "/api/admin/permission-templates/tpl-1/apply" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      return json(route, {
        templateId: "tpl-1",
        mode: body.mode ?? "replace",
        preview: body.dryRun === true,
        applied: body.confirmed ? 1 : 0,
        results: Array.from({ length: 14 }, (_, index) => ({
          targetType: "account",
          targetId: `u${index + 1}`,
          added: ["domains:read", "domains:write", "tunnels:read", "tunnels:write", "chat.basic"],
          removed: ["audit:read", "tunnels:release"],
          unchanged: ["tokens:read"],
          skipped: [],
          previewHash: `hash-${index + 1}`,
          ...(body.confirmed ? { applied: true } : {}),
        })),
      });
    }
    if (p === "/api/admin/permission-templates/tpl-1" && method === "PUT") {
      const body = JSON.parse(request.postData() ?? "{}");
      return json(route, { template: { ...TEMPLATES[0], ...body } });
    }
    if (p === "/api/capabilities/catalog") return json(route, CATALOG);
    if (p.startsWith("/api/admin/accounts")) return json(route, ACCOUNTS);
    if (p.startsWith("/api/admin/customers")) return json(route, CUSTOMERS);
    if (p.startsWith("/api/admin/orgs")) return json(route, ORGS);
    if (p === "/api/admin/oauth/clients" && method === "GET") {
      return json(route, { total: OIDC_CLIENTS.length, items: OIDC_CLIENTS });
    }
    if (p === "/api/domains/ram-accounts" && method === "GET") return json(route, { items: DOMAINS_RAM });
    if (p === "/api/domains/channels" && method === "GET") return json(route, { items: [DOMAINS_CHANNEL] });
    if (p === "/api/domains" && method === "GET") {
      return json(route, { items: DOMAINS, total: DOMAINS.length, page: 1, pageSize: 50 });
    }
    if (/^\/api\/domains\/[^/]+\/records$/.test(p) && method === "GET") {
      return json(route, { items: DNS_RECORDS, total: DNS_RECORDS.length, page: 1, pageSize: 50 });
    }
    if (p === "/api/aliyun-ram/accounts" && method === "GET") {
      return json(route, { items: state.aliyunRam ?? ALIYUN_RAM });
    }
    if (p === "/api/sms/groups" && method === "GET") return json(route, { items: [SMS_GROUP], total: 1 });
    if (p === "/api/sms/groups/g-1/templates") return json(route, { items: [SMS_TEMPLATE] });
    if (p === "/api/sms/groups/g-1/channels") return json(route, { items: [SMS_CHANNEL] });
    if (p === "/api/sms/groups/g-1/signatures") return json(route, { items: [SMS_SIGNATURE] });
    if (p.startsWith("/api/sms/groups/g-1/messages") || p.startsWith("/api/sms/messages")) {
      return json(route, { items: [], total: 0, page: 1, pageSize: 20 });
    }
    if (p === "/api/sms/usage") return json(route, SMS_USAGE);
    if (p === "/api/sms/ram-accounts") return json(route, { items: SMS_RAM_ACCOUNTS });
    if (p === "/api/admin/invite-registrations" && method === "GET") return json(route, INVITES);
    if (p === "/api/pay/apps" && method === "GET") return json(route, { items: [PAY_APP], total: 1 });
    if (p === "/api/pay/channels" && method === "GET") return json(route, { items: [PAY_CHANNEL], total: 1 });
    if (p === "/api/pay/products" && method === "GET") return json(route, { items: [PAY_PRODUCT], total: 1, limit: 20, offset: 0 });
    if (p === "/api/pay/orders" && method === "GET") return json(route, { items: [PAY_ORDER], total: 1, limit: 20, offset: 0 });
    if (p === "/api/pay/notifications" && method === "GET") return json(route, { items: [] });
    if (p === "/api/pay/system/status" && method === "GET") {
      return json(route, { status: "ok", db: "ok", summary: { apps: 1, channels: 1, assignedApps: 0, openOrdersSampled: 1 }, time: "2026-12-21T10:00:00.000Z" });
    }
    if (p === "/api/pay/stats/orders") {
      if (url.searchParams.get("bucket") !== "day") {
        return json(route, { summary: { created: 3, confirmed: 1, unpaid: 1, disputed: 1 } });
      }
      return json(route, {
        summary: { created: 3, confirmed: 1, unpaid: 1, disputed: 1 },
        series: [{ day: "2026-12-21", created: 3, confirmed: 1, unpaid: 1, disputed: 1 }],
      });
    }
    if (p === "/api/pay/events/stream") {
      return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": keep-alive\n\n" });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${p}` }, 404);
  };
}

/** 等最上层 dialog 的几何稳定（data-open 动画 100ms 结束）再采样/截图。 */
async function waitForStableDialog(page, dialog) {
  await dialog.waitFor({ timeout: 10_000 });
  let previous = null;
  for (let i = 0; i < 40; i += 1) {
    const box = await dialog.evaluate((root) => {
      const rect = root.getBoundingClientRect();
      const style = window.getComputedStyle(root);
      return {
        x: Math.round(rect.x * 100),
        y: Math.round(rect.y * 100),
        w: Math.round(rect.width * 100),
        h: Math.round(rect.height * 100),
        opacity: style.opacity,
        transform: style.transform,
      };
    });
    const stable =
      previous !== null &&
      box.x === previous.x &&
      box.y === previous.y &&
      box.w === previous.w &&
      box.h === previous.h &&
      box.opacity === "1" &&
      box.transform === "none";
    if (stable) return;
    previous = box;
    await page.waitForTimeout(60);
  }
}

/** 采样对话框的三段真实几何与滚动语义；before/after 用同一口径（before 没有 DialogBody 以整框滚动回退）。 */
async function sampleDialog(dialog) {
  return dialog.evaluate((root) => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const dialogEl = root.matches('[role="dialog"]') ? root : root.closest('[role="dialog"]');
    const content =
      dialogEl?.matches('[data-slot="dialog-content"]')
        ? dialogEl
        : dialogEl?.querySelector('[data-slot="dialog-content"]') ?? dialogEl;
    if (!content) return { error: "no-dialog-content" };
    const rect = (el) => {
      if (!el) return null;
      const r = el.getBoundingClientRect();
      return { top: Math.round(r.top), bottom: Math.round(r.bottom), left: Math.round(r.left), right: Math.round(r.right), width: Math.round(r.width), height: Math.round(r.height) };
    };
    const header = content.querySelector('[data-slot="dialog-header"]');
    const body = content.querySelector('[data-slot="dialog-body"]');
    const footer = content.querySelector('[data-slot="dialog-footer"]');
    const contentRect = rect(content);
    const headerRect = rect(header);
    const bodyRect = rect(body);
    const footerRect = rect(footer);
    const viewportH = window.innerHeight;
    const viewportW = window.innerWidth;

    /* 视觉内距：header 内最后一个可见元素（标题/描述）底 → 内容区首个可见内容顶（含 body 内距）。 */
    const visibleLeafBottom = (el) => {
      if (!el) return null;
      const children = Array.from(el.children).filter((child) => {
        const r = child.getBoundingClientRect();
        return r.width > 0 && r.height > 0;
      });
      if (children.length === 0) return el.getBoundingClientRect().bottom;
      return Math.max(...children.map((child) => child.getBoundingClientRect().bottom));
    };
    const headerContentBottom = header ? visibleLeafBottom(header) : null;
    let firstContent = body;
    if (!firstContent) {
      const children = Array.from(content.children).filter(
        (el) => !el.matches('[data-slot="dialog-header"], [data-slot="dialog-close"], [data-slot="dialog-footer"]'),
      );
      firstContent = children[0] ?? null;
    }
    let contentFirstTop = null;
    if (firstContent) {
      const firstKids = Array.from(firstContent.children).filter((el) => {
        const r = el.getBoundingClientRect();
        return r.width > 0 && r.height > 0;
      });
      if (firstKids.length > 0) {
        contentFirstTop = Math.min(...firstKids.map((el) => el.getBoundingClientRect().top));
      } else {
        const style = getComputedStyle(firstContent);
        contentFirstTop = firstContent.getBoundingClientRect().top + Number.parseFloat(style.paddingTop || "0");
      }
    }
    const headerGap = headerContentBottom !== null && contentFirstTop !== null ? Math.max(0, Math.round(contentFirstTop - headerContentBottom)) : null;

    /* 真实滚动容器（按计算样式 overflow-y：auto/scroll）。 */
    const all = [content, ...Array.from(content.querySelectorAll("*"))].filter((el) => {
      const style = getComputedStyle(el);
      if (style.overflowY !== "auto" && style.overflowY !== "scroll") return false;
      const r = el.getBoundingClientRect();
      return r.width > 0 && r.height > 0;
    });
    const scrollInfo = all.map((el) => {
      const style = getComputedStyle(el);
      return {
        slot: el.getAttribute("data-slot") ?? el.tagName.toLowerCase(),
        overflowY: style.overflowY,
        scrollHeight: el.scrollHeight,
        clientHeight: el.clientHeight,
        scrollableNow: el.scrollHeight > el.clientHeight + 1,
      };
    });
    const findScroll = (slot) => scrollInfo.find((s) => s.slot === slot) ?? null;
    const bodyScroll = findScroll("dialog-body");
    const stepsContentScroll = findScroll("steps-content");
    const contentScroll = findScroll("dialog-content");
    const pickerScroll = all.find((el) => el.closest('[data-slot="permission-picker-shell"]'));
    const pickerScrollInfo = pickerScroll
      ? { slot: pickerScroll.getAttribute("data-slot") ?? "picker", scrollHeight: pickerScroll.scrollHeight, clientHeight: pickerScroll.clientHeight, scrollableNow: pickerScroll.scrollHeight > pickerScroll.clientHeight + 1 }
      : null;

    const bodyScrollable = Boolean(bodyScroll && bodyScroll.overflowY === "auto" && bodyRow(body));
    function bodyRow(el) {
      return el.getAttribute("data-scrollable") !== "false";
    }
    const stepsContentScrollable = Boolean(stepsContentScroll && stepsContentScroll.overflowY === "auto");
    const wholeDialogScrollable = Boolean(contentScroll && contentScroll.overflowY === "auto");
    /* 主滚动容器：dialog-body（可滚动时）→ steps-content → 双栏内 permission-picker / 左列表 → dialog-content（before 整框滚动）。 */
    let primaryScroller = null;
    if (bodyScrollable) primaryScroller = "dialog-body";
    else if (stepsContentScrollable) primaryScroller = "steps-content";
    else if (pickerScrollInfo?.scrollableNow) primaryScroller = "permission-picker";
    else if (wholeDialogScrollable) primaryScroller = "dialog-content";
    const innerScrollableSlots = scrollInfo
      .filter((item) => item.slot !== "dialog-content" && item.slot !== "dialog-body" && item.slot !== "steps-content")
      .map((item) => item.slot);
    const dualPaneScroll = !bodyScrollable && innerScrollableSlots.length > 0 && content.className.includes("md:flex-row");

    const visibleInViewport = (r) => Boolean(r && r.width > 0 && r.height > 0) && r.left >= -1 && r.right <= viewportW + 1 && r.top >= -1 && r.bottom <= viewportH + 1;
    const footerVisible = footer ? visibleInViewport(footerRect) : null;
    const headerVisible = visibleInViewport(headerRect);

    const footerNoNegativeMargin = footer ? !footer.className.includes("-mx-4") && !footer.className.includes("-mb-4") : null;
    const footerFixedClass = footer ? !!footer.className.includes("shrink-0") : null;
    const headerShrink0 = header ? !!header.className.includes("shrink-0") : false;
    const headerPadding = header ? /px-4/.test(header.className) && /pt-4/.test(header.className) && /pb-2/.test(header.className) : false;
    const footerOfficialStyle = footer ? /border-t/.test(footer.className) && /bg-muted\/50/.test(footer.className) && /p-4/.test(footer.className) : null;

    const stepsRoot = content.querySelector('[data-slot="steps"]');
    const steps = Array.from(content.querySelectorAll('[data-slot="step"]'));
    const stepsContent = content.querySelector('[data-slot="steps-content"]');
    const footerButtons = footer ? Array.from(footer.querySelectorAll("button")) : [];
    const footerButtonMinHeight = footerButtons.length ? Math.min(...footerButtons.map((b) => b.getBoundingClientRect().height)) : null;
    const closeButton = content.querySelector('[data-slot="dialog-close"]');
    const closeButtonMinSize = closeButton ? Math.round(Math.min(closeButton.getBoundingClientRect().width, closeButton.getBoundingClientRect().height)) : null;

    return {
      title: normalize(content.querySelector('[data-slot="dialog-title"]')?.textContent),
      dialogContentClass: content.className,
      dataLayout: content.getAttribute("data-layout") ?? "default",
      hasDialogBody: Boolean(body),
      dataScrollableAttr: body ? body.getAttribute("data-scrollable") : null,
      hasDialogFooter: Boolean(footer),
      headerRect,
      bodyRect,
      footerRect,
      contentRect,
      headerGap,
      headerVisible,
      footerVisible,
      dialogOverflowOk: content.scrollWidth <= content.clientWidth + 1 && (dialogEl ? dialogEl.scrollWidth <= dialogEl.clientWidth + 1 : true),
      dialogFitsViewport: contentRect ? contentRect.top >= -1 && contentRect.bottom <= viewportH + 1 && contentRect.left >= -1 && contentRect.right <= viewportW + 1 : false,
      bodyScrollable,
      stepsContentScrollable,
      wholeDialogScrollable,
      primaryScroller,
      dualPaneScroll,
      innerScrollableSlots,
      bodyScroll,
      stepsContentScroll,
      contentScroll,
      pickerScrollInfo,
      scrollContainerSlots: scrollInfo.map((s) => s.slot),
      stepsCount: steps.length,
      stepsVariant: stepsRoot ? stepsRoot.getAttribute("data-variant") : null,
      stepsContentOverflowY: stepsContent ? getComputedStyle(stepsContent).overflowY : null,
      footerNoNegativeMargin,
      footerFixedClass,
      footerOfficialStyle,
      headerShrink0,
      headerPadding,
      footerButtonCount: footerButtons.length,
      footerButtonMinHeight,
      closeButtonMinSize,
    };
  });
}

/** 把真实滚动区滚到底再采样 header/footer 几何（滚动后仍固定与否）。 */
async function sampleAfterScroll(dialog) {
  return dialog.evaluate((root) => {
    const content = root.matches('[data-slot="dialog-content"]')
      ? root
      : root.closest('[data-slot="dialog-content"]') ?? root.querySelector('[data-slot="dialog-content"]');
    if (!content) return { scrollMoved: false };
    const body = content.querySelector('[data-slot="dialog-body"]');
    const stepsContent = content.querySelector('[data-slot="steps-content"]');
    const styleOverflow = (el) => (el ? getComputedStyle(el).overflowY : null);
    let scroller = null;
    if (body && body.getAttribute("data-scrollable") !== "false" && styleOverflow(body) === "auto") scroller = body;
    else if (stepsContent && styleOverflow(stepsContent) === "auto") scroller = stepsContent;
    else if (styleOverflow(content) === "auto") scroller = content;
    else {
      const candidates = Array.from(content.querySelectorAll("*")).filter((el) => {
        const o = styleOverflow(el);
        return (o === "auto" || o === "scroll") && el.scrollHeight > el.clientHeight + 1;
      });
      scroller = candidates[0] ?? null;
    }
    const header = content.querySelector('[data-slot="dialog-header"]');
    const footer = content.querySelector('[data-slot="dialog-footer"]');
    if (!scroller) return { scrollMoved: false, scrollerSlot: null };
    const beforeScrollTop = scroller.scrollTop;
    const headerTopBefore = header ? Math.round(header.getBoundingClientRect().top) : null;
    const footerBottomBefore = footer ? Math.round(footer.getBoundingClientRect().bottom) : null;
    scroller.scrollTop = scroller.scrollHeight;
    const movedTo = scroller.scrollTop;
    const scrollMoved = movedTo > beforeScrollTop + 1;
    const hr = header?.getBoundingClientRect();
    const fr = footer?.getBoundingClientRect();
    const viewportH = window.innerHeight;
    const viewportW = window.innerWidth;
    const visible = (r) => Boolean(r && r.width > 0 && r.height > 0) && r.left >= -1 && r.right <= viewportW + 1 && r.top >= -1 && r.bottom <= viewportH + 1;
    const result = {
      scrollMoved,
      scrollerSlot: scroller.getAttribute("data-slot") ?? scroller.tagName.toLowerCase(),
      scrollerScrollTop: Math.round(movedTo),
      scrollerMaxScroll: Math.round(scroller.scrollHeight - scroller.clientHeight),
      headerTopBefore,
      footerBottomBefore,
      headerTopAfterScroll: hr ? Math.round(hr.top) : null,
      footerBottomAfterScroll: fr ? Math.round(fr.bottom) : null,
      headerVisibleAfterScroll: visible(hr),
      footerVisibleAfterScroll: visible(fr),
    };
    scroller.scrollTop = beforeScrollTop;
    return result;
  });
}

// —— 代表对话框（8 个状态，before/after 共用同一交互路径）——

async function gotoReady(page, route, readyText) {
  await page.goto(`${baseUrl}${route}`, { waitUntil: "domcontentloaded" });
  await page.getByText(readyText).filter({ visible: true }).first().waitFor({ timeout: 15_000 });
}

async function openPermissionEdit(page) {
  await gotoReady(page, "/permission-templates", "客户默认");
  await page.getByRole("button", { name: "模板 客户默认 的更多操作" }).click();
  await page.getByRole("menuitem", { name: /编辑模板/ }).click();
  const dialog = page.getByRole("dialog", { name: /编辑模板「客户默认」/ });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("模板名称").waitFor({ timeout: 10_000 });
  return dialog;
}

async function openPermissionApply(page) {
  await gotoReady(page, "/permission-templates", "客户默认");
  await page.getByRole("button", { name: "模板 客户默认 的更多操作" }).click();
  await page.getByRole("menuitem", { name: /套用模板/ }).click();
  const dialog = page.getByRole("dialog", { name: /套用模板「客户默认」/ });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByRole("checkbox", { name: /选择 林晓/ }).waitFor({ timeout: 10_000 });
  return dialog;
}

async function openOidcCreate(page) {
  await gotoReady(page, "/oauth-clients", "Echo Web");
  await page.getByRole("button", { name: "注册应用" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("client_id").waitFor({ timeout: 10_000 });
  await dialog.getByLabel("client_id").fill("echo-web-2");
  await dialog.getByLabel("展示名").fill("Echo Web 2");
  await dialog.getByRole("button", { name: /下一步/ }).click();
  await dialog.getByLabel("回调地址").waitFor({ timeout: 10_000 });
  return dialog;
}

async function openDomainRecord(page) {
  await gotoReady(page, "/domains", "example.com");
  await page.getByRole("button", { name: "新建记录" }).first().waitFor({ timeout: 10_000 });
  await page.getByRole("button", { name: "新建记录" }).first().click();
  const dialog = page.getByRole("dialog", { name: /新建解析记录/ });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("主机记录").waitFor({ timeout: 10_000 });
  return dialog;
}

async function openAliyunRam(page) {
  await gotoReady(page, "/aliyun-ram", "短信主账号");
  await page.getByRole("button", { name: /新增账户/ }).first().click();
  const dialog = page.getByRole("dialog", { name: /新增 RAM 账户/ });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("名称").waitFor({ timeout: 10_000 });
  return dialog;
}

async function openSmsChannel(page) {
  await gotoReady(page, "/sms", "运营短信");
  await page.getByText("【Hive】您的验证码是{{code}}，5分钟内有效。").first().waitFor({ timeout: 15_000 });
  await page.getByRole("tab", { name: /通道/ }).click();
  await page.getByRole("button", { name: /新建通道/ }).first().waitFor({ timeout: 10_000 });
  await page.getByRole("button", { name: /新建通道/ }).first().click();
  const dialog = page.getByRole("dialog", { name: /新建上游通道/ });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("通道名称").waitFor({ timeout: 10_000 });
  return dialog;
}

async function openInviteCreate(page) {
  await gotoReady(page, "/invite-registrations", "HIVE-••••-0001");
  await page.getByRole("button", { name: /创建邀请注册/ }).first().click();
  const dialog = page.getByRole("dialog", { name: /创建邀请注册/ });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("可用次数").waitFor({ timeout: 10_000 });
  return dialog;
}

async function openPayHelp(page) {
  await gotoReady(page, "/pay", "交易");
  await page.getByTestId("pay-help-open").click();
  const dialog = page.getByTestId("pay-help-dialog");
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByText("先复制提示词给 AI 浏览器助手").waitFor({ timeout: 10_000 });
  return dialog;
}

/* 强制长内容（只影响截图 fixture，不改页面行为）：让「仅 body 滚动、头脚固定」在 1440 下也可见滚动，
   以及 before 整框滚动时把 header/footer 滚出视口。 */
const LONG_TEXT = Array.from({ length: 26 }, (_, index) => `第 ${index + 1} 项：长内容滚动压力样本 —— 仅内容区滚动，标题与页脚保持固定。`).join("\n");

const STATES = [
  { name: "permission-edit", path: "/permission-templates", label: "权限模板 · 编辑模板（长表单）", open: openPermissionEdit, expectTitle: /编辑模板「客户默认」/ },
  { name: "permission-apply", path: "/permission-templates", label: "权限模板 · 套用模板（Steps 3 步）", open: openPermissionApply, expectTitle: /套用模板「客户默认」/ },
  { name: "oidc-create", path: "/oauth-clients", label: "OIDC 应用 · 注册向导（Steps 2 步，步骤 2）", open: openOidcCreate, expectTitle: /注册 OIDC 应用/ },
  { name: "domain-record", path: "/domains", label: "域名管理 · 新建解析记录（表单）", open: openDomainRecord, expectTitle: /新建解析记录/ },
  { name: "aliyun-ram", path: "/aliyun-ram", label: "阿里云 RAM · 新增账户（表单）", open: openAliyunRam, expectTitle: /新增 RAM 账户/ },
  { name: "sms-channel", path: "/sms", label: "短信服务 · 新建上游通道（表单）", open: openSmsChannel, expectTitle: /新建上游通道/ },
  { name: "invite-create", path: "/invite-registrations", label: "邀请注册 · 创建邀请（双栏 + 权限选择器）", open: openInviteCreate, expectTitle: /创建邀请注册/ },
  { name: "pay-help", path: "/pay", label: "交易 · 使用帮助（长文档）", open: openPayHelp, expectTitle: /PAY 使用帮助/ },
];

const MATRIX = [
  { viewport: { label: "1440", width: 1440, height: 900 }, theme: "dark" },
  { viewport: { label: "1440", width: 1440, height: 900 }, theme: "light" },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark" },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "light" },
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
  for (const cell of MATRIX) {
    for (const state of STATES) {
      const context = await browser.newContext({
        viewport: { width: cell.viewport.width, height: cell.viewport.height },
        colorScheme: cell.theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, cell.theme);
      await context.route("**/api/**", mockHandler({}));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        const dialog = await state.open(page);
        if (state.name === "permission-edit") {
          await dialog.getByLabel("说明").fill(LONG_TEXT.repeat(4));
        }
        if (state.name === "domain-record") {
          await dialog.getByLabel("记录值").fill("v=DKIM1; k=rsa; " + "p=" + "A".repeat(2400));
        }
        if (state.name === "sms-channel") {
          await dialog.getByLabel("通道名称").fill("备用通道（长内容滚动样本）" + "·".repeat(40));
        }
        if (state.name === "aliyun-ram") {
          await dialog.getByLabel("描述（可选）").fill(LONG_TEXT);
        }
        if (state.name === "oidc-create") {
          const scopeBox = dialog.locator("label").filter({ hasText: /^offline_access$/ }).locator('[role="checkbox"]');
          if (await scopeBox.count()) await scopeBox.first().click().catch(() => undefined);
          await dialog.getByLabel("回调地址").fill(LONG_TEXT.split("\n").slice(0, 6).join("\n"));
        }
        if (state.name === "permission-apply") {
          await dialog.getByRole("checkbox", { name: /选择 林晓/ }).first().click().catch(() => undefined);
          await dialog.getByRole("button", { name: "预览差异" }).click().catch(() => undefined);
          await dialog.getByText("预览标识：").waitFor({ timeout: 5_000 }).catch(() => undefined);
        }
        /* 交互（填长文本/勾选）可能把内部滚动区滚离顶部；截图与采样前复位到顶部，
           使「初始态 gap / 头脚可见」口径一致（滚动固定性由 sampleAfterScroll 单独验证）。 */
        await dialog.evaluate((root) => {
          const content = root.matches('[data-slot="dialog-content"]')
            ? root
            : root.closest('[data-slot="dialog-content"]') ?? root.querySelector('[data-slot="dialog-content"]');
          if (!content) return;
          for (const el of [content, ...Array.from(content.querySelectorAll("*"))]) {
            const style = getComputedStyle(el);
            if ((style.overflowY === "auto" || style.overflowY === "scroll") && el.scrollTop !== 0) el.scrollTop = 0;
          }
        });
        await waitForStableDialog(page, dialog);
        const sampled = await sampleDialog(dialog);
        const afterScroll = await sampleAfterScroll(dialog);
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        const overflowOk = overflow.doc <= overflow.win;
        const narrow = cell.viewport.width < 768;
        const touchOk = narrow
          ? (sampled.closeButtonMinSize ?? 0) >= 44 &&
            (sampled.footerButtonMinHeight === null || sampled.footerButtonMinHeight >= 44)
          : null;
        if (!overflowOk) failures.push(`${state.name}@${cell.viewport.label}/${cell.theme} 页面横向溢出 ${overflow.doc}>${overflow.win}`);
        if (pageErrors.length > 0) failures.push(`${state.name}@${cell.viewport.label}/${cell.theme} pageerror: ${pageErrors[0]}`);
        if (sampled.error) failures.push(`${state.name}@${cell.viewport.label}/${cell.theme} 采样失败 ${sampled.error}`);
        const fileName = `${state.name}__${cell.viewport.label}__${cell.theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: false });
        entries.push({
          set: shotSet,
          state: state.name,
          path: state.path,
          expectTitle: String(state.expectTitle),
          viewport: cell.viewport.label,
          theme: cell.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          ...sampled,
          afterScroll,
          touchOk,
          note: state.label,
        });
        console.log(`[shot] ${shotSet}/${fileName}`);
      } catch (error) {
        failures.push(`${state.name}@${cell.viewport.label}/${cell.theme} 截图失败: ${error instanceof Error ? error.message : error}`);
        console.error(`[fail] ${state.name}@${cell.viewport.label}/${cell.theme}`, error);
      } finally {
        await context.close();
      }
    }
  }
} finally {
  await browser.close();
}

// 合并 manifest（保留另一组的结果）
const manifestPath = path.join(outRoot, "manifest.json");
let previous = {};
try {
  previous = JSON.parse(await readFile(manifestPath, "utf8"));
} catch {
  // 首次运行
}
/* 提交绑定元数据：本工作树当前 HEAD 与 merge-base(origin/main)，报告据此核对「截图对应哪个提交」。 */
const gitCmd = (cmd) => {
  try {
    return execSync(`git -C ${worktreeRoot} ${cmd}`, { encoding: "utf8" }).trim();
  } catch {
    return null;
  }
};
const headShort = (gitCmd("rev-parse HEAD") ?? "").slice(0, 8) || previous.head || null;
const baseShort = (gitCmd("merge-base HEAD origin/main") ?? "").slice(0, 8) || previous.base || null;
const worktreeClean = gitCmd("status --porcelain") === "";
/* 被截图服务实际运行的提交：after 默认本工作树 HEAD；before 传 SHOT_REF=基线提交（如 origin/main）。 */
const servedRef = process.env.SHOT_REF ? process.env.SHOT_REF.slice(0, 8) : (shotSet === "before" ? baseShort : headShort);
for (const entry of entries) entry.gitHead = servedRef;
const sets = { ...previous.sets, [shotSet]: entries };
const setBinding = {
  ...(previous.setBinding ?? {}),
  [shotSet]: { head: servedRef, base: baseShort, cleanWorktree: worktreeClean, generatedAt: new Date().toISOString() },
};
/* 顶层绑定以 after（本分支最终提交）为准；先跑 after 再复用/重跑 before 时保留 after 的 head。 */
const topHead = shotSet === "after" ? headShort : (previous.head ?? headShort);
const topBase = baseShort ?? previous.base ?? null;
const topClean = shotSet === "after" ? worktreeClean : (previous.cleanWorktree ?? worktreeClean);
await writeFile(
  manifestPath,
  JSON.stringify(
    {
      page: "/permission-templates · /oauth-clients · /domains · /aliyun-ram · /sms · /invite-registrations · /pay（Dialog 三段标准布局代表对话框）",
      change: "feat-hive-dialog-layout-standard",
      baseUrl,
      generatedAt: new Date().toISOString(),
      head: topHead,
      base: topBase,
      cleanWorktree: topClean,
      setBinding,
      sets,
      entries: Object.values(sets).flat(),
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
