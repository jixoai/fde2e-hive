// FDE2E Hive web —— 应用入口解析（accounts / hive 双入口共用）
//
// 服务端 /api/me/apps 的 entryUrl 来自 applications.entry_route（管理端路径，如 /apps/chat），
// 直接在 accounts 域使用会落到 404。本模块按 app.key + 当前入口把「打开」解析成真实可达地址：
//   - 产品 Chat → chat.fde2e.com（VITE_CHAT_ORIGIN 可覆盖）；
//   - accounts 域既有自助路由（tokens/tunnels/domains/webrtc/mail/tokenapi）；
//   - 仅内部管理端页面（bugsink/skills/magpie/models/dive/contact）：internal admin 指向
//     `${hiveOrigin()}${entry_route}`，非 internal admin 返回 unavailable（UI 隐藏按钮，不产生死链）；
//   - 停止服务（public_off）→ 状态页；
//   - 未知 key → unknown（UI 不渲染链接，避免 404）。
import { chatOrigin, hiveOrigin, type Entry } from "@/lib/entry";
import type { MyApp } from "@/lib/api";

export type AppEntryResolution =
  | { kind: "external"; href: string }
  | { kind: "route"; to: string }
  | { kind: "hive"; href: string }
  | { kind: "stopped"; to: string }
  | { kind: "unavailable" }
  | { kind: "unknown" };

/** accounts 域可用的应用 key → 路由。 */
const ACCOUNTS_ROUTES: Record<string, string> = {
  tokens: "/tokens",
  tunnels: "/tunnels",
  domains: "/domains",
  webrtc: "/webrtc",
  mail: "/mail/settings",
  "mail-settings": "/mail/settings",
  tokenapi: "/apps/token-api",
  pay: "/pay",
};

/** 仅内部管理端页面（accounts 入口不提供业务页）。 */
const ADMIN_ONLY_ENTRY_ROUTES: Record<string, string> = {
  bugsink: "/apps/bugsink",
  skills: "/apps/skills",
  magpie: "/apps/magpie",
  models: "/apps/models",
  dive: "/apps/dive",
  contact: "/contact",
};

const PRODUCT_KEYS = new Set(["chat"]);

export function isAdminOnlyAppKey(key: string): boolean {
  return Object.prototype.hasOwnProperty.call(ADMIN_ONLY_ENTRY_ROUTES, key);
}

export function resolveAppEntry(
  app: Pick<MyApp, "key" | "state" | "entryUrl">,
  options: { entry?: Entry; isInternalAdmin?: boolean } = {},
): AppEntryResolution {
  const key = app.key;
  const isInternalAdmin = options.isInternalAdmin ?? false;

  if (app.state === "public_off") {
    return { kind: "stopped", to: `/apps/${encodeURIComponent(key)}/stopped` };
  }

  if (PRODUCT_KEYS.has(key)) {
    return { kind: "external", href: chatOrigin() };
  }

  if (Object.prototype.hasOwnProperty.call(ACCOUNTS_ROUTES, key)) {
    return { kind: "route", to: ACCOUNTS_ROUTES[key] };
  }

  if (isAdminOnlyAppKey(key)) {
    if (!isInternalAdmin) return { kind: "unavailable" };
    const route =
      app.entryUrl && app.entryUrl.startsWith("/")
        ? app.entryUrl
        : ADMIN_ONLY_ENTRY_ROUTES[key];
    return { kind: "hive", href: `${hiveOrigin()}${route}` };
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
