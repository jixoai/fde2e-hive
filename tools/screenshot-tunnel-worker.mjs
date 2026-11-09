/**
 * 通道管理 UI 截图矩阵（change tunnel-worker-service）
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web build
 *   pnpm --filter @fde2e-hive/web preview --port 15435 --strictPort &
 *   node tools/screenshot-tunnel-worker.mjs
 *
 * 依赖本机 playwright-core（不引入仓库依赖）；默认候选见下，可用 PLAYWRIGHT_CORE_PATH 覆盖。
 * 产物：`.agents/reports/hive/tunnel-worker/shots/<state>__<width>__<theme>.png` + manifest.json
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 */
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outDir = path.join(repoRoot, ".agents/reports/hive/tunnel-worker/shots");
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15435";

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

const now = "2026-11-09T08:00:00.000Z";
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

function frpcOf(channel) {
  return {
    serverAddr: "tunnel.fde2e.com",
    serverPort: 13790,
    tls: true,
    customDomain: channel.fqdn,
    subdomain: channel.subdomain,
    subdomainHost: "site.fde2e.com",
    proxyName: channel.proxyName,
    targetHost: channel.targetHost,
    targetPort: channel.targetPort,
  };
}

const channels = [
  {
    id: "chan-1",
    userId: "acct-main",
    username: "hiveadmin",
    serviceSlug: "app",
    subdomain: "app-hiveadmin",
    proxyName: "tunnel-chan-1",
    fqdn: "app-hiveadmin.site.fde2e.com",
    url: "https://app-hiveadmin.site.fde2e.com",
    targetHost: "127.0.0.1",
    targetPort: 8788,
    status: "active",
    expiresAt: "2026-12-09T08:00:00.000Z",
    createdAt: "2026-11-01T09:12:00.000Z",
    revokedAt: null,
  },
  {
    id: "chan-2",
    userId: "acct-main",
    username: "hiveadmin",
    serviceSlug: "web",
    subdomain: "web-hiveadmin",
    proxyName: "tunnel-chan-2",
    fqdn: "web-hiveadmin.site.fde2e.com",
    url: "https://web-hiveadmin.site.fde2e.com",
    targetHost: "127.0.0.1",
    targetPort: 8788,
    status: "expired",
    expiresAt: "2026-11-05T08:00:00.000Z",
    createdAt: "2026-10-06T08:00:00.000Z",
    revokedAt: null,
  },
  {
    id: "chan-3",
    userId: "acct-alice",
    username: "alice01",
    serviceSlug: "docs",
    subdomain: "docs-alice01",
    proxyName: "tunnel-chan-3",
    fqdn: "docs-alice01.site.fde2e.com",
    url: "https://docs-alice01.site.fde2e.com",
    targetHost: "127.0.0.1",
    targetPort: 3000,
    status: "revoked",
    expiresAt: "2026-12-20T08:00:00.000Z",
    createdAt: "2026-10-20T03:20:00.000Z",
    revokedAt: "2026-11-06T10:00:00.000Z",
  },
].map((channel) => ({ ...channel, frpc: frpcOf(channel) }));

const tunnelOptions = {
  siteDomain: "site.fde2e.com",
  serviceSlugs: ["app", "web", "docs", "portal", "console", "chat", "blog", "shop", "status"],
  maxActiveChannels: 5,
  dailyCreateLimit: 10,
  expiresDays: 30,
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13790, tls: true },
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  username: "hiveadmin",
  example: "app-hiveadmin.site.fde2e.com",
};

const createdChannel = {
  ...channels[0],
  id: "chan-new",
  fqdn: "chat-hiveadmin.site.fde2e.com",
  url: "https://chat-hiveadmin.site.fde2e.com",
  subdomain: "chat-hiveadmin",
  proxyName: "tunnel-chan-new",
  serviceSlug: "chat",
  createdAt: now,
  expiresAt: "2026-12-09T08:00:00.000Z",
  status: "active",
  revokedAt: null,
};
createdChannel.frpc = frpcOf(createdChannel);

const createdResponse = {
  channel: createdChannel,
  token: "tok_demo_只用于截图",
  frpcToml: `# FDE2E 官方通道 frpc 配置（令牌仅本次显示，请妥善保存）
serverAddr = "tunnel.fde2e.com"
serverPort = 13790
transport.tls.enable = true
metadatas.channelId = "chan-new"
metadatas.channelToken = "tok_demo_只用于截图"

[[proxies]]
name = "tunnel-chan-new"
type = "http"
localIP = "127.0.0.1"
localPort = 8788
subdomain = "chat-hiveadmin"
`,
};

function json(route, body, status = 200) {
  return route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
}

const sleep = (ms) => new Promise((resolve) => setTimeout(resolve, ms));

function createMockHandler(state) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const pathname = url.pathname;
    const method = request.method();

    if (pathname === "/api/auth/me") {
      return json(route, { account: state.me ?? meAccount, mustChangePassword: false, capabilities: [] });
    }
    if (pathname === "/api/tunnels/options") return json(route, tunnelOptions);
    if (pathname === "/api/tunnels" && method === "GET") {
      if (state.mode === "loading") {
        await sleep(15_000);
        return json(route, { total: 0, page: 1, pageSize: 20, items: [] });
      }
      if (state.mode === "error") {
        return json(route, { code: "E_INTERNAL", message: "隧道服务暂时不可用" }, 500);
      }
      if (state.mode === "empty") {
        return json(route, { total: 0, page: 1, pageSize: 20, items: [] });
      }
      const visible = state.userView
        ? channels.filter((channel) => channel.id !== "chan-3")
        : channels;
      return json(route, { total: visible.length, page: 1, pageSize: 20, items: visible });
    }
    if (pathname === "/api/tunnels" && method === "POST") {
      return json(route, createdResponse, 201);
    }
    if (/^\/api\/tunnels\/[^/]+$/.test(pathname) && method === "DELETE") {
      return json(route, { ok: true, revoked: true, channel: createdChannel });
    }
    if (pathname === "/api/admin/accounts") {
      return json(route, {
        total: 1,
        page: 1,
        pageSize: 100,
        items: [{ ...meAccount, capabilities: [] }],
      });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

const states = [
  { name: "tunnels-list", path: "/tunnels", state: { mode: "list" } },
  {
    name: "tunnels-user-list",
    path: "/tunnels",
    state: { mode: "list", userView: true, me: { ...meAccount, role: "user" } },
  },
  { name: "tunnels-empty", path: "/tunnels", state: { mode: "empty" } },
  { name: "tunnels-loading", path: "/tunnels", state: { mode: "loading" } },
  { name: "tunnels-error", path: "/tunnels", state: { mode: "error" } },
  {
    name: "tunnels-create-dialog",
    path: "/tunnels",
    state: { mode: "list" },
    setup: async (page) => {
      await page.getByRole("button", { name: "创建通道" }).click();
      await page.getByRole("dialog").waitFor();
      await page.getByRole("heading", { name: "创建通道" }).waitFor();
    },
  },
  {
    name: "tunnels-config-dialog",
    path: "/tunnels",
    state: { mode: "list" },
    setup: async (page) => {
      await page.getByRole("button", { name: "创建通道" }).click();
      await page.getByRole("dialog").waitFor();
      await page.getByRole("button", { name: "创建", exact: true }).click();
      await page.getByRole("heading", { name: "通道已创建 · frpc 配置" }).waitFor();
    },
  },
  {
    name: "tunnels-revoke-dialog",
    path: "/tunnels",
    state: { mode: "list" },
    setup: async (page) => {
      await page.getByRole("button", { name: "吊销", exact: true }).first().click();
      await page.getByRole("alertdialog").waitFor();
    },
  },
  { name: "account-entry", path: "/", state: { mode: "list" } },
  { name: "admin-sidebar-entry", path: "/admin/accounts", state: { mode: "list" } },
];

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
        const state = { ...stateDef.state };
        await context.route("**/api/**", createMockHandler(state));
        const page = await context.newPage();
        await page.goto(`${baseUrl}${stateDef.path}`, { waitUntil: "domcontentloaded" });
        await page.locator("h1").first().waitFor({ timeout: 10_000 });
        await page.waitForTimeout(350);
        if (stateDef.name.endsWith("-error")) {
          await page.waitForTimeout(1800);
        }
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
