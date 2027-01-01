// FDE2E Hive web —— 全站壳层（按入口分流：hive 管理端 / accounts 用户端）
//
// 一套壳服务同一入口下所有登录后页面。顶栏是**唯一页面身份载体**（change feat-hive-topbar-page-header）：
// 分组面包屑 + `<h1>` 页面标题 + 可选动态事实 meta，与全局控件共用同一 sticky `<header data-slot="app-topbar">`；
// 内容区不再渲染面包屑行或页面标题行。页面身份由 `PageHeader` 注册（`page-chrome.tsx`），
// 未注册时回落到 `ROUTE_META` 默认标题。
// 窄屏（<1024）同一 `<header>` 两行：工具行 + 身份行（单 h1 DOM，CSS 网格摆放）；
// `--header-height` 由 `glass.css` 统一定义（≥1024: 56px；<1024: 108px，含 meta 折行）。
import type * as React from "react";
import { useCallback, useEffect, useState } from "react";
import { Outlet, useLocation } from "react-router";

import { AccountMenu } from "@/components/blocks/account-menu";
import { AppSidebar } from "@/components/blocks/app-sidebar";
import { CommandPalette } from "@/components/blocks/command-palette";
import { NotificationMenu } from "@/components/blocks/notification-menu";
import { routeMetaFor } from "@/components/blocks/nav-items";
import { PageChromeProvider, usePageIdentity } from "@/components/blocks/page-chrome";
import { ScopeSwitcher } from "@/components/blocks/scope-switcher";
import { ShortcutHelp, useShortcutHelpHotkey } from "@/components/blocks/shortcut-help";
import { ThemeToggle } from "@/components/theme-toggle";
import {
  Breadcrumb,
  BreadcrumbItem,
  BreadcrumbList,
  BreadcrumbSeparator,
} from "@/components/ui/breadcrumb";
import { Badge } from "@/components/ui/badge";
import { Separator } from "@/components/ui/separator";
import { SidebarInset, SidebarProvider, SidebarTrigger } from "@/components/ui/sidebar";
import { useMe } from "@/lib/hooks";
import { useEntry } from "@/lib/entry-context";
import { cn } from "@/lib/utils";
import { ScopeProvider, isAdminAccount } from "@/lib/scope";

export function AppShell() {
  return (
    <PageChromeProvider>
      <AppShellInner />
    </PageChromeProvider>
  );
}

function AppShellInner() {
  const me = useMe();
  const { pathname, hash } = useLocation();
  const entry = useEntry();
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const openShortcuts = useCallback(() => setShortcutsOpen(true), []);
  useShortcutHelpHotkey(openShortcuts);
  const account = me.data?.account;
  const isAdmin = isAdminAccount(account?.role);
  const meta = routeMetaFor(pathname, entry);
  const registered = usePageIdentity();
  const hasAccount = Boolean(account);
  /* Webmail 是阅读型三栏：内容区不加页面 padding / 身份行，自己铺满剩余视口高度。 */
  const isWebmail = pathname === "/mail" || pathname === "/mail/";
  const tokenLogin = me.data?.tokenLogin === true;
  const title = registered?.title ?? meta?.title ?? (entry === "accounts" ? "首页" : "员工列表");
  const pageMeta = registered?.meta ?? null;
  const titleText =
    registered?.titleText ??
    (typeof title === "string" ? title : meta?.title);
  const metaText = registered?.metaText ?? undefined;
  /* 分组只是上下文标签（分组不是页面，不做假链接）；与标题同名（accounts 扁平入口、
     权限模板等）或为空时抑制，避免「订单 › 订单」式重复。自定义注册标题（组织名/单号/
     技能名）不等同于分组，保留分组上下文。 */
  const groupKey = registered
    ? (registered.titleText ?? (typeof registered.title === "string" ? registered.title : undefined))
    : meta?.title;
  const group = entry === "hive" && meta?.group && meta.group !== groupKey ? meta.group : "";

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
          } as React.CSSProperties
        }
      >
        {/* 角色语义的 isAdmin 传到底：AppSidebar 内部 visibleNavGroups 仍按 entry==="hive" 自门控，
            NavUser 侧栏页脚菜单在 accounts 域据此显示「Hive 管理端」入口。 */}
        <AppSidebar account={account} isAdmin={isAdmin} tokenLogin={tokenLogin} />
        {/* 跳到主要内容的落点＝`<main>` 本体（tabIndex=-1 使其可被聚焦，读屏从内容区起读）；
            `aria-labelledby` 让 `<main>` 以顶栏页面标题命名。 */}
        <SidebarInset id="main" tabIndex={-1} aria-labelledby="page-title" className="min-w-0">
          <header data-slot="app-topbar" className="glass-panel sticky top-0 z-10 flex h-(--header-height) shrink-0 items-center">
            <div className="grid h-full w-full grid-cols-[auto_minmax(0,1fr)] grid-rows-[auto_auto] items-center gap-x-1 gap-y-1 px-4 py-1.5 lg:grid-cols-[auto_minmax(0,1fr)_auto] lg:grid-rows-1 lg:gap-x-2 lg:gap-y-0 lg:px-6 lg:py-0">
              <SidebarTrigger
                className="col-start-1 row-start-1 -ml-1 max-md:size-11 pointer-coarse:size-11"
                aria-label="展开或收起侧栏"
              />
              <div className="col-start-2 row-start-1 flex min-w-0 items-center gap-1.5 lg:col-start-3 lg:row-start-1">
                {entry === "hive" ? <ScopeSwitcher /> : null}
                <div className="ml-auto flex items-center gap-1.5">
                  <CommandPalette account={account} onShowShortcuts={openShortcuts} />
                  <NotificationMenu />
                  <ThemeToggle />
                  <AccountMenu account={account} isAdmin={isAdmin} tokenLogin={tokenLogin} />
                </div>
              </div>
              {/* 页面身份行：分组（muted 静态文本，不假链接）› h1 标题 › 动态事实 meta › 令牌徽章。
                  窄屏落第二行（col-start-1 col-span-2），桌面回到工具行中间（col-start-2）。 */}
              <div className="col-span-2 col-start-1 row-start-2 flex min-w-0 items-center lg:col-span-1 lg:col-start-2 lg:row-start-1">
                <Separator orientation="vertical" className="mx-2 hidden h-4 data-vertical:self-auto lg:block" />
                <Breadcrumb className="min-w-0 flex-1">
                  {/* 窄屏（<sm）：标题一行 + meta 另起一行（不隐藏、不挤掉标题）；≥sm 单行。 */}
                  <BreadcrumbList className="min-w-0 flex-col items-start gap-0.5 text-sm sm:flex-row sm:flex-nowrap sm:items-center sm:gap-1.5">
                    {group ? (
                      <>
                        <BreadcrumbItem className="hidden shrink-0 text-muted-foreground md:inline-flex">
                          {group}
                        </BreadcrumbItem>
                        <BreadcrumbSeparator className="hidden md:inline-flex" />
                      </>
                    ) : null}
                    <BreadcrumbItem className={cn("min-w-0", pageMeta ? "max-w-full sm:flex-1" : "flex-1")}>
                      <h1
                        id="page-title"
                        aria-current="page"
                        title={titleText}
                        className="min-w-0 max-w-full truncate text-base font-semibold tracking-tight text-foreground"
                      >
                        {title}
                      </h1>
                    </BreadcrumbItem>
                    {pageMeta ? (
                      /* meta 在所有宽度都保留（不隐藏）：截断显示 + 纯文本 `title` 提示；
                         视觉截断用 aria-hidden 可见段，读屏只读 sr-only 完整文本一次。
                         窄屏独占一行（w-full），sm+ 与标题同行（flex-1 吃剩余宽度）。 */
                      <BreadcrumbItem className="flex w-full min-w-0 items-center text-xs text-muted-foreground sm:w-auto sm:flex-1">
                        <span
                          data-slot="page-meta"
                          aria-hidden={metaText ? true : undefined}
                          title={metaText}
                          className="min-w-0 truncate"
                        >
                          {pageMeta}
                        </span>
                        {metaText ? <span className="sr-only">{metaText}</span> : null}
                      </BreadcrumbItem>
                    ) : null}
                    {tokenLogin ? (
                      <BreadcrumbItem className="shrink-0">
                        <Badge variant="outline" data-testid="token-login-badge" title="当前请求以 URL 令牌身份访问（令牌登录）">
                          令牌登录
                        </Badge>
                      </BreadcrumbItem>
                    ) : null}
                  </BreadcrumbList>
                </Breadcrumb>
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
