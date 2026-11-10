/**
 * 生成命令 ↔ openapi 契约（change hive-cli spec「命令到操作一一映射」）：
 * 每条生成命令的 method/path/参数与 openapi 条目逐字一致；命令与操作一一对应；
 * 注入旗标（--dry-run/--body/--force）就位。
 */
import path from "node:path";
import { describe, expect, test } from "vitest";
import { DEFAULT_OPENAPI_REL, REPO_ROOT, readOpenApi } from "../scripts/generate.ts";
import { GENERATED_OPERATIONS } from "../src/commands/_generated/index.ts";
import { buildRoots, effectiveFlags, injectedFlagsFor, lintHandWritten } from "../src/lib/runtime/tree.ts";
import { collectCommands } from "../src/lib/runtime/tree.ts";
import { pathParamNames } from "../src/lib/catalog.ts";
import { HAND_WRITTEN_COMMANDS } from "../src/commands/hand-written.ts";
import { ROOT_LOADERS } from "../src/commands/root-commands.ts";

const openapi = readOpenApi(path.resolve(REPO_ROOT, DEFAULT_OPENAPI_REL));

function openApiOperation(operationId: string): { method: string; path: string; operation: Record<string, unknown> } {
  for (const [routePath, pathItem] of Object.entries(openapi.paths)) {
    for (const [method, operation] of Object.entries(pathItem as Record<string, Record<string, unknown>>)) {
      if (operation.operationId === operationId) {
        return { method: method.toUpperCase(), path: routePath, operation };
      }
    }
  }
  throw new Error(`openapi 中不存在操作：${operationId}`);
}

describe("生成命令 ↔ OpenAPI 契约", () => {
  test("每条生成命令的 method/path 与 openapi 逐字一致", () => {
    expect(GENERATED_OPERATIONS.length).toBeGreaterThan(20);
    for (const op of GENERATED_OPERATIONS) {
      const source = openApiOperation(op.operationId);
      expect(op.method).toBe(source.method);
      expect(op.path).toBe(source.path);
      expect(op.name).toBe(source.operation["x-hive-name"]);
      expect(op.group).toEqual(source.operation.tags);
      expect(op.scopes).toEqual(source.operation["x-hive-scopes"] ?? []);
      expect(op.destructive).toBe(source.operation["x-hive-destructive"] === true);
    }
  });

  test("path 参数与生成参数一致（位置参数/旗标覆盖全部 :param）", () => {
    for (const op of GENERATED_OPERATIONS) {
      const paramNames = pathParamNames(op.path);
      const covered = new Set([
        ...op.args.map((arg) => arg.name),
        ...op.flags.filter((flag) => flag.in === "path").map((flag) => flag.field),
      ]);
      for (const name of paramNames) expect(covered.has(name)).toBe(true);
      // 位置参数至多一个（path 末段参数）
      expect(op.args.length).toBeLessThanOrEqual(1);
    }
  });

  test("命令 ↔ 操作一一映射（非 internal/public/auth 的操作各有恰一条命令）", () => {
    const eligible = new Set<string>();
    for (const pathItem of Object.values(openapi.paths)) {
      for (const operation of Object.values(pathItem as Record<string, Record<string, unknown>>)) {
        const audience = operation["x-hive-audience"];
        const tags = (operation.tags as string[] | undefined) ?? [];
        const root = tags[0] ?? "";
        if (audience === "user" || audience === "admin") {
          if (root !== "auth" && root !== "system" && root !== "auth-worker") {
            eligible.add(String(operation.operationId));
          }
        }
      }
    }
    const generated = new Set(GENERATED_OPERATIONS.map((op) => op.operationId));
    expect([...generated].sort()).toEqual([...eligible].sort());
  });

  test("注入旗标：每条命令带 --dry-run；body 操作带 --body；破坏性带 --force/-f", () => {
    const roots = buildRoots();
    for (const op of GENERATED_OPERATIONS) {
      const injected = injectedFlagsFor(op);
      expect(injected.some((flag) => flag.name === "dry-run")).toBe(true);
      const hasBodyFlags = op.flags.some((flag) => flag.in === "body") && op.method !== "GET";
      expect(injected.some((flag) => flag.name === "body")).toBe(hasBodyFlags);
      expect(injected.some((flag) => flag.name === "force")).toBe(op.destructive);
    }
    void roots;
  });

  test("命令树含全部生成 family（accounts/tokens/tunnels/turn/domains/admin）与手写根", async () => {
    const index = await collectCommands(buildRoots(), { includeHidden: true });
    const usages = index.map((entry) => entry.path.join(" "));
    for (const usage of [
      "accounts me",
      "capabilities list",
      "tokens create",
      "tokens list",
      "tokens revoke",
      "tunnels create",
      "tunnels show",
      "tunnels revoke",
      "turn credentials get",
      "domains release",
      "admin accounts ban",
      "auth login",
      "auth introspect",
      "settings path",
      "cli search",
      "schema",
      "complete",
      "login",
    ]) {
      expect(usages).toContain(usage);
    }
  });

  test("每条生成叶的有效旗标与操作旗标一致（含注入）", () => {
    for (const op of GENERATED_OPERATIONS) {
      const flags = effectiveFlags({ name: op.name, operation: op });
      const names = flags.map((flag) => flag.name);
      for (const flag of op.flags) expect(names).toContain(flag.name);
      expect(names).toContain("dry-run");
    }
  });
});

describe("手写注册表 lint（运行时与生成器同构）", () => {
  test("真实注册表：loader 键齐备、无根/别名冲突", () => {
    const generatedRootNames = new Set(GENERATED_OPERATIONS.map((op) => op.group[0] ?? ""));
    const loaderKeys = new Set(Object.keys(ROOT_LOADERS));
    expect(lintHandWritten(HAND_WRITTEN_COMMANDS, { generatedRootNames, loaderKeys })).toEqual([]);
  });

  test("冲突即红：手写 root 撞生成根 / loader 缺失", () => {
    const generatedRootNames = new Set(["tunnels"]);
    const loaderKeys = new Set<string>();
    const problems = lintHandWritten(
      [
        { kind: "root", name: "tunnels", summary: "冲突", loader: "nope" },
      ],
      { generatedRootNames, loaderKeys },
    );
    expect(problems.some((item) => item.includes("与生成命令根冲突"))).toBe(true);
    expect(problems.some((item) => item.includes("未在 root-commands.ts 注册"))).toBe(true);
  });
});
