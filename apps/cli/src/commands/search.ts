/**
 * 手写命令：cli search（design §6.4；任务 G1）。
 *
 * 索引＝生成物 `_meta/commands.json`（生成 + 手写合并的全量目录）；隐藏命令与
 * 显式排除一律不出现；至多返回 top5 的 `{command, summary}`（stdout JSON）。
 * 评分＝命令名权重最高（对表 cf：boost 命令名 8），摘要/关键词次之；
 * 中文查询用字符 bigram 覆盖（如「开一条穿透通道」命中「…创建通道…」）。
 */
import { catalogueCommands } from "../lib/catalog.ts";
import { productSearchEntries } from "../lib/products.ts";
import { writeStdoutPayload } from "../lib/ui/output.ts";
import type { CommandContext, CommandNode } from "../lib/runtime/types.ts";

export type SearchHit = { command: string; summary: string };

/** 搜索条目（生成/手写目录 + 产品命令条目共用同一结构） */
export type SearchableEntry = {
  command: readonly string[];
  usage: string;
  summary: string;
  hidden?: boolean;
  keywords?: readonly string[];
  operationId?: string;
};

export const SEARCH_LIMIT = 5;

function normalize(text: string): string {
  return text.toLowerCase().replace(/\s+/g, " ").trim();
}

function bigrams(text: string): string[] {
  const out: string[] = [];
  for (let index = 0; index + 1 < text.length; index += 1) {
    out.push(text.slice(index, index + 2));
  }
  return out;
}

function countGrams(haystack: string, grams: readonly string[]): number {
  let matched = 0;
  for (const gram of grams) {
    if (haystack.includes(gram)) matched += 1;
  }
  return matched;
}

/** 单条命令的得分（可解释：命中面 × 权重；bigram 部分打折） */
export function scoreCommand(entry: SearchableEntry, query: string): number {
  const q = normalize(query);
  if (q.length === 0) return 0;
  const commandText = normalize(entry.usage);
  const summaryText = normalize(entry.summary);
  const keywordsText = normalize((entry.keywords ?? []).join(" "));
  const operationText = normalize(entry.operationId ?? "");
  const leaf = normalize(entry.command[entry.command.length - 1] ?? "");
  const candidates: Array<[string, number]> = [
    [commandText, 8],
    [summaryText, 3],
    [keywordsText, 5],
    [operationText, 2],
  ];
  let score = 0;
  for (const token of q.split(" ").filter((part) => part.length > 0)) {
    const grams = token.length >= 2 ? bigrams(token) : [];
    for (const [text, weight] of candidates) {
      if (text.length === 0) continue;
      if (text.includes(token)) {
        score += weight * 2;
      } else if (grams.length > 0) {
        score += weight * 0.25 * countGrams(text, grams);
      }
    }
    if (leaf === token) score += 8;
    else if (leaf.startsWith(token)) score += 4;
  }
  return score;
}

export function searchCommands(
  query: string,
  env: Record<string, string | undefined>,
  limit: number = SEARCH_LIMIT,
): SearchHit[] {
  const entries: SearchableEntry[] = [...catalogueCommands(), ...productSearchEntries(env)];
  const scored = entries
    .filter((entry) => entry.hidden !== true)
    .map((entry) => ({ entry, score: scoreCommand(entry, query) }))
    .filter((item) => item.score > 0)
    .sort((a, b) => (b.score - a.score) || (a.entry.usage < b.entry.usage ? -1 : a.entry.usage > b.entry.usage ? 1 : 0));
  return scored.slice(0, limit).map((item) => ({ command: item.entry.usage, summary: item.entry.summary }));
}

async function runSearch(ctx: CommandContext): Promise<number> {
  // 位置参数整体即查询（多词自然语言亦可；空查询 → 空数组）
  const query = ctx.positionals.join(" ").trim();
  writeStdoutPayload(ctx, searchCommands(query, ctx.env));
  return 0;
}

export function createCliCommand(): CommandNode {
  return {
    name: "cli",
    children: [
      {
        name: "search",
        summary: "在完整命令目录上搜索（top5 紧凑 JSON {command, summary}）",
        run: runSearch,
        args: [
          {
            name: "query",
            required: false,
            variadic: true,
            description: "搜索词（自然语言或命令名；空查询返回空数组）",
          },
        ],
      },
    ],
  };
}
