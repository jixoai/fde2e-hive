/**
 * 退出码表（change hive-cli design §6.5；测试逐条断言）。
 *
 *   0    成功（含 --dry-run 预览、whoami 成功、search/schema 成功）
 *   1    运行失败：API 错误、未认证、强改密门、确认被拒（Aborted）、配置错误、清单非法
 *   2    用法错误：未知 flag/命令（严格解析）、非 TTY 缺必参、非法枚举值
 *   127  产品 CLI 未安装（聚合派发未命中；波 E）
 *   130  被 SIGINT 中断（或获 128+signo）
 */
export const EXIT_CODES = {
  success: 0,
  failure: 1,
  usage: 2,
  productMissing: 127,
  interrupted: 130,
} as const;

export type ExitCode = (typeof EXIT_CODES)[keyof typeof EXIT_CODES];
