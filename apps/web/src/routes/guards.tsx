// FDE2E Hive web —— 路由守卫（会话态唯一信源＝GET /api/auth/me）
//
// 双入口：
// - hive（内部管理端）：未登录 → 整页跳 accounts 登录（`?redirectTo=<当前 hive URL>`）；
//   mustChangePassword → /change-password；非 admin → 就地权限不足态（归位到 FDE2E 账号）。
// - accounts（统一登录中心与用户端）：未登录 → /login（带 from）；已登录访问 /login 等 → 归位。
import type * as React from "react";
import { Link, Navigate, useLocation, useNavigate } from "react-router";
import { ShieldAlertIcon } from "lucide-react";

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
  accountsOrigin,
  currentAbsoluteUrl,
  hiveLoginUrlFor,
  hiveOrigin,
} from "@/lib/entry";
import { useEntry } from "@/lib/entry-context";
import { replaceExternal } from "@/lib/external-nav";
import { useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";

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
          <BrandMark />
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

/** hive 域未登录兜底：整页替换到 accounts 登录（redirectTo=当前 hive URL）。 */
function HiveLoginRedirect() {
  const location = useLocation();
  const target = hiveLoginUrlFor(currentAbsoluteUrl(location));
  if (typeof window !== "undefined") {
    replaceExternal(target);
  }
  return (
    <GuardFrame>
      <div className="flex flex-1 flex-col items-center justify-center gap-2 p-6 text-sm text-muted-foreground">
        <span role="status">正在前往 FDE2E 登录</span>
      </div>
    </GuardFrame>
  );
}

/** 已登录访问 /login、/register → 按 mustChangePassword 归位 */
export function RedirectIfAuthenticated({ children }: { children: React.ReactNode }) {
  const me = useMe();
  if (me.isPending) return <FullPageLoading />;
  if (me.isError) return <ErrorScreen message={me.error instanceof Error ? me.error.message : "网络异常"} />;
  if (me.data) {
    return <Navigate to={me.data.mustChangePassword ? "/change-password" : "/"} replace />;
  }
  return <>{children}</>;
}

export function RequireAuth({ children }: { children: React.ReactNode }) {
  const me = useMe();
  const location = useLocation();
  const entry = useEntry();
  if (me.isPending || (me.isFetching && !me.data)) return <FullPageLoading />;
  if (me.isError) return <ErrorScreen message={me.error instanceof Error ? me.error.message : "网络异常"} />;
  if (!me.data) {
    if (entry === "hive") return <HiveLoginRedirect />;
    // 保留 query（/cli/authorize?port&state&challenge… 等授权回跳参数登录后仍需在场）
    return <Navigate to="/login" replace state={{ from: `${location.pathname}${location.search}` }} />;
  }
  if (me.data.mustChangePassword && location.pathname !== "/change-password") {
    return <Navigate to="/change-password" replace />;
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
              render={entry === "hive" ? <Link to={smsHref} /> : <a href={smsHref} />}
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
                    entry === "accounts" ? <Link to={home} /> : <a href={home} />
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
  return (
    <GuardFrame>
      <div className="flex flex-1 items-center justify-center p-6">
        <div className="w-full max-w-3xl">
          <Empty className="border">
            <EmptyHeader>
              <EmptyTitle>页面不存在</EmptyTitle>
              <EmptyDescription>你访问的路径不存在或已迁移。</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button
                variant="outline"
                onClick={() => navigate(entry === "accounts" ? "/account" : "/users", { replace: true })}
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
