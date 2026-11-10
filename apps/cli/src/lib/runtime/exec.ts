/**
 * 生成命令的执行器（design §3.1/§6.2）：字段旗标 → path/query/body；--dry-run 零网络；
 * 破坏性确认（仅 --force 可跳过）；--body（JSON 或 @文件）。
 */
import { readFileSync } from "node:fs";
import path from "node:path";
import { openApi } from "../api-access.ts";
import { substitutePathParams } from "../catalog.ts";
import { CliError, UsageError } from "../errors.ts";
import { banner, success } from "../ui/notices.ts";
import { writeStdoutPayload } from "../ui/output.ts";
import { createSpinner } from "../ui/spinner.ts";
import type {
  CommandArgument,
  CommandContext,
  CommandRun,
  FlagSpec,
  GeneratedOperation,
} from "./types.ts";
import { coerceFlagValue } from "./parse.ts";

export type BuiltRequest = {
  path: string;
  query?: Record<string, string | string[]>;
  body?: unknown;
};

function pathValue(operation: GeneratedOperation, name: string, ctx: CommandContext): string {
  const fromArg = ctx.args[name];
  if (fromArg !== undefined && fromArg.length > 0) return fromArg;
  const flagSpec = operation.flags.find((flag) => flag.in === "path" && flag.field === name);
  const value = flagSpec === undefined ? undefined : ctx.flags[flagSpec.name];
  if (value === undefined) {
    // 解析期必填校验已拦截；此处为防御（避免生成物与运行时脱节时打出坏 URL）
    throw new UsageError(`缺少路径参数：${name}`);
  }
  return String(value);
}

function resolvePath(operation: GeneratedOperation, ctx: CommandContext): string {
  return substitutePathParams(operation.path, (name) =>
    encodeURIComponent(pathValue(operation, name, ctx)),
  );
}

function buildQuery(operation: GeneratedOperation, ctx: CommandContext): Record<string, string | string[]> | undefined {
  const query: Record<string, string | string[]> = {};
  for (const flag of operation.flags) {
    if (flag.in !== "query") continue;
    const value = ctx.flags[flag.name];
    if (value === undefined) continue;
    if (Array.isArray(value)) query[flag.name] = value.map((item) => String(item));
    else if (typeof value === "boolean") query[flag.name] = value ? "true" : "false";
    else query[flag.name] = String(value);
  }
  return Object.keys(query).length > 0 ? query : undefined;
}

function readBodyFile(ctx: CommandContext, file: string): string {
  const resolved = path.resolve(ctx.cwd, file);
  try {
    return readFileSync(resolved, "utf8");
  } catch {
    throw new UsageError(`无法读取 --body 文件：${resolved}`);
  }
}

function buildBody(operation: GeneratedOperation, ctx: CommandContext): unknown {
  const hasBodyFields = operation.flags.some((flag) => flag.in === "body");
  const fieldValues: Record<string, unknown> = {};
  for (const flag of operation.flags) {
    if (flag.in !== "body" || flag.field === undefined) continue;
    const value = ctx.flags[flag.name];
    if (value !== undefined) fieldValues[flag.field] = value;
  }
  const rawBodyFlag = ctx.flags["body"];
  if (typeof rawBodyFlag === "string" && rawBodyFlag.length > 0) {
    const source = rawBodyFlag.startsWith("@") ? readBodyFile(ctx, rawBodyFlag.slice(1)) : rawBodyFlag;
    let parsed: unknown;
    try {
      parsed = JSON.parse(source);
    } catch {
      throw new UsageError("--body 不是合法 JSON（字符串直给或 @文件 路径）");
    }
    if (parsed === null || typeof parsed !== "object" || Array.isArray(parsed)) {
      throw new UsageError("--body 须为 JSON 对象");
    }
    // 字段旗标优先于 --body 提供的同名字段
    return { ...(parsed as Record<string, unknown>), ...fieldValues };
  }
  if (hasBodyFields) return fieldValues;
  return undefined;
}

export function buildRequestInputs(operation: GeneratedOperation, ctx: CommandContext): BuiltRequest {
  const built: BuiltRequest = { path: resolvePath(operation, ctx) };
  const query = buildQuery(operation, ctx);
  if (query !== undefined) built.query = query;
  const body = buildBody(operation, ctx);
  if (body !== undefined) built.body = body;
  return built;
}

/** --dry-run 预览（method/path/query/body 摘要；退出 0，零网络） */
export function buildDryRunPlan(operation: GeneratedOperation, ctx: CommandContext): Record<string, unknown> {
  const inputs = buildRequestInputs(operation, ctx);
  const plan: Record<string, unknown> = {
    dryRun: true,
    method: operation.method,
    path: inputs.path,
  };
  if (inputs.query !== undefined) plan.query = inputs.query;
  if (inputs.body !== undefined) plan.body = inputs.body;
  return plan;
}

export function verbLabel(method: GeneratedOperation["method"]): string {
  if (method === "GET") return "Loading";
  if (method === "DELETE") return "Deleting";
  return "Saving";
}

/** 破坏性确认：仅 --force/-f 可跳过；非交互 → `non-interactive; pass --force to confirm`（exit 1） */
export async function confirmDestructive(operation: GeneratedOperation, ctx: CommandContext): Promise<void> {
  if (ctx.flags.force === true) return;
  if (!ctx.interactive) {
    throw new CliError("non-interactive; pass --force to confirm");
  }
  banner(ctx);
  const confirmed = await ctx.ask.confirm({ message: `确认执行：${operation.summary}？`, default: false });
  if (!confirmed) {
    ctx.stderr.write("└ Aborted.\n");
    throw new CliError("已中止（用户拒绝确认）", { alreadyRendered: true });
  }
}

/** 生成命令执行器（唯一请求路径：lib/api-access.ts → lib/api.ts） */
export function createGeneratedRunner(operation: GeneratedOperation): CommandRun {
  return async (ctx) => {
    if (ctx.dryRun) {
      writeStdoutPayload(ctx, buildDryRunPlan(operation, ctx));
      return 0;
    }
    if (operation.destructive) {
      await confirmDestructive(operation, ctx);
    }
    const { client } = await openApi(ctx);
    const spinner = createSpinner({ stderr: ctx.stderr, env: ctx.env, quiet: ctx.quiet }, verbLabel(operation.method));
    spinner.start();
    try {
      const inputs = buildRequestInputs(operation, ctx);
      const { payload } = await client.request({
        method: operation.method,
        path: inputs.path,
        query: inputs.query,
        body: inputs.body,
      });
      spinner.stop();
      writeStdoutPayload(ctx, payload);
      if (operation.method !== "GET") success(ctx, operation.summary);
      return 0;
    } catch (err) {
      spinner.stop();
      throw err;
    }
  };
}

/**
 * 必填补全：TTY → 交互询问（text/枚举选择/掩码）；非 TTY → UsageError（exit 2，MUST NOT 等待）。
 * 枚举缺失错误附全部合法值；敏感字段（secret）走掩码。
 */
export async function resolveMissingInputs(input: {
  missingFlags: readonly FlagSpec[];
  missingArgs: readonly CommandArgument[];
  ctx: CommandContext;
}): Promise<void> {
  const { ctx } = input;
  const missingFlags = [...input.missingFlags];
  const missingArgs = [...input.missingArgs];
  if (missingFlags.length === 0 && missingArgs.length === 0) return;

  if (!ctx.interactive) {
    const flag = missingFlags[0];
    if (flag !== undefined) {
      const choices =
        flag.choices !== undefined && flag.choices.length > 0 ? `（可选值：${flag.choices.join("|")}）` : "";
      throw new UsageError(`--${flag.name} is required${choices}`, {
        hint: "非 TTY 环境：请显式提供该选项。",
      });
    }
    const arg = missingArgs[0];
    throw new UsageError(`缺少必填参数：<${arg?.name ?? "?"}>`, {
      hint: "非 TTY 环境：请显式提供该参数。",
    });
  }

  for (const flag of missingFlags) {
    let value: string;
    if (flag.secret === true) {
      value = await ctx.ask.masked({ message: `请输入 --${flag.name}` });
    } else if (flag.choices !== undefined && flag.choices.length > 0) {
      value = await ctx.ask.select({ message: `请选择 --${flag.name}`, choices: flag.choices });
    } else {
      value = await ctx.ask.text({ message: `请输入 --${flag.name}` });
    }
    if (value.length === 0) throw new UsageError(`--${flag.name} is required`);
    ctx.flags[flag.name] = coerceFlagValue(flag, value);
  }
  for (const arg of missingArgs) {
    const value = await ctx.ask.text({ message: `请输入 <${arg.name}>` });
    if (value.length === 0) throw new UsageError(`缺少必填参数：<${arg.name}>`);
    ctx.args[arg.name] = value;
  }
}
