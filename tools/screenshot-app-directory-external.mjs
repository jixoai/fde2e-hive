/**
 * Hive 管理端 /apps 外部应用目录 + /apps/manage 应用管理 · before/after 截图与采样
 * （change feat-hive-app-directory-external）
 *
 * 采样页面 × {1440,390} × {dark,light}，API 走 mock 确定性 fixture：
 *   before = origin/main `a07965a2` 的 `/apps`（12 张内部/外部应用卡 + 「管理应用」按钮 + 0 外链）
 *   after  = 本分支（`/apps` 5 张外部卡：图标/类别/打开外链；`/apps/manage` 12 张管理卡 + 管理按钮）
 *
 * 采样字段（同一口径）：
 *   cardCount、externalLinks（href/target/rel/label）、manageButtons（数量与文本）、
 *   internalKeysPresent（卡片 data-app-key 是否含内部 Hive 子应用）、overflow（页面/卡片横向溢出）、
 *   pageErrors、icons（app-icon 计数与 img/svg 分配）、tabs（仅 before /apps 或 after /apps/manage）。
 *
 * 用法（两棵 worktree 各自起 dev server，端口 13793/13794，仅 127.0.0.1）：
 *   SHOT_SET=before SHOT_WORKTREE_DIR=/private/tmp/hive-icon-tabs-before SCREENSHOT_BASE_URL=http://127.0.0.1:13793 \
 *     node tools/screenshot-app-directory-external.mjs
 *   SHOT_SET=after  SHOT_WORKTREE_DIR=<本分支 worktree> SCREENSHOT_BASE_URL=http://127.0.0.1:13794 \
 *     node tools/screenshot-app-directory-external.mjs
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-app-directory-external/{before,after}/`（SHOT_OUT_DIR 覆盖），
 * 并合并写 manifest.json（head/base/setBinding/cleanWorktree + 每条采样）。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产；center.fde2e.com 图标走本地 account-icon 资产。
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-app-directory-external");
const outDir = path.join(outRoot, shotSet);
const baseUrl =
  process.env.SCREENSHOT_BASE_URL ??
  (shotSet === "before" ? "http://127.0.0.1:13793" : "http://127.0.0.1:13794");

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

// —— 固定 fixtures（确定性；与 0042_app_catalog.sql / 0047_pay.sql 种子一致；不触真实后端）——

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

/** 12 条应用（与 0042_app_catalog.sql / 0047_pay.sql 种子一致；before /apps 与 after /apps/manage 共用）。 */
const APPS = [
  { key: "chat", name: "Chat", description: "团队对话与编程助手", category: "product", state: "public_on", visibleRealms: ["internal", "external"], defaultTemplateId: "c0000000-0000-4000-8000-000000000001", allowedCapabilities: ["chat.basic"], betaSubjectCount: 2, authorizationCount: 5 },
  { key: "tokenapi", name: "TokenAPI", description: "模型调用接入服务", category: "product", state: "public_on", visibleRealms: ["internal", "external"], defaultTemplateId: "c0000000-0000-4000-8000-000000000002", allowedCapabilities: ["tokenapi:read", "tokenapi:write", "tokenapi:reveal"], betaSubjectCount: 0, authorizationCount: 3 },
  { key: "dive", name: "Dive 远程配置", description: "远程配置设备注册与同步", category: "product", state: "internal_only", visibleRealms: ["internal", "external"], defaultTemplateId: null, allowedCapabilities: ["dive:read", "dive:write"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "bugsink", name: "Bugsink", description: "错误追踪与事件归集", category: "integration", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["bugtracker:read", "bugtracker:triage", "bugtracker:manage"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "skills", name: "Skills", description: "技能库管理", category: "integration", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["skills:read", "skills:manage"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "magpie", name: "Magpie 服务", description: "AI 服务绑定与转发", category: "integration", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: [], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "models", name: "模型管理", description: "模型配置档管理", category: "integration", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["models:read", "models:write"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "contact", name: "联系线索", description: "官网联系表单与线索收件箱", category: "module", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["contact:read", "contact:write", "contact:manage"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "tunnels", name: "隧道", description: "隧道自助接入", category: "access", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["tunnels:read", "tunnels:write", "tunnels:release"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "domains", name: "域名", description: "域名自助接入", category: "access", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["domains:read", "domains:write", "domains:release"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "webrtc", name: "WebRTC", description: "实时音视频自助接入", category: "access", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["webrtc:read", "webrtc:issue"], betaSubjectCount: 0, authorizationCount: 0 },
  { key: "pay", name: "交易", description: "应用、渠道、订单、对账与通知交易模块", category: "module", state: "public_on", visibleRealms: ["internal", "external"], defaultTemplateId: null, allowedCapabilities: ["pay:read", "pay:operate", "pay:reconcile", "pay:secrets"], betaSubjectCount: 1, authorizationCount: 2 },
];

const INTERNAL_KEYS = ["bugsink", "skills-hive", "magpie", "models", "contact", "pay", "tunnels", "domains", "webrtc", "dive", "chat-config", "tokens", "mail", "hive"];

const VIEWPORTS = [
  { label: "1440", width: 1440, height: 900 },
  { label: "390", width: 390, height: 844 },
];
const THEMES = ["dark", "light"];

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

/** before /apps 的 12 卡管理页与 after /apps/manage 共用 `/api/admin/apps` mock。 */
function mockHandler() {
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
    if (p === "/api/admin/apps" && method === "GET") return json(route, { items: APPS });
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${p}` }, 404);
  };
}

/** 采样 /apps（外部目录或 before 管理目录）、/apps/manage：卡片/外链/管理按钮/内部 key/溢出/图标/Tabs。 */
async function samplePage(page, expectedCards) {
  await page.waitForFunction(
    (n) => document.querySelectorAll('[data-slot="card"]').length === n,
    expectedCards,
    { timeout: 15_000 },
  );
  await page
    .waitForFunction(
      () => Array.from(document.querySelectorAll('[data-slot="app-icon"] img')).every((img) => img.complete),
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
      const anchors = Array.from(card.querySelectorAll("a"));
      return {
        key: card.getAttribute("data-app-key") ?? null,
        title: normalize(titleEl?.textContent),
        iconCount: iconEl ? 1 : 0,
        imgSrc: img?.getAttribute("src") ?? null,
        imgLoaded: img ? img.complete && img.naturalWidth > 0 : false,
        glyphCount: glyph ? 1 : 0,
        anchors: anchors.map((a) => ({
          text: normalize(a.textContent),
          ariaLabel: a.getAttribute("aria-label"),
          href: a.getAttribute("href"),
          target: a.getAttribute("target"),
          rel: a.getAttribute("rel"),
        })),
        cardOverflowOk: card.scrollWidth <= card.clientWidth + 1,
      };
    });
    /* 外部链接 = 卡片内 target=_blank 的锚点；管理按钮 = 卡片内文本含「管理应用」的按钮。 */
    const externalLinks = items.flatMap((item) =>
      item.anchors
        .filter((a) => a.target === "_blank")
        .map((a) => ({ key: item.key, ...a })),
    );
    /* 「管理应用」按钮：全局 button/[role=button] 文本含「管理应用」的计数（before /apps=12；after /apps=0）。 */
    const manageButtons = Array.from(
      document.querySelectorAll('button, [data-slot="button"], [role="button"]'),
    ).filter((el) => normalize(el.textContent).includes("管理应用")).length;
    const keysPresent = items.map((item) => item.key).filter(Boolean);
    const internalKeysPresent = keysPresent.filter((key) => window.__INTERNAL_KEYS.includes(key));
    return {
      pageTitle: normalize(document.querySelector("h1")?.textContent),
      cardCount: cards.length,
      appIconCount: document.querySelectorAll('[data-slot="app-icon"]').length,
      imgCount: document.querySelectorAll('[data-slot="app-icon"] img').length,
      glyphCount: document.querySelectorAll('[data-slot="app-icon"] svg').length,
      tabsCount: document.querySelectorAll('[data-slot="tabs-list"]').length,
      externalLinks,
      externalLinkCount: externalLinks.length,
      manageButtonCount: manageButtons,
      keysPresent,
      internalKeysPresent,
      docScrollWidth: document.documentElement.scrollWidth,
      windowWidth: window.innerWidth,
      overflowOk: document.documentElement.scrollWidth <= window.innerWidth,
      cardsOverflowOk: items.every((item) => item.cardOverflowOk),
      items,
    };
  });
}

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

/* 页面配置：before 只有 /apps（12 卡管理目录）；after 有 /apps（5 外部卡）与 /apps/manage（12 卡管理）。 */
const PAGES =
  shotSet === "before"
    ? [{ state: "app-directory", path: "/apps", expectedCards: APPS.length, title: "应用目录" }]
    : [
        { state: "app-directory", path: "/apps", expectedCards: 5, title: "应用目录" },
        { state: "app-manage", path: "/apps/manage", expectedCards: APPS.length, title: "应用管理" },
      ];

await mkdir(outDir, { recursive: true });
const browser = await launchBrowser();
const entries = [];
const failures = [];

try {
  for (const pageCfg of PAGES) {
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
        await context.addInitScript((keys) => {
          window.__INTERNAL_KEYS = keys;
        }, INTERNAL_KEYS);
        await context.route("**/api/**", mockHandler());
        /* center.fde2e.com 图标走仓内资产（确定性，不触外网）。 */
        const iconPng = await readFile(
          path.join(worktreeRoot, "apps/web/public/account-icon/icon-64.png"),
        );
        await context.route("https://center.fde2e.com/icons/**", (route) =>
          route.fulfill({ status: 200, contentType: "image/png", body: iconPng }),
        );
        const page = await context.newPage();
        const pageErrors = [];
        page.on("pageerror", (error) => pageErrors.push(String(error)));
        try {
          await page.goto(`${baseUrl}${pageCfg.path}`, { waitUntil: "domcontentloaded" });
          await page
            .getByRole("heading", { name: pageCfg.title, level: 1 })
            .waitFor({ timeout: 15_000 });
          const sampled = await samplePage(page, pageCfg.expectedCards);
          const file = `${shotSet}/${pageCfg.state}__${viewport.label}__${theme}.png`;
          await page.screenshot({ path: path.join(outDir, path.basename(file)), fullPage: false });

          if (!sampled.overflowOk) {
            failures.push(`${pageCfg.path} ${viewport.label}/${theme} 页面横向溢出 ${sampled.docScrollWidth}>${sampled.windowWidth}`);
          }
          if (!sampled.cardsOverflowOk) {
            failures.push(`${pageCfg.path} ${viewport.label}/${theme} 卡片横向溢出`);
          }
          if (sampled.cardCount !== pageCfg.expectedCards) {
            failures.push(`${pageCfg.path} ${viewport.label}/${theme} 卡片数 ${sampled.cardCount} !== ${pageCfg.expectedCards}`);
          }
          /* after /apps：5 张外部卡必须 5 个 https 外链（target=_blank + rel 含 noopener）、0 管理按钮、0 内部 key。 */
          if (shotSet === "after" && pageCfg.state === "app-directory") {
            if (sampled.externalLinkCount !== 5) {
              failures.push(`${pageCfg.path} ${viewport.label}/${theme} 外链数 ${sampled.externalLinkCount} !== 5`);
            }
            const badLinks = sampled.externalLinks.filter(
              (link) =>
                !String(link.href ?? "").startsWith("https://") ||
                link.target !== "_blank" ||
                !String(link.rel ?? "").includes("noopener"),
            );
            if (badLinks.length > 0) {
              failures.push(`${pageCfg.path} ${viewport.label}/${theme} 外链属性不合规 ${badLinks.length}`);
            }
            if (sampled.manageButtonCount !== 0) {
              failures.push(`${pageCfg.path} ${viewport.label}/${theme} 仍出现管理应用按钮 ${sampled.manageButtonCount}`);
            }
            if (sampled.internalKeysPresent.length > 0) {
              failures.push(`${pageCfg.path} ${viewport.label}/${theme} 出现内部 key ${sampled.internalKeysPresent.join(",")}`);
            }
          }
          /* before /apps：旧管理目录基线（12 卡 + 12 个管理应用按钮 + 0 外链）。 */
          if (shotSet === "before") {
            if (sampled.manageButtonCount !== 12 || sampled.externalLinkCount !== 0) {
              failures.push(`${pageCfg.path} ${viewport.label}/${theme} before 基线不符 manageButtons=${sampled.manageButtonCount} externalLinks=${sampled.externalLinkCount}`);
            }
          }
          if (pageErrors.length > 0) failures.push(`${pageCfg.path} ${viewport.label}/${theme} pageerror: ${pageErrors[0]}`);

          entries.push({
            set: shotSet,
            state: pageCfg.state,
            path: pageCfg.path,
            viewport: viewport.label,
            theme,
            file,
            overflowOk: sampled.overflowOk,
            cardsOverflowOk: sampled.cardsOverflowOk,
            pageErrors,
            ...sampled,
            note:
              pageCfg.state === "app-directory"
                ? shotSet === "before"
                  ? "/apps（origin/main）：12 张内部/外部应用卡 + 管理应用按钮 + 0 外链"
                  : "/apps（after）：5 张外部应用卡（图标/类别/描述/打开外链）+ 0 管理按钮 + 0 内部 key"
                : "/apps/manage（after）：12 张管理卡 + 管理应用按钮仍可用",
          });
          console.log(
            `[shot] ${file} title=${sampled.pageTitle} cards=${sampled.cardCount} icons=${sampled.appIconCount} links=${sampled.externalLinkCount} manage=${sampled.manageButtonCount} internal=${sampled.internalKeysPresent.length} overflow=${sampled.overflowOk}`,
          );
        } catch (error) {
          failures.push(
            `${pageCfg.path} ${viewport.label}/${theme} 截图失败: ${error instanceof Error ? error.message : error}`,
          );
          console.error(`[fail] ${pageCfg.path} ${viewport.label}/${theme}`, error);
        } finally {
          await context.close();
        }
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
const servedRef = process.env.SHOT_REF
  ? process.env.SHOT_REF.slice(0, 8)
  : shotSet === "before"
    ? baseShort
    : headShort;
for (const entry of entries) entry.gitHead = servedRef;
const sets = { ...previous.sets, [shotSet]: entries };
const setBinding = {
  ...(previous.setBinding ?? {}),
  [shotSet]: {
    head: servedRef,
    base: baseShort,
    cleanWorktree: worktreeClean,
    generatedAt: new Date().toISOString(),
  },
};
const topHead = shotSet === "after" ? headShort : (previous.head ?? headShort);
const topBase = baseShort ?? previous.base ?? null;
const topClean = shotSet === "after" ? worktreeClean : (previous.cleanWorktree ?? worktreeClean);
await writeFile(
  manifestPath,
  JSON.stringify(
    {
      page: "/apps（管理端 · 应用目录：before 12 内部/外部卡 + 管理按钮 / after 5 外部卡 + /apps/manage 12 管理卡）",
      change: "feat-hive-app-directory-external",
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

