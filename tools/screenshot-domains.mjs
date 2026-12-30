/**
 * 域名管理页（/domains）视觉截图矩阵（确定性 mock）
 *
 * 视口：375×667 / 390×844 / 768×1024 / 1440×900
 * 状态：loading / empty / error / forbidden / success + 解析记录视图（1440）+ 新建解析记录对话框（1440）+ 新建通道对话框（1440）。
 *
 * 用法：
 *   (cd apps/web && ./node_modules/.bin/vite build)
 *   (cd apps/web && ./node_modules/.bin/vite preview --port 15446 --strictPort &)
 *   node tools/screenshot-domains.mjs
 *
 * 产物默认落主仓 .agents/reports/hive/hive-domain-dns/img/；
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
  path.resolve(repoRoot, "../../.agents/reports/hive/hive-domain-dns/img");
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15446";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/node_modules/playwright-core",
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

const ME_DOMAINS = {
  account: meAccount,
  mustChangePassword: false,
  capabilities: [
    { capability: "domains:read", source: "manual", expiresAt: null },
    { capability: "domains:write", source: "manual", expiresAt: null },
  ],
  primaryEmail: meAccount.email,
  emails: [],
};

// 无 domains:read 能力（权限不足态）：客户端的 can("domains:read") 关闭。
const ME_NO_DOMAINS = {
  account: meAccount,
  mustChangePassword: false,
  capabilities: [],
  primaryEmail: meAccount.email,
  emails: [],
};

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
  },
  {
    id: "ch-2",
    name: "备用域名通道",
    provider: "aliyun",
    ramAccountId: "ram-2",
    ramAccountName: "备用账号",
    ramAccountStatus: "disabled",
    accessKeyIdMask: "LTAI••••••••3K9P",
    secretsConfigured: true,
    endpoint: "",
    status: "disabled",
    priority: 200,
    lastCheckedAt: "2026-12-27T03:00:00.000Z",
    lastCheckOk: false,
    createdAt: "2026-12-21T08:00:00.000Z",
    updatedAt: "2026-12-27T03:00:00.000Z",
  },
];

const DOMAINS = [
  { domainName: "example.com", domainId: "d-1", channelId: "ch-1", channelName: "主域名通道" },
  { domainName: "example.net", domainId: "d-2", channelId: "ch-1", channelName: "主域名通道" },
];

const RECORDS = [
  {
    recordId: "r-1",
    domainName: "example.com",
    rr: "www",
    type: "A",
    value: "203.0.113.10",
    ttl: 600,
    priority: 0,
    line: "default",
    status: "ENABLE",
  },
  {
    recordId: "r-2",
    domainName: "example.com",
    rr: "@",
    type: "MX",
    value: "mail.example.com",
    ttl: 600,
    priority: 10,
    line: "default",
    status: "ENABLE",
  },
  {
    recordId: "r-3",
    domainName: "example.com",
    rr: "api",
    type: "CNAME",
    value: "api-gateway.example.com",
    ttl: 600,
    priority: 0,
    line: "ct",
    status: "DISABLE",
  },
  // 长 TXT 记录值：验证值列在限定宽度内换行/截断，不覆盖线路/TTL/状态/操作列。
  {
    recordId: "r-4",
    domainName: "example.com",
    rr: "_domainkey",
    type: "TXT",
    value:
      "v=DKIM1; k=rsa; p=MIIBIjANBgkqhkiG9w0BAQEFAAOCAQ8AMIIBCgKCAQEAv3x7lZ0uYb1q2s6jJk8fD9WdX3cV7bN4mQp2rT5yH8kL1sA6zX0cV3bN7mQp4rT9yH2kL5sA8zX1cV6bN3mQp8rT4yH7kL0sA3zX9cV2bN5mQp7rT1yH6kL8sA4zX5cV9bN0mQp3rT2yH8kL7sA1zX6cV4bN9mQp5rT0yH3kL2sA7zX8cV1bN6mQp9rT5yH4kL3sA9zX0",
    ttl: 600,
    priority: 0,
    line: "default",
    status: "ENABLE",
  },
];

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
      return json(route, state.mode === "forbidden" ? ME_NO_DOMAINS : ME_DOMAINS);
    }
    if (pathname === "/api/domains/channels" && method === "GET") {
      if (state.mode === "loading") {
        await new Promise((resolve) => setTimeout(resolve, 60_000));
      }
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
      }
      if (state.mode === "forbidden") {
        return json(route, { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      return json(route, { items: state.mode === "empty" ? [] : CHANNELS });
    }
    if (pathname === "/api/domains/ram-accounts" && method === "GET") {
      return json(route, { items: RAM_ACCOUNTS });
    }
    if (pathname === "/api/domains" && method === "GET") {
      return json(route, {
        items: DOMAINS,
        total: DOMAINS.length,
        page: 1,
        pageSize: 20,
      });
    }
    if (pathname.startsWith("/api/domains/") && pathname.endsWith("/records") && method === "GET") {
      return json(route, { items: RECORDS, total: RECORDS.length, page: 1, pageSize: 20 });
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
  { name: "loading", readyText: "域名管理" },
  { name: "empty", readyText: "还没有域名通道" },
  { name: "error", readyText: "域名通道暂时无法加载" },
  { name: "forbidden", readyText: "无法查看域名管理" },
  { name: "success", readyText: "example.com" },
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

async function newPage(browser) {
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
  return { context, page };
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
      await page.goto(`${baseUrl}/domains`, { waitUntil: "domcontentloaded" });
      await page.getByText(mode.readyText).first().waitFor({ timeout: 10_000 });
      await page.waitForTimeout(400);
      const fileName = `domains-${mode.name}__${viewport.label}.png`;
      await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
      manifest.push({
        state: mode.name,
        path: "/domains",
        viewport: viewport.label,
        theme: "dark",
        file: fileName,
      });
      console.log(`[shot] ${fileName}`);
      await context.close();
    }
  }

  // 解析记录视图（1440）：默认选中首个域名并自动加载解析记录。
  {
    const { context, page } = await newPage(browser);
    await page.goto(`${baseUrl}/domains`, { waitUntil: "domcontentloaded" });
    await page.getByRole("region", { name: "解析记录" }).waitFor({ timeout: 10_000 });
    await page.getByText("203.0.113.10").first().waitFor({ timeout: 10_000 });
    await page.getByTitle(/^v=DKIM1/).first().waitFor({ timeout: 10_000 });
    await page.waitForTimeout(400);
    const fileName = "domains-records__1440.png";
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({
      state: "records",
      path: "/domains",
      note: "默认选中首个域名（example.com）并自动加载解析记录",
      viewport: "1440",
      theme: "dark",
      file: fileName,
    });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }

  // 新建解析记录对话框（1440）
  {
    const { context, page } = await newPage(browser);
    await page.goto(`${baseUrl}/domains`, { waitUntil: "domcontentloaded" });
    await page.getByRole("button", { name: "新建记录" }).first().waitFor({ timeout: 10_000 });
    await page.getByRole("button", { name: "新建记录" }).first().click();
    await page.getByRole("dialog").waitFor({ timeout: 5000 });
    await page.waitForTimeout(400);
    const fileName = "domains-dialog-record-create__1440.png";
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({
      state: "create-record-dialog",
      path: "/domains",
      note: "进入页面后点击「新建记录」打开对话框",
      viewport: "1440",
      theme: "dark",
      file: fileName,
    });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }

  // 新建通道对话框（1440）
  {
    const { context, page } = await newPage(browser);
    await page.goto(`${baseUrl}/domains`, { waitUntil: "domcontentloaded" });
    await page.getByText("example.com").first().waitFor({ timeout: 10_000 });
    await page.getByRole("button", { name: "新建通道" }).first().click();
    await page.getByRole("dialog").waitFor({ timeout: 5000 });
    await page.waitForTimeout(400);
    const fileName = "domains-create-channel-dialog__1440.png";
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({
      state: "create-channel-dialog",
      path: "/domains",
      note: "进入页面后点击「新建通道」打开对话框",
      viewport: "1440",
      theme: "dark",
      file: fileName,
    });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }

  await writeFile(
    path.join(outDir, "..", "manifest-domains.json"),
    JSON.stringify(manifest, null, 2) + "\n",
  );
} finally {
  await browser.close();
}
