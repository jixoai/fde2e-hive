// Real Passkey E2E against the local Hive API + Vite web using Chromium's
// virtual authenticator (CDP WebAuthn domain). Captures register → list →
// rename → logout → passkey login screenshots and prints assertions.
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

// Register a passkey with an explicit name.
await page.getByLabel("新通行密钥名称（可选）").fill("E2E 虚拟认证器");
await page.getByRole("button", { name: /添加通行密钥/ }).click();
await page.getByText("已添加通行密钥，下次登录可直接使用").waitFor({ timeout: 15000 });
await page.waitForTimeout(600);
await page.screenshot({ path: join(shotsDir, "07-passkey-registered-1440.png") });
console.log("PASS register + list");

// Rename inline.
const credItem = page.getByText("E2E 虚拟认证器").first();
await credItem.scrollIntoViewIfNeeded();
const renameBtn = page.getByRole("button", { name: /重命名 E2E 虚拟认证器/ });
await renameBtn.click();
const renameInput = page.getByLabel(/重命名/).or(page.locator('input[value="E2E 虚拟认证器"]')).first();
await renameInput.fill("E2E 已重命名");
await page.getByRole("button", { name: /保存/ }).first().click();
await page.getByText("已重命名通行密钥").waitFor({ timeout: 10000 });
await page.waitForTimeout(400);
await page.screenshot({ path: join(shotsDir, "08-passkey-renamed-1440.png") });
console.log("PASS rename");

// Logout and sign in with the passkey (discoverable login from /login).
await page.goto(`${BASE}/logout`, { waitUntil: "networkidle" }).catch(() => {});
await ctx.clearCookies();
await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await page.getByRole("button", { name: /使用通行密钥登录/ }).click();
await page.waitForURL((u) => !u.pathname.startsWith("/login"), { timeout: 15000 });
await page.waitForTimeout(800);
await page.screenshot({ path: join(shotsDir, "09-passkey-logged-in-1440.png") });
const me = await page.evaluate(async () => {
  const r = await fetch("/api/auth/me", { credentials: "include" });
  return r.ok ? r.json() : { status: r.status };
});
assert.equal(me.account?.username, USER, "passkey login must resolve to the admin account");
console.log("PASS passkey login -> /", page.url());

// Verify the credential list reflects lastUsedAt after the passkey login.
await page.goto(`${BASE}/account`, { waitUntil: "networkidle" });
await page.waitForTimeout(600);
const acctText = await page.locator("main").innerText();
assert.ok(acctText.includes("E2E 已重命名"), "credential name must appear after passkey login");
assert.ok(acctText.includes("最近使用"), "lastUsedAt must be shown after passkey login");
await page.screenshot({ path: join(shotsDir, "10-passkey-used-after-login-1440.png") });
console.log("PASS lastUsedAt after passkey login");

// Mobile view of the populated passkey card.
await page.setViewportSize({ width: 390, height: 844 });
await page.waitForTimeout(500);
await page.getByText("E2E 已重命名").first().scrollIntoViewIfNeeded();
await page.screenshot({ path: join(shotsDir, "11-passkey-list-mobile-390.png") });
console.log("PASS mobile populated card");

await browser.close();
console.log("ALL PASSKEY E2E STEPS PASSED");
