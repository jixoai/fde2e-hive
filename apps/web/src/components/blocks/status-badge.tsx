// FDE2E Hive web —— StatusBadge（状态语义徽章唯一形态，design §6）
//
// 官方 Badge（base-nova）组合：结构/类名逐字保留，只把 tone 映射到本仓语义令牌
// （glass.css 的 `<tone>-soft` / `<tone>-soft-foreground` / `<tone>-line`）。
// 不覆盖官方圆角/内距/高度/字号，不自造材质；图标用官方 `data-icon="inline-start"` 约定。
//
// 边框说明：官方 base-nova Badge 的结构是 `border border-transparent`（1px 实边框），
// `outline` 变体只把颜色改成 `border-border`（Tailwind 主题里 `--color-border` → `var(--border)`），
// 并没有 border-width: 0，也没有 inset 阴影描边。所以 tone 描边只要「就地重绑 `--border`
// 令牌」（`[--border:var(--color-*-line)]`），官方类名就会原样消费它——既不改结构/不自造
// 材质，也不需要我们额外加 border/box-shadow。
import type * as React from "react";

import { Badge } from "@/components/ui/badge";
import type { StatusTone } from "@/lib/status";
import { cn } from "@/lib/utils";

/** tone → 语义令牌类（颜色本体在 glass.css；对比度实算见交付报告）。 */
const TONE_CLASS: Record<StatusTone, string> = {
  success: "[--border:var(--color-success-line)] bg-success-soft text-success-soft-foreground",
  warning: "[--border:var(--color-warning-line)] bg-warning-soft text-warning-soft-foreground",
  danger: "[--border:var(--color-danger-line)] bg-danger-soft text-danger-soft-foreground",
  info: "[--border:var(--color-info-line)] bg-info-soft text-info-soft-foreground",
  neutral: "[--border:var(--color-neutral-line)] bg-neutral-soft text-neutral-soft-foreground",
};

export function StatusBadge({
  tone,
  label,
  description,
  icon,
  className,
}: {
  tone: StatusTone;
  label: React.ReactNode;
  /** 一句话解释；提供时作为原生 title（悬停提示），不占用一级版面。 */
  description?: string;
  icon?: React.ReactNode;
  className?: string;
}) {
  return (
    <Badge
      variant="outline"
      className={cn(TONE_CLASS[tone], className)}
      title={description}
      data-tone={tone}
    >
      {icon}
      {label}
    </Badge>
  );
}
