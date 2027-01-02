// FDE2E Hive web —— 全站侧栏（hive：可折叠分组导航；accounts：扁平一级导航）
//
// 可见性同源：`visibleNavGroups({ isAdmin: entry === "hive" && isAdmin, entry, hasOrgMembership, can })`；
// `can` 来自 `useCapabilities()`（`/api/auth/me` 能力集），非 admin 的 internal 员工在 hive 侧栏
// 只看到「应用」组中能力门通过的自助条目（管理组与 `adminOnly` 条目隐藏）。
import { Link, NavLink, useLocation } from "react-router";
import { ChevronRightIcon } from "lucide-react";

import { NavUser } from "@/components/blocks/account-menu";
import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { AppIcon } from "@/components/blocks/app-icon";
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
  useSidebar,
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
  const { state, isMobile } = useSidebar();
  const brand = entry === "accounts" ? "FDE2E" : "Hive 管理端";
  /* 仅桌面收起态（data-collapsible=icon 隐藏了可见品牌文字）需要 aria-label 兜底可访问名；
     移动抽屉（isMobile=true）虽然沿用 collapsed state，但可见文字仍显示，不得叠 aria-label。 */
  const collapsed = state === "collapsed";
  const iconOnlyBrand = collapsed && !isMobile;

  return (
    <Sidebar collapsible="icon" variant="sidebar" role="complementary" aria-label="侧栏">
      <SidebarHeader>
        <SidebarMenu>
          <SidebarMenuItem>
            {/* accounts 入口：侧栏品牌位是预成型超椭圆资产（透明角），SidebarMenuButton 原语的
                overflow-hidden 会在收起态（size-8 与图标同盒）裁掉四角——只在 accounts 调用点
                overlay `overflow-visible`（不改 sidebar.tsx 原语全局行为）；hive 的 BrandMark 是
                独立 tile 圆角，保持原语默认。 */}
            <SidebarMenuButton
              size="lg"
              className={entry === "accounts" ? "overflow-visible" : undefined}
              aria-label={entry === "accounts" && iconOnlyBrand ? "FDE2E 账号" : undefined}
              render={<Link to="/" />}
            >
              {entry === "accounts" ? <AccountBrandMark /> : <BrandMark />}
              {/* accounts 入口按钮已改 overflow-visible（避免裁超椭圆品牌图），收起态（data-collapsible=icon）
                  必须显式隐藏品牌文字，防止文字溢出按钮；hive 保持原 overflow-hidden 行为。 */}
              <span
                className={
                  entry === "accounts"
                    ? "grid flex-1 text-left text-sm leading-tight group-data-[collapsible=icon]:hidden"
                    : "grid flex-1 text-left text-sm leading-tight"
                }
              >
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
                    {item.appKey ? (
                      <AppIcon appKey={item.appKey} inline className="size-4" />
                    ) : item.icon ? (
                      <item.icon />
                    ) : null}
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
