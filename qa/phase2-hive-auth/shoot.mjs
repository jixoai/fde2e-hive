// Capture Phase 2 (dual-mode login / Passkey / chat model config) screenshots.
// Run from repo root: NODE_PATH=/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/node_modules node qa/phase2-hive-auth/shoot.mjs
import { createRequire } from "node:module";
import { mkdirSync } from "node:fs";
const require = createRequire("/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/package.json");
const { chromium } = require("playwright-core");
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const shotsDir = join(here, "shots");
mkdirSync(shotsDir, { recursive: true });
const BASE = process.env.HIVE_WEB_URL ?? "http://localhost:15434";
const USER = process.env.LOCAL_ADMIN_USER ?? "localadmin";
const PASS = process.env.LOCAL_ADMIN_PASS ?? "local-admin-pass-12345";
const CHROME = "/Users/admin/Library/Caches/ms-playwright/chromium_headless_shell-1259/chrome-headless-shell-mac-arm64/chrome-headless-shell";

const browser = await chromium.launch({
  executablePath: CHROME,
  headless: true,
  args: ["--no-sandbox", "--disable-dev-shm-usage"],
});

async function shot(page, name) {
  await page.screenshot({ path: join(shotsDir, name), fullPage: false });
  console.log("shot", name);
}

// --- 1) Anonymous login page: dual-mode tabs + passkey button ---
const anonCtx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const anon = await anonCtx.newPage();
await anon.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await anon.waitForTimeout(500);
await shot(anon, "01-login-user-mode-1440.png");
await anon.getByRole("tab", { name: /企业账号/ }).click();
await anon.waitForTimeout(300);
await shot(anon, "02-login-enterprise-mode-1440.png");
await anon.setViewportSize({ width: 390, height: 844 });
await anon.waitForTimeout(300);
await shot(anon, "03-login-mobile-390.png");
await anonCtx.close();

// --- 2) Authenticated admin: /account passkey card empty + /apps/chat ---
const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await ctx.newPage();
await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await page.getByRole("tab", { name: /企业账号/ }).click();
await page.getByLabel(/用户名或邮箱/).fill(USER);
await page.getByLabel(/密码/).fill(PASS);
await page.getByRole("button", { name: /^登录$/ }).click();
await page.waitForURL((u) => !u.pathname.startsWith("/login"), { timeout: 15000 }).catch(() => {});
await page.waitForTimeout(1000);
await page.goto(`${BASE}/account`, { waitUntil: "networkidle" });
await page.waitForTimeout(800);
const passkeyCard = page.getByText("通行密钥", { exact: false }).first();
await passkeyCard.scrollIntoViewIfNeeded().catch(() => {});
await page.waitForTimeout(400);
await shot(page, "04-account-passkey-empty-1440.png");
await page.setViewportSize({ width: 390, height: 844 });
await page.waitForTimeout(400);
await shot(page, "05-account-passkey-mobile-390.png");
await page.setViewportSize({ width: 1440, height: 900 });
await page.goto(`${BASE}/apps/chat`, { waitUntil: "networkidle" });
await page.waitForTimeout(800);
await shot(page, "06-apps-chat-config-1440.png");
await page.evaluate(() => window.scrollTo({ top: document.body.scrollHeight, behavior: "instant" }));
await page.waitForTimeout(400);
await shot(page, "06b-apps-chat-config-bottom-1440.png");
await ctx.close();
await browser.close();
console.log("done");
