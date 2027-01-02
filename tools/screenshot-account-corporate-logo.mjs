// before/after 全量截图 + DOM 断言 harness（feat-account-corporate-logo · 复核修复轮）
// 用法: node tools/screenshot-account-corporate-logo.mjs <beforeBase> <afterBase> [head] [beforeCommit]
// beforeCommit 必须是 before 服务实际所跑的基线 commit（7~40 位 sha）；缺省写 unknown，绝不冒称当前 base/head。
import { mkdir, readFile, writeFile } from "node:fs/promises";
import path from "node:path";
import { createRequire } from "node:module";
import { execSync } from "node:child_process";

const require = createRequire(import.meta.url);
const { chromium } = require("/private/tmp/hive-audit-tools/node_modules/playwright-core");

const worktreeRoot = path.resolve(path.dirname(new URL(import.meta.url).pathname), "..");
const OUT = process.env.SHOT_OUT_DIR ?? ".agents/reports/hive/feat-account-corporate-logo";
const ICONS = process.env.SHOT_ICONS_DIR ?? "/private/tmp/hive-account-logo/icons";
const beforeBase = process.argv[2] ?? "http://127.0.0.1:13787";
const afterBase = process.argv[3] ?? "http://127.0.0.1:13788";
const HEAD = process.argv[4] && /^[0-9a-f]{7,40}$/.test(process.argv[4])
  ? process.argv[4]
  : execSync("git rev-parse HEAD", { cwd: worktreeRoot }).toString().trim();
/* before 截图捕获于独立的基线服务（通常为临时 worktree），不得用当前 base/head 冒充；
   由调用方显式传入实际捕获 commit，缺失则如实记 unknown。 */
const BEFORE_COMMIT_RAW = process.argv[5] ?? process.env.BEFORE_COMMIT ?? "";
const BEFORE_COMMIT = /^[0-9a-f]{7,40}$/.test(BEFORE_COMMIT_RAW) ? BEFORE_COMMIT_RAW : "unknown";
const BEFORE_COMMIT_SOURCE = BEFORE_COMMIT === "unknown" ? "unknown（未传 beforeCommit）" : "argv[5]/BEFORE_COMMIT";
const CHROME = "/Applications/Google Chrome.app/Contents/MacOS/Google Chrome";

const EXT_ME = {
  id: "acct-customer", username: "linxiao", displayName: "林晓", email: "linxiao@example.com",
  role: "user", realm: "external", actorKind: "human", banned: false, kind: "personal",
  parentAccountId: null, createdVia: "open", mustChangePassword: false,
  initialPasswordExpiresAt: null, createdAt: "2026-10-01T02:00:00.000Z",
  avatarUrl: null, avatarUpdatedAt: null, orgCount: 0, orgRequestCount: 0,
};
const EXT_ME_RESPONSE = {
  account: EXT_ME, mustChangePassword: false, capabilities: [],
  primaryEmail: "linxiao@example.com", emails: [], sessionAudience: "accounts",
};
const INT_ME = {
  id: "acct-admin", username: "hiveadmin", displayName: "Hive 管理员", email: "hiveadmin@users.hive.internal",
  role: "admin,internal", realm: "internal", actorKind: "human", banned: false, kind: "personal",
  parentAccountId: null, createdVia: "internal", mustChangePassword: false,
  initialPasswordExpiresAt: null, createdAt: "2026-10-01T02:00:00.000Z",
  avatarUrl: null, avatarUpdatedAt: null, orgCount: 0, orgRequestCount: 0,
};
const INT_ME_RESPONSE = {
  account: INT_ME, mustChangePassword: false, capabilities: [],
  primaryEmail: "hiveadmin@users.hive.internal", emails: [], sessionAudience: "hive",
};
const MY_APPS = {
  items: [
    { key: "chat", name: "FDE2E Chat", state: "public_on", entryUrl: "https://chat.fde2e.com" },
    { key: "tokenapi", name: "Token API", state: "public_on", entryUrl: "/apps/token-api" },
    { key: "dive", name: "Dive", state: "beta", entryUrl: "/apps/dive" },
  ],
};
const CONSENT = {
  requestId: "req-1", clientId: "chat-web", clientName: "FDE2E Chat",
  redirectUri: "https://chat.fde2e.com/?code=abc",
  scopes: [
    { scope: "openid", title: "确认你的身份", description: "返回账号的唯一标识" },
    { scope: "profile", title: "基础资料", description: "显示名与用户名" },
    { scope: "email", title: "邮箱地址", description: "查看你的主邮箱地址" },
  ],
  expiresAt: "2027-12-31T23:59:59.000Z", alreadyApproved: false,
};
const ADMIN_APPS = {
  items: [
    { key: "chat", name: "Chat", description: "团队对话与编程助手", category: "product", entryRoute: "/apps/chat", state: "public_on", visibleRealms: ["internal", "external"], defaultTemplateId: "tpl-1", allowedCapabilities: ["chat.basic"], betaSubjectCount: 2, authorizationCount: 5 },
    { key: "tokenapi", name: "TokenAPI", description: "模型调用接入服务", category: "product", entryRoute: "/apps/token-api", state: "public_on", visibleRealms: ["internal", "external"], defaultTemplateId: null, allowedCapabilities: ["tokenapi:read"], betaSubjectCount: 0, authorizationCount: 3 },
    { key: "dive", name: "Dive 远程配置", description: "远程配置设备注册与同步", category: "product", entryRoute: "/apps/dive", state: "internal_only", visibleRealms: ["internal", "external"], defaultTemplateId: null, allowedCapabilities: ["dive:read"], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "bugsink", name: "Bugsink", description: "错误追踪与事件归集", category: "integration", entryRoute: "/apps/bugsink", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["bugtracker:read"], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "skills", name: "Skills", description: "技能库管理", category: "integration", entryRoute: "/apps/skills", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["skills:read"], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "magpie", name: "Magpie 服务", description: "AI 服务绑定与转发", category: "integration", entryRoute: "/apps/magpie", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: [], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "models", name: "模型管理", description: "模型配置档管理", category: "integration", entryRoute: "/apps/models", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: [], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "contact", name: "联系线索", description: "官网联系表单与线索收件箱", category: "module", entryRoute: "/contact", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: [], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "tunnels", name: "隧道", description: "隧道自助接入", category: "access", entryRoute: "/tunnels", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["tunnels:read"], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "domains", name: "域名", description: "域名自助接入", category: "access", entryRoute: "/domains", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["domains:read"], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "webrtc", name: "WebRTC", description: "实时音视频自助接入", category: "access", entryRoute: "/webrtc", state: "internal_only", visibleRealms: ["internal"], defaultTemplateId: null, allowedCapabilities: ["webrtc:read"], betaSubjectCount: 0, authorizationCount: 0 },
    { key: "pay", name: "交易", description: "应用、渠道、订单、对账与通知交易模块", category: "module", entryRoute: "/pay", state: "public_on", visibleRealms: ["internal", "external"], defaultTemplateId: null, allowedCapabilities: ["pay:read"], betaSubjectCount: 0, authorizationCount: 0 },
  ],
};
const CENTER_APPS = {
  items: [
    { key: "account", name: "FDE2E 账号", summary: "统一登录中心与用户端", description: "账号站", category: "hub", kind: "app", publisherId: "fde2e", keywords: ["账号"], inCenter: false, inIconLibrary: false, iconOwnedByCi: false, latestVersion: "", availability: "", iconSha256: "", iconMasterSha256: "", iconSizes: [], hasLocal: true, localUpdatedBy: "admin", publishState: "unpublished", local: { key: "account", name: "FDE2E 账号", summary: "统一登录中心与用户端", description: "账号站", category: "hub", kind: "app", publisherId: "fde2e", keywords: ["账号"], updatedBy: "admin", updatedAt: "2026-12-31T00:00:00.000Z" } },
    { key: "chat", name: "FDE2E Chat", summary: "对话", description: "对话", category: "hub", kind: "app", publisherId: "fde2e", keywords: ["chat"], inCenter: true, inIconLibrary: true, iconOwnedByCi: true, latestVersion: "1.0.0", availability: "", iconSha256: "c".repeat(64), iconMasterSha256: "d".repeat(64), iconSizes: [16, 32, 64, 128, 256, 512, 1024], hasLocal: false, localUpdatedBy: "", publishState: "none" },
    { key: "tokenapi", name: "Token API", summary: "模型调用接入", description: "Token API", category: "hub", kind: "app", publisherId: "fde2e", keywords: ["tokenapi"], inCenter: true, inIconLibrary: true, iconOwnedByCi: false, latestVersion: "1.2.0", availability: "", iconSha256: "e".repeat(64), iconMasterSha256: "f".repeat(64), iconSizes: [16, 32, 64, 128, 256, 512, 1024], hasLocal: false, localUpdatedBy: "", publishState: "none" },
    { key: "dive", name: "Dive", summary: "远程配置", description: "Dive", category: "hub", kind: "app", publisherId: "fde2e", keywords: ["dive"], inCenter: true, inIconLibrary: true, iconOwnedByCi: true, latestVersion: "0.3.0", availability: "", iconSha256: "1".repeat(64), iconMasterSha256: "2".repeat(64), iconSizes: [16, 32, 64, 128, 256, 512, 1024], hasLocal: false, localUpdatedBy: "", publishState: "none" },
  ],
  degraded: [], centerOrigin: "https://center.fde2e.com", publishConfigured: true, revision: "rev-1", generatedAt: "2027-01-02T00:00:00.000Z",
};
const CENTER_ICONS = {
  items: [
    { key: "account", name: "FDE2E 账号", sha256: "", masterSha256: "", sizes: [16, 32, 64, 128, 256, 512, 1024], inCenter: false, iconOwnedByCi: false, hasLocal: true, localSha256: "a".repeat(64), localMasterSha256: "b".repeat(64), width: 1024, height: 1024, localUpdatedBy: "admin", publishState: "unpublished", previewUrl: "/api/admin/center/icons/account/preview" },
    { key: "chat", name: "Chat", sha256: "c".repeat(64), masterSha256: "d".repeat(64), sizes: [16, 32, 64, 128, 256, 512, 1024], inCenter: true, iconOwnedByCi: true, hasLocal: false, localSha256: "", localMasterSha256: "", width: 0, height: 0, localUpdatedBy: "", publishState: "none", previewUrl: "" },
    { key: "tokenapi", name: "Token API", sha256: "e".repeat(64), masterSha256: "f".repeat(64), sizes: [16, 32, 64, 128, 256, 512, 1024], inCenter: true, iconOwnedByCi: false, hasLocal: false, localSha256: "", localMasterSha256: "", width: 0, height: 0, localUpdatedBy: "", publishState: "none", previewUrl: "" },
    { key: "dive", name: "Dive", sha256: "1".repeat(64), masterSha256: "2".repeat(64), sizes: [16, 32, 64, 128, 256, 512, 1024], inCenter: true, iconOwnedByCi: true, hasLocal: false, localSha256: "", localMasterSha256: "", width: 0, height: 0, localUpdatedBy: "", publishState: "none", previewUrl: "" },
  ],
  degraded: [], centerOrigin: "https://center.fde2e.com", publishConfigured: true,
};

function json(route, body, status = 200) {
  return route.fulfill({ status, contentType: "application/json", body: JSON.stringify(body) });
}

async function installMock(context, { authed, me, meResponse, previewIcon }) {
  await context.route("**/api/**", async (route) => {
    const request = route.request();
    const url = new URL(request.url());
    const p = url.pathname;
    const method = request.method();
    if (p === "/api/auth/me") {
      if (!authed) return json(route, { code: "E_UNAUTHENTICATED", message: "未登录" }, 401);
      return json(route, meResponse);
    }
    if (p === "/api/auth/registration-policy") {
      return json(route, { mode: "open", usernamePattern: "^[a-z0-9][a-z0-9_-]{2,31}$", usernameMinLength: 3, usernameMaxLength: 32 });
    }
    if (p === "/api/auth/accounts") return json(route, { items: [] });
    if (p === "/api/me/apps") return json(route, MY_APPS);
    if (p === "/api/oauth/consent/req-1" && method === "GET") return json(route, CONSENT);
    if (p === "/api/oauth/consents") return json(route, { items: [] });
    if (p === "/api/notifications" || p === "/api/notifications/unread") return json(route, { items: [], unread: 0 });
    if (p === "/api/agent-quick-access") return json(route, { items: [] });
    if (p === "/api/admin/apps") return json(route, ADMIN_APPS);
    if (p === "/api/admin/center/apps") return json(route, CENTER_APPS);
    if (p === "/api/admin/center/icons") return json(route, CENTER_ICONS);
    if (p === "/api/admin/center/icons/account/preview" && previewIcon) {
      return route.fulfill({ status: 200, contentType: "image/png", body: await readFile(previewIcon) });
    }
    if (p === "/api/admin/accounts") return json(route, { total: 0, page: 1, pageSize: 100, items: [] });
    if (p === "/api/admin/customers") return json(route, { total: 0, page: 1, pageSize: 100, items: [] });
    if (p === "/api/admin/orgs") return json(route, { total: 0, page: 1, pageSize: 100, items: [] });
    if (p.startsWith("/api/admin/apps/") && method === "GET") return json(route, { items: [] });
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${p}` }, 404);
  });
  await context.route("**://center.fde2e.com/icons/**", async (route) => {
    const url = new URL(route.request().url());
    const m = url.pathname.match(/^\/icons\/(chat|dive|skills|center|account|tokenapi)\/(\d+)\.png$/);
    if (!m) return route.fulfill({ status: 404, body: "not found" });
    const bytes = await readFile(path.join(ICONS, `${m[1]}-${m[2]}.png`));
    return route.fulfill({ status: 200, contentType: "image/png", body: bytes });
  });
}

const STATES = [
  { name: "accounts-home", entry: "accounts", path: "/", authed: true, me: "ext", ready: "h1, h2, .font-medium:has-text('FDE2E 账号')" },
  { name: "accounts-home-sidebar-collapsed", entry: "accounts", path: "/", authed: true, me: "ext", ready: ".font-medium:has-text('FDE2E 账号')", collapsed: true, onlyViewport: "1280" },
  { name: "login", entry: "accounts", path: "/login", authed: false, ready: "text=登录 FDE2E" },
  { name: "register", entry: "accounts", path: "/register", authed: false, ready: "text=创建账号" },
  { name: "forgot-password", entry: "accounts", path: "/forgot-password", authed: false, ready: "text=找回密码" },
  { name: "change-password", entry: "accounts", path: "/change-password", authed: true, me: "ext", ready: "text=修改密码" },
  { name: "authorize", entry: "accounts", path: "/authorize?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F", authed: true, me: "ext", ready: "text=授权 Hive 使用你的 FDE2E 账号" },
  { name: "cli-authorize", entry: "accounts", path: "/cli/authorize?port=53990&state=st-1&challenge=AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA&method=S256", authed: true, me: "ext", ready: "text=授权命令行登录" },
  { name: "oauth-consent", entry: "accounts", path: "/oauth/authorize/consent?request=req-1", authed: true, me: "ext", ready: "h1:has-text('FDE2E Chat')" },
  { name: "my-apps", entry: "accounts", path: "/apps", authed: true, me: "ext", ready: "text=Token API" },
  { name: "hive-apps-center-apps", entry: "hive", path: "/apps/center", authed: true, me: "int", ready: "text=FDE2E 账号", previewIcon: path.join(ICONS, "account-preview.png") },
  { name: "hive-apps-center-icons", entry: "hive", path: "/apps/center", authed: true, me: "int", ready: "text=FDE2E 账号", previewIcon: path.join(ICONS, "account-preview.png"), clickTab: "图标库" },
  { name: "hive-apps-catalog", entry: "hive", path: "/apps", authed: true, me: "int", ready: "h1:has-text('应用目录')" },
];
const VIEWPORTS = [ { label: "1280", width: 1280, height: 900 }, { label: "390", width: 390, height: 844 } ];
const THEMES = ["light", "dark"];

const MEASURE = () => {
  const info = (el) => {
    if (!el) return null;
    const cs = getComputedStyle(el);
    return {
      tag: el.tagName.toLowerCase(),
      src: el.getAttribute("src"),
      classList: el.getAttribute("class"),
      borderRadius: cs.borderRadius,
      objectFit: cs.objectFit,
      overflow: cs.overflow,
      width: cs.width,
      height: cs.height,
      naturalWidth: el.naturalWidth,
      naturalHeight: el.naturalHeight,
      complete: el.complete,
    };
  };
  const chainOverflow = (el, stop) => {
    const out = [];
    for (let node = el?.parentElement ?? null; node && node !== stop; node = node.parentElement) {
      out.push({ tag: node.tagName.toLowerCase(), cls: (node.getAttribute("class") ?? "").slice(0, 120), overflow: getComputedStyle(node).overflow, overflowHidden: (node.getAttribute("class") ?? "").includes("overflow-hidden") });
    }
    return out;
  };
  const brandImgs = [...document.querySelectorAll('img[data-slot="account-brand-mark"]')];
  const brandDirect = brandImgs.map((img) => {
    const stop = img.closest('[data-slot="sidebar-menu-button"]') ?? img.closest("header") ?? img.closest("a") ?? document.body;
    return {
      inSidebar: !!img.closest('[data-slot="sidebar-menu-button"]'),
      directClass: stop.getAttribute("class"),
      directOverflow: getComputedStyle(stop).overflow,
      directRadius: getComputedStyle(stop).borderRadius,
      chain: chainOverflow(img, stop),
      rect: (() => { const r = img.getBoundingClientRect(); return [r.x, r.y, r.width, r.height].map((n) => Math.round(n)); })(),
    };
  });
  const appTiles = [...document.querySelectorAll('[data-slot="app-icon"]')];
  const appImgs = [...document.querySelectorAll('[data-slot="app-icon"] img')];
  return {
    theme: document.documentElement.className,
    brandImgs: brandImgs.map(info),
    brandDirect,
    brandFallbacks: document.querySelectorAll('[data-slot="brand-mark"]').length,
    appTiles: appTiles.map(info),
    appTileOverlay: appTiles.map((t) => {
      const img = t.querySelector("img");
      return {
        classList: t.getAttribute("class"),
        dataImage: t.getAttribute("data-image"),
        borderRadius: getComputedStyle(t).borderRadius,
        overflow: getComputedStyle(t).overflow,
        chain: img ? chainOverflow(img, t) : [],
      };
    }),
    appImgs: appImgs.map((img) => {
      const tile = img.closest('[data-slot="app-icon"]');
      return { ...info(img), chain: chainOverflow(img, tile) };
    }),
    sidebarCollapsible: document.querySelector('[data-slot="sidebar"]')?.getAttribute("data-collapsible") ?? null,
    /* 非 AppIcon/品牌位的自绘图标图（管理端应用中心两处 tile）：直接壳层 span 无裁剪。 */
    customImgs: [...document.querySelectorAll('img[aria-hidden="true"]')].filter((img) => !img.closest('[data-slot="app-icon"]') && !img.matches('[data-slot="account-brand-mark"]')).map((img) => {
      const host = img.parentElement;
      return {
        src: img.getAttribute("src"),
        classList: img.getAttribute("class"),
        borderRadius: getComputedStyle(img).borderRadius,
        objectFit: getComputedStyle(img).objectFit,
        naturalWidth: img.naturalWidth,
        hostClass: host?.getAttribute("class") ?? "",
        hostOverflow: host ? getComputedStyle(host).overflow : null,
        hostRadius: host ? getComputedStyle(host).borderRadius : null,
        imgChainHidden: (() => { let n = 0; for (let el = img.parentElement; el && el !== host?.parentElement; el = el.parentElement) if ((el.getAttribute("class") ?? "").includes("overflow-hidden")) n += 1; return n; })(),
      };
    }),
  };
};

const ME_BY_KEY = { ext: { me: EXT_ME, meResponse: EXT_ME_RESPONSE }, int: { me: INT_ME, meResponse: INT_ME_RESPONSE } };
await mkdir(path.join(OUT, "before"), { recursive: true });
await mkdir(path.join(OUT, "after"), { recursive: true });
const browser = await chromium.launch({ executablePath: CHROME, headless: true });
import { existsSync } from "node:fs";
const onlyCells = (process.env.ONLY_CELLS ?? "").split(",").filter(Boolean);
const prevReport = onlyCells.length > 0 && existsSync(path.join(OUT, "report.json"))
  ? JSON.parse(await readFile(path.join(OUT, "report.json"), "utf-8"))
  : null;
const report = prevReport
  ? { ...prevReport, head: HEAD, generatedAt: new Date().toISOString(), before: { ...prevReport.before }, after: { ...prevReport.after } }
  : { head: HEAD, generatedAt: new Date().toISOString(), before: {}, after: {} };
/* before 实际捕获 commit 绑定进 report.json 与 before-commit.txt（证据目录内可独立核对）。 */
if (onlyCells.length === 0 || !prevReport?.beforeCommit || report.beforeCommit === "unknown") {
  report.beforeCommit = BEFORE_COMMIT;
  report.beforeCommitSource = BEFORE_COMMIT_SOURCE;
}
await writeFile(path.join(OUT, "before-commit.txt"), `${report.beforeCommit}\n`);
const failures = [];

for (const [set, base] of [["before", beforeBase], ["after", afterBase]]) {
  for (const theme of THEMES) {
    for (const vp of VIEWPORTS) {
      for (const state of STATES) {
        if (state.onlyViewport && state.onlyViewport !== vp.label) continue;
        if (onlyCells.length > 0 && !onlyCells.includes(`${state.name}__${vp.label}__${theme}`)) continue;
        const context = await browser.newContext({ viewport: { width: vp.width, height: vp.height }, colorScheme: theme, locale: "zh-CN", deviceScaleFactor: 2 });
        await context.addInitScript(({ themeValue, entry, collapsed }) => {
          window.localStorage.setItem("theme", themeValue);
          window.localStorage.setItem("__entry", entry);
          if (collapsed) window.localStorage.setItem("sidebar_state", "false");
        }, { themeValue: theme, entry: state.entry, collapsed: state.collapsed === true });
        const mePick = state.me ? ME_BY_KEY[state.me] : null;
        const previewIcon = state.previewIcon
          ? (set === "before" ? path.join(ICONS, "account-64-live.png") : path.join(ICONS, "account-preview.png"))
          : undefined;
        await installMock(context, { authed: state.authed === true, me: mePick?.me, meResponse: mePick?.meResponse, previewIcon });
        // 入口由 VITE_ENTRY 决定（服务进程 env）；accounts 入口页用 accounts 服务，hive 页用 hive 服务
        const baseUrl = state.entry === "accounts" ? (set === "before" ? process.env.BEFORE_ACC : process.env.AFTER_ACC) : (set === "before" ? process.env.BEFORE_HIVE : process.env.AFTER_HIVE);
        if (!baseUrl) { failures.push(`missing base url for ${set}/${state.entry}`); await context.close(); continue; }
        const page = await context.newPage();
        const pageErrors = [];
        page.on("pageerror", (error) => pageErrors.push(String(error)));
        const failedImages = [];
        page.on("requestfailed", (req) => { if (req.url().includes("/account-icon/")) failedImages.push(req.url()); });
        try {
          await page.goto(`${baseUrl}${state.path}`, { waitUntil: "domcontentloaded" });
          await page.waitForSelector(state.ready, { timeout: 15000 });
          if (state.clickTab) {
            await page.getByRole("tab", { name: state.clickTab }).click();
            await page.waitForTimeout(600);
          }
          if (state.collapsed) {
            await page.keyboard.press("Control+b");
            await page.waitForSelector('[data-slot="sidebar"][data-collapsible="icon"]', { timeout: 5000 });
            await page.waitForTimeout(500);
          }
          await page.waitForTimeout(400);
          await page.waitForFunction(() => {
            const imgs = [...document.querySelectorAll('img[data-slot="account-brand-mark"], [data-slot="app-icon"] img')];
            return imgs.length > 0 && imgs.every((img) => img.complete && img.naturalWidth > 0);
          }, { timeout: 10000 }).catch(() => undefined);
          const measured = await page.evaluate(MEASURE);
          const key = `${state.name}__${vp.label}__${theme}`;
          const file = path.join(OUT, set, `${key}.png`);
          await page.screenshot({ path: file, fullPage: false });
          report[set][key] = { file, viewport: vp, theme, state: state.name, pageErrors, failedImages, ...measured };
          if (pageErrors.length) failures.push(`${set}/${key} pageerror: ${pageErrors[0]}`);
          if (failedImages.length) failures.push(`${set}/${key} failed image: ${failedImages[0]}`);
        } catch (error) {
          failures.push(`${set}/${state.name}/${vp.label}/${theme} ERROR: ${error.message}`);
        } finally {
          await context.close();
        }
      }
    }
  }
}
await browser.close();
await writeFile(path.join(OUT, "report.json"), `${JSON.stringify(report, null, 2)}\n`);
console.log(`done. failures=${failures.length}`);
for (const f of failures) console.log("FAIL", f);
process.exit(failures.length ? 1 : 0);
