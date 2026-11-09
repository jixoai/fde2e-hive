// @node-rs/argon2 的 Algorithm 是 ambient const enum（verbatimModuleSyntax 下不可作值导入），
// 这里用类型导入 + 字面量 2（Argon2id，官方默认，也是 OWASP 推荐）。
import { hash, verify, type Algorithm } from "@node-rs/argon2";

/** 密码基线（design §5/§8-5）：Argon2id，10–128 位，不强制复杂度 */
export const PASSWORD_MIN_LENGTH = 10;
export const PASSWORD_MAX_LENGTH = 128;

const ARGON2ID = 2 as Algorithm;

/**
 * 经引擎 `emailAndPassword.password.hash` 接回（design §5）。
 * @node-rs/argon2 未显式指定参数的默认值即 OWASP 推荐档：
 * memoryCost=19456KiB, timeCost=2, parallelism=1, outputLen=32。
 */
export async function hashPassword(password: string): Promise<string> {
  return hash(password, { algorithm: ARGON2ID });
}

/** 经引擎 `emailAndPassword.password.verify` 接回；篡改/畸形 hash 一律判失败 */
export async function verifyPassword(data: { hash: string; password: string }): Promise<boolean> {
  try {
    return await verify(data.hash, data.password);
  } catch {
    return false;
  }
}
