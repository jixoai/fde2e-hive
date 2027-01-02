/**
 * Hive 管理端 /apps 应用图标 + 分类 Tabs + 侧栏应用图标 · before/after 截图与采样
 * （change feat-hive-ui-app-icon-tabs-standard）
 *
 * 同一组页面 × {1440,390} × {dark,light}，mock API 确定性 fixture：
 *   before = origin/main 基线（a07965a2，旧圆角字形兜底 + 列表 h-auto flex-wrap + 侧栏 lucide 图标 + line 下划线被裁）
 *   after  = 本分支（无圆角字形兜底 + PageTabs 桌面 h-8/移动 h-12 单行滚动 + 侧栏 AppIcon inline + 47px 触控 + line 下划线静止可见）
 *
 * 采样页面：
 *   - /apps（管理端 · 应用目录）：分类 Tabs 高度（list/trigger）、横向溢出、图标计算圆角（母图与字形）
 *   - /apps（侧栏）：应用组条目 [data-slot=app-icon]（收起 1440 + 移动抽屉 390）
 *   - /pay（line variant）：交易模块子导航下划线静止可见、外层滚动容器不裁、390 可横向滚动
 * 每个 {1440,390} × {dark,light} 采 3 张（/apps、侧栏态、/pay）= 12 张/套，before/after 共 24 张。
 *
 * 用法（两棵 worktree 各自起 dev server，端口 13790/13791）：
 *   SHOT_SET=before SHOT_WORKTREE_DIR=/private/tmp/hive-icon-tabs-before SCREENSHOT_BASE_URL=http://127.0.0.1:13790 \
 *     node tools/screenshot-app-icon-tabs-standard.mjs
 *   SHOT_SET=after  SHOT_WORKTREE_DIR=<本分支 worktree> SCREENSHOT_BASE_URL=http://127.0.0.1:13791 \
 *     node tools/screenshot-app-icon-tabs-standard.mjs
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-app-icon-tabs-standard/{before,after}/`（SHOT_OUT_DIR 覆盖），
 * 并合并写 manifest.json（head/base/setBinding/cleanWorktree + 每条采样）。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产；center.fde2e.com 图标走本地 account-icon 资产替代（避免外网）。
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-app-icon-tabs-standard");
const outDir = path.join(outRoot, shotSet);
const baseUrl =
  process.env.SCREENSHOT_BASE_URL ??
  (shotSet === "before" ? "http://127.0.0.1:13790" : "http://127.0.0.1:13791");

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

// —— 固定 fixtures（确定性；与生产种子一致；不触真实后端）——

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

const VIEWPORTS = [
  { label: "1440", width: 1440, height: 900 },
  { label: "390", width: 390, height: 844 },
];
const THEMES = ["dark", "light"];

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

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
    /* /pay（line variant 下划线证据）：确定性空数据，页面仍展示 PageHeader + 交易模块子导航。 */
    if (p === "/api/pay/system/status") {
      return json(route, { status: "ok", db: "ok", summary: {}, time: "2027-01-02T00:00:00.000Z" });
    }
    if (p === "/api/pay/events/stream") {
      return route.fulfill({ status: 200, contentType: "text/event-stream", body: ":\n\n" });
    }
    if (p === "/api/pay/stats/orders") {
      return json(route, {
        summary: { created: 0, confirmed: 0, unpaid: 0, disputed: 0 },
        series: [],
      });
    }
    if (p === "/api/pay/orders") {
      return json(route, { items: [], total: 0, limit: 20, offset: 0 });
    }
    if (p === "/api/pay/notifications") return json(route, { items: [] });
    if (p === "/api/pay/entries" || p.startsWith("/api/pay/reconciliation/")) {
      return json(route, { items: [] });
    }
    if (p === "/api/pay/events") return json(route, { items: [] });
    if (p === "/api/pay/apps" || p === "/api/pay/channels") return json(route, { items: [] });
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${p}` }, 404);
  };
}

/** 采样 /apps 页：分类 Tabs 几何 + 卡片图标计算圆角 + 横向溢出。 */
async function sampleCatalog(page) {
  await page.waitForFunction(
    () => document.querySelectorAll('[data-slot="card"]').length === 12,
    null,
    { timeout: 15_000 },
  );
  await page
    .waitForFunction(
      () =>
        Array.from(document.querySelectorAll('[data-slot="app-icon"] img')).every((img) => img.complete),
      null,
      { timeout: 12_000 },
    )
    .catch(() => undefined);
  return page.evaluate(() => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const list = document.querySelector('[data-slot="tabs-list"]');
    const triggers = Array.from(document.querySelectorAll('[data-slot="tabs-trigger"]'));
    const rectOf = (el) => {
      const r = el.getBoundingClientRect();
      return { width: Math.round(r.width), height: Math.round(r.height), top: Math.round(r.top), bottom: Math.round(r.bottom) };
    };
    const listCs = list ? getComputedStyle(list) : null;
    const scroll = list?.closest('[data-slot="page-tabs-scroll"]') ?? list?.parentElement ?? null;
    const scrollCs = scroll ? getComputedStyle(scroll) : null;
    const triggerRects = triggers.map((t) => rectOf(t));
    /* 图标采样只取应用卡片内的 AppIcon（侧栏也有 app-icon，单独由 sampleSidebar 采样）。 */
    const cards = Array.from(document.querySelectorAll('[data-slot="card"]'));
    const cardIcons = cards.flatMap((card) => Array.from(card.querySelectorAll('[data-slot="app-icon"]')));
    const images = cardIcons.flatMap((node) => Array.from(node.querySelectorAll("img")));
    const glyphs = cardIcons.flatMap((node) => Array.from(node.querySelectorAll("svg")));
    const iconNodes = cardIcons;
    return {
      pageTitle: normalize(document.querySelector("h1")?.textContent),
      cardCount: cards.length,
      docScrollWidth: document.documentElement.scrollWidth,
      windowWidth: window.innerWidth,
      overflowOk: document.documentElement.scrollWidth <= window.innerWidth + 1,
      tabs: list
        ? {
            listRect: rectOf(list),
            listClass: list.className,
            overflowX: listCs.overflowX,
            listScrollWidth: list.scrollWidth,
            listClientWidth: list.clientWidth,
            triggerRects,
            triggerOverflowCount: triggerRects.filter((t) => t.bottom > rectOf(list).bottom + 1).length,
            hasHFalse: !/(?:^|\s)h-auto(?=\s|$)/.test(list.className),
            hasFlexWrap: /(?:^|\s)flex-wrap(?=\s|$)/.test(list.className),
            scroll: scroll
              ? {
                  slot: scroll.getAttribute("data-slot"),
                  className: scroll.className,
                  overflowX: scrollCs.overflowX,
                  overflowY: scrollCs.overflowY,
                  horizontalScrollable: scroll.scrollWidth > scroll.clientWidth + 1,
                }
              : null,
          }
        : null,
      icons: iconNodes.map((node) => {
        const cs = getComputedStyle(node);
        const r = node.getBoundingClientRect();
        return {
          dataImage: node.getAttribute("data-image"),
          className: node.className,
          width: Math.round(r.width),
          height: Math.round(r.height),
          borderRadius: cs.borderRadius,
          backgroundColor: cs.backgroundColor,
          overflow: cs.overflow,
          hasImg: Boolean(node.querySelector("img")),
          hasSvg: Boolean(node.querySelector("svg")),
          imgClass: node.querySelector("img")?.className ?? null,
          svgClass: node.querySelector("svg")?.getAttribute("class") ?? null,
        };
      }),
      imgCount: images.length,
      glyphCount: glyphs.length,
      imgLoadedCount: images.filter((img) => img.complete && img.naturalWidth > 0).length,
    };
  });
}

/** 采样侧栏：应用组条目是否 [data-slot=app-icon]、尺寸、是否裸字形/母图、折叠态。 */
async function sampleSidebar(page) {
  return page.evaluate(() => {
    const sidebar = document.querySelector('[data-slot="sidebar"]');
    const targetTitles = ["应用中心", "错误监控", "技能库", "Dive 远程配置", "Chat 应用", "Magpie 服务", "API 令牌", "交易", "域名管理"];
    const buttons = Array.from(document.querySelectorAll('[data-slot="sidebar-menu-button"]'));
    const items = targetTitles.map((name) => {
      const button = buttons.find((el) => (el.textContent || "").includes(name));
      if (!button) return { name, missing: true };
      const icon = button.querySelector('[data-slot="app-icon"]');
      const legacySvg = icon ? null : button.querySelector("svg");
      const cs = icon ? getComputedStyle(icon) : null;
      const r = icon?.getBoundingClientRect();
      return {
        name,
        hasAppIcon: Boolean(icon),
        hasLegacyLucide: Boolean(legacySvg),
        width: r ? Math.round(r.width) : null,
        height: r ? Math.round(r.height) : null,
        radius: cs?.borderRadius ?? null,
        className: icon?.className ?? null,
        hasImg: Boolean(icon?.querySelector("img")),
        imgSrc: icon?.querySelector("img")?.getAttribute("src") ?? null,
        svgClass: icon?.querySelector("svg")?.getAttribute("class") ?? null,
      };
    });
    return {
      collapsible: sidebar?.getAttribute("data-collapsible") ?? null,
      sidebarWidth: sidebar ? Math.round(sidebar.getBoundingClientRect().width) : null,
      appIconCount: document.querySelectorAll('[data-slot="sidebar"] [data-slot="app-icon"]').length,
      items,
    };
  });
}

/** 采样 /pay（line variant）：列表/外层滚动容器几何 + 激活下划线（after:bottom-[-5px]）静止可见 + 390 可横向滚动。 */
async function samplePayLine(page) {
  await page.getByRole("heading", { name: "交易", level: 1 }).waitFor({ timeout: 15_000 }).catch(() => undefined);
  await page.getByRole("tablist", { name: "交易模块视图" }).waitFor({ timeout: 15_000 });
  await page.waitForTimeout(300);
  return page.evaluate(() => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const list = document.querySelector('[data-slot="tabs-list"]');
    if (!list) return { missing: true };
    const scroll = list.closest('[data-slot="page-tabs-scroll"]') ?? list.parentElement ?? list;
    const triggers = Array.from(list.querySelectorAll('[data-slot="tabs-trigger"]'));
    const active =
      triggers.find((t) => t.hasAttribute("data-active")) ??
      triggers.find((t) => t.getAttribute("aria-selected") === "true") ??
      null;
    const rect = (el) => {
      const r = el.getBoundingClientRect();
      return { top: Math.round(r.top), bottom: Math.round(r.bottom), width: Math.round(r.width), height: Math.round(r.height) };
    };
    const listRect = rect(list);
    const scrollRect = rect(scroll);
    const listCs = getComputedStyle(list);
    const scrollCs = getComputedStyle(scroll);
    let underline = null;
    if (active) {
      const ar = active.getBoundingClientRect();
      const after = getComputedStyle(active, "::after");
      const afterH = Number.parseFloat(after.height) || 0;
      const afterBottom = Number.parseFloat(after.bottom) || 0;
      /* bottom: -5px → 下划线底边在触发器底边下方 5px；顶边 = 触发器底边 + 5 - 2。 */
      const top = ar.bottom + Math.abs(afterBottom) - afterH;
      const bottom = ar.bottom + Math.abs(afterBottom);
      underline = {
        activeBottom: Math.round(ar.bottom),
        top: Math.round(top),
        bottom: Math.round(bottom),
        opacity: after.opacity,
        content: after.content,
        cssBottom: after.bottom,
        cssHeight: after.height,
        /* 静止可见：下划线在滚动容器可视范围内（外层 pb-2 容纳），且列表自身不裁（overflow visible）。 */
        withinScrollBox: top >= scrollRect.top && bottom <= scrollRect.bottom,
        withinListBox: top >= listRect.top && bottom <= listRect.bottom,
        listClips: listCs.overflowX !== "visible" || listCs.overflowY !== "visible",
      };
    }
    return {
      pageTitle: normalize(document.querySelector("h1")?.textContent),
      tabCount: triggers.length,
      activeLabel: normalize(active?.textContent),
      list: {
        className: list.className,
        rect: listRect,
        clientHeight: list.clientHeight,
        scrollHeight: list.scrollHeight,
        overflowX: listCs.overflowX,
        overflowY: listCs.overflowY,
        scrollTop: list.scrollTop,
      },
      scroll: {
        slot: scroll.getAttribute("data-slot"),
        className: scroll.className,
        rect: scrollRect,
        clientHeight: scroll.clientHeight,
        scrollHeight: scroll.scrollHeight,
        scrollWidth: scroll.scrollWidth,
        clientWidth: scroll.clientWidth,
        overflowX: scrollCs.overflowX,
        overflowY: scrollCs.overflowY,
        paddingBottom: scrollCs.paddingBottom,
        scrollTop: scroll.scrollTop,
        horizontallyScrollable: scroll.scrollWidth > scroll.clientWidth + 1,
        verticalScrollNeeded: scroll.scrollHeight > scroll.clientHeight + 1,
      },
      underline,
      docScrollWidth: document.documentElement.scrollWidth,
      windowWidth: window.innerWidth,
      overflowOk: document.documentElement.scrollWidth <= window.innerWidth + 1,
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

async function openMockedPage(browser, viewport, theme) {
  const context = await browser.newContext({
    viewport: { width: viewport.width, height: viewport.height },
    colorScheme: theme,
    locale: "zh-CN",
    deviceScaleFactor: 1,
  });
  await context.addInitScript((themeValue) => {
    window.localStorage.setItem("theme", themeValue);
  }, theme);
  await context.route("**/api/**", mockHandler());
  /* center.fde2e.com 图标走仓内超椭圆资产（确定性，不触外网）。 */
  const iconPng = await readFile(path.join(worktreeRoot, "apps/web/public/account-icon/icon-64.png"));
  await context.route("https://center.fde2e.com/icons/**", (route) =>
    route.fulfill({ status: 200, contentType: "image/png", body: iconPng }),
  );
  const page = await context.newPage();
  const pageErrors = [];
  page.on("pageerror", (error) => pageErrors.push(String(error)));
  return { context, page, pageErrors };
}

await mkdir(outDir, { recursive: true });
const browser = await launchBrowser();
const entries = [];
const failures = [];

try {
  for (const viewport of VIEWPORTS) {
    for (const theme of THEMES) {
      /* —— 页面 A：/apps（分类 Tabs + 卡片图标）+ 侧栏（收起 1440 / 移动抽屉 390） —— */
      {
        const { context, page, pageErrors } = await openMockedPage(browser, viewport, theme);
        try {
          await page.goto(`${baseUrl}/apps`, { waitUntil: "domcontentloaded" });
          await page.getByRole("heading", { name: "应用目录", level: 1 }).waitFor({ timeout: 15_000 }).catch(() => undefined);
          await page.getByText("TokenAPI").first().waitFor({ timeout: 15_000 });
          const sampled = await sampleCatalog(page);
          const catalogFile = `${shotSet}/apps-catalog__${viewport.label}__${theme}.png`;
          await page.screenshot({ path: path.join(outDir, path.basename(catalogFile)), fullPage: false });

          if (viewport.label === "1440") {
            /* 桌面侧栏：真正切到收起态（icon-only），避免与 /apps 展开态截图重复。 */
            await page.keyboard.press("Control+b");
            await page.waitForTimeout(400);
            const collapsedSampled = await sampleSidebar(page);
            const collapsedFile = `${shotSet}/apps-sidebar-collapsed__${viewport.label}__${theme}.png`;
            await page.screenshot({ path: path.join(outDir, path.basename(collapsedFile)), fullPage: false });
            entries.push({
              set: shotSet,
              state: "sidebar-collapsed",
              path: "/apps",
              viewport: viewport.label,
              theme,
              file: collapsedFile,
              pageErrors: [...pageErrors],
              ...collapsedSampled,
              note: "侧栏收起态（icon-only）：应用组条目标准应用图标（AppIcon）",
            });
          }

          let mobileSidebar = null;
          if (viewport.label === "390") {
            await page.evaluate(() => {
              window.dispatchEvent(new KeyboardEvent("keydown", { key: "b", ctrlKey: true, bubbles: true }));
            });
            await page.waitForTimeout(300);
            mobileSidebar = await sampleSidebar(page);
            const mobileFile = `${shotSet}/apps-sidebar-mobile__${viewport.label}__${theme}.png`;
            await page.screenshot({ path: path.join(outDir, path.basename(mobileFile)), fullPage: false });
            entries.push({
              set: shotSet,
              state: "sidebar-mobile",
              path: "/apps",
              viewport: viewport.label,
              theme,
              file: mobileFile,
              pageErrors: [...pageErrors],
              ...mobileSidebar,
              note: "侧栏移动抽屉：应用组条目标准应用图标（AppIcon）",
            });
          }

          /* before 基线如实记录缺陷（圆角字形 tile / 页签溢出底槽 / 43px 触控），不作为脚本失败。 */
          if (shotSet === "after") {
            if (!sampled.overflowOk) {
              failures.push(`${viewport.label}/${theme} /apps 横向溢出 ${sampled.docScrollWidth}>${sampled.windowWidth}`);
            }
            if (sampled.tabs && sampled.tabs.triggerOverflowCount > 0) {
              failures.push(`${viewport.label}/${theme} 分类页签溢出底槽 count=${sampled.tabs.triggerOverflowCount}`);
            }
          }
          if (sampled.cardCount !== APPS.length) {
            failures.push(`${viewport.label}/${theme} 卡片数 ${sampled.cardCount} !== ${APPS.length}`);
          }
          if (pageErrors.length > 0) failures.push(`${viewport.label}/${theme} pageerror: ${pageErrors[0]}`);

          entries.push({
            set: shotSet,
            state: "apps-catalog",
            path: "/apps",
            viewport: viewport.label,
            theme,
            file: catalogFile,
            pageErrors: [...pageErrors],
            ...sampled,
            sidebar: viewport.label === "390" ? mobileSidebar : undefined,
            note: "/apps 应用目录：12 张应用卡 + 分类页签（PageTabs 前后对比）",
          });
          console.log(
            `[shot] ${catalogFile} tabs list=${sampled.tabs?.listRect.height} trig=${sampled.tabs?.triggerRects[0]?.height} overflow=${sampled.overflowOk} icons=${sampled.icons.length}`,
          );
        } catch (error) {
          failures.push(`${viewport.label}/${theme} /apps 截图失败: ${error instanceof Error ? error.message : error}`);
          console.error(`[fail] ${viewport.label}/${theme} /apps`, error);
        } finally {
          await context.close();
        }
      }

      /* —— 页面 B：/pay（line variant 激活下划线静止可见 + 单行横向滚动） —— */
      {
        const { context, page, pageErrors } = await openMockedPage(browser, viewport, theme);
        try {
          await page.goto(`${baseUrl}/pay`, { waitUntil: "domcontentloaded" });
          await page.getByRole("heading", { name: "交易", level: 1 }).waitFor({ timeout: 15_000 }).catch(() => undefined);
          await page.getByRole("tablist", { name: "交易模块视图" }).waitFor({ timeout: 15_000 });
          const paySampled = await samplePayLine(page);
          const payFile = `${shotSet}/pay-line__${viewport.label}__${theme}.png`;
          await page.screenshot({ path: path.join(outDir, path.basename(payFile)), fullPage: false });

          if (shotSet === "after" && !paySampled.missing) {
            if (!paySampled.overflowOk) failures.push(`${viewport.label}/${theme} /pay 横向溢出`);
            if (!paySampled.underline?.withinScrollBox) {
              failures.push(`${viewport.label}/${theme} /pay line 下划线静止被裁`);
            }
            if (paySampled.scroll.verticalScrollNeeded) {
              failures.push(`${viewport.label}/${theme} /pay 外层滚动容器出现纵向滚动`);
            }
            if (viewport.label === "390" && !paySampled.scroll.horizontallyScrollable) {
              failures.push(`${viewport.label}/${theme} /pay 390 不可横向滚动`);
            }
          }
          if (pageErrors.length > 0) failures.push(`${viewport.label}/${theme} /pay pageerror: ${pageErrors[0]}`);

          entries.push({
            set: shotSet,
            state: "pay-line",
            path: "/pay",
            viewport: viewport.label,
            theme,
            file: payFile,
            pageErrors: [...pageErrors],
            ...paySampled,
            note: "/pay 交易模块子导航（line variant）：激活下划线静止可见 + 页签单行横向滚动",
          });
          console.log(
            `[shot] ${payFile} pay list=${paySampled.list?.rect.height} scroll=${paySampled.scroll?.rect.height} underlineVisible=${paySampled.underline?.withinScrollBox} horiz=${paySampled.scroll?.horizontallyScrollable}`,
          );
        } catch (error) {
          failures.push(`${viewport.label}/${theme} /pay 截图失败: ${error instanceof Error ? error.message : error}`);
          console.error(`[fail] ${viewport.label}/${theme} /pay`, error);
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
const servedRef = process.env.SHOT_REF ? process.env.SHOT_REF.slice(0, 8) : (shotSet === "before" ? baseShort : headShort);
for (const entry of entries) entry.gitHead = servedRef;
const sets = { ...previous.sets, [shotSet]: entries };
const setBinding = {
  ...previous.setBinding,
  [shotSet]: { head: servedRef, base: baseShort, cleanWorktree: worktreeClean, generatedAt: new Date().toISOString() },
};
const topHead = shotSet === "after" ? headShort : (previous.head ?? headShort);
const topBase = baseShort ?? previous.base ?? null;
const topClean = shotSet === "after" ? worktreeClean : (previous.cleanWorktree ?? worktreeClean);
await writeFile(
  manifestPath,
  JSON.stringify(
    {
      page: "/apps（管理端 · 应用目录 + 侧栏应用图标）",
      change: "feat-hive-ui-app-icon-tabs-standard",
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
