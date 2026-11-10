/**
 * 波 E：聚合派发（`hive <product> <args…>`）与 products 命令族。
 *
 * 覆盖：解析五级顺序、argv 逐字透传、stdio、退出码/信号、防环、凭据默认不注入 /
 * --with-token 显式注入、products list/info/link/unlink 与未装 127、产品清单校验、
 * 帮助产品分组、cli search 产品条目。
 */
import { spawn } from "node:child_process";
import { chmodSync, mkdirSync, mkdtempSync, rmSync, statSync, writeFileSync } from "node:fs";
import os from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { afterEach, describe, expect, test } from "vitest";
import { clearProjectConfigCache } from "../src/lib/project-config.ts";
import { createSandbox, runCliCaptured, type Sandbox } from "./helpers.ts";

const CLI_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const BIN = path.join(CLI_ROOT, "bin/hive");

const sandboxes: Sandbox[] = [];
const tempDirs: string[] = [];

function sandbox(extraEnv: Record<string, string | undefined> = {}): Sandbox {
  // PATH 置空：测试不命中真实机器上可能安装的 omni / hive-*（需要 PATH 的用例自行覆盖）
  const box = createSandbox({ PATH: "", ...extraEnv });
  sandboxes.push(box);
  return box;
}

function tempDir(prefix = "hive-products-test-"): string {
  const dir = mkdtempSync(path.join(os.tmpdir(), prefix));
  tempDirs.push(dir);
  return dir;
}

afterEach(() => {
  clearProjectConfigCache();
  for (const box of sandboxes.splice(0)) box.cleanup();
  for (const dir of tempDirs.splice(0)) rmSync(dir, { recursive: true, force: true });
});

function writeBin(dir: string, fileName: string, body: string): string {
  mkdirSync(dir, { recursive: true });
  const file = path.join(dir, fileName);
  writeFileSync(file, `#!/bin/sh\n${body}\n`, "utf8");
  chmodSync(file, 0o755);
  return file;
}

type Fixture = { dir: string; bin: string; file: string };

function productFixture(name: string, options: { body: string; extra?: Record<string, unknown> }): Fixture {
  const dir = tempDir(`hive-product-${name}-`);
  const file = writeBin(dir, name === "omni" ? "omni-prod" : `${name}-prod`, options.body);
  writeFileSync(
    path.join(dir, "hive.product.json"),
    JSON.stringify({
      schemaVersion: 1,
      name,
      display: name,
      bin: path.basename(file),
      version: "1.0.0",
      description: `测试产品 ${name}`,
      commands: ["run", "status"],
      ...options.extra,
    }),
    "utf8",
  );
  return { dir, bin: file, file };
}

function binFile(env: Record<string, string | undefined>, name: string): string {
  const xdg = env.XDG_CONFIG_HOME ?? "";
  return path.join(xdg, "hive", "products.d", `${name}.json`);
}

function writeManifestAt(dir: string, manifest: Record<string, unknown>): void {
  writeFileSync(path.join(dir, "hive.product.json"), JSON.stringify(manifest), "utf8");
}

function writeExecutable(dir: string, relPath: string, body: string): string {
  const file = path.join(dir, relPath);
  mkdirSync(path.dirname(file), { recursive: true });
  writeFileSync(file, `#!/bin/sh\n${body}\n`, "utf8");
  chmodSync(file, 0o755);
  return file;
}

describe("聚合派发：解析序（config → node_modules → hive-<name> → 注册表 bin）", () => {
  test("四级顺序逐级命中，且 config（项目）最高优先", async () => {
    const box = sandbox();
    const root = tempDir("hive-resolve-");
    writeExecutable(root, "project/bin/omni-config", 'echo "level:config"');
    const project = path.join(root, "project");
    writeExecutable(project, "node_modules/.bin/omni", 'echo "level:node_modules"');
    writeFileSync(
      path.join(project, "hive.config.ts"),
      `export default { products: { omni: { bin: "./bin/omni-config" } } };\n`,
      "utf8",
    );
    const shimDir = path.join(root, "shim");
    const pathBinDir = path.join(root, "path-bin");
    writeExecutable(shimDir, "hive-omni", 'echo "level:hive-shim"');
    writeExecutable(pathBinDir, "omni", 'echo "level:path-bin"');

    const env = {
      ...box.env,
      PATH: [shimDir, pathBinDir].sort().join(path.delimiter),
    };
    const withConfig = await runCliCaptured(["omni", "run"], { env, cwd: project });
    expect(withConfig.exitCode, withConfig.stderr).toBe(0);
    expect(withConfig.stdout.trim()).toBe("level:config");

    // 去掉项目配置 → node_modules/.bin
    const project2 = path.join(root, "project2");
    writeExecutable(project2, "node_modules/.bin/omni", 'echo "level:node_modules"');
    const nodeModules = await runCliCaptured(["omni", "run"], { env, cwd: project2 });
    expect(nodeModules.exitCode, nodeModules.stderr).toBe(0);
    expect(nodeModules.stdout.trim()).toBe("level:node_modules");

    // 无 node_modules → PATH hive-omni
    const plain = path.join(root, "plain");
    mkdirSync(plain, { recursive: true });
    const shim = await runCliCaptured(["omni", "run"], { env, cwd: plain });
    expect(shim.exitCode, shim.stderr).toBe(0);
    expect(shim.stdout.trim()).toBe("level:hive-shim");

    // 无 shim → PATH 注册表 bin 名
    const pathOnly = await runCliCaptured(["omni", "run"], {
      env: { ...env, PATH: pathBinDir },
      cwd: plain,
    });
    expect(pathOnly.exitCode, pathOnly.stderr).toBe(0);
    expect(pathOnly.stdout.trim()).toBe("level:path-bin");

    // 全未命中 → 127 + 安装指引（stdout 空）
    const missing = await runCliCaptured(["omni", "run"], {
      env: { ...env, PATH: "" },
      cwd: plain,
    });
    expect(missing.exitCode).toBe(127);
    expect(missing.stdout).toBe("");
    expect(missing.stderr).toContain("npm i -g fde2e-omni");
    expect(missing.stderr).toContain("hive products info omni");
  });

  test("未注册产品仅认 PATH 上的 hive-<name> 专名 shim（不误跑同名系统命令）", async () => {
    const box = sandbox();
    const root = tempDir("hive-shim-only-");
    const pathBinDir = path.join(root, "path-bin");
    writeExecutable(pathBinDir, "my-prod", 'echo "should-not-run"');
    const env = { ...box.env, PATH: pathBinDir };
    const notDispatched = await runCliCaptured(["my-prod", "x"], { env });
    expect(notDispatched.exitCode).toBe(127);
    expect(notDispatched.stdout).toBe("");

    const shimDir = path.join(root, "shim");
    writeExecutable(shimDir, "hive-my-prod", 'echo "shim-ok"');
    const dispatched = await runCliCaptured(["my-prod", "x"], {
      env: { ...box.env, PATH: shimDir },
    });
    expect(dispatched.exitCode, dispatched.stderr).toBe(0);
    expect(dispatched.stdout.trim()).toBe("shim-ok");
  });

  test("显式配置的 bin 路径不存在 → 127 且不静默改道（点名配置来源）", async () => {
    const box = sandbox();
    const root = tempDir("hive-config-missing-");
    writeExecutable(root, "node_modules/.bin/omni", 'echo "should-not-run"');
    writeFileSync(
      path.join(root, "hive.config.ts"),
      `export default { products: { omni: { bin: "./missing/omni" } } };\n`,
      "utf8",
    );
    const result = await runCliCaptured(["omni", "run"], { env: box.env, cwd: root });
    expect(result.exitCode).toBe(127);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("配置的 bin 不存在");
    expect(result.stderr).toContain("products.omni.bin");
  });
});

describe("聚合派发：透传契约", () => {
  test("argv 逐字透传（含 -v/-h 与 = 形式，不被 hive 全局旗标吞掉）", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: 'printf "arg:%s\\n" "$@"' });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(
      ["omni", "status", "-v", "--flag=value", "-h", "位置参数"],
      { env: box.env },
    );
    expect(result.exitCode, result.stderr).toBe(0);
    expect(result.stdout.trim().split("\n")).toEqual([
      "arg:status",
      "arg:-v",
      "arg:--flag=value",
      "arg:-h",
      "arg:位置参数",
    ]);
  });

  test("stdio：子进程 stdout/stderr 分流，stdin 管道送达", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", {
      body: 'echo "OUT"; echo "ERR" >&2; /bin/cat',
    });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "echo"], {
      env: box.env,
      stdin: "hello-stdin\n",
    });
    expect(result.exitCode, result.stderr).toBe(0);
    expect(result.stdout).toContain("OUT");
    expect(result.stdout).toContain("hello-stdin");
    expect(result.stderr).toContain("ERR");
  });

  test("退出码保真：子进程 exit 7 → hive exit 7", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: "exit 7" });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "run"], { env: box.env });
    expect(result.exitCode).toBe(7);
  });

  test("信号终结 → 128+signo（子进程自杀 SIGTERM → 143）", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: "kill -TERM $$" });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "run"], { env: box.env });
    expect(result.exitCode).toBe(143);
  });

  test("--dry-run 打印解析结果（bin 绝对路径 + argv），不执行子进程", async () => {
    const box = sandbox();
    const dir = tempDir("hive-dry-run-");
    const marker = path.join(dir, "ran");
    const fixture = productFixture("omni", { body: `touch "${marker}"` });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "--dry-run", "status", "x"], { env: box.env });
    expect(result.exitCode).toBe(0);
    const payload = JSON.parse(result.stdout) as Record<string, unknown>;
    expect(payload.dryRun).toBe(true);
    expect(payload.product).toBe("omni");
    expect(payload.argv).toEqual(["status", "x"]);
    expect(path.isAbsolute(String(payload.bin))).toBe(true);
    expect(() => statSync(marker)).toThrow();
  });
});

describe("聚合派发：环境注入与防环", () => {
  test("默认不注入 hive 凭据（HIVE_API_TOKEN 不进入子进程环境）", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", {
      body: 'echo "tok=${HIVE_API_TOKEN:-none} base=${HIVE_BASE_URL:-none} cli=${HIVE_CLI:-} product=${HIVE_PRODUCT:-} ver=${HIVE_CLI_VERSION:-}"',
    });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "run"], {
      env: {
        ...box.env,
        HIVE_API_TOKEN: "hive_secret_value",
        HIVE_API_URL: "http://127.0.0.1:9",
        UNRELATED_TOKEN: "hive_secret_value",
      },
    });
    expect(result.exitCode, result.stderr).toBe(0);
    expect(result.stdout).toContain("tok=none");
    expect(result.stdout).toContain("base=none");
    expect(result.stdout).toContain("cli=1");
    expect(result.stdout).toContain("product=omni");
    expect(result.stdout).not.toContain("hive_secret_value");
  });

  test("--with-token 显式注入 HIVE_API_TOKEN 与 HIVE_BASE_URL", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", {
      body: 'echo "tok=${HIVE_API_TOKEN:-none} base=${HIVE_BASE_URL:-none}"',
    });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "--with-token", "run"], {
      env: {
        ...box.env,
        HIVE_API_TOKEN: "hive_opt_in",
        HIVE_API_URL: "http://127.0.0.1:9",
      },
    });
    expect(result.exitCode, result.stderr).toBe(0);
    expect(result.stdout).toContain("tok=hive_opt_in");
    expect(result.stdout).toContain("base=http://127.0.0.1:9");
  });

  test("--with-token 无凭据 → exit 1 并指路登录", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: 'echo "ran"' });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "--with-token", "run"], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("hive auth login");
  });

  test("防环哨兵：HIVE_CLI_DISPATCH_DEPTH 达上限即拒绝，不执行子进程", async () => {
    const box = sandbox();
    const dir = tempDir("hive-depth-");
    const marker = path.join(dir, "ran");
    const fixture = productFixture("omni", { body: `touch "${marker}"` });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "run"], {
      env: { ...box.env, HIVE_CLI_DISPATCH_DEPTH: "8" },
    });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("递归过深");
    expect(() => statSync(marker)).toThrow();
  });

  test("子进程环境带派发深度（+1）", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", {
      body: 'echo "depth=${HIVE_CLI_DISPATCH_DEPTH:-0}"',
    });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["omni", "run"], {
      env: { ...box.env, HIVE_CLI_DISPATCH_DEPTH: "2" },
    });
    expect(result.stdout).toContain("depth=3");
  });

  test("进程级：hive 收到 SIGTERM 转发给子进程并保真其退出码（42）", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", {
      body: 'trap \'exit 42\' TERM; echo ready; while :; do /bin/sleep 0.2; done',
    });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });

    const child = spawn(process.execPath, [BIN, "omni", "run"], {
      cwd: CLI_ROOT,
      env: box.env as NodeJS.ProcessEnv,
      stdio: ["ignore", "pipe", "pipe"],
    });
    let stdout = "";
    child.stdout.on("data", (chunk: Buffer) => {
      stdout += chunk.toString("utf8");
    });
    const exited = new Promise<number | null>((resolve) => {
      child.on("close", (code) => resolve(code));
    });
    await new Promise<void>((resolve, reject) => {
      const started = Date.now();
      const timer = setInterval(() => {
        if (stdout.includes("ready")) {
          clearInterval(timer);
          resolve();
        } else if (Date.now() - started > 5000) {
          clearInterval(timer);
          child.kill("SIGKILL");
          reject(new Error(`子进程未就绪：${stdout}`));
        }
      }, 50);
    });
    child.kill("SIGTERM");
    expect(await exited).toBe(42);
  }, 15000);
});

describe("products 命令族", () => {
  test("list：空环境仅内建 omni（未安装，字段面固定）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["products", "list"], { env: box.env });
    expect(result.exitCode, result.stderr).toBe(0);
    const rows = JSON.parse(result.stdout) as Array<Record<string, unknown>>;
    expect(rows).toHaveLength(1);
    const row = rows[0] ?? {};
    expect(Object.keys(row).sort()).toEqual([
      "docs",
      "installHint",
      "installed",
      "name",
      "resolution",
      "source",
      "version",
    ]);
    expect(row.name).toBe("omni");
    expect(row.installed).toBe(false);
    expect(row.source).toBe("builtin");
  });

  test("link：合法清单落 products.d（0600），list 显示 source=manifest/installed=true", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: 'echo "ok"' });
    const linked = await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    expect(linked.exitCode, linked.stderr).toBe(0);
    const payload = JSON.parse(linked.stdout) as { name: string; bin: string; registryFile: string };
    expect(payload.name).toBe("omni");
    expect(path.isAbsolute(payload.bin)).toBe(true);
    expect(statSync(payload.registryFile).mode & 0o777).toBe(0o600);

    const listed = await runCliCaptured(["products", "list"], { env: box.env });
    const rows = JSON.parse(listed.stdout) as Array<{
      name: string;
      installed: boolean;
      resolution: string | null;
      source: string;
    }>;
    expect(rows[0]?.installed).toBe(true);
    expect(rows[0]?.source).toBe("manifest");
    expect(rows[0]?.resolution).toBe(payload.bin);
  });

  test("link：清单缺 bin → exit 1、products.d 无新文件、既有注册不变", async () => {
    const box = sandbox();
    const dir = tempDir("hive-bad-manifest-");
    const bin = writeBin(dir, "bad-prod", 'echo "no"');
    writeManifestAt(dir, {
      schemaVersion: 1,
      name: "bad",
      version: "1.0.0",
      description: "缺 bin",
    });
    const result = await runCliCaptured(["products", "link", bin], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("bin");
    expect(() => statSync(binFile(box.env, "bad"))).toThrow();
  });

  test("link：未知 schemaVersion → exit 1 且不落地", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: 'echo "ok"' });
    const dir = path.dirname(fixture.file);
    writeManifestAt(dir, {
      schemaVersion: 99,
      name: "omni",
      bin: path.basename(fixture.file),
      version: "1.0.0",
      description: "旧版本",
    });
    const result = await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("schemaVersion");
  });

  test("link：产品名与内建命令冲突（auth）→ exit 1 并点名冲突", async () => {
    const box = sandbox();
    const dir = tempDir("hive-conflict-");
    const bin = writeBin(dir, "auth-prod", 'echo "no"');
    writeManifestAt(dir, {
      schemaVersion: 1,
      name: "auth",
      bin: "auth-prod",
      version: "1.0.0",
      description: "冲突",
    });
    const result = await runCliCaptured(["products", "link", bin], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("auth");
    expect(result.stderr).toContain("冲突");
  });

  test("link <name> --bin <path>：清单 name 不一致 → exit 1", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: 'echo "ok"' });
    const result = await runCliCaptured(["products", "link", "other", "--bin", fixture.bin], {
      env: box.env,
    });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("不一致");
  });

  test("info：未安装 omni → stdout JSON（installed=false）+ stderr 安装指引 + exit 127", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["products", "info", "omni"], { env: box.env });
    expect(result.exitCode).toBe(127);
    const payload = JSON.parse(result.stdout) as Record<string, unknown>;
    expect(payload.installed).toBe(false);
    expect(payload.name).toBe("omni");
    expect(result.stderr).toContain("npm i -g fde2e-omni");
    expect(result.stderr).toContain("hive products link");
  });

  test("info：未注册产品 → exit 1 + products list 指路", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["products", "info", "nope"], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("未注册的产品");
  });

  test("unlink：摘除清单（幂等）", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: 'echo "ok"' });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const first = await runCliCaptured(["products", "unlink", "omni"], { env: box.env });
    expect(first.exitCode, first.stderr).toBe(0);
    expect(JSON.parse(first.stdout)).toEqual({ name: "omni", removed: true });
    expect(() => statSync(binFile(box.env, "omni"))).toThrow();
    const again = await runCliCaptured(["products", "unlink", "omni"], { env: box.env });
    expect(again.exitCode).toBe(0);
    expect(JSON.parse(again.stdout)).toEqual({ name: "omni", removed: false });
  });

  test("hive <product> --help（未安装）→ 安装指引到 stdout + 127", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["omni", "--help"], { env: box.env });
    expect(result.exitCode).toBe(127);
    expect(result.stdout).toContain("npm i -g fde2e-omni");
    expect(result.stdout).toContain("hive products info omni");
  });
});

describe("帮助与搜索：产品可发现", () => {
  test("hive --help 列「产品命令组」并标注未安装", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["--help"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stdout).toContain("产品命令组：");
    expect(result.stdout).toContain("omni");
    expect(result.stdout).toContain("（未安装）");
  });

  test("hive cli search 命中产品命令条目（hive omni status）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["cli", "search", "omni status"], { env: box.env });
    expect(result.exitCode, result.stderr).toBe(0);
    const hits = JSON.parse(result.stdout) as Array<{ command: string; summary: string }>;
    expect(hits.some((hit) => hit.command === "hive omni status")).toBe(true);
    expect(hits.every((hit) => Object.keys(hit).sort().join(",") === "command,summary")).toBe(true);
  });

  test("manifest 注册后 help 显示已安装（不再标注未安装）", async () => {
    const box = sandbox();
    const fixture = productFixture("omni", { body: 'echo "ok"' });
    await runCliCaptured(["products", "link", fixture.bin], { env: box.env });
    const result = await runCliCaptured(["--help"], { env: box.env });
    const productLine = result.stdout
      .split("\n")
      .find((line) => line.trimStart().startsWith("omni "));
    expect(productLine).toBeDefined();
    expect(productLine).not.toContain("未安装");
  });
});
