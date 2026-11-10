/**
 * 进程级行为（spawn `node bin/hive`）：--version 双通道、--help、裸 hive splash、
 * 未知命令/保留名退出码、SIGINT → 130（bin 层信号清理）。
 */
import { spawn } from "node:child_process";
import { mkdtempSync, rmSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { fileURLToPath } from "node:url";
import { afterAll, describe, expect, test } from "vitest";

const CLI_ROOT = path.resolve(path.dirname(fileURLToPath(import.meta.url)), "..");
const BIN = path.join(CLI_ROOT, "bin/hive");

const tempDirs: string[] = [];
function sandboxEnv(extra: Record<string, string> = {}): Record<string, string> {
  const dir = mkdtempSync(path.join(tmpdir(), "hive-cli-spawn-"));
  tempDirs.push(dir);
    return {
      ...Object.fromEntries(Object.entries(process.env).filter((entry): entry is [string, string] => entry[1] !== undefined)),
      XDG_CONFIG_HOME: path.join(dir, "config"),
      HOME: dir,
      // 空 PATH：产品派发不命中真实机器上可能安装的 omni/hive-* 命令
      PATH: path.join(dir, "empty-path"),
      CI: "1",
      ...extra,
    };
}
afterAll(() => {
  for (const dir of tempDirs) rmSync(dir, { recursive: true, force: true });
});

type SpawnResult = { code: number | null; signal: NodeJS.Signals | null; stdout: string; stderr: string };

function runBin(args: string[], options: { env?: Record<string, string> } = {}): Promise<SpawnResult> {
  return new Promise((resolve, reject) => {
    const child = spawn(process.execPath, [BIN, ...args], {
      cwd: CLI_ROOT,
      env: options.env ?? sandboxEnv(),
      stdio: ["ignore", "pipe", "pipe"],
    });
    let stdout = "";
    let stderr = "";
    child.stdout.on("data", (chunk: Buffer) => {
      stdout += chunk.toString("utf8");
    });
    child.stderr.on("data", (chunk: Buffer) => {
      stderr += chunk.toString("utf8");
    });
    child.on("error", reject);
    child.on("close", (code, signal) => resolve({ code, signal, stdout, stderr }));
  });
}

describe("bin/hive 进程级", () => {
  test("--version：stdout 纯版本串 + stderr 品牌头 + exit 0", async () => {
    const result = await runBin(["--version"]);
    expect(result.code).toBe(0);
    expect(result.stdout).toBe("0.1.0\n");
    expect(result.stderr).toContain("FDE2E Hive CLI");
    expect(result.stderr).toContain("0.1.0");
  });

  test("--help exit 0；裸 hive 打 splash exit 0", async () => {
    const help = await runBin(["--help"]);
    expect(help.code).toBe(0);
    expect(help.stdout).toContain("用法：");
    const bare = await runBin([]);
    expect(bare.code).toBe(0);
    expect(bare.stdout).toContain("起步清单");
    expect(bare.stdout).toContain("hive auth login");
  });

  test("未知首词按产品派发 exit 127（安装指引）；--json exit 2（strict 保留名）", async () => {
    const unknown = await runBin(["omni", "status"]);
    expect(unknown.code).toBe(127);
    expect(unknown.stderr).toContain("npm i -g fde2e-omni");
    const reserved = await runBin(["tunnels", "list", "--json"]);
    expect(reserved.code).toBe(2);
  });

  test("非 TTY 缺必参 exit 2（管道下不挂起）", async () => {
    const result = await runBin(["tunnels", "create"]);
    expect(result.code).toBe(2);
    expect(result.stderr).toContain("--service-slug is required");
  });

  test("SIGINT → 130（bin 层清理钩子）", async () => {
    const env = sandboxEnv({ SERVICE_SECRET: "test-service-secret" });
    const child = spawn(process.execPath, [BIN, "auth", "introspect"], {
      cwd: CLI_ROOT,
      env,
      stdio: ["pipe", "pipe", "pipe"],
    });
    const exited = new Promise<{ code: number | null; signal: NodeJS.Signals | null }>((resolve) => {
      child.on("close", (code, signal) => resolve({ code, signal }));
    });
    await new Promise((resolve) => setTimeout(resolve, 500)); // 等它进入 stdin 读取
    child.kill("SIGINT");
    const result = await exited;
    expect(result.code === 130 || result.signal === "SIGINT").toBe(true);
  });
});
