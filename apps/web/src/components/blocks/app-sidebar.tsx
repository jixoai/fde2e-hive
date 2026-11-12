// FDE2E Hive web —— 全站侧栏（收编 shadcn 官方 block sidebar-07 的 app-sidebar 形态）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/sidebar-07.json
// 机械适配：import 路径改本仓别名；IconPlaceholder → 本仓 lucide 单色（导航表见 nav-items.ts）。
// 业务接线（允许的组合层）：分组导航＝总览 / 接入 / 应用 / 账户 / 管理（仅 admin），页面由 useScope 决定
//   数据作用域；用户菜单＝NavUser（官方页脚形态）。官方 class/结构/状态语义逐字保留。
//
// 可见性：`visibleNavGroups` 收 admin / 子账号 / **应用能力**（`useCapabilities().can`）三个维度；
// 窄屏 Sheet 由官方 Sidebar 内建呈现，与桌面侧栏同一份数据源（不另写移动导航）。
import { Link, NavLink, useLocation } from "react-router";

import { NavUser } from "@/components/blocks/account-menu";
import { BrandMark } from "@/components/blocks/brand-mark";
import { visibleNavGroups, type NavItem } from "@/components/blocks/nav-items";
import {
  Sidebar,
  SidebarContent,
  SidebarFooter,
  SidebarGroup,
  SidebarGroupLabel,
  SidebarHeader,
  SidebarMenu,
  SidebarMenuButton,
  SidebarMenuItem,
  SidebarRail,
} from "@/components/ui/sidebar";
import type { Account } from "@/lib/api";
import { useCapabilities } from "@/lib/capability-gate";

function isActive(item: NavItem, pathname: string): boolean {
  if (item.end) return pathname === item.url;
  return pathname === item.url || pathname.startsWith(`${item.url}/`);
}

export function AppSidebar({ account, isAdmin }: { account: Account; isAdmin: boolean }) {
  const { pathname } = useLocation();
  const { can } = useCapabilities();
  const groups = visibleNavGroups({ isAdmin, isSub: account.kind === "sub", can });

  // variant 显式取官方默认 `sidebar`：侧栏齐平贴边、容器右侧 `border-r` 分隔线（官方语义）。
  // 不用 `inset`——inset 会给容器 p-2、给 SidebarInset 加 m-2/圆角/阴影（内容四周留边、
  // `w-full` + 右内边距在窄视口必然横向溢出，滚动落到 body）。目标形态对齐 Cloudflare：
  // 侧栏齐平 + 内容全幅，横向滚动只允许在表格容器（[data-slot=table-container]）内部。
  return (
    <Sidebar collapsible="icon" variant="sidebar" role="complementary" aria-label="侧栏">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" render={<Link to="/" />}>
              <BrandMark />
              <span className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">FDE2E Hive</span>
                <span className="truncate text-xs text-muted-foreground">控制台</span>
              </span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent role="navigation" aria-label="主导航">
        {groups.map((group) => (
          <SidebarGroup key={group.label}>
            {!group.hideLabel && <SidebarGroupLabel>{group.label}</SidebarGroupLabel>}
            <SidebarMenu>
              {group.items.map((item) => (
                <SidebarMenuItem key={item.url}>
                  <SidebarMenuButton
                    tooltip={item.title}
                    isActive={isActive(item, pathname)}
                    render={<NavLink to={item.url} end={item.end} />}
                  >
                    <item.icon />
                    <span>{item.title}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          </SidebarGroup>
        ))}
      </SidebarContent>
      <SidebarFooter>
        <NavUser account={account} isAdmin={isAdmin} />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
