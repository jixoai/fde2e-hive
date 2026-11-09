/**
 * tunnel-worker-service 端到端本地实证（§8）。
 *
 * 链路：hive 创建通道 → site.worker channel 路由 → frps vhost → frpc → echo。
 * 断言：200 回显 / 吊销 404 / active 配额 409 / daily 配额 409 / 审计行。
 *
 * 用法：node deploy/tunnel/e2e/run-e2e.mjs
 * 多会话并行时用 env 覆盖回环端口/库名（默认值保持单机文档口径）：
 *   E2E_API_PORT / E2E_SITE_PORT / E2E_TUNNEL_PORT /
 *   E2E_FRPS_CONTROL_PORT / E2E_FRPS_VHOST_PORT / E2E_FRPS_DASHBOARD_PORT / E2E_TUNNEL_DB
 * 依赖：hive-dev-db（postgres 容器）、docker compose、本仓 pnpm workspace。
 * 清理：docker compose down -v、子进程、E2E 独立库；保留 hive-dev-db。
 */
import { spawn, execFileSync } from "node:child_process";
import { mkdir, rm, writeFile } from "node:fs/promises";
import { randomBytes } from "node:crypto";
import { request as httpRequest } from "node:http";
import path from "node:path";
import { fileURLToPath } from "node:url";

const here = path.dirname(fileURLToPath(import.meta.url));
const repoRoot = path.resolve(here, "../../..");
const runtimeDir = path.join(here, "runtime");
const composeFile = path.join(here, "docker-compose.yml");
const reportDir = path.join(repoRoot, ".agents/reports/hive/tunnel-worker/e2e");

function portEnv(name, fallback) {
  const raw = process.env[name]?.trim();
  if (!raw) return fallback;
  const value = Number(raw);
  if (!Number.isInteger(value) || value < 1 || value > 65_535) {
    throw new Error(`${name} 端口非法：${raw}`);
  }
  return value;
}

const API_PORT = portEnv("E2E_API_PORT", 15433);
const SITE_PORT = portEnv("E2E_SITE_PORT", 15440);
const TUNNEL_PORT = portEnv("E2E_TUNNEL_PORT", 15470);
const FRPS_CONTROL_PORT = portEnv("E2E_FRPS_CONTROL_PORT", 17000);
const FRPS_VHOST_PORT = portEnv("E2E_FRPS_VHOST_PORT", 18080);
const FRPS_DASHBOARD_PORT = portEnv("E2E_FRPS_DASHBOARD_PORT", 17001);

const DB_NAME = process.env.E2E_TUNNEL_DB?.trim() || "hive_e2e_tunnel";
if (!/^[A-Za-z0-9_]+$/.test(DB_NAME)) throw new Error(`E2E_TUNNEL_DB 库名非法：${DB_NAME}`);
const DB_URL = `postgres://hive:hive@127.0.0.1:15432/${DB_NAME}`;
const API = `http://127.0.0.1:${API_PORT}`;
const SITE = `http://127.0.0.1:${SITE_PORT}`;
const TUNNEL = `http://127.0.0.1:${TUNNEL_PORT}`;
const USERNAME = "e2euser";
const PASSWORD = `E2e!${randomBytes(8).toString("hex")}`;
const HOSTNAME = `app-${USERNAME}.site.fde2e.com`;

const SERVICE_SECRET = randomBytes(32).toString("base64url");
const TUNNEL_SERVICE_SECRET = randomBytes(32).toString("base64url");
const AUTH_SECRET = randomBytes(32).toString("base64url");
const FRPS_PLUGIN_SECRET = randomBytes(24).toString("hex");
const FRPS_ADMIN_PASSWORD = randomBytes(12).toString("hex");

const steps = [];
const children = [];
let cookie = "";
let appChannelId = "";

function log(message) {
  console.log(`[e2e] ${message}`);
}

function step(name, status, detail = "") {
  steps.push({ name, status, detail });
  log(`${status === "PASS" ? "PASS" : "FAIL"} ${name}${detail ? ` — ${detail}` : ""}`);
}

function psql(sql, db = "hive") {
  return execFileSync(
    "docker",
    ["exec", "hive-dev-db", "psql", "-U", "hive", "-d", db, "-tAc", sql],
    { encoding: "utf8" },
  ).trim();
}

async function runCommand(label, command, args, options = {}) {
  return await new Promise((resolve, reject) => {
    const child = spawn(command, args, {
      cwd: options.cwd ?? repoRoot,
      env: { ...process.env, ...(options.env ?? {}) },
      stdio: ["ignore", "pipe", "pipe"],
    });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (chunk) => (stdout += chunk));
    child.stderr.on("data", (chunk) => (stderr += chunk));
    child.on("error", reject);
    child.on("close", (code) => {
      if (code === 0) resolve({ stdout, stderr });
      else reject(new Error(`${label} 退出码 ${code}\n${stdout}\n${stderr}`));
    });
  });
}

function startService(name, filter, env) {
  const child = spawn("pnpm", ["--filter", filter, "start"], {
    cwd: repoRoot,
    env: { ...process.env, ...env },
    stdio: ["ignore", "pipe", "pipe"],
  });
  const chunks = [];
  child.stdout.on("data", (chunk) => chunks.push(chunk));
  child.stderr.on("data", (chunk) => chunks.push(chunk));
  children.push({ name, child, chunks });
  return child;
}

async function waitHttp(url, predicate, timeoutMs = 20_000) {
  const deadline = Date.now() + timeoutMs;
  let last = "";
  while (Date.now() < deadline) {
    try {
      const response = await fetch(url);
      if (response.status === 200) return response;
      last = `status ${response.status}`;
    } catch (err) {
      last = err instanceof Error ? err.message : String(err);
    }
    await new Promise((resolve) => setTimeout(resolve, 250));
  }
  throw new Error(`${url} 未就绪：${last}`);
}

function siteGet(pathname) {
  return new Promise((resolve, reject) => {
    const req = httpRequest(
      {
        hostname: "127.0.0.1",
        port: SITE_PORT,
        path: pathname,
        method: "GET",
        headers: { host: HOSTNAME },
      },
      (res) => {
        let body = "";
        res.on("data", (chunk) => (body += chunk));
        res.on("end", () => resolve({ status: res.statusCode ?? 0, body }));
      },
    );
    req.on("error", reject);
    req.end();
  });
}

async function apiRequest(method, pathname, body) {
  const headers = { accept: "application/json" };
  if (body !== undefined) headers["content-type"] = "application/json";
  if (cookie) headers.cookie = cookie;
  const response = await fetch(`${API}${pathname}`, {
    method,
    headers,
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await response.text();
  let payload = null;
  if (text) {
    try {
      payload = JSON.parse(text);
    } catch {
      payload = text;
    }
  }
  const setCookies = response.headers.getSetCookie?.() ?? [];
  if (setCookies.length > 0) {
    cookie = setCookies.map((value) => value.split(";")[0]).join("; ");
  }
  return { status: response.status, body: payload };
}

function renderFrpsToml() {
  return `bindAddr = "0.0.0.0"
bindPort = 7000
proxyBindAddr = "0.0.0.0"
vhostHTTPPort = 8080
vhostHTTPTimeout = 60
subdomainHost = "site.fde2e.com"
transport.tls.force = true
auth.method = "token"
webServer.addr = "0.0.0.0"
webServer.port = 7500
webServer.user = "admin"
webServer.password = "${FRPS_ADMIN_PASSWORD}"

[[httpPlugins]]
name = "tunnel-channel-auth"
addr = "host.docker.internal:${TUNNEL_PORT}"
path = "/frps/plugin/${FRPS_PLUGIN_SECRET}"
ops = ["Login", "NewProxy"]
`;
}

function compose(args, options = {}) {
  return execFileSync("docker", ["compose", "-f", composeFile, ...args], {
    cwd: repoRoot,
    encoding: "utf8",
    stdio: options.stdio ?? "pipe",
  });
}

async function stopChild(entry) {
  if (entry.child.exitCode !== null) return;
  entry.child.kill("SIGTERM");
  const deadline = Date.now() + 3000;
  while (entry.child.exitCode === null && Date.now() < deadline) {
    await new Promise((resolve) => setTimeout(resolve, 100));
  }
  if (entry.child.exitCode === null) entry.child.kill("SIGKILL");
}

async function cleanup() {
  try {
    compose(["down", "-v"], { stdio: "ignore" });
  } catch {
    // ignore
  }
  for (const entry of children) {
    try {
      await stopChild(entry);
    } catch {
      // ignore
    }
  }
  try {
    psql(`DROP DATABASE IF EXISTS ${DB_NAME} WITH (FORCE)`);
  } catch {
    // ignore
  }
  await rm(runtimeDir, { recursive: true, force: true }).catch(() => undefined);
}

async function main() {
  await mkdir(runtimeDir, { recursive: true });
  await mkdir(reportDir, { recursive: true });

  log("准备独立 E2E 数据库");
  psql(`DROP DATABASE IF EXISTS ${DB_NAME} WITH (FORCE)`);
  psql(`CREATE DATABASE ${DB_NAME}`);

  const baseEnv = {
    DATABASE_URL: DB_URL,
    BETTER_AUTH_SECRET: AUTH_SECRET,
    SERVICE_SECRET,
    TUNNEL_SERVICE_SECRET,
  };
  log("跑三套迁移（api/site/tunnel）");
  await runCommand("api migrate", "pnpm", ["--filter", "@fde2e-hive/api", "db:migrate"], {
    env: baseEnv,
  });
  await runCommand("site migrate", "pnpm", ["--filter", "@fde2e-hive/site-worker", "db:migrate"], {
    env: baseEnv,
  });
  await runCommand("tunnel migrate", "pnpm", ["--filter", "@fde2e-hive/tunnel-worker", "db:migrate"], {
    env: baseEnv,
  });

  log("启动 tunnel-worker / site-worker / api");
  startService("tunnel-worker", "@fde2e-hive/tunnel-worker", {
    DATABASE_URL: DB_URL,
    TUNNEL_SERVICE_SECRET,
    SITE_WORKER_BASE_URL: SITE,
    SITE_WORKER_SERVICE_SECRET: SERVICE_SECRET,
    FRPS_VHOST_URL: `http://127.0.0.1:${FRPS_VHOST_PORT}`,
    FRPS_PLUGIN_SECRET,
    TUNNEL_MAX_ACTIVE_CHANNELS: "2",
    TUNNEL_DAILY_CREATE_LIMIT: "3",
    TUNNEL_DEFAULT_EXPIRES_DAYS: "1",
    TUNNEL_REAP_INTERVAL_MS: "0",
    PORT: String(TUNNEL_PORT),
    HOST: "0.0.0.0",
  });
  startService("site-worker", "@fde2e-hive/site-worker", {
    DATABASE_URL: DB_URL,
    SERVICE_SECRET,
    SITE_ROUTES_CACHE_TTL_MS: "0",
    PORT: String(SITE_PORT),
    HOST: "127.0.0.1",
  });
  startService("api", "@fde2e-hive/api", {
    ...baseEnv,
    TUNNEL_WORKER_BASE_URL: TUNNEL,
    TUNNEL_WORKER_TIMEOUT_MS: "5000",
    TUNNEL_FRPS_SERVER_ADDR: "frps",
    TUNNEL_FRPS_SERVER_PORT: "7000",
    TUNNEL_FRPS_TLS: "true",
    TUNNEL_DEFAULT_TARGET_HOST: "echo",
    TUNNEL_DEFAULT_TARGET_PORT: "8080",
    TUNNEL_MAX_ACTIVE_CHANNELS: "2",
    TUNNEL_DAILY_CREATE_LIMIT: "3",
    TUNNEL_DEFAULT_EXPIRES_DAYS: "1",
    WEB_ORIGINS: "http://localhost:15434",
    PORT: String(API_PORT),
    HOST: "127.0.0.1",
  });

  await waitHttp(`${API}/healthz`);
  await waitHttp(`${SITE}/healthz`);
  await waitHttp(`${TUNNEL}/healthz`);
  step("服务健康检查", "PASS", "api/site/tunnel /healthz 200");

  log("注册用户并创建通道（经 hive → tunnel.worker → site.worker）");
  const register = await apiRequest("POST", "/api/auth/register/open", {
    username: USERNAME,
    password: PASSWORD,
  });
  if (register.status !== 200 && register.status !== 201) {
    throw new Error(`注册失败 ${register.status}: ${JSON.stringify(register.body)}`);
  }
  const created = await apiRequest("POST", "/api/tunnels", {
    serviceSlug: "app",
    targetHost: "echo",
    targetPort: 8080,
  });
  if (created.status !== 201) {
    throw new Error(`创建通道失败 ${created.status}: ${JSON.stringify(created.body)}`);
  }
  const channel = created.body.channel;
  appChannelId = channel.id;
  step("创建通道", "PASS", `${channel.fqdn}（route target_kind=channel）`);

  const frpcToml = created.body.frpcToml;
  if (!frpcToml || !frpcToml.includes('subdomain = "app-e2euser"')) {
    throw new Error("创建响应缺少 frpcToml/subdomain");
  }
  await writeFile(path.join(runtimeDir, "frpc.toml"), frpcToml, { mode: 0o600 });
  await writeFile(path.join(runtimeDir, "frps.toml"), renderFrpsToml(), { mode: 0o600 });
  step("生成 frps/frpc 配置", "PASS", "令牌只写入 runtime（不入日志/报告）");

  log("启动 docker compose（frps + frpc + echo）");
  compose(["down", "-v"], { stdio: "ignore" });
  compose(["up", "-d"], { stdio: "inherit" });
  await waitHttp(`http://127.0.0.1:${FRPS_DASHBOARD_PORT}/healthz`, undefined, 30_000);
  step("frps 健康检查", "PASS", `127.0.0.1:${FRPS_DASHBOARD_PORT}/healthz 200`);

  let chain = null;
  const chainDeadline = Date.now() + 40_000;
  while (Date.now() < chainDeadline) {
    chain = await siteGet("/hello?from=e2e");
    if (chain.status === 200) break;
    await new Promise((resolve) => setTimeout(resolve, 500));
  }
  if (!chain || chain.status !== 200) {
    throw new Error(`全链路未返回 200：${JSON.stringify(chain)}`);
  }
  let payload = null;
  try {
    payload = JSON.parse(chain.body);
  } catch {
    payload = null;
  }
  if (!payload || payload.service !== "tunnel-e2e-echo") {
    throw new Error(`回显服务未命中：${chain.body.slice(0, 300)}`);
  }
  if (payload.host !== HOSTNAME) {
    throw new Error(`Host 未被保真：${payload.host} != ${HOSTNAME}`);
  }
  step("全链路 200", "PASS", `site.worker → frps → frpc → echo（Host=${HOSTNAME}）`);

  const revoked = await apiRequest("DELETE", `/api/tunnels/${appChannelId}`);
  if (revoked.status !== 200 || revoked.body.revoked !== true) {
    throw new Error(`吊销失败 ${revoked.status}: ${JSON.stringify(revoked.body)}`);
  }
  await new Promise((resolve) => setTimeout(resolve, 1200));
  const after = await siteGet("/hello");
  if (after.status !== 404) throw new Error(`吊销后仍可访问：${after.status}`);
  step("吊销后 404", "PASS", `site.worker 404（route revoked）`);

  log("配额断言（active=2 / daily=3）");
  const web = await apiRequest("POST", "/api/tunnels", { serviceSlug: "web" });
  const docs = await apiRequest("POST", "/api/tunnels", { serviceSlug: "docs" });
  if (web.status !== 201 || docs.status !== 201) {
    throw new Error(`配额准备失败：web=${web.status} docs=${docs.status}`);
  }
  const blog = await apiRequest("POST", "/api/tunnels", { serviceSlug: "blog" });
  if (blog.status !== 409 || blog.body.code !== "E_TUNNEL_QUOTA" || blog.body.quota !== "active") {
    throw new Error(`active 配额断言失败：${blog.status} ${JSON.stringify(blog.body)}`);
  }
  step("active 配额 409", "PASS", `limit=${blog.body.limit} used=${blog.body.used}`);
  await apiRequest("DELETE", `/api/tunnels/${web.body.channel.id}`);
  await apiRequest("DELETE", `/api/tunnels/${docs.body.channel.id}`);
  const shop = await apiRequest("POST", "/api/tunnels", { serviceSlug: "shop" });
  if (shop.status !== 409 || shop.body.code !== "E_TUNNEL_QUOTA" || shop.body.quota !== "daily") {
    throw new Error(`daily 配额断言失败：${shop.status} ${JSON.stringify(shop.body)}`);
  }
  step("daily 配额 409", "PASS", `limit=${shop.body.limit} used=${shop.body.used}`);

  const auditCreate = Number(
    psql("SELECT count(*) FROM auth_events WHERE type = 'tunnel.channel.create'", DB_NAME),
  );
  const auditRevoke = Number(
    psql("SELECT count(*) FROM auth_events WHERE type = 'tunnel.channel.revoke'", DB_NAME),
  );
  const tunnelCreate = Number(
    psql("SELECT count(*) FROM tunnel_events WHERE type = 'tunnel.channel.create'", DB_NAME),
  );
  const tunnelRevoke = Number(
    psql("SELECT count(*) FROM tunnel_events WHERE type = 'tunnel.channel.revoke'", DB_NAME),
  );
  if (auditCreate < 3 || auditRevoke < 3 || tunnelCreate < 3 || tunnelRevoke < 3) {
    throw new Error(
      `审计断言失败：auth create=${auditCreate} revoke=${auditRevoke} tunnel create=${tunnelCreate} revoke=${tunnelRevoke}`,
    );
  }
  step(
    "审计断言",
    "PASS",
    `auth_events create=${auditCreate}/revoke=${auditRevoke}；tunnel_events create=${tunnelCreate}/revoke=${tunnelRevoke}`,
  );

  const frpcLogs = execFileSync("docker", ["logs", "fde2e-tunnel-e2e-frpc"], {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  });
  const frpsLogs = execFileSync("docker", ["logs", "fde2e-tunnel-e2e-frps"], {
    encoding: "utf8",
    stdio: ["ignore", "pipe", "pipe"],
  });
  const channelToken = String(created.body.token);
  if (frpcLogs.includes(channelToken) || frpsLogs.includes(channelToken)) {
    throw new Error("通道令牌明文出现在容器日志中（违反只存哈希/不入日志约束）");
  }
  await mkdir(reportDir, { recursive: true });
  await writeFile(path.join(reportDir, "frpc.log"), frpcLogs);
  await writeFile(path.join(reportDir, "frps.log"), frpsLogs);
  step("frpc 日志留档", "PASS", "frpc.log / frps.log（不含令牌明文）");
}

let failed = null;
try {
  await main();
} catch (err) {
  failed = err;
  console.error("[e2e] FAILED:", err instanceof Error ? err.message : err);
} finally {
  const serviceLogs = children
    .map((entry) => `# ${entry.name}\n${Buffer.concat(entry.chunks).toString("utf8")}`)
    .join("\n");
  await mkdir(reportDir, { recursive: true }).catch(() => undefined);
  await writeFile(path.join(reportDir, "services.log"), serviceLogs).catch(() => undefined);
  // 失败时先把容器日志留档再清理（排障关键：frpc 登录/proxy 注册失败原因）
  for (const container of ["fde2e-tunnel-e2e-frpc", "fde2e-tunnel-e2e-frps"]) {
    try {
      const logs = execFileSync("docker", ["logs", container], {
        encoding: "utf8",
        stdio: ["ignore", "pipe", "pipe"],
      });
      await writeFile(path.join(reportDir, `${container}.log`), logs).catch(() => undefined);
      if (failed) console.error(`[e2e] ${container} 日志尾部：\n${logs.slice(-4000)}`);
    } catch {
      // ignore
    }
  }
  await cleanup();
  const summary = {
    generatedAt: new Date().toISOString(),
    ok: failed === null,
    steps,
    ...(failed ? { error: failed instanceof Error ? failed.message : String(failed) } : {}),
  };
  await writeFile(
    path.join(reportDir, "e2e-result.json"),
    JSON.stringify(summary, null, 2),
  ).catch(() => undefined);
  if (failed) process.exitCode = 1;
}
