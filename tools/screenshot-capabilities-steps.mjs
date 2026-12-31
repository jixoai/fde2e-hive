/**
 * /capabilities 能力分配 · Steps 3 步工作流截图矩阵（change feat-hive-capabilities-steps）
 *
 * 用法（两棵 worktree 各自起 `pnpm --filter @fde2e-hive/web dev`，端口 15434）：
 *   SHOT_SET=before node tools/screenshot-capabilities-steps.mjs   # main（平铺单页）
 *   SHOT_SET=after  node tools/screenshot-capabilities-steps.mjs   # 本分支（3 步 Steps）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-capabilities-steps/{before,after}/`（SHOT_OUT_DIR 覆盖），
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-capabilities-steps");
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
  { capability: "tunnels:release", source: "manual", expiresAt: null },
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
    if (/^\/api\/admin\/accounts\/[^/]+\/capabilities(\/[^/]+)?$/.test(pathname)) {
      if (method === "PUT") {
        if (state.putDelayMs) {
          await new Promise((resolve) => setTimeout(resolve, state.putDelayMs));
        }
        return json(route, CAPABILITIES);
      }
      if (method === "DELETE") return json(route, { ok: true });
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

// —— 状态定义 ——

const beforeStates = [
  {
    name: "capabilities-default",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    note: "重构前：/capabilities 平铺单页（选择账户卡 + 主体/目录/摘要三栏 + 直接能力明细）",
  },
];

const afterStates = [
  {
    name: "step1-select",
    path: "/capabilities",
    readyText: "选择账户",
    note: "步骤 1 选择账户：账户搜索 + 单选列表；页脚「下一步：配置能力」未选账户时禁用",
  },
  {
    name: "step2-configure",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    note: "步骤 2 配置能力（?accountId= 深链直达）：主体摘要 + 能力目录 + 变更摘要；页脚 上一步/下一步（保存不在本步）",
  },
  {
    name: "step2-search-empty",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    setup: async (page) => {
      await page.getByRole("searchbox", { name: "搜索能力" }).fill("zzzz");
      await page.getByText("没有匹配的能力").waitFor({ timeout: 5_000 });
    },
    note: "步骤 2 目录搜索无结果（官方 Empty + 清空 CTA）",
  },
  {
    name: "step3-confirm",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    setup: async (page) => {
      await page.getByRole("checkbox", { name: "发起邀请注册" }).click();
      await page.getByRole("button", { name: /下一步：确认变更/ }).click();
      await page.getByText("变更摘要").waitFor({ timeout: 5_000 });
    },
    note: "步骤 3 确认并保存：只读变更清单（新增/回收逐项）+ 直接能力明细 + 页脚保存变更",
  },
  {
    name: "step3-danger-gate",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    setup: async (page) => {
      await page.getByRole("checkbox", { name: "释放域名" }).click();
      await page.getByRole("button", { name: /下一步：确认变更/ }).click();
      await page.getByText("项破坏性能力待授予").waitFor({ timeout: 5_000 });
    },
    note: "步骤 3 危险授予确认门：破坏性能力告警 + 勾选确认（保存按钮锁定）",
  },
  {
    name: "step3-destructive-confirm",
    path: "/capabilities?accountId=acct-ops",
    readyText: "能力目录",
    setup: async (page) => {
      await page.getByRole("checkbox", { name: "释放隧道" }).click();
      await page.getByRole("button", { name: /下一步：确认变更/ }).click();
      await page.getByRole("button", { name: /保存变更/ }).click();
      await page.getByRole("alertdialog").waitFor({ timeout: 5_000 });
    },
    note: "步骤 3 破坏性移除：保存前官方 AlertDialog 二次确认（取消即不提交）",
  },
];

// 视口矩阵（四档：1440 / 1024 / 390 / 375）+ 明暗主题
const desktopMatrix = [
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "dark" },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "dark" },
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "light" },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark" },
  { viewport: { label: "375", width: 375, height: 667 }, theme: "dark" },
];

const beforeMatrix = [
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "dark", states: ["capabilities-default"] },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "dark", states: ["capabilities-default"] },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark", states: ["capabilities-default"] },
];

const afterMatrix = [
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "dark", states: ["step1-select", "step2-configure", "step3-confirm"] },
  { viewport: { label: "1024", width: 1024, height: 900 }, theme: "dark", states: ["step2-configure"] },
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "light", states: ["step2-configure", "step3-confirm"] },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark", states: ["step1-select", "step2-configure", "step3-confirm"] },
  { viewport: { label: "375", width: 375, height: 667 }, theme: "dark", states: ["step2-configure"] },
  {
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "dark",
    states: ["step2-search-empty", "step3-danger-gate", "step3-destructive-confirm"],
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
  const states = shotSet === "before" ? beforeStates : afterStates;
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
      await context.route("**/api/**", mockHandler(stateDef));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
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
        /* 无横向溢出的几何断言（390/375 必测）。 */
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        const overflowOk = overflow.doc <= overflow.win;
        if (!overflowOk) failures.push(`${stateName}@${viewportLabel(entry)} 横向溢出 ${overflow.doc}>${overflow.win}`);
        if (pageErrors.length > 0) failures.push(`${stateName}@${viewportLabel(entry)} pageerror: ${pageErrors[0]}`);
        const fileName = `${stateName}__${entry.viewport.label}__${entry.theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
        entries.push({
          set: shotSet,
          state: stateName,
          path: stateDef.path,
          viewport: entry.viewport.label,
          theme: entry.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          note: stateDef.note,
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
      page: "/capabilities（管理面 · 能力分配）",
      change: "feat-hive-capabilities-steps",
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
