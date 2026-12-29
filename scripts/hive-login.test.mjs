// scripts/hive-login.test.mjs — hive-login.sh 回归（node:test）
//
// 运行：node --test scripts/hive-login.test.mjs
//
// 纪律：全部在 mkdtemp 临时目录内执行（--env-file 指向临时 env），不读写仓内 .env；
// 断言不打印任何密钥值。
import assert from "node:assert/strict";
import { spawnSync } from "node:child_process";
import fs from "node:fs";
import os from "node:os";
import path from "node:path";
import { test } from "node:test";
import { fileURLToPath } from "node:url";

const HERE = path.dirname(fileURLToPath(import.meta.url));
const REPO_ROOT = path.resolve(HERE, "..");
const SCRIPT = path.join(HERE, "hive-login.sh");

function mkEnv(content) {
  const dir = fs.mkdtempSync(path.join(os.tmpdir(), "hive-login-test-"));
  const file = path.join(dir, ".env");
  fs.writeFileSync(file, content, { mode: 0o600 });
  fs.chmodSync(file, 0o600);
  return { dir, file };
}

function runLogin(args, env = {}) {
  return spawnSync("bash", [SCRIPT, ...args], {
    encoding: "utf8",
    cwd: REPO_ROOT,
    env: { ...process.env, HIVE_ENV_FILE: "", HIVE_LOGIN_URL: "", ...env },
  });
}

const SECRET = "hive-login-test-secret-12345";

test("默认 env：登录 URL 指向 accounts 域并带 redirectTo=<hive origin>/，不打印密码", () => {
  const { dir, file } = mkEnv(
    [
      "HIVE_ADMIN_USERNAME=hiveowner",
      `HIVE_ADMIN_PASSWORD=${SECRET}`,
      "HIVE_ADMIN_DISPLAY_NAME=Owner",
      "ACCOUNTS_ORIGIN=https://accounts.fde2e.com",
      "HIVE_ORIGIN=https://hive.fde2e.com",
    ].join("\n") + "\n",
  );
  try {
    const res = runLogin(["--env-file", file]);
    assert.equal(res.status, 0, res.stderr);
    assert.ok(
      res.stdout.includes(
        "https://accounts.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F",
      ),
      `stdout 应含 accounts 登录 URL；实际：${res.stdout}`,
    );
    assert.ok(!res.stdout.includes(SECRET) && !res.stderr.includes(SECRET), "不得打印密码");
    assert.ok(res.stdout.includes("HIVE_ADMIN_PASSWORD"), "应显示密码键名");
    assert.ok(!res.stdout.includes("https://hive.fde2e.com/login"), "不应再输出 hive 域 /login");
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("缺 ACCOUNTS_ORIGIN/HIVE_ORIGIN 时走默认 accounts/hive origin", () => {
  const { dir, file } = mkEnv(
    ["HIVE_ADMIN_USERNAME=hiveowner", `HIVE_ADMIN_PASSWORD=${SECRET}`].join("\n") + "\n",
  );
  try {
    const res = runLogin(["--env-file", file]);
    assert.equal(res.status, 0, res.stderr);
    assert.ok(res.stdout.includes("https://accounts.fde2e.com/login?redirectTo=https%3A%2F%2Fhive.fde2e.com%2F"));
    assert.ok(!res.stdout.includes(SECRET));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("自定义 origin：ACCOUNTS_ORIGIN/HIVE_ORIGIN 覆盖生效（测试/预发）", () => {
  const { dir, file } = mkEnv(
    [
      "HIVE_ADMIN_USERNAME=hiveowner",
      `HIVE_ADMIN_PASSWORD=${SECRET}`,
      "ACCOUNTS_ORIGIN=https://alpha-accounts.fde2e.com/",
      "HIVE_ORIGIN=https://alpha-hive.fde2e.com/",
    ].join("\n") + "\n",
  );
  try {
    const res = runLogin(["--env-file", file]);
    assert.equal(res.status, 0, res.stderr);
    assert.ok(
      res.stdout.includes(
        "https://alpha-accounts.fde2e.com/login?redirectTo=https%3A%2F%2Falpha-hive.fde2e.com%2F",
      ),
      `应使用覆盖的 origin；实际：${res.stdout}`,
    );
    assert.ok(!res.stdout.includes(SECRET));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});

test("缺管理员用户名/密码时报错退出，且不泄露值", () => {
  const { dir, file } = mkEnv("HIVE_ADMIN_USERNAME=hiveowner\n");
  try {
    const res = runLogin(["--env-file", file]);
    assert.notEqual(res.status, 0);
    assert.ok(res.stderr.includes("HIVE_ADMIN_PASSWORD"));
    assert.ok(!res.stdout.includes(SECRET) && !res.stderr.includes(SECRET));
  } finally {
    fs.rmSync(dir, { recursive: true, force: true });
  }
});
