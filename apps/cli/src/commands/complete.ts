/**
 * 手写命令：complete（design §6.4；任务 G3）。
 *
 * 运行时读取命令目录（生成 + 手写合并、隐藏命令排除）输出 shell 补全脚本。
 * v1 支持 bash/zsh（fish/powershell 列 P2——design 开放问题，见 tasks.md G3 注记）。
 * 补全脚本按「已输入的完整命令路径」逐层给候选（当前词 + 该层的子命令/旗标）。
 */
import { buildRoots, collectCommands, effectiveFlags } from "../lib/runtime/tree.ts";
import { UsageError } from "../lib/errors.ts";
import type { CommandContext, CommandNode } from "../lib/runtime/types.ts";

export const SUPPORTED_SHELLS = ["bash", "zsh"] as const;
export type SupportedShell = (typeof SUPPORTED_SHELLS)[number];

type CompletionEntry = { words: string[]; flags: string[] };

/** 目录 → 补全数据：路径键（空格分隔）→ 该层候选（子命令 + 叶旗标） */
export async function buildCompletionData(
  roots: readonly CommandNode[] = buildRoots(),
): Promise<Map<string, CompletionEntry>> {
  const index = await collectCommands(roots);
  const data = new Map<string, CompletionEntry>();
  for (const { path, node } of index) {
    const key = path.join(" ");
    const words = (node.children ?? []).filter((child) => child.hidden !== true).map((child) => child.name);
    const flags =
      node.operation !== undefined || node.run !== undefined
        ? effectiveFlags(node)
            .filter((flag) => flag.hidden !== true)
            .map((flag) => `--${flag.name}`)
        : [];
    data.set(key, { words, flags });
  }
  return data;
}

function detectShell(env: Record<string, string | undefined>): string | undefined {
  const shellPath = env.SHELL?.trim();
  if (shellPath === undefined || shellPath.length === 0) return undefined;
  const base = shellPath.replace(/^.*\//, "");
  return base.length > 0 ? base : undefined;
}

function candidatesFor(data: Map<string, CompletionEntry>, key: string): string[] {
  if (key.length === 0) {
    // 根层：全部根命令名
    const roots: string[] = [];
    for (const [path, entry] of data) {
      if (!path.includes(" ")) roots.push(...entry.words.length > 0 ? [path] : [path]);
    }
    return [...new Set(roots)].sort();
  }
  const entry = data.get(key);
  if (entry === undefined) return [];
  return [...entry.words.map((word) => word), ...entry.flags].sort();
}

export function renderBashCompletion(data: Map<string, CompletionEntry>): string {
  const arms: string[] = [];
  const keys = ["", ...data.keys()].sort((a, b) => (a === "" ? -1 : b === "" ? 1 : a < b ? -1 : 1));
  for (const key of keys) {
    const candidates = candidatesFor(data, key);
    if (candidates.length === 0) continue;
    arms.push(`    ${JSON.stringify(key)}) candidates="${candidates.join(" ")}" ;;`);
  }
  return [
    "# hive CLI bash 补全（由 `hive complete bash` 运行时生成；reload 需重新执行本命令）",
    "_hive_complete() {",
    "  local cur ctx candidates i",
    '  cur="${COMP_WORDS[COMP_CWORD]}"',
    '  ctx=""',
    '  for ((i=1; i<COMP_CWORD; i++)); do',
    '    case "${COMP_WORDS[i]}" in -*) continue ;; esac',
    '    ctx+="${COMP_WORDS[i]} "',
    "  done",
    '  ctx="${ctx% }"',
    '  case "$ctx" in',
    ...arms,
    '    *) candidates="" ;;',
    "  esac",
    '  COMPREPLY=( $(compgen -W "$candidates" -- "$cur") )',
    "}",
    "complete -F _hive_complete hive",
    "",
  ].join("\n");
}

export function renderZshCompletion(data: Map<string, CompletionEntry>): string {
  const arms: string[] = [];
  const keys = ["", ...data.keys()].sort((a, b) => (a === "" ? -1 : b === "" ? 1 : a < b ? -1 : 1));
  for (const key of keys) {
    const candidates = candidatesFor(data, key);
    if (candidates.length === 0) continue;
    arms.push(`    ${JSON.stringify(key)}) candidates=(${candidates.join(" ")}) ;;`);
  }
  return [
    "#compdef hive",
    "# hive CLI zsh 补全（由 `hive complete zsh` 运行时生成）",
    "_hive_complete() {",
    "  local ctx candidates",
    '  ctx="${(j: :)words[2,$((CURRENT-1))]}"',
    '  case "$ctx" in',
    ...arms,
    "    *) candidates=() ;;",
    "  esac",
    "  compadd -a candidates",
    "}",
    "compdef _hive_complete hive",
    "",
  ].join("\n");
}

async function runComplete(ctx: CommandContext): Promise<number> {
  const requested = ctx.positionals[0] ?? detectShell(ctx.env);
  if (requested === undefined) {
    throw new UsageError("未指定 shell 且无法从 $SHELL 探测", {
      hint: `用法：hive complete <${SUPPORTED_SHELLS.join("|")}>`,
    });
  }
  const shell = requested.replace(/^.*\//, "");
  if (shell !== "bash" && shell !== "zsh") {
    throw new UsageError(`暂不支持 ${requested} 的补全脚本`, {
      hint: `v1 支持 ${SUPPORTED_SHELLS.join("/")}（fish/powershell 列 P2）；用法：hive complete <${SUPPORTED_SHELLS.join("|")}>`,
    });
  }
  const data = await buildCompletionData(buildRoots());
  ctx.stdout.write(shell === "bash" ? renderBashCompletion(data) : renderZshCompletion(data));
  return 0;
}

export function createCompleteCommand(): CommandNode {
  return {
    name: "complete",
    summary: "shell 补全脚本（bash/zsh，运行时读命令目录）",
    args: [
      {
        name: "shell",
        required: false,
        description: `目标 shell（${SUPPORTED_SHELLS.join("|")}；缺省按 $SHELL 探测）`,
      },
    ],
    run: runComplete,
  };
}
