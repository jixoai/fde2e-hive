import { createHash, randomBytes, timingSafeEqual } from "node:crypto";

/**
 * 通道令牌（change tunnel-worker-service §2）：
 * - 256 位随机，base64url（43 字符）；明文只返回一次；
 * - 库内只存 `sha256(token)` hex；校验常量时间；
 * - 令牌经 frpc `metadatas.channelToken` 交给 frps server plugin 校验。
 *
 * 注意：frp 的 `auth.token` 同时用作控制连接加密密钥，per-channel token 无法与 frps
 * 单实例的全局 token 同时匹配；因此生产 frps 不设全局 token（TLS 承担传输加密），
 * 认证完全由 server plugin 的通道令牌完成（见 design §2.2）。
 */
export function generateChannelToken(): string {
  return randomBytes(32).toString("base64url");
}

export function hashChannelToken(token: string): string {
  return createHash("sha256").update(token).digest("hex");
}

export function channelTokenMatches(token: string, expectedHash: string): boolean {
  const provided = Buffer.from(hashChannelToken(token), "hex");
  const expected = Buffer.from(expectedHash, "hex");
  if (provided.length !== expected.length) return false;
  return timingSafeEqual(provided, expected);
}
