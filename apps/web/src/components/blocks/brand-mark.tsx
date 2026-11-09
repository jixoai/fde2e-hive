// FDE2E Hive web —— 品牌标识（BrandMark）单源
//
// 全站品牌标识统一令牌与尺寸/圆角：bg-primary/text-primary-foreground（语义令牌，
// 亮暗同源冷色）+ size-7 rounded-md。使用面：登录/注册/改密/账户外壳头部、
// 管理台侧栏 logo、守卫页（加载/失败/403/404）品牌头部。
// 图标＝lucide 单色族（ShapesIcon）；禁硬编码色。
import { ShapesIcon } from "lucide-react";

import { cn } from "@/lib/utils";

export function BrandMark({ className }: { className?: string }) {
  return (
    <div
      data-slot="brand-mark"
      className={cn(
        "flex size-7 shrink-0 items-center justify-center rounded-md bg-primary text-primary-foreground",
        className,
      )}
    >
      <ShapesIcon className="size-4" />
    </div>
  );
}
