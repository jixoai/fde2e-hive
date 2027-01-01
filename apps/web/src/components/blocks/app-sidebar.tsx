// FDE2E Hive web —— 全站侧栏（hive：可折叠分组导航；accounts：扁平一级导航）
//
// 可见性同源：`visibleNavGroups({ isAdmin: entry === "hive" && isAdmin, entry, hasOrgMembership, can })`；
// `can` 来自 `useCapabilities()`（`/api/auth/me` 能力集），非 admin 的 internal 员工在 hive 侧栏
// 只看到「应用」组中能力门通过的自助条目（管理组与 `adminOnly` 条目隐藏）。
import { Link, NavLink, useLocation } from "react-router";
import { ChevronRightIcon } from "lucide-react";

import { NavUser } from "@/components/blocks/account-menu";
import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { BrandMark } from "@/components/blocks/brand-mark";
import { matchNavItem, visibleNavGroups } from "@/components/blocks/nav-items";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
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
import { useEntry } from "@/lib/entry-context";
import { useAgentQuickAccessNav } from "@/lib/hooks";

export function AppSidebar({
  account,
  isAdmin,
  tokenLogin = false,
}: {
  account: Account;
  isAdmin: boolean;
  tokenLogin?: boolean;
}) {
  const { pathname } = useLocation();
  const entry = useEntry();
  const activeItem = matchNavItem(pathname, entry);
  const { can } = useCapabilities();
  /* 组织成员或有待审核/被拒创建申请时都显示「我的组织」。 */
  const hasOrgMembership = (account.orgCount ?? 0) > 0 || (account.orgRequestCount ?? 0) > 0;
  /* 「AI 员工直达」由挂靠关系决定：仅 internal 浏览器会话可查；失败/加载中视为无挂靠。 */
  const quickAccess = useAgentQuickAccessNav({ enabled: entry === "hive" && account.realm === "internal" });
  const hasAgentAttachments = (quickAccess.data?.items.length ?? 0) > 0;
  const groups = visibleNavGroups({
    isAdmin: entry === "hive" && isAdmin,
    entry,
    internal: entry === "hive" && account.realm === "internal",
    hasOrgMembership,
    hasAgentAttachments,
    can,
  });
  const brand = entry === "accounts" ? "FDE2E" : "Hive 管理端";

  return (
    <Sidebar collapsible="icon" variant="sidebar" role="complementary" aria-label="侧栏">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" render={<Link to="/" />}>
              {entry === "accounts" ? <AccountBrandMark /> : <BrandMark />}
              <span className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">{brand}</span>
                <span className="truncate text-xs text-muted-foreground">
                  {entry === "accounts" ? "account.fde2e.com" : "hive.fde2e.com"}
                </span>
              </span>
            </SidebarMenuButton>
          </SidebarMenuItem>
        </SidebarMenu>
      </SidebarHeader>
      <SidebarContent role="navigation" aria-label="主导航">
        {groups.map((group) => {
          const items = (
            <SidebarMenu>
              {group.items.map((item) => (
                <SidebarMenuItem key={item.url}>
                  <SidebarMenuButton
                    tooltip={item.title}
                    isActive={activeItem?.url === item.url}
                    className="max-md:min-h-11 pointer-coarse:min-h-11"
                    render={<NavLink to={item.url} end={item.end} />}
                  >
                    <item.icon />
                    <span>{item.title}</span>
                  </SidebarMenuButton>
                </SidebarMenuItem>
              ))}
            </SidebarMenu>
          );
          if (entry === "accounts" || group.hideLabel) {
            return (
              <SidebarGroup key={group.label}>
                {!group.hideLabel && entry === "hive" ? (
                  <SidebarGroupLabel>{group.label}</SidebarGroupLabel>
                ) : null}
                {items}
              </SidebarGroup>
            );
          }
          return (
            <Collapsible key={group.label} defaultOpen>
              <SidebarGroup>
                <SidebarGroupLabel
                  render={<CollapsibleTrigger />}
                  className="max-md:min-h-11 pointer-coarse:min-h-11"
                >
                  {group.label}
                  <ChevronRightIcon className="ml-auto transition-transform data-[panel-open]:rotate-90" />
                </SidebarGroupLabel>
                <CollapsibleContent>{items}</CollapsibleContent>
              </SidebarGroup>
            </Collapsible>
          );
        })}
      </SidebarContent>
      <SidebarFooter>
        {/* NavUser 的「Hive 管理端」入口按 realm（internal 即可）判定，isAdmin 仅管 hive 侧菜单的
            admin 项（员工列表等）；accounts 侧该入口由 canAccessHive 控制。 */}
        <NavUser account={account} isAdmin={isAdmin} tokenLogin={tokenLogin} />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
