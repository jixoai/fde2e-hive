// FDE2E Hive web —— 作用域切换器（顶栏，spec console-ux「作用域切换器与真源唯一」）
//
// `我的资产` / `全站` 两档；`全站` 仅 admin（非 admin 呈现**静态**「我的资产」标签，
// 不提供不可用选项）。**切换不换页**——同一 canonical 页换数据作用域。
import { ChevronDownIcon, LayersIcon, UserIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuLabel,
  DropdownMenuRadioGroup,
  DropdownMenuRadioItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { useScope, type Scope } from "@/lib/scope";

export function ScopeSwitcher() {
  const { scope, setScope, canSwitch } = useScope();

  if (!canSwitch) {
    return (
      <span className="flex items-center gap-1.5 rounded-md border px-2 py-1 text-xs text-muted-foreground">
        <UserIcon className="size-3.5" aria-hidden />
        我的资产
      </span>
    );
  }

  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button variant="outline" size="sm" aria-label="切换作用域" className="max-md:h-11 pointer-coarse:h-11">
            {scope === "all" ? <LayersIcon /> : <UserIcon />}
            {scope === "all" ? "全站" : "我的资产"}
            <ChevronDownIcon />
          </Button>
        }
      />
      <DropdownMenuContent align="start" className="w-56">
        <DropdownMenuGroup>
          <DropdownMenuLabel>数据作用域</DropdownMenuLabel>
        </DropdownMenuGroup>
        <DropdownMenuRadioGroup
          value={scope}
          onValueChange={(value) => setScope(value as Scope)}
        >
          <DropdownMenuRadioItem value="mine">我的资产</DropdownMenuRadioItem>
          <DropdownMenuRadioItem value="all">全站</DropdownMenuRadioItem>
        </DropdownMenuRadioGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}
