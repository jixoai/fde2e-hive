/**
 * 手写命令：schema（design §6.1/§6.4；任务 G2）。
 *
 * `hive schema <命令..>`（或 operationId）→ 直出该操作的 JSON schema（含每个 flag ↔
 * path/query/body 字段映射、位置参数、注入旗标、响应状态与错误码面）；未知命令 exit 2。
 * `hive schema --meta` → 目录/生成器元信息（版本对应关系记录处）。
 */
import { CATALOGUE, SCHEMAS, catalogueCommands, findCommandEntry, findOperationEntry } from "../lib/catalog.ts";
import { UsageError } from "../lib/errors.ts";
import { injectedFlagsFor } from "../lib/runtime/tree.ts";
import { writeStdoutPayload } from "../lib/ui/output.ts";
import type { CommandContext, CommandNode, FlagSpec } from "../lib/runtime/types.ts";

function withInjectedFlags(flags: readonly FlagSpec[], operation: { method: string; destructive: boolean }): FlagSpec[] {
  const injected = injectedFlagsFor({ flags, method: operation.method, destructive: operation.destructive });
  const ownNames = new Set(flags.map((flag) => flag.name));
  return [...injected.filter((flag) => !ownNames.has(flag.name)), ...flags];
}

async function runSchema(ctx: CommandContext): Promise<number> {
  if (ctx.flags.meta === true) {
    writeStdoutPayload(ctx, {
      cliVersion: ctx.version,
      schemaVersion: SCHEMAS.schemaVersion,
      generatedBy: SCHEMAS.generator,
      catalogue: CATALOGUE.catalogue,
    });
    return 0;
  }

  const words = ctx.positionals;
  if (words.length === 0) {
    // 无参：给出操作索引（命令 ↔ operationId），便于 agent/脚本枚举
    const index = catalogueCommands()
      .filter((entry) => entry.operationId !== undefined)
      .map((entry) => ({ command: entry.usage, operationId: entry.operationId, summary: entry.summary }));
    writeStdoutPayload(ctx, index);
    return 0;
  }

  const byOperationId = words.length === 1 ? findOperationEntry(words[0] ?? "") : undefined;
  const commandEntry = byOperationId === undefined ? findCommandEntry(words) : undefined;
  const entry =
    byOperationId ?? (commandEntry?.operationId === undefined ? undefined : findOperationEntry(commandEntry.operationId));
  if (entry === undefined) {
    throw new UsageError(`未知命令/操作：hive ${words.join(" ")}`, {
      hint: "运行 `hive schema` 列出全部操作，或先 `hive cli search <词>`。",
    });
  }
  writeStdoutPayload(ctx, { ...entry, flags: withInjectedFlags(entry.flags, entry) });
  return 0;
}

export function createSchemaCommand(): CommandNode {
  return {
    name: "schema",
    summary: "操作 JSON schema 直出（含 flag ↔ path/query/body 字段映射）",
    args: [
      {
        name: "command",
        required: false,
        variadic: true,
        description: "命令路径（如 tunnels create）或 operationId（如 tunnelsCreate）；缺省列出全部操作",
      },
    ],
    flags: [{ name: "meta", kind: "boolean", description: "输出目录元信息（CLI 版本/生成器/操作计数）" }],
    run: runSchema,
  };
}
