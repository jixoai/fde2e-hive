// FDE2E Hive web —— 路由守卫（会话态唯一信源＝GET /api/auth/me）
//
// 双入口：
// - hive（内部管理端）：未登录 → 本地 /login（redirectTo=当前 hive URL，登录页再引导到
//   accounts）；mustChangePassword → /change-password；非 admin → 就地权限不足态（归位到 FDE2E 账号）。
//   会话受众必须为 hive；残留的跨入口（accounts 受众）会话视为未登录（跳 /login 重新换取）。
// - accounts（统一登录中心与用户端）：未登录 → /login（保留 redirectTo / from）；已登录带
//   redirectTo → /authorize 授权确认页（刚性确认：只有用户点「允许」才签发 sso_code）；
//   否则访问 /login 等 → 归位。会话受众必须为 accounts，不匹配同样视为未登录。
import type * as React from "react";
import { withUrlTokenQuery } from "@/lib/url-token";
import { Link, Navigate, useLocation, useNavigate } from "react-router";
import { ShieldAlertIcon } from "lucide-react";

import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { BrandMark } from "@/components/blocks/brand-mark";
import { Button } from "@/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import {
  absoluteHiveRedirect,
  accountsOrigin,
  currentAbsoluteUrl,
  hiveOrigin,
  resolveRedirectTo,
} from "@/lib/entry";
import { useEntry } from "@/lib/entry-context";
import { useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";
import { isMismatchedSession } from "@/lib/session-audience";

/** 守卫页统一框架：品牌头部（hive＝Hive 管理端；accounts＝FDE2E）＋内容区。
 *  variant="inline" 用于**已带壳**（AppShell 内容区）的就地渲染——不再输出品牌头。 */
function GuardFrame({
  children,
  variant = "page",
}: {
  children: React.ReactNode;
  variant?: "page" | "inline";
}) {
  const entry = useEntry();
  if (variant === "inline") {
    return <div className="flex flex-1 flex-col">{children}</div>;
  }
  return (
    <div className="flex min-h-svh flex-col">
      <header className="flex h-16 shrink-0 items-center border-b px-4 lg:px-6">
        <Link to="/" className="flex items-center gap-2 font-medium">
          {entry === "accounts" ? <AccountBrandMark /> : <BrandMark />}
          <span>{entry === "accounts" ? "FDE2E" : "Hive 管理端"}</span>
        </Link>
      </header>
      {children}
    </div>
  );
}

/** 页面框架骨架（统一形态）：标题＋副标题＋主按钮位＋卡片块 */
function PageFrameSkeleton() {
  return (
    <div className="flex flex-col gap-4" role="status" aria-label="加载中">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div className="flex flex-col gap-2">
          <Skeleton className="h-7 w-32" />
          <Skeleton className="h-4 w-64" />
        </div>
        <Skeleton className="h-8 w-24" />
      </div>
      <Skeleton className="h-44 w-full rounded-xl" />
      <Skeleton className="h-32 w-full rounded-xl" />
    </div>
  );
}

/**
 * 全页加载骨架（会话/守卫门）。chrome=false 供已带壳页面（如管理台内容区）内联使用。
 */
export function FullPageLoading({ chrome = true }: { chrome?: boolean }) {
  if (!chrome) {
    return (
      <div className="mx-auto flex w-full max-w-3xl flex-1 flex-col p-4 pt-4 lg:p-6">
        <PageFrameSkeleton />
      </div>
    );
  }
  return (
    <GuardFrame>
      <div className="mx-auto flex w-full max-w-3xl flex-1 flex-col p-4 pt-4 lg:p-6">
        <PageFrameSkeleton />
      </div>
    </GuardFrame>
  );
}

function ErrorScreen({ message }: { message: string }) {
  return (
    <GuardFrame>
      <div className="flex flex-1 items-center justify-center p-6">
        <div className="w-full max-w-3xl">
          <Empty className="border">
            <EmptyHeader>
              <EmptyTitle>加载失败</EmptyTitle>
              <EmptyDescription>{message}</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button
                variant="outline"
                onClick={() => {
                  window.location.reload();
                }}
              >
                重试
              </Button>
            </EmptyContent>
          </Empty>
        </div>
      </div>
    </GuardFrame>
  );
}

/** 授权确认页目标（保留绝对 hive redirectTo）。 */
function authorizeHref(target: string): string {
  return `/authorize?redirectTo=${encodeURIComponent(absoluteHiveRedirect(target))}`;
}

/** 强改密门目标：带合法 hive redirectTo 时保留到改密页查询，改密成功后经授权确认页回跳 hive。 */
function changePasswordHref(location: { search: string }): string {
  const redirectTo = resolveRedirectTo(location.search);
  return redirectTo !== null
    ? `/change-password?redirectTo=${encodeURIComponent(absoluteHiveRedirect(redirectTo))}`
    : "/change-password";
}

/** 已登录访问 /login、/register → 带合法 redirectTo 时去 /authorize 授权确认（不自动签发）；
 *  否则按 mustChangePassword 归位（强改密保留 redirectTo） */
export function RedirectIfAuthenticated({ children }: { children: React.ReactNode }) {
  const me = useMe();
  const location = useLocation();
  const entry = useEntry();
  if (me.isPending) return <FullPageLoading />;
  if (me.isError) return <ErrorScreen message={me.error instanceof Error ? me.error.message : "网络异常"} />;
  if (me.data && !isMismatchedSession(me.data, entry)) {
    if (me.data.mustChangePassword && me.data.tokenLogin !== true) {
      return <Navigate to={changePasswordHref(location)} replace />;
    }
    /* 已登录的「添加账号」入口（账户菜单 → /login state.addAccount）：允许查看登录表单挂载新账户。 */
    if ((location.state as { addAccount?: boolean } | null)?.addAccount === true) {
      return <>{children}</>;
    }
    if (me.data.tokenLogin !== true) {
      const redirectTo = resolveRedirectTo(location.search);
      if (redirectTo !== null) return <Navigate to={authorizeHref(redirectTo)} replace />;
    }
    return <Navigate to="/" replace />;
  }
  return <>{children}</>;
}

export function RequireAuth({ children }: { children: React.ReactNode }) {
  const me = useMe();
  const location = useLocation();
  const entry = useEntry();
  const tokenLogin = me.data?.tokenLogin === true;
  if (me.isPending || (me.isFetching && !me.data)) return <FullPageLoading />;
  if (me.isError) return <ErrorScreen message={me.error instanceof Error ? me.error.message : "网络异常"} />;
  // 双入口会话受众判定：cookie 属于另一入口（如 hive 域上残留的 accounts 受众
  // 会话）一律视为未登录，跳登录页重新换取本入口受众会话。不匹配时不得走
  // mustChangePassword/redirectTo 分支，避免把跨入口会话当作已登录。
  if (!me.data || isMismatchedSession(me.data, entry)) {
    if (entry === "hive") {
      const target = currentAbsoluteUrl(location);
      return <Navigate to={`/login?redirectTo=${encodeURIComponent(target)}`} replace />;
    }
    // 保留 redirectTo（accounts 域已登录后经授权确认页回跳 hive）优先；
    // 其次保留 query（/cli/authorize?port&state&challenge… 等授权回跳参数登录后仍需在场）。
    const redirectTo = resolveRedirectTo(location.search);
    if (redirectTo !== null) {
      return <Navigate to={`/login?redirectTo=${encodeURIComponent(redirectTo)}`} replace />;
    }
    return <Navigate to="/login" replace state={{ from: `${location.pathname}${location.search}` }} />;
  }
  // URL 令牌身份豁免首登强改密门（令牌不是密码；服务端已置 false，此处防御式兜底）。
  if (me.data.mustChangePassword && !tokenLogin && location.pathname !== "/change-password") {
    return <Navigate to={changePasswordHref(location)} replace />;
  }
  // 令牌登录不走 /authorize 授权确认（令牌持有即授权）。
  if (
    entry === "accounts" &&
    !tokenLogin &&
    location.pathname !== "/change-password" &&
    location.pathname !== "/authorize" &&
    location.pathname !== "/switch-account"
  ) {
    const redirectTo = resolveRedirectTo(location.search);
    if (redirectTo !== null) return <Navigate to={authorizeHref(redirectTo)} replace />;
  }
  return <>{children}</>;
}

/** `/aliyun-ram` 专用权限态：设计文案「仅管理员可查看 RAM 账户」+ 前往短信服务。 */
export function RamAdminDenied() {
  const entry = useEntry();
  const smsHref = entry === "hive" ? "/sms" : `${hiveOrigin()}/sms`;
  return (
    <div className="flex flex-1 items-center justify-center p-6">
      <div className="w-full max-w-3xl">
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ShieldAlertIcon />
            </EmptyMedia>
            <EmptyTitle>仅管理员可查看 RAM 账户</EmptyTitle>
            <EmptyDescription>
              此页面需要管理员权限；请联系管理员配置，或前往仍可访问的短信服务。
            </EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button
              variant="outline"
              render={entry === "hive" ? <Link to={smsHref} /> : <a href={withUrlTokenQuery(smsHref)} />}
              nativeButton={false}
            >
              前往短信服务
            </Button>
          </EmptyContent>
        </Empty>
      </div>
    </div>
  );
}

export function RequireAdmin({
  children,
  variant = "page",
  denied,
}: {
  children: React.ReactNode;
  /** "inline"＝已带壳（AppShell 内容区）就地渲染，不输出品牌头（避免双头） */
  variant?: "page" | "inline";
  /** 可选自定义权限不足内容（已含框架内布局）；缺省走通用文案「需要管理员权限」 */
  denied?: React.ReactNode;
}) {
  const me = useMe();
  const entry = useEntry();
  if (!isAdminAccount(me.data?.account.role)) {
    if (denied !== undefined) {
      return <GuardFrame variant={variant}>{denied}</GuardFrame>;
    }
    const home = entry === "accounts" ? "/account" : `${accountsOrigin()}/account`;
    return (
      <GuardFrame variant={variant}>
        <div className="flex flex-1 items-center justify-center p-6">
          <div className="w-full max-w-3xl">
            <Empty className="border">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ShieldAlertIcon />
                </EmptyMedia>
                <EmptyTitle>需要管理员权限</EmptyTitle>
                <EmptyDescription>当前账号没有访问该页面的权限。</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button
                  variant="outline"
                  render={
                    entry === "accounts" ? <Link to={home} /> : <a href={withUrlTokenQuery(home)} />
                  }
                  nativeButton={false}
                >
                  回到我的 FDE2E 账号
                </Button>
              </EmptyContent>
            </Empty>
          </div>
        </div>
      </GuardFrame>
    );
  }
  return <>{children}</>;
}

export function NotFoundPage() {
  const navigate = useNavigate();
  const entry = useEntry();
  const me = useMe();
  /* hive 首页 `/` 由 HiveIndexRedirect 按能力落地（admin → /users，非 admin → 首个自助条目）；
     非 admin 落到 `/users` 会撞 RequireAdmin 权限不足，故一律回 `/`。 */
  const home = entry === "accounts" ? "/" : isAdminAccount(me.data?.account.role) ? "/users" : "/";
  return (
    <GuardFrame>
      <div className="flex flex-1 items-center justify-center p-6">
        <div className="w-full max-w-3xl">
          <Empty className="border">
            <EmptyHeader>
              <EmptyTitle>页面不存在</EmptyTitle>
              <EmptyDescription>
                {entry === "accounts"
                  ? "你访问的路径不存在或已迁移；原控制台页面已统一移到 Hive 管理端。"
                  : "你访问的路径不存在或已迁移。"}
              </EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button
                variant="outline"
                onClick={() => navigate(home, { replace: true })}
              >
                回到首页
              </Button>
            </EmptyContent>
          </Empty>
        </div>
      </div>
    </GuardFrame>
  );
}
