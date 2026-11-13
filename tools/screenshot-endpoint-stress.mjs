/**
 * 接入点 UI v2 · 边界压力截图（长文本 / 长列表 / 极端数值 / 窄屏）
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web build
 *   pnpm --filter @fde2e-hive/web preview --port 15438 --strictPort &
 *   node tools/screenshot-endpoint-stress.mjs
 *
 * 目的：用「合法但极端」的 fixture 验证布局不破：31 字符 label、64 字符 header 名、
 * 20 个 header、200 字符令牌、多 proxies frpc 配置、50 条列表、pool=0、权重 100。
 * 所有 API 走 mock；令牌为演示值。
 */
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outDir =
  process.env.SHOT_OUT_DIR ??
  path.join(repoRoot, "..", ".agents/reports/hive/endpoint-ui-v2/shots-stress");
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15438";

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
if (!playwright) throw new Error("找不到 playwright-core；设置 PLAYWRIGHT_CORE_PATH");
const { chromium } = playwright;

const chromeCandidates = [
  process.env.CHROME_PATH,
  "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome",
  `${process.env.HOME}/Library/Caches/ms-playwright/chromium-1248/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`,
].filter(Boolean);

const meAccount = {
  id: "acct-main",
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
  turnBandwidthKbps: 2000,
  allocatedKbps: 16000,
  fixedAllocatedKbps: 16000,
  elasticPoolKbps: 2000,
  elasticWeightTotal: 100,
  availableKbps: 2000,
  maxHeaders: 20,
  maxHeaderValueBytes: 4096,
  defaultTarget: { host: "127.0.0.1", port: 8788 },
  frps: { serverAddr: "tunnel.fde2e.com", serverPort: 13790, tls: true },
  username: "hiveowner",
  labelSuffix: "-hiveowner",
  example: "my-app-hiveowner.site.fde2e.com",
};

const BANDWIDTH = {
  limitKbps: 20000,
  allocatedKbps: 16000,
  fixedKbps: 16000,
  elasticPoolKbps: 2000,
  elasticWeightTotal: 100,
  turnKbps: 2000,
  availableKbps: 2000,
};

const LONG_LABEL = "extremely-long-endpoint-label-3"; // 31 chars（= maxLabelLength 上限）
const LONG_HEADER = "x-extremely-long-custom-header-name-used-for-layout-boundary-testing-xx"; // 64 chars
const LONG_TOKEN = `hive_${"T".repeat(190)}`; // 195 chars，验证单行 Input 内部滚动
const LONG_TARGET =
  "https://api.example.com/v1/organizations/acme-corporation/projects/very-long-project-name/services/payments/api";

function endpoint(overrides = {}) {
  return {
    id: "e1",
    userId: "u-self",
    username: "hiveowner",
    label: "shop",
    fqdn: "shop-hiveowner.site.fde2e.com",
    url: "https://shop-hiveowner.site.fde2e.com",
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

const LONG_PROXY = endpoint({
  id: "e-long",
  label: LONG_LABEL,
  fqdn: `${LONG_LABEL}-hiveowner.site.fde2e.com`,
  url: `https://${LONG_LABEL}-hiveowner.site.fde2e.com`,
  targetUrl: LONG_TARGET,
  headerNames: Array.from({ length: 20 }, (_, index) => (index === 0 ? LONG_HEADER : `x-header-${index}`)),
  bandwidthKbps: 8000,
  effectiveBandwidthKbps: 8000,
});

const LONG_TUNNEL = endpoint({
  id: "e-tunnel",
  label: "tunnel-long-config",
  fqdn: "tunnel-long-config-hiveowner.site.fde2e.com",
  url: "https://tunnel-long-config-hiveowner.site.fde2e.com",
  mode: "tunnel",
  protocol: "http",
  targetUrl: null,
  targetHost: "127.0.0.1",
  targetPort: 8788,
  headerNames: [],
  client: "frpc",
  bandwidthMode: "elastic",
  bandwidthWeight: 100,
  bandwidthKbps: 0,
  effectiveBandwidthKbps: 1980,
  frpc: {
    serverAddr: "tunnel.fde2e.com",
    serverPort: 13790,
    tls: true,
    fqdn: "tunnel-long-config-hiveowner.site.fde2e.com",
    subdomain: "tunnel-long-config-hiveowner",
    subdomainHost: "site.fde2e.com",
    proxyName: "tunnel-e-tunnel",
    targetHost: "127.0.0.1",
    targetPort: 8788,
    bandwidthKbps: 1980,
  },
});

/* 50 条列表：前 3 条极端值，其余常规（验证分页/滚动/sticky 列） */
const MANY = [
  LONG_PROXY,
  LONG_TUNNEL,
  endpoint({
    id: "e-zero",
    label: "zero-pool",
    fqdn: "zero-pool-hiveowner.site.fde2e.com",
    bandwidthMode: "elastic",
    bandwidthWeight: 1,
    bandwidthKbps: 0,
    effectiveBandwidthKbps: 0,
  }),
  ...Array.from({ length: 47 }, (_, index) =>
    endpoint({
      id: `e-bulk-${index}`,
      label: `bulk-endpoint-${String(index).padStart(2, "0")}`,
      fqdn: `bulk-endpoint-${String(index).padStart(2, "0")}-hiveowner.site.fde2e.com`,
      url: `https://bulk-endpoint-${String(index).padStart(2, "0")}-hiveowner.site.fde2e.com`,
      mode: index % 3 === 0 ? "tunnel" : "proxy",
      protocol: index % 3 === 0 ? "http" : "https",
      client: index % 3 === 0 ? "frpc" : "",
      targetUrl: index % 3 === 0 ? null : `https://example.com/svc/${index}`,
      targetHost: index % 3 === 0 ? "127.0.0.1" : null,
      targetPort: index % 3 === 0 ? 8788 : null,
      headerNames: [],
      status: index % 7 === 0 ? "revoked" : "active",
    }),
  ),
];

/* 20 个 proxies 的长配置：验证详情/弹窗内滚动而不是把容器撑爆 */
const LONG_FRPC = [
  "# FDE2E 接入点配置（客户端：FRPC；令牌可在控制台详情页重新查看）",
  "# 带宽：本次下发 1980 kbps（固定预留或弹性份额）；权重/其它接入点/预留变化需重连 frpc 生效",
  'serverAddr = "tunnel.fde2e.com"',
  "serverPort = 13790",
  "transport.tls.enable = true",
  "transport.heartbeatInterval = 10",
  "transport.heartbeatTimeout = 60",
  'metadatas.channelId = "e-tunnel"',
  `metadatas.channelToken = "${LONG_TOKEN}"`,
  "",
  ...Array.from({ length: 20 }, (_, index) => [
    "[[proxies]]",
    `name = "tunnel-long-proxy-${index}"`,
    'type = "http"',
    'localIP = "127.0.0.1"',
    `localPort = ${8788 + index}`,
    `subdomain = "tunnel-long-proxy-${index}"`,
    "",
  ]).flat(),
].join("\n");

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

function createMockHandler() {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const pathname = url.pathname;
    const method = request.method();

    if (pathname === "/api/auth/me") {
      return json(route, { account: meAccount, mustChangePassword: false, capabilities: [] });
    }
    if (pathname === "/api/endpoints/options") return json(route, OPTIONS);
    if (pathname === "/api/endpoints/bandwidth") return json(route, BANDWIDTH);
    if (pathname === "/api/endpoints" && method === "GET") {
      return json(route, { total: 50, page: 1, pageSize: 50, items: MANY });
    }
    if (pathname === `/api/endpoints/e-tunnel` && method === "GET") {
      return json(route, { endpoint: LONG_TUNNEL });
    }
    const detailMatch = pathname.match(/^\/api\/endpoints\/([^/]+)$/);
    if (detailMatch && method === "GET") {
      const found = MANY.find((item) => item.id === detailMatch[1]);
      if (found) return json(route, { endpoint: found });
    }
    if (pathname === "/api/endpoints/e-tunnel/credentials" && method === "GET") {
      return json(route, { token: LONG_TOKEN, frpcToml: LONG_FRPC });
    }
    if (pathname === `/api/endpoints/e-long` && method === "GET") {
      return json(route, { endpoint: LONG_PROXY });
    }
    if (pathname === "/api/admin/accounts") {
      return json(route, { total: 1, page: 1, pageSize: 50, items: [meAccount] });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

async function waitForStyled(page) {
  await page.waitForFunction(() => {
    const el = document.querySelector('[data-slot="sidebar"]') ?? document.querySelector("aside");
    return !el || el.getBoundingClientRect().width > 150;
  });
  await page.evaluate(() => document.fonts.ready);
  await page.waitForTimeout(600);
}

async function openDetail(page, label) {
  await page.getByRole("button", { name: `接入点 ${label} 的更多操作` }).click();
  await page.getByRole("menuitem", { name: "查看详情" }).click();
}

const states = [
  {
    name: "stress-list-50",
    path: "/endpoints?pageSize=50",
    readyText: LONG_LABEL,
    setup: async () => {},
  },
  {
    name: "stress-detail-long-proxy",
    path: "/endpoints?pageSize=50",
    readyText: LONG_LABEL,
    setup: async (page) => {
      await openDetail(page, LONG_LABEL);
      await page.getByRole("tab", { name: "概览" }).click();
      await page.waitForTimeout(400);
    },
  },
  {
    name: "stress-detail-header-edit",
    path: "/endpoints?pageSize=50",
    readyText: LONG_LABEL,
    setup: async (page) => {
      await openDetail(page, LONG_LABEL);
      await page.getByRole("tab", { name: "编辑" }).click();
      /* 请求头编辑区只有打开「整体替换」才出现——之前漏点这一步，20 行表单从未入镜。 */
      await page.getByRole("switch", { name: "替换自定义请求头" }).click();
      /* 编辑器初始为空：加满 20 行（含一个 64 字符名）再截图。 */
      const add = page.getByRole("button", { name: /添加请求头|添加一行|添加/ }).first();
      for (let index = 0; index < 19; index += 1) {
        if (!(await add.isEnabled())) break;
        await add.click();
      }
      const scroll = page.locator('[data-slot="sheet-content"] .overflow-y-auto').first();
      await scroll.evaluate((el) => el.scrollTo({ top: el.scrollHeight / 2 }));
      await page.waitForTimeout(400);
    },
  },
  {
    name: "stress-detail-long-config",
    path: "/endpoints?pageSize=50",
    readyText: LONG_LABEL,
    setup: async (page) => {
      await openDetail(page, "tunnel-long-config");
      await page.getByRole("tab", { name: "连接配置" }).click();
      await page.getByRole("button", { name: /查看令牌与配置/ }).click();
      await page.getByRole("button", { name: /^显示$/ }).click();
      await page.waitForTimeout(500);
    },
  },
  {
    name: "stress-create-long-suffix",
    path: "/endpoints?pageSize=50",
    readyText: LONG_LABEL,
    setup: async (page) => {
      await page.getByRole("button", { name: /创建接入点/ }).first().click();
      const dialog = page.getByRole("dialog");
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("上游服务地址").fill(LONG_TARGET);
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("地址前缀（label）").fill(LONG_LABEL);
      await dialog.getByText("创建前回顾").waitFor();
      await page.waitForTimeout(300);
    },
  },
  {
    name: "stress-detail-zero-pool",
    path: "/endpoints?pageSize=50",
    readyText: LONG_LABEL,
    setup: async (page) => {
      await openDetail(page, "zero-pool");
      await page.getByRole("tab", { name: "编辑" }).click();
      const scroll = page.locator('[data-slot="sheet-content"] .overflow-y-auto').first();
      await scroll.evaluate((el) => el.scrollTo({ top: el.scrollHeight }));
      await page.waitForTimeout(400);
    },
  },
];

const viewports = [
  { label: "1440", width: 1440, height: 1000 },
  { label: "1024", width: 1024, height: 900 },
  { label: "390", width: 390, height: 844 },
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
const layoutProblems = [];

try {
  for (const stateDef of states) {
    for (const viewport of viewports) {
      const theme = "dark";
      const context = await browser.newContext({
        viewport: { width: viewport.width, height: viewport.height },
        colorScheme: theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((t) => window.localStorage.setItem("theme", t), theme);
      await context.route("**/api/**", createMockHandler());
      const page = await context.newPage();
      await page.goto(`${baseUrl}${stateDef.path}`, { waitUntil: "domcontentloaded" });
      await page.getByText(stateDef.readyText).first().waitFor({ timeout: 15_000 });
      await waitForStyled(page);
      if (stateDef.setup) await stateDef.setup(page);
      await page.waitForTimeout(400);

      /* 断言：无横向溢出；所有可见按钮在视口内 */
      const metrics = await page.evaluate(() => {
        const root = document.documentElement;
        const overflowX = root.scrollWidth - root.clientWidth;
        const offscreen = Array.from(document.querySelectorAll("button"))
          .filter((el) => {
            const r = el.getBoundingClientRect();
            if (r.width === 0 || r.height === 0) return false;
            return r.right > window.innerWidth + 1 || r.left < -1;
          })
          .map((el) => (el.getAttribute("aria-label") || el.textContent || "").trim().slice(0, 24))
          .slice(0, 6);
        return { overflowX, offscreen };
      });
      if (metrics.overflowX > 1 || metrics.offscreen.length > 0) {
        layoutProblems.push({ state: stateDef.name, viewport: viewport.label, ...metrics });
      }

      const fileName = `${stateDef.name}__${viewport.label}__${theme}.png`;
      await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
      manifest.push({
        state: stateDef.name,
        path: stateDef.path,
        viewport: viewport.label,
        theme,
        file: fileName,
        overflowX: metrics.overflowX,
        offscreen: metrics.offscreen,
      });
      console.log(`[shot] ${fileName} overflowX=${metrics.overflowX} offscreen=${metrics.offscreen.length}`);
      await context.close();
    }
  }
} finally {
  await browser.close();
}

await writeFile(
  path.join(outDir, "manifest.json"),
  JSON.stringify(
    { generatedAt: new Date().toISOString(), baseUrl, shots: manifest, layoutProblems },
    null,
    2,
  ),
);
console.log(`[shot] 完成 ${manifest.length} 张；布局问题 ${layoutProblems.length} 条 → ${outDir}`);
if (layoutProblems.length > 0) {
  console.log(JSON.stringify(layoutProblems, null, 2));
  process.exitCode = 1;
}
