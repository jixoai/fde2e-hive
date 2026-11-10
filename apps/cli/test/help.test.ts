/**
 * 帮助与发现（spec「帮助与命令发现」）：root/group/leaf 三层可发现；agent 指引块两态；
 * 缺子命令退出码 2；`hive login` 隐藏别名可用且不出现在 help。
 */
import { afterEach, describe, expect, test } from "vitest";
import { createSandbox, runCliCaptured, type Sandbox } from "./helpers.ts";

const sandboxes: Sandbox[] = [];
function sandbox(): Sandbox {
  const box = createSandbox();
  sandboxes.push(box);
  return box;
}
afterEach(() => {
  for (const box of sandboxes.splice(0)) box.cleanup();
});

describe("--help 三层可发现（stdout，退出 0）", () => {
  test("root help：列出全部根命令与全局选项", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["--help"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stderr).toBe("");
    for (const name of ["accounts", "admin", "audit", "auth", "capabilities", "cli", "complete", "domains", "schema", "settings", "tokens", "tunnels", "turn"]) {
      expect(result.stdout).toContain(name);
    }
    expect(result.stdout).toContain("--dry-run");
    expect(result.stdout).toContain("--quiet");
  });

  test("group help：hive tunnels 列出子命令（含 show）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["tunnels", "--help"], { env: box.env });
    expect(result.exitCode).toBe(0);
    for (const leaf of ["create", "list", "options", "revoke", "show"]) {
      expect(result.stdout).toContain(leaf);
    }
    expect(result.stdout).toContain("--dry-run");
  });

  test("审计读面生成叶可发现：hive audit list（scope/筛选旗标）", async () => {
    const box = sandbox();
    const group = await runCliCaptured(["audit", "--help"], { env: box.env });
    expect(group.exitCode).toBe(0);
    expect(group.stdout).toContain("list");

    const leaf = await runCliCaptured(["audit", "list", "--help"], { env: box.env });
    expect(leaf.exitCode).toBe(0);
    expect(leaf.stdout).toContain("audit:read");
    expect(leaf.stdout).toContain("--type");
    expect(leaf.stdout).toContain("--page-size");
    expect(leaf.stdout).toContain("--all");
    expect(leaf.stdout).toContain("--dry-run");
  });

  test("两条薄路由生成叶可发现：hive capabilities list / hive tunnels show <id>", async () => {
    const box = sandbox();
    const capabilities = await runCliCaptured(["capabilities", "list", "--help"], { env: box.env });
    expect(capabilities.exitCode).toBe(0);
    expect(capabilities.stdout).toContain("account:read");

    const show = await runCliCaptured(["tunnels", "show", "--help"], { env: box.env });
    expect(show.exitCode).toBe(0);
    expect(show.stdout).toContain("<id>");
    expect(show.stdout).toContain("--dry-run");
  });

  test("leaf help：生成叶含字段旗标/scope/示例；-h 亦可", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["tunnels", "create", "-h"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stdout).toContain("--service-slug");
    expect(result.stdout).toContain("tunnels:write");
    expect(result.stdout).toContain("--dry-run");
    expect(result.stdout).toContain("--body");
    expect(result.stdout).toContain("示例");
  });

  test("破坏性叶 help 标出 -f/--force", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["tunnels", "revoke", "--help"], { env: box.env });
    expect(result.stdout).toContain("--force");
    expect(result.stdout).toContain("<id>");
  });

  test("组命令缺子命令 → exit 2 且提示到 stderr", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["auth"], { env: box.env });
    expect(result.exitCode).toBe(2);
    expect(result.stdout).toBe("");
    expect(result.stderr).toContain("缺少子命令");
  });

  test("隐藏名不出现：auth introspect 不在 root/组 help 与搜索中", async () => {
    const box = sandbox();
    const root = await runCliCaptured(["--help"], { env: box.env });
    const group = await runCliCaptured(["auth", "--help"], { env: box.env });
    expect(root.stdout).not.toContain("introspect");
    expect(group.stdout).not.toContain("introspect");
    // 但命令本体仍可发现（--help 可用）
    const leaf = await runCliCaptured(["auth", "introspect", "--help"], { env: box.env });
    expect(leaf.exitCode).toBe(0);
    expect(leaf.stdout).toContain("HIVE_SERVICE_SECRET");
  });

  test("auth login help 展示 --no-browser 与 --token（掩码提示）", async () => {
    const box = sandbox();
    const result = await runCliCaptured(["auth", "login", "--help"], { env: box.env });
    expect(result.exitCode).toBe(0);
    expect(result.stdout).toContain("--no-browser");
    expect(result.stdout).toContain("--token");
    expect(result.stdout).toContain("--callback-port");
  });

  test("隐藏别名 hive login：help 不列出，但 --help 可用", async () => {
    const box = sandbox();
    const root = await runCliCaptured(["--help"], { env: box.env });
    expect(root.stdout.split("\n").some((line) => line.startsWith("  login "))).toBe(false);
    const alias = await runCliCaptured(["login", "--help"], { env: box.env });
    expect(alias.exitCode).toBe(0);
    expect(alias.stdout).toContain("hive auth login");
  });

  test("agent 环境：--help 以发现指引块开头；普通终端不出现", async () => {
    const box = sandbox();
    const normal = await runCliCaptured(["--help"], { env: box.env });
    expect(normal.stdout.startsWith("# ⛔")).toBe(false);
    const agent = await runCliCaptured(["--help"], { env: { ...box.env, CLAUDECODE: "1" } });
    expect(agent.stdout.startsWith("# ⛔ STOP")).toBe(true);
    expect(agent.stdout).toContain("hive cli search");
    expect(agent.stdout).toContain("hive schema");
  });
});
