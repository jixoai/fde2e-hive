// FDE2E Hive web —— 列表行操作菜单（design §3.2「行操作收敛为单菜单」）
//
// 每行**一个**叶子菜单（`⋯`）承载该行全部动作（官方 DropdownMenu）；危险项在菜单内以
// destructive 样式呈现（`DropdownMenuItem variant="destructive"`）。trigger＝icon 按钮，
// 带 `aria-label`；关闭后焦点由官方件归还触发元素。
import type * as React from "react";
import { EllipsisIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { cn } from "@/lib/utils";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

export function RowActions({
  children,
  label = "更多操作",
  size = "icon-sm",
  className,
}: {
  children: React.ReactNode;
  label?: string;
  /** 触控面（390 卡片）取官方 `icon-lg`；表格保持密集档 `icon-sm`。 */
  size?: "icon-sm" | "icon-lg";
  /** 额外类（如 390 触控 `max-md:size-11 pointer-coarse:size-11`）；不覆盖官方几何默认值。 */
  className?: string;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            variant="ghost"
            size={size}
            aria-label={label}
            className={cn("max-md:size-11 pointer-coarse:size-11", className)}
          />
        }
      >
        <EllipsisIcon />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-44">
        <DropdownMenuGroup>{children}</DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
