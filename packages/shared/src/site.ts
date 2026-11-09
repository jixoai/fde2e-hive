import {
  RESERVED_USERNAMES,
  USERNAME_PATTERN,
  normalizeUsername,
} from "./username.ts";

/** 站点根域：用户服务域名一律为 `<service>-<username>.site.fde2e.com` */
export const SITE_DOMAIN = "site.fde2e.com";

/** service slug 形态（比 username 短一些，避免完整 host label 超长） */
export const SERVICE_SLUG_PATTERN = /^[a-z][a-z0-9]{1,19}$/;

/**
 * 服务 slug 白名单（代码常量，新增服务走评审）。
 * 服务名是产品面命名，不允许租户自由创造。
 */
export const SERVICE_SLUGS = [
  "app",
  "web",
  "docs",
  "portal",
  "console",
  "chat",
  "blog",
  "shop",
  "status",
] as const;

export type ServiceSlug = (typeof SERVICE_SLUGS)[number];

const SERVICE_SLUG_SET: ReadonlySet<string> = new Set(SERVICE_SLUGS);

export function isServiceSlug(value: string): value is ServiceSlug {
  return SERVICE_SLUG_SET.has(value);
}

export function validateServiceSlug(raw: string): ServiceSlug | null {
  const slug = raw.trim().toLowerCase();
  if (!SERVICE_SLUG_PATTERN.test(slug)) return null;
  return SERVICE_SLUG_SET.has(slug) ? (slug as ServiceSlug) : null;
}

/**
 * 保留 host label（完整 `<service>-<username>`）。
 * username 已拒绝保留字，这里主要用于未来 service 扩白名单时的兜底。
 */
export const RESERVED_HOST_LABELS: ReadonlySet<string> = new Set([
  ...RESERVED_USERNAMES,
  "site-worker",
  "sitegateway",
  "gateway",
  "registry",
  "registry-ui",
]);

export const SITE_HOST_MAX_LABEL_LENGTH = 63;

export type SiteHostParts = {
  serviceSlug: ServiceSlug;
  username: string;
  /** 规范化后的完整 fqdn（小写、无端口、无尾点） */
  fqdn: string;
};

/** 构造站点 fqdn（调用方保证 username 合法；本函数做最后归一） */
export function buildSiteFqdn(serviceSlug: string, username: string): string {
  return `${serviceSlug.trim().toLowerCase()}-${normalizeUsername(username)}.${SITE_DOMAIN}`;
}

/** 规范化 Host：去端口、去尾点、小写 */
export function normalizeSiteHost(host: string): string {
  let value = host.trim().toLowerCase();
  if (value.startsWith("[")) return ""; // IPv6 字面量不是站点 host
  const colon = value.indexOf(":");
  if (colon >= 0) value = value.slice(0, colon);
  if (value.endsWith(".")) value = value.slice(0, -1);
  return value;
}

const SITE_HOST_RE = new RegExp(
  `^([a-z0-9][a-z0-9-]{0,61}[a-z0-9]?)\\.${SITE_DOMAIN.replace(/\./g, "\\.")}$`,
);

/**
 * 解析 `<service>-<username>.site.fde2e.com`。
 * 返回 null 表示不是本站点 host（调用方按未注册处理）。
 */
export function parseSiteHost(rawHost: string | null | undefined): SiteHostParts | null {
  if (!rawHost) return null;
  const fqdn = normalizeSiteHost(rawHost);
  if (!fqdn || fqdn.length > SITE_HOST_MAX_LABEL_LENGTH + 1 + SITE_DOMAIN.length) return null;
  const match = SITE_HOST_RE.exec(fqdn);
  if (!match) return null;
  const label = match[1];
  if (!label) return null;
  if (label.length > SITE_HOST_MAX_LABEL_LENGTH) return null;
  if (RESERVED_HOST_LABELS.has(label)) return null;

  // label = <service>-<username>；username 不含 '-'，service 也不含，故按首个 '-' 切分即可。
  // service 最短 2 位、username 最短 3 位，必须保证切分后两段都合法。
  for (let index = 2; index <= label.length - 3; index += 1) {
    if (label[index] !== "-") continue;
    const serviceSlug = label.slice(0, index);
    const username = label.slice(index + 1);
    if (!SERVICE_SLUG_SET.has(serviceSlug)) continue;
    if (!USERNAME_PATTERN.test(username)) continue;
    if (RESERVED_USERNAMES.has(username)) continue;
    return {
      serviceSlug: serviceSlug as ServiceSlug,
      username,
      fqdn,
    };
  }
  return null;
}

export const TARGET_KINDS = ["channel", "upstream"] as const;
export type TargetKind = (typeof TARGET_KINDS)[number];

export function isTargetKind(value: string): value is TargetKind {
  return (TARGET_KINDS as readonly string[]).includes(value);
}

/** 目标 URL 最大长度（防止把超大配置塞进注册表） */
export const TARGET_MAX_LENGTH = 500;

/**
 * 目标地址校验（hive 申请与 site-worker 注册共用同一规则）：
 * 仅 http/https、必须有 host、无 userinfo/fragment、长度受限；
 * 拒绝云元数据地址（169.254.169.254 / metadata.google.internal）。
 * 返回规范化后的原始字符串（保留路径）；非法返回 null。
 */
export function validateTargetUrl(raw: string): string | null {
  const value = raw.trim();
  if (value.length === 0 || value.length > TARGET_MAX_LENGTH) return null;
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return null;
  }
  if (url.protocol !== "http:" && url.protocol !== "https:") return null;
  if (!url.hostname) return null;
  if (url.username || url.password) return null;
  if (url.hash) return null;
  const host = url.hostname.toLowerCase();
  if (host === "169.254.169.254" || host === "metadata.google.internal") return null;
  return value;
}
