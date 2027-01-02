// FDE2E Hive web —— 应用图标 tile：官方图标库母图，失败/无母图回退 lucide 字形
//
// 装饰性（aria-hidden）：应用名称由卡片文本承担。图片加载失败 onError 切到同一 tile 内的
// 字形，不显示破图、不阻塞「打开」入口。`glyph` 可覆盖无母图时的兜底字形（如第三方授权页
// 的 AppWindowIcon）；尺寸由 className 覆盖（默认 40px）。
// 图标库母图是预成型瓦片（超椭圆/圆形，自带透明角）：有图路径 MUST NOT 叠 `rounded-*` 或
// `overflow-hidden` 二次裁剪，`img` 用 object-contain 呈现完整形状；只有无母图/失败时的字形
// tile 保留 `rounded-xl` 与 `--glass-control` 底。
// 调用方传入的 className 管尺寸/布局，MUST NOT 再给有图路径带圆角裁剪。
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
      data-image={showImage ? "true" : "false"}
      aria-hidden="true"
      className={cn(
        "flex size-10 shrink-0 items-center justify-center",
        showImage
          ? "text-foreground"
          : "glass-control rounded-xl bg-(--glass-control) text-foreground",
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
          className="size-full object-contain"
          onError={() => setFailed(true)}
        />
      ) : (
        <Glyph className="size-1/2" aria-hidden="true" />
      )}
    </span>
  );
}
