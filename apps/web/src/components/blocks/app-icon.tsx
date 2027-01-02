// FDE2E Hive web —— 应用图标（AppIcon）：官方图标库母图，失败/无母图回退 lucide 字形
//
// 装饰性（aria-hidden）：应用名称由卡片/导航文本承担。图片加载失败 onError 切到同一容器内的
// 字形，不显示破图、不阻塞入口。`glyph` 可覆盖无母图时的兜底字形（如第三方授权页的
// AppWindowIcon）；`iconSize` 为图标库请求档位（默认 64；inline 固定 32 档）。
//
// 图标库母图是预成型超椭圆资产（透明角）：有图路径 MUST NOT 叠 `rounded-*`、`overflow-hidden`
// 或 `object-cover` 二次裁剪，`img` 用 object-contain 呈现完整形状。无母图/失败时的 lucide
// 字形兜底也不画底片（无 rounded-*、无 glass-control、无背景色），任何路径都不出现 CSS 圆角裁剪。
//
// `inline` 形态供侧栏/菜单 16px 使用：容器 `size-4`（可被 className 覆盖）、无底、无内距；
// 图片走 32 档、字形 `size-full`。调用方传入的 className 管尺寸/布局，MUST NOT 给 AppIcon
// 加圆角裁剪类（lint `agent-ui/no-app-icon-crop` 门禁）。
import { useEffect, useState } from "react";
import type { LucideIcon } from "lucide-react";

import { appGlyphFor, appIconUrl, ICON_LIBRARY_KEYS, type AppIconSize } from "@/lib/app-icon";
import { cn } from "@/lib/utils";

export function AppIcon({
  appKey,
  glyph,
  iconSize = 64,
  inline = false,
  className,
  src,
}: {
  appKey: string;
  /** 无母图/加载失败时的兜底字形；缺省用 appGlyphFor(appKey)。 */
  glyph?: LucideIcon;
  /** 图标库请求档位（默认 64；大尺寸 tile 用 128）。inline 固定走 32 档。 */
  iconSize?: AppIconSize;
  /** 侧栏/菜单内联 16px 形态：无底、无内距，容器 size-4（可被 className 覆盖）。 */
  inline?: boolean;
  className?: string;
  /** 显式来源（如应用中心的本地预览/中心母图）；缺省按 appKey 名称路由。 */
  src?: string;
}) {
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    setFailed(false);
  }, [appKey, src]);

  const Glyph = glyph ?? appGlyphFor(appKey);
  const showImage = !failed && (Boolean(src) || ICON_LIBRARY_KEYS.has(appKey));
  const resolvedSize = inline ? 32 : iconSize;
  const imageSrc = src || appIconUrl(appKey, resolvedSize);

  return (
    <span
      data-slot="app-icon"
      data-image={showImage ? "true" : "false"}
      aria-hidden="true"
      className={cn(
        "flex shrink-0 items-center justify-center text-foreground",
        inline ? "size-4" : "size-10",
        className,
      )}
    >
      {showImage ? (
        <img
          src={imageSrc}
          alt=""
          aria-hidden="true"
          loading="lazy"
          decoding="async"
          className="size-full object-contain"
          onError={() => setFailed(true)}
        />
      ) : (
        <Glyph className={inline ? "size-full" : "size-1/2"} aria-hidden="true" />
      )}
    </span>
  );
}
