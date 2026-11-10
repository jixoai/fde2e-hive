/**
 * 帮助渲染（design §6.4）：root/group/leaf 三层全覆盖；`--help/-h` 输出到 stdout，退出 0。
 *
 * - 生成叶帮助含：摘要、访问面/scope、位置参数、选项（含注入的 --dry-run/--body/--force）、
 *   全局选项段与示例；
 * - agent 环境（环境变量标记探测）时，输出**以命令发现指引块开头**（STOP 块语义）；
 * - `hive semi <product> --help` 的产品安装指引＝波 E。
 */
import type { OutputStreamLike, CommandNode, FlagSpec } from "./types.ts";
import type { Theme } from "../ui/theme.ts";
import type { ProductHelpRow } from "../products.ts";
import { effectiveArgs, effectiveFlags } from "./tree.ts";

export const DOCS_URL = "https://hive.fde2e.com/cli";

export type HelpIo = {
  stdout: OutputStreamLike;
  theme: Theme;
  version: string;
  isAgent: boolean;
  /** 产品命令组（内建注册表 ∪ 清单 ∪ 配置；未安装标注） */
  products?: readonly ProductHelpRow[];
};

export const AGENT_ENV_KEYS = [
  "CLAUDECODE",
  "CLAUDE_CODE",
  "CURSOR_AGENT",
  "CURSOR_TRACE_ID",
  "ZCODE",
  "ZCODE_AGENT",
  "CODEX_SANDBOX_NETWORK_DISABLED",
  "OPENAI_CODEX",
  "AI_AGENT",
] as const;

export function isAgentEnvironment(env: Record<string, string | undefined>): boolean {
  return AGENT_ENV_KEYS.some((key) => (env[key] ?? "").length > 0);
}

export const AGENT_GUIDANCE_BLOCK = [
  "# ⛔ STOP — agent 环境：先读命令发现指引",
  '#   1) 先搜：hive cli search "<任务描述>"（返回 top5 紧凑 JSON）',
  "#   2) 选优后读：<命令> --help",
  "#   3) 需要请求细节（参数/scope/schema）：hive schema <命令>",
  "#   查询保持匿名：勿在搜索词或命令参数里携带敏感值。",
].join("\n");

function flagDisplay(spec: FlagSpec): string {
  const valuePart = spec.kind === "boolean" ? "" : spec.choices !== undefined && spec.choices.length > 0
    ? " <值之一>"
    : spec.optionalValue === true
      ? " [值]"
      : " <值>";
  const aliasPart = spec.alias !== undefined ? `-${spec.alias}, ` : "    ";
  const name = spec.negatable === true ? `--no-${spec.name}` : `--${spec.name}`;
  return `${aliasPart}${name}${valuePart}`;
}

function renderFlagSection(lines: string[], flags: readonly FlagSpec[]): void {
  const visible = flags.filter((flag) => flag.hidden !== true);
  const width = Math.max(...visible.map((flag) => flagDisplay(flag).length), 12);
  for (const flag of visible) {
    const descParts = [flag.description ?? ""];
    if (flag.choices !== undefined && flag.choices.length > 0) {
      descParts.push(`可选值：${flag.choices.join("|")}`);
    }
    if (flag.required === true) descParts.push("（必填）");
    lines.push(`  ${flagDisplay(flag).padEnd(width)}  ${descParts.filter((part) => part.length > 0).join(" ")}`);
  }
}

function usageLine(path: readonly string[], node: CommandNode): string {
  const parts = [`hive ${path.join(" ")}`];
  for (const arg of effectiveArgs(node)) {
    parts.push(arg.variadic === true ? `<${arg.name}..>` : arg.required ? `<${arg.name}>` : `[${arg.name}]`);
  }
  parts.push("[选项]");
  return parts.join(" ");
}

function rootChildLines(node: CommandNode): string[] {
  return (node.children ?? [])
    .filter((child) => child.hidden !== true)
    .map((child) => `  ${(child.name + " ".repeat(24)).slice(0, 24)}${child.summary ?? ""}`);
}

/** root 帮助文本 */
export function renderRootHelp(roots: readonly CommandNode[], io: HelpIo): string {
  const lines: string[] = [];
  if (io.isAgent) {
    lines.push(AGENT_GUIDANCE_BLOCK, "");
  }
  lines.push(`hive v${io.version} — FDE2E Hive CLI`, "");
  lines.push("用法：");
  lines.push("  hive <命令> [参数] [选项]");
  lines.push("  hive <产品> <命令> …     产品派发（逐字透传；见 hive products list）");
  lines.push("");
  lines.push("命令：");
  const sorted = [...roots]
    .filter((root) => root.hidden !== true)
    .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0));
  for (const root of sorted) {
    lines.push(`  ${(root.name + " ".repeat(24)).slice(0, 24)}${root.summary ?? ""}`);
  }
  lines.push("");
  if (io.products !== undefined && io.products.length > 0) {
    lines.push("产品命令组：");
    for (const product of io.products) {
      const marker = product.installed ? "" : "（未安装）";
      lines.push(
        `  ${(product.name + " ".repeat(24)).slice(0, 24)}${product.summary}${marker}`,
      );
    }
    lines.push("");
  }
  lines.push("全局选项：");
  lines.push("  -h, --help     显示帮助");
  lines.push("  -v, --version  显示版本（stdout 纯版本串）");
  lines.push("  -q, --quiet    隐藏成功行与提示（warning/错误不受影响）");
  lines.push("");
  lines.push("所有命令支持 --dry-run（预览请求，不发网络）；破坏性命令支持 --force/-f。");
  lines.push("");
  lines.push("示例：");
  lines.push("  hive auth login");
  lines.push("  hive tunnels list");
  lines.push('  hive cli search "开一条通道"');
  lines.push("");
  lines.push(`文档：${DOCS_URL}`);
  return `${lines.join("\n")}\n`;
}

/** group/leaf 帮助文本 */
export function renderNodeHelp(node: CommandNode, path: readonly string[], io: HelpIo): string {
  const lines: string[] = [];
  if (io.isAgent) {
    lines.push(AGENT_GUIDANCE_BLOCK, "");
  }
  lines.push(`hive ${path.join(" ")}`, "");
  if (node.summary !== undefined && node.summary.length > 0) lines.push(node.summary);
  const op = node.operation;
  if (op !== undefined) {
    lines.push(
      `访问面：${op.audience}${op.scopes.length > 0 ? `    所需 scope：${op.scopes.join(", ")}` : ""}`,
    );
  }
  lines.push("");
  const isGroup = node.children !== undefined && node.children.length > 0;
  lines.push(`用法：${usageLine(path, node)}`);
  lines.push("");

  if (isGroup) {
    lines.push("命令：");
    lines.push(...rootChildLines(node));
    lines.push("");
  }

  const args = effectiveArgs(node);
  if (args.length > 0) {
    lines.push("参数：");
    for (const arg of args) {
      const suffix = arg.required ? "（必填）" : "（可选）";
      lines.push(`  ${arg.name}${suffix}  ${arg.description ?? ""}`);
    }
    lines.push("");
  }

  const flags = effectiveFlags(node);
  lines.push("选项：");
  renderFlagSection(lines, flags);
  lines.push("");
  lines.push("全局选项：");
  lines.push("  -h, --help     显示帮助");
  lines.push("  -v, --version  显示版本");
  lines.push("  -q, --quiet    隐藏成功行与提示");
  lines.push("");
  if (isGroup) {
    lines.push("组内所有命令均支持 --dry-run（预览请求，不发网络）。");
  } else {
    if (op?.destructive === true) {
      lines.push("破坏性命令：需 -f/--force 跳过确认（非交互环境必需）。");
    }
    lines.push("示例：");
    lines.push(`  hive ${path.join(" ")} --help`);
  }
  return `${lines.join("\n")}\n`;
}

/** 输出帮助（stdout；退出码 0 由调用方设定） */
export function printRootHelp(roots: readonly CommandNode[], io: HelpIo): void {
  io.stdout.write(renderRootHelp(roots, io));
}

export function printNodeHelp(node: CommandNode, path: readonly string[], io: HelpIo): void {
  io.stdout.write(renderNodeHelp(node, path, io));
}
