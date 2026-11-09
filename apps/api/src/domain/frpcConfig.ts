import type { TunnelChannel, TunnelFrpcInfo } from "./tunnelWorker.ts";

/** TOML 基本字符串转义（serverAddr/token/域名都可能含特殊字符） */
function tomlString(value: string | number): string {
  if (typeof value === "number") return String(value);
  const escaped = value
    .replace(/\\/g, "\\\\")
    .replace(/"/g, '\\"')
    .replace(/\n/g, "\\n")
    .replace(/\r/g, "\\r")
    .replace(/\t/g, "\\t")
    .replace(/[\u0000-\u0008\u000b\u000c\u000e-\u001f]/g, (c) => {
      return `\\u${c.charCodeAt(0).toString(16).padStart(4, "0")}`;
    });
  return `"${escaped}"`;
}

export type FrpcRenderInput = {
  serverAddr: string;
  serverPort: number;
  tls: boolean;
  channel: Pick<TunnelChannel, "id" | "proxyName" | "subdomain">;
  frpc: Pick<TunnelFrpcInfo, "targetHost" | "targetPort">;
  token: string;
};

/**
 * 官方通道 frpc.toml（单源）：
 * - `metadatas.channelToken` = 该通道令牌（frps server plugin 校验）；
 * - frps 不设全局 `auth.token`（frp 的 auth.token 同时是控制连接加密密钥，per-channel
 *   无法与单实例全局 token 匹配；TLS 承担传输加密）；
 * - `subdomain` 与 frps `subdomainHost=site.fde2e.com` 组合成完整域名。
 * 本函数只用于创建响应的一次性展示；不要持久化到 DB/日志。
 */
export function renderFrpcToml(input: FrpcRenderInput): string {
  return [
    "# FDE2E 官方通道 frpc 配置（令牌仅本次显示，请妥善保存）",
    `serverAddr = ${tomlString(input.serverAddr)}`,
    `serverPort = ${input.serverPort}`,
    `transport.tls.enable = ${input.tls ? "true" : "false"}`,
    `metadatas.channelId = ${tomlString(input.channel.id)}`,
    `metadatas.channelToken = ${tomlString(input.token)}`,
    "",
    "[[proxies]]",
    `name = ${tomlString(input.channel.proxyName)}`,
    'type = "http"',
    `localIP = ${tomlString(input.frpc.targetHost)}`,
    `localPort = ${input.frpc.targetPort}`,
    `subdomain = ${tomlString(input.channel.subdomain)}`,
    "",
  ].join("\n");
}
