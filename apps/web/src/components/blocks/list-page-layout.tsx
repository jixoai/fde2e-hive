// FDE2E Hive web —— 列表页骨架（design §6 `ListPageLayout`，tasks B6 的布局部分）
//
// 统一 6 张列表页的外层节奏：PageHeader → Toolbar → 内容 → Footer（分页）。
// **不内建表格/卡片/分页逻辑**：桌面表格 / 390 卡片分支由调用方作为 children 传入，
// 分页组件（DataPagination）也由调用方放 footer——这样各页的数据形态差异不会把骨架
// 变成第二套表格实现。
//
// 空态规则：`isEmpty` 时不渲染 footer——0 行时页码是纯噪声（现有 invite-registrations 页同口径）。
//
// 只约束骨架与间距（gap-4，与现有页 `flex flex-col gap-4` 一致），不覆盖任何官方几何。
import type * as React from "react";

import { cn } from "@/lib/utils";

export type ListPageLayoutProps = {
  /** 页面头（通常 `<PageHeader />`）；各页标题/目的陈述不同。 */
  header?: React.ReactNode;
  /** 工具行（通常 `<Toolbar />`）：搜索/筛选/刷新。 */
  toolbar?: React.ReactNode;
  /** 内容区：表格/卡片/空态/错误态；桌面与移动分支由调用方给。 */
  children: React.ReactNode;
  /** 页脚（通常 `<DataPagination />`）；`isEmpty` 时连同本节点一起不渲染。 */
  footer?: React.ReactNode;
  /** 空列表：隐藏 footer（分页），由 children 呈现 EmptyState。 */
  isEmpty?: boolean;
  className?: string;
};

/**
 * 列表页骨架件。语义化 `section` + data-slot，便于审计脚本定位与后续统一改造。
 */
export function ListPageLayout({
  header,
  toolbar,
  children,
  footer,
  isEmpty = false,
  className,
}: ListPageLayoutProps) {
  return (
    <section
      data-slot="list-page-layout"
      data-empty={isEmpty ? "true" : undefined}
      className={cn("flex flex-col gap-4", className)}
    >
      {header ? <div data-slot="list-page-header">{header}</div> : null}
      {toolbar ? <div data-slot="list-page-toolbar">{toolbar}</div> : null}
      <div data-slot="list-page-content" className="flex min-w-0 flex-col gap-3">
        {children}
      </div>
      {!isEmpty && footer ? <div data-slot="list-page-footer">{footer}</div> : null}
    </section>
  );
}
