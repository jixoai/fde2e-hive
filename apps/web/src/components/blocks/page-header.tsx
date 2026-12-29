// FDE2E Hive web —— PageHeader（页面头通用件，design §2.3 通用页面骨架）
//
// 层级：h1（24px，页面唯一主标题）→ 右上主操作/次操作；新页面不使用 eyebrow/description。
// 窄屏（<sm）主操作下移满宽（thumb-reach）。
// 纯布局组合件（无自造材质）：标题走语义令牌，动作区放官方 Button 等。
import type * as React from "react";

import { cn } from "@/lib/utils";

export function PageHeader({
  eyebrow,
  title,
  description,
  actions,
  className,
}: {
  /** @deprecated 设计圣杯：眉标不再使用（保留兼容未迁移页面）。 */
  eyebrow?: React.ReactNode;
  title: React.ReactNode;
  /** @deprecated 设计圣杯：页面说明句不再使用（保留兼容未迁移页面）。 */
  description?: React.ReactNode;
  actions?: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      data-slot="page-header"
      className={cn(
        "flex flex-col gap-4 sm:flex-row sm:items-start sm:justify-between",
        className,
      )}
    >
      <div className="flex min-w-0 flex-col gap-1">
        {eyebrow ? (
          <p className="text-xs font-medium text-muted-foreground">{eyebrow}</p>
        ) : null}
        <h1 className="text-2xl font-semibold tracking-tight text-balance">{title}</h1>
        {description ? (
          <p className="text-sm text-muted-foreground text-pretty">{description}</p>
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
