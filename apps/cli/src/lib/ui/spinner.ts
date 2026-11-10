/**
 * spinner（design §6.3）：仅 stderr + TTY + 非 CI；`HIVE_QUIET=1` 或 `--quiet` 可关；
 * 标签只用动词（Loading/Saving/Deleting…）。非 TTY（如管道/测试）时完全静默——零字节。
 */
import type { EnvLike } from "./theme.ts";
import type { OutputStreamLike } from "../runtime/types.ts";

export type Spinner = { start(): void; stop(): void };

const FRAMES = ["⠋", "⠙", "⠹", "⠸", "⠼", "⠴", "⠦", "⠧", "⠇", "⠏"] as const;

export function spinnerEnabled(stderr: OutputStreamLike, env: EnvLike, quiet: boolean): boolean {
  if (quiet) return false;
  if (stderr.isTTY !== true) return false;
  if ((env.CI ?? "").length > 0) return false;
  if (env.HIVE_QUIET === "1") return false;
  return true;
}

export function createSpinner(
  io: { stderr: OutputStreamLike; env: EnvLike; quiet: boolean },
  label: string,
): Spinner {
  if (!spinnerEnabled(io.stderr, io.env, io.quiet)) {
    return { start: () => {}, stop: () => {} };
  }
  let timer: ReturnType<typeof setInterval> | null = null;
  let index = 0;
  return {
    start(): void {
      if (timer !== null) return;
      const paint = (): void => {
        const frame = FRAMES[index % FRAMES.length] ?? "⠋";
        index += 1;
        io.stderr.write(`\r${frame} ${label}`);
      };
      paint();
      timer = setInterval(paint, 80);
      // 不因 spinner 拖住进程退出
      if (typeof (timer as { unref?: () => void }).unref === "function") {
        (timer as { unref: () => void }).unref();
      }
    },
    stop(): void {
      if (timer === null) return;
      clearInterval(timer);
      timer = null;
      io.stderr.write("\r\u001b[2K");
    },
  };
}
