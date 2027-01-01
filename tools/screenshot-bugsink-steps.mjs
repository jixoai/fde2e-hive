/**
 * /apps/bugsink/setup 错误监控接入向导 · Steps 迁移截图矩阵（change feat-hive-bugsink-setup-steps）
 *
 * 用法（两棵 worktree 各自起 `pnpm --filter @fde2e-hive/web dev -- --port <port>`）：
 *   SHOT_SET=before SCREENSHOT_BASE_URL=http://localhost:15497 node tools/screenshot-bugsink-steps.mjs  # origin/main（3 张手写编号圆圈卡片平铺）
 *   SHOT_SET=after  SCREENSHOT_BASE_URL=http://localhost:15496 node tools/screenshot-bugsink-steps.mjs  # 本分支（Steps 三步）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-bugsink-steps/{before,after}/`（SHOT_OUT_DIR 覆盖），
 * 并合并写 `manifest.json`。
 * 所有 API 走 mock（确定性数据），不触真实后端/生产。
 *
 * 状态矩阵（before/after 成对，同一 fixture / 视口 / 主题）：
 *   project / dsn / sdk-browser / sdk-go / empty（无项目）/ projects-error / setup-error / no-manage
 *   × 1440 dark、1440 light、390 dark、390 light。
 * before 为单页三卡平铺，`project` / `dsn` / `sdk-browser` 是同一屏；`sdk-go` 额外点 Go 语言 tab。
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-bugsink-steps");
const outDir = path.join(outRoot, shotSet);
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15496";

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

// —— 固定 fixtures（确定性；与页面数据形状一致；不触真实后端）——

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
};

const ALL_CAPABILITIES = [
  "bugtracker:read",
  "bugtracker:triage",
  "bugtracker:manage",
  "skills:read",
  "domains:read",
  "tunnels:read",
  "chat.basic",
];
const READ_ONLY_CAPABILITIES = ["bugtracker:read", "bugtracker:triage"];

const PROJECTS = [
  {
    id: 7,
    slug: "omni-web",
    name: "Omni Web",
    visibility: "private",
    digestedEventCount: 1234,
    storedEventCount: 1200,
  },
  {
    id: 9,
    slug: "hive-api",
    name: "Hive API",
    visibility: "private",
    digestedEventCount: 88,
    storedEventCount: 88,
  },
];

const SETUP_7 = { slug: "omni-web", dsn: "https://key@errors.example.com/7" };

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
        capabilities: (state.noManage ? READ_ONLY_CAPABILITIES : ALL_CAPABILITIES).map(
          (capability) => ({ capability, source: "manual", expiresAt: null }),
        ),
        primaryEmail: ME.email,
        emails: [],
        sessionAudience: "hive",
        tokenLogin: false,
      });
    }
    if (pathname === "/api/notifications" || pathname === "/api/notifications/unread") {
      return json(route, { items: [], unread: 0 });
    }
    if (pathname === "/api/apps/bugsink/projects" && method === "GET") {
      if (state.projectsError) {
        return json(
          route,
          { code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" },
          503,
        );
      }
      return json(route, { items: state.emptyProjects ? [] : PROJECTS });
    }
    if (pathname === "/api/apps/bugsink/setup/7" && method === "GET") {
      state.setupRequests += 1;
      if (state.setupError) {
        return json(
          route,
          { code: "E_APP_UNAVAILABLE", message: "应用暂时不可用，请稍后重试" },
          503,
        );
      }
      return json(route, SETUP_7);
    }
    if (pathname === "/api/apps/bugsink/setup/9" && method === "GET") {
      state.setupRequests += 1;
      return json(route, { slug: "hive-api", dsn: "https://key@errors.example.com/9" });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

// —— 状态定义（before/after 共用同一 fixture + 同一交互路径）——

const states = [
  {
    name: "project",
    mock: {},
    note: "步骤 1 选择项目（Select + slug + 页脚「下一步」）",
  },
  {
    name: "dsn",
    mock: {},
    note: "步骤 2 复制 DSN（DSN 等宽块 + 复制 DSN + slug 说明；页脚上一步/下一步）",
  },
  {
    name: "sdk-browser",
    mock: {},
    note: "步骤 3 写进 SDK 初始化配置（默认浏览器片段 + 复制初始化片段 + 如何确认接入成功 + 去问题列表看看）",
  },
  {
    name: "sdk-go",
    mock: {},
    note: "步骤 3 切换到 Go 语言片段（四语言 Tabs 切换）",
  },
  {
    name: "empty",
    mock: { emptyProjects: true },
    note: "无项目空态（「还没有可接入的项目」+ 刷新项目/查看项目列表；下一步禁用）",
  },
  {
    name: "projects-error",
    mock: { projectsError: true },
    note: "项目列表加载失败（可重试 ErrorBlock，不吐上游原文；下一步禁用）",
  },
  {
    name: "setup-error",
    mock: { setupError: true },
    note: "DSN 读取失败（步骤 2 ErrorBlock + 重试；下一步禁用）",
  },
  {
    name: "no-manage",
    mock: { noManage: true },
    note: "无 bugtracker:manage 权限态（「接入信息仅管理员可见」+ 返回项目列表；不请求 setup 接口）",
  },
];

const matrix = [
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "dark" },
  { viewport: { label: "1440", width: 1440, height: 1000 }, theme: "light" },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "dark" },
  { viewport: { label: "390", width: 390, height: 844 }, theme: "light" },
];

const NORMAL_STATES = new Set(["project", "dsn", "sdk-browser", "sdk-go"]);

async function waitReady(page, stateName) {
  /* 权限门 fallback 不渲染 PageHeader → 顶栏标题回落到路由默认（错误监控）；其余状态为「接入向导」。 */
  if (stateName === "no-manage") {
    await page.locator("h1#page-title").waitFor({ timeout: 15_000 });
    return;
  }
  await page.getByRole("heading", { name: "接入向导", level: 1 }).waitFor({ timeout: 15_000 });
}

async function driveAfter(page, stateName) {
  await page.goto(`${baseUrl}/apps/bugsink/setup?project=7`, { waitUntil: "domcontentloaded" });
  await waitReady(page, stateName);

  if (stateName === "no-manage") {
    await page.getByText("接入信息仅管理员可见").waitFor({ timeout: 15_000 });
    return;
  }
  if (stateName === "empty") {
    await page.getByText("还没有可接入的项目").waitFor({ timeout: 15_000 });
    return;
  }
  if (stateName === "projects-error") {
    await page.getByText("项目列表暂时无法加载").waitFor({ timeout: 15_000 });
    return;
  }
  await page.getByRole("combobox", { name: "选择要接入的项目" }).waitFor({ timeout: 15_000 });
  if (stateName === "project") return;

  await page.getByRole("button", { name: "下一步", exact: true }).click();
  if (stateName === "setup-error") {
    await page.getByText("DSN 暂时读不到").waitFor({ timeout: 15_000 });
    return;
  }
  await page.getByText(SETUP_7.dsn).first().waitFor({ timeout: 15_000 });
  if (stateName === "dsn") return;

  await page.getByRole("button", { name: "下一步", exact: true }).click();
  await page.getByRole("tablist", { name: "SDK 语言" }).waitFor({ timeout: 15_000 });
  await page.getByText(/@sentry\/browser/).waitFor({ timeout: 15_000 });
  if (stateName === "sdk-browser") return;

  await page.getByRole("tab", { name: "Go" }).click();
  await page.getByText(/getsentry\/sentry-go/).waitFor({ timeout: 15_000 });
}

async function driveBefore(page, stateName) {
  await page.goto(`${baseUrl}/apps/bugsink/setup?project=7`, { waitUntil: "domcontentloaded" });
  await waitReady(page, stateName);

  if (stateName === "no-manage") {
    await page.getByText("接入信息仅管理员可见").waitFor({ timeout: 15_000 });
    return;
  }
  if (stateName === "empty") {
    await page.getByText("还没有可接入的项目").waitFor({ timeout: 15_000 });
    return;
  }
  if (stateName === "projects-error") {
    await page.getByText("项目列表暂时无法加载").waitFor({ timeout: 15_000 });
    return;
  }
  if (stateName === "setup-error") {
    await page.getByText("DSN 暂时读不到").waitFor({ timeout: 15_000 });
    return;
  }
  await page.getByRole("combobox", { name: "选择要接入的项目" }).waitFor({ timeout: 15_000 });
  /* before 平铺三卡：DSN 同时出现在 DSN 卡 code 与浏览器片段 pre 里。 */
  await page.getByText(SETUP_7.dsn).first().waitFor({ timeout: 15_000 });
  if (stateName === "sdk-go") {
    await page.getByRole("tab", { name: "Go" }).click();
    await page.getByText(/getsentry\/sentry-go/).waitFor({ timeout: 15_000 });
  }
}

/** 采样页面内的真实几何/语义，manifest 驱动报告断言（不手写结论）。 */
async function samplePage(page) {
  return page.evaluate(() => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const app = document.querySelector('[data-app="bugsink"]') ?? document.body;
    const stepsRoot = app.querySelector('[data-slot="steps"]');
    const steps = Array.from(app.querySelectorAll('[data-slot="step"]'));
    const directText = (element) =>
      Array.from(element?.childNodes ?? [])
        .filter((node) => node.nodeType === Node.TEXT_NODE)
        .map((node) => node.textContent ?? "")
        .join("")
        .trim();
    const stepTitleOf = (step) => {
      const titleEl = step.querySelector("span.truncate.text-sm");
      return directText(titleEl) || normalize(titleEl?.textContent);
    };
    const currentStep = steps.find((step) => step.getAttribute("aria-current") === "step");
    const currentStepTitle = currentStep ? stepTitleOf(currentStep) : null;
    const currentStepId = currentStep?.getAttribute("data-step") ?? null;
    const content = app.querySelector('[data-slot="steps-content"]');
    const contentLabelledBy = content?.getAttribute("aria-labelledby") ?? "";
    const contentLabelEl = contentLabelledBy ? document.getElementById(contentLabelledBy) : null;
    const regionName = contentLabelEl ? directText(contentLabelEl) : null;
    const visible = (el) => {
      const rect = el.getBoundingClientRect();
      return rect.width > 1 && rect.height > 1 && window.getComputedStyle(el).visibility !== "hidden";
    };
    const round = (value) => Math.round(value * 10) / 10;
    const footerButtons = Array.from(
      app.querySelectorAll('[data-slot="steps-footer"] [data-slot="button"]'),
    ).filter(visible);
    const stepTargets = Array.from(
      app.querySelectorAll(
        '[data-slot="step"] > [data-slot="button"], [data-slot="step"] > [data-slot="step-label"]',
      ),
    ).filter(visible);
    const labelOf = (el) => normalize(el.innerText || el.textContent || el.getAttribute("aria-label"));
    const disabledOf = (el) =>
      el.disabled === true ||
      el.getAttribute("aria-disabled") === "true" ||
      el.hasAttribute("data-disabled");
    const text = normalize(app.innerText);
    const h1s = Array.from(document.querySelectorAll("h1"));
    const tabList = app.querySelector('[role="tablist"][aria-label="SDK 语言"]');
    const activeTab = tabList
      ? normalize(tabList.querySelector('[aria-selected="true"]')?.textContent)
      : null;
    const footerNext = footerButtons.find((button) => labelOf(button) === "下一步");
    const problemLink = footerButtons.find((button) => labelOf(button).includes("去问题列表看看"));
    const handwrittenNumberCircles = Array.from(app.querySelectorAll(".rounded-full")).filter((el) =>
      /^[123]$/.test((el.textContent ?? "").trim()),
    ).length;
    const selectTrigger = app.querySelector('[role="combobox"][aria-label="选择要接入的项目"]');
    const minOf = (values) =>
      values.length === 0 ? null : Math.min(...values.map((value) => round(value)));
    const footerHeights = footerButtons.map((button) => round(button.getBoundingClientRect().height));
    const stepTargetHeights = stepTargets.map((target) => round(target.getBoundingClientRect().height));
    /* 页面业务按钮 + 表单控件（页头返回、错误重试/空态刷新、步骤页脚与触发器、Select 触发器、
       DSN CopyButton、SDK Tabs 触发器、问题列表链接）。ErrorBlock 的「技术详情」内联披露触发器属共享件，
       不在 44px 口径内（豁免原因记录在 tasks.md / 报告 env）。 */
    const pageControls = Array.from(
      app.querySelectorAll('a, button, [role="button"], [role="combobox"], [role="tab"]'),
    )
      .filter(visible)
      .filter(
        (el) =>
          !(
            el.closest('[data-slot="error-block"]') !== null &&
            el.matches('[data-slot="collapsible-trigger"]')
          ),
      );
    const pageControlList = pageControls.map((el) => ({
      label: labelOf(el),
      tag: el.tagName.toLowerCase(),
      slot: el.getAttribute("data-slot"),
      role: el.getAttribute("role"),
      height: round(el.getBoundingClientRect().height),
    }));
    const pageControlHeights = pageControlList.map((item) => item.height);
    return {
      stepsCount: steps.length,
      stepsVariant: stepsRoot?.getAttribute("data-variant") ?? null,
      stepNavLabel: app.querySelector("nav[aria-label]")?.getAttribute("aria-label") ?? null,
      stepTitles: steps.map(stepTitleOf),
      stepStatuses: steps.map((step) => ({
        id: step.getAttribute("data-step"),
        status: step.getAttribute("data-status"),
        ariaCurrent: step.getAttribute("aria-current"),
        title: stepTitleOf(step),
      })),
      ariaCurrent: currentStepId,
      currentStepTitle,
      regionName,
      cardsCount: app.querySelectorAll('[data-slot="card"]').length,
      handwrittenNumberCircles,
      h1Count: h1s.length,
      h1InHeader: h1s.filter((heading) => heading.closest("header") !== null).length,
      headerH1Text: normalize(document.querySelector("header h1#page-title")?.textContent),
      footerButtons: footerButtons.map((button) => ({
        label: labelOf(button),
        height: round(button.getBoundingClientRect().height),
        disabled: disabledOf(button),
        href: button.getAttribute("href"),
      })),
      footerButtonHeights: footerHeights,
      footerButtonMinHeight: minOf(footerHeights),
      stepTargetHeights,
      stepTargetMinHeight: minOf(stepTargetHeights),
      touchTargetMinHeight: minOf([...footerHeights, ...stepTargetHeights]),
      pageControls: pageControlList,
      pageControlHeights,
      pageControlMinHeight: minOf(pageControlHeights),
      pageControlsCount: pageControlList.length,
      /* 低于 44px 的业务控件（用于定位回归）。 */
      pageControlsBelow44: pageControlList.filter((item) => item.height < 44),
      projectSelectVisible: Boolean(selectTrigger && visible(selectTrigger)),
      projectSelectLabel: selectTrigger ? normalize(selectTrigger.textContent) : null,
      dsnVisible: text.includes("https://key@errors.example.com/7"),
      slugVisible: text.includes("omni-web"),
      sdkTabsVisible: Boolean(tabList && visible(tabList)),
      activeTab,
      snippetBrowserVisible: text.includes("@sentry/browser"),
      snippetGoVisible: text.includes("sentry-go"),
      nextButtonExists: Boolean(footerNext),
      nextButtonDisabled: footerNext ? disabledOf(footerNext) : null,
      problemLinkHref: problemLink?.getAttribute("href") ?? null,
      emptyStateVisible: text.includes("还没有可接入的项目"),
      errorTexts: Array.from(app.querySelectorAll('[data-slot="error-block"]')).map((el) =>
        normalize(el.innerText),
      ),
      permissionDeniedVisible: text.includes("接入信息仅管理员可见"),
      alerts: Array.from(app.querySelectorAll('[role="alert"]')).map((el) => normalize(el.innerText)),
      retryVisible: Array.from(app.querySelectorAll("button")).some((button) =>
        /重试/.test(labelOf(button)),
      ),
      visibleContentHead: text.slice(0, 200),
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

await mkdir(outDir, { recursive: true });
const browser = await launchBrowser();
const entries = [];
const failures = [];

try {
  const viewportLabel = (v) => `${v.viewport.width}×${v.viewport.height}`;

  for (const entry of matrix) {
    for (const stateDef of states) {
      const stateName = stateDef.name;
      const state = {
        ...stateDef.mock,
        setupRequests: 0,
      };
      const context = await browser.newContext({
        viewport: { width: entry.viewport.width, height: entry.viewport.height },
        colorScheme: entry.theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, entry.theme);
      await context.route("**/api/**", mockHandler(state));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        if (shotSet === "before") await driveBefore(page, stateName);
        else await driveAfter(page, stateName);
        await page.waitForTimeout(300);
        await page.evaluate(() => window.scrollTo(0, 0));
        await page.waitForTimeout(200);
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        const overflowOk = overflow.doc <= overflow.win;
        if (!overflowOk) {
          failures.push(`${stateName}@${viewportLabel(entry)} 横向溢出 ${overflow.doc}>${overflow.win}`);
        }
        if (pageErrors.length > 0) {
          failures.push(`${stateName}@${viewportLabel(entry)} pageerror: ${pageErrors[0]}`);
        }
        const sampled = await samplePage(page);
        const narrow = entry.viewport.width < 768;
        const pageControlsOk =
          narrow && shotSet === "after"
            ? (sampled.pageControlMinHeight ?? 0) >= 44
            : null;
        if (shotSet === "after") {
          if (NORMAL_STATES.has(stateName) || stateName === "empty" || stateName === "projects-error" || stateName === "setup-error") {
            if (sampled.stepsCount !== 3) {
              failures.push(`${stateName}@${viewportLabel(entry)} Steps 步数 ${sampled.stepsCount} != 3`);
            }
            if (sampled.stepsVariant !== "default") {
              failures.push(`${stateName}@${viewportLabel(entry)} Steps variant ${sampled.stepsVariant} != default`);
            }
            if (sampled.handwrittenNumberCircles !== 0) {
              failures.push(`${stateName}@${viewportLabel(entry)} 存在手写编号圆圈 ${sampled.handwrittenNumberCircles}`);
            }
            if (sampled.cardsCount !== 0) {
              failures.push(`${stateName}@${viewportLabel(entry)} 存在平铺 Card ${sampled.cardsCount}`);
            }
          }
          if (stateName === "no-manage") {
            if (sampled.stepsCount !== 0) failures.push(`${stateName}@${viewportLabel(entry)} 无 manage 仍渲染 Steps`);
            if (state.setupRequests !== 0) failures.push(`${stateName}@${viewportLabel(entry)} 无 manage 仍请求 setup ${state.setupRequests}`);
          }
          if (narrow && pageControlsOk === false) {
            failures.push(
              `${stateName}@${viewportLabel(entry)} 页面业务控件触控高度 ${sampled.pageControlMinHeight}px < 44px（${(sampled.pageControlsBelow44 ?? []).map((item) => `${item.label}=${item.height}`).join(", ")}）`,
            );
          }
        }
        const fileName = `${stateName}__${entry.viewport.label}__${entry.theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: true });
        entries.push({
          set: shotSet,
          state: stateName,
          path: "/apps/bugsink/setup?project=7",
          body: "setup",
          viewport: entry.viewport.label,
          theme: entry.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          setupRequests: state.setupRequests,
          touchOk: pageControlsOk,
          ...sampled,
          note: stateDef.note,
        });
        console.log(`[shot] ${shotSet}/${fileName}`);
      } catch (error) {
        failures.push(
          `${stateName}@${viewportLabel(entry)} 截图失败: ${error instanceof Error ? error.message : error}`,
        );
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
      page: "/apps/bugsink/setup（错误监控 · 接入向导 Steps 迁移）",
      change: "feat-hive-bugsink-setup-steps",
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
