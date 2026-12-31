// FDE2E Hive web —— 全站壳层（按入口分流：hive 管理端 / accounts 用户端）
//
// 一套壳服务同一入口下所有登录后页面。hive：侧栏分组导航 + 顶栏（抽屉/作用域/⌘K/通知/主题/账户）；
// accounts：侧栏扁平一级导航，顶栏无作用域切换器，品牌为 FDE2E。
import type * as React from "react";
import { useCallback, useEffect, useState } from "react";
import { Outlet, useLocation } from "react-router";

import { AccountMenu } from "@/components/blocks/account-menu";
import { AppSidebar } from "@/components/blocks/app-sidebar";
import { CommandPalette } from "@/components/blocks/command-palette";
import { NotificationMenu } from "@/components/blocks/notification-menu";
import { routeMetaFor } from "@/components/blocks/nav-items";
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
import { Badge } from "@/components/ui/badge";
import { Separator } from "@/components/ui/separator";
import { SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";
import { useMe } from "@/lib/hooks";
import { useEntry } from "@/lib/entry-context";
import { ScopeProvider, isAdminAccount } from "@/lib/scope";

export function AppShell() {
  const me = useMe();
  const { pathname, hash } = useLocation();
  const entry = useEntry();
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const openShortcuts = useCallback(() => setShortcutsOpen(true), []);
  useShortcutHelpHotkey(openShortcuts);
  const account = me.data?.account;
  const isAdmin = isAdminAccount(account?.role);
  const meta = routeMetaFor(pathname, entry);
  const hasAccount = Boolean(account);
  /* Webmail 是阅读型三栏：内容区不加页面 padding / 面包屑，自己铺满剩余视口高度。 */
  const isWebmail = pathname === "/mail" || pathname === "/mail/";

  /* 锚点滚动：React Router 的数据路由不做 hash 滚动；首页「修改密码/通行密钥」形如
     `/account/security#password`，在挂载（直接加载）与 hash/pathname 变化时滚到目标。
     子路由内容在父级 effect 之前已提交，`getElementById` 可见到目标。
     异步数据（通行密钥列表）稍后会把文档撑高：观察 body 尺寸变化，在目标仍存在时继续滚动，
     直到布局稳定约 300ms 后断开观察器（避免后续无关 resize 把用户拽回锚点）。 */
  useEffect(() => {
    if (!hasAccount || !hash || hash.length <= 1) return;
    const raw = hash.slice(1);
    let id = raw;
    try {
      id = decodeURIComponent(raw);
    } catch {
      /* 非法百分号编码：保留原值 */
    }
    if (!id) return;

    let cancelled = false;
    let settleTimer: number | undefined;
    let observer: ResizeObserver | undefined;
    let lastHeight = document.body.getBoundingClientRect().height;
    const scroll = () => {
      if (cancelled) return;
      document.getElementById(id)?.scrollIntoView?.({ block: "start" });
    };
    const onLayoutChange = (entries?: ResizeObserverEntry[]) => {
      if (cancelled || observer === undefined) return;
      const entry = entries?.[0];
      if (entry) {
        /* 浏览器 observe() 会立即回报一次当前尺寸：与基线同高（或亚像素抖动）不算布局变化，
           否则初始回调会在 300ms 后过早断开观察器，错过稍后到达的异步数据撑高。 */
        const height = entry.contentRect?.height ?? entry.target.getBoundingClientRect().height;
        if (Math.abs(height - lastHeight) < 1) return;
        lastHeight = height;
      }
      scroll();
      if (settleTimer !== undefined) window.clearTimeout(settleTimer);
      settleTimer = window.setTimeout(() => {
        settleTimer = undefined;
        observer?.disconnect();
        observer = undefined;
      }, 300);
    };

    scroll();
    if (typeof ResizeObserver !== "undefined") {
      observer = new ResizeObserver(onLayoutChange);
      observer.observe(document.body);
    }

    return () => {
      cancelled = true;
      if (settleTimer !== undefined) window.clearTimeout(settleTimer);
      observer?.disconnect();
      observer = undefined;
    };
  }, [pathname, hash, hasAccount]);

  /* 壳层只在已登录时渲染（RequireAuth 已保证 me.data 存在）；保守兜底不落白屏。 */
  if (!account) {
    return null;
  }

  return (
    <ScopeProvider isAdmin={entry === "hive" && isAdmin}>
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
        {/* 角色语义的 isAdmin 传到底：AppSidebar 内部 visibleNavGroups 仍按 entry==="hive" 自门控，
            NavUser 侧栏页脚菜单在 accounts 域据此显示「Hive 管理端」入口。 */}
        <AppSidebar account={account} isAdmin={isAdmin} tokenLogin={me.data?.tokenLogin === true} />
        {/* 跳到主要内容的落点＝`<main>` 本体（tabIndex=-1 使其可被聚焦，读屏从内容区起读）。 */}
        <SidebarInset id="main" tabIndex={-1} className="min-w-0">
          <header className="glass-panel sticky top-0 z-10 flex h-(--header-height) shrink-0 items-center gap-2">
            <div className="flex w-full items-center gap-1 px-4 lg:gap-2 lg:px-6">
              <SidebarTrigger className="-ml-1 max-md:size-11 pointer-coarse:size-11" aria-label="展开或收起侧栏" />
              <Separator orientation="vertical" className="mx-2 h-4 data-vertical:self-auto" />
              {entry === "hive" ? <ScopeSwitcher /> : null}
              {me.data?.tokenLogin ? (
                <Badge variant="outline" data-testid="token-login-badge" title="当前会话由 API 令牌快速登录建立">
                  令牌登录
                </Badge>
              ) : null}
              <div className="ml-auto flex items-center gap-1.5">
                <CommandPalette account={account} onShowShortcuts={openShortcuts} />
                <NotificationMenu />
                <ThemeToggle />
                <AccountMenu account={account} isAdmin={isAdmin} tokenLogin={me.data?.tokenLogin === true} />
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
              <div className="mx-auto flex w-full min-w-0 max-w-page-wide flex-1 flex-col gap-4">
                <Breadcrumb>
                  <BreadcrumbList>
                    {entry === "hive" && meta?.group ? (
                      <>
                        <BreadcrumbItem className="hidden md:block">{meta.group}</BreadcrumbItem>
                        <BreadcrumbSeparator className="hidden md:block" />
                      </>
                    ) : null}
                    <BreadcrumbItem>
                      <BreadcrumbPage>{meta?.title ?? (entry === "accounts" ? "首页" : "员工列表")}</BreadcrumbPage>
                    </BreadcrumbItem>
                  </BreadcrumbList>
                </Breadcrumb>
                <Outlet />
              </div>
            </div>
          )}
        </SidebarInset>
      </SidebarProvider>
      <ShortcutHelp open={shortcutsOpen} onOpenChange={setShortcutsOpen} />
    </ScopeProvider>
  );
}
