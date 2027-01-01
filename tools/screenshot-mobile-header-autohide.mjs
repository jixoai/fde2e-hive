/**
 * 移动端顶栏滚动自动收起 + 沉浸式 header/footer 壳层（change feat-hive-mobile-header-autohide）截图矩阵
 *
 * 用法（两棵 worktree 各自起 dev server）：
 *   本分支 after：hive 15434 / accounts 15436（VITE_ENTRY=accounts）
 *   before（origin/main 1f3f81d9）：hive 15437 / accounts 15438
 *   SHOT_SET=before|after node tools/screenshot-mobile-header-autohide.mjs
 *
 * 环境变量：
 *   SHOT_SET=before|after
 *   HIVE_BASE_URL（默认 after=http://localhost:15434 / before=http://localhost:15437）
 *   ACCOUNTS_BASE_URL（默认 after=http://localhost:15436 / before=http://localhost:15438）
 *   SHOT_OUT_DIR（默认 主仓 .agents/reports/hive/hive-mobile-header-autohide）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 *
 * 采样口径（项目 C 轴四档视口 375×667 / 390×844 / 768×1024 / 1440×900；另加 1024×900 断点对照）：
 * - 每个壳内状态先截 `expanded`（顶部展开态），再做滚动序列：
 *   下滚 220px → 收成单行（`collapsed` 截图）→ 上滚 40px → 恢复两行（`restored` 截图）；
 * - 1440×900 与 1024×900 作桌面对照（≥1024 不得收起）：下滚 300px 记录 `desktop-scrolled`；
 *   内容不足一屏的页面（docHeight == viewportHeight）如实记 scrollY=0，不声称穿透；
 *   带页脚真实下滚由 1440 chat `dirty-scrolled`（docHeight > 900, scrollY=300）与 768 capabilities 覆盖；
 *   768×1024 的 settings 文档高等于视口（不可滚），故 768 不取 settings（SaveBar 由同视口可滚的 chat 覆盖）；
 * - 独立页 `/oauth/authorize/consent`（不挂 AppShell）：采样 `expanded` → 下滚 160px `scrolled`；
 *   断言 flex 列壳、footer 实际高度（390 下两按钮 + 安全脚注换行 ≥120px，不是 68px 固定占位）、
 *   footer 在流内不遮挡 main（mainBottom ≤ footerTop）、390 无多余滚动、按钮 44px；
 * - 每张同时采样：headerHeight / visibleRows（顶栏可见行数：工具行 + 身份行）/ overflowOk /
 *   pageErrors / h1Count / h1InHeader / mainLabelledBy / footerVisible / footerHeight / footerTop /
 *   mainBottom / footerButtonMinHeight / contentPadTop / contentPadBottom / backdropFilter / scrollY /
 *   collapsed / 身份行可见性。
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-mobile-header-autohide");
const outDir = path.join(outRoot, shotSet);
const hiveBase =
  process.env.HIVE_BASE_URL ?? (shotSet === "before" ? "http://localhost:15437" : "http://localhost:15434");
const accountsBase =
  process.env.ACCOUNTS_BASE_URL ?? (shotSet === "before" ? "http://localhost:15438" : "http://localhost:15436");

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

const ACCOUNTS_ITEMS = [
  account({ id: "acct-ops", username: "ops-wang", displayName: "王小明", email: "ops-wang@users.hive.internal", role: "ops" }),
  account({ id: "acct-platform", username: "platform", displayName: "FDE2E 平台主账号", email: "platform@users.hive.internal", role: "admin", kind: "personal", parentAccountId: null }),
  account({ id: "acct-ci", username: "ci-bot", displayName: "CI 机器人", email: "ci-bot@users.hive.internal", role: "ci" }),
  /* 追加到 24 条：390 视口下调出可滚动文档（收起/恢复三态的前提必须可达；通则五/六）。 */
  ...Array.from({ length: 21 }, (_, index) =>
    account({
      id: `acct-extra-${index + 1}`,
      username: `staff-${String(index + 1).padStart(2, "0")}`,
      displayName: `员工 ${String(index + 1).padStart(2, "0")}`,
      email: `staff-${String(index + 1).padStart(2, "0")}@users.hive.internal`,
      role: "user",
    }),
  ),
];
const ACCOUNTS = {
  total: ACCOUNTS_ITEMS.length,
  page: 1,
  pageSize: 50,
  items: ACCOUNTS_ITEMS,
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

/* 聚合入口只返回 `hive` 单卡（accounts 端可点击卡只有它）；390 首页文档高度仅略超视口，
   下滚 220 会把页面滚到底（scrollY 上限约 150），收起后再上滚 40 可稳定恢复。 */
const ACCOUNTS_HOME_APPS = {
  items: [
    { key: "hive", name: "Hive", category: "module", state: "public_on", entryUrl: "/" },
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

/* accounts 订单页（/orders）：16 条订单（>1 页）让 390 视口可滚动，验证 accounts 入口
   窄屏顶栏收起/恢复与无页脚（不启用）行为。 */
const ME_ORDERS_ITEMS = Array.from({ length: 16 }, (_, index) => ({
  id: `ro-${index + 1}`,
  productId: "prod-1",
  productName: `100 积分 · 单 ${String(index + 1).padStart(2, "0")}`,
  productCategory: "chat-points",
  creditsCents: 10000,
  priceCents: 1000,
  requestedCents: 1000,
  payableCents: 999,
  tailCents: -1,
  status: index === 0 ? "pending" : "paid",
  createdAt: "2026-12-31T06:08:00.000Z",
  expiresAt: "2027-01-01T23:00:00.000Z",
  checkoutUrl: "https://pay.fde2e.com/checkout/ct_9f2a1c7b2e4d6a90b3c1",
  canCancel: index === 0,
  canPay: index === 0,
}));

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

/* /oauth/authorize/consent 独立页（不挂 AppShell）的授权请求 fixture。 */
const OAUTH_CONSENT_VIEW = {
  requestId: "req-1",
  clientId: "chat-web",
  clientName: "FDE2E Chat",
  redirectUri: "https://chat.fde2e.com/?code=abc",
  scopes: [
    { scope: "openid", title: "确认你的身份", description: "返回账号的唯一标识" },
    { scope: "profile", title: "基础资料", description: "显示名与用户名" },
  ],
  expiresAt: "2027-02-01T00:00:00.000Z",
  alreadyApproved: false,
};

function mockHandler(entry, options = {}) {
  /* per-context 可变状态：settings 与 chat 的 PUT 返回更新后的值（保存成功后 dirty 归 false → SaveBar 消失）。 */
  let currentSettingsAuth = { ...SETTINGS_AUTH };
  let currentChatConfig = { ...CHAT_CONFIG };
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
    if (p === "/api/agent-quick-access") return json(route, { items: [] });
    if (p === "/api/oauth/consents") return json(route, { items: [] });
    if (p === "/api/oauth/consent/req-1") {
      if (method === "POST") {
        const body = JSON.parse(request.postData() ?? "{}");
        const decision = body.decision === "deny" ? "deny" : "approve";
        return json(route, {
          decision,
          redirectUrl:
            decision === "approve"
              ? "https://chat.fde2e.com/?code=one-time&state=s1"
              : "https://chat.fde2e.com/?error=access_denied&state=s1",
        });
      }
      return json(route, OAUTH_CONSENT_VIEW);
    }
    if (p === "/api/me/apps") return json(route, ACCOUNTS_HOME_APPS);
    if (p === "/api/me/orders") {
      const offset = Number(url.searchParams.get("offset") ?? "0") || 0;
      const limit = Number(url.searchParams.get("limit") ?? "10") || 10;
      return json(route, {
        items: ME_ORDERS_ITEMS.slice(offset, offset + limit),
        total: ME_ORDERS_ITEMS.length,
        limit,
        offset,
      });
    }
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
    if (p === "/api/admin/settings/auth") {
      if (method === "PUT") {
        const body = JSON.parse(request.postData() ?? "{}");
        currentSettingsAuth = {
          registrationMode: body.registrationMode ?? currentSettingsAuth.registrationMode,
          initialPasswordTtlHours: body.initialPasswordTtlHours ?? currentSettingsAuth.initialPasswordTtlHours,
        };
        return json(route, currentSettingsAuth);
      }
      return json(route, currentSettingsAuth);
    }
    if (p === "/api/tokens") return json(route, { items: TOKENS, total: TOKENS.length });
    if (p === "/api/admin/invite-registrations") return json(route, { items: INVITES, total: INVITES.length, page: 1, pageSize: 20 });
    if (p === "/api/admin/mailboxes") return json(route, { items: [], total: 0, page: 1, pageSize: 20 });
    if (p === "/api/admin/agent-attachments") return json(route, { items: [], total: 0, page: 1, pageSize: 20 });
    if (p === "/api/apps/bugsink/setup/7") return json(route, { slug: "omni-web", dsn: "https://key@errors.example.com/7" });
    if (p === "/api/apps/chat/config" && method === "GET") return json(route, currentChatConfig);
    if (p === "/api/apps/chat/config" && method === "PUT") {
      const body = JSON.parse(request.postData() ?? "{}");
      currentChatConfig = {
        ...currentChatConfig,
        enabled: Boolean(body.enabled),
        magpieServiceId: body.magpieServiceId ?? currentChatConfig.magpieServiceId,
        showModelSelector: body.showModelSelector ?? currentChatConfig.showModelSelector,
        model: body.model ?? currentChatConfig.model,
        models: Array.isArray(body.models) ? body.models : currentChatConfig.models,
        systemPrompt: body.systemPrompt ?? currentChatConfig.systemPrompt,
        groupOverrides: body.groupOverrides ?? currentChatConfig.groupOverrides,
        updatedBy: "admin",
      };
      return json(route, currentChatConfig);
    }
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


// —— 状态（fixture 复用自顶栏页面身份矩阵：夹具数据确定性，只挑本 change 证据所需页面） ——
const STATES = {
  users: {
    entry: "hive",
    path: "/users",
    readyText: "王小明",
    note: "员工列表（无页脚页面）：390 顶栏展开两行 → 下滚收起单行工具行 → 上滚恢复；内容穿透顶栏下方",
  },
  settings: {
    entry: "hive",
    path: "/settings",
    readyText: "注册模式",
    note: "注册策略（SaveBar）：无改动时无 SaveBar（无页脚不占位）→ 改注册模式后 SaveBar slideInUp 进场（还原/保存修改）→ 保存成功 toast 后消失",
  },
  chat: {
    entry: "hive",
    path: "/apps/chat",
    readyText: "公开运行时配置",
    note: "Chat 应用（SaveBar 迁移：原 sticky bottom-4 悬浮卡移除）：无改动无 SaveBar → 切换开关后 SaveBar 进场 → 还原/保存后消失",
  },
  capabilities: {
    entry: "hive",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    note: "能力分配（Steps 页脚进壳层页脚）：步骤 2 上一步/下一步：确认并保存 在底部操作条",
  },
  "capabilities-confirm": {
    entry: "hive",
    path: "/capabilities?accountId=acct-ops&step=confirm",
    readyText: "变更摘要",
    note: "能力分配步骤 3：保存变更 + 上一步：返回配置 在壳层页脚",
  },
  tunnels: {
    entry: "hive",
    path: "/tunnels",
    readyText: "shop-hiveadmin.site.fde2e.com",
    note: "隧道列表（无页脚）：确认其它页面不受 footer 机制影响、不占位",
  },
  "pay-order-390": {
    entry: "hive",
    path: "/pay/orders/33333333-3333-3333-3333-333333333333",
    readyText: "订单概要",
    note: "订单详情（带动态 meta）：窄屏收起时 h1 仍在 DOM（视觉折叠），展开恢复两行身份行（标题 + meta）",
  },
  mail: {
    entry: "hive",
    path: "/mail",
    readyText: "已全部加载",
    note: "工作邮箱全高工作区（例外）：不启用滚动收起、不渲染页脚；顶栏保持流内占位，内部滚动仍扣 --header-height",
  },
  accounts: {
    entry: "accounts",
    path: "/",
    readyText: "我的应用",
    note: "accounts 入口首页（无作用域切换器）：两行顶栏展开（文档不超视口，不触发收起）",
  },
  "accounts-orders": {
    entry: "accounts",
    path: "/orders",
    readyText: "100 积分 · 单 01",
    note: "accounts 入口订单列表（可滚动）：两行顶栏下滚收起单行 → 上滚恢复；无页脚（按需启用）",
  },
  contact: {
    entry: "hive",
    path: "/contact",
    readyText: "小王",
    note: "联系线索全高工作区（例外）：无页脚、内部滚动，无横向溢出",
  },
  "oauth-consent": {
    entry: "accounts",
    path: "/oauth/authorize/consent?request=req-1",
    readyText: "该应用将获得",
    standalone: true,
    note: "独立授权页（不挂 AppShell）：flex 列壳 + in-flow 粘底决策页脚按内容实际高（390 两按钮满宽 44px + 安全脚注换行 → 页脚 ≥120px、main 不被遮挡、无多余滚动）",
  },
};

/* SaveBar 交互：each state 有 dirty 动作与撤销动作（真实 UI 操作，驱动 SaveBar 按需出现）。 */
const SAVE_BAR_ACTIONS = {
  settings: {
    dirty: async (page) => {
      await page.getByRole("radio", { name: /关闭注册/ }).click();
    },
    revert: async (page) => {
      await page.getByRole("button", { name: "还原" }).click();
    },
    save: async (page) => {
      await page.getByRole("button", { name: "保存修改" }).click();
    },
  },
  chat: {
    dirty: async (page) => {
      await page.getByRole("switch", { name: "启用公开聊天配置" }).click();
    },
    revert: async (page) => {
      await page.getByRole("button", { name: "还原" }).click();
    },
    save: async (page) => {
      await page.getByRole("button", { name: "保存修改" }).click();
    },
  },
};

const MATRIX = [
  // 项目 C 轴四档视口：375×667（小屏手机）/ 390×844（主手机）/ 768×1024（平板竖屏）/ 1440×900（桌面）
  // 375×667：代表状态成对（users 展开/收起/恢复、capabilities 页脚、settings SaveBar、chat dirty、oauth-consent）
  { viewport: { label: "375", width: 375, height: 667 }, theme: "dark", states: ["users", "settings", "chat", "capabilities", "oauth-consent"] },
  // 390×844 × dark/light（截图三态：展开/收起/恢复）
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark", states: ["users", "settings", "chat", "capabilities", "capabilities-confirm", "tunnels", "pay-order-390", "mail", "accounts", "accounts-orders", "contact", "oauth-consent"] },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "light", states: ["users", "settings", "chat", "capabilities", "pay-order-390", "accounts", "accounts-orders"] },
  // 768×1024 平板竖屏（dark + light 代表集）：<1024 两行顶栏与收起同构；footer 面板 68px、安全区 124/84
  // 768×1024 dark：settings 文档高 == 视口（不可滚，无法触发收起），SaveBar 由同视口可滚的 chat 覆盖；
  // capabilities 提供带页脚真实下滚，users 无页脚，oauth-consent 独立页。
  { viewport: { label: "768", width: 768, height: 1024 }, theme: "dark", states: ["users", "chat", "capabilities", "oauth-consent"] },
  { viewport: { label: "768", width: 768, height: 1024 }, theme: "light", states: ["users", "capabilities"] },
  // 桌面对照 1440×900：单行顶栏不受影响；页脚在桌面同样覆盖（settings/capabilities）
  { viewport: { label: "1440", width: 1440, height: 900 }, theme: "dark", states: ["users", "settings", "chat", "capabilities", "pay-order-390", "mail", "contact", "oauth-consent"] },
  { viewport: { label: "1440", width: 1440, height: 900 }, theme: "light", states: ["settings", "chat", "capabilities", "users"] },
  // 1024 断点对照：≥1024 不启用收起；两行/单行切换边界
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "dark", states: ["users", "settings", "chat", "capabilities"] },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "light", states: ["users"] },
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

/* 在帧边界采样（通则三：显式测量时刻 = double rAF 完成之后）。 */
const settle = (page) =>
  page.evaluate(() => new Promise((resolve) => requestAnimationFrame(() => requestAnimationFrame(() => resolve()))));

async function sample(page) {
  const overflow = await page.evaluate(() => ({
    doc: document.documentElement.scrollWidth,
    win: window.innerWidth,
  }));
  const dom = await page.evaluate(() => {
    const header = document.querySelector("[data-slot='app-topbar']");
    /* before（origin/main 1f3f81d9）没有 topbar-frame / topbar-identity / .app-content-safe：
       采样对旧结构做同义回退（frame=header、身份行=含 h1 的 row-start-2 网格子项、
       内容区=header 之后的常规内容包裹、桌面/窄屏行数仍按几何判定）。 */
    const frame = document.querySelector("[data-slot='topbar-frame']") ?? header;
    const footer = document.querySelector("[data-slot='app-footer']");
    const main = document.querySelector("main");
    let identity = header?.querySelector('[data-slot="topbar-identity"]');
    if (!identity && header) {
      let node = header.querySelector("h1")?.parentElement ?? null;
      while (node && node !== header && !(node.className || "").includes("row-start-2")) {
        node = node.parentElement;
      }
      identity = node && node !== header ? node : null;
    }
    const toolRow = header?.querySelector('[data-slot="topbar-grid"] > :first-child') ??
      header?.querySelector('[data-slot="app-topbar"] > div > :first-child');
    let content = document.querySelector(".app-content-safe");
    if (!content) content = main?.querySelector('[data-glass="flat"]') ?? header?.nextElementSibling ?? null;
    const h1s = Array.from(document.querySelectorAll("h1"));
    const h1 = h1s[0] ?? null;
    const identityRect = identity?.getBoundingClientRect() ?? null;
    const identityStyle = identity ? getComputedStyle(identity) : null;
    const toolRect = toolRow?.getBoundingClientRect() ?? null;
    const headerRect = header?.getBoundingClientRect() ?? null;
    const headerStyle = header ? getComputedStyle(header) : null;
    const footerRect = footer?.getBoundingClientRect() ?? null;
    const footerStyle = footer ? getComputedStyle(footer) : null;
    const contentStyle = content ? getComputedStyle(content) : null;
    const identityVisible = Boolean(
      identityRect &&
        identityRect.height > 4 &&
        identityRect.width > 0 &&
        identityStyle?.display !== "none" &&
        identityStyle?.visibility !== "hidden" &&
        Number(identityStyle?.opacity ?? "1") > 0.5,
    );
    const toolVisible = Boolean(
      toolRect && toolRect.height > 4 && toolRect.width > 0 && toolRect.top < (headerRect?.bottom ?? 0),
    );
    /* 行数＝工具行 1 行 + 身份行（仅当它落在工具行下方且可见时；桌面与工具行同行不计）。 */
    const identityOwnRow = Boolean(
      identityVisible && toolRect && identityRect && identityRect.top >= toolRect.bottom - 1,
    );
    const visibleRows = (toolVisible ? 1 : 0) + (identityOwnRow ? 1 : 0);
    const footerVisible = Boolean(
      footerRect && footerRect.height > 0 && footerRect.width > 0 && footerStyle?.display !== "none",
    );
    const mainRect = main?.getBoundingClientRect() ?? null;
    const mainStyle = main ? getComputedStyle(main) : null;
    const shell = main?.parentElement ?? null;
    const footerButtonRects = Array.from(footer?.querySelectorAll("button") ?? []).map((button) => {
      const rect = button.getBoundingClientRect();
      return { label: (button.textContent ?? "").trim(), height: Math.round(rect.height), width: Math.round(rect.width) };
    });
    const metaEl = header?.querySelector('[data-slot="page-meta"]');
    const metaRect = metaEl?.getBoundingClientRect() ?? null;
    const metaVisible = Boolean(metaRect && metaRect.height > 0 && metaRect.width > 0);
    const pageFooter = document.querySelector('[data-slot="page-footer"]');
    const saveBarStatus = pageFooter?.querySelector('[data-slot="save-bar-status"]');
    const saveBarButtons = Array.from(pageFooter?.querySelectorAll("button") ?? []).map((button) => ({
      label: (button.textContent ?? "").trim(),
      disabled: button.disabled === true,
    }));
    const stickyBottomCard = document.querySelector(".sticky.bottom-4");
    return {
      headerHeight: headerRect ? Math.round(headerRect.height) : null,
      frameHeight: frame ? Math.round(frame.getBoundingClientRect().height) : null,
      visibleRows,
      toolVisible,
      identityVisible,
      identityOwnRow,
      identityHeight: identityRect ? Math.round(identityRect.height) : null,
      identityOpacity: identityStyle?.opacity ?? null,
      headerTop: headerRect ? Math.round(headerRect.top) : null,
      headerBottom: headerRect ? Math.round(headerRect.bottom) : null,
      collapsed: header?.getAttribute("data-collapsed") ?? null,
      mainCollapsed: main?.getAttribute("data-header-collapsed") ?? null,
      hasFooterAttr: main?.getAttribute("data-has-footer") ?? null,
      footerVisible,
      footerHeight: footerRect ? Math.round(footerRect.height) : null,
      footerTop: footerRect ? Math.round(footerRect.top) : null,
      footerBottom: footerRect ? Math.round(footerRect.bottom) : null,
      footerHasButtons: Boolean(footer?.querySelector("button")),
      footerButtonRects,
      mainBottom: mainRect ? Math.round(mainRect.bottom) : null,
      mainPadBottom: mainStyle?.paddingBottom ?? null,
      mainParentHasSvh: Boolean(shell?.className?.includes("min-h-svh")),
      mainFlex1: Boolean(main?.className?.includes("flex-1")),
      footerShrink0: Boolean(footer?.className?.includes("shrink-0")),
      footerNegMarginTop: footerStyle ? footerStyle.marginTop : null,
      contentPadTop: contentStyle?.paddingTop ?? null,
      contentPadBottom: contentStyle?.paddingBottom ?? null,
      headerBackdrop: headerStyle?.backdropFilter ?? null,
      footerBackdrop: footerStyle?.backdropFilter ?? null,
      headerBg: headerStyle?.backgroundColor ?? null,
      h1Count: h1s.length,
      h1Text: h1?.textContent?.trim() ?? null,
      h1InHeader: Boolean(h1 && header && header.contains(h1)),
      mainLabelledBy: main?.getAttribute("aria-labelledby") ?? null,
      pageMeta: metaEl?.textContent?.trim() ?? null,
      metaVisible,
      pageFooterVisible: Boolean(pageFooter),
      pageFooterClasses: pageFooter ? pageFooter.className : null,
      saveBarStatus: saveBarStatus ? saveBarStatus.textContent?.trim() ?? null : null,
      saveBarStatusLive: saveBarStatus ? saveBarStatus.getAttribute("aria-live") : null,
      saveBarButtons,
      stickyBottomCard: Boolean(stickyBottomCard),
      toastText: document.querySelector("[data-sonner-toast]")?.textContent?.trim() ?? null,
      scrollY: Math.round(window.scrollY),
      contentTop: content ? Math.round(content.getBoundingClientRect().top) : null,
      docHeight: Math.round(document.documentElement.scrollHeight),
      viewportHeight: window.innerHeight,
      overflowOk: document.documentElement.scrollWidth <= window.innerWidth,
    };
  });
  return { ...dom, overflowOk: overflow.doc <= overflow.win };
}

async function wheelSteps(page, deltas) {
  for (const delta of deltas) {
    await page.mouse.wheel(0, delta);
    await page.waitForTimeout(120);
  }
  await page.waitForTimeout(360);
  await settle(page);
}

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
      /* 无头 Chrome 默认 `prefers-reduced-transparency: reduce`（vendor 会因此关闭 backdrop-blur）；
         证据采样需呈现设计态玻璃材质，经 CDP 显式声明 no-preference。 */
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
        await page.goto(`${base}${stateDef.path}`, { waitUntil: "domcontentloaded" });
        await page.getByText(stateDef.readyText).filter({ visible: true }).first().waitFor({ timeout: 15_000 });
        await page.waitForTimeout(400);
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.waitForTimeout(200);
        await settle(page);

        /* 三态：顶部展开 → 下滚 220 收起 → 上滚 40 恢复（记录同一状态机过程）。 */
        const phases = [];
        const pushPhase = async (phase, fileSuffix) => {
          const sampleData = await sample(page);
          const fileName = `${stateName}__${row.viewport.label}__${row.theme}__${fileSuffix}.png`;
          await page.screenshot({ path: path.join(outDir, fileName), fullPage: false });
          phases.push({ phase, file: `${shotSet}/${fileName}`, ...sampleData });
        };

        /* 独立授权页（不挂 AppShell）：无壳层顶栏；flex 列 min-h-svh（header / main flex-1 /
           footer shrink-0 sticky bottom-0，按实际内容撑高）；采样 expanded → 下滚 160px scrolled。 */
        if (stateDef.standalone) {
          await pushPhase("expanded", "expanded");
          await wheelSteps(page, [160]);
          await pushPhase("scrolled", "scrolled");
          entries.push({
            set: shotSet,
            state: stateName,
            entry: stateDef.entry,
            path: stateDef.path,
            viewport: row.viewport.label,
            theme: row.theme,
            note: stateDef.note,
            standalone: true,
            pageErrors,
            overflowOk: phases.every((p) => p.overflowOk),
            phases,
          });
          console.log(`[shot] ${shotSet}/${stateName}@${row.viewport.label}__${row.theme} phases=${phases.map((p) => p.phase).join(",")}`);
          continue;
        }

        await pushPhase("expanded", "expanded");
        if (Number(row.viewport.width) < 1024) {
          await wheelSteps(page, [120, 70, 30]);
          await pushPhase("collapsed", "collapsed");
          await wheelSteps(page, [-40]);
          await pushPhase("restored", "restored");
        } else {
          /* 桌面：下滚 300 仅作对照（不得收起）；只截一张 `desktop-scrolled` 便于对照。 */
          await wheelSteps(page, [200, 100]);
          await pushPhase("desktop-scrolled", "scrolled");
        }
        /* 回顶（保证截图矩阵独立）。 */
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.waitForTimeout(200);
        await settle(page);

        /* SaveBar 两态（仅 settings/chat）：无改动（无 SaveBar）已在 expanded 采样；
           触发 dirty → SaveBar slideInUp 进场 → 下滚看穿透 → 还原/保存后消失。 */
        const saveBarAction = SAVE_BAR_ACTIONS[stateName];
        if (saveBarAction) {
          await saveBarAction.dirty(page);
          await page.getByRole("button", { name: "保存修改" }).waitFor({ timeout: 5000 });
          await page.waitForTimeout(280);
          await settle(page);
          await pushPhase("dirty", "dirty");
          if (Number(row.viewport.width) < 1024) {
            await wheelSteps(page, [120, 70, 30]);
            await pushPhase("dirty-collapsed", "dirty-collapsed");
          } else {
            await wheelSteps(page, [200, 100]);
            await pushPhase("dirty-scrolled", "dirty-scrolled");
          }
          /* 保存成功：dirty 归 false → SaveBar 消失 + toast（只采证一次，避免状态残留）。 */
          await saveBarAction.save(page);
          await page.waitForFunction(
            () => document.querySelector('[data-slot="app-footer"]') === null,
            null,
            { timeout: 5000 },
          );
          await page.waitForTimeout(250);
          await settle(page);
          await pushPhase("saved", "saved");
        }

        /* after 不允许横向溢出；before（origin/main 1f3f81d9）的 /apps/chat 在 390 存在既有横向溢出
           （grid 隐式 min-content 被 ModelTable 撑开，本 change 迁移 SaveBar 时一并修复）——
           before 侧记录 overflowOk=false 作为缺陷态证据，不计入 failures。 */
        const flatErrors = phases.flatMap((p) =>
          p.overflowOk === false && shotSet === "after" ? [`${stateName}@${row.viewport.label} ${p.phase} 横向溢出`] : [],
        );
        if (flatErrors.length > 0) failures.push(...flatErrors);
        if (pageErrors.length > 0) failures.push(`${stateName}@${row.viewport.label} pageerror: ${pageErrors[0]}`);
        entries.push({
          set: shotSet,
          state: stateName,
          entry: stateDef.entry,
          path: stateDef.path,
          viewport: row.viewport.label,
          theme: row.theme,
          note: stateDef.note,
          pageErrors,
          overflowOk: shotSet === "before"
            ? phases.every((p) => p.overflowOk)
            : phases.every((p) => p.overflowOk),
          phases,
        });
        console.log(`[shot] ${shotSet}/${stateName}@${row.viewport.label}__${row.theme} phases=${phases.map((p) => p.phase).join(",")}`);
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
      page: "移动端顶栏滚动自动收起 + 沉浸式 header/footer",
      change: "feat-hive-mobile-header-autohide",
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
console.log(`[shot] 完成 ${entries.length} 组（${entries.reduce((n, e) => n + e.phases.length, 0)} 张）→ ${outDir}；失败 ${failures.length}`);
if (failures.length > 0) {
  console.error(failures.join("\n"));
  process.exit(1);
}
