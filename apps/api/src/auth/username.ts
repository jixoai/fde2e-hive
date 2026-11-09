/**
 * username 规则（design §1.1）＝总后台域名体系（`*.site.fde2e.com` 的
 * `<service>-<username>`）的准入约束。
 *
 * 规则单一信源已上移到 `@fde2e-hive/shared`（hive 与 site-worker 共用）：
 * 本文件只保留引擎适配（`usernameValidator`）并从 shared 再导出全部规则，
 * 既有调用点（routes/validate/tests）零改动。
 */
import {
  RESERVED_USERNAMES,
  USERNAME_PATTERN,
  validateUsernameFormat,
} from "@fde2e-hive/shared";

export {
  USERNAME_PATTERN,
  USERNAME_MIN_LENGTH,
  USERNAME_MAX_LENGTH,
  RESERVED_USERNAMES,
  normalizeUsername,
  containsControlChars,
  isReservedUsername,
  validateUsernameFormat,
  usernameErrorMessages,
} from "@fde2e-hive/shared";
export type { UsernameCheck } from "@fde2e-hive/shared";

/**
 * 接入引擎 username 插件（`usernameValidator`）：形如 `^[a-z0-9]{3,30}$` 且非保留字。
 * 配合 `validationOrder.post-normalization`，validator 收到的是小写归一后的值。
 */
export async function usernameValidator(username: string): Promise<boolean> {
  return validateUsernameFormat(username).ok;
}

/** 供引擎/测试复用的形态断言（避免两个包各自拼正则） */
export function isUsernameFormat(value: string): boolean {
  return USERNAME_PATTERN.test(value) && !RESERVED_USERNAMES.has(value);
}
