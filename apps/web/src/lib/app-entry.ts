// FDE2E Hive web —— 应用入口解析（accounts / hive 双入口共用）
//
// 服务端 /api/me/apps 的 entryUrl 来自 applications.entry_route（管理端路径，如 /apps/chat），
// 直接在 accounts 域使用会落到 404。本模块按 app.key + 当前入口把「打开」解析成真实可达地址：
//   - 聚合入口：key `hive` → `${hiveOrigin()}/`（仅 internal 账号可见；external 返回 unavailable）；
//   - 产品 Chat → chat.fde2e.com（VITE_CHAT_ORIGIN 可覆盖）；
//   - internal 账号的 hive 托管应用（pay/tunnels/webrtc/domains/mail/tokens/tokenapi/contact/
//     bugsink/skills/magpie/models/dive）统一指向 hive 管理端对应路径（服务端聚合后通常只返回
//     `hive` 单卡，这里保留兜底映射）；
//   - external 账号：accounts 域仅保留 `/apps/token-api`（tokenapi），其余 hive 控制台应用返回
//     unavailable（UI 不渲染卡片、无打开按钮，不产生 accounts 域死链 —— `/pay` 等控制台路由已删除）；
//   - 停止服务（public_off）→ 状态页；
//   - 未知 key → unknown（UI 不渲染卡片，避免 404）。
import { chatOrigin, hiveOrigin, type Entry } from "@/lib/entry";
import { withUrlTokenQuery } from "@/lib/url-token";
import type { MyApp } from "@/lib/api";

export type AppEntryResolution =
  | { kind: "external"; href: string }
  | { kind: "route"; to: string }
  | { kind: "hive"; href: string }
  | { kind: "stopped"; to: string }
  | { kind: "unavailable" }
  | { kind: "unknown" };

/** accounts 域仍保留的应用 key → 路由（external 的 Token API；控制台页面路由已移除）。 */
const ACCOUNTS_ROUTES: Record<string, string> = {
  tokenapi: "/apps/token-api",
};

/** hive 管理端托管的应用 key → canonical 路径（internal 兜底；entryUrl 优先）。 */
const HIVE_ROUTES: Record<string, string> = {
  pay: "/pay",
  tokens: "/tokens",
  tunnels: "/tunnels",
  domains: "/domains",
  webrtc: "/webrtc",
  mail: "/mail",
  "mail-settings": "/mail/settings",
  tokenapi: "/apps/token-api",
  bugsink: "/apps/bugsink",
  skills: "/apps/skills",
  magpie: "/apps/magpie",
  models: "/apps/models",
  dive: "/apps/dive",
  contact: "/contact",
};

const PRODUCT_KEYS = new Set(["chat"]);

export function resolveAppEntry(
  app: Pick<MyApp, "key" | "state" | "entryUrl">,
  options: { entry?: Entry; isInternalAdmin?: boolean; isInternal?: boolean } = {},
): AppEntryResolution {
  const key = app.key;
  const isInternal = options.isInternal ?? false;

  if (app.state === "public_off") {
    return { kind: "stopped", to: `/apps/${encodeURIComponent(key)}/stopped` };
  }

  if (key === "hive") {
    /* 聚合入口：始终跳 hive 管理端首页（不管 entryUrl）；external/未知 realm 不暴露。 */
    if (!isInternal) return { kind: "unavailable" };
    return { kind: "hive", href: withUrlTokenQuery(`${hiveOrigin()}/`) };
  }

  if (PRODUCT_KEYS.has(key)) {
    return { kind: "external", href: chatOrigin() };
  }

  if (Object.prototype.hasOwnProperty.call(HIVE_ROUTES, key)) {
    if (isInternal) {
      const route =
        app.entryUrl && app.entryUrl.startsWith("/") ? app.entryUrl : HIVE_ROUTES[key];
      return { kind: "hive", href: withUrlTokenQuery(`${hiveOrigin()}${route}`) };
    }
    if (Object.prototype.hasOwnProperty.call(ACCOUNTS_ROUTES, key)) {
      return { kind: "route", to: ACCOUNTS_ROUTES[key] };
    }
    /* external 的 hive 控制台应用：accounts 域已无对应路由，不产生死链。 */
    return { kind: "unavailable" };
  }

  /* 未收录的 key 不产生猜测链接（避免 accounts 域 404）。 */
  return { kind: "unknown" };
}

/** 是否有可信的绝对外链入口（仅 http/https），避免 javascript: 等注入。 */
export function safeExternalHref(href: string): string | null {
  try {
    const url = new URL(href);
    if (url.protocol === "https:" || url.protocol === "http:") return url.toString();
  } catch {
    /* 非法 URL：拒绝 */
  }
  return null;
}
