// Real Passkey E2E against the local Hive API + Vite web using Chromium's
// virtual authenticator (CDP WebAuthn domain). Captures register → list →
// rename → delete dialog → logout → passkey login screenshots, plus the
// Passkey login button's unsupported/busy/error states, and asserts each step.
import { createRequire } from "node:module";
import { mkdirSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";
import assert from "node:assert/strict";

const here = dirname(fileURLToPath(import.meta.url));
const shotsDir = join(here, "shots");
mkdirSync(shotsDir, { recursive: true });
const require = createRequire("/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/package.json");
const { chromium } = require("playwright-core");

const BASE = process.env.HIVE_WEB_URL ?? "http://localhost:15434";
const USER = process.env.LOCAL_ADMIN_USER ?? "localadmin";
const PASS = process.env.LOCAL_ADMIN_PASS ?? "local-admin-pass-12345";
const CHROME = "/Users/admin/Library/Caches/ms-playwright/chromium_headless_shell-1259/chrome-headless-shell-mac-arm64/chrome-headless-shell";

const browser = await chromium.launch({ executablePath: CHROME, headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });

async function shot(page, name) {
  await page.screenshot({ path: join(shotsDir, name) });
  console.log("shot", name);
}

// --- Passkey login button states (unsupported / busy / error) ---
{
  const unsupportedCtx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await unsupportedCtx.addInitScript(() => {
    delete window.PublicKeyCredential;
  });
  const page = await unsupportedCtx.newPage();
  await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
  await page.waitForTimeout(400);
  const btn = page.getByRole("button", { name: /使用通行密钥登录/ });
  assert.equal(await btn.isDisabled(), true, "unsupported browser must disable the passkey button");
  const hint = await page.locator("#passkey-login-hint").innerText();
  assert.ok(hint.includes("不支持"), `unsupported hint should explain why, got: ${hint}`);
  await page.locator("#passkey-login-hint").scrollIntoViewIfNeeded();
  await shot(page, "12-passkey-unsupported-1440.png");
  console.log("PASS passkey button unsupported state");
  await unsupportedCtx.close();
}

{
  const busyCtx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  await busyCtx.addInitScript(() => {
    // Simulate a browser prompt that stays open (user hasn't touched authenticator).
    const original = navigator.credentials?.get?.bind(navigator.credentials);
    if (navigator.credentials) {
      navigator.credentials.get = () => new Promise(() => {});
    }
    void original;
  });
  const page = await busyCtx.newPage();
  await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
  await page.waitForTimeout(300);
  const btn = page.getByRole("button", { name: /使用通行密钥登录/ });
  await btn.click();
  await page.waitForTimeout(500);
  assert.equal(await btn.isDisabled(), true, "busy button must be disabled while ceremony pending");
  await shot(page, "13-passkey-busy-1440.png");
  console.log("PASS passkey button busy state");
  await busyCtx.close();
}

{
  const errCtx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
  const page = await errCtx.newPage();
  await page.route("**/api/auth/webauthn/login/begin", (route) =>
    route.fulfill({ status: 503, contentType: "application/json", body: JSON.stringify({ code: "E_UNAVAILABLE", message: "Passkey 登录未启用" }) }),
  );
  await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
  await page.waitForTimeout(300);
  await page.getByRole("button", { name: /使用通行密钥登录/ }).click();
  await page.getByText(/Passkey 登录未启用/).first().waitFor({ timeout: 8000 });
  await shot(page, "14-passkey-error-1440.png");
  console.log("PASS passkey button error state");
  await errCtx.close();
}

// --- Real flow: register → list → rename → delete dialog → login ---
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await ctx.newPage();
const cdp = await ctx.newCDPSession(page);
await cdp.send("WebAuthn.enable");
const { authenticatorId } = await cdp.send("WebAuthn.addVirtualAuthenticator", {
  options: {
    protocol: "ctap2",
    transport: "internal",
    hasResidentKey: true,
    hasUserVerification: true,
    isUserVerified: true,
    automaticPresenceSimulation: true,
  },
});
console.log("virtual authenticator:", authenticatorId);

await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await page.getByRole("tab", { name: /企业账号/ }).click();
await page.getByLabel(/用户名或邮箱/).fill(USER);
await page.getByLabel(/密码/).fill(PASS);
await page.getByRole("button", { name: /^登录$/ }).click();
await page.waitForURL((u) => !u.pathname.startsWith("/login"), { timeout: 15000 });
await page.goto(`${BASE}/account`, { waitUntil: "networkidle" });
await page.waitForTimeout(600);
await page.getByText("通行密钥", { exact: true }).first().scrollIntoViewIfNeeded();

// Register a passkey with an explicit name.
await page.getByLabel("新通行密钥名称（可选）").fill("E2E 虚拟认证器");
await page.getByRole("button", { name: /添加通行密钥/ }).click();
await page.getByRole("button", { name: /删除 E2E 虚拟认证器/ }).first().waitFor({ timeout: 15000 });
await page.waitForTimeout(600);
const listBox = page.getByRole("region", { name: "" }).first();
void listBox;
await page.getByRole("button", { name: /删除 E2E 虚拟认证器/ }).first().scrollIntoViewIfNeeded();
await page.waitForTimeout(300);
await shot(page, "07-passkey-registered-1440.png");
console.log("PASS register + list");

// Rename inline.
await page.getByRole("button", { name: /重命名 E2E 虚拟认证器/ }).first().click();
const renameInput = page.getByLabel(/重命名 E2E 虚拟认证器/);
await renameInput.fill("E2E 已重命名");
await page.getByRole("button", { name: /^保存$/ }).click();
await page.getByRole("button", { name: /删除 E2E 已重命名/ }).first().waitFor({ timeout: 10000 });
await page.waitForTimeout(500);
await page.getByRole("button", { name: /删除 E2E 已重命名/ }).first().scrollIntoViewIfNeeded();
await shot(page, "08-passkey-renamed-1440.png");
console.log("PASS rename");

// Delete dialog (cancel, do not remove yet).
// Dismiss the rename toast before opening the dialog so the screenshot is clean.
await page.waitForTimeout(4500);
await page.getByRole("button", { name: /删除 E2E 已重命名/ }).first().click();
await page.getByRole("alertdialog").waitFor({ timeout: 5000 });
await page.waitForTimeout(300);
await shot(page, "15-passkey-delete-dialog-1440.png");
await page.getByRole("alertdialog").getByRole("button", { name: /^取消$/ }).click();
await page.waitForTimeout(300);
console.log("PASS delete dialog");

// Logout and sign in with the passkey (discoverable login from /login).
await ctx.clearCookies();
await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await page.getByRole("button", { name: /使用通行密钥登录/ }).click();
await page.waitForURL((u) => !u.pathname.startsWith("/login"), { timeout: 15000 });
await page.waitForTimeout(800);
await shot(page, "09-passkey-logged-in-1440.png");
const me = await page.evaluate(async () => {
  const r = await fetch("/api/auth/me", { credentials: "include" });
  return r.ok ? r.json() : { status: r.status };
});
assert.equal(me.account?.username, USER, "passkey login must resolve to the admin account");
console.log("PASS passkey login -> /", page.url());

// Verify the credential list reflects lastUsedAt after the passkey login.
await page.goto(`${BASE}/account`, { waitUntil: "networkidle" });
await page.waitForTimeout(800);
const acctText = await page.locator("main").innerText();
assert.ok(acctText.includes("E2E 已重命名"), "credential name must appear after passkey login");
assert.ok(acctText.includes("最近使用"), "lastUsedAt must be shown after passkey login");
await page.getByRole("button", { name: /删除 E2E 已重命名/ }).first().scrollIntoViewIfNeeded();
await page.waitForTimeout(300);
await shot(page, "10-passkey-used-after-login-1440.png");
console.log("PASS lastUsedAt after passkey login");

// Mobile view of the populated passkey card (scroll the credential row into view).
await page.setViewportSize({ width: 390, height: 844 });
await page.waitForTimeout(500);
await page.getByRole("button", { name: /删除 E2E 已重命名/ }).first().scrollIntoViewIfNeeded();
await page.waitForTimeout(300);
await shot(page, "11-passkey-list-mobile-390.png");
console.log("PASS mobile populated card");

await browser.close();
console.log("ALL PASSKEY E2E STEPS PASSED");
