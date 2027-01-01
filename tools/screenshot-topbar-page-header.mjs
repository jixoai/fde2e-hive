/**
 * 顶栏页面身份整合（change feat-hive-topbar-page-header）截图矩阵
 *
 * 用法（两棵 worktree 各自起 dev server）：
 *   本分支 after：hive 15434 / accounts 15436（VITE_ENTRY=accounts）
 *   before（origin/main e1cbd33e）：hive 15435 / accounts 15436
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
  "skills:read", "skills:manage", "bugtracker:read", "bugtracker:triage", "bugtracker:manage",
  "contact:read", "contact:write", "contact:manage",
  "sms:read", "sms:write", "sms:send", "sms:admin",
  "dive:read", "dive:write", "models:read", "models:write",
  "tokenapi:read",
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
const DOMAINS_DOMAINS = [
  { domainName: "example.com", domainId: "d-1", channelId: "ch-1", channelName: "主域名通道" },
];
const DOMAINS_RECORDS = [
  { recordId: "r-1", domainName: "example.com", rr: "www", type: "A", value: "203.0.113.10", ttl: 600, priority: 0, line: "default", status: "ENABLE" },
  { recordId: "r-2", domainName: "example.com", rr: "@", type: "MX", value: "10 mail.example.com", ttl: 600, priority: 10, line: "default", status: "ENABLE" },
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
const SMS_SIGNATURE = {
  id: "s-1", groupId: "g-1", name: "Hive", provider: "aliyun", status: "submitted", notes: "",
  createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z",
};
const SMS_TEMPLATE = {
  id: "t-1", groupId: "g-1", name: "登录验证码", description: "", category: "otp",
  content: "【Hive】您的验证码是{{code}}，5分钟内有效。",
  variables: [{ key: "code", required: true, maxLength: 6 }],
  status: "approved", providerRefs: { aliyun: { templateCode: "SMS_1" } }, version: 1,
  createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z",
};
const SMS_RAM_ACCOUNTS = [
  { id: "ram-1", name: "短信主账号", description: "运营与通知共用", accessKeyIdMask: "AKID••••7890", status: "active" },
];
const SMS_USAGE = {
  summary: { total: 46, sent: 0, delivered: 44, failed: 1, deliveryFailed: 1, segments: 48 },
  items: [],
  series: [{ day: "2026-12-28", total: 46, sent: 0, delivered: 44, failed: 1, deliveryFailed: 1, segments: 48 }],
};

const RAM_ACCOUNT = {
  id: "ram-1", name: "短信主账号", description: "运营与通知短信共用", accessKeyIdMask: "LTAI••••••••7X2Q",
  secretsConfigured: true, status: "active",
  usedBy: [{ service: "sms", resource: "channel", count: 2 }, { service: "domain", resource: "channel", count: 1 }],
  usageCount: 3, lastCheckedAt: "2026-12-28T08:00:00.000Z", lastCheckOk: true,
  createdAt: "2026-12-20T08:00:00.000Z", updatedAt: "2026-12-28T08:00:00.000Z",
};
const RAM_ACCOUNTS = [RAM_ACCOUNT, { ...RAM_ACCOUNT, id: "ram-2", name: "备用账号", description: "灰度与灾备", accessKeyIdMask: "LTAI••••••••3K9P", usedBy: [], usageCount: 0, status: "disabled", lastCheckOk: false }];

const AUDIT_EVENTS = [
  { id: "101", type: "login.ok", actor: { id: "user-1", username: "alice" }, ip: "203.0.113.7", meta: { fqdn: "app-alice.site.fde2e.com" }, createdAt: "2026-11-09T08:30:00.000Z" },
  { id: "102", type: "capability.grant", actor: { id: "user-2", username: "bob" }, ip: "198.51.100.4", meta: { capability: "tunnels:read" }, createdAt: "2026-11-09T08:20:00.000Z" },
];

const CONTACT_SUBMISSIONS = [
  {
    id: "c-personal", source: "form", company: "小王", industry: "个人联系", contactName: "小王",
    contact: "wxid_xiaowang", status: "new", createdAt: "2026-12-17T08:00:00.000Z",
    payload: { openA: "想了解你们的服务。\n预算大概五万。", openB: "page=contact-personal;mode=personal", profileCompany: "一家小公司", profileRole: "产品经理", profileIndustry: "SaaS" },
  },
  {
    id: "c-enterprise", source: "form", company: "起点鞋业", industry: "供应链电商", contactName: "张三",
    contact: "wxid_zhangsan", status: "reached", createdAt: "2026-12-16T08:00:00.000Z",
    payload: { openA: "企业管理诊断摘要", depts: [{ name: "财务部", headcount: 3 }, { name: "销售部", headcount: 0 }], painPoints: [{ task: "核算考勤", freq: "每周", hours: "3" }], humanReview: "工资表必须人工复核", expectation: "希望考勤与工资自动化" },
  },
];

const SKILL_NAME = "xiaohongshu/xhs-task-cards";
const SKILL_CARD = {
  name: SKILL_NAME, version: "2.14.0",
  description: "把一段发布说明拆成小红书任务卡，并保留来源与指纹以便校验。",
  deliveryClass: "t1-push", tags: { domains: ["xiaohongshu.com"], app_ids: [], intents: ["content"] },
  license: "MIT", lineage: { origin_peer: "skills.fde2e.com", distilled_from: "xhs@2.13.4", chain: [] },
  contentHash: `v2:${"a".repeat(64)}`,
  exec: { has_scripts: true, deps: [], scanned: { status: "pass", ts: "2026-11-11T10:00:00Z" } },
  state: "published", updatedAt: "2026-11-12T09:15:00Z",
};

const BUGSINK_PROJECT = { id: 7, slug: "omni-web", name: "Omni Web", visibility: "private", digestedEventCount: 1234, storedEventCount: 1200 };
const BUGSINK_DETAIL = {
  issue: {
    id: "8f14e45f-ea2c-4f3a-9bb6-1c1a5e7d0001", friendlyId: "OMNI-WEB-8", projectId: 7, digestOrder: 8,
    type: "TypeError", value: "Cannot read properties of undefined (reading 'session')",
    transaction: "GET /api/agent/session?workspace=omni-prod&region=cn-hangzhou&trace=9f2c41a8d07b",
    digestedEventCount: 42, storedEventCount: 40,
    firstSeen: "2026-11-10T02:00:00Z", lastSeen: "2026-11-12T03:00:00Z",
    isResolved: false, isResolvedUnconditionally: false, isResolvedByNextRelease: false, isMuted: false,
    unmuteAfter: null, fixedAt: [], eventsAt: ["v1.4.0", "v1.5.0"],
  },
  stacktraceMd: "TypeError: Cannot read properties of undefined (reading 'session')\n    at getSession (/app/src/session.ts:42:11)\n    at handler (/app/src/routes/agent.ts:88:5)",
  tags: [{ key: "environment", value: "production", count: 42 }, { key: "url", value: "https://omni.example.com/agent", count: 40 }],
  tagsDegraded: false, stacktraceDegraded: false,
};
const BUGSINK_EVENTS_PAGE = { items: [{ id: "evt-1", eventId: "9f2c41a8d07b", issueId: BUGSINK_DETAIL.issue.id, projectId: 7, grouping: 1, timestamp: "2026-11-12T03:00:00Z", ingestedAt: "2026-11-12T03:00:01Z", digestedAt: "2026-11-12T03:00:02Z", digestOrder: 42 }], nextCursor: "", hasMore: false };
const BUGSINK_HISTORY_PAGE = { items: [{ id: 1, kind: "created", timestamp: "2026-11-10T02:00:00Z", comment: "", userDisplayName: null, triggeringEvent: null, metadata: {} }], nextCursor: "", hasMore: false };

const MAIL_ME = {
  id: "mb-1", address: "chenyu@fde2e.com", localPart: "chenyu", domain: "fde2e.com", ownerType: "account",
  ownerAccountId: "acct-admin", ownerUsername: "hiveadmin", ownerDisplayName: "陈屿", displayName: "陈屿",
  status: "active", quotaBytes: 512 * 1024 * 1024, usedBytes: 12 * 1024 * 1024,
  passwordSetAt: "2026-12-01T08:00:00.000Z", createdAt: "2026-12-01T07:00:00.000Z",
  webmailUrl: "https://mail.fde2e.com",
  client: { imapHost: "mail.fde2e.com", imapPort: 993, imapSecure: true, smtpHost: "mail.fde2e.com", smtpPort: 465, smtpSecure: true, submissionPort: 587, username: "chenyu@fde2e.com" },
  aliases: [{ id: "alias-1", address: "hello@fde2e.com", status: "active", createdAt: "2026-12-01T07:00:00.000Z" }],
};

const TOKENS = [
  { id: "tk-1", name: "CI 部署", start: "hive_ci", scopes: ["domains:read", "tokens:read"], expiresAt: "2027-02-01T00:00:00.000Z", createdAt: "2026-11-01T10:00:00.000Z", lastRequest: null },
  { id: "tk-2", name: "旧脚本", start: "hive_old", scopes: ["account:read"], expiresAt: "2026-01-01T00:00:00.000Z", createdAt: "2025-12-01T10:00:00.000Z", lastRequest: "2025-12-15T08:30:00.000Z" },
];

const INVITES = [
  { id: "i1", code: "HIVE-AAAA-0001", status: "active", maxUses: 1, usedCount: 0, expiresAt: "2027-12-01T00:00:00.000Z", createdAt: "2026-12-01T00:00:00.000Z", note: "运营同事", grants: [] },
  { id: "i2", code: "HIVE-BBBB-0002", status: "revoked", maxUses: 1, usedCount: 0, expiresAt: null, revokedAt: "2026-11-02T00:00:00.000Z", createdAt: "2026-11-01T00:00:00.000Z", note: null, grants: [] },
];

const ME_ORDERS = {
  items: [
    { id: "ro-1", productId: "prod-1", productName: "100 积分", productCategory: "chat-points", creditsCents: 10000, priceCents: 1000, requestedCents: 1000, payableCents: 999, tailCents: -1, status: "pending", createdAt: "2026-12-31T06:08:00.000Z", expiresAt: "2027-01-01T23:00:00.000Z", checkoutUrl: "https://pay.fde2e.com/checkout/ct_9f2a1c7b2e4d6a90b3c1", canCancel: true, canPay: true },
  ],
  total: 1, limit: 20, offset: 0,
};

const SETTINGS_AUTH = { registrationMode: "open", initialPasswordTtlHours: 72 };


function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

const CHAT_MODELS = [
  { id: "auto/deepseek-v4.1-flash", displayName: "DeepSeek V4.1 Flash", thinkingEffort: "high", maxContextTokens: 128000, temperature: 0.2, thinkingBudgetTokens: 4096 },
];
const CHAT_CONFIG = {
  enabled: false,
  magpieServiceId: "11111111-2222-3333-4444-555555555555",
  magpieServiceName: "FDE2E 默认",
  baseUrl: "https://fde2e.aiweb.xin",
  showModelSelector: true,
  model: "auto/deepseek-v4.1-flash",
  models: CHAT_MODELS,
  systemPrompt: "",
  groupOverrides: { vip: { mode: "inherit", model: null, models: [] }, svip: { mode: "inherit", model: null, models: [] } },
  updatedAt: "2026-12-27T10:00:00.000Z",
  updatedBy: "admin",
};
const MAGPIE_SERVICE = { id: "11111111-2222-3333-4444-555555555555", slug: "fde2e", name: "FDE2E 默认", baseUrl: "https://fde2e.aiweb.xin", enabled: true, isDefault: true, webKeyConfigured: true, webKeyMask: "••••••••", userKeyCount: 2, createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z" };
const MAGPIE_GROUPS = [
  { key: "normal", name: "普通组", defaultBalanceCents: 0, concurrency: 4, sortOrder: 0, memberCount: 2, updatedAt: "2026-12-28T00:00:00.000Z" },
  { key: "vip", name: "VIP 组", defaultBalanceCents: 1000, concurrency: 6, sortOrder: 1, memberCount: 0, updatedAt: "2026-12-28T00:00:00.000Z" },
];
const MAGPIE_BINDINGS = [{ accountId: "acct-1", username: "alice", displayName: "Alice", serviceId: MAGPIE_SERVICE.id, serviceSlug: "fde2e", serviceName: "FDE2E 默认", baseUrl: MAGPIE_SERVICE.baseUrl, magpieKeyId: "mk-1", magpieKeyName: "hive-alice", magpieKeyMasked: "sk-magpie-key-…123456", groupKey: "normal", groupName: "普通组", concurrency: 4, balanceCents: 1000, quotasEnabled: true, usedCents: 123, remainingCents: 877, usageSyncedAt: "2026-12-30T08:15:00.000Z", createdAt: "2026-12-28T00:00:00.000Z", updatedAt: "2026-12-28T00:00:00.000Z" }];
const MAGPIE_ACCOUNTS = [{ id: "acct-1", username: "alice", displayName: "Alice", role: "user", status: "active", bound: true, groupKey: "normal", balanceCents: 1000, quotasEnabled: true, usedCents: 123, remainingCents: 877, usageSyncedAt: "2026-12-30T08:15:00.000Z" }];
const POINTS_STATS = {
  accountsTotal: 3, accountsBound: 2, totalPointsCents: 12345, transferredInCents: 20000, transferredOutCents: 7655, transactionsTotal: 4,
  series: [{ day: "2026-12-30", count: 2, inflowCents: 15000, outflowCents: 4000 }, { day: "2026-12-31", count: 3, inflowCents: 5000, outflowCents: 3655 }],
  rangeSummary: { count: 5, inflowCents: 20000, outflowCents: 7655 },
};
const POINTS_ACCOUNTS = [{ accountId: "acct-1", username: "alice", displayName: "Alice", role: "user", status: "active", groupKey: "normal", groupName: "普通组", balanceCents: 10050, transferredInCents: 20000, transferredOutCents: 9950, transactionCount: 3, updatedAt: "2026-12-28T00:00:00.000Z" }];
const POINTS_TRANSACTIONS = [{ id: "ledger-1", accountId: "acct-1", accountUsername: "alice", accountDisplayName: "Alice", deltaCents: -500, balanceAfterCents: 10050, counterpartyAccountId: "acct-2", counterpartyUsername: "bob", reason: "transfer", refId: "intent-1", memo: "测试转入", createdAt: "2026-12-28T00:00:00.000Z" }];

function mockHandler(entry, options = {}) {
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
      if (options.nonAdmin) {
        return json(route, {
          account: { ...ME, displayName: "林晓", username: "linxiao", role: "user" },
          mustChangePassword: false,
          capabilities: [{ capability: "agent-attachment:self", source: "manual", expiresAt: null }],
        });
      }
      return json(route, { account: ME, mustChangePassword: false, capabilities: CAPABILITIES });
    }
    if (p === "/api/notifications" || p === "/api/notifications/unread") return json(route, { items: [], unread: 0 });
    if (p === "/api/oauth/consents") return json(route, { items: [] });
    if (p === "/api/me/apps") return json(route, ACCOUNTS_HOME_APPS);
    if (p === "/api/me/orders") return json(route, ME_ORDERS);
    if (p === "/api/me/orgs") {
      if (entry === "accounts") {
        return json(route, { items: [{ id: "org-1", name: "远山设计", role: "owner", status: "active", seatLimit: 5, seatsUsed: 2, memberCount: 2 }] });
      }
      return json(route, { items: [], total: 0 });
    }
    if (/^\/api\/me\/orgs\/[^/]+\/members$/.test(p)) return json(route, { items: [{ accountId: "acct-admin", username: "hiveadmin", displayName: "Hive 管理员", role: "owner", status: "active", joinedAt: "2026-12-01T00:00:00.000Z" }] });
    if (/^\/api\/me\/orgs\/[^/]+\/invitations$/.test(p)) return json(route, { items: [] });
    if (/^\/api\/me\/orgs\/[^/]+\/apps$/.test(p)) return json(route, { items: [] });
    if (p === "/api/agent-attachments") return json(route, { items: [], total: 0, page: 1, pageSize: 20 });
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
    if (/^\/api\/pay\/channels\/[^/]+$/.test(p) && method === "GET") return json(route, { channel: PAY_CHANNEL });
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
    if (p === "/api/domains/ram-accounts") return json(route, { items: DOMAINS_RAM });
    if (p === "/api/domains/channels") return json(route, { items: [DOMAINS_CHANNEL] });
    if (p === "/api/domains") return json(route, { items: DOMAINS_DOMAINS, total: DOMAINS_DOMAINS.length, page: 1, pageSize: 50 });
    if (/^\/api\/domains\/[^/]+\/records$/.test(p)) {
      return json(route, { items: DOMAINS_RECORDS, total: DOMAINS_RECORDS.length, page: 1, pageSize: 50 });
    }
    if (p === "/api/sms/groups" && method === "GET") return json(route, { items: [SMS_GROUP], total: 1 });
    if (p === "/api/sms/groups/g-1/templates") return json(route, { items: [SMS_TEMPLATE] });
    if (p === "/api/sms/groups/g-1/signatures") return json(route, { items: [SMS_SIGNATURE] });
    if (p === "/api/sms/groups/g-1/channels") return json(route, { items: [SMS_CHANNEL] });
    if (p.startsWith("/api/sms/groups/g-1/messages") || p.startsWith("/api/sms/messages")) return json(route, { items: [], total: 0, page: 1, pageSize: 20 });
    if (p === "/api/sms/usage") return json(route, SMS_USAGE);
    if (p === "/api/sms/ram-accounts") return json(route, { items: SMS_RAM_ACCOUNTS });
    if (p === "/api/aliyun-ram/accounts" && method === "GET") return json(route, { items: RAM_ACCOUNTS });
    if (p === "/api/audit") return json(route, { total: AUDIT_EVENTS.length, items: AUDIT_EVENTS });
    if (p === "/api/admin/contact/submissions") {
      if (url.searchParams.get("pageSize") === "1") {
        const type = url.searchParams.get("type");
        const total = type === "personal" ? 1 : type === "company" ? 1 : 2;
        return json(route, { total, page: 1, pageSize: 1, items: [] });
      }
      return json(route, { items: CONTACT_SUBMISSIONS, total: 2, page: 1, pageSize: 20 });
    }
    if (p === "/api/admin/contact/subscriptions") return json(route, { items: [] });
    if (p === "/api/admin/contact/events") {
      return route.fulfill({ status: 200, contentType: "text/event-stream", body: ": keep-alive\n\n" });
    }
    if (p === "/api/apps/skills/catalog") return json(route, { items: [SKILL_CARD], total: 1, page: 1, pageSize: 20 });
    if (p === `/api/apps/skills/skills/${encodeURIComponent(SKILL_NAME)}`) return json(route, SKILL_CARD);
    if (p === `/api/apps/skills/skills/${encodeURIComponent(SKILL_NAME)}/content`) {
      return json(route, { name: SKILL_NAME, version: SKILL_CARD.version, content: "# 小红书任务卡\n\n把发布说明拆成卡。", contentHash: SKILL_CARD.contentHash });
    }
    if (p === `/api/apps/skills/skills/${encodeURIComponent(SKILL_NAME)}/files`) {
      return json(route, { entries: [{ path: "SKILL.md", type: "file", size: 3600 }, { path: "references", type: "directory", size: 0 }, { path: "references/notes.md", type: "file", size: 2100 }] });
    }
    if (p === "/api/apps/bugsink/projects") return json(route, { items: [BUGSINK_PROJECT] });
    if (p === "/api/apps/bugsink/issues") {
      return json(route, { items: [BUGSINK_DETAIL.issue], nextCursor: "", hasMore: false });
    }
    if (p === "/api/apps/bugsink/issues/OMNI-WEB-8") return json(route, BUGSINK_DETAIL);
    if (p === "/api/apps/bugsink/issues/OMNI-WEB-8/events") return json(route, BUGSINK_EVENTS_PAGE);
    if (p === "/api/apps/bugsink/issues/OMNI-WEB-8/history") return json(route, BUGSINK_HISTORY_PAGE);
    if (p === "/api/mail/me") return json(route, MAIL_ME);
    if (p === "/api/admin/settings/auth") return json(route, SETTINGS_AUTH);
    if (p === "/api/tokens") return json(route, { items: TOKENS, total: TOKENS.length });
    if (p === "/api/admin/invite-registrations") return json(route, { items: INVITES, total: INVITES.length, page: 1, pageSize: 20 });
    if (p === "/api/admin/mailboxes") return json(route, { items: [], total: 0, page: 1, pageSize: 20 });
    if (p === "/api/admin/agent-attachments") return json(route, { items: [], total: 0, page: 1, pageSize: 20 });
    if (p === "/api/apps/bugsink/setup/7") return json(route, { slug: "omni-web", dsn: "https://key@errors.example.com/7" });
    if (p === "/api/apps/chat/config" && method === "GET") return json(route, CHAT_CONFIG);
    if (p === "/api/apps/chat/recharge-config" && method === "GET") return json(route, { enabled: false, payAppId: "", updatedBy: "" });
    if (p === "/api/apps/magpie/services" && method === "GET") return json(route, { items: [MAGPIE_SERVICE] });
    if (p === "/api/apps/magpie/groups" && method === "GET") return json(route, { items: MAGPIE_GROUPS });
    if (p.startsWith("/api/apps/magpie/bindings") && method === "GET") return json(route, { items: MAGPIE_BINDINGS });
    if (p === "/api/apps/magpie/accounts" && method === "GET") return json(route, { items: MAGPIE_ACCOUNTS });
    if (p === "/api/apps/points/stats") return json(route, POINTS_STATS);
    if (p === "/api/apps/points/accounts") return json(route, { items: POINTS_ACCOUNTS, total: 1, page: 1, pageSize: 20 });
    if (p === "/api/apps/points/transactions") return json(route, { items: POINTS_TRANSACTIONS, total: 1, page: 1, pageSize: 20 });
    if (p === "/api/dive/profiles") return json(route, { items: [] });
    if (p === "/api/dive/devices") return json(route, { items: [] });
    if (p === "/api/models/profiles") return json(route, { items: [] });
    if (p === "/api/models/devices") return json(route, { items: [] });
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
  domains: {
    entry: "hive",
    path: "/domains",
    readyText: "主域名通道",
    note: "域名管理：顶栏（应用 › 域名管理 · 1 个通道 · 1 个域名 meta），刷新在内容区操作条，通道条 + 双栏工作台",
  },
  sms: {
    entry: "hive",
    path: "/sms",
    readyText: "运营短信",
    note: "短信服务：顶栏（应用 › 短信服务 · 1 个频道 · ops meta），刷新/发送/新建分组在内容区操作条",
  },
  "aliyun-ram": {
    entry: "hive",
    path: "/aliyun-ram",
    readyText: "短信主账号",
    note: "阿里云 RAM：顶栏（应用 › 阿里云 RAM · 2 个账户计数 meta），仅管理员徽章已删除，操作条保留",
  },
  audit: {
    entry: "hive",
    path: "/audit",
    readyText: "登录成功",
    note: "审计日志：顶栏（系统 › 审计日志 · 当前作用域：全站事件 meta；窄屏也保留）",
  },
  contact: {
    entry: "hive",
    path: "/contact",
    readyText: "小王",
    note: "联系线索：三栏全高工作区（顶栏 应用 › 联系线索），线索箱/线索标题降 h2，工作区高度只扣顶栏 + 1rem/1.5rem",
  },
  "skills-detail": {
    entry: "hive",
    path: `/apps/skills/${encodeURIComponent(SKILL_NAME)}`,
    readyText: "订阅同步",
    note: "技能详情：顶栏标题为技能名 + 版本/投递方式 meta；完整描述在内容区正文首段可读，不被截断",
  },
  "bugsink-issue": {
    entry: "hive",
    path: "/apps/bugsink/issues/OMNI-WEB-8",
    readyText: "关键信息",
    note: "错误监控 issue 详情：顶栏标题 type:value + 事故位置 meta（截断 + title 全文 + sr-only），处置动作在内容区操作条",
  },
  "mail-settings": {
    entry: "hive",
    path: "/mail/settings",
    readyText: "chenyu@fde2e.com",
    note: "邮箱设置：顶栏（应用 › 邮箱设置），进入邮箱/刷新在操作条",
  },
  settings: {
    entry: "hive",
    path: "/settings",
    readyText: "注册模式",
    note: "注册策略：顶栏（系统 › 注册策略），无操作条，吸顶卡与吸底保存栏让开 56/108 顶栏",
  },
  tokens: {
    entry: "hive",
    path: "/tokens",
    readyText: "CI 部署",
    note: "API 令牌：Toolbar 右群组统一 div.ml-auto（刷新 + 创建令牌）",
  },
  "tunnels-390": {
    entry: "hive",
    path: "/tunnels",
    readyText: "shop-hiveadmin.site.fde2e.com",
    note: "隧道 @390：Toolbar 右群组统一 div.ml-auto（刷新 + 创建隧道），配额带与列表无溢出",
  },
  "invite-registrations": {
    entry: "hive",
    path: "/invite-registrations",
    readyText: "HIVE-••••-0001",
    note: "邀请注册：Toolbar 右群组统一 div.ml-auto（计数 + 列显隐 + 刷新 + 创建邀请注册）",
  },
  reconciliation: {
    entry: "hive",
    path: "/pay/reconciliation",
    readyText: "待认款候选",
    note: "对账中心：Tabs 与刷新并入同一 Toolbar（右群组 div.ml-auto）",
  },
  "pay-order-390": {
    entry: "hive",
    path: "/pay/orders/33333333-3333-3333-3333-333333333333",
    readyText: "订单概要",
    note: "订单详情 @390：顶栏第二行 h1（XM-2026-0001）+ 动态 meta（小满的空间 · 小满会员月卡）另起一行完整保留",
  },
  "pay-app-detail": {
    entry: "hive",
    path: "/pay/apps/11111111-1111-1111-1111-111111111111",
    readyText: "基本信息",
    note: "交易应用详情：顶栏注册标题「小满的空间」+ meta（appid + 角色），返回/刷新在操作条",
  },
  "pay-channel-detail": {
    entry: "hive",
    path: "/pay/channels/22222222-2222-2222-2222-222222222222",
    readyText: "渠道配置",
    note: "交易渠道详情：顶栏注册标题「小满的支付宝收款码」+ meta（类型 + 归属账号）",
  },
  "bugsink-issues": {
    entry: "hive",
    path: "/apps/bugsink/issues",
    readyText: "未处理",
    note: "错误监控问题列表：项目列表动作并入 Toolbar 右群组（刷新 + 项目列表），顶栏标题「全部问题」",
  },
  "skills-catalog": {
    entry: "hive",
    path: "/apps/skills",
    readyText: "xiaohongshu/xhs-task-cards",
    note: "技能库目录：顶栏（应用 › 技能库），刷新在操作条",
  },
  users: {
    entry: "hive",
    path: "/users",
    readyText: "王小明",
    note: "员工列表：顶栏（员工管理 › 员工列表），创建员工并入 Toolbar 右群组；作用域说明 Alert 已删除",
  },
  customers: {
    entry: "hive",
    path: "/customers",
    readyText: "还没有客户",
    note: "客户列表：顶栏（企业管理 › 客户列表），刷新 + 线索转客户并入 Toolbar 右群组",
  },
  mailboxes: {
    entry: "hive",
    path: "/mailboxes",
    readyText: "还没有工作邮箱",
    note: "邮箱管理：顶栏（应用 › 邮箱管理），同步 + 新建邮箱并入 Toolbar 右群组",
  },
  "permission-templates": {
    entry: "hive",
    path: "/permission-templates",
    readyText: "还没有权限模板",
    note: "权限模板：顶栏（权限模板，分组同名抑制），刷新并入 Toolbar；空态创建模板",
  },
  "bugsink-projects": {
    entry: "hive",
    path: "/apps/bugsink",
    readyText: "Omni Web",
    note: "错误监控项目：顶栏（应用 › 错误监控），刷新 + 查看全部问题 + 接入指引并入 Toolbar 右群组",
  },
  "pay-apps": {
    entry: "hive",
    path: "/pay/apps",
    readyText: "app_AbCdEfGhIjKlMnOpQrStUv",
    note: "交易应用列表：顶栏（应用 › 交易），刷新 + 新建应用并入 Toolbar 右群组",
  },
  "pay-channels": {
    entry: "hive",
    path: "/pay/channels",
    readyText: "小满的支付宝收款码",
    note: "交易渠道列表：顶栏（应用 › 交易），刷新 + 新建渠道并入 Toolbar 右群组",
  },
  "pay-products": {
    entry: "hive",
    path: "/pay/products",
    readyText: "还没有商品",
    note: "商品列表：顶栏（应用 › 交易），刷新 + 新建商品并入 Toolbar 右群组",
  },
  "pay-orders": {
    entry: "hive",
    path: "/pay/orders",
    readyText: "XM-2026-0001",
    note: "交易订单列表：顶栏（应用 › 交易），刷新 + 导出 CSV 并入 Toolbar 右群组",
  },
  "pay-notifications": {
    entry: "hive",
    path: "/pay/notifications",
    readyText: "还没有通知投递",
    note: "通知投递：顶栏（应用 › 交易），刷新并入 Toolbar 右群组",
  },
  "pay-system": {
    entry: "hive",
    path: "/pay/system",
    readyText: "系统状态",
    note: "交易系统：顶栏（应用 › 交易），刷新在内容区操作条",
  },
  webrtc: {
    entry: "hive",
    path: "/webrtc",
    readyText: "长期 TURN 凭证",
    note: "WebRTC：顶栏标题 WebRTC（静态说明已删），领取/重新获取在内容区操作条",
  },
  "agent-attachments": {
    entry: "hive",
    path: "/agent-attachments",
    readyText: "添加挂靠",
    note: "AI 员工挂靠（管理面）：顶栏（员工管理 › AI 员工挂靠），刷新 + 添加挂靠并入 Toolbar 右群组",
  },
  "bugsink-setup": {
    entry: "hive",
    path: "/apps/bugsink/setup?project=7",
    readyText: "复制 DSN",
    note: "错误监控接入向导：顶栏（应用 › 接入向导），静态说明已删，返回项目列表在内容区操作条",
  },
  "accounts-orgs": {
    entry: "accounts",
    path: "/orgs",
    readyText: "远山设计",
    note: "accounts 我的组织：顶栏「我的组织」（无作用域切换器），申请创建组织在内容区操作条",
  },
  "accounts-org-detail": {
    entry: "accounts",
    path: "/orgs/org-1",
    readyText: "返回我的组织",
    note: "accounts 组织详情：顶栏注册标题「远山设计」替换路由默认「组织」，返回按钮带 ArrowLeftIcon，成员页签在内容区",
  },
  "agent-attachments-self": {
    entry: "hive",
    options: { nonAdmin: true },
    path: "/agent-attachments",
    readyText: "还没有挂靠的 AI 员工",
    note: "受托人自助挂靠：非 admin 顶栏（应用 · 挂靠的 AI 员工），静态「我的资产」作用域标签，刷新在 Toolbar",
  },
  chat: {
    entry: "hive",
    path: "/apps/chat",
    readyText: "公开运行时配置",
    note: "Chat 应用：顶栏（应用 › Chat 应用），静态说明/仅管理员徽章删除，保存栏吸底",
  },
  magpie: {
    entry: "hive",
    path: "/apps/magpie",
    readyText: "Magpie 实例",
    note: "Magpie 服务：顶栏（应用 › Magpie 服务），静态说明/仅管理员徽章删除，实例/分组/Key/分发四页签",
  },
  points: {
    entry: "hive",
    path: "/apps/points",
    readyText: "账户积分",
    note: "积分管理：顶栏（应用 › 积分管理），静态说明/仅管理员徽章删除，统计卡 + 账户/流水页签",
  },
  dive: {
    entry: "hive",
    path: "/apps/dive",
    readyText: "还没有 Dive 配置档",
    note: "Dive 远程配置：顶栏（应用 › Dive 远程配置），静态说明已删，新建配置档在操作条",
  },
  models: {
    entry: "hive",
    path: "/apps/models",
    readyText: "还没有模型配置档",
    note: "模型管理：顶栏（应用 › 模型管理），静态说明已删，新建配置档在操作条",
  },
};

const MATRIX = [
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "dark", states: ["orgs", "org-detail", "capabilities", "tunnels", "pay", "pay-order", "pay-app-detail", "pay-channel-detail", "mail", "accounts-home", "domains", "sms", "aliyun-ram", "audit", "contact", "skills-detail", "skills-catalog", "bugsink-issue", "bugsink-issues", "mail-settings", "settings", "tokens", "invite-registrations", "reconciliation", "users", "customers", "mailboxes", "permission-templates", "bugsink-projects", "pay-apps", "pay-channels", "pay-products", "pay-orders", "pay-notifications", "pay-system", "webrtc", "agent-attachments", "bugsink-setup", "chat", "magpie", "points", "dive", "models", "accounts-orgs", "accounts-org-detail", "agent-attachments-self"] },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "dark", states: ["orgs", "capabilities", "tunnels", "pay", "audit", "skills-detail", "settings", "domains", "bugsink-issue"] },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "light", states: ["orgs", "domains"] },
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "light", states: ["orgs", "capabilities", "tunnels", "pay", "mail", "accounts-home", "domains", "contact", "bugsink-issue", "skills-detail", "settings", "accounts-orgs"] },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark", states: ["orgs", "capabilities", "tunnels-390", "pay", "mail", "accounts-home", "accounts-orgs", "accounts-org-detail", "pay-order-390", "audit", "bugsink-issue", "contact"] },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "light", states: ["pay-order-390", "audit", "accounts-home"] },
  { viewport: { label: "375", width: 375, height: 667 }, theme: "dark", states: ["orgs", "tunnels-390"] },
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
      await context.route("**/api/**", mockHandler(stateDef.entry, stateDef.options ?? {}));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        await page.goto(`${base}${stateDef.path}`, { waitUntil: "domcontentloaded" });
        await page.getByText(stateDef.readyText).filter({ visible: true }).first().waitFor({ timeout: 15_000 });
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
          const metaEl = header?.querySelector('[data-slot="page-meta"]');
          const metaStyle = metaEl ? window.getComputedStyle(metaEl) : null;
          const metaRect = metaEl ? metaEl.getBoundingClientRect() : null;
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
            headerHasScopeSwitcher: Boolean(header?.querySelector('[aria-label="切换作用域"]') || header?.textContent?.includes("我的资产")),
            headerRole: header?.getAttribute("role") || header?.tagName.toLowerCase(),
            pageMeta: metaEl?.textContent?.trim() ?? null,
            metaVisible: Boolean(metaRect && metaRect.width > 0 && metaRect.height > 0 && metaStyle?.display !== "none" && metaStyle?.visibility !== "hidden"),
            metaTitle: metaEl?.getAttribute("title") ?? null,
            metaSrOnly: Boolean(header?.querySelector(".sr-only") && metaEl?.textContent && Array.from(header.querySelectorAll(".sr-only")).some((n) => n.textContent === metaEl.textContent?.trim())),
            metaBelowTitle: Boolean(
              metaRect && h1s[0] && metaRect.top >= h1s[0].getBoundingClientRect().bottom - 1,
            ),
            titleAttr: h1s[0]?.getAttribute("title") ?? null,
            titleTruncated: Boolean(h1s[0] && h1s[0].scrollWidth > h1s[0].clientWidth + 1),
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
