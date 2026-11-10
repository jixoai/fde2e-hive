// FDE2E Hive web —— EmptyState（引导式空态，spec console-ux「页面状态矩阵」）
//
// 空态＝图标 + 人话标题 + 一句价值说明 + 一个直达主操作的按钮（禁「无数据 / Nothing here yet」）
// + 可选次动作。组合官方 Empty 件，不自造容器、不覆盖官方几何。
import type * as React from "react";

import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { cn } from "@/lib/utils";

export function EmptyState({
  icon,
  title,
  description,
  action,
  secondaryAction,
  className,
}: {
  icon?: React.ReactNode;
  /** 人话标题：说清「现在没有什么」，避免「暂无数据」。 */
  title: React.ReactNode;
  /** 一句价值：这里能做什么 / 为什么值得做。 */
  description?: React.ReactNode;
  /** 主 CTA（唯一主操作）。 */
  action?: React.ReactNode;
  /** 次动作（如「清除筛选」「查看全部」）。 */
  secondaryAction?: React.ReactNode;
  className?: string;
}) {
  return (
    <Empty data-slot="empty-state" className={cn("border", className)}>
      <EmptyHeader>
        {icon ? <EmptyMedia variant="icon">{icon}</EmptyMedia> : null}
        <EmptyTitle>{title}</EmptyTitle>
        {description ? <EmptyDescription>{description}</EmptyDescription> : null}
      </EmptyHeader>
      {action || secondaryAction ? (
        <EmptyContent>
          <div className="flex flex-wrap items-center justify-center gap-2">
            {action}
            {secondaryAction}
          </div>
        </EmptyContent>
      ) : null}
    </Empty>
  );
}
