// scripts/init-env.test.mjs — init-env 向导回归（node:test）
//
// 纪律：全部在 mkdtemp 临时目录内执行（--root 指向临时仓根），
// **绝不读写仓内 apps/*/.env 本体**；断言不打印任何密钥值。
//
// 运行：node --test scripts/init-env.test.mjs
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(HERE, "..");
const WIZARD = path.join(HERE, "init-env.mjs");

const LOCAL_FILES = [
  "apps/api/.env",
  "apps/site-worker/.env",
  "apps/webrtc-worker/.env",
  "apps/tunnel-worker/.env",
];
const LOCAL_EXAMPLE_OF = {
  "apps/api/.env": "apps/api/.env.example",
  "apps/site-worker/.env": "apps/site-worker/.env.example",
  "apps/webrtc-worker/.env": "apps/webrtc-worker/.env.example",
  "apps/tunnel-worker/.env": "apps/tunnel-worker/.env.example",
};

function mkRoot() {
  return fs.mkdtempSync(path.join(os.tmpdir(), "hive-init-env-test-"));
}

function runWizard(args, { root, env } = {}) {
  return spawnSync(process.execPath, [WIZARD, ...args], {
    encoding: "utf8",
    env: { ...process.env, TURN_EXTERNAL_IP: "", ...env },
    cwd: root,
  });
}

function envMap(file) {
  const map = new Map();
  for (const line of fs.readFileSync(file, "utf8").split("\n")) {
    const hit = /^([A-Z][A-Z0-9_]*)=(.*)$/.exec(line);
    if (hit) map.set(hit[1], hit[2]);
  }
  return map;
}

/** .env.example 已知键集合（含被注释的行——注释键也是合法键） */
function knownKeysOfExample(relPath) {
  const text = fs.readFileSync(path.join(REPO_ROOT, relPath), "utf8");
  const keys = new Set();
  for (const line of text.split("\n")) {
    const hit = /^#?\s*([A-Z][A-Z0-9_]*)=/.exec(line);
    if (hit) keys.add(hit[1]);
  }
  return keys;
}

const modeOf = (file) => fs.statSync(file).mode & 0o777;
const isSecretKey = (key) => /SECRET|PASSWORD/.test(key);

/** 收集一个 env 映射中的全部密钥值（仅用于「stdout 绝不出现」哨兵断言） */
function secretValuesOf(...maps) {
  const values = [];
  for (const map of maps) {
    for (const [key, value] of map) {
      if (isSecretKey(key) && value !== "") values.push(value);
    }
  }
  return values;
}

/** 断言输出不含任何密钥值（失败信息不回显值本身） */
function assertNoSecretsInOutput(output, secrets, label) {
  for (const secret of secrets) {
    assert.equal(output.includes(secret), false, `${label}：输出中不得出现任何生成的密钥值`);
  }
}

test("--local --workers --dry-run：不落盘，仅列出文件名与字段名", () => {
  const root = mkRoot();
  try {
    const res = runWizard(["--local", "--workers", "--dry-run", "--root", root], { root });
    assert.equal(res.status, 0, res.stderr);
    for (const file of LOCAL_FILES) {
      assert.ok(res.stdout.includes(file), `dry-run 应列出 ${file}`);
    }
    assert.ok(res.stdout.includes("SERVICE_SECRET"), "dry-run 应列出字段名");
    assert.equal(fs.existsSync(path.join(root, "apps")), false, "dry-run 不得创建任何文件/目录");
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("--local --workers --yes：四文件、0600、字段齐全、跨文件密钥一致、输出无密钥", () => {
  const root = mkRoot();
  try {
    const res = runWizard(["--local", "--workers", "--yes", "--root", root], { root });
    assert.equal(res.status, 0, res.stderr);

    const maps = {};
    for (const file of LOCAL_FILES) {
      const abs = path.join(root, file);
      assert.ok(fs.existsSync(abs), `应生成 ${file}`);
      assert.equal(modeOf(abs), 0o600, `${file} 权限应为 0600`);
      maps[file] = envMap(abs);
    }
    const api = maps["apps/api/.env"];
    const site = maps["apps/site-worker/.env"];
    const webrtc = maps["apps/webrtc-worker/.env"];
    const tunnel = maps["apps/tunnel-worker/.env"];

    // 字段齐全（各 app 启动/互联所需的最小集）
    for (const key of [
      "DATABASE_URL",
      "BETTER_AUTH_SECRET",
      "PORT",
      "HOST",
      "WEB_ORIGINS",
      "SERVICE_SECRET",
      "TUNNEL_SERVICE_SECRET",
    ]) {
      assert.ok(api.has(key), `apps/api/.env 缺 ${key}`);
    }
    for (const key of ["DATABASE_URL", "SERVICE_SECRET", "PORT"]) {
      assert.ok(site.has(key), `site-worker/.env 缺 ${key}`);
    }
    for (const key of ["DATABASE_URL", "SERVICE_SECRET", "TURN_SECRET", "PORT"]) {
      assert.ok(webrtc.has(key), `webrtc-worker/.env 缺 ${key}`);
    }
    for (const key of ["DATABASE_URL", "TUNNEL_SERVICE_SECRET", "SITE_WORKER_SERVICE_SECRET", "FRPS_PLUGIN_SECRET", "PORT"]) {
      assert.ok(tunnel.has(key), `tunnel-worker/.env 缺 ${key}`);
    }

    // 密钥熵下界
    assert.ok(api.get("BETTER_AUTH_SECRET").length >= 32);
    assert.ok(api.get("SERVICE_SECRET").length >= 32);
    assert.ok(tunnel.get("TUNNEL_SERVICE_SECRET").length >= 32);
    assert.ok(webrtc.get("TURN_SECRET").length >= 16);
    assert.ok(tunnel.get("FRPS_PLUGIN_SECRET").length >= 16);

    // 跨文件一致性
    assert.equal(api.get("SERVICE_SECRET"), site.get("SERVICE_SECRET"));
    assert.equal(api.get("SERVICE_SECRET"), webrtc.get("SERVICE_SECRET"));
    assert.equal(api.get("SERVICE_SECRET"), tunnel.get("SITE_WORKER_SERVICE_SECRET"));
    assert.equal(api.get("TUNNEL_SERVICE_SECRET"), tunnel.get("TUNNEL_SERVICE_SECRET"));
    assert.equal(api.get("DATABASE_URL"), site.get("DATABASE_URL"));
    assert.equal(api.get("DATABASE_URL"), webrtc.get("DATABASE_URL"));
    assert.equal(api.get("DATABASE_URL"), tunnel.get("DATABASE_URL"));

    // 端口用各自默认值
    assert.equal(api.get("PORT"), "15433");
    assert.equal(site.get("PORT"), "15440");
    assert.equal(webrtc.get("PORT"), "15450");
    assert.equal(tunnel.get("PORT"), "15470");

    // stdout/stderr 哨兵：不得出现任何生成的密钥值
    const secrets = secretValuesOf(api, site, webrtc, tunnel);
    assert.ok(secrets.length >= 6, "应至少生成 6 个密钥值（含跨文件共享键）");
    assertNoSecretsInOutput(res.stdout + res.stderr, secrets, "local 实跑");
    assert.ok(res.stdout.includes("apps/api/.env"), "摘要应列出文件路径");
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("local 生成键 ⊆ 对应 .env.example 已知键（防字段漂移）", () => {
  const root = mkRoot();
  try {
    const res = runWizard(["--local", "--workers", "--yes", "--root", root], { root });
    assert.equal(res.status, 0, res.stderr);
    for (const file of LOCAL_FILES) {
      const known = knownKeysOfExample(LOCAL_EXAMPLE_OF[file]);
      for (const key of envMap(path.join(root, file)).keys()) {
        assert.ok(known.has(key), `${file} 生成的键 ${key} 不在 ${LOCAL_EXAMPLE_OF[file]} 中`);
      }
    }
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("幂等（默认不覆盖、内容不变）与 --force（重生成、仍 0600、一致性保持）", () => {
  const root = mkRoot();
  try {
    const args = ["--local", "--workers", "--yes", "--root", root];
    const first = runWizard(args, { root });
    assert.equal(first.status, 0, first.stderr);
    const apiPath = path.join(root, "apps/api/.env");
    const before = fs.readFileSync(apiPath);

    const second = runWizard(args, { root });
    assert.equal(second.status, 0, second.stderr);
    assert.ok(second.stdout.includes("已存在"), "二次运行应提示已存在");
    assert.ok(Buffer.compare(before, fs.readFileSync(apiPath)) === 0, "不带 --force 不得改动文件");

    const forced = runWizard([...args, "--force"], { root });
    assert.equal(forced.status, 0, forced.stderr);
    const after = fs.readFileSync(apiPath);
    assert.notEqual(before.toString(), after.toString(), "--force 应重生成（密钥变化）");
    assert.equal(modeOf(apiPath), 0o600);
    // --force 后跨文件一致性仍成立
    const api = envMap(apiPath);
    const site = envMap(path.join(root, "apps/site-worker/.env"));
    const tunnel = envMap(path.join(root, "apps/tunnel-worker/.env"));
    assert.equal(api.get("SERVICE_SECRET"), site.get("SERVICE_SECRET"));
    assert.equal(api.get("TUNNEL_SERVICE_SECRET"), tunnel.get("TUNNEL_SERVICE_SECRET"));
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("--server --yes：部署 env 字段集与 deploy/hive/env.example 全等；admin 凭据 0600；输出无密钥", () => {
  const root = mkRoot();
  try {
    const res = runWizard(["--server", "--yes", "--root", root], { root });
    assert.equal(res.status, 0, res.stderr);
    const envPath = path.join(root, "deploy/hive/.env.generated");
    const adminDir = path.join(root, "deploy/hive/secrets");
    const adminPath = path.join(adminDir, "admin-initial");
    assert.ok(fs.existsSync(envPath), "应生成 deploy/hive/.env.generated");
    assert.ok(fs.existsSync(adminPath), "应生成 secrets/admin-initial");
    assert.equal(modeOf(envPath), 0o600);
    assert.equal(modeOf(adminPath), 0o600);
    assert.equal(modeOf(adminDir), 0o700, "secrets 目录应为 0700");

    // 字段集全等（双向：不缺、不多）——与仓内模板对齐
    const generated = new Set(envMap(envPath).keys());
    const expected = knownKeysOfExample("deploy/hive/env.example");
    const missing = [...expected].filter((key) => !generated.has(key));
    const extra = [...generated].filter((key) => !expected.has(key));
    assert.deepEqual(missing, [], "生成文件缺少模板键");
    assert.deepEqual(extra, [], "生成文件多出模板外键");

    // admin 三键与密钥质量
    const admin = envMap(adminPath);
    assert.equal(admin.size, 3);
    assert.ok(admin.has("ADMIN_USERNAME") && admin.has("ADMIN_PASSWORD") && admin.has("ADMIN_DISPLAY_NAME"));
    assert.ok(admin.get("ADMIN_PASSWORD").length >= 16);
    assert.ok(admin.get("ADMIN_USERNAME") !== "");

    // TURN 外部 IP：无 .env.team 时为占位符（部署前必须替换）
    const turnIp = envMap(envPath).get("TURN_EXTERNAL_IP");
    assert.match(turnIp, /^(REPLACE_WITH_SERVER_IP|\d+\.\d+\.\d+\.\d+)$/);

    // 输出无任何密钥值（含 admin 密码）
    const secrets = secretValuesOf(envMap(envPath), admin);
    assert.ok(secrets.length >= 7);
    assertNoSecretsInOutput(res.stdout + res.stderr, secrets, "server 实跑");
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("参数组合校验：--server --workers / --local --out → 用法错 exit 2，且不落盘", () => {
  const root = mkRoot();
  try {
    for (const args of [
      ["--server", "--workers", "--yes", "--root", root],
      ["--local", "--out", path.join(root, "x.env"), "--yes", "--root", root],
      ["--local", "--server", "--yes", "--root", root],
    ]) {
      const res = runWizard(args, { root });
      assert.equal(res.status, 2, `应报用法错：${args.join(" ")}`);
    }
    assert.equal(fs.existsSync(path.join(root, "apps")), false);
    assert.equal(fs.existsSync(path.join(root, "deploy")), false);
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("无 TTY 且未 --yes：明确报错（exit 2）而非挂起", () => {
  const root = mkRoot();
  try {
    const res = runWizard(["--local", "--root", root], { root });
    assert.equal(res.status, 2);
    assert.ok((res.stderr + res.stdout).includes("--yes"), "应提示使用 --yes");
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});

test("既有 apps/api/.env：api 不被覆盖，worker 复用其共享密钥且不回显", () => {
  const root = mkRoot();
  try {
    const serviceSecret = "sentinel-service-secret-0123456789abcdef0123456789abcdef";
    const tunnelSecret = "sentinel-tunnel-secret-0123456789abcdef0123456789abcdef";
    const apiPath = path.join(root, "apps/api/.env");
    fs.mkdirSync(path.dirname(apiPath), { recursive: true });
    fs.writeFileSync(
      apiPath,
      `DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive\nSERVICE_SECRET=${serviceSecret}\nTUNNEL_SERVICE_SECRET=${tunnelSecret}\n`,
      { mode: 0o600 },
    );
    const before = fs.readFileSync(apiPath);

    const res = runWizard(["--local", "--workers", "--yes", "--root", root], { root });
    assert.equal(res.status, 0, res.stderr);
    assert.ok(Buffer.compare(before, fs.readFileSync(apiPath)) === 0, "既有 api/.env 不得被覆盖");

    const site = envMap(path.join(root, "apps/site-worker/.env"));
    const webrtc = envMap(path.join(root, "apps/webrtc-worker/.env"));
    const tunnel = envMap(path.join(root, "apps/tunnel-worker/.env"));
    assert.equal(site.get("SERVICE_SECRET"), serviceSecret);
    assert.equal(webrtc.get("SERVICE_SECRET"), serviceSecret);
    assert.equal(tunnel.get("TUNNEL_SERVICE_SECRET"), tunnelSecret);
    assert.equal(tunnel.get("SITE_WORKER_SERVICE_SECRET"), serviceSecret);

    // 读取复用也不得回显
    assertNoSecretsInOutput(res.stdout + res.stderr, [serviceSecret, tunnelSecret], "复用路径");
  } finally {
    fs.rmSync(root, { recursive: true, force: true });
  }
});
