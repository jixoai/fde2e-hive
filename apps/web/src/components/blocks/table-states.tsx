// FDE2E Hive web —— 表格三态行（加载骨架 / 空态 / 错误态，design §3.2「空/加载/错误」）
//
// 骨架行数＝内容高度（避免跳动）；空态与筛选无果由调用方给不同文案；错误态不出现无限骨架
// （错误在表外呈现，见各页 `<ErrorState>`）——本件只负责「表内」的骨架与状态整行。
import type * as React from "react";

import { Skeleton } from "@/components/ui/skeleton";
import { TableCell, TableRow } from "@/components/ui/table";

/** 与最终内容同形的行骨架（首帧加载用）。 */
export function TableSkeletonRows({ rows = 5, columns }: { rows?: number; columns: number }) {
  return (
    <>
      {Array.from({ length: rows }).map((_, index) => (
        <TableRow key={index} className="hover:bg-transparent">
          <TableCell colSpan={columns}>
            <Skeleton className="h-6 w-full" />
          </TableCell>
        </TableRow>
      ))}
    </>
  );
}

/** 横跨全部列的状态整行（空态 / 筛选无果）。 */
export function TableStateRow({
  columns,
  children,
}: {
  columns: number;
  children: React.ReactNode;
}) {
  return (
    <TableRow className="hover:bg-transparent">
      <TableCell colSpan={columns} className="whitespace-normal">
        {children}
      </TableCell>
    </TableRow>
  );
}
