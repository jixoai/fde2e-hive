// Capture production screenshots after the Phase 2 deploy. Never prints
// secrets; reads the admin credential from the local 0600 env file only to
// fill the login form (the password is never written to disk here).
// Usage (repo root): HIVE_ENV_FILE=../../fde2e-hive-v0/.env node qa/phase2-hive-auth/prod-capture.mjs
import { createRequire } from "node:module";
import { mkdirSync, readFileSync } from "node:fs";
import { dirname, join } from "node:path";
import { fileURLToPath } from "node:url";

const here = dirname(fileURLToPath(import.meta.url));
const shotsDir = join(here, "shots");
mkdirSync(shotsDir, { recursive: true });
const require = createRequire("/Users/admin/Development/GitHub/jixoai/open-intelligent-nsh/package.json");
const { chromium } = require("playwright-core");

const BASE = process.env.HIVE_WEB_URL ?? "https://hive.fde2e.com";
const ENV_FILE = process.env.HIVE_ENV_FILE ?? "/Users/admin/Development/GitHub/jixoai/fde2e/fde2e-hive-v0/.env";
const env = {};
for (const line of readFileSync(ENV_FILE, "utf8").split("\n")) {
  const t = line.trim();
  if (!t || t.startsWith("#") || !t.includes("=")) continue;
  const i = t.indexOf("=");
  env[t.slice(0, i).trim()] = t.slice(i + 1).trim().replace(/^["']|["']$/g, "");
}
const USER = env.HIVE_ADMIN_USERNAME;
const PASS = env.HIVE_ADMIN_PASSWORD;
const CHROME = "/Users/admin/Library/Caches/ms-playwright/chromium_headless_shell-1259/chrome-headless-shell-mac-arm64/chrome-headless-shell";

const browser = await chromium.launch({ executablePath: CHROME, headless: true, args: ["--no-sandbox", "--disable-dev-shm-usage"] });
const anonCtx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const anon = await anonCtx.newPage();
await anon.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await anon.waitForTimeout(800);
await anon.screenshot({ path: join(shotsDir, "prod-01-login-user-mode-1440.png") });
await anon.getByRole("tab", { name: /企业账号/ }).click();
await anon.waitForTimeout(400);
await anon.screenshot({ path: join(shotsDir, "prod-02-login-enterprise-mode-1440.png") });
await anon.setViewportSize({ width: 390, height: 844 });
await anon.waitForTimeout(400);
await anon.screenshot({ path: join(shotsDir, "prod-03-login-mobile-390.png") });
await anonCtx.close();

const ctx = await browser.newContext({ viewport: { width: 1440, height: 900 } });
const page = await ctx.newPage();
await page.goto(`${BASE}/login`, { waitUntil: "networkidle" });
await page.getByRole("tab", { name: /企业账号/ }).click();
await page.getByLabel(/用户名或邮箱/).fill(USER);
await page.getByLabel(/密码/).fill(PASS);
await page.getByRole("button", { name: /^登录$/ }).click();
await page.waitForURL((u) => !u.pathname.startsWith("/login"), { timeout: 20000 });
await page.goto(`${BASE}/account`, { waitUntil: "networkidle" });
await page.waitForTimeout(1000);
await page.screenshot({ path: join(shotsDir, "prod-04-account-1440.png") });
await page.goto(`${BASE}/apps/chat`, { waitUntil: "networkidle" });
await page.waitForTimeout(1000);
await page.screenshot({ path: join(shotsDir, "prod-05-apps-chat-1440.png"), fullPage: false });
await page.goto(`${BASE}/apps/magpie`, { waitUntil: "networkidle" });
await page.waitForTimeout(1000);
await page.screenshot({ path: join(shotsDir, "prod-06-apps-magpie-1440.png") });
await ctx.close();
await browser.close();
console.log("prod capture done");
