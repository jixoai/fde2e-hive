#!/usr/bin/env node
/**
 * scripts/init-env.mjs — FDE2E Hive 初始化引导（env 文件生成向导）
 *
 * 用途：为「本地开发」与「生产部署」两类初次配置生成可用的 .env 文件——
 * 密钥一律现场随机生成、写盘 0600、绝不回显；默认不覆盖既有文件（--force 才覆盖）。
 * 手工配好 env 直接启动的路径不受影响（各 app 仍 `node --env-file-if-exists=.env`）。
 *
 * 用法：
 *   node scripts/init-env.mjs --local [--workers] [--yes] [--force] [--dry-run]
 *   node scripts/init-env.mjs --server [--out <path>] [--yes] [--force] [--dry-run]
 *   node scripts/init-env.mjs                 # 交互式（TTY：逐项询问档位与字段）
 *   node scripts/init-env.mjs --help
 *
 * 档位：
 *   --local    开发档：生成 apps/api/.env；--workers 时顺带生成 site/webrtc/tunnel
 *              三个 worker 的 .env（端口用各自默认值），跨文件共享密钥保持一致。
 *   --server   生产档：生成部署 env（字段集＝deploy/hive/env.example 全量，默认输出
 *              deploy/hive/.env.generated）＋ secrets/admin-initial（管理员初始凭据）。
 *              **只写本机/仓内路径，不直接写 /opt、不 ssh。**
 *
 * 选项：
 *   --workers   仅 --local：顺带生成三个 worker 的 .env
 *   --out <p>   仅 --server：部署 env 输出路径（admin 凭据写入同级 secrets/ 目录）
 *   --root <d>  目标仓根（默认＝本脚本所在仓根；测试/试跑隔离用）
 *   --yes       全默认非交互（CI 可用；缺省档位＝local）
 *   --force     覆盖已存在的文件（默认跳过并提示）
 *   --dry-run   只打印将写入的文件与字段名（不含任何值、不落盘、不询问）
 *
 * 安全：写盘 0600（新建目录 0700）；stdout/stderr 只出现文件路径与字段名，绝不出现密钥值。
 */
import crypto from "node:crypto";
import fs from "node:fs";
import path from "node:path";
import readline from "node:readline/promises";
import { fileURLToPath } from "node:url";

const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
/** 默认目标仓根＝本脚本所在仓根（scripts/..） */
const DEFAULT_ROOT = path.resolve(SCRIPT_DIR, "..");

const DEV_DATABASE_URL = "postgres://hive:hive@127.0.0.1:15432/hive";
const DEV_API_PORT = 15433;
const SERVER_BASE_URL = "https://hive.fde2e.com";
const SERVER_TURN_IP_PLACEHOLDER = "REPLACE_WITH_SERVER_IP";
const NPMMIRROR = "https://registry.npmmirror.com";

const TAG = "[init-env]";
const log = (msg) => console.log(`${TAG} ${msg}`);
const warn = (msg) => console.error(`${TAG} ${msg}`);

function usage() {
  return [
    `${TAG} FDE2E Hive 初始化引导（生成 .env；0600；密钥不回显）`,
    "",
    "用法：",
    "  node scripts/init-env.mjs --local [--workers] [--yes] [--force] [--dry-run]",
    "  node scripts/init-env.mjs --server [--out <path>] [--yes] [--force] [--dry-run]",
    "  node scripts/init-env.mjs            # 交互式（TTY 逐项询问）",
    "",
    "  --local    开发档：apps/api/.env 必生成；--workers 顺带生成 site/webrtc/tunnel 的 .env",
    "  --server   生产档：部署 env（＝deploy/hive/env.example 全量字段）＋ secrets/admin-initial",
    "  --out <p>  仅 --server：部署 env 输出路径（默认 deploy/hive/.env.generated）",
    "  --root <d> 目标仓根（默认＝本脚本所在仓根）",
    "  --yes      全默认非交互（CI）；--force 覆盖既有；--dry-run 只列字段名不落盘",
    "",
    "示例：",
    "  pnpm init:env --local --yes             # 一把梭：只生成 apps/api/.env",
    "  pnpm init:env --local --workers --yes   # 本地全栈（含三个 worker）",
    "  pnpm init:env --server                  # 生产初版 env + admin 凭据（人工复核后再上传）",
  ].join("\n");
}

function usageError(msg) {
  console.error(`${TAG} 参数错误：${msg}`);
  console.error("");
  console.error(usage());
  process.exit(2);
}

// ---------------------------------------------------------------- 参数解析

function parseArgs(argv) {
  const opts = {
    local: false,
    server: false,
    workers: false,
    out: null,
    root: null,
    yes: false,
    force: false,
    dryRun: false,
    help: false,
  };
  for (let i = 0; i < argv.length; i += 1) {
    const raw = argv[i];
    const eq = raw.indexOf("=");
    const name = eq >= 0 ? raw.slice(0, eq) : raw;
    const inlineValue = eq >= 0 ? raw.slice(eq + 1) : null;
    const needValue = (flag) => {
      if (inlineValue !== null && inlineValue !== "") return inlineValue;
      const next = argv[(i += 1)];
      if (next === undefined) usageError(`${flag} 需要取值`);
      return next;
    };
    switch (name) {
      case "--local":
        opts.local = true;
        break;
      case "--server":
        opts.server = true;
        break;
      case "--workers":
        opts.workers = true;
        break;
      case "--out":
        opts.out = needValue("--out");
        break;
      case "--root":
        opts.root = needValue("--root");
        break;
      case "--yes":
      case "-y":
        opts.yes = true;
        break;
      case "--force":
        opts.force = true;
        break;
      case "--dry-run":
        opts.dryRun = true;
        break;
      case "--help":
      case "-h":
        opts.help = true;
        break;
      default:
        usageError(`未知参数：${raw}`);
    }
  }
  if (opts.local && opts.server) usageError("--local 与 --server 互斥");
  if (opts.workers && opts.server) usageError("--workers 仅用于 --local 档");
  if (opts.out !== null && opts.local) usageError("--out 仅用于 --server 档");
  return opts;
}

// ---------------------------------------------------------------- 工具函数

const HEX = (bytes) => crypto.randomBytes(bytes).toString("hex");

function validatePort(raw, label) {
  const value = Number.parseInt(String(raw).trim(), 10);
  if (!Number.isInteger(value) || value < 1 || value > 65535) {
    return { ok: false, message: `${label} 不是合法端口：${raw}（1-65535 的整数）` };
  }
  return { ok: true, value };
}

function validateDatabaseUrl(raw) {
  const value = String(raw).trim();
  if (!/^postgres(ql)?:\/\//.test(value)) {
    return { ok: false, message: `数据库连接串须以 postgres:// 或 postgresql:// 开头` };
  }
  return { ok: true, value };
}

/** 从 .env.team（仓根或逐级向上）读取 SERVER_IP；读取不回显 */
function serverIpFromEnvTeam(root) {
  let probe = path.resolve(root);
  for (let hop = 0; hop < 6 && probe !== path.dirname(probe); hop += 1) {
    const file = path.join(probe, ".env.team");
    if (fs.existsSync(file)) {
      const hit = /^SERVER_IP=(.+)$/m.exec(fs.readFileSync(file, "utf8"));
      if (hit) return hit[1].trim();
    }
    probe = path.dirname(probe);
  }
  return "";
}

/** 读取既有 apps/api/.env 的共享密钥（供新生成文件复用；只取两键，绝不回显） */
function sharedSecretsFromExistingApiEnv(root) {
  const file = path.join(root, "apps/api/.env");
  const shared = {};
  if (!fs.existsSync(file)) return shared;
  for (const line of fs.readFileSync(file, "utf8").split("\n")) {
    const hit = /^(SERVICE_SECRET|TUNNEL_SERVICE_SECRET)=(.*)$/.exec(line.trim());
    if (hit && hit[2] !== "") shared[hit[1]] = hit[2];
  }
  return shared;
}

function relativeTo(root, abs) {
  const rel = path.relative(root, abs);
  return rel !== "" && !rel.startsWith("..") ? rel : abs;
}

// ---------------------------------------------------------------- 文件计划

/** @typedef {{abs: string, kind: string, entries: [string, string][]}} PlannedFile */

function envFile(root, relPath, kind, entries) {
  return { abs: path.join(root, relPath), kind, entries };
}

/** local 档文件计划（ctx: {databaseUrl, apiPort, workers, secrets}） */
function planLocal(root, ctx) {
  const files = [];
  files.push(
    envFile(root, "apps/api/.env", "开发档 api", [
      ["DATABASE_URL", ctx.databaseUrl],
      ["BETTER_AUTH_SECRET", ctx.secrets.betterAuthSecret],
      ["PORT", String(ctx.apiPort)],
      ["HOST", "127.0.0.1"],
      ["WEB_ORIGINS", "http://localhost:15434,http://127.0.0.1:15434"],
      ["SERVICE_SECRET", ctx.secrets.serviceSecret],
      ["SITE_WORKER_BASE_URL", "http://127.0.0.1:15440"],
      ["SITE_WORKER_TIMEOUT_MS", "5000"],
      ["TUNNEL_SERVICE_SECRET", ctx.secrets.tunnelServiceSecret],
      ["TUNNEL_WORKER_BASE_URL", "http://127.0.0.1:15470"],
      ["TUNNEL_WORKER_TIMEOUT_MS", "5000"],
    ]),
  );
  if (ctx.workers) {
    files.push(
      envFile(root, "apps/site-worker/.env", "开发档 site-worker", [
        ["DATABASE_URL", ctx.databaseUrl],
        ["SERVICE_SECRET", ctx.secrets.serviceSecret],
        ["PORT", "15440"],
        ["HOST", "127.0.0.1"],
        ["SITE_ROUTES_CACHE_TTL_MS", "1000"],
        ["UPSTREAM_TIMEOUT_MS", "30000"],
      ]),
      envFile(root, "apps/webrtc-worker/.env", "开发档 webrtc-worker", [
        ["DATABASE_URL", ctx.databaseUrl],
        ["SERVICE_SECRET", ctx.secrets.serviceSecret],
        ["TURN_SECRET", ctx.secrets.turnSecret],
        ["TURN_HOST", "webrtc.fde2e.com"],
        ["TURN_PORT", "3479"],
        ["TURN_REALM", "fde2e.com"],
        ["TURN_STUN_URL", "stun:webrtc.fde2e.com:3478"],
        ["TURN_TTL_SECONDS", "3600"],
        ["TURN_DEFAULT_CONCURRENT_LIMIT", "8"],
        ["TURN_DEFAULT_DAILY_LIMIT", "200"],
        ["SERVICE_SIGNATURE_WINDOW_SECONDS", "300"],
        ["TURN_PROBE_HOST", "127.0.0.1"],
        ["TURN_PROBE_PORT", "3479"],
        ["TURN_PROBE_TIMEOUT_MS", "1500"],
        ["PORT", "15450"],
        ["HOST", "127.0.0.1"],
        ["TRUST_PROXY", "false"],
        ["DB_POOL_MAX", "10"],
      ]),
      envFile(root, "apps/tunnel-worker/.env", "开发档 tunnel-worker", [
        ["DATABASE_URL", ctx.databaseUrl],
        ["TUNNEL_SERVICE_SECRET", ctx.secrets.tunnelServiceSecret],
        ["SITE_WORKER_BASE_URL", "http://127.0.0.1:15440"],
        ["SITE_WORKER_TIMEOUT_MS", "5000"],
        ["SITE_WORKER_SERVICE_SECRET", ctx.secrets.serviceSecret],
        ["FRPS_VHOST_URL", "http://127.0.0.1:18080"],
        ["FRPS_PLUGIN_SECRET", ctx.secrets.frpsPluginSecret],
        ["PORT", "15470"],
        ["HOST", "127.0.0.1"],
        ["TUNNEL_MAX_ACTIVE_CHANNELS", "5"],
        ["TUNNEL_DAILY_CREATE_LIMIT", "10"],
        ["TUNNEL_DEFAULT_EXPIRES_DAYS", "30"],
        ["TUNNEL_REAP_INTERVAL_MS", "60000"],
      ]),
    );
  }
  return files;
}

/** server 档文件计划（部署 env 键集合＝deploy/hive/env.example 全量）＋ admin 凭据 */
function planServer(root, ctx) {
  const outAbs = ctx.outPath;
  const files = [];
  files.push(
    envFile(root, relativeTo(root, outAbs), "生产档部署 env", [
      ["POSTGRES_PASSWORD", ctx.secrets.postgresPassword],
      ["HIVE_PG_PORT", "5433"],
      ["BETTER_AUTH_SECRET", ctx.secrets.betterAuthSecret],
      ["BETTER_AUTH_URL", ctx.baseUrl],
      ["BETTER_AUTH_ALLOWED_HOSTS", ctx.allowedHost],
      ["WEB_ORIGINS", ctx.baseUrl],
      ["SERVICE_SECRET", ctx.secrets.serviceSecret],
      ["TURN_SECRET", ctx.secrets.turnSecret],
      ["TURN_EXTERNAL_IP", ctx.turnExternalIp],
      ["TURN_REALM", "fde2e.com"],
      ["TURN_HOST", "webrtc.fde2e.com"],
      ["TURN_PORT", "3479"],
      ["TURN_TOTAL_QUOTA", "500"],
      ["TURN_USER_QUOTA", "12"],
      ["HIVE_API_PORT", "8804"],
      ["HIVE_SITE_PORT", "8805"],
      ["HIVE_WEBRTC_PORT", "8806"],
      ["HIVE_TUNNEL_PORT", "8807"],
      ["TUNNEL_SERVICE_SECRET", ctx.secrets.tunnelServiceSecret],
      ["FRPS_PLUGIN_SECRET", ctx.secrets.frpsPluginSecret],
      ["FRPS_ADMIN_PASSWORD", ctx.secrets.frpsAdminPassword],
      ["FRPS_BIND_PORT", "13790"],
      ["FRPS_ADMIN_PORT", "17001"],
      ["FRPS_SUBDOMAIN_HOST", "site.fde2e.com"],
      ["TUNNEL_FRPS_SERVER_ADDR", "tunnel.fde2e.com"],
      ["TUNNEL_FRPS_SERVER_PORT", "13790"],
      ["TUNNEL_MAX_ACTIVE_CHANNELS", "5"],
      ["TUNNEL_DAILY_CREATE_LIMIT", "10"],
      ["TUNNEL_DEFAULT_EXPIRES_DAYS", "30"],
      ["DB_POOL_MAX", "10"],
      ["DB_INVITE_POOL_MAX", "2"],
      ["REGISTRATION_CONCURRENCY", "3"],
      ["NPM_REGISTRY", ctx.npmRegistry],
      ["HIVE_IMAGE_TAG", "local"],
    ]),
  );
  files.push(
    envFile(root, relativeTo(root, path.join(path.dirname(outAbs), "secrets", "admin-initial")), "管理员初始凭据", [
      ["ADMIN_USERNAME", ctx.adminUsername],
      ["ADMIN_PASSWORD", ctx.adminPassword],
      ["ADMIN_DISPLAY_NAME", ctx.adminDisplayName],
    ]),
  );
  return files;
}

// ---------------------------------------------------------------- 写盘

function buildContent(kind, entries) {
  const header = [
    `# 由 pnpm init:env 生成（${kind}）；权限 0600，含密钥，请勿提交入库`,
    `# 字段说明见同名 env.example；覆盖重生成：pnpm init:env ... --force`,
  ];
  return `${header.join("\n")}\n${entries.map(([k, v]) => `${k}=${v}`).join("\n")}\n`;
}

function writePlannedFile(file) {
  const dir = path.dirname(file.abs);
  fs.mkdirSync(dir, { recursive: true, mode: 0o700 });
  // secrets 目录（如存在需求）收敛到 0700；普通目录不主动改权限
  if (path.basename(dir) === "secrets") fs.chmodSync(dir, 0o700);
  fs.writeFileSync(file.abs, buildContent(file.kind, file.entries), { mode: 0o600 });
  fs.chmodSync(file.abs, 0o600);
}

// ---------------------------------------------------------------- 交互

/** 带隐藏回显的密码输入（需要 TTY；回车＝空串交由调用方决定默认） */
function readHidden(label) {
  return new Promise((resolve, reject) => {
    const stdin = process.stdin;
    if (!stdin.isTTY) {
      reject(new Error("隐藏输入需要 TTY 环境"));
      return;
    }
    process.stdout.write(label);
    stdin.setRawMode(true);
    stdin.resume();
    stdin.setEncoding("utf8");
    let buf = "";
    const cleanup = () => {
      stdin.setRawMode(false);
      stdin.pause();
      stdin.off("data", onData);
      stdin.setEncoding(null);
    };
    const finish = () => {
      cleanup();
      process.stdout.write("\n");
      resolve(buf);
    };
    const onData = (chunk) => {
      for (const ch of chunk) {
        if (ch === "\r" || ch === "\n" || ch === "\u0004") {
          finish();
          return;
        }
        if (ch === "\u0003") {
          cleanup();
          process.stdout.write("\n");
          process.exit(130);
        }
        if (ch === "\u007f" || ch === "\b") {
          buf = buf.slice(0, -1);
          continue;
        }
        if (ch >= " ") buf += ch;
      }
    };
    stdin.on("data", onData);
  });
}

class Prompter {
  #rl = null;

  #ensure() {
    if (!this.#rl) {
      this.#rl = readline.createInterface({ input: process.stdin, output: process.stdout });
    }
    return this.#rl;
  }

  close() {
    if (this.#rl) {
      this.#rl.close();
      this.#rl = null;
    }
  }

  async ask(label, def) {
    const rl = this.#ensure();
    const hint = def !== undefined && def !== "" ? ` [${def}]` : "";
    const answer = (await rl.question(`${label}${hint}: `)).trim();
    return answer === "" && def !== undefined ? def : answer;
  }

  async askHidden(label) {
    this.close();
    return readHidden(label);
  }
}

async function interactiveLocal(opts, prompter) {
  let databaseUrl = "";
  while (true) {
    const answer = await prompter.ask("PostgreSQL 连接串（开发档默认指向 docker compose 的 PG）", DEV_DATABASE_URL);
    const checked = validateDatabaseUrl(answer);
    if (checked.ok) {
      databaseUrl = checked.value;
      break;
    }
    warn(checked.message);
  }
  let apiPort = 0;
  while (true) {
    const answer = await prompter.ask("Hive API 端口（避开隧道段 13600-13799）", String(DEV_API_PORT));
    const checked = validatePort(answer, "API 端口");
    if (checked.ok) {
      apiPort = checked.value;
      break;
    }
    warn(checked.message);
  }
  let workers = opts.workers;
  if (!opts.workers) {
    const answer = await prompter.ask("是否同时生成 site / webrtc / tunnel 三个 worker 的 .env？(Y/n)", "Y");
    workers = !/^n(o)?$/i.test(answer);
  }
  return { databaseUrl, apiPort, workers };
}

async function interactiveServer(prompter, root) {
  const baseUrl = await prompter.ask("公网基址（BETTER_AUTH_URL，证书覆盖的正式域名）", SERVER_BASE_URL);
  let allowedHost = "";
  try {
    allowedHost = new URL(baseUrl).hostname;
  } catch {
    warn(`基址不是合法 URL：${baseUrl}（BETTER_AUTH_ALLOWED_HOSTS 将取原样）`);
    allowedHost = baseUrl;
  }
  const defaultIp = (process.env.TURN_EXTERNAL_IP ?? "").trim() || serverIpFromEnvTeam(root);
  const turnExternalIp = await prompter.ask(
    "服务器公网 IP（coturn --external-ip；留空写占位符，部署前必须替换）",
    defaultIp,
  );
  const mirrorAns = await prompter.ask("使用 npmmirror 加速镜像构建？(Y/n)", "Y");
  const adminUsername = await prompter.ask("管理员用户名", "hiveadmin");
  const adminPasswordInput = await prompter.askHidden("管理员密码（回车自动生成，输入不回显）: ");
  const adminDisplayName = await prompter.ask("管理员显示名", "Hive Owner");
  return {
    baseUrl,
    allowedHost,
    turnExternalIp: turnExternalIp === "" ? SERVER_TURN_IP_PLACEHOLDER : turnExternalIp,
    npmRegistry: /^n(o)?$/i.test(mirrorAns) ? "" : NPMMIRROR,
    adminUsername: adminUsername || "hiveadmin",
    adminPassword: adminPasswordInput === "" ? HEX(24) : adminPasswordInput,
    adminDisplayName: adminDisplayName || "Hive Owner",
  };
}

// ---------------------------------------------------------------- 主流程

function makeSecrets() {
  return {
    betterAuthSecret: HEX(32),
    serviceSecret: HEX(32),
    tunnelServiceSecret: HEX(32),
    turnSecret: HEX(32),
    postgresPassword: HEX(24),
    frpsPluginSecret: HEX(24),
    frpsAdminPassword: HEX(16),
  };
}

function printPlan(files, root, opts) {
  log(opts.dryRun ? "试运行（--dry-run）：不会写入任何文件，仅列出文件与字段名" : "将要写入：");
  for (const file of files) {
    const shown = relativeTo(root, file.abs);
    const exists = fs.existsSync(file.abs);
    const action = exists && !opts.force ? "已存在，跳过（--force 覆盖）" : exists ? "覆盖" : "新建";
    console.log(`  - ${shown}（${file.kind}；0600；${action}）`);
    console.log(`      字段（${file.entries.length}）：${file.entries.map(([k]) => k).join("、")}`);
  }
}

function nextStepsLocal(workers) {
  const lines = [
    "下一步（本地开发）：",
    "  1) docker compose -f docker-compose.dev.yml up -d db   # 本地 PG（127.0.0.1:15432）",
    "  2) pnpm db:migrate && pnpm db:migrate:site && pnpm db:migrate:tunnel",
    "  3) pnpm bootstrap:admin        # 首个管理员（TTY 交互，或先设 ADMIN_* 环境变量）",
    "  4) pnpm dev:api                # http://127.0.0.1:15433",
    "     pnpm dev:web                # http://localhost:15434",
  ];
  if (workers) {
    lines.push(
      "  4b) pnpm dev:site-worker / pnpm dev:worker / pnpm dev:tunnel-worker（worker 按需起）",
    );
  } else {
    lines.push(
      "  提示：需要本地跑 site / webrtc / tunnel worker 时，执行 pnpm init:env --local --workers 补生成。",
    );
  }
  lines.push("（已手工配好 env 的情形不受影响：起法同 README「起法」一节。）");
  return lines;
}

function nextStepsServer(outAbs, turnExternalIp) {
  const shownOut = outAbs;
  const secretsDir = path.join(path.dirname(outAbs), "secrets");
  const lines = [
    "下一步（生产部署；本向导只预生成，不写 /opt、不 ssh）：",
    "  1) 人工复核生成物（值不回显，自行用编辑器查看）：",
    `       ${shownOut}`,
    `       ${path.join(secretsDir, "admin-initial")}`,
    "  2) 上传到服务器（600 root）：",
    "       .env.generated        → /opt/fde2e/hive/.env",
    "       secrets/admin-initial → /opt/fde2e/hive/secrets/admin-initial",
    "  3) bash deploy/hive/deploy.sh",
    "     脚本对已存在的 .env / secrets/admin-initial 一律复用、不覆盖（先跑本向导则不再随机生成）。",
  ];
  if (turnExternalIp === SERVER_TURN_IP_PLACEHOLDER) {
    lines.push(
      `  警告：TURN_EXTERNAL_IP 仍是占位符（${SERVER_TURN_IP_PLACEHOLDER}），部署前必须替换为服务器公网 IP。`,
    );
  }
  lines.push("  详见 deploy/hive/README.md（§1 首次部署 / §2 环境变量）。");
  return lines;
}

async function main() {
  const opts = parseArgs(process.argv.slice(2));
  if (opts.help) {
    console.log(usage());
    return;
  }
  const root = path.resolve(opts.root ?? DEFAULT_ROOT);
  if (opts.out !== null && fs.existsSync(path.resolve(opts.out)) && fs.statSync(path.resolve(opts.out)).isDirectory()) {
    usageError("--out 需要指向文件路径（不能是已存在的目录）");
  }

  const interactive = !opts.yes && !opts.dryRun;
  if (interactive && !process.stdin.isTTY) {
    console.error(`${TAG} 当前不是 TTY（无法交互）：请加 --yes 使用全默认值，`);
    console.error(`${TAG} 或手工复制各 .env.example 为 .env 逐项填写（README Quickstart 路径 b）。`);
    process.exit(2);
  }

  let tier = opts.server ? "server" : opts.local ? "local" : null;
  const prompter = interactive ? new Prompter() : null;
  try {
    if (interactive && tier === null) {
      const answer = await prompter.ask("选择档位：local（开发）/ server（生产部署），直接回车＝local", "local");
      tier = /^s(erver)?$/i.test(answer) ? "server" : "local";
    }
    if (tier === null) tier = "local"; // --yes 缺省＝local

    const secrets = makeSecrets();
    let files;
    let nextSteps;
    const notes = [];

    if (tier === "local") {
      const answers = interactive
        ? await interactiveLocal(opts, prompter)
        : { databaseUrl: DEV_DATABASE_URL, apiPort: DEV_API_PORT, workers: opts.workers };
      // 既有 apps/api/.env（且本次不覆盖）时，复用其共享密钥，保证新生成 worker 文件一致
      const reuseShared = fs.existsSync(path.join(root, "apps/api/.env")) && !opts.force;
      const shared = reuseShared ? sharedSecretsFromExistingApiEnv(root) : {};
      if (reuseShared && shared.SERVICE_SECRET) secrets.serviceSecret = shared.SERVICE_SECRET;
      if (reuseShared && shared.TUNNEL_SERVICE_SECRET) secrets.tunnelServiceSecret = shared.TUNNEL_SERVICE_SECRET;
      if (reuseShared && (shared.SERVICE_SECRET || shared.TUNNEL_SERVICE_SECRET)) {
        notes.push("已复用既有 apps/api/.env 中的共享密钥（SERVICE_SECRET/TUNNEL_SERVICE_SECRET），保证跨文件一致");
      }
      if (answers.workers && reuseShared && (!shared.SERVICE_SECRET || !shared.TUNNEL_SERVICE_SECRET)) {
        notes.push(
          "注意：既有 apps/api/.env 缺少共享密钥键（新生成文件已用新值）——域名/通道功能会 503，" +
            "请核对 apps/api/.env 或对其 --force 重生成",
        );
      }
      files = planLocal(root, { ...answers, secrets });
      nextSteps = nextStepsLocal(answers.workers);
    } else {
      const answers = interactive
        ? await interactiveServer(prompter, root)
        : {
            baseUrl: SERVER_BASE_URL,
            allowedHost: new URL(SERVER_BASE_URL).hostname,
            turnExternalIp:
              (process.env.TURN_EXTERNAL_IP ?? "").trim() ||
              serverIpFromEnvTeam(root) ||
              SERVER_TURN_IP_PLACEHOLDER,
            npmRegistry: NPMMIRROR,
            adminUsername: "hiveadmin",
            adminPassword: HEX(24),
            adminDisplayName: "Hive Owner",
          };
      const outAbs = path.resolve(opts.out ?? path.join(root, "deploy", "hive", ".env.generated"));
      files = planServer(root, { ...answers, outPath: outAbs, secrets });
      nextSteps = nextStepsServer(outAbs, answers.turnExternalIp);
    }

    printPlan(files, root, opts);
    for (const note of notes) log(note);

    if (!opts.dryRun) {
      let written = 0;
      let skipped = 0;
      for (const file of files) {
        if (fs.existsSync(file.abs) && !opts.force) {
          skipped += 1;
          log(`[跳过] ${relativeTo(root, file.abs)} 已存在（--force 覆盖）`);
          continue;
        }
        writePlannedFile(file);
        written += 1;
        log(`[写入] ${relativeTo(root, file.abs)}（${file.kind}；0600；字段 ${file.entries.length}；密钥值不回显）`);
      }
      log(`完成：写入 ${written} 个、跳过 ${skipped} 个（本摘要不含任何密钥值）`);
      console.log("");
      for (const line of nextSteps) console.log(`${TAG} ${line}`);
    } else {
      log("试运行结束：未写入任何文件（去掉 --dry-run 实际生成）");
    }
  } finally {
    prompter?.close();
  }
}

main().catch((error) => {
  const message = error instanceof Error ? error.message : String(error);
  if (/aborted with ctrl\+d/i.test(message)) {
    console.error(`${TAG} 已取消（Ctrl-D）`);
    process.exit(130);
  }
  console.error(`${TAG} 失败：${message}`);
  process.exit(1);
});
