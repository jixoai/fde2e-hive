/**
 * hive 本地状态路径（design §5.4/§7.1）：
 *   $XDG_CONFIG_HOME/hive/…（未设 XDG_CONFIG_HOME 时回落 ~/.config/hive/…）
 * 目录 0700、文件 0600；写盘一律原子（lib/store.ts）。
 */
import os from "node:os";
import path from "node:path";

export type EnvLike = Record<string, string | undefined>;

/** 配置目录（~/.config/hive 或 $XDG_CONFIG_HOME/hive） */
export function hiveConfigDir(env: EnvLike): string {
  const xdg = env.XDG_CONFIG_HOME?.trim();
  const base = xdg && xdg.length > 0 ? xdg : path.join(os.homedir(), ".config");
  return path.join(base, "hive");
}

/** 全局配置文件（settings 读写面）：<configDir>/config.json */
export function globalConfigPath(env: EnvLike): string {
  return path.join(hiveConfigDir(env), "config.json");
}

/** 凭据文件（令牌；与 config.json 分离，见 design §5.4）：<configDir>/credentials.json */
export function credentialsPath(env: EnvLike): string {
  return path.join(hiveConfigDir(env), "credentials.json");
}

/** 产品清单目录（波 E）：<configDir>/products.d */
export function productsDir(env: EnvLike): string {
  return path.join(hiveConfigDir(env), "products.d");
}
