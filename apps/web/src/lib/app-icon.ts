// FDE2E Hive web —— 应用图标解析（图标库名称路由 + lucide 单色字形兜底）
//
// 官方图标库由主仓 change feat-app-icon-library 提供：`{centerOrigin}/icons/{appKey}/{size}.png`。
// 只有已收录母图的 key 才走 <img>；其余（含未知 key）用 APP_GLYPHS 的 lucide 字形 tile 兜底，
// 不出现破图占位。图标是装饰（aria-hidden），应用名称由卡片文本承担。
import {
  BugIcon,
  DatabaseIcon,
  GlobeIcon,
  InboxIcon,
  KeyRoundIcon,
  KeySquareIcon,
  LayersIcon,
  LayoutGridIcon,
  MailIcon,
  MessageSquareIcon,
  NetworkIcon,
  PackageIcon,
  RadioTowerIcon,
  SlidersHorizontalIcon,
  WalletIcon,
  WaypointsIcon,
  type LucideIcon,
} from "lucide-react";

import { centerOrigin } from "@/lib/entry";

export type AppIconSize = 32 | 64 | 128 | 256;

/** 已收录官方图标库母图的 app key（其余 key 直接走字形兜底，不发图片请求）。 */
export const ICON_LIBRARY_KEYS: ReadonlySet<string> = new Set([
  "center",
  "omni",
  "omni-canary",
  "cua",
  "bu",
  "skills",
  "browser",
  "chat",
  "dive",
  "tokenapi",
]);

/** 图标库名称路由：`{centerOrigin}/icons/{appKey}/{size}.png`。 */
export function appIconUrl(appKey: string, size: AppIconSize = 64): string {
  return `${centerOrigin()}/icons/${encodeURIComponent(appKey)}/${size}.png`;
}

/** 无母图应用的单色字形（lucide，视觉语言同源）。`hive` 是聚合入口，无母图走字形兜底。 */
export const APP_GLYPHS: Record<string, LucideIcon> = {
  hive: LayoutGridIcon,
  chat: MessageSquareIcon,
  dive: SlidersHorizontalIcon,
  tokenapi: KeySquareIcon,
  bugsink: BugIcon,
  skills: PackageIcon,
  magpie: DatabaseIcon,
  models: WaypointsIcon,
  contact: InboxIcon,
  tunnels: GlobeIcon,
  domains: NetworkIcon,
  webrtc: RadioTowerIcon,
  pay: WalletIcon,
  tokens: KeyRoundIcon,
  mail: MailIcon,
  "mail-settings": MailIcon,
};

export const DEFAULT_APP_GLYPH: LucideIcon = LayersIcon;

/** OIDC client_id → 官方图标库 app key（第三方授权同意页展示应用图标用）。
 *  未收录的 client（如自定义 / echo-web）返回 null → 调用方走 lucide 字形 tile 兜底。 */
const OIDC_CLIENT_APP_KEYS: Record<string, string> = {
  "chat-web": "chat",
  "dive-web": "dive",
  "tokenapi-web": "tokenapi",
};

/** client_id → app key；无对应母图返回 null。 */
export function appKeyForClientId(clientId: string): string | null {
  const key = OIDC_CLIENT_APP_KEYS[clientId.trim().toLowerCase()];
  return key !== undefined && ICON_LIBRARY_KEYS.has(key) ? key : null;
}

/** appKey → 字形组件；未映射 key 回退默认字形。 */
export function appGlyphFor(appKey: string): LucideIcon {
  return Object.prototype.hasOwnProperty.call(APP_GLYPHS, appKey)
    ? (APP_GLYPHS[appKey] ?? DEFAULT_APP_GLYPH)
    : DEFAULT_APP_GLYPH;
}
