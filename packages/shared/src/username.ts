/**
 * 账号 username 规则（单一信源）：`accounts-registration` 的用户名规则同时是
 * `*.site.fde2e.com` 域名体系（`<service>-<username>`）的准入约束。
 *
 * 形态：`^[a-z0-9]{3,30}$`（连续、无特殊符号；输入一律小写归一，存储小写）；
 * 保留字由代码常量维护；账号创建后不可改（引擎 `immutableUsername`）。
 */
export const USERNAME_PATTERN = /^[a-z0-9]{3,30}$/;
export const USERNAME_MIN_LENGTH = 3;
export const USERNAME_MAX_LENGTH = 30;

/**
 * 保留字黑名单（代码常量维护；site-worker 以此清单为上游单源）。
 * 基础清单覆盖域名体系基础设施名，补齐域名词面冲突高发区。
 */
export const RESERVED_USERNAMES: ReadonlySet<string> = new Set([
  // 基础清单
  "auth",
  "site",
  "tunnel",
  "webrtc",
  "report",
  "worker",
  "www",
  "api",
  "admin",
  "root",
  "system",
  "hive",
  "support",
  "mail",
  "smtp",
  "ns",
  "dns",
  "cdn",
  "static",
  // 基础设施/通用服务名（域名词面冲突高发区）
  "app",
  "billing",
  "blog",
  "cache",
  "cloud",
  "console",
  "dashboard",
  "db",
  "dev",
  "docs",
  "edge",
  "ftp",
  "gateway",
  "git",
  "help",
  "imap",
  "internal",
  "localhost",
  "login",
  "media",
  "monitor",
  "mysql",
  "noreply",
  "pay",
  "pop",
  "postgres",
  "prod",
  "proxy",
  "redis",
  "register",
  "security",
  "server",
  "shop",
  "sso",
  "staging",
  "status",
  "store",
  "test",
  "vpn",
  "web",
  "ws",
  "wss",
]);

/** 输入一律小写归一（存储小写） */
export function normalizeUsername(raw: string): string {
  return raw.trim().toLowerCase();
}

/**
 * 控制字符（C0 + DEL）：`\u0000` 会让 JSONB/text 写入直接报错（22P05），
 * 其余控制字符无任何合法用途——所有自由文本输入统一在边界拦截。
 */
// oxlint-disable-next-line eslint/no-control-regex -- 控制字符拦截需要显式匹配 U+0000-U+001F/U+007F（业务校验，非误用）
const CONTROL_CHARS = /[\u0000-\u001f\u007f]/;

export function containsControlChars(value: string): boolean {
  return CONTROL_CHARS.test(value);
}

export function isReservedUsername(username: string): boolean {
  return RESERVED_USERNAMES.has(normalizeUsername(username));
}

export type UsernameCheck =
  | { ok: true; username: string }
  | { ok: false; reason: "format" | "reserved"; code: "E_USERNAME_INVALID" };

export function validateUsernameFormat(raw: string): UsernameCheck {
  const username = normalizeUsername(raw);
  if (!USERNAME_PATTERN.test(username)) return { ok: false, reason: "format", code: "E_USERNAME_INVALID" };
  if (RESERVED_USERNAMES.has(username)) return { ok: false, reason: "reserved", code: "E_USERNAME_INVALID" };
  return { ok: true, username };
}

export function usernameErrorMessages(reason: "format" | "reserved"): string {
  return reason === "reserved"
    ? "该用户名被系统保留，请更换"
    : "用户名须为 3-30 位小写字母或数字（不支持符号与中文）";
}
