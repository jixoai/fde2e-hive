/**
 * username 规则（design §1.1）＝总后台域名体系（`*.site.fde2e.com` 的
 * `<service>-<username>`）的准入约束：小写连续字母数字 3~30、保留字黑名单、大小写不敏感唯一、
 * 创建后不可改（引擎 `immutableUsername`）。
 */
export const USERNAME_PATTERN = /^[a-z0-9]{3,30}$/;
export const USERNAME_MIN_LENGTH = 3;
export const USERNAME_MAX_LENGTH = 30;

/**
 * 保留字黑名单（代码常量维护，site.worker 立项时以本清单为上游单源）。
 * design §1.1 基础清单 + 基础设施/通用服务名补齐（同为域名词面冲突高发区）。
 */
export const RESERVED_USERNAMES: ReadonlySet<string> = new Set([
  // design §1.1 基础清单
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
 * 控制字符（C0 + DEL，复核 N3）：`\u0000` 会让 JSONB/text 写入直接报错（22P05），
 * 其余控制字符无任何合法用途。登录路由未做 `validateUsernameFormat`（格式非法走统一 401
 * 防枚举），必须在归一后显式拦下——否则 500 且登录失败审计整行丢失。
 */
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

/**
 * 接入引擎 username 插件（`usernameValidator`）：形如 `^[a-z0-9]{3,30}$` 且非保留字。
 * 配合 `validationOrder.post-normalization`，validator 收到的是小写归一后的值。
 */
export async function usernameValidator(username: string): Promise<boolean> {
  return USERNAME_PATTERN.test(username) && !RESERVED_USERNAMES.has(username);
}

export function usernameErrorMessages(reason: "format" | "reserved"): string {
  return reason === "reserved"
    ? "该用户名被系统保留，请更换"
    : "用户名须为 3-30 位小写字母或数字（不支持符号与中文）";
}
