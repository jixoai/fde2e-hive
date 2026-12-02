/**
 * /capabilities 能力分配页 · PermissionPicker 接线截图矩阵（change hive-console-ux-v2 W2.7）
 *
 * 用法：
 *   pnpm --filter @fde2e-hive/web dev            # 15434
 *   SHOT_SET=before node tools/screenshot-capabilities-picker.mjs
 *   SHOT_SET=after  node tools/screenshot-capabilities-picker.mjs
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落**主仓** `.agents/reports/hive/console-w2/picker-capabilities/`（SHOT_OUT_DIR 可覆盖），
 * 并合并写 `manifest.json`（set → 状态 → 视口/主题 → 文件）。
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
  path.join(mainRepoRoot, ".agents/reports/hive/console-w2/picker-capabilities");
const outDir = path.join(outRoot, shotSet);
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15434";

const playwrightCandidates = [
  process.env.PLAYWRIGHT_CORE_PATH,
  "/Users/kzf/Development/GitHub/jixoai/fde2e/apps/chat-surface-ref/node_modules/playwright-core",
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
  `${process.env.HOME}/Library/Caches/ms-playwright/chromium-1248/chrome-mac-arm64/Google Chrome for Testing.app/Contents/MacOS/Google Chrome for Testing`,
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
};

function account(overrides) {
  return {
    role: null,
    banned: false,
    kind: "sub",
    parentAccountId: "acct-platform",
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-10-08T09:00:00.000Z",
    banReason: null,
    banExpires: null,
    capabilities: [],
    ...overrides,
  };
}

const ACCOUNTS = {
  total: 3,
  page: 1,
  pageSize: 50,
  items: [
    account({
      id: "acct-ops",
      username: "ops-wang",
      displayName: "王小明",
      email: "ops-wang@users.hive.internal",
      role: "ops",
    }),
    account({
      id: "acct-platform",
      username: "platform",
      displayName: "FDE2E 平台主账号",
      email: "platform@users.hive.internal",
      role: "admin",
      kind: "personal",
      parentAccountId: null,
    }),
    account({
      id: "acct-ci",
      username: "ci-bot",
      displayName: "CI 机器人",
      email: "ci-bot@users.hive.internal",
      role: "ci",
    }),
  ],
};

const DIRECT = [
  { capability: "domains:read", source: "manual", expiresAt: null },
  { capability: "domains:write", source: "manual", expiresAt: null },
  { capability: "tunnels:write", source: "manual", expiresAt: null },
  { capability: "tunnels:revoke", source: "manual", expiresAt: null },
  { capability: "invites:read", source: "plan", expiresAt: "2027-03-01T00:00:00.000Z" },
  { capability: "chat.basic", source: "manual", expiresAt: null },
  { capability: "files.read", source: "invite", expiresAt: "2026-01-01T00:00:00.000Z" },
];

const CAPABILITIES = {
  items: DIRECT,
  effective: [
    ...DIRECT,
    {
      capability: "accounts:read",
      source: "parent",
      expiresAt: null,
      inheritedFromParent: true,
    },
    { capability: "audit:read", source: "parent", expiresAt: null, inheritedFromParent: true },
    {
      capability: "capabilities:write",
      source: "parent",
      expiresAt: null,
      inheritedFromParent: true,
    },
  ],
  parentAccountId: "acct-platform",
  inheritedFromParent: true,
};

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
      return json(route, { account: ME, mustChangePassword: false, capabilities: [] });
    }
    if (pathname === "/api/admin/accounts" && method === "GET") {
      return json(route, ACCOUNTS);
    }
    if (/^\/api\/admin\/accounts\/[^/]+\/capabilities$/.test(pathname)) {
      if (method === "PUT") {
        if (state.putDelayMs) {
          await new Promise((resolve) => setTimeout(resolve, state.putDelayMs));
        }
        return json(route, CAPABILITIES);
      }
      return json(route, CAPABILITIES);
    }
    if (pathname.startsWith("/api/admin/accounts/") && method === "GET") {
      return json(route, ACCOUNTS);
    }
    if (pathname === "/api/notifications" || pathname === "/api/notifications/unread") {
      return json(route, { items: [], unread: 0 });
    }
    return json(route, {});
  };
}

const beforeStates = [
  {
    name: "capabilities-default",
    path: "/capabilities?accountId=acct-ops",
    readyText: "整套保存",
  },
];

const afterStates = [
  {
    name: "capabilities-default",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
  },
  {
    name: "capabilities-search-empty",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    setup: async (page) => {
      await page.getByRole("searchbox", { name: "搜索能力" }).fill("zzzz");
      await page.getByText("没有匹配的能力").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "capabilities-danger-selected",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    setup: async (page) => {
      await page.getByRole("checkbox", { name: "释放域名" }).click();
      await page.getByText("项破坏性能力待授予").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "capabilities-destructive-confirm",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    setup: async (page) => {
      await page.getByRole("checkbox", { name: "吊销通道" }).click();
      await page.getByRole("button", { name: /保存变更/ }).click();
      await page.getByRole("alertdialog").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "capabilities-saving",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    putDelayMs: 8_000,
    setup: async (page) => {
      await page.getByRole("checkbox", { name: "发起邀请注册" }).click();
      await page.getByRole("button", { name: /保存变更/ }).click();
      await page.waitForTimeout(400);
    },
  },
];

const beforeMatrix = [
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "dark" },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "dark" },
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "light" },
];

const afterMatrix = [
  ...beforeMatrix.map((entry) => ({ ...entry, states: ["capabilities-default"] })),
  {
    states: [
      "capabilities-search-empty",
      "capabilities-danger-selected",
      "capabilities-destructive-confirm",
      "capabilities-saving",
    ],
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "dark",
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

try {
  const states = shotSet === "before" ? beforeStates : afterStates;
  const matrix =
    shotSet === "before"
      ? beforeMatrix.map((entry) => ({ ...entry, states: beforeStates.map((state) => state.name) }))
      : afterMatrix;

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
      await context.route("**/api/**", mockHandler(stateDef));
      const page = await context.newPage();
      await page.goto(`${baseUrl}${stateDef.path}`, { waitUntil: "domcontentloaded" });
      await page.getByRole("heading", { name: "能力分配" }).waitFor({ timeout: 15_000 });
      await page.getByText(stateDef.readyText).first().waitFor({ timeout: 15_000 });
      await page.waitForTimeout(300);
      if (stateDef.setup) {
        await stateDef.setup(page);
        await page.waitForTimeout(250);
      }
      /* 交互会把页面滚到目标行；fullPage + sticky 顶栏会在中段重绘。
       * 截图前回到顶部，保证整页证据的行序与真实阅读顺序一致。 */
      await page.evaluate(() => window.scrollTo(0, 0));
      await page.waitForTimeout(200);
      const fileName = `${stateName}__${entry.viewport.label}__${entry.theme}.png`;
      await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
      entries.push({
        set: shotSet,
        state: stateName,
        path: stateDef.path,
        viewport: entry.viewport.label,
        theme: entry.theme,
        file: `${shotSet}/${fileName}`,
        note:
          stateName === "capabilities-default"
            ? "默认：主体面板 + 22 项目录（含继承/过期/目录外项）+ 变更摘要 + 直接能力明细"
            : stateName === "capabilities-search-empty"
              ? "目录搜索无结果（官方 Empty + 清空 CTA）"
              : stateName === "capabilities-danger-selected"
                ? "新授予破坏性能力：风险告警 + 组件内确认勾选（保存按钮锁定）"
                : stateName === "capabilities-destructive-confirm"
                  ? "移除已授予的破坏性能力：保存前官方 AlertDialog 二次确认（取消即不提交）"
                  : "保存中：保存按钮 Spinner + 全表单禁用（PUT 挂起）",
      });
      console.log(`[shot] ${shotSet}/${fileName}`);
      await context.close();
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
      page: "/capabilities（管理面 · 能力分配）",
      component: "PermissionPicker variant=page",
      baseUrl,
      generatedAt: new Date().toISOString(),
      entries: Object.values(sets).flat(),
      sets,
    },
    null,
    2,
  ),
);
console.log(`[shot] 完成 ${entries.length} 张 → ${outDir}`);
