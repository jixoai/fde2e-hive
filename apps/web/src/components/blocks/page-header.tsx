// FDE2E Hive web —— PageHeader（页面头通用件，design §2.3 通用页面骨架）
//
// 标题 + 一句话说明 + 右上主操作/次操作。窄屏（<sm）主操作下移满宽（thumb-reach）。
// 纯布局组合件（无自造材质）：标题/说明走语义令牌，动作区放官方 Button 等。
import type * as React from "react";

import { cn } from "@/lib/utils";

export function PageHeader({
  title,
  description,
  actions,
  className,
}: {
  title: React.ReactNode;
  description?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      data-slot="page-header"
      className={cn(
        "flex flex-col gap-3 sm:flex-row sm:items-start sm:justify-between",
        className,
      )}
    >
      <div className="flex min-w-0 flex-col gap-1">
        <h1 className="text-lg font-semibold tracking-tight">{title}</h1>
        {description ? (
          <p className="text-sm text-muted-foreground">{description}</p>
        ) : null}
      </div>
      {actions ? (
        <div className="flex shrink-0 flex-wrap items-center gap-2 max-sm:*:flex-1">
          {actions}
        </div>
      ) : null}
    </div>
  );
}
