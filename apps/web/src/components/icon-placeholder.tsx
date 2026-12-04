// FDE2E Hive —— IconPlaceholder（shadcn base-nova 官方件专用机械适配件）
//
// 官方 registry 件的图标位置写为 <IconPlaceholder lucide="XIcon" ... />（官方文档站点的
// 内部占位件，同一位置并置多图标库）。本仓按 UI 纪律收编：只保留 lucide 单色族，
// 此处提供显式静态映射（可 tree-shaking，避免命名空间导入拖入全量图标）。
// 用法与官方件逐字一致：<IconPlaceholder lucide="ChevronRightIcon" className="size-4" />。
// 新增图标时把 lucide 名加入下方 import 与 ICONS 映射即可。
import type * as React from "react";
import {
  CableIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronUpIcon,
  ChevronsUpDownIcon,
  CircleCheckIcon,
  CircleUserRoundIcon,
  GlobeIcon,
  InfoIcon,
  Loader2Icon,
  LogOutIcon,
  MinusIcon,
  MoreHorizontalIcon,
  OctagonXIcon,
  PanelLeftIcon,
  SearchIcon,
  Settings2Icon,
  ShapesIcon,
  SparklesIcon,
  TicketIcon,
  TriangleAlertIcon,
  UsersIcon,
  XIcon,
} from "lucide-react";

const ICONS = {
  CableIcon,
  CheckIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronUpIcon,
  ChevronsUpDownIcon,
  CircleCheckIcon,
  CircleUserRoundIcon,
  GlobeIcon,
  InfoIcon,
  Loader2Icon,
  LogOutIcon,
  MinusIcon,
  MoreHorizontalIcon,
  OctagonXIcon,
  PanelLeftIcon,
  SearchIcon,
  Settings2Icon,
  ShapesIcon,
  SparklesIcon,
  TicketIcon,
  TriangleAlertIcon,
  UsersIcon,
  XIcon,
} as const;

export type IconPlaceholderName = keyof typeof ICONS;

/**
 * 官方件的多图标库 prop（tabler/hugeicons/phosphor/remixicon）在本仓裁剪——只消费 lucide，
 * 其余 prop 原样接收后丢弃，保证收编文件逐字不改。
 */
export function IconPlaceholder({
  lucide,
  tabler,
  hugeicons,
  phosphor,
  remixicon,
  ...props
}: React.ComponentProps<"svg"> & {
  lucide: IconPlaceholderName;
  tabler?: string;
  hugeicons?: string;
  phosphor?: string;
  remixicon?: string;
}) {
  void [tabler, hugeicons, phosphor, remixicon];
  const Icon = ICONS[lucide];
  return <Icon {...props} />;
}
