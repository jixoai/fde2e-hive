import { randomInt } from "node:crypto";

/** 易混淆字符剔除的字母表（base58：无 0/O/I/l） */
const BASE58_ALPHABET = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz";
/** Crockford base32（无 I/L/O/U；邀请码输入大小写归一后大写） */
const CROCKFORD_ALPHABET = "0123456789ABCDEFGHJKMNPQRSTVWXYZ";

export function randomString(alphabet: string, length: number): string {
  let out = "";
  for (let i = 0; i < length; i += 1) {
    out += alphabet[randomInt(alphabet.length)];
  }
  return out;
}

/** 内部账号一次性初始密码（design §3.3：16 字符高熵，明文只随响应返回一次、不落日志） */
export function generateInitialPassword(): string {
  return randomString(BASE58_ALPHABET, 16);
}

/** 邀请码（design §2.3：高熵随机串；分组便于人工转述，输入容忍大小写/空格） */
export function generateInviteCode(): string {
  const raw = randomString(CROCKFORD_ALPHABET, 16);
  return `${raw.slice(0, 4)}-${raw.slice(4, 8)}-${raw.slice(8, 12)}-${raw.slice(12, 16)}`;
}

export function normalizeInviteCode(raw: string): string {
  const cleaned = raw.trim().toUpperCase().replace(/[\s_]/g, "-").replace(/-+/g, "-");
  return cleaned.replace(/^[-]+|[-]+$/g, "");
}
