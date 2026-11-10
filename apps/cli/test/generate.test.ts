/**
 * 生成器测试（change hive-cli 波 C）：幂等 + 漂移门（正/负例）+ 生成期门
 * （保留名/受众过滤/字段映射/令牌三元）。
 */
import { mkdtempSync, readFileSync, rmSync, writeFileSync } from "node:fs";
import { tmpdir } from "node:os";
import path from "node:path";
import { afterAll, describe, expect, test } from "vitest";
import {
  buildGeneratedFiles,
  checkGeneratedFiles,
  DEFAULT_OPENAPI_REL,
  REPO_ROOT,
  readOpenApi,
  writeGeneratedFiles,
  type OpenApiDoc,
} from "../scripts/generate.ts";
import { HAND_WRITTEN_COMMANDS } from "../src/commands/hand-written.ts";

const openapi = readOpenApi(path.resolve(REPO_ROOT, DEFAULT_OPENAPI_REL));
const files = buildGeneratedFiles({ openapi, handWritten: HAND_WRITTEN_COMMANDS });

const tempDirs: string[] = [];
function tempOut(): string {
  const dir = mkdtempSync(path.join(tmpdir(), "hive-cli-gen-"));
  tempDirs.push(dir);
  return dir;
}
afterAll(() => {
  for (const dir of tempDirs) rmSync(dir, { recursive: true, force: true });
});

describe("生成器：幂等与 committed 一致", () => {
  test("连跑两次字节一致（纯函数派生）", () => {
    const again = buildGeneratedFiles({ openapi, handWritten: HAND_WRITTEN_COMMANDS });
    expect(again).toEqual(files);
  });

  test("committed 生成物无漂移（generate --check 正例）", () => {
    const outDir = path.resolve(REPO_ROOT, "apps/cli/src/commands/_generated");
    expect(checkGeneratedFiles(outDir, files)).toEqual([]);
  });

  test("--check 负例：改动一行 → 漂移列出该文件；恢复 → 0", () => {
    const outDir = tempOut();
    writeGeneratedFiles(outDir, files);
    expect(checkGeneratedFiles(outDir, files)).toEqual([]);
    const target = path.join(outDir, "_meta/commands.json");
    const original = readFileSync(target, "utf8");
    writeFileSync(target, original.replace('"schemaVersion": 1', '"schemaVersion": 2'), "utf8");
    const drift = checkGeneratedFiles(outDir, files);
    expect(drift.some((item) => item.includes("_meta/commands.json"))).toBe(true);
    writeFileSync(target, original, "utf8");
    expect(checkGeneratedFiles(outDir, files)).toEqual([]);
  });

  test("--check 检出多余文件（untracked 也算漂移）", () => {
    const outDir = tempOut();
    writeGeneratedFiles(outDir, files);
    writeFileSync(path.join(outDir, "_operations/Extra.ts"), "export {};\n", "utf8");
    const drift = checkGeneratedFiles(outDir, files);
    expect(drift.some((item) => item.includes("Extra.ts") && item.includes("多余"))).toBe(true);
  });
});

describe("生成器：生成期门", () => {
  test("API 字段占用保留名 → 报错点名操作与字段", () => {
    const doc: OpenApiDoc = {
      openapi: "3.1.0",
      info: { version: "0.0.0" },
      paths: {
        "/api/demo": {
          post: {
            operationId: "demoCreate",
            tags: ["demo"],
            summary: "demo",
            "x-hive-audience": "user",
            "x-hive-name": "create",
            requestBody: {
              content: {
                "application/json": {
                  schema: { type: "object", properties: { json: { type: "string" } } },
                },
              },
            },
            responses: { "200": {} },
          },
        },
      },
    };
    expect(() => buildGeneratedFiles({ openapi: doc, handWritten: [] })).toThrowError(
      /demoCreate[\s\S]*json[\s\S]*保留名/,
    );
  });

  test("单字母字段名亦被保留", () => {
    const doc: OpenApiDoc = {
      openapi: "3.1.0",
      paths: {
        "/api/demo": {
          post: {
            operationId: "demoCreate",
            tags: ["demo"],
            "x-hive-audience": "user",
            "x-hive-name": "create",
            requestBody: {
              content: { "application/json": { schema: { type: "object", properties: { x: { type: "string" } } } } },
            },
            responses: { "200": {} },
          },
        },
      },
    };
    expect(() => buildGeneratedFiles({ openapi: doc, handWritten: [] })).toThrowError(/单字母/);
  });

  test("受众过滤：internal/public/auth 不下发；user/admin 下发", () => {
    const commands = JSON.parse(
      files.find((file) => file.path === "_meta/commands.json")?.content ?? "{}",
    ) as { commands: Array<{ command: string[]; usage: string; audience?: string }> };
    const generated = commands.commands.filter((entry) => entry.audience !== undefined);
    expect(generated.length).toBeGreaterThan(0);
    expect(generated.every((entry) => entry.audience === "user" || entry.audience === "admin")).toBe(true);
    // auth 根为手写命令族：API 会话操作不下发（如密码修改），生成命令根不含 auth
    const entries = commands.commands as Array<{ command: string[]; audience?: string }>;
    expect(entries.filter((entry) => entry.audience !== undefined).every((entry) => entry.command[0] !== "auth")).toBe(true);
  });

  test("字段映射：path 末段 → 位置参数；其余 path 参数 → 必填旗标", () => {
    const doc: OpenApiDoc = {
      openapi: "3.1.0",
      paths: {
        "/api/things/{ownerId}/items/{itemId}/revoke": {
          post: {
            operationId: "thingsRevoke",
            tags: ["things", "items"],
            "x-hive-audience": "user",
            "x-hive-name": "revoke",
            parameters: [
              { name: "ownerId", in: "path", required: true, schema: { type: "string" } },
              { name: "itemId", in: "path", required: true, schema: { type: "string" } },
            ],
            responses: { "200": {} },
          },
        },
      },
    };
    const built = buildGeneratedFiles({ openapi: doc, handWritten: [] });
    const module = built.find((file) => file.path.endsWith("_operations/thingsRevoke.ts"))?.content ?? "";
    expect(module).toContain('"name": "itemId"'); // 位置参数
    expect(module).toContain('"name": "owner-id"'); // 其余 path 参数 → 旗标
    expect(module).toContain('"in": "path"');
    const indexContent = built.find((file) => file.path === "index.ts")?.content ?? "";
    expect(indexContent).toContain("thingsRevoke");
  });

  test("令牌三元并入命令目录（tokens create/list/revoke；revoke 破坏性）", () => {
    const module = files.find((file) => file.path.endsWith("_operations/tokensRevoke.ts"))?.content ?? "";
    expect(module).toContain('"destructive": true');
    expect(module).toContain('"scopes": [');
    expect(module).toContain('"tokens:write"');
    const commands = JSON.parse(
      files.find((file) => file.path === "_meta/commands.json")?.content ?? "{}",
    ) as { commands: Array<{ usage: string }> };
    for (const usage of ["hive tokens create", "hive tokens list", "hive tokens revoke"]) {
      expect(commands.commands.some((entry) => entry.usage === usage)).toBe(true);
    }
  });
});
