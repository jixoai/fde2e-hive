// FDE2E Hive web —— 页面级筛选 Tabs 标准件（PageTabs / PageTabsList）
//
// 页面级筛选/视图切换的唯一 Tabs 入口：内部只用 shadcn 官方 Tabs / TabsList / TabsTrigger，
// 统一几何与移动触控标准：
// - 桌面 TabsList h-8（32px，触发 h-full + 1px 透明底边 = 31px）；<md 列表 h-12（48px），
//   触发 h-full（47px ≥ 44 触控）；触屏 coarse（含 1024 横屏）列表 pointer-coarse:h-12（48px）、
//   触发 pointer-coarse:h-11（44px ≥44）。
// - 列表 `p-0` + 1px 透明底边：让触发 h-full 精确落在 31/47；横向溢出交给外层滚动容器
//   （`[data-slot="page-tabs-scroll"]` overflow-x-auto）单行滚动（禁 flex-wrap / h-auto 折行压缩）。
//   列表自身 MUST NOT 设 overflow：官方 line 下划线 `after:bottom-[-5px]` 会伸出列表底部。
// - `variant="line"` 的官方激活下划线为触发器 `after:bottom-[-5px]`（伸出列表底部）：列表自身
//   MUST NOT 设 overflow（否则下划线被裁），滚动容器补底部内距 `pb-2` 容纳下划线，静止即可见。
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

/** 列表标准几何：桌面 h-8 / <md h-12（coarse 48）；p-0 + 1px 透明底边使 h-full 触发精确 31/47；不设 overflow。 */
const PAGE_TABS_LIST_CLASS =
  "h-8 max-md:h-12 pointer-coarse:h-12 p-0 border-b border-transparent w-fit max-w-full min-w-0 justify-start";
/** 触发标准几何：填满列表（h-full）且单行不压缩（flex-none 覆盖官方 flex-1）；coarse 触屏 44px。 */
const PAGE_TABS_TRIGGER_CLASS =
  "h-full flex-none shrink-0 whitespace-nowrap pointer-coarse:h-11";
/** 外层滚动容器：横向单行滚动；line variant 底部 pb-2 容纳官方 `after:bottom-[-5px]` 下划线。 */
const PAGE_TABS_SCROLL_CLASS = "min-w-0 max-w-full overflow-x-auto";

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
    <div
      data-slot="page-tabs-scroll"
      className={cn(PAGE_TABS_SCROLL_CLASS, variant === "line" && "pb-2")}
    >
      <TabsList variant={variant} aria-label={ariaLabel} className={PAGE_TABS_LIST_CLASS}>
        {items.map((item) => (
          <PageTabTrigger key={item.value} item={item} />
        ))}
      </TabsList>
    </div>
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
