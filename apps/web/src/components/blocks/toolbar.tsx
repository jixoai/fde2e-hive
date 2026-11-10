// FDE2E Hive web —— Toolbar（列表页工具行通用件，design §2.3 / §3.2）
//
// 筛选 / 搜索 / 视图控制的一行容器（内容＝官方 Select / InputGroup / Button）。
// 搜索用 InputGroup + SearchIcon；关键词回写 URL 由页面负责（可分享/可回退）。
import type * as React from "react";

import { cn } from "@/lib/utils";

export function Toolbar({
  children,
  className,
}: {
  children: React.ReactNode;
  className?: string;
}) {
  return (
    <div
      data-slot="toolbar"
      className={cn("flex flex-wrap items-center gap-2", className)}
    >
      {children}
    </div>
  );
}
