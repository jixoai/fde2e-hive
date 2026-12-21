/**
 * Token API 控制台（/apps/token-api）视觉截图矩阵
 *
 * 四档视口（375×667 / 390×844 / 768×1024 / 1440×900）× 五态
 * （加载 loading / 空 empty / 错误 error / 权限不足 forbidden / 成功 success）。
 * 所有 API 走 mock（确定性数据，不触真实后端/生产）。
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web build
 *   pnpm --filter @fde2e-hive/web preview --port 15446 --strictPort &
 *   node tools/screenshot-token-api.mjs
 *
 * 产物默认落本仓 openspec/changes/archive/2026-12-21-token-api-service/evidence/web-console/；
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
  path.join(repoRoot, "openspec/changes/archive/2026-12-21-token-api-service/evidence/web-console");
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15446";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/Users/kzf/.bun/install/global/node_modules/playwright-core",
  "/Users/kzf/Dev/GitHub/fde2e-workers-v0/node_modules/playwright-core",
  "/Users/kzf/Dev/GitHub/jixoai/open-intelligent-nsh/node_modules/playwright-core",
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
  `${process.env.HOME}/Library/Caches/ms-playwright/chromium-1248/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`,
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
const ME = {
  account: meAccount,
  mustChangePassword: false,
  capabilities: [],
  primaryEmail: meAccount.email,
  emails: [],
};

const TEMPLATES = [
  {
    id: "t-1",
    accountId: "u-self",
    name: "Magpie 线路",
    description: "Magpie 默认线路配置",
    body: '{"listen":"127.0.0.1:18899","apiKey":"{{apiKey}}","injectHeaders":{"Authorization":"Bearer {{apiKey}}"},"routes":[{"id":"magpie","kind":"direct","server":"magpie.aiweb.xin:28444","serverName":"magpie.aiweb.xin"}]}',
    params: [
      { key: "apiKey", label: "API Key", secret: true, placeholder: "输入 Magpie API Key" },
    ],
    version: 2,
    usedBy: 1,
    createdAt: "2026-12-10T08:00:00.000Z",
    updatedAt: "2026-12-18T09:30:00.000Z",
  },
  {
    id: "t-2",
    accountId: "u-self",
    name: "备用线路",
    description: "备用网关线路",
    body: '{"listen":"127.0.0.1:18900","apiKey":"{{apiKey}}","routes":[{"id":"backup","server":"backup.example.com:443"}]}',
    params: [{ key: "apiKey", label: "API Key", secret: true }],
    version: 1,
    usedBy: 0,
    createdAt: "2026-12-12T08:00:00.000Z",
    updatedAt: "2026-12-12T08:00:00.000Z",
  },
];

const CODES = [
  {
    id: "c-1",
    accountId: "u-self",
    name: "设计部",
    codeMasked: "TK-AB12…WXYZ",
    status: "active",
    maxDevices: 3,
    deviceCount: 2,
    onlineCount: 1,
    template: { id: "t-1", name: "Magpie 线路", version: 2 },
    params: { apiKey: "••••••••" },
    appliedAt: "2026-12-18T09:35:00.000Z",
    revokedAt: null,
    createdAt: "2026-12-17T10:00:00.000Z",
    updatedAt: "2026-12-18T09:35:00.000Z",
  },
  {
    id: "c-2",
    accountId: "u-self",
    name: "研发组",
    codeMasked: "TK-CD34…YZ12",
    status: "revoked",
    maxDevices: 5,
    deviceCount: 0,
    onlineCount: 0,
    template: null,
    params: {},
    appliedAt: null,
    revokedAt: "2026-12-20T12:00:00.000Z",
    createdAt: "2026-12-15T10:00:00.000Z",
    updatedAt: "2026-12-20T12:00:00.000Z",
  },
];

function json(route, body, status = 200) {
  return route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
}

function createMockHandler(state) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const pathname = url.pathname;
    const method = request.method();

    if (pathname === "/api/auth/me") return json(route, ME);
    if (pathname === "/api/token-api/codes" && method === "GET") {
      if (state.mode === "loading") {
        await new Promise((resolve) => setTimeout(resolve, 60_000));
      }
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
      }
      if (state.mode === "forbidden") {
        return json(route, { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      return json(route, { items: state.mode === "empty" ? [] : CODES });
    }
    if (pathname === "/api/token-api/templates" && method === "GET") {
      if (state.mode === "loading") {
        await new Promise((resolve) => setTimeout(resolve, 60_000));
      }
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
      }
      if (state.mode === "forbidden") {
        return json(route, { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      return json(route, { items: state.mode === "empty" ? [] : TEMPLATES });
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
  { name: "loading", readyText: "Token API" },
  { name: "empty", readyText: "Token API" },
  { name: "error", readyText: "Token API" },
  { name: "forbidden", readyText: "Token API" },
  { name: "success", readyText: "设计部" },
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
      });
      await context.route("**/api/**", createMockHandler({ mode: mode.name }));
      const page = await context.newPage();
      await page.goto(`${baseUrl}/apps/token-api`, { waitUntil: "domcontentloaded" });
      await page.getByText("Token API").first().waitFor({ timeout: 10_000 });
      if (mode.name === "loading") {
        await page.getByRole("status", { name: "Token API 授权码加载中" }).waitFor({ timeout: 5000 });
        await page.waitForTimeout(500);
      } else if (mode.name === "error") {
        await page.getByText("加载失败").first().waitFor({ timeout: 10_000 }).catch(async () => {
          await page.getByText("重试").first().waitFor({ timeout: 10_000 });
        });
        await page.waitForTimeout(400);
      } else if (mode.name === "forbidden") {
        await page.getByText("权限不足").first().waitFor({ timeout: 10_000 });
        await page.waitForTimeout(400);
      } else {
        await page.getByText(mode.readyText).first().waitFor({ timeout: 10_000 });
        await page.waitForTimeout(500);
      }
      const fileName = `token-api-${mode.name}__${viewport.label}.png`;
      await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
      manifest.push({
        state: mode.name,
        path: "/apps/token-api",
        viewport: viewport.label,
        theme: "dark",
        file: fileName,
      });
      console.log(`[shot] ${fileName}`);
      await context.close();
    }
  }
} finally {
  await browser.close();
}

await writeFile(
  path.join(outDir, "manifest.json"),
  JSON.stringify({ generatedAt: new Date().toISOString(), baseUrl, shots: manifest }, null, 2),
);
console.log(`[shot] 完成 ${manifest.length} 张 → ${outDir}`);
