// FDE2E Hive web —— 应用图标 tile：官方图标库母图，失败/无母图回退 lucide 字形
//
// 装饰性（aria-hidden）：应用名称由卡片文本承担。图片加载失败 onError 切到同一 tile 内的
// 字形，不显示破图、不阻塞「打开」入口。`glyph` 可覆盖无母图时的兜底字形（如第三方授权页
// 的 AppWindowIcon）；尺寸由 className 覆盖（默认 40px / rounded-xl）。
import { useEffect, useState } from "react";
import type { LucideIcon } from "lucide-react";

import { appGlyphFor, appIconUrl, ICON_LIBRARY_KEYS, type AppIconSize } from "@/lib/app-icon";
import { cn } from "@/lib/utils";

export function AppIcon({
  appKey,
  glyph,
  iconSize = 64,
  className,
}: {
  appKey: string;
  /** 无母图/加载失败时的兜底字形；缺省用 appGlyphFor(appKey)。 */
  glyph?: LucideIcon;
  /** 图标库请求档位（默认 64；大尺寸 tile 用 128）。 */
  iconSize?: AppIconSize;
  className?: string;
}) {
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    setFailed(false);
  }, [appKey]);

  const Glyph = glyph ?? appGlyphFor(appKey);
  const showImage = ICON_LIBRARY_KEYS.has(appKey) && !failed;

  return (
    <span
      data-slot="app-icon"
      aria-hidden="true"
      className={cn(
        "glass-control flex size-10 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-(--glass-control) text-foreground",
        className,
      )}
    >
      {showImage ? (
        <img
          src={appIconUrl(appKey, iconSize)}
          alt=""
          aria-hidden="true"
          loading="lazy"
          decoding="async"
          className="size-full rounded-xl object-cover"
          onError={() => setFailed(true)}
        />
      ) : (
        <Glyph className="size-1/2" aria-hidden="true" />
      )}
    </span>
  );
}
