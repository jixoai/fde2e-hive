/**
 * 短信服务控制台（/sms）视觉截图矩阵
 *
 * 四档视口（375×667 / 390×844 / 768×1024 / 1440×900）× 五态
 * （加载 loading / 空 empty / 错误 error / 权限不足 forbidden / 成功 success）。
 * 另加：通道/模板/签名/记录/用量 五个 tab 与发送对话框（1440）。
 * 所有 API 走 mock（确定性数据，不触真实后端/生产）。
 *
 * 用法：
 *   (cd apps/web && ./node_modules/.bin/vite build)
 *   (cd apps/web && ./node_modules/.bin/vite preview --port 15446 --strictPort &)
 *   node tools/screenshot-sms.mjs
 *
 * 产物默认落主仓 .agents/reports/hive/hive-sms-service/img/；
 * 可用 SHOT_OUT_DIR 覆盖输出目录、SCREENSHOT_BASE_URL 覆盖预览地址。
 */
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outDir =
  process.env.SHOT_OUT_DIR ??
  path.resolve(repoRoot, "../../.agents/reports/hive/hive-sms-service/img");
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15446";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/node_modules/playwright-core",
  "/Users/kzf/.bun/install/global/node_modules/playwright-core",
  "/Users/kzf/Dev/GitHub/fde2e-workers-v0/node_modules/playwright-core",
  path.join(repoRoot, "node_modules/playwright-core"),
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
if (!playwright) throw new Error("找不到 playwright-core；设置 PLAYWRIGHT_CORE_PATH 指向安装目录");
const { chromium } = playwright;

const chromeCandidates = [
  process.env.CHROME_PATH,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  `${process.env.HOME}/Library/Caches/ms-playwright/chromium-1259/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`,
].filter(Boolean);

const meAccount = {
  id: "u-self",
  username: "hiveowner",
  displayName: "Hive Owner",
  email: "hiveowner@users.hive.internal",
  role: "admin",
  banned: false,
  kind: "personal",
  parentAccountId: null,
  createdVia: "internal",
  mustChangePassword: false,
  initialPasswordExpiresAt: null,
  createdAt: "2026-10-01T02:00:00.000Z",
};
const smsCaps = [
  { capability: "sms:read", source: "grant", expiresAt: null },
  { capability: "sms:send", source: "grant", expiresAt: null },
  { capability: "sms:write", source: "grant", expiresAt: null },
  { capability: "sms:admin", source: "grant", expiresAt: null },
];
const ME_WITH_SMS = {
  account: { ...meAccount },
  mustChangePassword: false,
  capabilities: smsCaps,
  primaryEmail: meAccount.email,
  emails: [],
};
const ME_NO_SMS = {
  account: { ...meAccount, role: "user" },
  mustChangePassword: false,
  capabilities: [],
  primaryEmail: meAccount.email,
  emails: [],
};

const GROUPS = [
  {
    id: "g-ops",
    slug: "ops",
    name: "运营短信",
    description: "登录验证码与业务通知",
    status: "active",
    channelCount: 1,
    signatureCount: 1,
    templateCount: 3,
    createdAt: "2026-12-20T08:00:00.000Z",
    updatedAt: "2026-12-28T08:00:00.000Z",
  },
  {
    id: "g-mkt",
    slug: "marketing",
    name: "营销短信",
    description: "活动触达频道（只读）",
    status: "active",
    channelCount: 1,
    signatureCount: 1,
    templateCount: 1,
    createdAt: "2026-12-21T08:00:00.000Z",
    updatedAt: "2026-12-28T08:00:00.000Z",
  },
];
const TEMPLATES = [
  {
    id: "t-1",
    groupId: "g-ops",
    name: "登录验证码",
    description: "5 分钟有效",
    category: "otp",
    content: "【Hive】您的验证码是{{code}}，5分钟内有效。",
    variables: [{ key: "code", required: true, maxLength: 6 }],
    status: "approved",
    providerRefs: { aliyun: { templateCode: "SMS_100001" } },
    version: 1,
    createdAt: "2026-12-20T08:00:00.000Z",
    updatedAt: "2026-12-20T08:00:00.000Z",
  },
  {
    id: "t-2",
    groupId: "g-ops",
    name: "订单发货通知",
    description: "",
    category: "notification",
    content: "【Hive】您的订单{{order}}已发货，快递单号{{tracking}}，请注意查收。",
    variables: [
      { key: "order", required: true, maxLength: 20 },
      { key: "tracking", required: true, maxLength: 32 },
    ],
    status: "draft",
    providerRefs: {},
    version: 1,
    createdAt: "2026-12-21T08:00:00.000Z",
    updatedAt: "2026-12-21T08:00:00.000Z",
  },
  {
    id: "t-3",
    groupId: "g-ops",
    name: "活动促销通知",
    description: "",
    category: "marketing",
    content: "【Hive】限时优惠{{offer}}，拒收请回复R",
    variables: [{ key: "offer", required: true, maxLength: 20 }],
    status: "submitted",
    providerRefs: { aliyun: { templateCode: "SMS_100003", signName: "Hive" } },
    version: 1,
    createdAt: "2026-12-22T08:00:00.000Z",
    updatedAt: "2026-12-22T08:00:00.000Z",
  },
];
const RAM_ACCOUNTS = [
  {
    id: "ram-1",
    name: "短信主账号",
    description: "运营与通知短信共用",
    accessKeyIdMask: "LTAI••••••••7X2Q",
    status: "active",
  },
  {
    id: "ram-2",
    name: "备用账号",
    description: "灰度与灾备",
    accessKeyIdMask: "LTAI••••••••3K9P",
    status: "disabled",
  },
];
const CHANNELS = [
  {
    id: "c-1",
    groupId: "g-ops",
    name: "阿里云主力",
    provider: "aliyun",
    region: "cn-hangzhou",
    endpoint: "https://dysmsapi.aliyuncs.com/",
    ramAccountId: "ram-1",
    ramAccountName: "短信主账号",
    ramAccountStatus: "active",
    config: { defaultSignName: "Hive" },
    secretsConfigured: true,
    accessKeyIdMask: "LTAI••••••••7X2Q",
    status: "active",
    priority: 100,
    createdAt: "2026-12-20T08:00:00.000Z",
    updatedAt: "2026-12-20T08:00:00.000Z",
  },
];
const SIGNATURES = [
  {
    id: "s-1",
    groupId: "g-ops",
    name: "Hive",
    provider: "aliyun",
    status: "approved",
    notes: "官网与产品通知共用",
    createdAt: "2026-12-20T08:00:00.000Z",
    updatedAt: "2026-12-20T08:00:00.000Z",
  },
  {
    id: "s-2",
    groupId: "g-ops",
    name: "FDE2E",
    provider: "aliyun",
    status: "submitted",
    notes: "审核中",
    createdAt: "2026-12-21T08:00:00.000Z",
    updatedAt: "2026-12-21T08:00:00.000Z",
  },
];
const MESSAGES = [
  {
    id: "m-1",
    groupId: "g-ops",
    channelId: "c-1",
    signatureId: "s-1",
    templateId: "t-1",
    provider: "aliyun",
    providerMessageId: "biz-9001",
    providerRequestId: "req-9001",
    toMasked: "138****8000",
    bodyMasked: "【Hive】您的验证码是••••••，5分钟内有效。",
    status: "delivered",
    errorCode: null,
    errorMessage: null,
    requestId: "req-9001",
    sentAt: "2026-12-28T08:01:00.000Z",
    deliveredAt: "2026-12-28T08:01:02.000Z",
    createdAt: "2026-12-28T08:01:00.000Z",
    updatedAt: "2026-12-28T08:01:02.000Z",
  },
  {
    id: "m-2",
    groupId: "g-ops",
    channelId: "c-1",
    signatureId: "s-1",
    templateId: "t-1",
    provider: "aliyun",
    providerMessageId: null,
    providerRequestId: null,
    toMasked: "+1*******0100",
    bodyMasked: "【Hive】您的验证码是••••••，5分钟内有效。",
    status: "failed",
    errorCode: "isv.MOBILE_NUMBER_ILLEGAL",
    errorMessage: "号码非法",
    requestId: "req-9002",
    sentAt: null,
    deliveredAt: null,
    createdAt: "2026-12-28T08:02:00.000Z",
    updatedAt: "2026-12-28T08:02:00.000Z",
  },
];
const USAGE = {
  summary: { total: 2, sent: 0, delivered: 1, failed: 1, deliveryFailed: 0, segments: 2 },
  items: [
    { provider: "aliyun", groupId: "g-ops", outcome: "delivered", count: 1, segments: 1 },
    { provider: "aliyun", groupId: "g-ops", outcome: "failed", count: 1, segments: 1 },
  ],
  // bucket=day 序列：按 UTC 日聚合，空桶省略；求和等于 summary。
  series: [
    { day: "2026-12-27", total: 1, sent: 0, delivered: 1, failed: 0, deliveryFailed: 0, segments: 1 },
    { day: "2026-12-28", total: 1, sent: 0, delivered: 0, failed: 1, deliveryFailed: 0, segments: 1 },
  ],
};

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

function createMockHandler(state) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const pathname = url.pathname;
    const method = request.method();

    if (pathname === "/api/auth/me") {
      return json(route, state.mode === "forbidden" ? ME_NO_SMS : ME_WITH_SMS);
    }

    if (pathname === "/api/sms/groups" && method === "GET") {
      if (state.mode === "loading") {
        await new Promise((resolve) => setTimeout(resolve, 60_000));
      }
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
      }
      if (state.mode === "forbidden") {
        return json(route, { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      return json(route, { items: state.mode === "empty" ? [] : GROUPS, total: state.mode === "empty" ? 0 : GROUPS.length });
    }

    if (pathname === "/api/sms/groups/g-ops/templates" && method === "GET") {
      return json(route, { items: TEMPLATES });
    }
    if (pathname === "/api/sms/groups/g-ops/channels" && method === "GET") {
      return json(route, { items: CHANNELS });
    }
    if (pathname === "/api/sms/ram-accounts" && method === "GET") {
      return json(route, { items: RAM_ACCOUNTS });
    }
    if (pathname === "/api/sms/groups/g-ops/signatures" && method === "GET") {
      return json(route, { items: SIGNATURES });
    }
    if (pathname === "/api/sms/groups/g-ops/templates/sync-remote" && method === "POST") {
      return json(route, {
        imported: 1,
        updated: 1,
        unchanged: 2,
        skipped: 0,
        items: [
          { key: "SMS_100009", name: "阿里云导入模板", status: "approved", action: "imported" },
        ],
      });
    }
    if (pathname === "/api/sms/groups/g-ops/signatures/sync-remote" && method === "POST") {
      return json(route, {
        imported: 0,
        updated: 1,
        unchanged: 1,
        skipped: 0,
        items: [{ key: "FDE2E", name: "FDE2E", status: "approved", action: "updated" }],
      });
    }
    if (/^\/api\/sms\/templates\/[^/]+\/submit$/.test(pathname) && method === "POST") {
      return json(route, { template: { ...TEMPLATES[1], id: "t-2", status: "submitted" } });
    }
    if (/^\/api\/sms\/templates\/[^/]+\/sync$/.test(pathname) && method === "POST") {
      return json(route, { template: { ...TEMPLATES[0], status: "approved" }, changed: false });
    }
    if (/^\/api\/sms\/signatures\/[^/]+\/submit$/.test(pathname) && method === "POST") {
      return json(route, { signature: { ...SIGNATURES[1], status: "submitted" } });
    }
    if (/^\/api\/sms\/signatures\/[^/]+\/sync$/.test(pathname) && method === "POST") {
      return json(route, { signature: { ...SIGNATURES[1], status: "approved" }, changed: true });
    }
    if (pathname === "/api/sms/groups/g-ops/messages" || pathname === "/api/sms/messages") {
      if (method === "GET") {
        return json(route, { items: MESSAGES, total: MESSAGES.length, page: 1, pageSize: 20 });
      }
    }
    if (pathname === "/api/sms/usage" && method === "GET") {
      return json(route, USAGE);
    }
    if (pathname === "/api/sms/send" && method === "POST") {
      return json(route, { message: { ...MESSAGES[0], id: "m-new", status: "sent" }, duplicate: false });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

const viewports = [
  { label: "375", width: 375, height: 667 },
  { label: "390", width: 390, height: 844 },
  { label: "768", width: 768, height: 1024 },
  { label: "1440", width: 1440, height: 900 },
];

const modes = [
  { name: "loading", readyText: "短信服务" },
  { name: "empty", readyText: "还没有短信分组" },
  { name: "error", readyText: "短信分组暂时无法加载" },
  { name: "forbidden", readyText: "无法查看短信服务" },
  { name: "success", readyText: "启用通道" },
];

async function launchBrowser() {
  let lastError;
  for (const executablePath of chromeCandidates) {
    try {
      return await chromium.launch({ executablePath, headless: true });
    } catch (err) {
      lastError = err;
    }
  }
  throw lastError;
}

await mkdir(outDir, { recursive: true });
const browser = await launchBrowser();
const manifest = [];

try {
  for (const mode of modes) {
    for (const viewport of viewports) {
      const context = await browser.newContext({
        viewport: { width: viewport.width, height: viewport.height },
        colorScheme: "dark",
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript(() => {
        window.localStorage.setItem("theme", "dark");
        window.localStorage.setItem("hive.console.scope", "mine");
      });
      await context.route("**/api/**", createMockHandler({ mode: mode.name }));
      const page = await context.newPage();
      await page.goto(`${baseUrl}/sms`, { waitUntil: "domcontentloaded" });
      await page.getByText(mode.readyText).first().waitFor({ timeout: 10_000 });
      if (mode.name === "loading") {
        await page.getByRole("status").first().waitFor({ timeout: 5000 });
        await page.waitForTimeout(400);
      } else if (mode.name === "error") {
        await page.waitForTimeout(300);
      } else if (mode.name === "forbidden") {
        await page.waitForTimeout(300);
      } else {
        await page.waitForTimeout(400);
      }
      const fileName = `sms-${mode.name}__${viewport.label}.png`;
      await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
      manifest.push({
        state: mode.name,
        path: "/sms",
        viewport: viewport.label,
        theme: "dark",
        file: fileName,
      });
      console.log(`[shot] ${fileName}`);
      await context.close();
    }
  }

  // 成功态各 tab + 发送对话框（1440）
  const tabs = [
    { tab: "模板", state: "templates", readyText: "活动促销通知" },
    { tab: "通道", state: "channels", readyText: "阿里云主力" },
    { tab: "签名", state: "signatures", readyText: "官网与产品通知共用" },
    { tab: "记录", state: "messages", readyText: "138****8000" },
    { tab: "用量", state: "usage", readyText: "按天用量" },
  ];
  for (const item of tabs) {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      colorScheme: "dark",
      locale: "zh-CN",
      deviceScaleFactor: 1,
    });
    await context.addInitScript(() => {
      window.localStorage.setItem("theme", "dark");
      window.localStorage.setItem("hive.console.scope", "mine");
    });
    await context.route("**/api/**", createMockHandler({ mode: "success" }));
    const page = await context.newPage();
    await page.goto(`${baseUrl}/sms`, { waitUntil: "domcontentloaded" });
    await page.getByText("启用通道").first().waitFor({ timeout: 10_000 });
    await page.getByRole("tab", { name: item.tab }).click();
    await page.getByText(item.readyText).first().waitFor({ timeout: 10_000 });
    await page.waitForTimeout(350);
    const fileName = `sms-${item.state}__1440.png`;
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({ state: item.state, path: "/sms", note: `tab=${item.state}（打开后点击「${item.tab}」tab；页面不消费 query）`, viewport: "1440", theme: "dark", file: fileName });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }

  {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      colorScheme: "dark",
      locale: "zh-CN",
      deviceScaleFactor: 1,
    });
    await context.addInitScript(() => {
      window.localStorage.setItem("theme", "dark");
      window.localStorage.setItem("hive.console.scope", "mine");
    });
    await context.route("**/api/**", createMockHandler({ mode: "success" }));
    const page = await context.newPage();
    await page.goto(`${baseUrl}/sms`, { waitUntil: "domcontentloaded" });
    await page.getByRole("button", { name: /近 7 天发送：点击查看统计明细/ }).waitFor({ timeout: 10_000 });
    await page.getByRole("button", { name: /近 7 天发送：点击查看统计明细/ }).click();
    await page.getByRole("dialog").waitFor({ timeout: 5000 });
    await page.getByRole("table", { name: "按天明细" }).waitFor({ timeout: 5000 });
    await page.waitForTimeout(400);
    const fileName = "sms-stats-detail-dialog__1440.png";
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({ state: "stats-detail-dialog", path: "/sms", note: "打开后点击「近 7 天发送」统计卡（点击展开详情对话框）", viewport: "1440", theme: "dark", file: fileName });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }

  {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      colorScheme: "dark",
      locale: "zh-CN",
      deviceScaleFactor: 1,
    });
    await context.addInitScript(() => {
      window.localStorage.setItem("theme", "dark");
      window.localStorage.setItem("hive.console.scope", "mine");
    });
    await context.route("**/api/**", createMockHandler({ mode: "success" }));
    const page = await context.newPage();
    await page.goto(`${baseUrl}/sms`, { waitUntil: "domcontentloaded" });
    await page.getByText("启用通道").first().waitFor({ timeout: 10_000 });
    await page.getByRole("button", { name: "发送短信" }).first().click();
    await page.getByRole("dialog").waitFor({ timeout: 5000 });
    // Dialog + overlay animate in over 100ms (fade/zoom); wait for the animation
    // to settle so the screenshot is a steady-state frame, not a mid-fade one.
    await page.waitForTimeout(400);
    const fileName = "sms-send-dialog__1440.png";
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({ state: "send-dialog", path: "/sms", note: "打开后点击「发送短信」按钮；页面不消费 query", viewport: "1440", theme: "dark", file: fileName });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }

  await writeFile(path.join(outDir, "..", "manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
} finally {
  await browser.close();
}
