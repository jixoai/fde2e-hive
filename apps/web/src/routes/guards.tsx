// FDE2E Hive web —— 路由守卫（会话态唯一信源＝GET /api/auth/me）
//
// RequireAuth：未登录 → /login（带 from）；mustChangePassword=true → 强制 /change-password
// （design §1.4 强改密门的客户端对偶；服务端 403 E_PASSWORD_CHANGE_REQUIRED 兜底）。
// RequireAdmin：非 admin → 403 空态（spec「非管理员拒绝」）。
// 守卫页统一品牌框架（P2 修复）：加载/失败/403/404 均带品牌头部（BrandMark 单源）；
// 但 RequireAdmin 就地嵌在 AppShell 内容区（variant="inline"）时不再输出品牌头——否则与
// AppShell 顶栏形成「双头」（G2 收尾修复）；独立页（登录前守卫等）保持带头的 "page" 形态。
// 加载骨架含页面框架（标题＋副标题＋主按钮＋卡片块），亮暗与两种视口结构一致。
import type * as React from "react";
import { Link, Navigate, useLocation } from "react-router";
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
import { useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";

/** 守卫页统一框架：品牌头部（与登录/注册/管理台侧栏同标识同尺寸）＋内容区。
 *  variant="inline" 用于**已带壳**（AppShell 内容区）的就地渲染——不再输出品牌头，
 *  避免「双头」；仅输出页内区块。独立页（登录前守卫等）保持默认 "page" 形态。 */
function GuardFrame({
  children,
  variant = "page",
}: {
  children: React.ReactNode;
  variant?: "page" | "inline";
}) {
  if (variant === "inline") {
    /* 就地态：占满内容区高度（AppShell #main 为 flex-col），使页内区块如独立页般居中。 */
    return <div className="flex flex-1 flex-col">{children}</div>;
  }
  return (
    <div className="flex min-h-svh flex-col">
      <header className="flex h-16 shrink-0 items-center border-b px-4 lg:px-6">
        <Link to="/" className="flex items-center gap-2 font-medium">
          <BrandMark />
          <span>FDE2E Hive</span>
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
  if (me.isPending || (me.isFetching && !me.data)) return <FullPageLoading />;
  if (me.isError) return <ErrorScreen message={me.error instanceof Error ? me.error.message : "网络异常"} />;
  if (!me.data) {
    // 保留 query（/cli/authorize?port&state&challenge… 等授权回跳参数登录后仍需在场）
    return <Navigate to="/login" replace state={{ from: `${location.pathname}${location.search}` }} />;
  }
  if (me.data.mustChangePassword && location.pathname !== "/change-password") {
    return <Navigate to="/change-password" replace />;
  }
  return <>{children}</>;
}

export function RequireAdmin({
  children,
  variant = "page",
}: {
  children: React.ReactNode;
  /** "inline"＝已带壳（AppShell 内容区）就地渲染，不输出品牌头（避免双头） */
  variant?: "page" | "inline";
}) {
  const me = useMe();
  if (!isAdminAccount(me.data?.account.role)) {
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
                <Button variant="outline" render={<Link to="/" />} nativeButton={false}>
                  返回总览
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
                <Button variant="outline" render={<Link to="/" />} nativeButton={false}>
                  回到首页
                </Button>
              </EmptyContent>
            </Empty>
          </div>
        </div>
      </GuardFrame>
  );
}
