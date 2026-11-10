/**
 * CLI 错误分类（运行失败渲染与退出码映射的单一入口，见 lib/runtime/run.ts）。
 *
 * - UsageError：用法错误（未知 flag/命令、非 TTY 缺必参、非法枚举）→ exit 2；
 * - CliError：运行失败（配置错误、未认证、确认被拒、网络前置问题）→ exit 1（可覆写）；
 * - ApiError（lib/api.ts）：HTTP/网络层错误，由 errors 块渲染器专门呈现。
 */
import { EXIT_CODES } from "./exit-codes.ts";

export class UsageError extends Error {
  readonly exitCode: number = EXIT_CODES.usage;
  readonly hint: string | undefined;

  constructor(message: string, options: { hint?: string } = {}) {
    super(message);
    this.name = "UsageError";
    this.hint = options.hint;
  }
}

export class CliError extends Error {
  readonly exitCode: number;
  readonly hint: string | undefined;
  /** 错误文案已自行输出（如 `└ Aborted.`），渲染器不再重复打印 message */
  readonly alreadyRendered: boolean;

  constructor(
    message: string,
    options: { exitCode?: number; hint?: string; alreadyRendered?: boolean } = {},
  ) {
    super(message);
    this.name = "CliError";
    this.exitCode = options.exitCode ?? EXIT_CODES.failure;
    this.hint = options.hint;
    this.alreadyRendered = options.alreadyRendered ?? false;
  }
}

/** 配置错误（全局 config.json / 凭据文件 / 项目 hive.config.ts 的形状或取值非法） */
export class ConfigError extends CliError {
  constructor(message: string, options: { hint?: string; exitCode?: number } = {}) {
    super(message, options);
    this.name = "ConfigError";
  }
}
