// FDE2E Hive web —— 双入口（Host）判定与登录回跳纯函数（change hive-account-domains §1/§3）
//
// account.fde2e.com＝统一登录中心与用户端；hive.fde2e.com（及本地开发默认）＝内部管理端。
// 纯函数集中在此，壳层/路由/守卫/登录页共用同一套判定，单测不依赖 jsdom 的 hostname。
export type Entry = "hive" | "accounts";

export const ACCOUNTS_DEFAULT_ORIGIN = "https://account.fde2e.com";
export const HIVE_DEFAULT_ORIGIN = "https://hive.fde2e.com";
export const CHAT_DEFAULT_ORIGIN = "https://chat.fde2e.com";
export const CENTER_DEFAULT_ORIGIN = "https://center.fde2e.com";

/** 归一化 hostname：小写、去末尾点。 */
export function normalizeHost(hostname: string): string {
  return hostname.trim().toLowerCase().replace(/\.+$/, "");
}

/**
 * Host → 入口。env 覆盖（VITE_ENTRY=accounts|hive）优先；其次按 hostname 首段判定
 * （account.* / alpha-account.* / local-account.* → accounts；旧 accounts.* / *-accounts.* 兜底 → accounts，
 * 其余含 localhost → hive）。
 */
export function resolveEntry(hostname: string, envOverride?: string | null): Entry {
  const override = (envOverride ?? "").trim().toLowerCase();
  if (override === "accounts" || override === "hive") return override;
  const host = normalizeHost(hostname);
  const first = host.split(".")[0] ?? "";
  if (first === "account" || first.endsWith("-account")) return "accounts";
  if (first === "accounts" || first.endsWith("-accounts")) return "accounts";
  return "hive";
}

export function currentEntry(): Entry {
  if (typeof window === "undefined") return "hive";
  const override = (import.meta.env.VITE_ENTRY as string | undefined) ?? null;
  return resolveEntry(window.location.hostname, override);
}

function envOrigin(key: string, fallback: string): string {
  const value = (import.meta.env[key] as string | undefined)?.trim();
  return (value || fallback).replace(/\/+$/, "");
}

export function accountsOrigin(): string {
  return envOrigin("VITE_ACCOUNTS_ORIGIN", ACCOUNTS_DEFAULT_ORIGIN);
}

export function hiveOrigin(): string {
  return envOrigin("VITE_HIVE_ORIGIN", HIVE_DEFAULT_ORIGIN);
}

/** 产品 Chat 站点 origin（accounts 入口「打开 Chat」跳转目标）。 */
export function chatOrigin(): string {
  return envOrigin("VITE_CHAT_ORIGIN", CHAT_DEFAULT_ORIGIN);
}

/** 官方图标库中心 origin（应用图标名称路由 `{center}/icons/{key}/{size}.png`）。 */
export function centerOrigin(): string {
  return envOrigin("VITE_CENTER_ORIGIN", CENTER_DEFAULT_ORIGIN);
}

function trimTrailingSlash(value: string): string {
  return value.replace(/\/+$/, "");
}

/** accounts 域登录页地址；redirectTo 非空时附 `?redirectTo=`（URL 编码）。 */
export function accountsLoginUrl(
  redirectTo?: string | null,
  accountsBase: string = accountsOrigin(),
): string {
  const base = `${trimTrailingSlash(accountsBase)}/login`;
  const raw = (redirectTo ?? "").trim();
  return raw ? `${base}?redirectTo=${encodeURIComponent(raw)}` : base;
}

/** hive 域未登录目标：accounts 登录页，回跳当前 hive URL。 */
export function hiveLoginUrlFor(currentHiveUrl: string, accountsBase: string = accountsOrigin()): string {
  return accountsLoginUrl(currentHiveUrl, accountsBase);
}

/**
 * 路径里是否含反斜杠（含百分号编码 %5c）：不同 URL 解析器对 `\` 视作 `/`，
 * 必须在归一化后拒绝，避免 `/\evil.com`、`/%5c%5cevil.com` 之类逃逸。
 */
function containsBackslashPath(pathname: string): boolean {
  if (pathname.includes("\\")) return true;
  try {
    return decodeURIComponent(pathname).includes("\\");
  } catch {
    return true;
  }
}

/**
 * redirectTo 白名单（design §1）：只接受 hive origin 下的地址或同源绝对路径；
 * 拒绝外部 host、协议相对 `//`、控制字符、超长值，以及归一化后以 `//` 开头或含 `\` 的路径。
 * 非法返回 null。
 */
export function safeRedirectTo(
  raw: string | null | undefined,
  allowedHiveOrigin: string = hiveOrigin(),
): string | null {
  const value = (raw ?? "").trim();
  if (value === "" || value.length > 2048) return null;
  if (/[\r\n\t\0]/.test(value)) return null;
  if (value.startsWith("//")) return null;
  if (value.startsWith("/")) {
    try {
      // 用固定 origin 解析，确保相对路径不会逃逸（如 /../ 或 @host）。
      const parsed = new URL(value, "https://hive.invalid");
      if (parsed.origin !== "https://hive.invalid") return null;
      if (parsed.pathname.startsWith("//") || containsBackslashPath(parsed.pathname)) return null;
      return `${parsed.pathname}${parsed.search}${parsed.hash}`;
    } catch {
      return null;
    }
  }
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return null;
  }
  if (url.username !== "" || url.password !== "") return null;
  if (url.protocol !== "https:" && url.protocol !== "http:") return null;
  if (url.origin !== trimTrailingSlash(allowedHiveOrigin)) return null;
  if (url.pathname.startsWith("//") || containsBackslashPath(url.pathname)) return null;
  return url.toString();
}

/** 在回跳地址上追加一次性 `sso_code`（保留原有 query 与 hash）。 */
export function appendSsoCode(redirectTo: string, code: string): string {
  const isAbsolute = /^[a-z][a-z0-9+.-]*:\/\//i.test(redirectTo);
  const url = new URL(redirectTo, "https://hive.invalid");
  url.searchParams.set("sso_code", code);
  if (isAbsolute) return url.toString();
  return `${url.pathname}${url.search}${url.hash}`;
}

/** 从 query 读取 sso_code（为空返回 null）。 */
export function readSsoCode(search: string): string | null {
  const code = new URLSearchParams(search).get("sso_code")?.trim() ?? "";
  return code === "" ? null : code;
}

/** 去掉指定 query 参数后的相对地址（history.replaceState 用；保留 hash）。 */
export function stripQueryParams(href: string, names: readonly string[]): string {
  const url = new URL(href, "https://hive.invalid");
  for (const name of names) url.searchParams.delete(name);
  return `${url.pathname}${url.search}${url.hash}`;
}

/** 用 router 的 pathname/search 拼出当前 hive 绝对 URL（供守卫兜底回跳）。 */
export function currentAbsoluteUrl(
  location: { pathname: string; search: string; hash?: string },
  origin: string = typeof window === "undefined" ? HIVE_DEFAULT_ORIGIN : window.location.origin,
): string {
  return `${trimTrailingSlash(origin)}${location.pathname}${location.search}${location.hash ?? ""}`;
}

/** 从登录页 query 读取并校验 redirectTo（只接受 hive origin / 同源路径）。 */
export function resolveRedirectTo(
  search: string,
  allowedHiveOrigin: string = hiveOrigin(),
): string | null {
  return safeRedirectTo(new URLSearchParams(search).get("redirectTo"), allowedHiveOrigin);
}

/** 将校验过的 hive redirectTo 归一为绝对 hive URL（accounts 域签发/回跳前必须绝对）。 */
export function absoluteHiveRedirect(target: string, hiveBase: string = hiveOrigin()): string {
  return target.startsWith("/") ? `${trimTrailingSlash(hiveBase)}${target}` : target;
}

/** hive 域旧认证/授权路径折叠到 accounts：返回外部目标；非折叠路径返回 null。 */
export function accountsTargetForLegacyPath(
  pathname: string,
  search: string,
  accountsBase: string = accountsOrigin(),
): string | null {
  if (pathname === "/register") return `${trimTrailingSlash(accountsBase)}/register${search}`;
  if (pathname === "/forgot-password") {
    return `${trimTrailingSlash(accountsBase)}/forgot-password${search}`;
  }
  if (pathname === "/oauth/authorize/consent") {
    return `${trimTrailingSlash(accountsBase)}/oauth/authorize/consent${search}`;
  }
  if (pathname === "/cli/authorize") return `${trimTrailingSlash(accountsBase)}/cli/authorize${search}`;
  return null;
}

/** 浏览器标签标题：按入口区分（accounts＝FDE2E 账号；hive＝Hive 管理端）。 */
export function entryDocumentTitle(entry: Entry): string {
  return entry === "accounts" ? "FDE2E 账号" : "Hive 管理端";
}

// —— 令牌快速登录（change feat-agent-attachment-token-login W1）——
//
// 入口：account.fde2e.com?token=xxx / hive.fde2e.com?token=xxx / /mail?token=xxx。
// SPA 在**任何 API 请求之前**读取 `?token=` 或 `#token=`，立即 history.replaceState 剥离；
// 令牌只进 POST /api/auth/token/exchange 请求体，绝不进 URL、日志、localStorage。

/** 从 search 或 hash 读取令牌（`?token=` / `#token=` 均可；空值返回 null）。 */
export function readTokenLoginToken(search: string, hash: string): string | null {
  const fromSearch = new URLSearchParams(search).get("token")?.trim() ?? "";
  if (fromSearch !== "") return fromSearch;
  const rawHash = (hash ?? "").replace(/^#/, "");
  if (rawHash === "") return null;
  const fromHash = new URLSearchParams(rawHash).get("token")?.trim() ?? "";
  if (fromHash !== "") return fromHash;
  // 也接受纯 hash 值（#token 被省略为 `#<token>` 的极简形态仅在形如 hive_ 前缀时）。
  if (/^(hive_|hvt_)/.test(rawHash)) return rawHash;
  return null;
}

/** 剥离 href 中的 token 参数（query 与 hash 都清），保留其余 path/query/hash。 */
export function stripTokenParam(href: string): string {
  const url = new URL(href, "https://hive.invalid");
  url.searchParams.delete("token");
  if (url.hash) {
    const raw = url.hash.slice(1);
    const params = new URLSearchParams(raw);
    if (params.has("token")) {
      params.delete("token");
      const rest = params.toString();
      url.hash = rest ? `#${rest}` : "";
    }
  }
  return `${url.pathname}${url.search}${url.hash}`;
}

/**
 * 生成快速登录链接。默认 `?token=`（符合 Owner 原话）；`hash: true` 可切 `#token=`（不进服务端日志/Referer）。
 * path 如 `/`、`/mail`。
 */
export function quickLoginUrl(
  origin: string,
  path: string,
  token: string,
  options: { hash?: boolean } = {},
): string {
  const base = `${trimTrailingSlash(origin)}${path === "" ? "/" : path}`;
  const encoded = encodeURIComponent(token);
  if (options.hash) {
    const [beforeHash, existingHash] = base.split("#");
    const hash = existingHash
      ? `${existingHash}&token=${encoded}`
      : `token=${encoded}`;
    return `${beforeHash}#${hash}`;
  }
  const sep = base.includes("?") ? "&" : "?";
  return `${base}${sep}token=${encoded}`;
}

/** 三条快速登录链接（accounts / hive / mail）：默认 `?token=`。 */
export function quickLoginLinks(token: string, options: { hash?: boolean } = {}): Array<{
  key: "accounts" | "hive" | "mail";
  label: string;
  url: string;
}> {
  return [
    { key: "accounts", label: "FDE2E 账号", url: quickLoginUrl(accountsOrigin(), "/", token, options) },
    { key: "hive", label: "Hive 管理端", url: quickLoginUrl(hiveOrigin(), "/", token, options) },
    { key: "mail", label: "工作邮箱", url: quickLoginUrl(hiveOrigin(), "/mail", token, options) },
  ];
}
