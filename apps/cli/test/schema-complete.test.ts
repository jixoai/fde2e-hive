/**
 * hive schema（操作 JSON schema 直出）与 hive complete（bash/zsh 补全脚本；fish 不支持即报错）。
 */
import { afterEach, describe, expect, test } from "vitest";
import { buildCompletionData, renderBashCompletion, renderZshCompletion } from "../src/commands/complete.ts";
import { buildRoots } from "../src/lib/runtime/tree.ts";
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

describe("hive schema", () => {
  test("tunnels create：flag ↔ body 字段映射 + 注入旗标 + 响应/错误面", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["schema", "tunnels", "create"], { env: box.env });
    expect(result.exitCode).toBe(0);
    const schema = JSON.parse(result.stdout) as {
      operationId: string;
      method: string;
      path: string;
      scopes: string[];
      flags: Array<{ name: string; field?: string; in?: string; required?: boolean; injected?: boolean }>;
      args: unknown[];
      responseStatus: number;
      errors: Array<{ status: number }>;
    };
    expect(schema.operationId).toBe("tunnelsCreate");
    expect(schema.method).toBe("POST");
    expect(schema.path).toBe("/api/tunnels");
    expect(schema.scopes).toEqual(["tunnels:write"]);
    const serviceSlug = schema.flags.find((flag) => flag.name === "service-slug");
    expect(serviceSlug?.field).toBe("serviceSlug");
    expect(serviceSlug?.in).toBe("body");
    expect(serviceSlug?.required).toBe(true);
    expect(schema.flags.some((flag) => flag.name === "dry-run" && flag.injected === true)).toBe(true);
    expect(schema.flags.some((flag) => flag.name === "body" && flag.injected === true)).toBe(true);
    expect(schema.responseStatus).toBe(201);
    expect(schema.errors.length).toBeGreaterThan(0);
  });

  test("support operationId 直查与 positionals 命令路径双入口", async () => {
    const box = sandbox();
    const byId = await runCliCaptured(["schema", "tunnelsCreate"], { env: box.env });
    const byPath = await runCliCaptured(["schema", "tunnels", "create"], { env: box.env });
    expect(JSON.parse(byId.stdout).operationId).toBe("tunnelsCreate");
    expect(JSON.parse(byPath.stdout).operationId).toBe("tunnelsCreate");
  });

  test("未知命令/操作 → exit 2（stdout 空）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["schema", "no", "such"], { env: box.env });
    expect(result.exitCode).toBe(2);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("未知命令");
  });

  test("--meta：目录元信息（版本/生成器/计数）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["schema", "--meta"], { env: box.env });
    expect(result.exitCode).toBe(0);
    const meta = JSON.parse(result.stdout) as {
      cliVersion: string;
      generatedBy: string;
      catalogue: { operationCount: number; audiences: string[] };
    };
    expect(meta.cliVersion).toMatch(/^\d+\.\d+\.\d+/);
    expect(meta.generatedBy).toContain("generate.ts");
    expect(meta.catalogue.operationCount).toBeGreaterThan(0);
  });

  test("无参：列出操作索引（命令 ↔ operationId）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["schema"], { env: box.env });
    expect(result.exitCode).toBe(0);
    const index = JSON.parse(result.stdout) as Array<{ command: string; operationId: string }>;
    expect(index.some((entry) => entry.operationId === "tunnelsCreate")).toBe(true);
  });
});

describe("hive complete", () => {
  test("bash 脚本：函数 + complete 注册 + 根/子命令候选", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["complete", "bash"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stderr).toBe("");
    expect(result.stdout).toContain("_hive_complete()");
    expect(result.stdout).toContain("complete -F _hive_complete hive");
    expect(result.stdout).toContain('"tunnels") candidates="create list options revoke show"');
    expect(result.stdout).toContain("--dry-run");
    expect(result.stdout).toContain("auth");
    expect(result.stdout).not.toContain("introspect");
  });

  test("zsh 脚本：#compdef + 候选", () => {
    const data = buildCompletionData(buildRoots());
    return data.then((resolved) => {
      const script = renderZshCompletion(resolved);
      expect(script.startsWith("#compdef hive")).toBe(true);
      expect(script).toContain("compdef _hive_complete hive");
      expect(script).toContain("login");
    });
  });

  test("bash 渲染器直接调用（隐藏命令排除）", async () => {
    const data = await buildCompletionData(buildRoots());
    const script = renderBashCompletion(data);
    expect(script).not.toContain("introspect");
    expect(script).toContain("settings");
  });

  test("不支持的 shell → exit 2 并指路 bash/zsh", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["complete", "fish"], { env: box.env });
    expect(result.exitCode).toBe(2);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("bash/zsh");
  });

  test("缺省按 $SHELL 探测（/bin/zsh → zsh 脚本）", async () => {
    const box = sandbox({ SHELL: "/bin/zsh" });
    const result = await runCliCaptured(["complete"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stdout.startsWith("#compdef hive")).toBe(true);
  });
});
