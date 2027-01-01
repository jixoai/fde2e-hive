/**
 * /tokens 创建访问令牌对话框 · Steps 迁移截图矩阵（change feat-hive-tokens-steps）
 *
 * 用法（两棵 worktree 各自起 dev server；before 用 origin/main 同页代码，e33d0943/adf9a6ed 的
 * apps/web 完全一致）：
 *   SHOT_SET=before SCREENSHOT_BASE_URL=http://localhost:15494 node tools/screenshot-tokens-steps.mjs  # origin/main（手写 stage）
 *   SHOT_SET=after  SCREENSHOT_BASE_URL=http://localhost:15495 node tools/screenshot-tokens-steps.mjs  # 本分支（Steps 动态 1/2 步）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-tokens-steps/{before,after}/`（SHOT_OUT_DIR 覆盖），并合并写 `manifest.json`。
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-tokens-steps");
const outDir = path.join(outRoot, shotSet);
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15495";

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

const CAPABILITIES = ["tokens:read", "tokens:write", "account:read", "domains:read", "tunnels:read"].map(
  (capability) => ({ capability, source: "manual", expiresAt: null }),
);

const TOKENS = [
  {
    id: "tk-1",
    name: "CI 部署",
    start: "hive_ci",
    scopes: ["domains:read", "tokens:read"],
    expiresAt: "2027-02-01T00:00:00.000Z",
    createdAt: "2026-11-01T10:00:00.000Z",
    lastRequest: null,
  },
  {
    id: "tk-2",
    name: "旧脚本",
    start: "hive_old",
    scopes: ["account:read"],
    expiresAt: "2026-01-01T00:00:00.000Z",
    createdAt: "2025-12-01T10:00:00.000Z",
    lastRequest: "2025-12-15T08:30:00.000Z",
  },
];

const CREATED_TOKEN = {
  id: "tk-new",
  name: "部署令牌",
  start: "hive_new",
  scopes: ["account:read", "tunnels:read", "tunnels:write"],
  expiresAt: "2026-12-09T00:00:00.000Z",
  createdAt: "2026-11-09T00:00:00.000Z",
  lastRequest: null,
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
      return json(route, {
        account: ME,
        mustChangePassword: false,
        capabilities: CAPABILITIES,
        primaryEmail: ME.email,
        emails: [],
        sessionAudience: "hive",
      });
    }
    if (pathname === "/api/notifications" || pathname === "/api/notifications/unread") {
      return json(route, { items: [], unread: 0 });
    }
    if (pathname === "/api/tokens" && method === "GET") {
      return json(route, { total: TOKENS.length, items: TOKENS });
    }
    if (pathname === "/api/tokens" && method === "POST") {
      if (state.delayMs) await new Promise((resolve) => setTimeout(resolve, state.delayMs));
      if (state.failCreate) {
        return json(route, { code: "E_INTERNAL", message: "服务暂时不可用" }, 500);
      }
      const body = JSON.parse(request.postData() ?? "{}");
      return json(
        route,
        { token: "hive_plain_secret_value", apiKey: { ...CREATED_TOKEN, name: body.name ?? CREATED_TOKEN.name } },
        201,
      );
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

async function waitForStableDialog(page, dialog) {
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

async function openTokensPage(page) {
  await page.goto(`${baseUrl}/tokens`, { waitUntil: "domcontentloaded" });
  await page.getByRole("heading", { name: "API 令牌", level: 1 }).waitFor({ timeout: 15_000 });
  await page.getByText("CI 部署").first().waitFor({ timeout: 15_000 });
}

/** 打开创建对话框（before 手写 stage 的标题是「创建 API 令牌」；after 固定「创建访问令牌」）。 */
async function openCreateDialog(page) {
  await openTokensPage(page);
  await page.getByRole("button", { name: "创建令牌" }).first().click();
  const dialog = page.getByRole("dialog");
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByLabel("名称").waitFor({ timeout: 10_000 });
  return dialog;
}

/** 每张截图都采样的对话框真实几何/语义，manifest 驱动报告断言（不手写结论）。 */
async function sampleDialog(root) {
  return root.evaluate((node) => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const text = node.innerText ?? "";
    const compact = normalize(text);
    const dialogEl = node.matches('[role="dialog"]') ? node : node.closest('[role="dialog"]');
    const labelledBy = dialogEl?.getAttribute("aria-labelledby") ?? "";
    const titleEl = labelledBy ? document.getElementById(labelledBy) : null;
    const descriptionEl = node.querySelector('[data-slot="dialog-description"]');
    const descriptionRect = descriptionEl?.getBoundingClientRect();
    const descriptionVisible = descriptionEl
      ? !descriptionEl.classList.contains("sr-only") &&
        (descriptionRect?.width ?? 0) > 1 &&
        (descriptionRect?.height ?? 0) > 1
      : false;
    const stepsRoot = node.querySelector('[data-slot="steps"]');
    const steps = Array.from(node.querySelectorAll('[data-slot="step"]'));
    const directText = (element) =>
      Array.from(element?.childNodes ?? [])
        .filter((child) => child.nodeType === Node.TEXT_NODE)
        .map((child) => child.textContent ?? "")
        .join("")
        .trim();
    const stepTitleOf = (step) =>
      directText(step.querySelector("span.truncate.text-sm")) ||
      normalize(step.querySelector("span.truncate.text-sm")?.textContent);
    const currentStep = steps.find((step) => step.getAttribute("aria-current") === "step");
    const currentStepTitle = currentStep ? stepTitleOf(currentStep) : null;
    const content = node.querySelector('[data-slot="steps-content"]');
    const contentLabelledBy = content?.getAttribute("aria-labelledby") ?? "";
    const contentLabelEl = contentLabelledBy ? document.getElementById(contentLabelledBy) : null;
    const regionName = contentLabelEl ? directText(contentLabelEl) : null;
    const visible = (el) => {
      const rect = el.getBoundingClientRect();
      return rect.width > 1 && rect.height > 1 && window.getComputedStyle(el).visibility !== "hidden";
    };
    const footerButtons = Array.from(
      node.querySelectorAll('[data-slot="steps-footer"] button, [data-slot="dialog-footer"] button'),
    ).filter(visible);
    const stepButtons = Array.from(node.querySelectorAll('[data-slot="step"] button')).filter(visible);
    const minHeight = (buttons) => {
      if (buttons.length === 0) return null;
      return Math.min(...buttons.map((button) => button.getBoundingClientRect().height));
    };
    const allButtons = Array.from(node.querySelectorAll("button")).filter(
      (button) => !button.closest('[data-slot="steps-footer"]'),
    );
    const allButtonLabels = allButtons.map((button) =>
      normalize(button.getAttribute("aria-label") || button.innerText || button.textContent),
    );
    const visibleButtons = Array.from(node.querySelectorAll("button")).filter(visible);
    const topDialog = Array.from(document.querySelectorAll('[role="dialog"]')).find((item) =>
      item.contains(node),
    );
    const dialogContent = node.matches('[data-slot="dialog-content"]')
      ? node
      : node.querySelector('[data-slot="dialog-content"]') ?? topDialog ?? dialogEl;
    const picker = node.querySelector('[data-permission-picker="true"]');
    const pickerShell = picker?.parentElement ?? null;
    const pickerInner = pickerShell?.parentElement ?? null;
    const leftForm = pickerInner?.querySelector(":scope > div") ?? null;
    const scrollArea = node.querySelector('[data-slot="scroll-area"]');
    /* 列表滚动容器的「可视高度」：Base UI ScrollArea viewport 是 size-full 溢隐容器，
       其高度即用户可见列表窗口高度（规格「列表视口高度 ≥260px」口径）。 */
    const scrollViewport = scrollArea?.querySelector('[data-slot="scroll-area-viewport"]') ?? null;
    const rectOf = (el) => {
      if (!el) return null;
      const rect = el.getBoundingClientRect();
      return { x: Math.round(rect.x), y: Math.round(rect.y), w: Math.round(rect.width), h: Math.round(rect.height) };
    };
    const pickerButtons = picker
      ? Array.from(picker.querySelectorAll("button")).filter(visible)
      : [];
    const pickerButtonMinHeight = pickerButtons.length
      ? Math.min(...pickerButtons.map((button) => button.getBoundingClientRect().height))
      : null;
    const pickerButtonLabels = pickerButtons.map((button) =>
      normalize(button.getAttribute("aria-label") || button.innerText || button.textContent),
    );
    /* 选择器内置动作行是否可见：约定保存按钮文案（授予 N 项能力 / 保存变更 / 令牌页「创建令牌」）。 */
    const pickerSaveVisible = pickerButtonLabels.some(
      (label) => /^授予 \d+ 项能力/.test(label) || label === "保存变更" || label === "创建令牌",
    );
    const pickerPresetHidden = pickerButtonLabels.some(
      (label) => /^授予 \d+ 项能力/.test(label) || label === "保存变更" || label === "创建令牌",
    );
    const titleText = titleEl ? normalize(titleEl.textContent) : null;
    const oldHandwrittenTitle = /创建 API 令牌|创建含写权限的令牌？/.test(titleText ?? "");
    const handwrittenStepLabel =
      /第\s*[一二三1-3]\s*步|·\s*[12]\s*\/\s*2/.test(compact) ||
      /创建 API 令牌|创建含写权限的令牌？/.test(compact);
    return {
      dialogTitle: titleText,
      oldHandwrittenTitle,
      dialogDescription: descriptionEl ? normalize(descriptionEl.textContent) : null,
      descriptionVisible,
      dialogRect: rectOf(dialogEl),
      dialogContentClass: dialogContent?.className ?? null,
      dialogOverflowOk: dialogEl
        ? dialogEl.scrollWidth <= dialogEl.clientWidth + 1 &&
          dialogContent.scrollWidth <= dialogContent.clientWidth + 1
        : false,
      contentOverflowOk: content
        ? content.scrollWidth <= content.clientWidth + 1
        : null,
      stepsVariant: stepsRoot ? stepsRoot.getAttribute("data-variant") : null,
      stepsRootClass: stepsRoot?.className ?? null,
      stepsContentClass: content?.className ?? null,
      stepCount: steps.length,
      stepNavLabel: node.querySelector("nav")?.getAttribute("aria-label") ?? null,
      stepTitles: steps.map(stepTitleOf),
      stepStatuses: steps.map((step) => ({
        id: step.getAttribute("data-step"),
        status: step.getAttribute("data-status"),
        ariaCurrent: step.getAttribute("aria-current"),
        title: stepTitleOf(step),
      })),
      currentStepTitle,
      regionName,
      handwrittenStepLabel,
      progressBarCount: node.querySelectorAll('[role="progressbar"]').length,
      stepButtonCount: stepButtons.length,
      stepButtonMinHeight: minHeight(stepButtons),
      footerButtonCount: footerButtons.length,
      footerButtons: footerButtons.map((button) => ({
        label: normalize(button.innerText || button.textContent),
        disabled: button.disabled === true,
      })),
      footerButtonMinHeight: minHeight(footerButtons),
      allButtonCount: visibleButtons.length,
      allButtonMinHeight: minHeight(visibleButtons),
      pickerCount: node.querySelectorAll('[data-permission-picker="true"]').length,
      pickerVariant: picker?.getAttribute("data-variant") ?? null,
      pickerButtonLabels,
      pickerButtonMinHeight,
      pickerPresetHidden,
      pickerSaveVisible,
      pickerShellClass: pickerShell?.className ?? null,
      pickerShellParentClass: pickerInner?.className ?? null,
      leftFormRect: rectOf(leftForm),
      pickerRect: rectOf(picker),
      pickerScrollAreaRect: rectOf(scrollArea),
      pickerScrollAreaHeight: scrollArea ? Math.round(scrollArea.getBoundingClientRect().height) : null,
      pickerViewportHeight: scrollViewport ? Math.round(scrollViewport.getBoundingClientRect().height) : null,
      presetNoticeExpanded: Boolean(node.querySelector('[data-slot="permission-preset-notice"][open]')),
      twoColumn:
        leftForm && picker
          ? Math.abs(leftForm.getBoundingClientRect().x - picker.getBoundingClientRect().x) > 100 &&
            Math.abs(leftForm.getBoundingClientRect().top - picker.getBoundingClientRect().top) < 4
          : null,
      alerts: Array.from(node.querySelectorAll('[role="alert"]')).map((alert) =>
        normalize(alert.innerText || alert.textContent),
      ),
      fieldErrors: Array.from(node.querySelectorAll('[data-slot="field-error"], [role="alert"]'))
        .map((item) => normalize(item.textContent))
        .filter((item) => /请输入令牌名称|过期天数/.test(item)),
      confirmAlertVisible: /写权限会改变你的资源/.test(compact),
      confirmSummaryVisible: /将授予 \d+ 项作用域/.test(compact),
      selectedCountText: (() => {
        const match = /已选\s*(\d+)\s*\/\s*(\d+)/.exec(compact);
        return match ? Number(match[1]) : null;
      })(),
      visibleContentHead: compact.slice(0, 220),
    };
  });
}

/** 采样最上层一次性明文对话框（令牌已创建）。 */
async function sampleSecretDialog(page) {
  const secretDialog = page.getByRole("dialog", { name: "令牌已创建" });
  await secretDialog.waitFor({ timeout: 10_000 });
  return secretDialog.evaluate((root) => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const compact = normalize(root.innerText);
    const inputs = Array.from(root.querySelectorAll("input, textarea"));
    const secretInput = inputs.find((input) =>
      /^hive_/.test(input.value ?? "") || (input.getAttribute("readonly") !== null && input.value.length > 12),
    );
    const buttons = Array.from(root.querySelectorAll("button")).filter((button) => {
      const rect = button.getBoundingClientRect();
      return rect.width > 1 && rect.height > 1 && window.getComputedStyle(button).visibility !== "hidden";
    });
    const titleEl = root.querySelector('[data-slot="dialog-title"]');
    const rect = root.getBoundingClientRect();
    const dialogRect = {
      x: Math.round(rect.x),
      y: Math.round(rect.y),
      w: Math.round(rect.width),
      h: Math.round(rect.height),
    };
    return {
      secretDialogTitle: titleEl ? normalize(titleEl.textContent) : null,
      secretDialogRect: dialogRect,
      secretDialogHasSecret: Boolean(secretInput && secretInput.value === "hive_plain_secret_value"),
      secretDialogSecretReadOnly: Boolean(secretInput && secretInput.readOnly === true),
      secretDialogNoteVisible: /仅显示一次/.test(compact),
      secretDialogCopyVisible: buttons.some((button) =>
        /复制令牌/.test(button.getAttribute("aria-label") || button.innerText || button.textContent),
      ),
      secretDialogOverflowOk: root.scrollWidth <= root.clientWidth + 1,
      secretDialogButtons: buttons.map((button) => normalize(button.innerText || button.textContent)),
      secretDialogButtonMinHeight: buttons.length
        ? Math.min(...buttons.map((button) => button.getBoundingClientRect().height))
        : null,
      secretDialogVisibleHead: compact.slice(0, 200),
    };
  });
}

// —— 状态定义（before/after 共用同一 fixture + 同一交互路径）——

const STATES = [
  {
    name: "fill-readonly",
    note: "创建对话框填写步（默认只读 12 项作用域，只读单步）",
    setup: async () => {},
  },
  {
    name: "fill-validation",
    note: "填写步校验拦截（名称为空 + 过期天数 0 → 驻留 fill 就地 FieldError）",
    setup: async (dialog) => {
      await dialog.getByLabel("过期天数").fill("0");
      await dialog.getByRole("button", { name: "创建令牌" }).last().click();
      await dialog.getByText("请输入令牌名称").waitFor({ timeout: 5_000 });
      await dialog.getByText("过期天数须为 1–90 的整数").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "fill-write",
    note: "填写步选择写作用域（「部署」预设 → 写权限令牌，after 步骤条动态变 2 步）",
    setup: async (dialog) => {
      await dialog.getByLabel("名称").fill("部署令牌");
      await dialog.getByRole("button", { name: /^部署/ }).click();
      await dialog.getByText("已选 3 / 28").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "fill-write-validation",
    note: "写作用域 + 非法天数点下一步 → 填写步就地报错、不进入确认（after）",
    afterOnly: true,
    setup: async (dialog) => {
      await dialog.getByLabel("名称").fill("部署令牌");
      await dialog.getByLabel("过期天数").fill("0");
      await dialog.getByRole("button", { name: /^部署/ }).click();
      await dialog.getByRole("button", { name: "下一步：确认写权限" }).click();
      await dialog.getByText("过期天数须为 1–90 的整数").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "write-confirm",
    note: "写权限确认步（确认写权限范围：危险 Alert + 摘要 + 上一步/仍要创建）",
    setup: async (dialog) => {
      await dialog.getByLabel("名称").fill("部署令牌");
      await dialog.getByRole("button", { name: /^部署/ }).click();
      if (shotSet === "after") {
        await dialog.getByRole("button", { name: "下一步：确认写权限" }).click();
      } else {
        await dialog.getByRole("button", { name: "创建令牌" }).last().click();
      }
      await dialog.getByText("写权限会改变你的资源").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "write-submitting",
    afterOnly: true,
    delayMs: 5000,
    note: "确认步提交在途（Spinner + 上一步/仍要创建禁用 + 已完成步降级为标签不可回跳）",
    setup: async (dialog) => {
      await dialog.getByLabel("名称").fill("部署令牌");
      await dialog.getByRole("button", { name: /^部署/ }).click();
      await dialog.getByRole("button", { name: "下一步：确认写权限" }).click();
      await dialog.getByRole("button", { name: "仍要创建" }).click();
      await dialog
        .locator('[data-slot="steps-footer"] [data-slot="spinner"]')
        .waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "write-error",
    afterOnly: true,
    failCreate: true,
    note: "确认步创建失败 → 退回填写步并就地显示「创建失败」Alert，草稿保留",
    setup: async (dialog) => {
      await dialog.getByLabel("名称").fill("部署令牌");
      await dialog.getByRole("button", { name: /^部署/ }).click();
      await dialog.getByRole("button", { name: "下一步：确认写权限" }).click();
      await dialog.getByRole("button", { name: "仍要创建" }).click();
      await dialog.getByText("创建失败").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "readonly-submitting",
    afterOnly: true,
    delayMs: 5000,
    note: "只读单步直接创建在途（取消/创建令牌禁用 + Spinner）",
    setup: async (dialog) => {
      await dialog.getByLabel("名称").fill("只读脚本");
      await dialog.getByRole("button", { name: "创建令牌" }).last().click();
      await dialog
        .locator('[data-slot="steps-footer"] [data-slot="spinner"]')
        .waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "secret-shown",
    note: "创建成功 → 一次性明文对话框（令牌已创建：复制 + 仅显示一次 + 校验令牌）",
    setup: async (dialog, page) => {
      await dialog.getByLabel("名称").fill("只读脚本");
      await dialog.getByRole("button", { name: "创建令牌" }).last().click();
      await page.getByRole("dialog", { name: "令牌已创建" }).waitFor({ timeout: 10_000 });
    },
  },
];

const sharedMatrix = [
  {
    viewport: { label: "1440", width: 1440, height: 900 },
    theme: "dark",
    states: [
      "fill-readonly",
      "fill-validation",
      "fill-write",
      "write-confirm",
      "secret-shown",
    ],
  },
  {
    viewport: { label: "1440", width: 1440, height: 900 },
    theme: "light",
    states: ["fill-readonly", "fill-write", "write-confirm", "fill-validation", "secret-shown"],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "dark",
    states: ["fill-readonly", "fill-write", "write-confirm", "fill-validation", "secret-shown"],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "light",
    states: ["fill-readonly", "fill-write", "write-confirm", "fill-validation", "secret-shown"],
  },
];

const beforeMatrix = sharedMatrix;

const afterMatrix = [
  ...sharedMatrix.map((entry) => ({
    ...entry,
    states: [
      ...entry.states,
      ...(entry.viewport.label === "1440" && entry.theme === "dark"
        ? [
            "fill-write-validation",
            "write-submitting",
            "write-error",
            "readonly-submitting",
          ]
        : []),
      ...(entry.viewport.label === "1440" && entry.theme === "light"
        ? ["fill-write-validation", "readonly-submitting", "write-error"]
        : []),
      ...(entry.viewport.label === "390" && entry.theme === "dark"
        ? ["fill-write-validation", "write-submitting", "write-error", "readonly-submitting"]
        : []),
      ...(entry.viewport.label === "390" && entry.theme === "light"
        ? ["fill-write-validation", "readonly-submitting"]
        : []),
    ],
  })),
  {
    viewport: { label: "375", width: 375, height: 667 },
    theme: "dark",
    states: ["fill-readonly", "write-confirm", "fill-write", "secret-shown"],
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
  const viewportLabel = (entry) => `${entry.viewport.width}×${entry.viewport.height}`;

  for (const entry of matrix) {
    for (const stateName of entry.states) {
      const stateDef = STATES.find((state) => state.name === stateName);
      if (!stateDef) continue;
      if (shotSet === "before" && stateDef.afterOnly) continue;
      const context = await browser.newContext({
        viewport: { width: entry.viewport.width, height: entry.viewport.height },
        colorScheme: entry.theme,
        locale: "zh-CN",
        deviceScaleFactor: 1,
      });
      await context.addInitScript((themeValue) => {
        window.localStorage.setItem("theme", themeValue);
      }, entry.theme);
      await context.route(
        "**/api/**",
        mockHandler({ delayMs: stateDef.delayMs, failCreate: stateDef.failCreate }),
      );
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        const dialog = await openCreateDialog(page);
        const isSecret = stateName === "secret-shown";
        await stateDef.setup(dialog, page);
        await waitForStableDialog(page, isSecret ? page.getByRole("dialog", { name: "令牌已创建" }) : dialog);
        const sampled = isSecret
          ? await sampleSecretDialog(page)
          : await sampleDialog(dialog);
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        const overflowOk = overflow.doc <= overflow.win;
        const evidenceFailures = [];
        const dialogOverflowOk = isSecret
          ? sampled.secretDialogOverflowOk === true
          : sampled.dialogOverflowOk === true;
        if (shotSet === "after") {
          if (!overflowOk) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 页面横向溢出 ${overflow.doc}>${overflow.win}`);
          if (!dialogOverflowOk) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 对话框横向溢出`);
          if (!isSecret && sampled.handwrittenStepLabel) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 存在手写步数/旧 stage 文案`);
          if (!isSecret && sampled.progressBarCount > 0) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 出现 progressbar`);
        }
        if (pageErrors.length > 0) failures.push(`${stateName}@${viewportLabel(entry)} pageerror: ${pageErrors[0]}`);
        failures.push(...evidenceFailures);
        const narrow = entry.viewport.width < 768;
        /* 44px 口径：步骤对话框的页脚按钮与已完成步骤触发器（Steps 规格）；一次性明文对话框的全部按钮。
           PermissionPicker 内部既有预设/分组小按钮（24–26px）不在本 change 范围，采样单独记录。 */
        /* OneTimeSecretDialog 本次未改（非 Steps 页脚），其按钮 44px 口径不在本 change 断言内，
           记录实测值供 before/after 对照；步骤对话框按 Steps 规范断言页脚与已完成步触发器 ≥44px。 */
        const touchOk = narrow
          ? isSecret
            ? null
            : (sampled.footerButtonMinHeight ?? 0) >= 44 &&
              (sampled.stepButtonCount === 0 || (sampled.stepButtonMinHeight ?? 0) >= 44)
          : null;
        const fileName = `${stateName}__${entry.viewport.label}__${entry.theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: false });
        entries.push({
          set: shotSet,
          state: stateName,
          path: "/tokens",
          viewport: entry.viewport.label,
          theme: entry.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          touchOk,
          ...sampled,
          note: stateDef.delayMs
            ? `${stateDef.note}（创建 POST mock 延迟 ${stateDef.delayMs}ms）`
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
      page: "/tokens（API 令牌 · 创建访问令牌对话框 Steps 迁移）",
      change: "feat-hive-tokens-steps",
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
