/**
 * 命令树装配：生成命令（_generated）+ 手写命令（注册表 + 懒加载实现）。
 *
 * 纪律（design §2 三条承重设计）：
 * - 生成侧与手写侧共用同一 CommandNode 形状；手写根经 lazy 物化（启动零加载）；
 * - 手写 root 名与生成命令根名/产品名冲突＝生成期 lint（lintHandWritten）；
 * - 注入旗标统一在此收口：每条叶命令带 --dry-run；body 操作带 --body；破坏性带 --force/-f。
 */
import { GENERATED_OPERATIONS } from "../../commands/_generated/index.ts";
import { HAND_WRITTEN_COMMANDS, type HandWrittenCommand } from "../../commands/hand-written.ts";
import { ROOT_LOADERS } from "../../commands/root-commands.ts";
import type { CommandArgument, CommandNode, FlagSpec, GeneratedOperation } from "./types.ts";

/** 生成根的展示摘要（CLI 侧文案；生成物只带 group 路径） */
export const ROOT_SUMMARIES: Record<string, string> = {
  accounts: "账号与子账号",
  admin: "管理面（admin 会话专属）",
  domains: "租户域名",
  tokens: "API 令牌",
  tunnels: "官方通道（frpc 穿透）",
  turn: "TURN 临时凭证",
};

export const DRY_RUN_FLAG: FlagSpec = {
  name: "dry-run",
  kind: "boolean",
  injected: true,
  description: "预览请求（method/path/query/body），不发网络",
};

export const BODY_FLAG: FlagSpec = {
  name: "body",
  kind: "string",
  injected: true,
  description: "请求体 JSON（或 @文件 读入；与字段旗标合并，字段旗标优先）",
};

export const FORCE_FLAG: FlagSpec = {
  name: "force",
  kind: "boolean",
  alias: "f",
  injected: true,
  description: "跳过破坏性确认（非交互环境必需）",
};

/** 生成操作的注入旗标（--dry-run 恒有；body 操作 --body；破坏性 --force/-f） */
export function injectedFlagsFor(operation: {
  flags: readonly FlagSpec[];
  method: string;
  destructive: boolean;
}): FlagSpec[] {
  const injected: FlagSpec[] = [DRY_RUN_FLAG];
  const hasBody = operation.flags.some((flag) => flag.in === "body") && operation.method !== "GET";
  if (hasBody) injected.push(BODY_FLAG);
  if (operation.destructive) injected.push(FORCE_FLAG);
  return injected;
}

/** 叶命令的位置参数（生成叶在 operation.args；手写叶在 node.args） */
export function effectiveArgs(node: CommandNode): readonly CommandArgument[] {
  return node.operation !== undefined ? node.operation.args : (node.args ?? []);
}

/** 叶命令的有效旗标：注入旗标 + 命令自身旗标（去重；重名以命令自身为准） */
export function effectiveFlags(node: CommandNode): FlagSpec[] {
  // 生成叶的旗标在 operation.flags（命令树壳不带）；手写叶在 node.flags
  const own = node.operation !== undefined ? node.operation.flags : (node.flags ?? []);
  const injected = node.operation !== undefined ? injectedFlagsFor(node.operation) : [DRY_RUN_FLAG];
  const ownNames = new Set(own.map((flag) => flag.name));
  return [...injected.filter((flag) => !ownNames.has(flag.name)), ...own];
}

function groupNode(name: string, summary: string): CommandNode {
  return { name, summary, children: [] };
}

/** 生成操作 → 根节点清单（按 openapi 命令序；同组内叶按名排序） */
export function buildGeneratedRoots(operations: readonly GeneratedOperation[] = GENERATED_OPERATIONS): CommandNode[] {
  const roots = new Map<string, CommandNode>();
  for (const operation of operations) {
    const [rootName, ...rest] = operation.group;
    if (rootName === undefined) {
      throw new Error(`操作 ${operation.operationId} 缺少 tags（命令组）`);
    }
    let node = roots.get(rootName);
    if (node === undefined) {
      node = groupNode(rootName, ROOT_SUMMARIES[rootName] ?? `${rootName} 命令组`);
      roots.set(rootName, node);
    }
    let cursor: CommandNode = node;
    for (const segment of rest) {
      let child = (cursor.children ?? []).find((candidate) => candidate.name === segment);
      if (child === undefined) {
        child = groupNode(segment, `${segment} 子命令组`);
        cursor.children = [...(cursor.children ?? []), child];
      }
      cursor = child;
    }
    cursor.children = [
      ...(cursor.children ?? []),
      { name: operation.name, summary: operation.summary, operation },
    ];
  }
  // 组内叶按名排序（确定性 help）
  const sortChildren = (node: CommandNode): CommandNode => ({
    ...node,
    children: node.children
      ?.map(sortChildren)
      .slice()
      .sort((a, b) => (a.name < b.name ? -1 : a.name > b.name ? 1 : 0)),
  });
  return [...roots.values()].map(sortChildren);
}

/** 手写注册表 → 根节点壳（lazy 物化；别名→隐藏转发节点） */
export function buildHandwrittenRoots(
  entries: readonly HandWrittenCommand[] = HAND_WRITTEN_COMMANDS,
): CommandNode[] {
  const roots: CommandNode[] = [];
  for (const entry of entries) {
    if (entry.kind !== "root") continue;
    const loaderKey = entry.loader;
    const root: CommandNode = {
      name: entry.name,
      summary: entry.summary,
      hidden: entry.hidden,
      keywords: entry.keywords,
      lazy:
        loaderKey === undefined
          ? undefined
          : async () => {
              const loader = ROOT_LOADERS[loaderKey];
              if (loader === undefined) {
                throw new Error(`手写命令「${entry.name}」的 loader 未注册：${loaderKey}`);
              }
              return loader();
            },
    };
    roots.push(root);
    for (const alias of entry.aliases ?? []) {
      roots.push({
        name: alias.name,
        summary: `${entry.summary}（别名 → hive ${alias.target.join(" ")}）`,
        hidden: alias.hidden,
        forwardTo: alias.target,
      });
    }
  }
  return roots;
}

export function buildRoots(operations?: readonly GeneratedOperation[]): CommandNode[] {
  return [...buildGeneratedRoots(operations), ...buildHandwrittenRoots()];
}

/** 注册表 lint（生成器与测试共用）：根冲突/重复/loader 缺失/别名冲突/锚点缺失 */
export function lintHandWritten(
  entries: readonly HandWrittenCommand[],
  options: { generatedRootNames: ReadonlySet<string>; loaderKeys: ReadonlySet<string> },
): string[] {
  const problems: string[] = [];
  const rootNames = new Set<string>();
  const aliasNames = new Set<string>();
  for (const entry of entries) {
    if (entry.kind === "root") {
      if (rootNames.has(entry.name)) problems.push(`手写 root 重复：「${entry.name}」`);
      rootNames.add(entry.name);
      if (entry.loader === undefined) {
        problems.push(`手写 root「${entry.name}」缺少 loader 键`);
      } else if (!options.loaderKeys.has(entry.loader)) {
        problems.push(`手写 root「${entry.name}」的 loader「${entry.loader}」未在 root-commands.ts 注册`);
      }
      if (options.generatedRootNames.has(entry.name)) {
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
        if (options.generatedRootNames.has(alias.name)) {
          problems.push(`手写别名「${alias.name}」与生成命令根冲突`);
        }
        if (!leafNames.has(alias.target[alias.target.length - 1] ?? "")) {
          problems.push(`手写别名「${alias.name}」指向不存在的叶：${alias.target.join(" ")}`);
        }
      }
    } else {
      if (entry.anchor === undefined || entry.anchor.length === 0) {
        problems.push(`${entry.kind}「${entry.name}」缺少 anchor（挂载锚点）`);
      }
    }
  }
  for (const alias of aliasNames) {
    if (rootNames.has(alias)) problems.push(`手写别名「${alias}」与手写 root 冲突`);
  }
  return problems;
}

/** 物化懒加载节点（多取少改：注册表元数据优先于实现自报） */
export async function materializeNode(node: CommandNode): Promise<CommandNode> {
  if (node.lazy === undefined) return node;
  const loaded = await node.lazy();
  return {
    ...loaded,
    name: node.name,
    summary: node.summary ?? loaded.summary,
    hidden: node.hidden ?? loaded.hidden,
    keywords: node.keywords ?? loaded.keywords,
  };
}

export function findChild(node: CommandNode, token: string): CommandNode | undefined {
  return (node.children ?? []).find(
    (child) => child.name === token || (child.aliases ?? []).includes(token),
  );
}

/** 沿命令词下钻（逐词物化）；返回最深节点与被消费词数 */
export async function descend(
  roots: readonly CommandNode[],
  words: readonly string[],
): Promise<{ node: CommandNode; consumed: number }> {
  const virtualRoot: CommandNode = { name: "hive", children: roots };
  let node: CommandNode = virtualRoot;
  let index = 0;
  for (const word of words) {
    const current = await materializeNode(node);
    const child = findChild(current, word);
    if (child === undefined) break;
    node = child;
    index += 1;
  }
  return { node: await materializeNode(node), consumed: index };
}

/** 按命令路径精确取节点（schema/search/complete 用） */
export async function findCommandByPath(
  roots: readonly CommandNode[],
  path: readonly string[],
): Promise<CommandNode | null> {
  const { node, consumed } = await descend(roots, path);
  return consumed === path.length && path.length > 0 ? node : null;
}

/** 展开命令索引（含懒加载物化；隐藏命令不入索引除非 includeHidden） */
export async function collectCommands(
  roots: readonly CommandNode[],
  options: { includeHidden?: boolean } = {},
): Promise<Array<{ path: string[]; node: CommandNode }>> {
  const out: Array<{ path: string[]; node: CommandNode }> = [];
  const walk = async (node: CommandNode, path: string[]): Promise<void> => {
    const materialized = await materializeNode(node);
    if (path.length > 0 && (options.includeHidden === true || materialized.hidden !== true)) {
      out.push({ path, node: materialized });
    }
    for (const child of materialized.children ?? []) {
      await walk(child, [...path, child.name]);
    }
  };
  for (const root of roots) {
    await walk(root, [root.name]);
  }
  return out;
}
