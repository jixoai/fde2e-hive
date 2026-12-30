/**
 * 阿里云 RAM 管理页（/aliyun-ram）视觉截图矩阵（确定性 mock）
 *
 * 视口：375×667 / 390×844 / 768×1024 / 1440×900
 * 状态：loading / empty / error / forbidden / success + 新增对话框（1440）。
 *
 * 用法：
 *   (cd apps/web && ./node_modules/.bin/vite build)
 *   (cd apps/web && ./node_modules/.bin/vite preview --port 15446 --strictPort &)
 *   node tools/screenshot-aliyun-ram.mjs
 *
 * 产物默认落主仓 .agents/reports/hive/hive-aliyun-ram/img/；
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
  path.resolve(repoRoot, "../../.agents/reports/hive/hive-aliyun-ram/img");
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

const ME_ADMIN = {
  account: meAccount,
  mustChangePassword: false,
  capabilities: [
    { capability: "sms:read", source: "admin", expiresAt: null },
    { capability: "sms:send", source: "admin", expiresAt: null },
    { capability: "sms:write", source: "admin", expiresAt: null },
    { capability: "sms:admin", source: "admin", expiresAt: null },
  ],
  primaryEmail: meAccount.email,
  emails: [],
};

// 非管理员（无 admin 角色）：/aliyun-ram 专用权限态渲染「仅管理员可查看 RAM 账户」。
const ME_NON_ADMIN = {
  account: { ...meAccount, role: "user" },
  mustChangePassword: false,
  capabilities: [{ capability: "sms:read", source: "manual", expiresAt: null }],
  primaryEmail: meAccount.email,
  emails: [],
};

const ACCOUNTS = [
  {
    id: "ram-1",
    name: "短信主账号",
    description: "运营与通知短信共用",
    accessKeyIdMask: "LTAI••••••••7X2Q",
    secretsConfigured: true,
    status: "active",
    usedBy: [
      { service: "sms", resource: "channel", count: 1 },
      { service: "domain", resource: "channel", count: 1 },
    ],
    usageCount: 2,
    lastCheckedAt: "2026-12-28T08:00:00.000Z",
    lastCheckOk: true,
    createdAt: "2026-12-20T08:00:00.000Z",
    updatedAt: "2026-12-28T08:00:00.000Z",
  },
  {
    id: "ram-2",
    name: "备用账号",
    description: "灰度与灾备",
    accessKeyIdMask: "LTAI••••••••3K9P",
    secretsConfigured: true,
    status: "disabled",
    usedBy: [],
    usageCount: 0,
    lastCheckedAt: "2026-12-27T03:00:00.000Z",
    lastCheckOk: false,
    createdAt: "2026-12-21T08:00:00.000Z",
    updatedAt: "2026-12-27T03:00:00.000Z",
  },
  {
    id: "ram-3",
    name: "灰度测试号",
    description: "",
    accessKeyIdMask: "LTAI••••••••9M4U",
    secretsConfigured: true,
    status: "active",
    usedBy: [],
    usageCount: 0,
    lastCheckedAt: null,
    lastCheckOk: null,
    createdAt: "2026-12-22T08:00:00.000Z",
    updatedAt: "2026-12-22T08:00:00.000Z",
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
    if (pathname === "/api/auth/me") {
      return json(route, state.mode === "forbidden" ? ME_NON_ADMIN : ME_ADMIN);
    }
    if (pathname === "/api/aliyun-ram/accounts" && request.method() === "GET") {
      if (state.mode === "loading") {
        await new Promise((resolve) => setTimeout(resolve, 60_000));
      }
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
      }
      if (state.mode === "forbidden") {
        return json(route, { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      return json(route, { items: state.mode === "empty" ? [] : ACCOUNTS });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${request.method()} ${pathname}` }, 404);
  };
}

const viewports = [
  { label: "375", width: 375, height: 667 },
  { label: "390", width: 390, height: 844 },
  { label: "768", width: 768, height: 1024 },
  { label: "1440", width: 1440, height: 900 },
];

const modes = [
  { name: "loading", readyText: "阿里云 RAM" },
  { name: "empty", readyText: "还没有 RAM 账户" },
  { name: "error", readyText: "阿里云 RAM 账户列表暂时无法加载" },
  { name: "forbidden", readyText: "仅管理员可查看 RAM 账户" },
  { name: "success", readyText: "短信主账号" },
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
      await page.goto(`${baseUrl}/aliyun-ram`, { waitUntil: "domcontentloaded" });
      await page.getByText(mode.readyText).first().waitFor({ timeout: 10_000 });
      await page.waitForTimeout(400);
      const fileName = `aliyun-ram-${mode.name}__${viewport.label}.png`;
      await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
      manifest.push({
        state: mode.name,
        path: "/aliyun-ram",
        viewport: viewport.label,
        theme: "dark",
        file: fileName,
      });
      console.log(`[shot] ${fileName}`);
      await context.close();
    }
  }

  // 新增对话框（1440）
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
    await page.goto(`${baseUrl}/aliyun-ram`, { waitUntil: "domcontentloaded" });
    await page.getByText("短信主账号").first().waitFor({ timeout: 10_000 });
    await page.getByRole("button", { name: "新增账户" }).first().click();
    await page.getByRole("dialog").waitFor({ timeout: 5000 });
    await page.waitForTimeout(400);
    const fileName = "aliyun-ram-create-dialog__1440.png";
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({ state: "create-dialog", path: "/aliyun-ram", note: "打开后点击「新增账户」按钮；页面不消费 query", viewport: "1440", theme: "dark", file: fileName });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }

  await writeFile(path.join(outDir, "..", "manifest-aliyun-ram.json"), JSON.stringify(manifest, null, 2) + "\n");
} finally {
  await browser.close();
}
