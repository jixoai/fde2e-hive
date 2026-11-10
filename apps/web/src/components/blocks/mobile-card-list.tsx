// FDE2E Hive web —— 390 断点卡片列表（design §3.5「<md 优先切卡片列表」）
//
// 组合官方 Item 族（`ItemGroup` 带 role=list，`Item variant="outline"` 逐条卡）；
// 本件只做**布局容器与加载骨架**，卡内容由各页按字段组装——避免四页各写一份容器。
// 与表格分支互斥（`useIsMobile` 单分支），移动端不渲染表格 DOM（无重复语义）。
import type * as React from "react";

import { ItemGroup } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";

/** 卡片列表容器（官方 ItemGroup：role=list + 纵向节奏）。 */
export function MobileCardList({ children }: { children: React.ReactNode }) {
  return <ItemGroup data-slot="mobile-card-list">{children}</ItemGroup>;
}

/** 与卡片同形的加载骨架（首帧加载；高度≈单卡，避免跳动）。 */
export function MobileCardSkeleton({ rows = 4 }: { rows?: number }) {
  return (
    <div className="flex flex-col gap-3" role="status" aria-label="列表加载中">
      {Array.from({ length: rows }).map((_, index) => (
        <Skeleton key={index} className="h-24 w-full rounded-lg" />
      ))}
    </div>
  );
}
