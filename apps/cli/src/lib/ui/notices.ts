/**
 * 人读输出（design §6.1/§6.3）：一切提示、进度、成功行、警告、下一步建议只走 stderr。
 *
 * 分级：
 * - success ✓：成功行（--quiet 隐藏）；
 * - info：提示/指引性通知（--quiet 隐藏）；
 * - warn ⚠：警告（**永不**被 quiet 隐藏）；
 * - hint →：可行动指路（**永不**被 quiet 隐藏）；
 * - banner：紧凑品牌头（每调用至多一次；仅 stderr TTY 且非 quiet）。
 */
import type { EnvLike, Theme, OutputStreamLike } from "./theme.ts";

export type NoticeIo = {
  stderr: OutputStreamLike;
  theme: Theme;
  quiet: boolean;
  version: string;
  noticeState: { bannerShown: boolean };
};

export function brandLine(io: NoticeIo): string {
  return `${io.theme.dim(`hive v${io.version}`)} ${io.theme.dim("·")} FDE2E Hive CLI`;
}

/** 紧凑品牌头 → stderr（仅 TTY、非 quiet；每调用至多一次） */
export function banner(io: NoticeIo): void {
  if (io.quiet || io.stderr.isTTY !== true || io.noticeState.bannerShown) return;
  io.noticeState.bannerShown = true;
  io.stderr.write(`${brandLine(io)}\n`);
}

/** `--version` 的品牌头（配合 stdout 纯版本串；非 quiet 时总打） */
export function versionBrandHeader(io: NoticeIo): void {
  if (io.quiet) return;
  io.stderr.write(`${brandLine(io)}\n`);
}

/** 成功行 `✓ <label>` → stderr（--quiet 隐藏） */
export function success(io: NoticeIo, label: string): void {
  if (io.quiet) return;
  io.stderr.write(`${io.theme.green("✓")} ${io.theme.bold(label)}\n`);
}

/** 提示性通知 → stderr（--quiet 隐藏） */
export function info(io: NoticeIo, text: string): void {
  if (io.quiet) return;
  io.stderr.write(`${text}\n`);
}

/** 警告 → stderr（永不被 quiet 隐藏） */
export function warn(io: NoticeIo, text: string): void {
  io.stderr.write(`${io.theme.yellow("⚠")} ${text}\n`);
}

/** 可行动指路 → stderr（永不被 quiet 隐藏） */
export function hint(io: NoticeIo, text: string): void {
  io.stderr.write(`${io.theme.cyan("→")} ${text}\n`);
}

export type { EnvLike };
