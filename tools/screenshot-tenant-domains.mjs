/**
 * 租户域名 change UI 截图矩阵（change tenant-domains-and-site-worker）
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web build
 *   pnpm --filter @fde2e-hive/web preview --port 15435 --strictPort &
 *   node tools/screenshot-tenant-domains.mjs
 *
 * 依赖本机 playwright-core（不在本仓依赖内，避免为一次性审计引入重型依赖）：
 *   PLAYWRIGHT_CORE_PATH=/path/to/playwright-core node tools/screenshot-tenant-domains.mjs
 * 默认候选：主仓 apps/chat-surface-ref/node_modules/playwright-core。
 *
 * 产物：`.agents/reports/hive/tenant-domains/shots/<state>__<width>__<theme>.png`
 *       + manifest.json（state/viewport/theme/file）。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 */
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outDir = path.join(repoRoot, ".agents/reports/hive/tenant-domains/shots");
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15442";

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
    // 继续尝试下一个
  }
}
if (!playwright) {
  throw new Error(
    "找不到 playwright-core；设置 PLAYWRIGHT_CORE_PATH 指向 playwright-core 安装目录",
  );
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

const domains = [
  {
    id: "dom-1",
    userId: "acct-main",
    username: "hiveadmin",
    serviceSlug: "app",
    fqdn: "app-hiveadmin.site.fde2e.com",
    url: "https://app-hiveadmin.site.fde2e.com",
    targetKind: "upstream",
    target: "http://127.0.0.1:8080",
    status: "active",
    createdAt: "2026-11-01T09:12:00.000Z",
    releasedAt: null,
    cooldownUntil: null,
  },
  {
    id: "dom-2",
    userId: "acct-main",
    username: "hiveadmin",
    serviceSlug: "web",
    fqdn: "web-hiveadmin.site.fde2e.com",
    url: "https://web-hiveadmin.site.fde2e.com",
    targetKind: "channel",
    target: "http://127.0.0.1:3000",
    status: "released",
    createdAt: "2026-10-20T03:20:00.000Z",
    releasedAt: "2026-11-05T10:00:00.000Z",
    cooldownUntil: "2026-12-05T10:00:00.000Z",
  },
  {
    id: "dom-3",
    userId: "acct-alice",
    username: "alice01",
    serviceSlug: "docs",
    fqdn: "docs-alice01.site.fde2e.com",
    url: "https://docs-alice01.site.fde2e.com",
    targetKind: "upstream",
    target: "https://docs.example.com",
    status: "active",
    createdAt: "2026-10-28T07:40:00.000Z",
    releasedAt: null,
    cooldownUntil: null,
  },
];

const subAccounts = [
  {
    id: "acct-sub-1",
    username: "childone",
    displayName: "子账号一",
    email: "childone@users.hive.internal",
    role: "user",
    banned: false,
    kind: "sub",
    parentAccountId: "acct-main",
    parentUsername: "hiveadmin",
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-02T06:30:00.000Z",
  },
  {
    id: "acct-sub-2",
    username: "childtwo",
    displayName: "子账号二",
    email: "childtwo@users.hive.internal",
    role: "user",
    banned: false,
    kind: "sub",
    parentAccountId: "acct-main",
    parentUsername: "hiveadmin",
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-11-06T11:05:00.000Z",
  },
];

const accounts = [
  { ...meAccount },
  ...subAccounts,
  {
    ...meAccount,
    id: "acct-alice",
    username: "alice01",
    displayName: "Alice",
    email: "alice01@users.hive.internal",
    role: "user",
    createdVia: "open",
  },
];

const capabilityPayload = {
  items: [
    { capability: "studio.a", source: "manual", grantedAt: now, expiresAt: null },
    {
      capability: "studio.b",
      source: "manual",
      grantedAt: now,
      expiresAt: "2026-12-31T00:00:00.000Z",
    },
  ],
  effective: [
    {
      capability: "chat.basic",
      source: "manual",
      grantedAt: now,
      expiresAt: null,
      inheritedFromParent: true,
      inheritedFromUserId: "acct-main",
    },
    {
      capability: "report.monthly",
      source: "manual",
      grantedAt: now,
      expiresAt: null,
      inheritedFromParent: true,
      inheritedFromUserId: "acct-main",
    },
    {
      capability: "studio.a",
      source: "manual",
      grantedAt: now,
      expiresAt: null,
      inheritedFromParent: false,
      inheritedFromUserId: null,
    },
    {
      capability: "studio.b",
      source: "manual",
      grantedAt: now,
      expiresAt: "2026-12-31T00:00:00.000Z",
      inheritedFromParent: false,
      inheritedFromUserId: null,
    },
  ],
  parentAccountId: "acct-main",
  inheritedFromParent: true,
};

const domainOptions = {
  siteDomain: "site.fde2e.com",
  serviceSlugs: ["app", "web", "docs", "portal", "console", "chat", "blog", "shop", "status"],
  targetKinds: ["channel", "upstream"],
  cooldownDays: 30,
  maxTargetLength: 500,
  username: "hiveadmin",
  example: "app-hiveadmin.site.fde2e.com",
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
      return json(route, {
        account: state.me ?? meAccount,
        mustChangePassword: false,
        capabilities: [],
      });
    }
    if (pathname === "/api/domains/options") {
      return json(route, domainOptions);
    }
    if (pathname === "/api/domains" && method === "GET") {
      if (state.domainsMode === "loading") {
        await sleep(15_000);
        return json(route, { total: 0, page: 1, pageSize: 20, items: [] });
      }
      if (state.domainsMode === "error") {
        return json(route, { code: "E_INTERNAL", message: "域名服务暂时不可用" }, 500);
      }
      if (state.domainsMode === "empty") {
        return json(route, { total: 0, page: 1, pageSize: 20, items: [] });
      }
      const visible = state.userView
        ? domains.filter((domain) => domain.userId === "acct-main")
        : domains;
      return json(route, { total: visible.length, page: 1, pageSize: 20, items: visible });
    }
    if (pathname === "/api/accounts/sub" && method === "GET") {
      if (state.subsMode === "loading") {
        await sleep(15_000);
        return json(route, { total: 0, page: 1, pageSize: 20, limit: 5, items: [] });
      }
      if (state.subsMode === "error") {
        return json(route, { code: "E_INTERNAL", message: "子账号服务暂时不可用" }, 500);
      }
      if (state.subsMode === "empty") {
        return json(route, { total: 0, page: 1, pageSize: 20, limit: 5, items: [] });
      }
      return json(route, {
        total: subAccounts.length,
        page: 1,
        pageSize: 20,
        limit: 5,
        items: subAccounts,
      });
    }
    if (pathname === "/api/accounts/sub" && method === "POST") {
      return json(route, {
        account: {
          ...subAccounts[0],
          id: "acct-sub-new",
          username: "childnew",
          displayName: "childnew",
        },
        initialPassword: "Zx7mQ2kP9vL4nR8t",
        generated: true,
        parentAccountId: "acct-main",
      });
    }
    if (pathname === "/api/admin/accounts") {
      return json(route, { total: accounts.length, page: 1, pageSize: 100, items: accounts });
    }
    if (/^\/api\/admin\/accounts\/[^/]+\/capabilities$/.test(pathname)) {
      if (state.capabilitiesMode === "loading") {
        await sleep(15_000);
        return json(route, capabilityPayload);
      }
      if (state.capabilitiesMode === "error") {
        return json(route, { code: "E_INTERNAL", message: "能力服务暂时不可用" }, 500);
      }
      if (state.capabilitiesMode === "empty") {
        return json(route, {
          items: [],
          effective: [],
          parentAccountId: "acct-main",
          inheritedFromParent: true,
        });
      }
      return json(route, capabilityPayload);
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

const states = [
  { name: "domains-list", path: "/admin/domains", state: { domainsMode: "list" } },
  { name: "domains-empty", path: "/admin/domains", state: { domainsMode: "empty" } },
  { name: "domains-loading", path: "/admin/domains", state: { domainsMode: "loading" } },
  { name: "domains-error", path: "/admin/domains", state: { domainsMode: "error" } },
  {
    name: "domains-apply-dialog",
    path: "/admin/domains",
    state: { domainsMode: "list" },
    setup: async (page) => {
      await page.getByRole("button", { name: "申请域名" }).click();
      await page.getByRole("dialog").waitFor();
      await page.getByRole("heading", { name: "申请域名" }).waitFor();
    },
  },
  {
    name: "domains-release-dialog",
    path: "/admin/domains",
    state: { domainsMode: "list" },
    setup: async (page) => {
      await page.getByRole("button", { name: "释放" }).first().click();
      await page.getByRole("alertdialog").waitFor();
    },
  },
  { name: "subaccounts-list", path: "/admin/subaccounts", state: { subsMode: "list" } },
  { name: "subaccounts-empty", path: "/admin/subaccounts", state: { subsMode: "empty" } },
  { name: "subaccounts-loading", path: "/admin/subaccounts", state: { subsMode: "loading" } },
  { name: "subaccounts-error", path: "/admin/subaccounts", state: { subsMode: "error" } },
  {
    name: "subaccounts-create-dialog",
    path: "/admin/subaccounts",
    state: { subsMode: "list" },
    setup: async (page) => {
      await page.getByRole("button", { name: "开通子账号" }).click();
      await page.getByRole("dialog").waitFor();
    },
  },
  {
    name: "subaccounts-created-password",
    path: "/admin/subaccounts",
    state: { subsMode: "list" },
    setup: async (page) => {
      await page.getByRole("button", { name: "开通子账号" }).click();
      await page.getByRole("dialog").waitFor();
      await page.locator("#sub-username").fill("childnew");
      await page.getByRole("button", { name: "创建", exact: true }).click();
      await page.getByText("子账号已创建").waitFor();
    },
  },
  {
    name: "capabilities-list",
    path: "/admin/capabilities?accountId=acct-sub-1",
    state: { capabilitiesMode: "list" },
  },
  {
    name: "capabilities-empty",
    path: "/admin/capabilities?accountId=acct-sub-1",
    state: { capabilitiesMode: "empty" },
  },
  {
    name: "capabilities-loading",
    path: "/admin/capabilities?accountId=acct-sub-1",
    state: { capabilitiesMode: "loading" },
  },
  {
    name: "capabilities-error",
    path: "/admin/capabilities?accountId=acct-sub-1",
    state: { capabilitiesMode: "error" },
  },
  // 主账号视角（非 admin：只看自己的域名/子账号；创建子账号无父账号选择器）
  {
    name: "domains-user-list",
    path: "/domains",
    state: {
      domainsMode: "list",
      userView: true,
      me: { ...meAccount, role: "user", id: "acct-main" },
    },
  },
  {
    name: "subaccounts-user-list",
    path: "/subaccounts",
    state: { subsMode: "list", me: { ...meAccount, role: "user" } },
  },
  {
    name: "subaccounts-user-create-dialog",
    path: "/subaccounts",
    state: { subsMode: "list", me: { ...meAccount, role: "user" } },
    setup: async (page) => {
      await page.getByRole("button", { name: "开通子账号" }).click();
      await page.getByRole("dialog").waitFor();
    },
  },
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
        // 错误态：TanStack Query 默认 retry=1（约 1s 退避），等错误态真正呈现后再截图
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
