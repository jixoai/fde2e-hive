/**
 * /tunnels 创建隧道向导 · Steps 迁移截图矩阵（change feat-hive-tunnels-steps）
 *
 * 用法（两棵 worktree 各自起 `pnpm --filter @fde2e-hive/web dev`，端口 15434）：
 *   SHOT_SET=before node tools/screenshot-tunnels-steps.mjs   # 41522687（手写 3 步向导）
 *   SHOT_SET=after  node tools/screenshot-tunnels-steps.mjs   # 本分支（Steps 组件）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-tunnels-steps/{before,after}/`（SHOT_OUT_DIR 覆盖），
 * 并合并写 `manifest.json`。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 */
import { mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const worktreeRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const mainRepoRoot = path.resolve(worktreeRoot, "../..");
const shotSet = process.env.SHOT_SET === "before" ? "before" : "after";
const outRoot =
  process.env.SHOT_OUT_DIR ??
  path.join(mainRepoRoot, ".agents/reports/hive/hive-tunnels-steps");
const outDir = path.join(outRoot, shotSet);
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15434";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/private/tmp/hive-audit-tools/node_modules/playwright-core",
  path.join(mainRepoRoot, "node_modules/playwright-core"),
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
  `${process.env.HOME}/Library/Caches/ms-playwright/chromium-1259/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`,
].filter(Boolean);

// —— 固定 fixtures（与页面数据形状一致；不触真实后端）——

const ME = {
  id: "acct-admin",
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
  realm: "internal",
  actorKind: "human",
  avatarUrl: null,
  avatarUpdatedAt: null,
};

const CAPABILITIES = [
  { capability: "tunnels:read", source: "manual", expiresAt: null },
  { capability: "tunnels:write", source: "manual", expiresAt: null },
];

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
  username: "alice",
  labelSuffix: "-alice",
  example: "my-app-alice.site.fde2e.com",
};

const OPTIONS_QUOTA_EXHAUSTED = {
  ...OPTIONS,
  fixedAllocatedKbps: 15500,
  allocatedKbps: 15500,
  elasticPoolKbps: 500,
  availableKbps: 500,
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

const BANDWIDTH_QUOTA_EXHAUSTED = {
  limitKbps: 20000,
  allocatedKbps: 15500,
  fixedKbps: 15500,
  elasticPoolKbps: 500,
  elasticWeightTotal: 2,
  turnKbps: 4000,
  availableKbps: 500,
};

function tunnelFixture(overrides = {}) {
  return {
    id: "e1",
    userId: "acct-admin",
    username: "hiveadmin",
    label: "shop",
    fqdn: "shop.site.fde2e.com",
    url: "https://shop.site.fde2e.com",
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

const TUNNELS = [
  tunnelFixture(),
  tunnelFixture({
    id: "e2",
    label: "omni",
    fqdn: "omni.site.fde2e.com",
    url: "https://omni.site.fde2e.com",
    mode: "tunnel",
    protocol: "http",
    targetUrl: null,
    targetHost: "127.0.0.1",
    targetPort: 8788,
    headerNames: [],
    client: "frpc",
  }),
];

function json(route, body, status = 200) {
  return route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
}

function mockHandler(state) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const pathname = url.pathname;
    const method = request.method();

    if (pathname === "/api/auth/me") {
      return json(route, {
        account: ME,
        mustChangePassword: false,
        capabilities: CAPABILITIES,
        primaryEmail: ME.email,
        emails: [],
        sessionAudience: "hive",
      });
    }
    if (pathname === "/api/tunnels/options") {
      return json(route, state.quotaExhausted ? OPTIONS_QUOTA_EXHAUSTED : OPTIONS);
    }
    if (pathname === "/api/tunnels/bandwidth") {
      return json(route, state.quotaExhausted ? BANDWIDTH_QUOTA_EXHAUSTED : BANDWIDTH);
    }
    if (pathname === "/api/tunnels" && method === "GET") {
      return json(route, {
        total: TUNNELS.length,
        page: 1,
        pageSize: 20,
        items: TUNNELS,
      });
    }
    if (pathname === "/api/tunnels" && method === "POST") {
      return json(route, { tunnel: tunnelFixture({ id: "e-new", label: "shop-alpha" }) }, 201);
    }
    if (pathname.startsWith("/api/admin/accounts") && method === "GET") {
      return json(route, { total: 0, page: 1, pageSize: 50, items: [] });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

async function openCreateDialog(page) {
  await page.getByRole("heading", { name: "隧道", level: 1 }).waitFor({ timeout: 15_000 });
  await page.getByText("shop").first().waitFor({ timeout: 15_000 });
  await page.getByRole("button", { name: /创建隧道/ }).first().click();
  const dialog = page.getByRole("dialog", { name: "创建隧道" });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByText("选择接入模式").waitFor({ timeout: 10_000 });
  return dialog;
}

async function fillProxyTarget(dialog, value) {
  const input = dialog.getByLabel("上游服务地址");
  await input.fill(value);
}

/** 采样对话框内的真实几何/语义，manifest 驱动报告断言（不手写结论）。 */
async function sampleDialog(dialog) {
  return dialog.evaluate((root) => {
    const text = root.innerText ?? "";
    const dialogEl = root.matches('[role="dialog"]') ? root : root.closest('[role="dialog"]');
    const labelledBy = dialogEl?.getAttribute("aria-labelledby") ?? "";
    const titleEl = labelledBy ? document.getElementById(labelledBy) : null;
    const directText = (element) =>
      Array.from(element?.childNodes ?? [])
        .filter((node) => node.nodeType === Node.TEXT_NODE)
        .map((node) => node.textContent ?? "")
        .join("")
        .trim();
    const steps = Array.from(root.querySelectorAll('[data-slot="step"]'));
    const stepTitles = steps.map((step) =>
      directText(step.querySelector("span.truncate.text-sm")),
    );
    const currentStep = steps.find((step) => step.getAttribute("aria-current") === "step");
    const currentStepTitle = currentStep
      ? directText(currentStep.querySelector("span.truncate.text-sm"))
      : null;
    const content = root.querySelector('[data-slot="steps-content"]');
    const contentLabelledBy = content?.getAttribute("aria-labelledby") ?? "";
    const contentLabelEl = contentLabelledBy ? document.getElementById(contentLabelledBy) : null;
    const regionName = contentLabelEl ? directText(contentLabelEl) : null;
    const footerButtons = Array.from(
      root.querySelectorAll('[data-slot="steps-footer"] button, [data-slot="sheet-footer"] button'),
    );
    const stepButtons = Array.from(root.querySelectorAll('[data-slot="step"] button'));
    const buttonMinHeight = (buttons) => {
      if (buttons.length === 0) return null;
      const heights = buttons.map((button) => button.getBoundingClientRect().height);
      return Math.min(...heights);
    };
    const compactText = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const stepStatuses = steps.map((step) => ({
      id: step.getAttribute("data-step"),
      status: step.getAttribute("data-status"),
      ariaCurrent: step.getAttribute("aria-current"),
      title: directText(step.querySelector("span.truncate.text-sm")),
    }));
    return {
      dialogTitle: titleEl?.textContent?.trim() ?? null,
      dialogOverflowOk: dialogEl ? dialogEl.scrollWidth <= dialogEl.clientWidth + 1 : false,
      stepCount: steps.length,
      progressCount: root.querySelectorAll('[data-slot="progress"]').length,
      handwrittenStepLabel: /第\s*\d+\s*步\s*\/\s*共\s*3\s*步/.test(text),
      stepTitles,
      currentStepTitle,
      regionName,
      stepNavLabel: root.querySelector("nav")?.getAttribute("aria-label") ?? null,
      stepStatuses,
      stepButtonCount: stepButtons.length,
      stepButtonMinHeight: buttonMinHeight(stepButtons),
      footerButtonCount: footerButtons.length,
      footerButtons: footerButtons.map((button) => ({
        label: compactText(button.innerText || button.textContent),
        disabled: button.disabled === true,
      })),
      footerButtonMinHeight: buttonMinHeight(footerButtons),
      alerts: Array.from(root.querySelectorAll('[role="alert"]')).map((alert) =>
        compactText(alert.innerText || alert.textContent),
      ),
    };
  });
}

// —— 状态定义（before/after 共用同一交互路径与 fixture）——

const states = [
  {
    name: "step1-mode",
    note: "步骤 1 选择模式（打开创建隧道 Sheet）",
    setup: async (dialog) => {
      await dialog.getByText("选择接入模式").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "step2-target",
    note: "步骤 2 填写目标（代理形态，空表单）",
    setup: async (dialog) => {
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("上游服务地址").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "step2-validation",
    note: "步骤 2 校验拦截：未填上游地址点下一步 → 驻留步骤 2 + 「还有 1 项需要处理」",
    setup: async (dialog) => {
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByText("还有 1 项需要处理").waitFor({ timeout: 5_000 });
      await dialog.getByText("还有 1 项需要处理").scrollIntoViewIfNeeded();
    },
  },
  {
    name: "step2-tunnel",
    note: "步骤 2 客户端隧道分支（本机服务地址/端口 + frpc 交付提示）",
    setup: async (dialog) => {
      await dialog.getByRole("radio", { name: /客户端隧道/ }).click();
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("本机服务地址").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "step3-name",
    note: "步骤 3 命名与额度（已填目标与 label，含 FQDN 预览与创建前回顾）",
    setup: async (dialog) => {
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await fillProxyTarget(dialog, "https://api.example.com/app");
      await dialog.getByRole("button", { name: /下一步/ }).click();
      const label = dialog.getByLabel("地址前缀（label）");
      await label.waitFor({ timeout: 5_000 });
      await label.fill("shop-alpha");
    },
  },
  {
    name: "step3-validation",
    note: "步骤 3 校验拦截：label 为空点创建隧道 → 不提交、驻留步骤 3 + 「还有 1 项需要处理」",
    setup: async (dialog) => {
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await fillProxyTarget(dialog, "https://api.example.com/app");
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("地址前缀（label）").waitFor({ timeout: 5_000 });
      await dialog.getByRole("button", { name: "创建隧道", exact: true }).click();
      await dialog.getByText("还有 1 项需要处理").waitFor({ timeout: 5_000 });
      await dialog.getByText("还有 1 项需要处理").scrollIntoViewIfNeeded();
    },
  },
  {
    name: "step3-quota-blocked",
    quotaExhausted: true,
    note: "步骤 3 额度拦截：固定带宽已无余量 → 就地告警 + 创建按钮禁用",
    setup: async (dialog) => {
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await fillProxyTarget(dialog, "https://api.example.com/app");
      await dialog.getByRole("button", { name: /下一步/ }).click();
      const label = dialog.getByLabel("地址前缀（label）");
      await label.waitFor({ timeout: 5_000 });
      await label.fill("shop-alpha");
      await dialog.getByText("固定带宽已无余量").waitFor({ timeout: 5_000 });
      await dialog.getByText("固定带宽已无余量").scrollIntoViewIfNeeded();
      await dialog.getByRole("button", { name: "创建隧道", exact: true }).waitFor({ timeout: 5_000 });
    },
  },
];

const sharedMatrix = [
  {
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "dark",
    states: [
      "step1-mode",
      "step2-target",
      "step2-validation",
      "step2-tunnel",
      "step3-name",
      "step3-validation",
      "step3-quota-blocked",
    ],
  },
  {
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "light",
    states: ["step1-mode", "step2-target", "step3-name"],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "dark",
    states: [
      "step1-mode",
      "step2-target",
      "step2-validation",
      "step3-name",
      "step3-validation",
      "step3-quota-blocked",
    ],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "light",
    states: ["step1-mode", "step2-target", "step3-name"],
  },
];

const beforeMatrix = sharedMatrix;

const afterMatrix = [
  ...sharedMatrix,
  {
    viewport: { label: "375", width: 375, height: 667 },
    theme: "dark",
    states: ["step2-target", "step3-name"],
  },
];

async function launchBrowser() {
  let lastError;
  for (const executablePath of chromeCandidates) {
    try {
      return await chromium.launch({ executablePath, headless: true });
    } catch (error) {
      lastError = error;
    }
  }
  throw lastError;
}

await mkdir(outDir, { recursive: true });
const browser = await launchBrowser();
const entries = [];
const failures = [];

try {
  const matrix = shotSet === "before" ? beforeMatrix : afterMatrix;
  const viewportLabel = (v) => `${v.viewport.width}×${v.viewport.height}`;

  for (const entry of matrix) {
    for (const stateName of entry.states) {
      const stateDef = states.find((state) => state.name === stateName);
      if (!stateDef) continue;
      const context = await browser.newContext({
        viewport: { width: entry.viewport.width, height: entry.viewport.height },
        colorScheme: entry.theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, entry.theme);
      await context.route("**/api/**", mockHandler({ quotaExhausted: stateDef.quotaExhausted === true }));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        await page.goto(`${baseUrl}/tunnels`, { waitUntil: "domcontentloaded" });
        const dialog = await openCreateDialog(page);
        await stateDef.setup(dialog);
        await page.waitForTimeout(250);
        /* 无横向溢出的几何断言（390/375 必测）。 */
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        const overflowOk = overflow.doc <= overflow.win;
        if (!overflowOk) failures.push(`${stateName}@${viewportLabel(entry)} 横向溢出 ${overflow.doc}>${overflow.win}`);
        const sampled = await sampleDialog(dialog);
        if (!sampled.dialogOverflowOk) {
          failures.push(`${stateName}@${viewportLabel(entry)} 对话框横向溢出`);
        }
        if (pageErrors.length > 0) failures.push(`${stateName}@${viewportLabel(entry)} pageerror: ${pageErrors[0]}`);
        const narrow = entry.viewport.width < 768;
        const touchOk = narrow
          ? (sampled.footerButtonMinHeight ?? 0) >= 44 &&
            (sampled.stepButtonMinHeight === null || sampled.stepButtonMinHeight >= 44)
          : null;
        const fileName = `${stateName}__${entry.viewport.label}__${entry.theme}.png`;
        /* Sheet 是固定视口浮层：全页截图会把视口外的页面底图带进来，这里用视口截图。 */
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: false });
        entries.push({
          set: shotSet,
          state: stateName,
          path: "/tunnels",
          viewport: entry.viewport.label,
          theme: entry.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          ...sampled,
          touchOk,
          note: stateDef.quotaExhausted
            ? `${stateDef.note}（options.availableKbps=500 固定额度耗尽 fixture）`
            : stateDef.note,
        });
        console.log(`[shot] ${shotSet}/${fileName}`);
      } catch (error) {
        failures.push(`${stateName}@${viewportLabel(entry)} 截图失败: ${error instanceof Error ? error.message : error}`);
        console.error(`[fail] ${stateName}@${viewportLabel(entry)}`, error);
      } finally {
        await context.close();
      }
    }
  }
} finally {
  await browser.close();
}

// 合并 manifest（保留另一组的结果）
const manifestPath = path.join(outRoot, "manifest.json");
let previous = {};
try {
  previous = JSON.parse(await readFile(manifestPath, "utf8"));
} catch {
  // 首次运行
}
const sets = { ...previous.sets, [shotSet]: entries };
await writeFile(
  manifestPath,
  JSON.stringify(
    {
      page: "/tunnels（创建隧道 Sheet · 3 步向导）",
      change: "feat-hive-tunnels-steps",
      baseUrl,
      generatedAt: new Date().toISOString(),
      entries: Object.values(sets).flat(),
      sets,
      failures,
    },
    null,
    2,
  ),
);
console.log(`[shot] 完成 ${entries.length} 张 → ${outDir}；失败 ${failures.length}`);
if (failures.length > 0) {
  console.error(failures.join("\n"));
  process.exit(1);
}
