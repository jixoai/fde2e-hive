import { createHmac } from "node:crypto";

/**
 * coturn REST 临时凭证（use-auth-secret）：
 *   username = `${expiry}:${sub}`（expiry 为 Unix 秒）
 *   password = base64(HMAC-SHA1(TURN_SECRET, username))
 *
 * 与 coturn 的即时校验公式逐字一致；服务端无需同步任何账号表。
 */
export const ACCOUNT_PATTERN = /^[A-Za-z0-9._-]{1,64}$/;
export const TTL_MIN_SECONDS = 300;
export const TTL_MAX_SECONDS = 86_400;

export type MintedCredential = {
  username: string;
  credential: string;
  expiresAt: Date;
};

/** 独立可测的密码推导（默认 sha1/base64；coturn 固定用 SHA-1 HMAC） */
export function turnCredentialPassword(turnSecret: string, username: string): string {
  return createHmac("sha1", turnSecret).update(username).digest("base64");
}

export function mintTurnCredential(input: {
  turnSecret: string;
  sub: string;
  ttlSeconds: number;
  nowMs?: number;
}): MintedCredential {
  const { turnSecret, sub, ttlSeconds } = input;
  if (!Number.isInteger(ttlSeconds) || ttlSeconds < TTL_MIN_SECONDS || ttlSeconds > TTL_MAX_SECONDS) {
    throw new Error(`TTL 越界：${ttlSeconds}`);
  }
  if (!ACCOUNT_PATTERN.test(sub)) {
    throw new Error("sub 不符合 ^[A-Za-z0-9._-]{1,64}$");
  }
  const nowSeconds = Math.floor((input.nowMs ?? Date.now()) / 1000);
  const expiry = nowSeconds + ttlSeconds;
  const username = `${expiry}:${sub}`;
  return {
    username,
    credential: turnCredentialPassword(turnSecret, username),
    expiresAt: new Date(expiry * 1000),
  };
}

export type IceServer =
  | { urls: string[] }
  | { urls: string[]; username: string; credential: string };

/** 公共 ICE 配置：STUN 恒给；有凭证时追加 TURN UDP/TCP 两条 URL */
export function buildIceServers(input: {
  stunUrl: string;
  turnHost: string;
  turnPort: number;
  username?: string;
  credential?: string;
}): IceServer[] {
  const servers: IceServer[] = [{ urls: [input.stunUrl] }];
  if (input.username !== undefined && input.credential !== undefined) {
    servers.push({
      urls: [
        `turn:${input.turnHost}:${input.turnPort}?transport=udp`,
        `turn:${input.turnHost}:${input.turnPort}?transport=tcp`,
      ],
      username: input.username,
      credential: input.credential,
    });
  }
  return servers;
}
