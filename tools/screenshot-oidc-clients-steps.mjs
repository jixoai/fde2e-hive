/**
 * /oauth-clients（OIDC 应用）注册向导 · Steps 迁移截图矩阵（change feat-hive-oidc-clients-steps）
 *
 * 用法（两棵 worktree 各自起 `pnpm --filter @fde2e-hive/web dev`，端口 SCREENSHOT_BASE_URL 指定）：
 *   SHOT_SET=before SCREENSHOT_BASE_URL=http://localhost:15494 node tools/screenshot-oidc-clients-steps.mjs   # e1cbd33e（手写 2 步向导）
 *   SHOT_SET=after  SCREENSHOT_BASE_URL=http://localhost:15495 node tools/screenshot-oidc-clients-steps.mjs   # 本分支（Steps 组件）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-oidc-clients-steps/{before,after}/`（SHOT_OUT_DIR 覆盖），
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-oidc-clients-steps");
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

const CAPABILITIES = [];

function oidcClient(over = {}) {
  return {
    clientId: "echo-web",
    name: "Echo Web",
    kind: "public",
    realmScope: "internal",
    redirectUris: ["https://echo.example.com/v1/auth/oidc/hive/callback"],
    postLogoutRedirectUris: [],
    scopes: ["openid", "profile", "email"],
    requirePkce: true,
    hasSecret: false,
    disabled: false,
    createdAt: "2026-12-01T08:00:00.000Z",
    updatedAt: "2026-12-01T08:00:00.000Z",
    createdBy: "hiveadmin",
    ...over,
  };
}

const CLIENTS = [
  oidcClient(),
  oidcClient({
    clientId: "internal-admin",
    name: "Internal Admin",
    kind: "confidential",
    hasSecret: true,
    requirePkce: false,
    redirectUris: ["https://admin.example.com/v1/auth/oidc/hive/callback"],
    scopes: ["openid", "profile", "email", "offline_access"],
    createdAt: "2026-11-15T08:00:00.000Z",
    updatedAt: "2026-11-15T08:00:00.000Z",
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
    if (pathname === "/api/admin/oauth/clients" && method === "GET") {
      return json(route, { total: CLIENTS.length, items: CLIENTS });
    }
    if (pathname === "/api/admin/oauth/clients" && method === "POST") {
      if (state.submitDelayMs) {
        await new Promise((resolve) => setTimeout(resolve, state.submitDelayMs));
      }
      const body = JSON.parse(request.postData() ?? "{}");
      const confidential = body.kind === "confidential";
      const created = oidcClient({
        clientId: body.clientId,
        name: body.name,
        kind: body.kind,
        redirectUris: body.redirectUris ?? [],
        postLogoutRedirectUris: body.postLogoutRedirectUris ?? [],
        backchannelLogoutUri: body.backchannelLogoutUri,
        scopes: body.scopes ?? ["openid"],
        requirePkce: body.requirePkce ?? true,
        hasSecret: confidential,
      });
      return json(route, {
        client: created,
        secret: confidential ? "hive_cs_9f2c4a7e1b6d8f03a5c2e7b4d1f6a9c3" : null,
      });
    }
    if (pathname === "/api/notifications" || pathname === "/api/notifications/unread") {
      return json(route, { items: [], unread: 0 });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

async function openCreateDialog(page) {
  await page.getByRole("heading", { name: "OIDC 应用", level: 1 }).waitFor({ timeout: 15_000 });
  await page.getByText("Echo Web").first().waitFor({ timeout: 15_000 });
  await page.getByRole("button", { name: "注册应用" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("client_id").waitFor({ timeout: 10_000 });
  return dialog;
}

async function fillIdentity(dialog, { clientId = "echo-web-2", name = "Echo Web 2" } = {}) {
  await dialog.getByLabel("client_id").fill(clientId);
  await dialog.getByLabel("展示名").fill(name);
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
    const compactText = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const descriptionEl = root.querySelector('[data-slot="dialog-description"]');
    const descriptionVisible = descriptionEl
      ? !descriptionEl.classList.contains("sr-only") &&
        descriptionEl.getBoundingClientRect().width > 1 &&
        descriptionEl.getBoundingClientRect().height > 1
      : false;
    const stepsRoot = root.querySelector('[data-slot="steps"]');
    const steps = Array.from(root.querySelectorAll('[data-slot="step"]'));
    const stepTitles = steps.map((step) => directText(step.querySelector("span.truncate.text-sm")));
    const currentStep = steps.find((step) => step.getAttribute("aria-current") === "step");
    const currentStepTitle = currentStep
      ? directText(currentStep.querySelector("span.truncate.text-sm"))
      : null;
    const content = root.querySelector('[data-slot="steps-content"]');
    const contentLabelledBy = content?.getAttribute("aria-labelledby") ?? "";
    const contentLabelEl = contentLabelledBy ? document.getElementById(contentLabelledBy) : null;
    const regionName = contentLabelEl ? directText(contentLabelEl) : null;
    const footerButtons = Array.from(
      root.querySelectorAll('[data-slot="steps-footer"] button, [data-slot="dialog-footer"] button'),
    );
    const stepButtons = Array.from(root.querySelectorAll('[data-slot="step"] button'));
    const buttonMinHeight = (buttons) => {
      if (buttons.length === 0) return null;
      const heights = buttons.map((button) => button.getBoundingClientRect().height);
      return Math.min(...heights);
    };
    const stepStatuses = steps.map((step) => ({
      id: step.getAttribute("data-step"),
      status: step.getAttribute("data-status"),
      ariaCurrent: step.getAttribute("aria-current"),
      title: directText(step.querySelector("span.truncate.text-sm")),
    }));
    const dialogContent =
      dialogEl?.matches('[data-slot="dialog-content"]')
        ? dialogEl
        : dialogEl?.querySelector('[data-slot="dialog-content"]') ?? dialogEl;
    return {
      dialogTitle: titleEl ? compactText(titleEl.textContent) : null,
      dialogDescription: descriptionEl ? compactText(descriptionEl.textContent) : null,
      descriptionVisible,
      dialogOverflowOk: dialogEl ? dialogEl.scrollWidth <= dialogEl.clientWidth + 1 : false,
      stepCount: steps.length,
      stepsVariant: stepsRoot ? stepsRoot.getAttribute("data-variant") : null,
      progressCount: root.querySelectorAll('[data-slot="progress"]').length,
      handwrittenStepLabel: /·\s*\d+\s*\/\s*2/.test(text) || /第\s*[一二三\d]\s*步/.test(text),
      stepTitles,
      currentStepTitle,
      regionName,
      stepNavLabel: root.querySelector("nav")?.getAttribute("aria-label") ?? null,
      stepStatuses,
      stepsContentClass: content?.className ?? null,
      dialogContentClass: dialogContent?.className ?? null,
      stepButtonCount: stepButtons.length,
      stepButtonMinHeight: buttonMinHeight(stepButtons),
      footerButtonCount: footerButtons.length,
      footerButtons: footerButtons.map((button) => ({
        label: compactText(button.innerText || button.textContent),
        disabled: button.disabled === true,
      })),
      footerButtonMinHeight: buttonMinHeight(footerButtons),
      hasClientIdField: Boolean(root.querySelector("#oidc-client-id")),
      hasRedirectsField: Boolean(root.querySelector("#oidc-redirects")),
      hasPkceSwitch: Boolean(root.querySelector('[role="switch"]')),
      alerts: Array.from(root.querySelectorAll('[role="alert"]')).map((alert) =>
        compactText(alert.innerText || alert.textContent),
      ),
      visibleStepContent: compactText(content?.innerText ?? root.innerText ?? "").slice(0, 160),
    };
  });
}

/** 等最上层 dialog 的几何稳定（data-open 的 zoom-in/fade-in 动画 100ms 结束）再采样/截图，
 *  避免动画中段取到亚像素偏移导致 before/after 字节比对抖动。 */
async function waitForStableDialog(page) {
  const dialog = page.getByRole("dialog").last();
  await dialog.waitFor({ timeout: 10_000 });
  let previous = null;
  for (let i = 0; i < 40; i += 1) {
    const box = await dialog.evaluate((root) => {
      const rect = root.getBoundingClientRect();
      const style = window.getComputedStyle(root);
      return {
        x: Math.round(rect.x * 100),
        y: Math.round(rect.y * 100),
        w: Math.round(rect.width * 100),
        h: Math.round(rect.height * 100),
        opacity: style.opacity,
        transform: style.transform,
      };
    });
    const stable =
      previous !== null &&
      box.x === previous.x &&
      box.y === previous.y &&
      box.w === previous.w &&
      box.h === previous.h &&
      box.opacity === "1" &&
      box.transform === "none";
    if (stable) return;
    previous = box;
    await page.waitForTimeout(60);
  }
}

async function sampleSecretDialog(page) {
  const dialog = page.getByRole("dialog", { name: "应用 secret 已生成" });
  await dialog.waitFor({ timeout: 10_000 });
  return dialog.evaluate((root) => {
    const text = (root.innerText ?? "").replace(/\s+/g, " ").trim();
    const inputs = Array.from(root.querySelectorAll("input")).map((input) => ({
      value: input.value,
      readOnly: input.readOnly,
    }));
    const secretInput = inputs.find((input) => input.value.startsWith("hive_cs_"));
    const buttons = Array.from(root.querySelectorAll('[data-slot="dialog-footer"] button'));
    const minHeight =
      buttons.length > 0
        ? Math.min(...buttons.map((button) => button.getBoundingClientRect().height))
        : null;
    return {
      secretDialogTitle: "应用 secret 已生成",
      secretDialogHasSecret: Boolean(secretInput),
      secretDialogSecretReadOnly: secretInput ? secretInput.readOnly : false,
      secretDialogNoteVisible: /关闭后无法再次查看/.test(text),
      secretDialogOverflowOk: root.scrollWidth <= root.clientWidth + 1,
      secretDialogButtonMinHeight: minHeight,
    };
  });
}

// —— 状态定义（before/after 共用同一交互路径与 fixture）——

const states = [
  {
    name: "step1-identity",
    note: "步骤 1 填写应用标识（打开注册对话框）",
    setup: async (dialog) => {
      await dialog.getByLabel("client_id").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "step1-validation",
    note: "步骤 1 校验拦截：空 client_id 点「下一步」→ 驻留步骤 1 + 就地「无法注册」",
    setup: async (dialog) => {
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByRole("alert").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "step2-callback",
    note: "步骤 2 配置回调与权限（已填应用标识并点「下一步」）",
    setup: async (dialog) => {
      await fillIdentity(dialog);
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("回调地址").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "step2-validation",
    note: "步骤 2 校验拦截：回调地址为空点「注册应用」→ 驻留步骤 2 + 「至少填写一条回调地址。」",
    setup: async (dialog) => {
      await fillIdentity(dialog);
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("回调地址").waitFor({ timeout: 5_000 });
      await dialog.getByRole("button", { name: /注册应用/ }).click();
      await dialog.getByText("至少填写一条回调地址。").waitFor({ timeout: 5_000 });
      await dialog.getByText("至少填写一条回调地址。").scrollIntoViewIfNeeded();
    },
  },
  {
    name: "step2-filled",
    note: "步骤 2 已填回调地址、登出回调、后台登出、scopes 与 PKCE",
    setup: async (dialog) => {
      await fillIdentity(dialog);
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("回调地址").fill("https://echo.example.com/v1/auth/oidc/hive/callback");
      await dialog.getByLabel("登出回调（可选）").fill("https://echo.example.com/logout");
      await dialog.getByLabel("后台登出通知（可选）").fill(
        "https://echo.example.com/v1/auth/oidc/hive/backchannel-logout",
      );
      await dialog.getByRole("checkbox", { name: "offline_access" }).click();
    },
  },
  {
    name: "submitting",
    submitDelayMs: 5000,
    note: "提交在途：POST /api/admin/oauth/clients 挂起 → 注册按钮禁用（Spinner）、页脚与步骤条不可回跳",
    setup: async (dialog) => {
      await fillIdentity(dialog);
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("回调地址").fill("https://echo.example.com/v1/auth/oidc/hive/callback");
      await dialog.getByRole("button", { name: /注册应用/ }).click();
      /* 在途：提交按钮内出现官方 Spinner 且禁用。 */
      await dialog.locator('[data-slot="spinner"]').waitFor({ timeout: 5_000 });
      await dialog.getByRole("button", { name: /注册应用/ }).waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "secret-shown",
    confidential: true,
    note: "confidential 创建成功：一次性 secret 对话框（关闭后不可再次查看）",
    setup: async (dialog) => {
      await fillIdentity(dialog, { clientId: "internal-admin-2", name: "Internal Admin 2" });
      const kindTrigger = dialog.getByRole("combobox", { name: "应用类型" });
      await kindTrigger.click();
      await pageOption(dialog, /confidential/);
      await dialog.getByRole("button", { name: /下一步/ }).click();
      await dialog.getByLabel("回调地址").fill("https://admin.example.com/v1/auth/oidc/hive/callback");
      await dialog.getByRole("button", { name: /注册应用/ }).click();
      await pageSecretDialog(dialog);
    },
  },
];

/** Base UI Select 在真实浏览器里的点击（pointerdown → 选项 click）。 */
async function pageOption(dialog, pattern) {
  const page = dialog.page();
  const option = page.getByRole("option", { name: pattern });
  await option.waitFor({ timeout: 5_000 });
  await option.click();
}

async function pageSecretDialog(dialog) {
  const page = dialog.page();
  await page.getByRole("dialog", { name: "应用 secret 已生成" }).waitFor({ timeout: 10_000 });
}

const sharedMatrix = [
  {
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "dark",
    states: [
      "step1-identity",
      "step1-validation",
      "step2-callback",
      "step2-validation",
      "step2-filled",
      "submitting",
      "secret-shown",
    ],
  },
  {
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "light",
    states: ["step1-identity", "step2-callback", "secret-shown"],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "dark",
    states: [
      "step1-identity",
      "step1-validation",
      "step2-callback",
      "step2-validation",
      "submitting",
      "secret-shown",
    ],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "light",
    states: ["step1-identity", "step2-callback", "step2-validation", "secret-shown"],
  },
];

const beforeMatrix = sharedMatrix;

const afterMatrix = [
  ...sharedMatrix,
  {
    viewport: { label: "375", width: 375, height: 667 },
    theme: "dark",
    states: ["step1-identity", "step2-callback", "step2-validation"],
  },
];

async function launchBrowser() {
  let lastError;
  for (const executablePath of chromeCandidates) {
    try {
      const browser = await chromium.launch({ executablePath, headless: true });
      return browser;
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
      await context.route("**/api/**", mockHandler({ submitDelayMs: stateDef.submitDelayMs }));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        await page.goto(`${baseUrl}/oauth-clients`, { waitUntil: "domcontentloaded" });
        const dialog = await openCreateDialog(page);
        await stateDef.setup(dialog);
        let secretSample = null;
        let sampled = null;
        if (stateDef.confidential) {
          /* secret 对话框在注册对话框关闭后打开：等 zoom-in 动画（100ms）与几何稳定后再采。 */
          await waitForStableDialog(page);
          secretSample = await sampleSecretDialog(page);
        } else {
          await waitForStableDialog(page);
          sampled = await sampleDialog(dialog);
        }
        /* 无横向溢出的几何断言（390/375 必测）。
         * before（e1cbd33e 手写向导）已知缺陷：390 宽时顶部为手写步骤的 DialogContent
         * 内宽超出视口（dialogOverflowOk=false）、页脚按钮仅 32px；after 迁移后必须全为 true。
         * 这些 before 缺陷是迁移动机的实测证据：记录进 entry，但不当作脚本执行失败；
         * failures 仅记录 after 集的断言失败与两集的截图/页面异常。 */
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        const overflowOk = overflow.doc <= overflow.win;
        const evidenceFailures = [];
        if (shotSet === "after" && !overflowOk) {
          evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 横向溢出 ${overflow.doc}>${overflow.win}`);
        }
        if (sampled && !sampled.dialogOverflowOk && shotSet === "after") {
          evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 对话框横向溢出`);
        }
        if (secretSample && !secretSample.secretDialogOverflowOk && shotSet === "after") {
          evidenceFailures.push(`${stateName}@${viewportLabel(entry)} secret 对话框横向溢出`);
        }
        if (pageErrors.length > 0) failures.push(`${stateName}@${viewportLabel(entry)} pageerror: ${pageErrors[0]}`);
        failures.push(...evidenceFailures);
        const narrow = entry.viewport.width < 768;
        const measuredButtonMinHeight = stateDef.confidential
          ? (secretSample?.secretDialogButtonMinHeight ?? null)
          : (sampled?.footerButtonMinHeight ?? null);
        const measuredStepMinHeight = stateDef.confidential
          ? null
          : (sampled?.stepButtonMinHeight ?? null);
        const touchOk = narrow
          ? (measuredButtonMinHeight ?? 0) >= 44 &&
            (measuredStepMinHeight === null || measuredStepMinHeight >= 44)
          : null;
        const fileName = `${stateName}__${entry.viewport.label}__${entry.theme}.png`;
        /* 弹层是固定视口浮层：全页截图会把视口外的页面底图带进来，这里用视口截图。 */
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: false });
        entries.push({
          set: shotSet,
          state: stateName,
          path: "/oauth-clients",
          viewport: entry.viewport.label,
          theme: entry.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          ...sampled,
          ...secretSample,
          touchOk,
          note: stateDef.submitDelayMs
            ? `${stateDef.note}（POST mock 延迟 ${stateDef.submitDelayMs}ms）`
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
      page: "/oauth-clients（管理面 · OIDC 应用 · 注册向导）",
      change: "feat-hive-oidc-clients-steps",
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
