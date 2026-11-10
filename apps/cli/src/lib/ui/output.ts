/**
 * 结构化输出（design §6.1）：JSON 默认——stdout 只承载命令输出。
 *
 * - TTY 且颜色可用 → 美化 + 语法高亮；非 TTY → 单行压缩 JSON（agent 省上下文）；
 * - null/undefined 结果 → stdout 完全为空（不加换行）；
 * - 高亮仅着色，不改写数据（stripAnsi 后与 JSON 原文逐字节一致）。
 */
import type { OutputStreamLike } from "../runtime/types.ts";
import type { Theme } from "./theme.ts";

export type PayloadIo = { stdout: OutputStreamLike; theme: Theme };

export function shouldPretty(stdout: OutputStreamLike): boolean {
  return stdout.isTTY === true;
}

/** 序列化命令输出；null/undefined 返回 null（stdout 静默） */
export function formatJsonValue(
  payload: unknown,
  options: { pretty: boolean; theme: Theme },
): string | null {
  if (payload === null || payload === undefined) return null;
  const text = options.pretty ? JSON.stringify(payload, null, 2) : JSON.stringify(payload);
  if (text === undefined) return null;
  return options.pretty && options.theme.enabled ? highlightJson(text, options.theme) : text;
}

/** 写命令输出到 stdout（含尾换行；空结果不落任何字节） */
export function writeStdoutPayload(io: PayloadIo, payload: unknown): void {
  const text = formatJsonValue(payload, { pretty: shouldPretty(io.stdout), theme: io.theme });
  if (text === null) return;
  io.stdout.write(`${text}\n`);
}

/**
 * JSON 语法高亮（键=cyan、字符串=green、数字=yellow、true/false/null=magenta）。
 * 只做逐 token 包裹，不改变任何非 ANSI 字节。
 */
export function highlightJson(text: string, theme: Theme): string {
  if (!theme.enabled) return text;
  const pattern = /("(?:\\.|[^"\\])*")(\s*:)?|(-?\d+(?:\.\d+)?(?:[eE][+-]?\d+)?)|\b(true|false|null)\b/g;
  return text.replace(
    pattern,
    (match: string, str: string | undefined, colon: string | undefined, num: string | undefined, literal: string | undefined): string => {
      if (str !== undefined) {
        const painted = theme.cyan(str);
        return colon === undefined ? theme.green(str) : `${painted}${colon}`;
      }
      if (num !== undefined) return theme.yellow(num);
      if (literal !== undefined) return theme.magenta(literal);
      return match;
    },
  );
}
