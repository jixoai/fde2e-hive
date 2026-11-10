/**
 * `@fde2e-hive/cli/config` —— hive.config.ts 的类型化入口（design §7.2）。
 *
 * 用法（项目根 hive.config.ts）：
 * ```ts
 * import { defineConfig } from "@fde2e-hive/cli/config";
 * export default defineConfig({ api: { baseUrl: "https://hive.fde2e.com" } });
 * ```
 * 运行时常量由 apps/cli 以 Node ≥24 原生 TS 加载（findProjectConfigFile/loadProjectConfig）；
 * 各节懒校验：某节非法不得使不使用该节的命令失败。
 */
export type HiveCliProjectConfig = {
  /** API 端点（优先级：HIVE_API_URL ＞ HIVE_API_BASE_URL ＞ 项目配置 ＞ 全局配置 ＞ 默认） */
  api?: { baseUrl?: string };
  /** 默认账号视角（服务端仍校验会话/令牌属主） */
  account?: { id?: string; sub?: string };
  /** 产品派发配置（波 E 消费；bin 覆盖项目 node_modules/PATH 解析） */
  products?: Record<string, { bin?: string; args?: string[] }>;
};

/** 类型化配置构造（仅类型提示，无运行时行为） */
export function defineConfig(config: HiveCliProjectConfig): HiveCliProjectConfig {
  return config;
}
