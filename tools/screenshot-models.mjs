/**
 * 模型管理控制台（/apps/models）视觉截图矩阵
 *
 * 四档视口（375×667 / 390×844 / 768×1024 / 1440×900）× 五态
 * （加载 loading / 空 empty / 错误 error / 权限不足 forbidden / 成功 success）。
 * 所有 API 走 mock（确定性数据，不触真实后端/生产）。
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web build
 *   pnpm --filter @fde2e-hive/web preview --port 15446 --strictPort &
 *   node tools/screenshot-models.mjs
 *
 * 产物默认落本仓 openspec/changes/hive-model-manager/evidence/web-console/；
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
  path.join(repoRoot, "openspec/changes/hive-model-manager/evidence/web-console");
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15446";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/node_modules/playwright-core",
  "/Users/kzf/.bun/install/global/node_modules/playwright-core",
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
const ME = {
  account: meAccount,
  mustChangePassword: false,
  capabilities: [],
  primaryEmail: meAccount.email,
  emails: [],
};

const PROFILES = [
  {
    id: "mp-1",
    name: "V1 视觉文本模型",
    description: "只配带视觉的文本模型，图片/视频由应用侧用 skills 模拟生成",
    scope: "shared",
    deviceId: null,
    version: 3,
    config: {
      schemaVersion: 2,
      providers: [
        {
          id: "a6api",
          name: "A6API",
          access: { type: "api-key", ref: "secret:API_KEY" },
          wire: {
            text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" },
            image: { type: "openai-images", baseUrl: "https://api.a6api.com/v1" },
            video: { type: "openai-videos", baseUrl: "https://api.a6api.com/v1", job: "async" },
          },
        },
      ],
      models: [
        {
          id: "deepseek-v4.1-flash",
          providerId: "a6api",
          kind: "text",
          capabilities: { input: ["text", "image"], contextWindow: 1000000, maxOutputTokens: 128000 },
        },
        { id: "gpt-image-2", providerId: "a6api", kind: "image", capabilities: { input: ["text"] } },
        { id: "MiniMax-H3-Max", providerId: "a6api", kind: "video", capabilities: { input: ["text"] } },
      ],
      routes: {
        text: "a6api/deepseek-v4.1-flash",
        vision: "a6api/deepseek-v4.1-flash",
        image: "a6api/gpt-image-2",
        video: "a6api/MiniMax-H3-Max",
      },
      credentials: { API_KEY: "••••••••" },
    },
    createdAt: "2026-12-10T08:00:00.000Z",
    updatedAt: "2026-12-20T09:30:00.000Z",
  },
  {
    id: "mp-2",
    name: "Void 团队模板",
    description: "团队共享的视觉文本模型组合（仅文本 + 视觉路由）",
    scope: "shared",
    deviceId: null,
    version: 1,
    config: {
      schemaVersion: 2,
      providers: [
        {
          id: "a6api",
          access: { type: "api-key", ref: "secret:API_KEY" },
          wire: { text: { type: "openai-chat-completions", baseUrl: "https://api.a6api.com/v1" } },
        },
      ],
      models: [
        {
          id: "deepseek-v4.1-flash",
          providerId: "a6api",
          kind: "text",
          capabilities: { input: ["text", "image"] },
        },
      ],
      routes: {
        text: "a6api/deepseek-v4.1-flash",
        vision: "a6api/deepseek-v4.1-flash",
      },
      credentials: { API_KEY: "••••••••" },
    },
    createdAt: "2026-12-12T08:00:00.000Z",
    updatedAt: "2026-12-19T12:00:00.000Z",
  },
];

const DEVICES = [
  {
    deviceId: "mac-void-workstation-01",
    name: "MacBook Pro（Void）",
    platform: "macOS",
    appVersion: "0.1.0",
    online: true,
    activeProfileId: "mp-1",
    lastSeenAt: "2026-12-21T09:59:00.000Z",
    createdAt: "2026-12-01T08:00:00.000Z",
    updatedAt: "2026-12-21T09:59:00.000Z",
  },
  {
    deviceId: "win-void-studio-02",
    name: "Windows 工作站（Void）",
    platform: "Windows",
    appVersion: "0.1.0",
    online: false,
    activeProfileId: null,
    lastSeenAt: "2026-12-20T18:10:00.000Z",
    createdAt: "2026-12-02T08:00:00.000Z",
    updatedAt: "2026-12-20T18:10:00.000Z",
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
    if (pathname === "/api/auth/me") return json(route, ME);
    if (pathname === "/api/models/profiles" && method === "GET") {
      if (state.mode === "loading") await new Promise((resolve) => setTimeout(resolve, 60_000));
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
      }
      if (state.mode === "forbidden") {
        return json(route, { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      return json(route, { items: state.mode === "empty" ? [] : PROFILES });
    }
    if (pathname === "/api/models/devices" && method === "GET") {
      if (state.mode === "loading") await new Promise((resolve) => setTimeout(resolve, 60_000));
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用，请稍后重试" }, 500);
      }
      if (state.mode === "forbidden") {
        return json(route, { code: "E_FORBIDDEN", message: "当前账号没有执行此操作的权限" }, 403);
      }
      return json(route, { items: state.mode === "empty" ? [] : DEVICES });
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
  { name: "loading", readyText: "模型管理" },
  { name: "empty", readyText: "还没有模型配置档" },
  { name: "error", readyText: "模型配置档暂时无法加载" },
  { name: "forbidden", readyText: "权限不足" },
  { name: "success", readyText: "V1 视觉文本模型" },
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
      await page.goto(`${baseUrl}/apps/models`, { waitUntil: "domcontentloaded" });
      await page.getByText("模型管理").first().waitFor({ timeout: 10_000 });
      if (mode.name === "loading") {
        await page.getByRole("status", { name: "模型配置档加载中" }).waitFor({ timeout: 5000 });
        await page.waitForTimeout(400);
      } else if (mode.name === "error") {
        await page.getByText("模型配置档暂时无法加载").first().waitFor({ timeout: 10_000 });
        await page.waitForTimeout(300);
      } else if (mode.name === "forbidden") {
        await page.getByText("权限不足").first().waitFor({ timeout: 10_000 });
        await page.waitForTimeout(300);
      } else {
        await page.getByText(mode.readyText).first().waitFor({ timeout: 10_000 });
        await page.waitForTimeout(400);
      }
      const fileName = `models-${mode.name}__${viewport.label}.png`;
      await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
      manifest.push({
        state: mode.name,
        path: "/apps/models",
        viewport: viewport.label,
        theme: "dark",
        file: fileName,
      });
      console.log(`[shot] ${fileName}`);
      await context.close();
    }
  }
  // One extra evidence shot of the devices tab on desktop.
  {
    const context = await browser.newContext({
      viewport: { width: 1440, height: 900 },
      colorScheme: "dark",
      locale: "zh-CN",
      deviceScaleFactor: 1,
    });
    await context.addInitScript(() => {
      window.localStorage.setItem("theme", "dark");
    });
    await context.route("**/api/**", createMockHandler({ mode: "success" }));
    const page = await context.newPage();
    await page.goto(`${baseUrl}/apps/models`, { waitUntil: "domcontentloaded" });
    await page.getByText("V1 视觉文本模型").first().waitFor({ timeout: 10_000 });
    await page.getByRole("tab", { name: "设备" }).click();
    await page.getByText("MacBook Pro（Void）").first().waitFor({ timeout: 10_000 });
    await page.waitForTimeout(400);
    const fileName = "models-devices__1440.png";
    await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
    manifest.push({ state: "devices", path: "/apps/models?tab=devices", viewport: "1440", theme: "dark", file: fileName });
    console.log(`[shot] ${fileName}`);
    await context.close();
  }
  await writeFile(path.join(outDir, "manifest.json"), JSON.stringify(manifest, null, 2) + "\n");
} finally {
  await browser.close();
}
