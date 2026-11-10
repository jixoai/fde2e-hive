/**
 * 「我的 WebRTC」页截图矩阵（change feat-hive-turn-selfservice）
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web build
 *   pnpm --filter @fde2e-hive/web preview --port 15436 --strictPort &
 *   node tools/screenshot-turn-selfservice.mjs
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物默认落**主仓** `.agents/reports/hive/turn-selfservice/shots/`（可用 SHOT_OUT_DIR 覆盖）。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 */
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
/** SHOT_SET=after（默认）＝新 UI 矩阵；SHOT_SET=before＝改动前基线（账户中心无入口、/webrtc 不存在） */
const shotSet = process.env.SHOT_SET === "before" ? "before" : "after";
const outDir =
  process.env.SHOT_OUT_DIR ??
  path.join(
    repoRoot,
    "..",
    "..",
    ".agents/reports/hive/turn-selfservice",
    shotSet === "before" ? "shots-before" : "shots",
  );
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15436";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/Users/kzf/Development/GitHub/jixoai/fde2e/apps/chat-surface-ref/node_modules/playwright-core",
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
if (!playwright) {
  throw new Error("找不到 playwright-core；设置 PLAYWRIGHT_CORE_PATH 指向安装目录");
}
const { chromium } = playwright;

const chromeCandidates = [
  process.env.CHROME_PATH,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  `${process.env.HOME}/Library/Caches/ms-playwright/chromium-1248/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`,
].filter(Boolean);

const meAccount = {
  id: "acct-main",
  username: "hiveadmin",
  displayName: "Hive 管理员",
  email: "hiveadmin@users.hive.internal",
  role: "admin",
  banned: false,
  kind: "personal",
  parentAccountId: null,
  createdVia: "internal",
  mustChangePassword: false,
  initialPasswordExpiresAt: null,
  createdAt: "2026-10-01T02:00:00.000Z",
};

const TURN_USERNAME = `${Math.floor(Date.now() / 1000) + 3600}:hive-hiveadmin`;

function iceBody(expiresAt) {
  return {
    iceServers: [
      { urls: ["stun:webrtc.fde2e.com:3478"] },
      {
        urls: [
          "turn:webrtc.fde2e.com:3479?transport=udp",
          "turn:webrtc.fde2e.com:3479?transport=tcp",
        ],
        username: TURN_USERNAME,
        credential: "demo-credential-for-screenshot",
      },
    ],
    ttl: 3600,
    expiresAt,
    quota: { used: 3, limit: 200, concurrentUsed: 1, concurrentLimit: 8 },
  };
}

function json(route, body, status = 200, headers = {}) {
  return route.fulfill({
    status,
    contentType: "application/json",
    headers,
    body: JSON.stringify(body),
  });
}

function createMockHandler(state) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const pathname = url.pathname;
    const method = request.method();

    if (pathname === "/api/auth/me") {
      return json(route, { account: meAccount, mustChangePassword: false, capabilities: [] });
    }
    if (pathname === "/api/webrtc/ice" && method === "GET") {
      if (state.mode === "success") {
        return json(route, iceBody(new Date(Date.now() + 3599_000).toISOString()));
      }
      if (state.mode === "expired") {
        return json(route, iceBody(new Date(Date.now() - 60_000).toISOString()));
      }
      if (state.mode === "quota-error") {
        return json(
          route,
          { code: "E_TURN_DAILY_QUOTA", message: "24 小时 TURN 凭证签发额度已用尽" },
          429,
          { "Retry-After": "1800" },
        );
      }
      if (state.mode === "banned") {
        // 403 E_TURN_BANNED（worker 封禁原样透传；change fix-webrtc-ice-hardening 补矩阵态）
        return json(
          route,
          { code: "E_TURN_BANNED", message: "该账号已被封禁，无法签发 TURN 凭证" },
          403,
        );
      }
      if (state.mode === "network-error") {
        // 网络层失败（fetch reject → 页面「凭证获取失败 / 网络异常」分支；
        // change fix-webrtc-ice-hardening 补矩阵态：区别于 503 服务错误）
        return route.abort("failed");
      }
      if (state.mode === "service-error") {
        return json(
          route,
          { code: "E_UNAVAILABLE", message: "WebRTC 服务暂时不可用，请稍后重试" },
          503,
        );
      }
      return json(route, iceBody(new Date(Date.now() + 3599_000).toISOString()));
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

async function clickIssue(page) {
  await page.getByRole("button", { name: "获取临时凭证" }).click();
}

const beforeStates = [
  { name: "before-account", path: "/", state: { mode: "idle" } },
  {
    name: "before-webrtc-absent",
    path: "/webrtc",
    state: { mode: "idle" },
    readyText: "页面不存在",
  },
];

const afterStates = [
  { name: "webrtc-idle", path: "/webrtc", state: { mode: "idle" } },
  {
    name: "webrtc-success",
    path: "/webrtc",
    state: { mode: "success" },
    setup: async (page) => {
      await clickIssue(page);
      await page.getByLabel("iceServers JSON").waitFor();
    },
  },
  {
    name: "webrtc-expired",
    path: "/webrtc",
    state: { mode: "expired" },
    setup: async (page) => {
      await clickIssue(page);
      await page.getByText("凭证已过期，请重新获取").waitFor();
    },
  },
  {
    name: "webrtc-quota-error",
    path: "/webrtc",
    state: { mode: "quota-error" },
    setup: async (page) => {
      await clickIssue(page);
      await page.getByText("今日 TURN 凭证配额已用尽").waitFor();
    },
  },
  {
    name: "webrtc-banned-error",
    path: "/webrtc",
    state: { mode: "banned" },
    setup: async (page) => {
      await clickIssue(page);
      await page.getByText("该账号已被禁用 WebRTC 凭证").waitFor();
    },
  },
  {
    name: "webrtc-network-error",
    path: "/webrtc",
    state: { mode: "network-error" },
    setup: async (page) => {
      await clickIssue(page);
      await page.getByText("凭证获取失败").waitFor();
    },
  },
  {
    name: "webrtc-service-error",
    path: "/webrtc",
    state: { mode: "service-error" },
    setup: async (page) => {
      await clickIssue(page);
      await page.getByText("WebRTC 服务暂时不可用", { exact: true }).waitFor();
    },
  },
  {
    name: "account-entry",
    path: "/",
    state: { mode: "idle" },
    setup: async (page) => {
      await page.getByText("我的 WebRTC").first().waitFor();
    },
  },
  {
    name: "shell-menu-entry",
    path: "/webrtc",
    state: { mode: "idle" },
    setup: async (page) => {
      await page.getByRole("button", { name: "账户菜单" }).click();
      await page.getByText("我的 WebRTC").last().waitFor();
    },
  },
];

const states = shotSet === "before" ? beforeStates : afterStates;

const viewports = [
  { label: "390", width: 390, height: 844 },
  { label: "1280", width: 1280, height: 900 },
];
const themes = ["light", "dark"];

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
  for (const stateDef of states) {
    for (const viewport of viewports) {
      for (const theme of themes) {
        const context = await browser.newContext({
          viewport: { width: viewport.width, height: viewport.height },
          colorScheme: theme,
          locale: "zh-CN",
          deviceScaleFactor: 1,
        });
        await context.addInitScript((themeValue) => {
          window.localStorage.setItem("theme", themeValue);
        }, theme);
        await context.route("**/api/**", createMockHandler(stateDef.state));
        const page = await context.newPage();
        await page.goto(`${baseUrl}${stateDef.path}`, { waitUntil: "domcontentloaded" });
        if (stateDef.readyText) {
          await page.getByText(stateDef.readyText).first().waitFor({ timeout: 10_000 });
        } else {
          await page.locator("h1").first().waitFor({ timeout: 10_000 });
        }
        await page.waitForTimeout(300);
        if (stateDef.setup) {
          await stateDef.setup(page);
          await page.waitForTimeout(250);
        }
        const fileName = `${stateDef.name}__${viewport.label}__${theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
        manifest.push({
          state: stateDef.name,
          path: stateDef.path,
          viewport: viewport.label,
          theme,
          file: fileName,
        });
        console.log(`[shot] ${fileName}`);
        await context.close();
      }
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
