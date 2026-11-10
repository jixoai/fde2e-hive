/**
 * settings（全局配置读写：0600、原子写、schema 校验、非法值拒绝）与配置错误路径。
 */
import { mkdirSync, readFileSync, readdirSync, statSync, writeFileSync } from "node:fs";
import path from "node:path";
import { afterEach, describe, expect, test } from "vitest";
import { globalConfigPath } from "../src/lib/paths.ts";
import { createSandbox, runCliCaptured, type Sandbox } from "./helpers.ts";

const sandboxes: Sandbox[] = [];
function sandbox(extraEnv: Record<string, string | undefined> = {}): Sandbox {
  const box = createSandbox(extraEnv);
  sandboxes.push(box);
  return box;
}
afterEach(() => {
  for (const box of sandboxes.splice(0)) box.cleanup();
});

describe("hive settings", () => {
  test("set/get 回环 + 文件 0600/目录 0700", async () => {
    const box = sandbox();
    const set = await runCliCaptured(["settings", "set", "apiBaseUrl", "http://127.0.0.1:18080"], { env: box.env });
    expect(set.exitCode).toBe(0);
    expect(set.stderr).toContain("✓");
    const configPath = globalConfigPath(box.env);
    expect(statSync(configPath).mode & 0o777).toBe(0o600);
    expect(statSync(path.dirname(configPath)).mode & 0o777).toBe(0o700);

    const get = await runCliCaptured(["settings", "get", "apiBaseUrl"], { env: box.env });
    expect(get.exitCode).toBe(0);
    expect(get.stdout).toBe("http://127.0.0.1:18080\n"); // 字符串直出（便于脚本捕获）

    const all = await runCliCaptured(["settings", "get"], { env: box.env });
    expect(JSON.parse(all.stdout)).toEqual({ schemaVersion: 1, apiBaseUrl: "http://127.0.0.1:18080" });
  });

  test("嵌套键 products.<name>.bin/.args；unset 幂等；path 打印绝对路径", async () => {
    const box = sandbox();
    const bin = await runCliCaptured(["settings", "set", "products.omni.bin", "/usr/local/bin/omni"], { env: box.env });
    expect(bin.exitCode).toBe(0);
    const args = await runCliCaptured(["settings", "set", "products.omni.args", '["--flag","v"]'], { env: box.env });
    expect(args.exitCode).toBe(0);
    const get = await runCliCaptured(["settings", "get", "products.omni.args"], { env: box.env });
    expect(JSON.parse(get.stdout)).toEqual(["--flag", "v"]);
    const unset = await runCliCaptured(["settings", "unset", "products.omni.args"], { env: box.env });
    expect(unset.exitCode).toBe(0);
    const again = await runCliCaptured(["settings", "unset", "products.omni.args"], { env: box.env });
    expect(again.exitCode).toBe(0); // 幂等
    const missing = await runCliCaptured(["settings", "get", "products.omni.args"], { env: box.env });
    expect(missing.exitCode).toBe(1);
    expect(missing.stderr).toContain("未设置");
    const where = await runCliCaptured(["settings", "path"], { env: box.env });
    expect(where.stdout.trim()).toBe(globalConfigPath(box.env));
  });

  test("非法值拒绝（不落盘）：apiBaseUrl 非 URL / args 非数组 / 未知键", async () => {
    const box = sandbox();
    const bad = await runCliCaptured(["settings", "set", "apiBaseUrl", "not-a-url"], { env: box.env });
    expect(bad.exitCode).toBe(1);
    expect(bad.stderr).toContain("非法");
    expect(() => readFileSync(globalConfigPath(box.env), "utf8")).toThrow();
    const badArgs = await runCliCaptured(["settings", "set", "products.omni.args", "a,b"], { env: box.env });
    expect(badArgs.exitCode).toBe(1);
    const unknown = await runCliCaptured(["settings", "set", "bogus", "1"], { env: box.env });
    expect(unknown.exitCode).toBe(1);
    expect(unknown.stderr).toContain("未知配置键");
  });

  test("配置文件损坏 → 明确报错（不静默降级）", async () => {
    const box = sandbox();
    const file = globalConfigPath(box.env);
    mkdirSync(path.dirname(file), { recursive: true });
    writeFileSync(file, "{ not json", "utf8");
    const result = await runCliCaptured(["settings", "get"], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("不是合法 JSON");
  });

  test("原子写：临时文件不残留", async () => {
    const box = sandbox();
    await runCliCaptured(["settings", "set", "apiBaseUrl", "http://127.0.0.1:1"], { env: box.env });
    const dir = path.dirname(globalConfigPath(box.env));
    expect(readdirSync(dir).filter((name) => name.includes(".tmp-"))).toEqual([]);
  });
});

describe("配置错误路径", () => {
  test("HIVE_API_URL 非法 → 运行失败（exit 1），不静默回落", async () => {
    const box = sandbox({ HIVE_API_URL: "not-a-url" });
    const result = await runCliCaptured(["tunnels", "list"], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("HIVE_API_URL");
  });

  test("凭据文件损坏 → 指路重新登录（MUST NOT 静默降级为匿名）", async () => {
    const box = sandbox();
    const dir = path.join(box.env.XDG_CONFIG_HOME ?? "", "hive");
    mkdirSync(dir, { recursive: true });
    writeFileSync(path.join(dir, "credentials.json"), "garbage", "utf8");
    const result = await runCliCaptured(["auth", "whoami"], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("凭据文件无效");
    expect(result.stderr).toContain("hive auth login");
  });

  test("过期存储凭据 → 报错指路重登（不回落匿名）", async () => {
    const box = sandbox();
    const dir = path.join(box.env.XDG_CONFIG_HOME ?? "", "hive");
    mkdirSync(dir, { recursive: true });
    writeFileSync(
      path.join(dir, "credentials.json"),
      JSON.stringify({
        schemaVersion: 1,
        token: "hive_expired_credential_value",
        expiresAt: "2000-01-01T00:00:00.000Z",
        createdAt: "2000-01-01T00:00:00.000Z",
      }),
      "utf8",
    );
    const result = await runCliCaptured(["auth", "whoami"], { env: box.env });
    expect(result.exitCode).toBe(1);
    expect(result.stderr).toContain("已过期");
    expect(result.stderr).toContain("hive auth login");
  });
});
