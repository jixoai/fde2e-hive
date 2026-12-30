// FDE2E Hive web —— 应用图标 tile（40px）：官方图标库母图，失败/无母图回退 lucide 字形
//
// 装饰性（aria-hidden）：应用名称由卡片文本承担。图片加载失败 onError 切到同一 tile 内的
// 字形，不显示破图、不阻塞「打开」入口。
import { useEffect, useState } from "react";

import { appGlyphFor, appIconUrl, ICON_LIBRARY_KEYS } from "@/lib/app-icon";
import { cn } from "@/lib/utils";

export function AppIcon({
  appKey,
  className,
}: {
  appKey: string;
  /** 保留给调用方语义（tile 固定 40px，按 2× 取 64 档母图）。 */
  size?: number;
  className?: string;
}) {
  const [failed, setFailed] = useState(false);
  useEffect(() => {
    setFailed(false);
  }, [appKey]);

  const Glyph = appGlyphFor(appKey);
  const showImage = ICON_LIBRARY_KEYS.has(appKey) && !failed;

  return (
    <span
      aria-hidden="true"
      className={cn(
        "glass-control flex size-10 shrink-0 items-center justify-center overflow-hidden rounded-xl bg-(--glass-control) text-foreground",
        className,
      )}
    >
      {showImage ? (
        <img
          src={appIconUrl(appKey, 64)}
          alt=""
          aria-hidden="true"
          loading="lazy"
          decoding="async"
          className="size-full rounded-xl object-cover"
          onError={() => setFailed(true)}
        />
      ) : (
        <Glyph className="size-5" aria-hidden="true" />
      )}
    </span>
  );
}
