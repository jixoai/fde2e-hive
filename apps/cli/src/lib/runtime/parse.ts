/**
 * 严格解析（design §6.2/§6.3）：未知 flag/命令 → UsageError（exit 2）；
 * 支持 `--flag value` / `--flag=value` / `-f` 短别名 / `--no-<flag>` 布尔否定 /
 * `--` 终止旗标 / `--token` 类 optionalValue（TTY 掩码 / 非 TTY stdin 由调用方补全）。
 *
 * 必填校验只产出「缺什么」（missingRequired*）；交互补全或非 TTY 报错由 run.ts 决策
 * （非 TTY 缺参 MUST NOT 等待，退出码 2）。
 */
import { UsageError } from "../errors.ts";
import type { CommandArgument, FlagSpec } from "./types.ts";

export type ParseInput = {
  /** 命令词之后（含旗标与位置参数）的原始 argv 片段 */
  argv: readonly string[];
  flags: readonly FlagSpec[];
  args: readonly CommandArgument[];
};

export type ParseResult = {
  flags: Record<string, unknown>;
  args: Record<string, string>;
  positionals: string[];
  /** optionalValue 旗标已给出但未带值（如 `--token` 单独出现） */
  providedWithoutValue: string[];
  missingRequiredFlags: FlagSpec[];
  missingRequiredArgs: CommandArgument[];
};

function findFlag(flags: readonly FlagSpec[], name: string): FlagSpec | undefined {
  return flags.find((flag) => flag.name === name);
}

function findFlagByAlias(flags: readonly FlagSpec[], alias: string): FlagSpec | undefined {
  return flags.find((flag) => flag.alias === alias);
}

function choicesSuffix(spec: FlagSpec): string {
  return spec.choices !== undefined && spec.choices.length > 0
    ? `（可选值：${spec.choices.join("|")}）`
    : "";
}

function coerceValue(spec: FlagSpec, raw: string): unknown {
  switch (spec.kind) {
    case "number": {
      const trimmed = raw.trim();
      const value = Number(trimmed);
      if (trimmed.length === 0 || Number.isNaN(value)) {
        throw new UsageError(`「--${spec.name}」须为数字：${raw}`);
      }
      return value;
    }
    case "integer": {
      const trimmed = raw.trim();
      if (!/^-?\d+$/.test(trimmed)) {
        throw new UsageError(`「--${spec.name}」须为整数：${raw}`);
      }
      return Number(trimmed);
    }
    case "array":
    case "object": {
      try {
        return JSON.parse(raw);
      } catch {
        throw new UsageError(`「--${spec.name}」须为合法 JSON：${raw}`);
      }
    }
    default:
      return raw;
  }
}

function validateChoices(spec: FlagSpec, value: unknown): void {
  if (spec.choices === undefined || spec.choices.length === 0) return;
  if (typeof value !== "string" || !spec.choices.includes(value)) {
    throw new UsageError(
      `「--${spec.name}」值非法：${String(value)}${choicesSuffix(spec)}`,
    );
  }
}

/** 单值强制转换（交互补全路径亦复用：把用户输入字符串按旗标 kind 解析） */
export function coerceFlagValue(spec: FlagSpec, raw: string): unknown {
  const value = coerceValue(spec, raw);
  validateChoices(spec, value);
  return value;
}

function assignValue(
  values: Record<string, unknown>,
  providedWithoutValue: string[],
  spec: FlagSpec,
  raw: string | undefined,
): void {
  if (raw === undefined) {
    if (spec.optionalValue === true) {
      if (!providedWithoutValue.includes(spec.name)) providedWithoutValue.push(spec.name);
      return;
    }
    throw new UsageError(`选项「--${spec.name}」缺少取值`);
  }
  const value = spec.kind === "boolean" ? true : coerceValue(spec, raw);
  validateChoices(spec, value);
  if (spec.multiple === true) {
    const existing = values[spec.name];
    values[spec.name] = Array.isArray(existing) ? [...existing, value] : [value];
  } else {
    values[spec.name] = value;
  }
}

export function parseArgs(input: ParseInput): ParseResult {
  const { argv, flags, args } = input;
  const values: Record<string, unknown> = {};
  const providedWithoutValue: string[] = [];
  const positionals: string[] = [];

  let index = 0;
  while (index < argv.length) {
    const token = argv[index];
    if (token === undefined) break;
    if (token === "--") {
      positionals.push(...argv.slice(index + 1));
      break;
    }
    if (token.startsWith("--")) {
      const rawName = token.slice(2);
      const eq = rawName.indexOf("=");
      let name = eq >= 0 ? rawName.slice(0, eq) : rawName;
      let inline: string | undefined = eq >= 0 ? rawName.slice(eq + 1) : undefined;
      let negate = false;
      if (name.startsWith("no-")) {
        const baseName = name.slice(3);
        const baseSpec = findFlag(flags, baseName);
        if (baseSpec !== undefined && baseSpec.kind === "boolean") {
          negate = true;
          name = baseName;
        }
      }
      const spec = findFlag(flags, name);
      if (spec === undefined) throw new UsageError(`未知选项：--${name}`);
      if (negate) {
        if (inline !== undefined) throw new UsageError(`布尔选项「--no-${name}」不接受取值`);
        values[name] = false;
        index += 1;
        continue;
      }
      if (spec.kind === "boolean") {
        if (inline !== undefined) throw new UsageError(`布尔选项「--${name}」不接受取值`);
        assignValue(values, providedWithoutValue, spec, "true");
        index += 1;
        continue;
      }
      if (inline === undefined) {
        const next = argv[index + 1];
        const negativeNumber =
          next !== undefined && (spec.kind === "number" || spec.kind === "integer") && /^-\d/.test(next);
        const looksLikeFlag =
          next !== undefined && (next.startsWith("--") || (next.startsWith("-") && next.length > 1)) && !negativeNumber;
        if (next !== undefined && !looksLikeFlag) {
          inline = next;
          index += 1;
        }
      }
      assignValue(values, providedWithoutValue, spec, inline);
      index += 1;
      continue;
    }
    if (token.startsWith("-") && token.length > 1) {
      const alias = token.slice(1);
      const spec = findFlagByAlias(flags, alias);
      if (spec === undefined) throw new UsageError(`未知选项：-${alias}`);
      if (spec.kind === "boolean") {
        values[spec.name] = true;
      } else {
        const next = argv[index + 1];
        const looksLikeFlag = next !== undefined && next.startsWith("-") && next.length > 1;
        if (next !== undefined && !looksLikeFlag) {
          assignValue(values, providedWithoutValue, spec, next);
          index += 1;
        } else {
          assignValue(values, providedWithoutValue, spec, undefined);
        }
      }
      index += 1;
      continue;
    }
    positionals.push(token);
    index += 1;
  }

  // 位置参数 → 命名参数（变参收集剩余；多余即用法错误）
  const argsOut: Record<string, string> = {};
  let cursor = 0;
  for (const argSpec of args) {
    if (argSpec.variadic === true) {
      argsOut[argSpec.name] = positionals.slice(cursor).join(" ");
      cursor = positionals.length;
    } else {
      const value = positionals[cursor];
      if (value !== undefined) {
        argsOut[argSpec.name] = value;
        cursor += 1;
      }
    }
  }
  if (cursor < positionals.length) {
    throw new UsageError(`多余的参数：「${String(positionals[cursor])}」`);
  }

  const missingRequiredFlags = flags.filter((flag) => flag.required === true && values[flag.name] === undefined);
  const missingRequiredArgs = args.filter((arg) => arg.required && argsOut[arg.name] === undefined);

  return {
    flags: values,
    args: argsOut,
    positionals,
    providedWithoutValue,
    missingRequiredFlags,
    missingRequiredArgs,
  };
}
