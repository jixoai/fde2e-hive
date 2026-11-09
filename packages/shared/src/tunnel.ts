import { normalizeUsername } from "./username.ts";

/**
 * 通道（tunnel）规则（tunnel-worker-service 单源）：
 * - 通道域名＝`<slug>-<username>.site.fde2e.com`（复用 site.ts 的 host 体系）；
 * - slug 复用 service slug 白名单；
 * - targetHost/targetPort 是用户本地服务（frpc localIP/localPort）；
 * - proxyName 是 frps 的全局唯一 proxy 名（`tunnel-<channelId>`）。
 *
 * 这里只放纯规则；令牌生成/哈希在 tunnel-worker（服务私有实现）。
 */

export const TUNNEL_PROXY_NAME_PREFIX = "tunnel-";
export const TUNNEL_TARGET_HOST_MAX_LENGTH = 253;

/** 通道目标 host：hostname/IP，不含 scheme/path/userinfo/端口/空白（端口单独字段） */
export function validateTunnelTargetHost(raw: string): string | null {
  const value = raw.trim();
  if (value.length === 0 || value.length > TUNNEL_TARGET_HOST_MAX_LENGTH) return null;
  if (/[\s/?#@:]/.test(value)) return null;
  if (!/^[a-zA-Z0-9.-]+$/.test(value)) return null;
  if (value.startsWith(".") || value.endsWith(".") || value.includes("..")) return null;
  const labels = value.split(".");
  for (const label of labels) {
    if (label.length === 0 || label.length > 63) return null;
    if (label.startsWith("-") || label.endsWith("-")) return null;
  }
  return value.toLowerCase();
}

/** 通道目标端口：整数 1–65535；字符串输入允许纯数字（表单/环境变量） */
export function validateTunnelTargetPort(raw: number | string): number | null {
  const value = typeof raw === "string" ? Number.parseInt(raw.trim(), 10) : raw;
  if (!Number.isInteger(value) || value < 1 || value > 65_535) return null;
  return value;
}

/** frps proxy 名（全局唯一；只允许 [a-z0-9-]） */
export function tunnelProxyName(channelId: string): string {
  return `${TUNNEL_PROXY_NAME_PREFIX}${channelId}`;
}

/** frps `subdomain`（subdomainHost 前缀；单 label） */
export function tunnelSubdomain(slug: string, username: string): string {
  return `${slug.trim().toLowerCase()}-${normalizeUsername(username)}`;
}
