#!/usr/bin/env node
/**
 * 从操作目录（apps/api/src/spec/operations.ts）产出 committed 的 OpenAPI 3.1 文档：
 * `openapi/hive.openapi.json`。这是「目录 → OpenAPI → CLI 生成」链路的中间产物，
 * 也是 CLI 生成器（apps/cli，波 C）的输入。
 *
 * 用法（仓根执行）：
 *   node scripts/emit-openapi.ts                 # 重写 openapi/hive.openapi.json
 *   node scripts/emit-openapi.ts --check         # 无 diff 退出 0；有 diff 打印摘要并退出 1
 *   node scripts/emit-openapi.ts --out <path>    # 自定义输出路径（默认 openapi/hive.openapi.json）
 *   node scripts/emit-openapi.ts --audience public,user   # 按 audience 过滤（可多次/逗号分隔）
 *
 * 扩展键契约（波 C 消费）：
 *   x-hive-audience      每条操作：public|user|admin|internal
 *   x-hive-name          命令叶名（tags 为组路径，首段即根命令）
 *   x-hive-scopes        令牌 scope 名单（波 A 填充）
 *   x-hive-destructive   破坏性操作标记（仅 true 时出现）：CLI 注入 `--force/-f` 确认
 *   x-hive-error-codes   错误响应上的错误码数组（引用 http/errors.ts 枚举）
 *   x-hive-source        产出文档的目录源文件（本文件所在仓根相对路径）
 *
 * 幂等纪律：输出由目录纯函数派生（无时间戳/环境差异）；连跑两次须字节一致。
 */
import { mkdirSync, readFileSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import {
  OPERATIONS,
  type Audience,
  type FieldSpec,
  type OperationSpec,
  type ValueShape,
} from "../apps/api/src/spec/operations.ts";

export const OPENAPI_VERSION = "3.1.0";
export const DEFAULT_SERVER_URL = "https://hive.fde2e.com";
export const DEFAULT_OUT_PATH = "openapi/hive.openapi.json";
export const CATALOGUE_SOURCE = "apps/api/src/spec/operations.ts";

/** 扩展键（波 C 契约；改名＝破坏性变更，须同步 CLI 生成器与 README） */
export const HIVE_EXT = {
  audience: "x-hive-audience",
  name: "x-hive-name",
  scopes: "x-hive-scopes",
  destructive: "x-hive-destructive",
  errorCodes: "x-hive-error-codes",
  audienceFilter: "x-hive-audience-filter",
  source: "x-hive-source",
} as const;

export const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
export const REPO_ROOT = path.resolve(SCRIPT_DIR, "..");

type JsonSchema = Record<string, unknown>;

function nullAwareType(type: string, nullable?: boolean): string | string[] {
  return nullable === true ? [type, "null"] : type;
}

/** ValueShape/FieldSpec → JSON Schema（OpenAPI 3.1 采用 JSON Schema 2020-12 方言） */
export function shapeToJsonSchema(shape: ValueShape): JsonSchema {
  const schema: JsonSchema = { type: nullAwareType(shape.type, shape.nullable) };
  if (shape.description !== undefined) schema.description = shape.description;
  if (shape.enum !== undefined) schema.enum = [...shape.enum];
  if (shape.format !== undefined) schema.format = shape.format;
  if (shape.type === "object" && shape.fields !== undefined) {
    Object.assign(schema, fieldsToObjectSchema(shape.fields));
  }
  if (shape.type === "array" && shape.items !== undefined) {
    schema.items = shapeToJsonSchema(shape.items);
  }
  return schema;
}

/** 字段表 → object JSON Schema（required 汇总；缺省不加 required 键） */
export function fieldsToObjectSchema(fields: readonly FieldSpec[]): JsonSchema {
  const properties: Record<string, JsonSchema> = {};
  const required: string[] = [];
  for (const field of fields) {
    properties[field.name] = shapeToJsonSchema(field);
    if (field.required === true) required.push(field.name);
  }
  return { type: "object", properties, ...(required.length > 0 ? { required } : {}) };
}

/** Hono 风格路径 `:param` → OpenAPI `{param}` */
export function toOpenApiPath(honoPath: string): string {
  return honoPath.replace(/:([A-Za-z][A-Za-z0-9_]*)/g, "{$1}");
}

function toOpenApiOperation(op: OperationSpec): JsonSchema {
  const parameters: JsonSchema[] = [];
  for (const field of op.pathParams) {
    parameters.push({
      name: field.name,
      in: "path",
      required: true,
      ...(field.description !== undefined ? { description: field.description } : {}),
      schema: shapeToJsonSchema(field),
    });
  }
  for (const field of op.query) {
    parameters.push({
      name: field.name,
      in: "query",
      ...(field.required === true ? { required: true } : {}),
      ...(field.description !== undefined ? { description: field.description } : {}),
      schema: shapeToJsonSchema(field),
    });
  }

  const responses: JsonSchema = {};
  responses[String(op.response.status)] = {
    description: op.response.description,
    content: { "application/json": { schema: fieldsToObjectSchema(op.response.fields) } },
  };
  const errorCodesByStatus = new Map<number, string[]>();
  for (const entry of op.errors) {
    const codes = errorCodesByStatus.get(entry.status) ?? [];
    codes.push(entry.code);
    errorCodesByStatus.set(entry.status, codes);
  }
  for (const status of [...errorCodesByStatus.keys()].sort((a, b) => a - b)) {
    const codes = errorCodesByStatus.get(status) ?? [];
    responses[String(status)] = {
      description: `错误响应（${codes.join(" / ")}）`,
      [HIVE_EXT.errorCodes]: codes,
      content: { "application/json": { schema: { $ref: "#/components/schemas/Error" } } },
    };
  }

  const operation: JsonSchema = {
    operationId: op.operationId,
    tags: [...op.tags],
    summary: op.summary,
    [HIVE_EXT.audience]: op.audience,
    [HIVE_EXT.name]: op.name,
    [HIVE_EXT.scopes]: [...op.scopes],
  };
  if (op.destructive) operation[HIVE_EXT.destructive] = true;
  if (parameters.length > 0) operation.parameters = parameters;
  if (op.body !== null) {
    operation.requestBody = {
      required: op.body.some((field) => field.required === true),
      content: { "application/json": { schema: fieldsToObjectSchema(op.body) } },
    };
  }
  operation.responses = responses;
  return operation;
}

const METHOD_ORDER = ["get", "post", "put", "patch", "delete"] as const;

/** 目录 → OpenAPI 文档（纯函数；同输入必同输出） */
export function buildOpenApiDocument(
  operations: readonly OperationSpec[],
  options: {
    apiVersion: string;
    serverUrl?: string;
    /** 仅保留这些 audience（缺省＝全量；过滤生效时文档带 x-hive-audience-filter） */
    audiences?: ReadonlySet<Audience>;
  },
): JsonSchema {
  const selected = options.audiences
    ? operations.filter((op) => options.audiences?.has(op.audience))
    : [...operations];

  const paths: Record<string, Record<string, JsonSchema>> = {};
  const tagNames = new Set<string>();
  const sorted = [...selected].sort((a, b) => (a.path === b.path
    ? METHOD_ORDER.indexOf(a.method.toLowerCase() as (typeof METHOD_ORDER)[number]) -
      METHOD_ORDER.indexOf(b.method.toLowerCase() as (typeof METHOD_ORDER)[number])
    : a.path < b.path
      ? -1
      : 1));
  for (const op of sorted) {
    const openApiPath = toOpenApiPath(op.path);
    const entry = paths[openApiPath] ?? {};
    entry[op.method.toLowerCase()] = toOpenApiOperation(op);
    paths[openApiPath] = entry;
    for (const tag of op.tags) tagNames.add(tag);
  }

  const sortedPaths: Record<string, Record<string, JsonSchema>> = {};
  for (const key of Object.keys(paths).sort()) {
    const methods = paths[key] ?? {};
    const sortedMethods: Record<string, JsonSchema> = {};
    for (const method of METHOD_ORDER) {
      if (methods[method] !== undefined) sortedMethods[method] = methods[method];
    }
    sortedPaths[key] = sortedMethods;
  }

  const document: JsonSchema = {
    openapi: OPENAPI_VERSION,
    info: {
      title: "FDE2E Hive API",
      version: options.apiVersion,
      description:
        "由 apps/api/src/spec/operations.ts 操作目录派生（committed；禁手改）。" +
        "重生成：`pnpm spec:emit`；漂移门：`pnpm spec:check`。",
    },
    servers: [{ url: options.serverUrl ?? DEFAULT_SERVER_URL }],
    tags: [...tagNames].sort().map((name) => ({ name })),
    [HIVE_EXT.source]: CATALOGUE_SOURCE,
  };
  if (options.audiences) {
    document[HIVE_EXT.audienceFilter] = [...options.audiences].sort();
  }
  document.paths = sortedPaths;
  document.components = {
    schemas: {
      Error: {
        type: "object",
        required: ["code", "message"],
        properties: {
          code: { type: "string", description: "机器可读错误码（E_*）" },
          message: { type: "string", description: "人话错误说明" },
        },
        additionalProperties: true,
      },
    },
  };
  return document;
}

export function serializeOpenApiDocument(document: unknown): string {
  return `${JSON.stringify(document, null, 2)}\n`;
}

/** apps/api 包版本作为 info.version（单一信源，随版本 bump 需重生成） */
export function readApiVersion(repoRoot: string = REPO_ROOT): string {
  const text = readFileSync(path.join(repoRoot, "apps/api/package.json"), "utf8");
  const parsed = JSON.parse(text) as { version?: string };
  return parsed.version ?? "0.0.0";
}

function diffSummary(expected: string, actual: string): string {
  const expectedLines = expected.split("\n");
  const actualLines = actual.split("\n");
  const lines = [`committed ${actualLines.length} 行 vs 生成 ${expectedLines.length} 行`];
  const max = Math.max(expectedLines.length, actualLines.length);
  let firstDiff = -1;
  let diffCount = 0;
  for (let index = 0; index < max; index += 1) {
    const left = expectedLines[index];
    const right = actualLines[index];
    if (left !== right) {
      diffCount += 1;
      if (firstDiff === -1) firstDiff = index;
    }
  }
  if (firstDiff === -1) return lines.join("\n");
  const clip = (line: string | undefined): string => {
    if (line === undefined) return "(无此行)";
    return line.length > 160 ? `${line.slice(0, 160)}…` : line;
  };
  lines.push(`首个差异行 #${firstDiff + 1}`);
  lines.push(`  生成 : ${clip(expectedLines[firstDiff])}`);
  lines.push(`  提交 : ${clip(actualLines[firstDiff])}`);
  if (diffCount > 0) lines.push(`按行对齐比较：共 ${diffCount} 行不同（行数不同或整体位移时以此为准）`);
  return lines.join("\n");
}

export type EmitOptions = {
  repoRoot?: string;
  outPath?: string;
  audiences?: ReadonlySet<Audience>;
};

/** 生成文档并写入 outPath；返回写入的绝对路径与字节内容 */
export function emitOpenApi(options: EmitOptions = {}): { outPath: string; content: string } {
  const repoRoot = options.repoRoot ?? REPO_ROOT;
  const outPath = path.resolve(repoRoot, options.outPath ?? DEFAULT_OUT_PATH);
  const document = buildOpenApiDocument(OPERATIONS, {
    apiVersion: readApiVersion(repoRoot),
    audiences: options.audiences,
  });
  const content = serializeOpenApiDocument(document);
  mkdirSync(path.dirname(outPath), { recursive: true });
  writeFileSync(outPath, content, "utf8");
  return { outPath, content };
}

function printUsage(): void {
  console.log(
    [
      "用法：node scripts/emit-openapi.ts [--check] [--out <path>] [--audience public,user]",
      "  --check             无 diff 退出 0；有 diff 打印摘要并退出 1（CI 漂移门）",
      "  --out <path>        输出路径（默认 openapi/hive.openapi.json）",
      "  --audience <list>   按 audience 过滤（public|user|admin|internal；逗号分隔，可多次）",
    ].join("\n"),
  );
}

function parseAudiences(raw: string, sink: Set<Audience>): void {
  const allowed: ReadonlyArray<Audience> = ["public", "user", "admin", "internal"];
  for (const part of raw.split(",")) {
    const value = part.trim();
    if (!allowed.includes(value as Audience)) {
      console.error(`[spec] 非法 audience「${value}」（允许：${allowed.join("|")}）`);
      process.exit(2);
    }
    sink.add(value as Audience);
  }
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  const args = process.argv.slice(2);
  let check = false;
  let outPath: string | undefined;
  const audienceSink = new Set<Audience>();
  for (let index = 0; index < args.length; index += 1) {
    const arg = args[index];
    if (arg === "--check") {
      check = true;
    } else if (arg === "--out") {
      outPath = args[index + 1];
      index += 1;
      if (outPath === undefined) {
        console.error("[spec] --out 缺少路径参数");
        process.exit(2);
      }
    } else if (arg === "--audience") {
      const value = args[index + 1];
      index += 1;
      if (value === undefined) {
        console.error("[spec] --audience 缺少取值");
        process.exit(2);
      }
      parseAudiences(value, audienceSink);
    } else if (arg === "--help" || arg === "-h") {
      printUsage();
      process.exit(0);
    } else {
      console.error(`[spec] 未知参数「${arg}」`);
      printUsage();
      process.exit(2);
    }
  }

  const audiences = audienceSink.size > 0 ? audienceSink : undefined;
  const target = path.resolve(REPO_ROOT, outPath ?? DEFAULT_OUT_PATH);
  const document = buildOpenApiDocument(OPERATIONS, {
    apiVersion: readApiVersion(REPO_ROOT),
    audiences,
  });
  const expected = serializeOpenApiDocument(document);

  if (check) {
    let actual: string;
    try {
      actual = readFileSync(target, "utf8");
    } catch {
      console.error(`[spec] 漂移门失败：${path.relative(REPO_ROOT, target)} 不存在（运行 pnpm spec:emit 生成）`);
      process.exit(1);
    }
    if (actual === expected) {
      console.log(`[spec] OpenAPI 无漂移（${OPERATIONS.length} 操作）`);
      process.exit(0);
    }
    console.error(`[spec] 漂移门失败：${path.relative(REPO_ROOT, target)} 与操作目录不一致`);
    console.error(diffSummary(expected, actual));
    console.error("[spec] 重生成：pnpm spec:emit");
    process.exit(1);
  }

  mkdirSync(path.dirname(target), { recursive: true });
  writeFileSync(target, expected, "utf8");
  const count = audiences
    ? OPERATIONS.filter((op) => audiences.has(op.audience)).length
    : OPERATIONS.length;
  console.log(
    `[spec] 已写出 ${path.relative(REPO_ROOT, target)}（${count}/${OPERATIONS.length} 操作${audiences ? `，audience=${[...audiences].join(",")}` : ""}）`,
  );
}
