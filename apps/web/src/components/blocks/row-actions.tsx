// FDE2E Hive web —— 列表行操作菜单（design §3.2「行操作收敛为单菜单」）
//
// 每行**一个**叶子菜单（`⋯`）承载该行全部动作（官方 DropdownMenu）；危险项在菜单内以
// destructive 样式呈现（`DropdownMenuItem variant="destructive"`）。trigger＝icon 按钮，
// 带 `aria-label`；关闭后焦点由官方件归还触发元素。
import type * as React from "react";
import { EllipsisIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";

export function RowActions({
  children,
  label = "更多操作",
}: {
  children: React.ReactNode;
  label?: string;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger render={<Button variant="ghost" size="icon-sm" aria-label={label} />}>
        <EllipsisIcon />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-44">
        <DropdownMenuGroup>{children}</DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
