// FDE2E Hive web —— 头像展示辅助（纯函数，无 DOM 依赖）
//
// 服务端 `/api/auth/me` 下发 `avatarUrl` 基础路径（`/api/avatars/{accountId}`），
// 展示时按需要的档位拼接 `/64`、`/128`、`/256`。无头像时为 null，调用方保留首字母占位。

import { withUrlTokenQuery } from "@/lib/url-token";

/** 服务端派生的头像尺寸档位。 */
export type AvatarSize = 64 | 128 | 256;

/**
 * 拼接头像图片地址：`base + "/" + size`；提供 `version`（`account.avatarUpdatedAt`）时
 * 追加 `?v=<encodeURIComponent(version)>`，替换头像后 URL 立即变化以绕过浏览器缓存。
 * base 为空/空白或仅斜杠时返回 null（表示无头像，调用方显示 fallback）。
 */
export function avatarImageUrl(
  base: string | null | undefined,
  size: AvatarSize,
  version?: string | null,
): string | null {
  if (!base) return null;
  const trimmed = base.trim().replace(/\/+$/, "");
  if (!trimmed) return null;
  const url = `${trimmed}/${size}`;
  return withUrlTokenQuery(version ? `${url}?v=${encodeURIComponent(version)}` : url);
}

/** 显示名/用户名的首字母（大写）；空串回退 `?`。 */
export function initialsOf(name: string): string {
  return Array.from(name.trim())[0]?.toUpperCase() ?? "?";
}
