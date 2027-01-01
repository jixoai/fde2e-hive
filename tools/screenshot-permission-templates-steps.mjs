/**
 * /permission-templates 套用流程 · Steps 迁移截图矩阵（change feat-hive-permission-templates-steps）
 *
 * 三处入口：
 * 1) 权限模板页「套用模板」对话框（apply）；
 * 2) 权限模板页「批量套用」对话框（batch）；
 * 3) 客户详情/组织详情共用 `TemplateApplyDialog`（shared；本脚本以客户详情入口采集，同一组件）。
 *
 * 用法（两棵 worktree 各自起 `pnpm --filter @fde2e-hive/web dev -- --port <port>`）：
 *   SHOT_SET=before SCREENSHOT_BASE_URL=http://localhost:15489 node tools/screenshot-permission-templates-steps.mjs  # origin/main 3f3e2293（手写流程）
 *   SHOT_SET=after  SCREENSHOT_BASE_URL=http://localhost:15488 node tools/screenshot-permission-templates-steps.mjs  # 本分支（Steps 三步）
 *
 * 依赖本机 playwright-core / Chrome（不引入仓库依赖；PLAYWRIGHT_CORE_PATH / CHROME_PATH 可覆盖）。
 * 产物落主仓 `.agents/reports/hive/hive-permission-templates-steps/{before,after}/`（SHOT_OUT_DIR 覆盖），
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
  path.join(mainRepoRoot, ".agents/reports/hive/hive-permission-templates-steps");
const outDir = path.join(outRoot, shotSet);
const baseUrl = process.env.SCREENSHOT_BASE_URL ?? "http://localhost:15488";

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

const TEMPLATES = [
  {
    id: "tpl-customer",
    name: "客户默认",
    description: "外部客户默认能力包",
    scope: "external",
    slugs: ["chat.basic", "tunnels:read"],
    builtin: true,
  },
  {
    id: "tpl-seat",
    name: "企业席位",
    description: "企业组织席位基线",
    scope: "both",
    slugs: ["chat.basic", "tunnels:read"],
    builtin: true,
  },
  {
    id: "tpl-internal",
    name: "内部员工默认",
    description: "内部员工默认能力包",
    scope: "internal",
    slugs: ["audit:read"],
    builtin: true,
  },
];

const ACCOUNTS = [
  {
    id: "u1",
    username: "linxiao",
    displayName: "林晓",
    email: "linxiao@users.hive.internal",
    role: null,
    banned: false,
    createdVia: "internal",
    mustChangePassword: false,
    initialPasswordExpiresAt: null,
    createdAt: "2026-12-01T00:00:00.000Z",
    realm: "internal",
    actorKind: "human",
    capabilities: [],
  },
];

const CUSTOMERS = [
  { id: "c1", username: "chenyu", displayName: "陈屿", banned: false, kind: "enterprise", orgCount: 1, createdAt: "2026-12-02T00:00:00.000Z" },
  { id: "c2", username: "suqing", displayName: "苏晴", banned: false, kind: "personal", orgCount: 0, createdAt: "2026-12-03T00:00:00.000Z" },
];

const ORGS = [
  { id: "o1", name: "远山设计", slug: "yuanshan", status: "active", ownerAccountId: "c1", ownerUsername: "chenyu", ownerDisplayName: "陈屿", seatLimit: 5, seatsUsed: 2, memberCount: 2 },
  { id: "o2", name: "栖霞科技", slug: "qixia", status: "active", ownerAccountId: "c2", ownerUsername: "suqing", ownerDisplayName: "苏晴", seatLimit: 10, seatsUsed: 3, memberCount: 3 },
];

const CUSTOMER_DETAIL = {
  customer: CUSTOMERS[0],
  orgs: [{ id: "o1", name: "远山设计", status: "active", role: "owner", memberStatus: "active", isOwner: true }],
  directCapabilities: ["chat.basic"],
  effectiveCapabilities: ["chat.basic", "tunnels:read"],
  appAuthorizations: [],
  contactName: "陈屿",
  contactEmail: "c***@example.com",
  contactPhone: "13800000000",
};

const ORG_DETAIL = {
  org: ORGS[0],
  members: [
    { accountId: "c1", username: "chenyu", displayName: "陈屿", role: "owner", status: "active", joinedAt: "2026-12-01T00:00:00.000Z" },
  ],
  invitations: [],
  grants: [
    { slug: "chat.basic", name: "基础对话", source: "template", templateId: null, appKey: null, grantedAt: "2026-12-01T00:00:00.000Z" },
  ],
  authorizations: [],
};

function json(route, body, status = 200) {
  return route.fulfill({
    status,
    contentType: "application/json",
    body: JSON.stringify(body),
  });
}

function applyResult(over = {}) {
  const { mode = "replace", targetType = "account", targetId = "c1", preview = true, applied = 0 } = over;
  return {
    templateId: "tpl-customer",
    mode,
    preview,
    applied,
    results: [
      {
        targetType,
        targetId,
        added: ["chat.basic"],
        removed: preview ? (targetType === "account" ? ["audit:read"] : []) : [],
        unchanged: preview ? [] : ["chat.basic"],
        skipped: [],
        previewHash: targetType === "account" ? "hash-apply-u1" : "hash-apply-org",
        ...(preview ? {} : { applied: true }),
      },
    ],
  };
}

function batchResult(body, over = {}) {
  const accountIds = Array.isArray(body.accountIds) ? body.accountIds : [];
  const orgIds = Array.isArray(body.orgIds) ? body.orgIds : [];
  const preview = body.dryRun === true;
  const results = [
    ...accountIds.map((id, index) => ({
      targetType: "account",
      targetId: id,
      added: ["chat.basic"],
      removed: index === 0 && preview ? ["audit:read"] : [],
      unchanged: preview ? [] : ["chat.basic"],
      skipped: [],
      previewHash: `hash-batch-u${index + 1}`,
    })),
    ...orgIds.map((id) => ({
      targetType: "org",
      targetId: id,
      added: ["tunnels:read"],
      removed: [],
      unchanged: ["chat.basic"],
      skipped: [],
      previewHash: "hash-batch-org",
    })),
  ].map((item) => ({ ...item, ...(preview ? {} : { applied: true }) }));
  return {
    templateId: "tpl-customer",
    mode: body.mode ?? "replace",
    preview,
    applied: preview ? 0 : results.length,
    results,
    ...over,
  };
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
        capabilities: [],
        primaryEmail: ME.email,
        emails: [],
        sessionAudience: "hive",
      });
    }
    if (pathname === "/api/notifications" || pathname === "/api/notifications/unread") {
      return json(route, { items: [], unread: 0 });
    }
    if (pathname === "/api/admin/permission-templates" && method === "GET") {
      return json(route, { items: TEMPLATES });
    }
    if (pathname === "/api/admin/accounts" && method === "GET") {
      return json(route, { total: ACCOUNTS.length, page: 1, pageSize: 100, items: ACCOUNTS });
    }
    if (pathname === "/api/admin/customers" && method === "GET") {
      return json(route, { total: CUSTOMERS.length, page: 1, pageSize: 100, items: CUSTOMERS });
    }
    if (pathname === "/api/admin/customers/c1" && method === "GET") {
      return json(route, CUSTOMER_DETAIL);
    }
    if (pathname === "/api/admin/orgs" && method === "GET") {
      return json(route, { total: ORGS.length, page: 1, pageSize: 100, items: ORGS });
    }
    if (pathname === "/api/admin/orgs/o1" && method === "GET") {
      return json(route, ORG_DETAIL);
    }
    if (pathname === "/api/admin/apps" && method === "GET") {
      return json(route, { items: [] });
    }
    if (pathname === "/api/admin/permission-templates/tpl-customer/apply" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      if (state.delayMs && body.confirmed) await new Promise((resolve) => setTimeout(resolve, state.delayMs));
      if (body.confirmed && state.conflictConfirm) {
        return json(route, { code: "E_CONFLICT", message: "套用预览已变化，请重新预览确认" }, 409);
      }
      if (body.dryRun) {
        const isOrg = typeof body.orgId === "string" && body.orgId.length > 0;
        return json(route, applyResult({ mode: body.mode ?? "replace", targetType: isOrg ? "org" : "account", targetId: isOrg ? body.orgId : (body.accountIds?.[0] ?? "u1"), preview: true, applied: 0 }));
      }
      return json(route, applyResult({ mode: body.mode ?? "replace", preview: false, applied: 1 }));
    }
    if (pathname === "/api/admin/permission-templates/tpl-customer/batch-apply" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      if (state.delayMs && body.confirmed) await new Promise((resolve) => setTimeout(resolve, state.delayMs));
      if (body.confirmed && state.conflictConfirm) {
        return json(route, { code: "E_CONFLICT", message: "套用预览已变化，请重新预览确认" }, 409);
      }
      return json(route, batchResult(body));
    }
    if (pathname === "/api/admin/customers/c1/template" && method === "POST") {
      const body = JSON.parse(request.postData() ?? "{}");
      if (state.delayMs && body.confirmed) await new Promise((resolve) => setTimeout(resolve, state.delayMs));
      if (body.confirmed && state.conflictConfirm) {
        return json(route, { code: "E_CONFLICT", message: "套用预览已变化，请重新预览确认" }, 409);
      }
      if (body.dryRun) {
        return json(route, {
          templateId: body.templateId,
          mode: body.mode ?? "append",
          preview: true,
          applied: 0,
          results: [
            {
              targetType: "account",
              targetId: "c1",
              added: ["chat.basic"],
              removed: [],
              unchanged: [],
              skipped: [],
              previewHash: "hash-shared-c1",
            },
          ],
        });
      }
      return json(route, {
        templateId: body.templateId,
        mode: body.mode ?? "append",
        preview: false,
        applied: 1,
        results: [
          {
            targetType: "account",
            targetId: "c1",
            added: ["chat.basic"],
            removed: [],
            unchanged: [],
            skipped: [],
            previewHash: "hash-shared-c1",
            applied: true,
          },
        ],
      });
    }
    return json(route, { code: "E_NOT_FOUND", message: `mock 未覆盖 ${method} ${pathname}` }, 404);
  };
}

/** 等最上层 dialog 的几何稳定（data-open 动画 100ms 结束）再采样/截图。 */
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

async function openTemplatePage(page) {
  await page.goto(`${baseUrl}/permission-templates`, { waitUntil: "domcontentloaded" });
  await page.getByRole("heading", { name: "权限模板", level: 1 }).waitFor({ timeout: 15_000 });
  await page.getByText("客户默认").first().waitFor({ timeout: 15_000 });
}

async function openApplyDialog(page) {
  await openTemplatePage(page);
  const trigger = page.getByRole("button", { name: "模板 客户默认 的更多操作" });
  await trigger.click();
  await page.getByRole("menuitem", { name: /套用模板/ }).click();
  const dialog = page.getByRole("dialog", { name: /套用模板「客户默认」/ });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByRole("checkbox", { name: /选择 林晓/ }).waitFor({ timeout: 10_000 });
  return dialog;
}

async function openBatchDialog(page) {
  await openTemplatePage(page);
  await page.getByRole("button", { name: "批量套用" }).click();
  const dialog = page.getByRole("dialog", { name: "批量套用权限模板" });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.getByRole("checkbox", { name: /账号 林晓/ }).waitFor({ timeout: 10_000 });
  return dialog;
}

async function openSharedDialog(page) {
  await page.goto(`${baseUrl}/customers`, { waitUntil: "domcontentloaded" });
  await page.getByRole("heading", { name: "客户列表", level: 1 }).waitFor({ timeout: 15_000 });
  await page.getByText("陈屿").first().waitFor({ timeout: 15_000 });
  await page.getByRole("button", { name: "查看详情" }).first().click();
  const sheet = page.getByRole("dialog", { name: "客户详情" });
  await sheet.waitFor({ timeout: 10_000 });
  await sheet.getByRole("button", { name: "套用模板" }).click();
  const dialog = page.getByRole("dialog", { name: "套用权限模板" });
  await dialog.waitFor({ timeout: 10_000 });
  await dialog.locator("#template-apply-id").waitFor({ timeout: 10_000 });
  return dialog;
}

async function selectNative(page, trigger, optionPattern) {
  await trigger.click();
  const option = page.getByRole("option", { name: optionPattern });
  await option.waitFor({ timeout: 5_000 });
  await option.click();
}

async function fillApplySelection(dialog) {
  await dialog.getByRole("checkbox", { name: /选择 林晓/ }).click();
}

/** 采样对话框内的真实几何/语义，manifest 驱动报告断言（不手写结论）。 */
async function sampleDialog(dialog) {
  return dialog.evaluate((root) => {
    const normalize = (value) => (value ?? "").replace(/\s+/g, " ").trim();
    const text = root.innerText ?? "";
    const compact = normalize(text);
    const dialogEl = root.matches('[role="dialog"]') ? root : root.closest('[role="dialog"]');
    const labelledBy = dialogEl?.getAttribute("aria-labelledby") ?? "";
    const titleEl = labelledBy ? document.getElementById(labelledBy) : null;
    const descriptionEl = root.querySelector('[data-slot="dialog-description"]');
    const descriptionRect = descriptionEl?.getBoundingClientRect();
    const descriptionVisible = descriptionEl
      ? !descriptionEl.classList.contains("sr-only") &&
        (descriptionRect?.width ?? 0) > 1 &&
        (descriptionRect?.height ?? 0) > 1
      : false;
    const stepsRoot = root.querySelector('[data-slot="steps"]');
    const steps = Array.from(root.querySelectorAll('[data-slot="step"]'));
    const directText = (element) =>
      Array.from(element?.childNodes ?? [])
        .filter((node) => node.nodeType === Node.TEXT_NODE)
        .map((node) => node.textContent ?? "")
        .join("")
        .trim();
    const stepTitleOf = (step) =>
      directText(step.querySelector("span.truncate.text-sm")) ||
      normalize(step.querySelector("span.truncate.text-sm")?.textContent);
    const currentStep = steps.find((step) => step.getAttribute("aria-current") === "step");
    const currentStepTitle = currentStep ? stepTitleOf(currentStep) : null;
    const content = root.querySelector('[data-slot="steps-content"]');
    const contentLabelledBy = content?.getAttribute("aria-labelledby") ?? "";
    const contentLabelEl = contentLabelledBy ? document.getElementById(contentLabelledBy) : null;
    const regionName = contentLabelEl ? directText(contentLabelEl) : null;
    const visible = (el) => {
      const rect = el.getBoundingClientRect();
      return rect.width > 1 && rect.height > 1 && window.getComputedStyle(el).visibility !== "hidden";
    };
    const allButtons = Array.from(root.querySelectorAll("button")).filter(visible);
    const allButtonLabels = allButtons.map((button) =>
      normalize(button.getAttribute("aria-label") || button.innerText || button.textContent),
    );
    const footerButtons = Array.from(
      root.querySelectorAll('[data-slot="steps-footer"] button, [data-slot="dialog-footer"] button'),
    ).filter(visible);
    const stepButtons = Array.from(root.querySelectorAll('[data-slot="step"] button')).filter(visible);
    const minHeight = (buttons) => {
      if (buttons.length === 0) return null;
      return Math.min(...buttons.map((button) => button.getBoundingClientRect().height));
    };
    const isPreviewButton = (label) => /^(预览差异|预览变更|预览中…)$/.test(label);
    const isConfirmButton = (label) => /^确认写入（\d+）$/.test(label) || label === "确认套用";
    const previewConfirmSameScreen =
      allButtonLabels.some(isPreviewButton) && allButtonLabels.some(isConfirmButton);
    const dialogContent = dialogEl?.matches('[data-slot="dialog-content"]')
      ? dialogEl
      : dialogEl?.querySelector('[data-slot="dialog-content"]') ?? dialogEl;
    const diffBadgeTexts = Array.from(root.querySelectorAll('[data-slot="badge"]'))
      .map((badge) => normalize(badge.textContent))
      .filter((label) => /^(新增|回收|跳过|不变|已写入|未写入)\s*\d*$/.test(label));
    return {
      dialogTitle: titleEl ? normalize(titleEl.textContent) : null,
      dialogDescription: descriptionEl ? normalize(descriptionEl.textContent) : null,
      descriptionVisible,
      dialogOverflowOk: dialogEl ? dialogEl.scrollWidth <= dialogEl.clientWidth + 1 : false,
      stepCount: steps.length,
      stepsVariant: stepsRoot ? stepsRoot.getAttribute("data-variant") : null,
      progressCount: root.querySelectorAll('[data-slot="progress"]').length,
      handwrittenStepLabel: /第\s*[一二三1-3]\s*步|\d+\s*\/\s*3/.test(compact),
      previewConfirmSameScreen,
      stepTitles: steps.map(stepTitleOf),
      currentStepTitle,
      regionName,
      stepNavLabel: root.querySelector("nav")?.getAttribute("aria-label") ?? null,
      stepStatuses: steps.map((step) => ({
        id: step.getAttribute("data-step"),
        status: step.getAttribute("data-status"),
        ariaCurrent: step.getAttribute("aria-current"),
        title: stepTitleOf(step),
      })),
      stepsContentClass: content?.className ?? null,
      dialogContentClass: dialogContent?.className ?? null,
      stepButtonCount: stepButtons.length,
      stepButtonMinHeight: minHeight(stepButtons),
      footerButtonCount: footerButtons.length,
      footerButtons: footerButtons.map((button) => ({
        label: normalize(button.innerText || button.textContent),
        disabled: button.disabled === true,
      })),
      footerButtonMinHeight: minHeight(footerButtons),
      allButtonCount: allButtons.length,
      allButtonLabels,
      allButtonMinHeight: minHeight(allButtons),
      previewHashVisible: /预览标识：/.test(compact),
      previewResultVisible: /预览结果|逐项结果|差异预览/.test(compact),
      alerts: Array.from(root.querySelectorAll('[role="alert"]')).map((alert) =>
        normalize(alert.innerText || alert.textContent),
      ),
      diffBadgeTexts,
      hasSharedTemplateField: Boolean(root.querySelector("#template-apply-id")),
      hasBatchTemplateField: Boolean(root.querySelector("#tpl-batch-template")),
      hasApplySearchField: Boolean(root.querySelector("#tpl-apply-search")),
      hasApplyOrgField: Boolean(root.querySelector("#tpl-apply-org")),
      visibleContentHead: compact.slice(0, 180),
    };
  });
}

// —— 状态定义（before/after 共用同一 fixture + 同一交互路径）——

const states = [
  {
    name: "apply-select",
    kind: "apply",
    note: "权限模板页「套用模板」对话框打开（选目标与方式）",
    setup: async () => {},
  },
  {
    name: "apply-preview",
    kind: "apply",
    note: "选择账号并点「预览差异」→ 预览差异（dryRun）结果",
    setup: async (dialog) => {
      await fillApplySelection(dialog);
      await dialog.getByRole("button", { name: "预览差异" }).click();
      await dialog.getByText("预览标识：").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "apply-confirm",
    kind: "apply",
    afterOnly: true,
    note: "进入「确认写入」步（摘要 + 差异 + 确认写入（1））",
    setup: async (dialog) => {
      await fillApplySelection(dialog);
      await dialog.getByRole("button", { name: "预览差异" }).click();
      await dialog.getByText("预览标识：").waitFor({ timeout: 5_000 });
      await dialog.getByRole("button", { name: /下一步：确认写入/ }).click();
      await dialog.getByRole("button", { name: /确认写入（1）/ }).waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "apply-stale",
    kind: "apply",
    conflictConfirm: true,
    note: "确认时 409（预览已变化）→ 提示重新预览并禁用确认",
    setup: async (dialog, page) => {
      await fillApplySelection(dialog);
      await dialog.getByRole("button", { name: "预览差异" }).click();
      await dialog.getByText("预览标识：").waitFor({ timeout: 5_000 });
      if (shotSet === "after") {
        await dialog.getByRole("button", { name: /下一步：确认写入/ }).click();
      }
      await dialog.getByRole("button", { name: /确认写入（1）/ }).click();
      await dialog.getByText("授权已变化，需要重新预览").waitFor({ timeout: 5_000 });
      await page.waitForTimeout(120);
    },
  },
  {
    name: "apply-submitting",
    kind: "apply",
    afterOnly: true,
    delayMs: 5000,
    note: "确认写入在途：Spinner + 页脚禁用 + 步骤条不可回跳",
    setup: async (dialog) => {
      await fillApplySelection(dialog);
      await dialog.getByRole("button", { name: "预览差异" }).click();
      await dialog.getByText("预览标识：").waitFor({ timeout: 5_000 });
      await dialog.getByRole("button", { name: /下一步：确认写入/ }).click();
      await dialog.getByRole("button", { name: /确认写入（1）/ }).click();
      await dialog.locator('[data-slot="steps-footer"] [data-slot="spinner"]').waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "batch-select",
    kind: "batch",
    note: "权限模板页「批量套用」对话框打开（选模板与目标）",
    setup: async () => {},
  },
  {
    name: "batch-preview",
    kind: "batch",
    note: "勾选账号 + 组织并点「预览差异」→ 逐项结果",
    setup: async (dialog) => {
      await dialog.getByRole("checkbox", { name: /账号 林晓/ }).click();
      await dialog.getByRole("checkbox", { name: /组织 远山设计/ }).click();
      await dialog.getByRole("button", { name: "预览差异" }).click();
      await dialog.getByRole("checkbox", { name: /账号 林晓/ }).waitFor({ state: "detached", timeout: 5_000 }).catch(() => undefined);
      await dialog.getByText("逐项结果").waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "batch-confirm",
    kind: "batch",
    afterOnly: true,
    note: "进入「确认写入」步（目标摘要 + 逐项差异 + 确认写入（2））",
    setup: async (dialog) => {
      await dialog.getByRole("checkbox", { name: /账号 林晓/ }).click();
      await dialog.getByRole("checkbox", { name: /组织 远山设计/ }).click();
      await dialog.getByRole("button", { name: "预览差异" }).click();
      await dialog.getByText("逐项结果").waitFor({ timeout: 5_000 });
      await dialog.getByRole("button", { name: /下一步：确认写入/ }).click();
      await dialog.getByRole("button", { name: /确认写入（2）/ }).waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "shared-select",
    kind: "shared",
    note: "客户详情 →「套用模板」对话框打开（选模板与方式）",
    setup: async () => {},
  },
  {
    name: "shared-preview",
    kind: "shared",
    note: "选择「客户默认」模板并点「预览变更」→ 预览结果",
    setup: async (dialog, page) => {
      await selectNative(page, dialog.locator("#template-apply-id"), /客户默认/);
      await dialog.getByRole("button", { name: /预览变更/ }).click();
      await dialog.getByText(/预览结果/).waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "shared-confirm",
    kind: "shared",
    afterOnly: true,
    note: "进入「确认套用」步（摘要 + 差异 + 确认套用）",
    setup: async (dialog, page) => {
      await selectNative(page, dialog.locator("#template-apply-id"), /客户默认/);
      await dialog.getByRole("button", { name: /预览变更/ }).click();
      await dialog.getByText(/预览结果/).waitFor({ timeout: 5_000 });
      await dialog.getByRole("button", { name: /下一步：确认套用/ }).click();
      await dialog.getByRole("button", { name: /^确认套用$/ }).waitFor({ timeout: 5_000 });
    },
  },
  {
    name: "shared-stale",
    kind: "shared",
    conflictConfirm: true,
    note: "确认时 409（previewHash 不一致）→ 错误就地展示、旧预览清空、需重新预览",
    setup: async (dialog, page) => {
      await selectNative(page, dialog.locator("#template-apply-id"), /客户默认/);
      await dialog.getByRole("button", { name: /预览变更/ }).click();
      await dialog.getByText(/预览结果/).waitFor({ timeout: 5_000 });
      if (shotSet === "after") {
        await dialog.getByRole("button", { name: /下一步：确认套用/ }).click();
      }
      await dialog.getByRole("button", { name: /^确认套用$/ }).click();
      await dialog.getByText("套用预览已变化，请重新预览确认").waitFor({ timeout: 5_000 });
      await page.waitForTimeout(120);
    },
  },
];

const sharedMatrix = [
  {
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "dark",
    states: [
      "apply-select",
      "apply-preview",
      "apply-stale",
      "batch-select",
      "batch-preview",
      "shared-select",
      "shared-preview",
      "shared-stale",
    ],
  },
  {
    viewport: { label: "1440", width: 1440, height: 1000 },
    theme: "light",
    states: ["apply-select", "apply-preview", "batch-preview", "shared-preview"],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "dark",
    states: [
      "apply-select",
      "apply-preview",
      "apply-stale",
      "batch-select",
      "batch-preview",
      "shared-select",
      "shared-preview",
    ],
  },
  {
    viewport: { label: "390", width: 390, height: 844 },
    theme: "light",
    states: ["apply-select", "apply-preview", "batch-preview", "shared-preview"],
  },
];

const beforeMatrix = sharedMatrix;

const afterMatrix = [
  ...sharedMatrix.map((entry) => ({
    ...entry,
    states: [
      ...entry.states,
      ...(entry.viewport.label === "1440" && entry.theme === "dark"
        ? ["apply-confirm", "apply-submitting", "batch-confirm", "shared-confirm"]
        : []),
      ...(entry.viewport.label === "1440" && entry.theme === "light" ? ["apply-confirm", "shared-confirm"] : []),
      ...(entry.viewport.label === "390" && entry.theme === "dark"
        ? ["apply-confirm", "apply-submitting", "batch-confirm", "shared-confirm"]
        : []),
      ...(entry.viewport.label === "390" && entry.theme === "light" ? ["apply-confirm", "shared-confirm"] : []),
    ],
  })),
  {
    viewport: { label: "375", width: 375, height: 667 },
    theme: "dark",
    states: ["apply-select", "apply-preview", "apply-confirm", "batch-preview", "shared-preview"],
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
      await context.route("**/api/**", mockHandler({ delayMs: stateDef.delayMs, conflictConfirm: stateDef.conflictConfirm }));
      const page = await context.newPage();
      const pageErrors = [];
      page.on("pageerror", (error) => pageErrors.push(String(error)));
      try {
        let dialog;
        if (stateDef.kind === "apply") dialog = await openApplyDialog(page);
        else if (stateDef.kind === "batch") dialog = await openBatchDialog(page);
        else dialog = await openSharedDialog(page);
        await stateDef.setup(dialog, page);
        await waitForStableDialog(page, dialog);
        const sampled = await sampleDialog(dialog);
        const overflow = await page.evaluate(() => ({
          doc: document.documentElement.scrollWidth,
          win: window.innerWidth,
        }));
        const overflowOk = overflow.doc <= overflow.win;
        const evidenceFailures = [];
        if (shotSet === "after") {
          if (!overflowOk) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 页面横向溢出 ${overflow.doc}>${overflow.win}`);
          if (!sampled.dialogOverflowOk) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 对话框横向溢出`);
          if (sampled.handwrittenStepLabel) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 存在手写步数文案`);
          if (sampled.previewConfirmSameScreen) evidenceFailures.push(`${stateName}@${viewportLabel(entry)} 预览与确认按钮同屏`);
        }
        if (pageErrors.length > 0) failures.push(`${stateName}@${viewportLabel(entry)} pageerror: ${pageErrors[0]}`);
        failures.push(...evidenceFailures);
        const narrow = entry.viewport.width < 768;
        const touchOk = narrow
          ? sampled.allButtonCount > 0 && (sampled.allButtonMinHeight ?? 0) >= 44
          : null;
        const fileName = `${stateName}__${entry.viewport.label}__${entry.theme}.png`;
        await page.screenshot({ path: path.join(outDir, fileName), fullPage: false });
        entries.push({
          set: shotSet,
          state: stateName,
          kind: stateDef.kind,
          path: "/permission-templates",
          viewport: entry.viewport.label,
          theme: entry.theme,
          file: `${shotSet}/${fileName}`,
          overflowOk,
          pageErrors,
          touchOk,
          ...sampled,
          note: stateDef.delayMs
            ? `${stateDef.note}（确认 POST mock 延迟 ${stateDef.delayMs}ms）`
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
      page: "/permission-templates（管理面 · 权限模板套用流程：套用/批量套用/客户组织共用套用对话框）",
      change: "feat-hive-permission-templates-steps",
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
