// FDE2E Hive web —— 全站侧栏（hive：可折叠分组导航；accounts：扁平一级导航）
import { Link, NavLink, useLocation } from "react-router";
import { ChevronRightIcon } from "lucide-react";

import { NavUser } from "@/components/blocks/account-menu";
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

export function AppSidebar({ account, isAdmin }: { account: Account; isAdmin: boolean }) {
  const { pathname } = useLocation();
  const entry = useEntry();
  const activeItem = matchNavItem(pathname, entry);
  const { can } = useCapabilities();
  /* 组织成员或有待审核/被拒创建申请时都显示「我的组织」。 */
  const hasOrgMembership = (account.orgCount ?? 0) > 0 || (account.orgRequestCount ?? 0) > 0;
  const groups = visibleNavGroups({
    isAdmin: entry === "hive" && isAdmin,
    entry,
    hasOrgMembership,
    can,
  });
  const brand = entry === "accounts" ? "FDE2E" : "Hive 管理端";

  return (
    <Sidebar collapsible="icon" variant="sidebar" role="complementary" aria-label="侧栏">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            <SidebarMenuButton size="lg" render={<Link to={entry === "accounts" ? "/" : "/users"} />}>
              <BrandMark />
              <span className="grid flex-1 text-left text-sm leading-tight">
                <span className="truncate font-medium">{brand}</span>
                <span className="truncate text-xs text-muted-foreground">
                  {entry === "accounts" ? "accounts.fde2e.com" : "hive.fde2e.com"}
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
        <NavUser account={account} isAdmin={isAdmin} />
      </SidebarFooter>
      <SidebarRail />
    </Sidebar>
  );
}
