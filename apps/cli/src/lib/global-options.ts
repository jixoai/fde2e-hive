/**
 * 旗标所有权与保留名政策——单一政策，生成器（scripts/generate.ts）与运行时共享
 * （change hive-cli design §6.2；对表 cf `src/lib/global-options.ts`）。
 *
 * 纪律：
 * - API 字段名**永不**占用 CLI 保留名：生成期即报错并点名操作/字段（isReservedForField）；
 * - 未注册的保留名由严格解析拒绝（unknown option，exit 2）；
 * - 新增跨切旗标必须先入 FUTURE_OPTION_NAMES 再发版。
 */

/** 预留但 v1 未注册的跨切旗标（未注册即被严格解析拒绝） */
export const FUTURE_OPTION_NAMES = [
  "remote", // 未来「强制生产路由」开关
  "cwd", // 换工作目录执行
  "config", // 显式配置文件路径（别名 -c）
  "json", // 输出形态开关（JSON 已是默认；预留将来默认转人读时的切换）
  "ndjson",
  "pretty",
  "profile", // 多档凭据（v1 单凭据）
  "mode", // hive.config.ts 函数式导出求值模式（别名 -m）
] as const;

/** v1 live 全局旗标（根层与任意命令可解析） */
export const LIVE_GLOBAL_FLAGS = {
  help: { names: ["help", "h"], description: "显示帮助" },
  version: { names: ["version", "v"], description: "显示版本（stdout 纯版本串）" },
  quiet: { names: ["quiet", "q"], description: "隐藏成功行与提示（warning/错误不受影响）" },
  debug: { names: ["debug"], description: "调试日志（脱敏；不出现在 help）", hidden: true },
} as const;

/** 生成期注入的旗标名（与 API 字段同名的生成命令旗标即冲突） */
export const INJECTED_FLAG_NAMES = ["dry-run", "body", "force", "file"] as const;

/** camelCase → kebab-case（serviceSlug → service-slug；生成命令旗标命名的唯一算法） */
export function kebabCase(name: string): string {
  return name
    .replace(/([a-z0-9])([A-Z])/g, "$1-$2")
    .replace(/([A-Z]+)([A-Z][a-z])/g, "$1-$2")
    .toLowerCase();
}

export type ReservedVerdict = { reserved: boolean; reason?: string };

/**
 * 生成期判定：API 字段派生出的旗标名是否被保留（保留名/注入名/单字母/experimental-*）。
 * 返回原因供生成器报错信息点名（操作 + 字段 + 原因）。
 */
export function isReservedForField(flagName: string): ReservedVerdict {
  if (flagName.length === 1 && /^[a-z]$/.test(flagName)) {
    return { reserved: true, reason: "单字母旗标保留给别名" };
  }
  if (flagName.startsWith("experimental-")) {
    return { reserved: true, reason: "experimental-* 为未发布特性门禁命名空间" };
  }
  if ((INJECTED_FLAG_NAMES as readonly string[]).includes(flagName)) {
    return { reserved: true, reason: `「${flagName}」为生成期注入旗标` };
  }
  if ((FUTURE_OPTION_NAMES as readonly string[]).includes(flagName)) {
    return { reserved: true, reason: `「${flagName}」为预留跨切旗标（FUTURE_OPTION_NAMES）` };
  }
  return { reserved: false };
}

/** 便捷布尔版（单测与生成器共用） */
export function isReservedFlagName(flagName: string): boolean {
  return isReservedForField(flagName).reserved;
}
