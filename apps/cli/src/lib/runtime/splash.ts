/**
 * 裸 `hive` 的 splash（design §6.3）：品牌头 + 起步清单 + 文档链接（stdout）。
 */
import { DOCS_URL } from "./help.ts";
import type { Theme, OutputStreamLike } from "../ui/theme.ts";

export type SplashIo = { stdout: OutputStreamLike; theme: Theme; version: string };

export function renderSplash(io: SplashIo): string {
  const title = io.theme.bold(`FDE2E Hive CLI v${io.version}`);
  return [
    title,
    "",
    "起步清单：",
    "  hive auth login         登录（浏览器授权 / 粘贴令牌）",
    "  hive cli search <词>    搜索命令（支持自然语言）",
    "  hive schema <命令>      查看命令的请求 schema 与字段映射",
    "  hive products list      查看可聚合的产品 CLI（hive <产品> <命令> …）",
    "  hive --help             全部命令与全局选项",
    "",
    "配置：hive settings path   查看全局配置路径（0600）",
    `文档：${DOCS_URL}`,
    "",
  ].join("\n");
}

export function printSplash(io: SplashIo): void {
  io.stdout.write(renderSplash(io));
}
