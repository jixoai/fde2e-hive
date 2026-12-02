// FDE2E Hive web —— 全站壳层（spec console-ux「统一全局壳层」；design §2.1）
//
// **一套**壳服务所有登录后页面（登录/注册/强改密仍走各自独立品牌壳）。取代此前的
// 双壳结构（顶栏 AuthedShell + 管理台 AdminLayout）——双壳双入口是 IA 病灶。
//
// 结构：侧栏（官方 sidebar-07 分组的可折叠导航）+ 顶栏（抽屉触发 / 作用域切换器 /
// ⌘K 命令面板 / 通知 / 主题 / 账户菜单）+ 面包屑 + 内容区。窄屏（<768px）侧栏由
// 官方 Sidebar 内建的 Sheet 呈现，顶栏保留抽屉触发与作用域切换器。
//
// 材质：侧栏／顶栏＝solid-glass 最薄的板（`.glass-panel`）；内容卡片＝`bg-card`
// 自动上材质。内容区标 `data-glass="flat"`＝性能收窄（长列表/卡片不叠加 blur）。
import type * as React from "react";
import { useCallback, useState } from "react";
import { Outlet, useLocation } from "react-router";

import { AccountMenu } from "@/components/blocks/account-menu";
import { AppSidebar } from "@/components/blocks/app-sidebar";
import { CommandPalette } from "@/components/blocks/command-palette";
import { NotificationMenu } from "@/components/blocks/notification-menu";
import { ROUTE_META, matchNavItem } from "@/components/blocks/nav-items";
import { ScopeSwitcher } from "@/components/blocks/scope-switcher";
import { ShortcutHelp, useShortcutHelpHotkey } from "@/components/blocks/shortcut-help";
import { ThemeToggle } from "@/components/theme-toggle";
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
import { ScopeProvider, isAdminAccount } from "@/lib/scope";

export function AppShell() {
  const me = useMe();
  const { pathname } = useLocation();
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const openShortcuts = useCallback(() => setShortcutsOpen(true), []);
  useShortcutHelpHotkey(openShortcuts);
  const account = me.data?.account;
  const isAdmin = isAdminAccount(account?.role);
  const navItem = matchNavItem(pathname);
  const meta = ROUTE_META[pathname] ?? (navItem ? ROUTE_META[navItem.url] : undefined);
  /* Webmail 是阅读型三栏：内容区不加页面 padding / 面包屑，自己铺满剩余视口高度。
     `/mail/settings` 是普通设置页，仍走标准内容区。 */
  const isWebmail = pathname === "/mail" || pathname === "/mail/";

  /* 壳层只在已登录时渲染（RequireAuth 已保证 me.data 存在）；保守兜底不落白屏。 */
  if (!account) {
    return null;
  }

  return (
    <ScopeProvider isAdmin={isAdmin}>
      {/* 跳到主要内容：必须是 DOM 里**第一个**可聚焦元素（首 Tab 直达 `<main>`）。 */}
      <a
        href="#main"
        className="sr-only focus:not-sr-only focus:fixed focus:top-3 focus:left-3 focus:z-50 focus:rounded-md focus:border focus:bg-background focus:px-3 focus:py-2 focus:text-sm focus:text-foreground focus:shadow-lg"
      >
        跳到主要内容
      </a>
      <SidebarProvider
        style={
          {
            "--sidebar-width": "calc(var(--spacing) * 72)",
            "--header-height": "calc(var(--spacing) * 14)",
          } as React.CSSProperties
        }
      >
        <AppSidebar account={account} isAdmin={isAdmin} />
        {/* 跳到主要内容的落点＝`<main>` 本体（tabIndex=-1 使其可被聚焦，读屏从内容区起读）。
            `min-w-0`：flex 子项默认 min-width:auto，会被宽内容（宽表/长串）撑破容器；
            归零后宽度约束生效，横向滚动收敛到表格自身的 overflow-x-auto 内。 */}
        <SidebarInset id="main" tabIndex={-1} className="min-w-0">
          <header className="glass-panel sticky top-0 z-10 flex h-(--header-height) shrink-0 items-center gap-2">
            <div className="flex w-full items-center gap-1 px-4 lg:gap-2 lg:px-6">
              <SidebarTrigger className="-ml-1" aria-label="展开或收起侧栏" />
              <Separator orientation="vertical" className="mx-2 h-4 data-vertical:self-auto" />
              <ScopeSwitcher />
              <div className="ml-auto flex items-center gap-1.5">
                <CommandPalette account={account} onShowShortcuts={openShortcuts} />
                <NotificationMenu />
                <ThemeToggle />
                <AccountMenu account={account} isAdmin={isAdmin} />
              </div>
            </div>
          </header>
          {isWebmail ? (
            <div className="flex h-[calc(100dvh-var(--header-height))] min-h-0 flex-col overflow-hidden">
              <Outlet />
            </div>
          ) : (
            <div
              data-glass="flat"
              className="flex min-w-0 flex-1 flex-col gap-4 p-4 pt-4 lg:p-6"
            >
              <Breadcrumb>
                <BreadcrumbList>
                  <BreadcrumbItem className="hidden md:block">
                    {meta?.group ?? "总览"}
                  </BreadcrumbItem>
                  <BreadcrumbSeparator className="hidden md:block" />
                  <BreadcrumbItem>
                    <BreadcrumbPage>{meta?.title ?? "总览"}</BreadcrumbPage>
                  </BreadcrumbItem>
                </BreadcrumbList>
              </Breadcrumb>
              <Outlet />
            </div>
          )}
        </SidebarInset>
      </SidebarProvider>
      <ShortcutHelp open={shortcutsOpen} onOpenChange={setShortcutsOpen} />
    </ScopeProvider>
  );
}
