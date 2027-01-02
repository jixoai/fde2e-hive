// FDE2E Hive web —— 页面级筛选 Tabs 标准件（PageTabs / PageTabsList）
//
// 页面级筛选/视图切换的唯一 Tabs 入口：内部只用 shadcn 官方 Tabs / TabsList / TabsTrigger，
// 统一几何与移动触控标准：
// - 桌面 TabsList h-8（32px，触发 h-full + 1px 透明底边 = 31px）；<md 列表 h-12（48px），
//   触发 h-full（47px ≥ 44 触控）。
// - 列表 `p-0` + 1px 透明底边：让触发 h-full 精确落在 31/47，同时保持官方高度语义；
//   横向溢出交给 overflow-x-auto 单行滚动（禁 flex-wrap / h-auto 折行压缩）。
// - 触发 `h-full flex-none shrink-0 whitespace-nowrap`：窄屏不压缩文字，改为整条横向滚动。
// - 支持 `variant`（default / line）与 `to/end`（深链页签渲染为 NavLink）；`children`
//   可选承载 TabsContent。`PageTabsList` 供外层已有 Tabs 根（如 Toolbar 同行/频道切换行）
//   直接嵌入标准列表。
// lint `agent-ui/no-tabs-geometry-override` 禁止 page-tabs.tsx 之外覆盖 TabsList/TabsTrigger
// 的 h-auto/flex-wrap/max-md:h-/max-md:min-h-/min-h- 几何，业务页面统一改用本组件。
import type * as React from "react";
import { NavLink } from "react-router";

import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { cn } from "@/lib/utils";

export type PageTabItem = {
  value: string;
  label: React.ReactNode;
  /** 深链页签：传入路由路径时触发器渲染为 NavLink（如 /pay、/orgs 子页签）。 */
  to?: string;
  end?: boolean;
  /** 透传 data-testid（如对话框页签）。 */
  testId?: string;
};

/** 列表标准几何：桌面 h-8 / <md h-12；p-0 + 1px 透明底边使 h-full 触发精确 31/47。 */
const PAGE_TABS_LIST_CLASS =
  "h-8 max-md:h-12 p-0 border-b border-transparent w-fit max-w-full min-w-0 justify-start overflow-x-auto";
/** 触发标准几何：填满列表（h-full）且单行不压缩（flex-none 覆盖官方 flex-1）。 */
const PAGE_TABS_TRIGGER_CLASS = "h-full flex-none shrink-0 whitespace-nowrap";

function PageTabTrigger({ item }: { item: PageTabItem }) {
  return item.to ? (
    <TabsTrigger
      value={item.value}
      data-testid={item.testId}
      className={PAGE_TABS_TRIGGER_CLASS}
      nativeButton={false}
      render={<NavLink to={item.to} end={item.end} />}
    >
      {item.label}
    </TabsTrigger>
  ) : (
    <TabsTrigger
      value={item.value}
      data-testid={item.testId}
      className={PAGE_TABS_TRIGGER_CLASS}
    >
      {item.label}
    </TabsTrigger>
  );
}

/** 标准页签列表：嵌入既有 Tabs 根（如 Toolbar 内联/频道切换行）。业务页通常直接用 PageTabs。 */
export function PageTabsList({
  ariaLabel,
  items,
  variant = "default",
}: {
  ariaLabel: string;
  items: readonly PageTabItem[];
  variant?: "default" | "line";
}) {
  return (
    <TabsList variant={variant} aria-label={ariaLabel} className={PAGE_TABS_LIST_CLASS}>
      {items.map((item) => (
        <PageTabTrigger key={item.value} item={item} />
      ))}
    </TabsList>
  );
}

export function PageTabs({
  ariaLabel,
  items,
  value,
  onValueChange,
  className,
  variant = "default",
  children,
}: {
  /** 列表可访问名（TabsList aria-label）。 */
  ariaLabel: string;
  items: readonly PageTabItem[];
  value: string;
  /** 切换回调；纯深链页签（`to` 驱动路由）可省略。 */
  onValueChange?: (value: string) => void;
  /** 根 Tabs 布局类（如 min-w-0 flex-1）；不承载列表几何。 */
  className?: string;
  variant?: "default" | "line";
  children?: React.ReactNode;
}) {
  return (
    <Tabs value={value} onValueChange={onValueChange} className={cn("min-w-0", className)}>
      <PageTabsList ariaLabel={ariaLabel} items={items} variant={variant} />
      {children}
    </Tabs>
  );
}
