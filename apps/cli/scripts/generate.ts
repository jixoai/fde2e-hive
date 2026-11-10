#!/usr/bin/env node
/**
 * CLI 命令树生成器（change hive-cli 波 C；design §1 C1/C2）。
 *
 * 输入（唯一信源链）：`openapi/hive.openapi.json`（← apps/api/src/spec/operations.ts）
 *                      ＋ `src/commands/hand-written.ts`（手写注册表，纯数据）
 * 输出（committed、**禁手改**；本脚本整体清理重写）：
 *   src/commands/_generated/_operations/<operationId>.ts   每操作一个模块
 *   src/commands/_generated/index.ts                       根索引（GENERATED_OPERATIONS）
 *   src/commands/_generated/_meta/commands.json            全量目录（生成 + 手写；搜索/补全索引）
 *   src/commands/_generated/_meta/schemas.json             每操作 schema（flag ↔ path/query/body 映射）
 *   src/commands/_generated/_meta/hand-written-commands.json 手写注册表快照（审阅/对表用）
 *
 * 生成期门（违反即失败，退出 1）：
 *   - API 字段名占用保留名/单字母/experimental-*（点名操作与字段）；
 *   - 同命令内旗标重名；命令路径冲突；手写 root × 生成 root 冲突；
 *   - 手写注册表 loader 键缺失/锚点缺失（lintHandWritten）。
 *
 * 用法（仓根或 apps/cli 内）：
 *   node scripts/generate.ts                  # 重写生成物
 *   node scripts/generate.ts --check          # 漂移门：无 diff 0；有 diff/缺失/多余文件 → 1
 *   node scripts/generate.ts --out <dir>      # 自定义输出目录（测试）
 *   node scripts/generate.ts --openapi <file> # 自定义 openapi 输入（测试）
 *   node scripts/generate.ts --audiences user,admin   # 命令树受众（默认 user,admin）
 *
 * 幂等纪律：输出由输入纯函数派生（无时间戳/环境差异）；连跑两次字节一致。
 */
import { mkdirSync, readFileSync, readdirSync, rmSync, statSync, writeFileSync } from "node:fs";
import path from "node:path";
import { fileURLToPath, pathToFileURL } from "node:url";
import { HAND_WRITTEN_COMMANDS, type HandWrittenCommand } from "../src/commands/hand-written.ts";
import { isReservedForField, kebabCase } from "../src/lib/global-options.ts";
import { BUILTIN_PRODUCTS, lintBuiltinProducts } from "../src/products/registry.ts";
import type {
  CommandArgument,
  FlagKind,
  FlagSpec,
  OperationErrorEntry,
} from "../src/lib/runtime/types.ts";

/* ------------------------------------------------------------------ 常量 */

export const SCRIPT_DIR = path.dirname(fileURLToPath(import.meta.url));
export const CLI_ROOT = path.resolve(SCRIPT_DIR, "..");
export const REPO_ROOT = path.resolve(CLI_ROOT, "..", "..");
export const DEFAULT_OPENAPI_REL = "openapi/hive.openapi.json";
export const DEFAULT_OUT_REL = "src/commands/_generated";
export const GENERATOR_ID = "apps/cli/scripts/generate.ts";

/** 命令树受众（用户命令面）：public（浏览器会话/注册面）与 internal（运维面）不下发 */
export const DEFAULT_AUDIENCES = ["user", "admin"] as const;

/**
 * 不下发命令树的根命令（即使受众匹配）：
 * - `auth`：hive auth 是**手写**根命令族（login/logout/whoami；design §3.2），
 *   API 的 auth 会话操作（密码修改等）属浏览器流程，命令行入口由手写命令承载；
 * - `system`/`auth-worker`：internal 受众，已被受众过滤排除（此处双保险）。
 */
export const EXCLUDED_GENERATED_ROOTS = new Set(["auth", "system", "auth-worker"]);

/* ------------------------------------------------------------- openapi 类型 */

type JsonSchemaNode = {
  type?: string | string[];
  description?: string;
  enum?: unknown[];
  format?: string;
  properties?: Record<string, JsonSchemaNode>;
  required?: string[];
  items?: JsonSchemaNode;
};

type OpenApiParameter = {
  name: string;
  in: "path" | "query" | "header" | "cookie";
  required?: boolean;
  description?: string;
  schema?: JsonSchemaNode;
};

type OpenApiOperation = {
  operationId: string;
  tags?: string[];
  summary?: string;
  parameters?: OpenApiParameter[];
  requestBody?: { required?: boolean; content?: Record<string, { schema?: JsonSchemaNode }> };
  responses?: Record<string, { "x-hive-error-codes"?: string[] }>;
  "x-hive-audience"?: string;
  "x-hive-name"?: string;
  "x-hive-scopes"?: string[];
  "x-hive-destructive"?: boolean;
};

export type OpenApiDoc = {
  openapi: string;
  info?: { version?: string };
  paths: Record<string, Record<string, OpenApiOperation>>;
};

export type GeneratedFile = { path: string; content: string };

export type BuildInputs = {
  openapi: OpenApiDoc;
  handWritten: readonly HandWrittenCommand[];
  audiences?: readonly string[];
  openapiRelPath?: string;
};

/* --------------------------------------------------------------- 字段映射 */

const METHOD_ORDER = ["get", "post", "put", "patch", "delete"] as const;

function firstType(schema: JsonSchemaNode | undefined): string {
  const type = schema?.type;
  if (Array.isArray(type)) return type.find((item) => item !== "null") ?? "string";
  return typeof type === "string" ? type : "string";
}

function flagKindOf(schema: JsonSchemaNode | undefined): FlagKind {
  switch (firstType(schema)) {
    case "number":
      return "number";
    case "integer":
      return "integer";
    case "boolean":
      return "boolean";
    case "array":
      return "array";
    case "object":
      return "object";
    default:
      return "string";
  }
}

function choicesOf(schema: JsonSchemaNode | undefined): string[] | undefined {
  if (schema?.enum === undefined || schema.enum.length === 0) return undefined;
  return schema.enum.map((value) => String(value));
}

/** 字段名 → 旗标（kebab-case；保留名门在此报错点名） */
function fieldFlag(
  operationId: string,
  fieldName: string,
  where: "path" | "query" | "body",
  schema: JsonSchemaNode | undefined,
  required: boolean,
): FlagSpec {
  const flagName = kebabCase(fieldName);
  const verdict = isReservedForField(flagName);
  if (verdict.reserved) {
    throw new Error(
      `操作「${operationId}」的${where === "path" ? "路径" : where === "query" ? "查询" : "请求体"}字段「${fieldName}」` +
        `派生旗标 --${flagName} 占用保留名：${verdict.reason}（请改造字段名或追加生成期例外）`,
    );
  }
  const flag: FlagSpec = {
    name: flagName,
    kind: flagKindOf(schema),
    field: fieldName,
    in: where,
  };
  if (required) flag.required = true;
  if (schema?.description !== undefined) flag.description = schema.description;
  const choices = choicesOf(schema);
  if (choices !== undefined) flag.choices = choices;
  return flag;
}

/** 生成操作的 args/flags（path 末段参数 → 位置参数；其余 path/query/body 字段 → 旗标） */
export function mapOperationFields(operationId: string, operation: OpenApiOperation): {
  args: CommandArgument[];
  flags: FlagSpec[];
} {
  const parameters = operation.parameters ?? [];
  const pathParams = parameters.filter((parameter) => parameter.in === "path");
  const queryParams = parameters.filter((parameter) => parameter.in === "query");
  const args: CommandArgument[] = [];
  const flags: FlagSpec[] = [];

  // path 末段参数 → 位置参数；其余 path 参数 → 必填旗标（design §3.1）
  const lastPathParam = pathParams[pathParams.length - 1];
  for (const parameter of pathParams) {
    if (parameter === lastPathParam) {
      const arg: CommandArgument = { name: parameter.name, required: true };
      if (parameter.description !== undefined) arg.description = parameter.description;
      args.push(arg);
    } else {
      flags.push(fieldFlag(operationId, parameter.name, "path", parameter.schema, true));
    }
  }
  for (const parameter of queryParams) {
    flags.push(fieldFlag(operationId, parameter.name, "query", parameter.schema, parameter.required === true));
  }

  const bodySchema = operation.requestBody?.content?.["application/json"]?.schema;
  if (bodySchema?.properties !== undefined) {
    const requiredList = new Set(bodySchema.required ?? []);
    for (const [fieldName, fieldSchema] of Object.entries(bodySchema.properties)) {
      flags.push(fieldFlag(operationId, fieldName, "body", fieldSchema, requiredList.has(fieldName)));
    }
  }

  const seen = new Set<string>();
  for (const flag of flags) {
    if (seen.has(flag.name)) {
      throw new Error(`操作「${operationId}」内旗标重名：--${flag.name}（字段名 kebab-case 后冲突）`);
    }
    seen.add(flag.name);
  }
  return { args, flags };
}

/* ------------------------------------------------------------ 生成物构建 */

type OperationEntry = {
  operationId: string;
  method: string;
  path: string;
  group: string[];
  name: string;
  summary: string;
  audience: string;
  scopes: string[];
  destructive: boolean;
  responseStatus: number;
  args: CommandArgument[];
  flags: FlagSpec[];
  errors: OperationErrorEntry[];
};

/** 从 openapi 操作派生命令条目（含受众/保留根过滤与字段映射） */
export function toOperationEntry(
  operationId: string,
  method: string,
  operation: OpenApiOperation,
): OperationEntry | null {
  const tags = operation.tags ?? [];
  const name = operation["x-hive-name"];
  if (tags.length === 0 || name === undefined) return null;
  const root = tags[0] ?? "";
  if (EXCLUDED_GENERATED_ROOTS.has(root)) return null;
  const { args, flags } = mapOperationFields(operationId, operation);

  const errors: OperationErrorEntry[] = [];
  for (const [statusText, response] of Object.entries(operation.responses ?? {})) {
    const codes = response["x-hive-error-codes"];
    if (Array.isArray(codes) && codes.length > 0) {
      errors.push({ status: Number(statusText), codes: [...codes] });
    }
  }
  errors.sort((a, b) => a.status - b.status);
  const successStatus = Object.keys(operation.responses ?? {})
    .map((status) => Number(status))
    .filter((status) => status >= 200 && status < 300)
    .sort((a, b) => a - b)[0];

  return {
    operationId,
    method,
    path: "",
    group: [...tags],
    name,
    summary: operation.summary ?? `${tags.join(" ")} ${name}`,
    audience: operation["x-hive-audience"] ?? "internal",
    scopes: [...(operation["x-hive-scopes"] ?? [])],
    destructive: operation["x-hive-destructive"] === true,
    responseStatus: successStatus ?? 200,
    args,
    flags,
    errors,
  };
}

/** openapi 文档 → 生成物文件集（纯函数；同输入必同输出） */
export function buildGeneratedFiles(inputs: BuildInputs): GeneratedFile[] {
  const audiences = new Set(inputs.audiences ?? DEFAULT_AUDIENCES);
  const operations: OperationEntry[] = [];

  for (const [openApiPath, pathItem] of Object.entries(inputs.openapi.paths).sort(([a], [b]) =>
    a < b ? -1 : a > b ? 1 : 0,
  )) {
    for (const method of METHOD_ORDER) {
      const operation = pathItem[method] as OpenApiOperation | undefined;
      if (operation === undefined) continue;
      const audience = operation["x-hive-audience"] ?? "internal";
      if (!audiences.has(audience)) continue;
      const entry = toOperationEntry(operation.operationId, method.toUpperCase(), operation);
      if (entry === null) continue;
      entry.path = openApiPath;
      operations.push(entry);
    }
  }

  // 命令路径排序（确定性）；冲突即失败
  const commandKey = (entry: OperationEntry): string => [...entry.group, entry.name].join(" ");
  operations.sort((a, b) => {
    const keyA = commandKey(a);
    const keyB = commandKey(b);
    return keyA < keyB ? -1 : keyA > keyB ? 1 : 0;
  });
  const byCommand = new Map<string, string>();
  for (const entry of operations) {
    const key = commandKey(entry);
    const owner = byCommand.get(key);
    if (owner !== undefined) {
      throw new Error(`命令路径冲突：hive ${key} 被「${owner}」与「${entry.operationId}」同时登记`);
    }
    byCommand.set(key, entry.operationId);
  }

  // 手写注册表 lint（root 冲突/loader/锚点/别名）
  const generatedRootNames = new Set(operations.map((entry) => entry.group[0] ?? ""));
  const problems = lintHandWrittenForGenerator(inputs.handWritten, generatedRootNames);
  if (problems.length > 0) {
    throw new Error(`手写注册表 lint 失败：\n- ${problems.join("\n- ")}`);
  }

  // 内置产品注册表命名冲突 lint（产品名不得占用内建命令/别名；design §3.2 命名纪律）
  const commandNames = new Set(generatedRootNames);
  for (const entry of inputs.handWritten) {
    if (entry.kind !== "root") continue;
    commandNames.add(entry.name);
    for (const alias of entry.aliases ?? []) commandNames.add(alias.name);
  }
  const productProblems = lintBuiltinProducts(BUILTIN_PRODUCTS, { commandNames });
  if (productProblems.length > 0) {
    throw new Error(`产品注册表 lint 失败：\n- ${productProblems.join("\n- ")}`);
  }

  const files: GeneratedFile[] = [];
  for (const entry of operations) {
    files.push({ path: `_operations/${entry.operationId}.ts`, content: renderOperationModule(entry) });
  }
  files.push({ path: "index.ts", content: renderIndex(operations) });
  files.push({ path: "_meta/commands.json", content: renderCommandsMeta(operations, inputs) });
  files.push({ path: "_meta/schemas.json", content: renderSchemasMeta(operations) });
  files.push({
    path: "_meta/hand-written-commands.json",
    content: `${JSON.stringify({ schemaVersion: 1, generator: GENERATOR_ID, commands: inputs.handWritten }, null, 2)}\n`,
  });
  return files;
}

/** 生成器内的手写注册表 lint（与 lib/runtime/tree.ts 的运行时 lint 同构；此处不 import 运行时实现避免装载命令树） */
function lintHandWrittenForGenerator(
  entries: readonly HandWrittenCommand[],
  generatedRootNames: ReadonlySet<string>,
): string[] {
  const problems: string[] = [];
  const rootNames = new Set<string>();
  const aliasNames = new Set<string>();
  for (const entry of entries) {
    if (entry.kind === "root") {
      if (rootNames.has(entry.name)) problems.push(`手写 root 重复：「${entry.name}」`);
      rootNames.add(entry.name);
      if (entry.loader === undefined) problems.push(`手写 root「${entry.name}」缺少 loader 键`);
      if (generatedRootNames.has(entry.name)) {
        problems.push(`手写 root「${entry.name}」与生成命令根冲突`);
      }
      const leafNames = new Set<string>();
      for (const leaf of entry.leaves ?? []) {
        if (leafNames.has(leaf.name)) problems.push(`手写 root「${entry.name}」叶重复：「${leaf.name}」`);
        leafNames.add(leaf.name);
      }
      for (const alias of entry.aliases ?? []) {
        if (aliasNames.has(alias.name)) problems.push(`手写别名重复：「${alias.name}」`);
        aliasNames.add(alias.name);
        if (generatedRootNames.has(alias.name)) {
          problems.push(`手写别名「${alias.name}」与生成命令根冲突`);
        }
        if (!leafNames.has(alias.target[alias.target.length - 1] ?? "")) {
          problems.push(`手写别名「${alias.name}」指向不存在的叶：${alias.target.join(" ")}`);
        }
      }
    } else if (entry.anchor === undefined || entry.anchor.length === 0) {
      problems.push(`${entry.kind}「${entry.name}」缺少 anchor（挂载锚点）`);
    }
  }
  for (const alias of aliasNames) {
    if (rootNames.has(alias)) problems.push(`手写别名「${alias}」与手写 root 冲突`);
  }
  return problems;
}

/* ---------------------------------------------------------------- 渲染器 */

const GENERATED_BANNER = [
  "/* 生成物：禁手改（change hive-cli design §1 C1；生成前整体清理重写）。",
  ` * 来源：${DEFAULT_OPENAPI_REL}（apps/api/src/spec/operations.ts 操作目录单一信源）。`,
  " * 重生成：pnpm --filter @fde2e-hive/cli generate（漂移门：generate --check）。 */",
].join("\n");

function renderOperationModule(entry: OperationEntry): string {
  const payload = {
    operationId: entry.operationId,
    method: entry.method,
    path: entry.path,
    group: entry.group,
    name: entry.name,
    summary: entry.summary,
    audience: entry.audience,
    scopes: entry.scopes,
    destructive: entry.destructive,
    responseStatus: entry.responseStatus,
    args: entry.args,
    flags: entry.flags,
    errors: entry.errors,
  };
  return [
    GENERATED_BANNER,
    'import type { GeneratedOperation } from "../../../lib/runtime/types.ts";',
    "",
    "export const operation: GeneratedOperation = " + JSON.stringify(payload, null, 2) + ";",
    "",
  ].join("\n");
}

function renderIndex(operations: readonly OperationEntry[]): string {
  const lines: string[] = [GENERATED_BANNER, ""];
  for (const entry of operations) {
    lines.push(`import { operation as ${entry.operationId} } from "./_operations/${entry.operationId}.ts";`);
  }
  lines.push('import type { GeneratedOperation } from "../../lib/runtime/types.ts";', "");
  lines.push("export const GENERATED_OPERATIONS: readonly GeneratedOperation[] = [");
  for (const entry of operations) {
    lines.push(`  ${entry.operationId},`);
  }
  lines.push("];", "");
  return lines.join("\n");
}

type CommandsEntry = {
  kind: "generated" | "handwritten";
  command: string[];
  usage: string;
  summary: string;
  hidden: boolean;
  keywords?: string[];
  operationId?: string;
  method?: string;
  path?: string;
  audience?: string;
  scopes?: string[];
  destructive?: boolean;
  source?: string;
};

function handwrittenEntries(entries: readonly HandWrittenCommand[]): CommandsEntry[] {
  const out: CommandsEntry[] = [];
  for (const entry of entries) {
    if (entry.kind !== "root") continue;
    const leaves = entry.leaves ?? [];
    if (leaves.length === 0) {
      // root 自身即命令（如 schema/complete）：self 条目
      const item: CommandsEntry = {
        kind: "handwritten",
        command: [entry.name],
        usage: `hive ${entry.name}`,
        summary: entry.summary,
        hidden: entry.hidden === true,
        source: "self",
      };
      if (entry.keywords !== undefined) item.keywords = [...entry.keywords];
      out.push(item);
    } else {
      for (const leaf of leaves) {
        const item: CommandsEntry = {
          kind: "handwritten",
          command: [entry.name, leaf.name],
          usage: `hive ${entry.name} ${leaf.name}`,
          summary: leaf.summary,
          hidden: leaf.hidden === true || entry.hidden === true,
          source: "registry",
        };
        const keywords = [...(leaf.keywords ?? []), ...(entry.keywords ?? [])];
        if (keywords.length > 0) item.keywords = keywords;
        out.push(item);
      }
    }
    for (const alias of entry.aliases ?? []) {
      out.push({
        kind: "handwritten",
        command: [alias.name],
        usage: `hive ${alias.name}`,
        summary: `别名 → hive ${alias.target.join(" ")}`,
        hidden: alias.hidden !== false,
        source: "alias",
      });
    }
  }
  return out;
}

function renderCommandsMeta(operations: readonly OperationEntry[], inputs: BuildInputs): string {
  const generated: CommandsEntry[] = operations.map((entry) => ({
    kind: "generated",
    command: [...entry.group, entry.name],
    usage: `hive ${[...entry.group, entry.name].join(" ")}`,
    summary: entry.summary,
    hidden: false,
    operationId: entry.operationId,
    method: entry.method,
    path: entry.path,
    audience: entry.audience,
    scopes: entry.scopes,
    destructive: entry.destructive,
  }));
  const meta = {
    schemaVersion: 1,
    generator: GENERATOR_ID,
    catalogue: {
      openapi: inputs.openapiRelPath ?? DEFAULT_OPENAPI_REL,
      apiVersion: inputs.openapi.info?.version ?? "0.0.0",
      audiences: [...(inputs.audiences ?? DEFAULT_AUDIENCES)],
      operationCount: countOpenApiOperations(inputs.openapi),
      commandCount: generated.length + handwrittenEntries(inputs.handWritten).length,
    },
    commands: [...generated, ...handwrittenEntries(inputs.handWritten)],
  };
  return `${JSON.stringify(meta, null, 2)}\n`;
}

function countOpenApiOperations(openapi: OpenApiDoc): number {
  let count = 0;
  for (const pathItem of Object.values(openapi.paths)) {
    for (const method of METHOD_ORDER) {
      if (pathItem[method] !== undefined) count += 1;
    }
  }
  return count;
}

function renderSchemasMeta(operations: readonly OperationEntry[]): string {
  const schemas: Record<string, unknown> = {};
  for (const entry of operations) {
    schemas[entry.operationId] = {
      operationId: entry.operationId,
      command: [...entry.group, entry.name],
      usage: `hive ${[...entry.group, entry.name].join(" ")}`,
      method: entry.method,
      path: entry.path,
      summary: entry.summary,
      audience: entry.audience,
      scopes: entry.scopes,
      destructive: entry.destructive,
      args: entry.args,
      flags: entry.flags,
      responseStatus: entry.responseStatus,
      errors: entry.errors,
    };
  }
  const meta = { schemaVersion: 1, generator: GENERATOR_ID, operations: schemas };
  return `${JSON.stringify(meta, null, 2)}\n`;
}

/* ------------------------------------------------------------- 读写/漂移门 */

export function readOpenApi(file: string): OpenApiDoc {
  const text = readFileSync(file, "utf8");
  return JSON.parse(text) as OpenApiDoc;
}

export function writeGeneratedFiles(outDir: string, files: readonly GeneratedFile[]): void {
  rmSync(outDir, { recursive: true, force: true });
  for (const file of files) {
    const target = path.join(outDir, file.path);
    mkdirSync(path.dirname(target), { recursive: true });
    writeFileSync(target, file.content, "utf8");
  }
}

function listFilesRecursive(dir: string, base = dir): string[] {
  const out: string[] = [];
  let entries: string[];
  try {
    entries = readdirSync(dir);
  } catch {
    return out;
  }
  for (const name of entries) {
    const full = path.join(dir, name);
    if (statSync(full).isDirectory()) {
      out.push(...listFilesRecursive(full, base));
    } else {
      out.push(path.relative(base, full).split(path.sep).join("/"));
    }
  }
  return out;
}

/** 漂移门：期望文件集 vs 落盘（缺失/内容漂移/多余文件均是漂移） */
export function checkGeneratedFiles(outDir: string, files: readonly GeneratedFile[]): string[] {
  const drift: string[] = [];
  const expected = new Map(files.map((file) => [file.path, file.content]));
  for (const [relative, content] of expected) {
    const target = path.join(outDir, relative);
    let actual: string | null = null;
    try {
      actual = readFileSync(target, "utf8");
    } catch {
      actual = null;
    }
    if (actual === null) drift.push(`缺失：${relative}`);
    else if (actual !== content) drift.push(`内容漂移：${relative}`);
  }
  for (const relative of listFilesRecursive(outDir)) {
    if (!expected.has(relative)) drift.push(`多余文件（应移除或重生成）：${relative}`);
  }
  return drift.sort();
}

/* -------------------------------------------------------------------- main */

type MainOptions = {
  check: boolean;
  quiet: boolean;
  openapiPath: string;
  outDir: string;
  audiences: string[];
};

function parseMainOptions(argv: readonly string[]): MainOptions {
  const options: MainOptions = {
    check: false,
    quiet: false,
    openapiPath: path.resolve(REPO_ROOT, DEFAULT_OPENAPI_REL),
    outDir: path.resolve(CLI_ROOT, DEFAULT_OUT_REL),
    audiences: [...DEFAULT_AUDIENCES],
  };
  for (let index = 0; index < argv.length; index += 1) {
    const arg = argv[index];
    if (arg === "--check") options.check = true;
    else if (arg === "--quiet") options.quiet = true;
    else if (arg === "--openapi" || arg === "--out" || arg === "--audiences") {
      const value = argv[index + 1];
      index += 1;
      if (value === undefined) {
        throw new Error(`${arg} 缺少取值`);
      }
      if (arg === "--openapi") options.openapiPath = path.resolve(REPO_ROOT, value);
      else if (arg === "--out") options.outDir = path.resolve(CLI_ROOT, value);
      else options.audiences = value.split(",").map((item) => item.trim()).filter((item) => item.length > 0);
    } else if (arg === "--help" || arg === "-h") {
      console.log(
        [
          "用法：node scripts/generate.ts [--check] [--out <dir>] [--openapi <file>] [--audiences user,admin]",
          "  --check              漂移门（无 diff 0；缺失/漂移/多余文件 → 1）",
          "  --out <dir>          输出目录（默认 src/commands/_generated）",
          "  --openapi <file>     openapi 输入（默认 openapi/hive.openapi.json）",
          "  --audiences <list>   命令树受众（默认 user,admin）",
        ].join("\n"),
      );
      process.exit(0);
    } else {
      throw new Error(`未知参数「${arg}」`);
    }
  }
  return options;
}

export function main(argv: readonly string[] = process.argv.slice(2)): number {
  let options: MainOptions;
  try {
    options = parseMainOptions(argv);
  } catch (err) {
    console.error(`[cli] ${err instanceof Error ? err.message : String(err)}`);
    return 2;
  }
  try {
    const openapi = readOpenApi(options.openapiPath);
    const files = buildGeneratedFiles({
      openapi,
      handWritten: HAND_WRITTEN_COMMANDS,
      audiences: options.audiences,
    });
    if (options.check) {
      const drift = checkGeneratedFiles(options.outDir, files);
      if (drift.length === 0) {
        console.log(`[cli] 生成物无漂移（${files.length} 文件）`);
        return 0;
      }
      console.error(`[cli] 漂移门失败：${drift.length} 项`);
      for (const item of drift) console.error(`  - ${item}`);
      console.error("[cli] 重生成：pnpm --filter @fde2e-hive/cli generate");
      return 1;
    }
    writeGeneratedFiles(options.outDir, files);
    if (!options.quiet) {
      console.log(
        `[cli] 已生成 ${files.length} 文件 → ${path.relative(REPO_ROOT, options.outDir)}（受众 ${options.audiences.join(",")}）`,
      );
    }
    return 0;
  } catch (err) {
    console.error(`[cli] 生成失败：${err instanceof Error ? err.message : String(err)}`);
    return 1;
  }
}

if (process.argv[1] !== undefined && import.meta.url === pathToFileURL(process.argv[1]).href) {
  process.exitCode = main();
}
