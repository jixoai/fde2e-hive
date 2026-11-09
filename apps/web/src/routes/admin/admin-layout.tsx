// FDE2E Hive web —— 管理台布局（收编 shadcn 官方 block sidebar-07 的 page.tsx 骨架
// + dashboard-01 的 SiteHeader 形态）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/sidebar-07.json（page.tsx）、
//   https://ui.shadcn.com/r/styles/base-nova/dashboard-01.json（components/site-header.tsx）
// 机械适配：import 路径改本仓别名；IconPlaceholder → 本仓 lucide（无）。
// 业务接线：AppSidebar → AdminSidebar（Hive 四页）；Breadcrumb 显示当前页；右侧主题切换。
import { Outlet, useLocation } from "react-router";

import { AdminSidebar } from "@/components/blocks/admin-sidebar";
import { ThemeToggle } from "@/components/theme-toggle";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbPage,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Separator } from "@/components/ui/separator";
import { SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";
import { useMe } from "@/lib/hooks";

const PAGE_TITLES: Array<{ prefix: string; title: string }> = [
  { prefix: "/admin/accounts", title: "账户管理" },
  { prefix: "/admin/subaccounts", title: "子账号" },
  { prefix: "/admin/domains", title: "域名管理" },
  { prefix: "/admin/invites", title: "邀请码" },
  { prefix: "/admin/capabilities", title: "功能分配" },
  { prefix: "/admin/settings", title: "注册策略" },
];

export function AdminLayout() {
  const me = useMe();
  const { pathname } = useLocation();
  const current = PAGE_TITLES.find((entry) => pathname.startsWith(entry.prefix));
  const account = me.data?.account;
  const initial = (account?.displayName ?? account?.username ?? "A").slice(0, 1).toUpperCase();

  if (!account) {
    return null;
  }

  return (
    <SidebarProvider
      style={
        {
          "--sidebar-width": "calc(var(--spacing) * 72)",
          "--header-height": "calc(var(--spacing) * 12)",
        } as React.CSSProperties
      }
    >
      <AdminSidebar account={account} />
      <SidebarInset>
        <header className="flex h-(--header-height) shrink-0 items-center gap-2 border-b transition-[width,height] ease-linear group-has-data-[collapsible=icon]/sidebar-wrapper:h-(--header-height)">
          <div className="flex w-full items-center gap-1 px-4 lg:gap-2 lg:px-6">
            <SidebarTrigger className="-ml-1" />
            <Separator
              orientation="vertical"
              className="mx-2 h-4 data-vertical:self-auto"
            />
            <Breadcrumb>
              <BreadcrumbList>
                <BreadcrumbItem className="hidden md:block">管理台</BreadcrumbItem>
                <BreadcrumbSeparator className="hidden md:block" />
                <BreadcrumbItem>
                  <BreadcrumbPage>{current?.title ?? "总览"}</BreadcrumbPage>
                </BreadcrumbItem>
              </BreadcrumbList>
            </Breadcrumb>
            <div className="ml-auto flex items-center gap-2">
              <ThemeToggle />
              <Avatar className="size-7" aria-hidden>
                <AvatarFallback>{initial}</AvatarFallback>
              </Avatar>
            </div>
          </div>
        </header>
        <div className="flex flex-1 flex-col gap-4 p-4 pt-4 lg:p-6">
          <Outlet />
        </div>
      </SidebarInset>
    </SidebarProvider>
  );
}
