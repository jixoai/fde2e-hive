/**
 * 管理端应用目录 /apps 应用图标 · before/after 截图与采样（change feat-hive-app-catalog-icons）
 *
 * 同一张 `/apps` 页面（mock API 返回 12 条应用：chat / tokenapi / dive / bugsink / skills /
 * magpie / models / contact / tunnels / domains / webrtc / pay）× {1440,390} × {dark,light}：
 *   before = origin/main 1874e4ae（卡片无图标：appIconCount=0）
 *   after  = 本分支（每卡 1 个 AppIcon：4 个官方母图 img + 8 个 lucide 字形 svg）
 *
 * 用法（两棵 worktree 各自起 dev server，端口 15496/15497）：
 *   SHOT_SET=before SHOT_WORKTREE_DIR=/private/tmp/hive-catalog-before SCREENSHOT_BASE_URL=http://localhost:15496 \
 *     node tools/screenshot-app-catalog-icons.mjs
 *   SHOT_SET=after  SHOT_WORKTREE_DIR=<本分支 worktree> SCREENSHOT_BASE_URL=http://localhost:15497 \
 *     node tools/screenshot-app-catalog-icons.mjs
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-app-catalog-icons/{before,after}/`（SHOT_OUT_DIR 覆盖），并合并写 manifest.json。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 */
import { mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { execSync } from "node:child_process";
import { fileURLToPath } from "node:url";

const require = createRequire(import.meta.url);
const worktreeRoot = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const mainRepoRoot = path.resolve(worktreeRoot, "../..");
const gitDir = process.env.SHOT_WORKTREE_DIR || worktreeRoot;
const shotSet = process.env.SHOT_SET === "before" ? "before" : "after";
const outRoot =
  process.env.SHOT_OUT_DIR ??
  path.join(mainRepoRoot, ".agents/reports/hive/hive-app-catalog-icons");
const outDir = path.join(outRoot, shotSet);
const baseUrl =
  process.env.SCREENSHOT_BASE_URL ??
  (shotSet === "before" ? "http://localhost:15496" : "http://localhost:15497");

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

// —— 固定 fixtures（确定性；与 applications 种子数据形状一致；不触真实后端）——

const ME = {
  id: "acct-admin",
  username: "hiveadmin",
  displayName: "Hive 管理员",
  email: "hiveadmin@users.hive.internal",
  role: "admin",
  realm: "internal",
  banned: false,
  kind: "personal",
  parentAccountId: null,
  createdVia: "internal",
  mustChangePassword: false,
  initialPasswordExpiresAt: null,
  createdAt: "2026-10-01T02:00:00.000Z",
  actorKind: "human",
  avatarUrl: null,
  avatarUpdatedAt: null,
};

const CAPABILITIES = [
  "chat.basic", "tokenapi:read", "tokenapi:write", "tokenapi:reveal",
  "dive:read", "dive:write", "bugtracker:read", "bugtracker:triage", "bugtracker:manage",
  "skills:read", "skills:manage", "models:read", "models:write",
  "contact:read", "contact:write", "contact:manage",
  "tunnels:read", "tunnels:write", "tunnels:release",
  "domains:read", "domains:write", "domains:release",
  "webrtc:read", "webrtc:issue",
  "pay:read", "pay:operate", "pay:reconcile", "pay:secrets",
].map((capability) => ({ capability, source: "manual", expiresAt: null }));

/** 12 条应用（与 0042_app_catalog.sql / 0047_pay.sql 种子一致；顺序＝截图卡片顺序）。 */
const APPS = [
  {
    key: "chat", name: "Chat", description: "团队对话与编程助手", category: "product",
    entryRoute: "/apps/chat", state: "public_on", visibleRealms: ["internal", "external"],
    defaultTemplateId: "c0000000-0000-4000-8000-000000000001",
    allowedCapabilities: ["chat.basic"], betaSubjectCount: 2, authorizationCount: 5,
  },
  {
    key: "tokenapi", name: "TokenAPI", description: "模型调用接入服务", category: "product",
    entryRoute: "/apps/token-api", state: "public_on", visibleRealms: ["internal", "external"],
    defaultTemplateId: "c0000000-0000-4000-8000-000000000002",
    allowedCapabilities: ["tokenapi:read", "tokenapi:write", "tokenapi:reveal"], betaSubjectCount: 0, authorizationCount: 3,
  },
  {
    key: "dive", name: "Dive 远程配置", description: "远程配置设备注册与同步", category: "product",
    entryRoute: "/apps/dive", state: "internal_only", visibleRealms: ["internal", "external"],
    defaultTemplateId: null, allowedCapabilities: ["dive:read", "dive:write"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "bugsink", name: "Bugsink", description: "错误追踪与事件归集", category: "integration",
    entryRoute: "/apps/bugsink", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: ["bugtracker:read", "bugtracker:triage", "bugtracker:manage"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "skills", name: "Skills", description: "技能库管理", category: "integration",
    entryRoute: "/apps/skills", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: ["skills:read", "skills:manage"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "magpie", name: "Magpie 服务", description: "AI 服务绑定与转发", category: "integration",
    entryRoute: "/apps/magpie", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: [], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "models", name: "模型管理", description: "模型配置档管理", category: "integration",
    entryRoute: "/apps/models", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: ["models:read", "models:write"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "contact", name: "联系线索", description: "官网联系表单与线索收件箱", category: "module",
    entryRoute: "/contact", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: ["contact:read", "contact:write", "contact:manage"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "tunnels", name: "隧道", description: "隧道自助接入", category: "access",
    entryRoute: "/tunnels", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: ["tunnels:read", "tunnels:write", "tunnels:release"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "domains", name: "域名", description: "域名自助接入", category: "access",
    entryRoute: "/domains", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: ["domains:read", "domains:write", "domains:release"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "webrtc", name: "WebRTC", description: "实时音视频自助接入", category: "access",
    entryRoute: "/webrtc", state: "internal_only", visibleRealms: ["internal"],
    defaultTemplateId: null, allowedCapabilities: ["webrtc:read", "webrtc:issue"], betaSubjectCount: 0, authorizationCount: 0,
  },
  {
    key: "pay", name: "交易", description: "应用、渠道、订单、对账与通知交易模块", category: "module",
    entryRoute: "/pay", state: "public_on", visibleRealms: ["internal", "external"],
    defaultTemplateId: null, allowedCapabilities: ["pay:read", "pay:operate", "pay:reconcile", "pay:secrets"], betaSubjectCount: 1, authorizationCount: 2,
  },
];

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

function mockHandler(state) {
  return async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    const method = request.method();

    if (p === "/api/auth/me") {
      return json(route, {
        account: ME,
        mustChangePassword: false,
        capabilities: CAPABILITIES,
        primaryEmail: ME.email,
        emails: [],
        sessionAudience: "hive",
      });
    }
    if (p === "/api/notifications" || p === "/api/notifications/unread") {
      return json(route, { items: [], unread: 0 });
    }
    if (p === "/api/oauth/consents") return json(route, { items: [] });
    if (p === "/api/admin/apps" && method === "GET") {
      state.appsRequests = (state.appsRequests ?? 0) + 1;
      return json(route, { items: APPS });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${p}` }, 404);
  };
}

/** 采样每张卡片的图标结构 / 来源 / 加载状态与卡片溢出；before/after 同一口径。 */
async function samplePage(page) {
  await page.waitForFunction(
    () => document.querySelectorAll('[data-slot="card"]').length === 12,
    null,
    { timeout: 15_000 },
  );
  /* 已收录 key 的官方母图是外站请求；等 img 完成（成功或失败回退）再采样/截图。 */
  await page
    .waitForFunction(
      () =>
        Array.from(document.querySelectorAll('[data-slot="app-icon"] img')).every(
          (img) => img.complete,
        ),
      null,
      { timeout: 12_000 },
    )
    .catch(() => undefined);

  return page.evaluate(() => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const cards = Array.from(document.querySelectorAll('[data-slot="card"]'));
    const items = cards.map((card) => {
      const iconEl = card.querySelector('[data-slot="card-header"] [data-slot="app-icon"]');
      const titleEl = card.querySelector('[data-slot="card-title"]');
      const img = iconEl?.querySelector("img") ?? null;
      const glyph = iconEl?.querySelector("svg") ?? null;
      const cardRect = card.getBoundingClientRect();
      const titleRect = titleEl?.getBoundingClientRect();
      return {
        title: normalize(titleEl?.textContent),
        iconCount: iconEl ? 1 : 0,
        imgCount: img ? 1 : 0,
        glyphCount: glyph ? 1 : 0,
        imgSrc: img?.getAttribute("src") ?? null,
        imgLoaded: img ? img.complete && img.naturalWidth > 0 : false,
        iconAriaHidden: iconEl?.getAttribute("aria-hidden") ?? null,
        iconBeforeTitle: Boolean(
          iconEl && titleEl && iconEl.compareDocumentPosition(titleEl) & Node.DOCUMENT_POSITION_FOLLOWING,
        ),
        iconRect: iconEl
          ? (() => {
              const r = iconEl.getBoundingClientRect();
              return { width: Math.round(r.width), height: Math.round(r.height) };
            })()
          : null,
        titleRect: titleRect
          ? { width: Math.round(titleRect.width), height: Math.round(titleRect.height) }
          : null,
        cardOverflowOk: card.scrollWidth <= card.clientWidth + 1,
        cardRect: { width: Math.round(cardRect.width), height: Math.round(cardRect.height) },
      };
    });
    const iconNodes = Array.from(document.querySelectorAll('[data-slot="app-icon"]'));
    return {
      pageTitle: normalize(document.querySelector("h1")?.textContent),
      cardCount: cards.length,
      appIconCount: iconNodes.length,
      imgCount: document.querySelectorAll('[data-slot="app-icon"] img').length,
      glyphCount: document.querySelectorAll('[data-slot="app-icon"] svg').length,
      items,
      docScrollWidth: document.documentElement.scrollWidth,
      windowWidth: window.innerWidth,
      overflowOk: document.documentElement.scrollWidth <= window.innerWidth,
      cardsOverflowOk: items.every((item) => item.cardOverflowOk),
    };
  });
}

const VIEWPORTS = [
  { label: "1440", width: 1440, height: 900 },
  { label: "390", width: 390, height: 844 },
];
const THEMES = ["dark", "light"];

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
  for (const viewport of VIEWPORTS) {
    for (const theme of THEMES) {
      const context = await browser.newContext({
        viewport: { width: viewport.width, height: viewport.height },
        colorScheme: theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, theme);
      const state = {};
      await context.route("**/api/**", mockHandler(state));
      const page = await context.newPage();
      const pageErrors = [];
      const failedIconRequests = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      page.on("requestfailed", (request) => {
        if (request.url().includes("/icons/")) failedIconRequests.push(request.url());
      });
      page.on("response", (response) => {
        if (response.url().includes("/icons/") && response.status() >= 400) {
          failedIconRequests.push(`${response.status()} ${response.url()}`);
        }
      });
      try {
        await page.goto(`${baseUrl}/apps`, { waitUntil: "domcontentloaded" });
        await page.getByRole("heading", { name: "应用目录", level: 1 }).waitFor({ timeout: 15_000 });
        await page.getByText("TokenAPI").first().waitFor({ timeout: 15_000 });
        const sampled = await samplePage(page);
        const file = `${shotSet}/app-catalog__${viewport.label}__${theme}.png`;
        await page.screenshot({ path: path.join(outDir, path.basename(file)), fullPage: false });
        if (!sampled.overflowOk) {
          failures.push(`${viewport.label}/${theme} 页面横向溢出 ${sampled.docScrollWidth}>${sampled.windowWidth}`);
        }
        if (!sampled.cardsOverflowOk) {
          failures.push(`${viewport.label}/${theme} 卡片横向溢出`);
        }
        if (sampled.cardCount !== APPS.length) {
          failures.push(`${viewport.label}/${theme} 卡片数 ${sampled.cardCount} !== ${APPS.length}`);
        }
        const expectedIcons = shotSet === "after" ? APPS.length : 0;
        if (sampled.appIconCount !== expectedIcons) {
          failures.push(`${viewport.label}/${theme} appIconCount=${sampled.appIconCount} 期望=${expectedIcons}`);
        }
        if (pageErrors.length > 0) failures.push(`${viewport.label}/${theme} pageerror: ${pageErrors[0]}`);
        entries.push({
          set: shotSet,
          state: "app-catalog",
          path: "/apps",
          viewport: viewport.label,
          theme,
          file,
          overflowOk: sampled.overflowOk,
          cardsOverflowOk: sampled.cardsOverflowOk,
          pageErrors,
          failedIconRequests,
          ...sampled,
          note: "/apps 应用目录：12 张应用卡（before 无图标 / after 每卡 AppIcon）",
        });
        console.log(
          `[shot] ${file} cards=${sampled.cardCount} icons=${sampled.appIconCount} img=${sampled.imgCount} glyph=${sampled.glyphCount} overflow=${sampled.overflowOk}`,
        );
      } catch (error) {
        failures.push(
          `${viewport.label}/${theme} 截图失败: ${error instanceof Error ? error.message : error}`,
        );
        console.error(`[fail] ${viewport.label}/${theme}`, error);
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
/* 提交绑定元数据：读实际被截图服务的 worktree（SHOT_WORKTREE_DIR）当前 HEAD 与 merge-base(origin/main)。 */
const gitCmd = (cmd) => {
  try {
    return execSync(`git -C ${gitDir} ${cmd}`, { encoding: "utf8" }).trim();
  } catch {
    return null;
  }
};
const headShort = (gitCmd("rev-parse HEAD") ?? "").slice(0, 8) || previous.head || null;
const baseShort = (gitCmd("merge-base HEAD origin/main") ?? "").slice(0, 8) || previous.base || null;
const worktreeClean = gitCmd("status --porcelain") === "";
const servedRef = process.env.SHOT_REF ? process.env.SHOT_REF.slice(0, 8) : (shotSet === "before" ? baseShort : headShort);
for (const entry of entries) entry.gitHead = servedRef;
const sets = { ...previous.sets, [shotSet]: entries };
const setBinding = {
  ...(previous.setBinding ?? {}),
  [shotSet]: { head: servedRef, base: baseShort, cleanWorktree: worktreeClean, generatedAt: new Date().toISOString() },
};
const topHead = shotSet === "after" ? headShort : (previous.head ?? headShort);
const topBase = baseShort ?? previous.base ?? null;
const topClean = shotSet === "after" ? worktreeClean : (previous.cleanWorktree ?? worktreeClean);
await writeFile(
  manifestPath,
  JSON.stringify(
    {
      page: "/apps（管理端 · 应用目录，12 张应用卡）",
      change: "feat-hive-app-catalog-icons",
      baseUrl,
      generatedAt: new Date().toISOString(),
      head: topHead,
      base: topBase,
      cleanWorktree: topClean,
      setBinding,
      sets,
      entries: Object.values(sets).flat(),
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
