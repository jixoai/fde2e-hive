/**
 * 语义色彩 helper（change hive-cli design §6.1：banner/错误块/spinner 一律走语义 helper，
 * 禁调用点硬编码 ANSI）。本文件是 ANSI 序列的**唯一**存放处。
 *
 * 颜色降级：`NO_COLOR`（存在即关，任意值）与 `TERM=dumb` 关闭；非 TTY 关闭。
 * 无颜色时输出字节与纯文本完全等价（着色不得改写数据）。
 */
export type EnvLike = Record<string, string | undefined>;

export type OutputStreamLike = { write(text: string): unknown; isTTY?: boolean };

export function colorEnabled(stream: OutputStreamLike, env: EnvLike): boolean {
  if (stream.isTTY !== true) return false;
  if ("NO_COLOR" in env) return false;
  if ((env.TERM ?? "").toLowerCase() === "dumb") return false;
  return true;
}

export type Theme = {
  enabled: boolean;
  bold: (text: string) => string;
  dim: (text: string) => string;
  red: (text: string) => string;
  green: (text: string) => string;
  yellow: (text: string) => string;
  cyan: (text: string) => string;
  magenta: (text: string) => string;
};

const ANSI = {
  reset: "\u001b[0m",
  bold: "\u001b[1m",
  dim: "\u001b[2m",
  red: "\u001b[31m",
  green: "\u001b[32m",
  yellow: "\u001b[33m",
  magenta: "\u001b[35m",
  cyan: "\u001b[36m",
} as const;

export function createTheme(stream: OutputStreamLike, env: EnvLike): Theme {
  const enabled = colorEnabled(stream, env);
  const wrap = (code: string, text: string): string => (enabled ? `${code}${text}${ANSI.reset}` : text);
  return {
    enabled,
    bold: (text) => wrap(ANSI.bold, text),
    dim: (text) => wrap(ANSI.dim, text),
    red: (text) => wrap(ANSI.red, text),
    green: (text) => wrap(ANSI.green, text),
    yellow: (text) => wrap(ANSI.yellow, text),
    cyan: (text) => wrap(ANSI.cyan, text),
    magenta: (text) => wrap(ANSI.magenta, text),
  };
}

/** 剥离 ANSI 序列（测试断言「着色不改变数据」与脱敏检查共用） */
// eslint-disable-next-line no-control-regex -- ANSI 转义序列必须以控制字符构造
const ANSI_PATTERN = /\u001b\[[0-9;]*m/g;

export function stripAnsi(text: string): string {
  return text.replace(ANSI_PATTERN, "");
}
