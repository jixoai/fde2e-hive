// FDE2E Hive web —— 表格三态行（加载骨架 / 空态 / 错误态，design §8「骨架与内容同形」）
//
// 骨架行与内容同形（逐列占位，首列最宽），行高按官方 TableCell（p-2 + text-sm 20px）
// 校准为 h-5，避免加载→内容的高度跳动；空态/错误态由调用方给文案，本件只负责整行承载。
import type * as React from "react";

import { Skeleton } from "@/components/ui/skeleton";
import { TableCell, TableRow } from "@/components/ui/table";
import { cn } from "@/lib/utils";

/** 列宽节奏（无显式 widths 时按此循环；全部为静态类名，可被 Tailwind 扫描）。 */
const DEFAULT_WIDTHS = ["w-40", "w-28", "w-32", "w-24", "w-20", "w-16"] as const;

/** 与最终内容同形的行骨架（首帧加载用；固定行高，不发生跳动）。 */
export function TableSkeletonRows({
  rows = 5,
  columns,
  widths,
}: {
  rows?: number;
  columns: number;
  /** 可选逐列宽度类（与真实列对齐）；缺省用 DEFAULT_WIDTHS 循环。 */
  widths?: readonly string[];
}) {
  const columnCount = Math.max(1, columns);
  return (
    <>
      {Array.from({ length: rows }).map((_, rowIndex) => (
        <TableRow key={rowIndex} className="hover:bg-transparent">
          {Array.from({ length: columnCount }).map((__, columnIndex) => (
            <TableCell key={columnIndex}>
              <Skeleton
                className={cn(
                  "h-5",
                  widths?.[columnIndex] ?? DEFAULT_WIDTHS[columnIndex % DEFAULT_WIDTHS.length],
                )}
              />
            </TableCell>
          ))}
        </TableRow>
      ))}
    </>
  );
}

/** 横跨全部列的状态整行（空态 / 筛选无果 / 错误态）。 */
export function TableStateRow({
  columns,
  children,
  className,
}: {
  columns: number;
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <TableRow className="hover:bg-transparent">
      <TableCell colSpan={columns} className={cn("whitespace-normal", className)}>
        {children}
      </TableCell>
    </TableRow>
  );
}
