/**
 * 手写命令：settings（全局配置读写；design §7.1）。
 * 写路径统一走 lib/config.ts（schema 校验 + 原子写 0600）；`path` 打印配置文件绝对路径。
 */
import { ALLOWED_CONFIG_KEYS, getConfigValue, readGlobalConfig, setConfigValue, unsetConfigValue, writeGlobalConfig } from "../lib/config.ts";
import { CliError } from "../lib/errors.ts";
import { globalConfigPath } from "../lib/paths.ts";
import { success } from "../lib/ui/notices.ts";
import { writeStdoutPayload } from "../lib/ui/output.ts";
import type { CommandContext, CommandNode } from "../lib/runtime/types.ts";

async function runGet(ctx: CommandContext): Promise<number> {
  const key = ctx.positionals[0];
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive settings get", key: key ?? null });
    return 0;
  }
  const config = readGlobalConfig(ctx.env);
  if (key === undefined) {
    writeStdoutPayload(ctx, config);
    return 0;
  }
  const { found, value } = getConfigValue(config, key);
  if (!found) {
    throw new CliError(`配置键未设置：${key}`, {
      hint: `查看全部：hive settings get；可用键：${ALLOWED_CONFIG_KEYS.join(" | ")}。`,
    });
  }
  if (typeof value === "string") {
    // 字符串直出（便于 shell 变量捕获）；其余类型走 JSON
    ctx.stdout.write(`${value}\n`);
  } else {
    writeStdoutPayload(ctx, value);
  }
  return 0;
}

async function runSet(ctx: CommandContext): Promise<number> {
  const key = ctx.args.key ?? "";
  const rawValue = ctx.args.value ?? "";
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive settings set", key, value: rawValue });
    return 0;
  }
  const config = readGlobalConfig(ctx.env);
  const next = setConfigValue(config, key, rawValue);
  writeGlobalConfig(ctx.env, next);
  success(ctx, `已写入 ${key}`);
  return 0;
}

async function runUnset(ctx: CommandContext): Promise<number> {
  const key = ctx.args.key ?? "";
  if (ctx.dryRun) {
    writeStdoutPayload(ctx, { dryRun: true, command: "hive settings unset", key });
    return 0;
  }
  const config = readGlobalConfig(ctx.env);
  const next = unsetConfigValue(config, key);
  writeGlobalConfig(ctx.env, next);
  success(ctx, `已删除 ${key}`);
  return 0;
}

async function runPath(ctx: CommandContext): Promise<number> {
  // 纯只读：dry-run 无差别（仍打印路径）
  ctx.stdout.write(`${globalConfigPath(ctx.env)}\n`);
  return 0;
}

export function createSettingsCommand(): CommandNode {
  return {
    name: "settings",
    children: [
      {
        name: "get",
        summary: "读取配置（无参数＝全量；有参数＝点路径键）",
        run: runGet,
        args: [
          {
            name: "key",
            required: false,
            description: `点路径键（${ALLOWED_CONFIG_KEYS.join(" | ")}）`,
          },
        ],
      },
      {
        name: "set",
        summary: "写入配置（JSON 优先解析；非法值拒绝、原子写 0600）",
        run: runSet,
        args: [
          { name: "key", required: true, description: "点路径键" },
          { name: "value", required: true, description: "值（JSON 优先，失败按字符串；含空格需引号）" },
        ],
      },
      {
        name: "unset",
        summary: "删除配置键（幂等）",
        run: runUnset,
        args: [{ name: "key", required: true, description: "点路径键" }],
      },
      {
        name: "path",
        summary: "打印配置文件绝对路径（~/.config/hive/config.json）",
        run: runPath,
      },
    ],
  };
}
