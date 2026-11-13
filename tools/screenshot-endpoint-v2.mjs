/**
 * 接入点 UI v2 截图矩阵（change hive-endpoint-unify 增补：凭据回显 / FQDN 账号后缀 /
 * FRPC 客户端 / 固定-弹性带宽）
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web build
 *   pnpm --filter @fde2e-hive/web preview --port 15436 --strictPort &
 *   node tools/screenshot-endpoint-v2.mjs
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物默认落**主仓** `.agents/reports/hive/endpoint-ui-v2/shots/`（SHOT_OUT_DIR 可覆盖）。
 * 所有 API 走 mock（确定性数据，令牌为演示值），不触真实后端/生产。
 */
import { mkdir, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const repoRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const outDir =
  process.env.SHOT_OUT_DIR ??
  path.join(repoRoot, "..", "..", ".agents/reports/hive/endpoint-ui-v2/shots");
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
  username: "hiveowner",
  labelSuffix: "-hiveowner",
  example: "my-app-hiveowner.site.fde2e.com",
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

const PROXY = endpoint();
const TUNNEL = endpoint({
  id: "e2",
  label: "omni",
  fqdn: "omni-hiveowner.site.fde2e.com",
  url: "https://omni-hiveowner.site.fde2e.com",
  mode: "tunnel",
  protocol: "http",
  targetUrl: null,
  targetHost: "127.0.0.1",
  targetPort: 8788,
  headerNames: [],
  client: "frpc",
  lastSeenAt: "2026-11-13T08:40:00.000Z",
  frpc: {
    serverAddr: "tunnel.fde2e.com",
    serverPort: 13600,
    tls: true,
    fqdn: "omni-hiveowner.site.fde2e.com",
    subdomain: "omni-hiveowner",
    subdomainHost: "site.fde2e.com",
    proxyName: "ep_omni",
    targetHost: "127.0.0.1",
    targetPort: 8788,
    bandwidthKbps: 4000,
  },
});
const ELASTIC = endpoint({
  id: "e3",
  label: "edge",
  fqdn: "edge-hiveowner.site.fde2e.com",
  url: "https://edge-hiveowner.site.fde2e.com",
  client: "frpc",
  mode: "tunnel",
  protocol: "http",
  targetUrl: null,
  targetHost: "127.0.0.1",
  targetPort: 3000,
  headerNames: [],
  bandwidthMode: "elastic",
  bandwidthWeight: 2,
  bandwidthKbps: 0,
  effectiveBandwidthKbps: 8000,
});

const FRPC_CONFIG = `# FDE2E 接入点配置（客户端：FRPC；令牌可在控制台详情页重新查看）
# 带宽：本次下发 4000 kbps（固定预留或弹性份额）；权重/其它接入点/预留变化需重连 frpc 生效
serverAddr = "tunnel.fde2e.com"
serverPort = 13790
transport.tls.enable = true
transport.heartbeatInterval = 10
transport.heartbeatTimeout = 60
metadatas.channelId = "e9"
metadatas.channelToken = "${CREATE_TOKEN}"

[[proxies]]
name = "tunnel-e9"
type = "http"
localIP = "127.0.0.1"
localPort = 8788
subdomain = "omni2-hiveowner"`;

const CREATED_TUNNEL = endpoint({
  id: "e9",
  label: "omni2",
  fqdn: "omni2-hiveowner.site.fde2e.com",
  url: "https://omni2-hiveowner.site.fde2e.com",
  mode: "tunnel",
  protocol: "http",
  targetUrl: null,
  targetHost: "127.0.0.1",
  targetPort: 8788,
  headerNames: [],
  client: "frpc",
  frpc: {
    serverAddr: "tunnel.fde2e.com",
    serverPort: 13600,
    tls: true,
    fqdn: "omni2-hiveowner.site.fde2e.com",
    subdomain: "omni2-hiveowner",
    subdomainHost: "site.fde2e.com",
    proxyName: "ep_omni2",
    targetHost: "127.0.0.1",
    targetPort: 8788,
    bandwidthKbps: 4000,
  },
});

const CREATE_TOKEN = "hive_demo_tunnel_token_for_screenshot_only";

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

    if (pathname === "/api/auth/me") {
      return json(route, { account: meAccount, mustChangePassword: false, capabilities: [] });
    }
    if (pathname === "/api/endpoints/options") {
      return json(route, OPTIONS);
    }
    if (pathname === "/api/endpoints/bandwidth") {
      return json(route, BANDWIDTH);
    }
    if (pathname === "/api/endpoints" && method === "GET") {
      return json(route, {
        total: 3,
        page: 1,
        pageSize: 20,
        items: state.list ?? [PROXY, TUNNEL, ELASTIC],
      });
    }
    if (pathname === "/api/endpoints" && method === "POST") {
      const body = request.postDataJSON?.() ?? {};
      const created = endpoint({
        ...CREATED_TUNNEL,
        label: body.label ?? CREATED_TUNNEL.label,
        fqdn: `${body.label ?? "omni2"}-hiveowner.site.fde2e.com`,
        url: `https://${body.label ?? "omni2"}-hiveowner.site.fde2e.com`,
        bandwidthMode: body.bandwidthMode === "elastic" ? "elastic" : "fixed",
        bandwidthWeight: body.bandwidthWeight ?? 1,
        bandwidthKbps: body.bandwidthMode === "elastic" ? 0 : body.bandwidthKbps ?? 4000,
        effectiveBandwidthKbps:
          body.bandwidthMode === "elastic" ? 8000 : body.bandwidthKbps ?? 4000,
      });
      return json(route, { endpoint: created, token: CREATE_TOKEN, frpcToml: FRPC_CONFIG });
    }
    if (pathname === "/api/endpoints/e2" && method === "GET") {
      return json(route, { endpoint: TUNNEL });
    }
    if (pathname === "/api/endpoints/e2/credentials" && method === "GET") {
      return json(route, { token: CREATE_TOKEN, frpcToml: FRPC_CONFIG });
    }
    if (pathname === "/api/admin/accounts") {
      return json(route, { total: 1, page: 1, pageSize: 50, items: [meAccount] });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

async function waitForFieldValue(page, value) {
  await page.waitForFunction(
    (expected) =>
      Array.from(document.querySelectorAll("input,textarea")).some(
        (el) => el.value === expected,
      ),
    value,
  );
}

async function openCreateWizard(page, mode = "proxy") {
  await page.getByRole("button", { name: /创建接入点/ }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor();
  if (mode === "tunnel") {
    await dialog.getByRole("radio", { name: /隧道/ }).click();
    await dialog.getByRole("button", { name: /下一步/ }).click();
    await dialog.getByRole("button", { name: /下一步/ }).click();
  } else {
    await dialog.getByRole("button", { name: /下一步/ }).click();
    await dialog.getByLabel("上游服务地址").fill("https://api.example.com/base");
    await dialog.getByRole("button", { name: /下一步/ }).click();
  }
  await dialog.getByLabel("地址前缀（label）").waitFor();
  return dialog;
}

const states = [
  {
    name: "list-active",
    path: "/endpoints",
    readyText: "shop",
  },
  {
    name: "create-proxy-fixed",
    path: "/endpoints",
    readyText: "shop",
    setup: async (page) => {
      const dialog = await openCreateWizard(page, "proxy");
      await dialog.getByLabel("地址前缀（label）").fill("shop2");
      await dialog.getByText("创建前回顾").waitFor();
    },
  },
  {
    name: "create-proxy-elastic",
    path: "/endpoints",
    readyText: "shop",
    setup: async (page) => {
      const dialog = await openCreateWizard(page, "proxy");
      await dialog.getByLabel("地址前缀（label）").fill("shop2");
      await dialog.getByRole("radio", { name: /弹性带宽/ }).click();
      await dialog.getByText("创建前回顾").waitFor();
    },
  },
  {
    name: "create-tunnel-success",
    path: "/endpoints",
    readyText: "shop",
    setup: async (page) => {
      const dialog = await openCreateWizard(page, "tunnel");
      await dialog.getByLabel("地址前缀（label）").fill("omni2");
      await dialog.getByRole("button", { name: /创建接入点/ }).click();
      await page.getByText("隧道接入点已创建").waitFor();
      await waitForFieldValue(page, FRPC_CONFIG);
    },
  },
  {
    name: "detail-credentials-masked",
    path: "/endpoints",
    readyText: "shop",
    setup: async (page) => {
      await page.getByRole("button", { name: "接入点 omni 的更多操作" }).click();
      await page.getByRole("menuitem", { name: "查看详情" }).click();
      await page.getByRole("tab", { name: "连接配置" }).click();
      await page.getByRole("button", { name: /查看令牌与配置/ }).click();
      await waitForFieldValue(page, "••••••••••••••••");
    },
  },
  {
    name: "detail-credentials-revealed",
    path: "/endpoints",
    readyText: "shop",
    setup: async (page) => {
      await page.getByRole("button", { name: "接入点 omni 的更多操作" }).click();
      await page.getByRole("menuitem", { name: "查看详情" }).click();
      await page.getByRole("tab", { name: "连接配置" }).click();
      await page.getByRole("button", { name: /查看令牌与配置/ }).click();
      await waitForFieldValue(page, "••••••••••••••••");
      await page.getByRole("button", { name: /^显示$/ }).click();
      await waitForFieldValue(page, CREATE_TOKEN);
    },
  },
];

const viewports = [
  { label: "1440", width: 1440, height: 1000 },
  { label: "1024", width: 1024, height: 900 },
  { label: "390", width: 390, height: 844 },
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
    /* 列表与向导主态跑全矩阵；详情/成功态只跑 1440 双主题 + 390 暗色，控制截图量 */
    const matrix =
      stateDef.name === "list-active" || stateDef.name.startsWith("create-")
        ? viewports.flatMap((v) => themes.map((t) => ({ viewport: v, theme: t })))
        : [
            { viewport: viewports[0], theme: "dark" },
            { viewport: viewports[0], theme: "light" },
            { viewport: viewports[2], theme: "dark" },
          ];
    for (const { viewport, theme } of matrix) {
      const context = await browser.newContext({
        viewport: { width: viewport.width, height: viewport.height },
        colorScheme: theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, theme);
      await context.route("**/api/**", createMockHandler({}));
      const page = await context.newPage();
      await page.goto(`${baseUrl}${stateDef.path}`, { waitUntil: "domcontentloaded" });
      await page.getByText(stateDef.readyText).first().waitFor({ timeout: 10_000 });
      await page.waitForTimeout(300);
      if (stateDef.setup) {
        await stateDef.setup(page);
        await page.waitForTimeout(300);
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
} finally {
  await browser.close();
}

await writeFile(
  path.join(outDir, "manifest.json"),
  JSON.stringify({ generatedAt: new Date().toISOString(), baseUrl, shots: manifest }, null, 2),
);
console.log(`[shot] 完成 ${manifest.length} 张 → ${outDir}`);
