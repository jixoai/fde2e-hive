// FDE2E Hive web —— 外部应用目录注册表单源（/apps 应用目录）
//
// Owner 2027-01-02 反馈：「我们自己 hive 的子应用不应该列出来吧。这里应该只提供外部的应用链接。
// 比如 chat.fde2e.com，token-api.fde2e.com，应用目录主要是提供外部跳转链接，而不是提供路由到
// 『管理应用』」。
//
// 单源约定：
// - 这里只收录「外部产品站点」（FDE2E 对外可跳转的独立站点域），不收录任何内部 Hive 子应用
//   （bugsink / skills-hive / magpie / models / contact / pay / tunnels / domains / webrtc / dive /
//   chat-config / tokens / mail 等管理台路由一律不经本表暴露）；
// - 每个条目只产出 https 绝对地址（origin 可由 `VITE_<KEY>_ORIGIN` 覆盖，缺省见下）；
// - `externalUrl()` 与 `safeExternalHref` 同口径：只接受 https 绝对地址，其余返回 null；
// - 管理端「应用管理」（发布状态/灰度名单/授权）不在本表，迁至 `/apps/manage`。
import { chatOrigin, centerOrigin } from "@/lib/entry";

export type AppDirectoryKey = "chat" | "tokenapi" | "center" | "omni" | "skills";

/** 与 AppCategory 同源的分类枚举（中文映射在页面/管理页各自呈现）。 */
export type AppDirectoryCategory = "product" | "integration" | "hub";

export type AppDirectoryEntry = {
  /** 图标库 appKey / 稳定标识（chat / tokenapi / center / omni / skills）。 */
  key: AppDirectoryKey;
  /** 展示名称（不用作路由）。 */
  name: string;
  /** 一句描述（短句，不换行成段）。 */
  description: string;
  /** 分类（product 产品应用 / integration 集成服务 / hub 中心）。 */
  category: AppDirectoryCategory;
  /** 站点 origin 解析：缺省见注册表；`VITE_<KEY>_ORIGIN` 可覆盖。 */
  origin: () => string;
};

/** `VITE_<KEY>_ORIGIN` 覆盖（去空白/尾斜杠）；chat 复用 `chatOrigin()`、center 复用 `centerOrigin()`。 */
function envOrigin(key: string, fallback: string): string {
  const value = (import.meta.env[key] as string | undefined)?.trim();
  return (value || fallback).replace(/\/+$/, "");
}

/**
 * 外部应用站点注册表（唯一事实源，顺序＝/apps 卡片展示顺序）：
 *   chat      → https://chat.fde2e.com       团队对话与编程助手（product）
 *   tokenapi  → https://token-api.fde2e.com  模型调用接入服务（product）
 *   center    → https://center.fde2e.com     FDE2E 中心·应用中心（hub）
 *   omni      → https://omni.fde2e.com       社交运营智能体（product）
 *   skills    → https://skills.fde2e.com     技能市场（integration）
 */
export const EXTERNAL_APP_DIRECTORY: readonly AppDirectoryEntry[] = [
  {
    key: "chat",
    name: "Chat",
    description: "团队对话与编程助手",
    category: "product",
    origin: () => chatOrigin(),
  },
  {
    key: "tokenapi",
    name: "TokenAPI",
    description: "模型调用接入服务",
    category: "product",
    origin: () => envOrigin("VITE_TOKENAPI_ORIGIN", "https://token-api.fde2e.com"),
  },
  {
    key: "center",
    name: "FDE2E 中心",
    description: "应用中心：安装、升级与管理 FDE2E 全家应用",
    category: "hub",
    origin: () => centerOrigin(),
  },
  {
    key: "omni",
    name: "FDE2E Omni",
    description: "社交运营智能体",
    category: "product",
    origin: () => envOrigin("VITE_OMNI_ORIGIN", "https://omni.fde2e.com"),
  },
  {
    key: "skills",
    name: "FDE2E Skills",
    description: "技能市场与 AI 员工技能供给",
    category: "integration",
    origin: () => envOrigin("VITE_SKILLS_ORIGIN", "https://skills.fde2e.com"),
  },
];

/** 内部 Hive 子应用 key（MUST NOT 出现在外部应用目录；lint 与测试共用此口径）。 */
export const INTERNAL_HIVE_APP_KEYS: ReadonlySet<string> = new Set([
  "bugsink",
  "skills-hive",
  "magpie",
  "models",
  "contact",
  "pay",
  "tunnels",
  "domains",
  "webrtc",
  "dive",
  "chat-config",
  "tokens",
  "mail",
  "hive",
]);

/** 注册表键集（顺序与注册表一致）。 */
export const EXTERNAL_APP_DIRECTORY_KEYS: readonly AppDirectoryKey[] = EXTERNAL_APP_DIRECTORY.map(
  (entry) => entry.key,
);

/**
 * 内部管理/登录域判定：hive.fde2e.com / account.fde2e.com（含 alpha-/local- 前缀变体）不是
 * 外部产品站点，应用目录 MUST NOT 把用户导向它们（Owner 原话：只提供外部应用链接）。
 */
function isInternalHost(hostname: string): boolean {
  const host = hostname.trim().toLowerCase().replace(/\.+$/, "");
  if (!host.endsWith(".fde2e.com")) return false;
  const first = host.split(".")[0] ?? "";
  return (
    first === "hive" ||
    first === "account" ||
    first === "accounts" ||
    first.endsWith("-hive") ||
    first.endsWith("-account") ||
    first.endsWith("-accounts")
  );
}

/** 只接受 https 绝对外部地址；非 https / 相对路径 / 内部域 / 带凭据 URL 返回 null。 */
export function safeExternalHref(href: string): string | null {
  try {
    const url = new URL(href);
    if (url.protocol !== "https:") return null;
    if (url.username !== "" || url.password !== "") return null;
    if (isInternalHost(url.hostname)) return null;
    return url.toString();
  } catch {
    /* 非法 URL：拒绝 */
  }
  return null;
}

/** 外部站点跳转地址：只返回 https 绝对地址（含尾斜杠）；非法 origin 返回 null。 */
export function externalUrl(entry: AppDirectoryEntry): string | null {
  const raw = entry.origin().trim();
  if (raw === "") return null;
  const candidate = raw.endsWith("/") ? raw : `${raw}/`;
  return safeExternalHref(candidate);
}

/** 按 key 查条目（不存在返回 undefined）。 */
export function appDirectoryEntry(key: string): AppDirectoryEntry | undefined {
  return EXTERNAL_APP_DIRECTORY.find((entry) => entry.key === key);
}

/** 注册表全部外链（key → https URL 或 null）；非法条目由调用方过滤，不产生死链。 */
export function externalAppLinks(): Array<{ key: AppDirectoryKey; name: string; href: string | null }> {
  return EXTERNAL_APP_DIRECTORY.map((entry) => ({
    key: entry.key,
    name: entry.name,
    href: externalUrl(entry),
  }));
}

/** 分类中文映射（/apps 卡片与管理页共用单源口径）。 */
export const APP_DIRECTORY_CATEGORY_LABEL: Record<AppDirectoryCategory, string> = {
  product: "产品应用",
  integration: "集成服务",
  hub: "中心",
};

/** 分类标签（未知分类回退「未分类」，不直出英文值）。 */
export function appDirectoryCategoryLabel(category: string): string {
  return APP_DIRECTORY_CATEGORY_LABEL[category as AppDirectoryCategory] ?? "未分类";
}
