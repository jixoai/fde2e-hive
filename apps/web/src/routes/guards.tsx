// FDE2E Hive web —— 路由守卫（会话态唯一信源＝GET /api/auth/me）
//
// RequireAuth：未登录 → /login（带 from）；mustChangePassword=true → 强制 /change-password
// （design §1.4 强改密门的客户端对偶；服务端 403 E_PASSWORD_CHANGE_REQUIRED 兜底）。
// RequireAdmin：非 admin → 403 空态（spec「非管理员拒绝」）。
import type * as React from "react";
import { Link, Navigate, useLocation } from "react-router";
import { ShieldAlertIcon } from "lucide-react";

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

export function FullPageLoading() {
  return (
    <main className="flex min-h-svh items-center justify-center p-6">
      <div className="flex w-full max-w-sm flex-col gap-3" role="status" aria-label="加载中">
        <Skeleton className="h-6 w-32" />
        <Skeleton className="h-4 w-full" />
        <Skeleton className="h-4 w-2/3" />
      </div>
    </main>
  );
}

function ErrorScreen({ message }: { message: string }) {
  return (
    <main className="flex min-h-svh items-center justify-center p-6">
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
    </main>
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
  if (me.isPending) return <FullPageLoading />;
  if (me.isError) return <ErrorScreen message={me.error instanceof Error ? me.error.message : "网络异常"} />;
  if (!me.data) {
    return <Navigate to="/login" replace state={{ from: location.pathname }} />;
  }
  if (me.data.mustChangePassword && location.pathname !== "/change-password") {
    return <Navigate to="/change-password" replace />;
  }
  return <>{children}</>;
}

export function RequireAdmin({ children }: { children: React.ReactNode }) {
  const me = useMe();
  const roles = String(me.data?.account.role ?? "")
    .split(",")
    .map((role) => role.trim());
  if (!roles.includes("admin")) {
    return (
      <main className="flex min-h-svh items-center justify-center p-6">
        <Empty className="border">
          <EmptyHeader>
            <EmptyMedia variant="icon">
              <ShieldAlertIcon />
            </EmptyMedia>
            <EmptyTitle>需要管理员权限</EmptyTitle>
            <EmptyDescription>当前账号没有访问管理台的权限。</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button variant="outline" render={<Link to="/" />}>
              返回账户中心
            </Button>
          </EmptyContent>
        </Empty>
      </main>
    );
  }
  return <>{children}</>;
}

export function NotFoundPage() {
  return (
    <main className="flex min-h-svh items-center justify-center p-6">
      <Empty className="border">
        <EmptyHeader>
          <EmptyTitle>页面不存在</EmptyTitle>
          <EmptyDescription>你访问的路径不存在或已迁移。</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button variant="outline" render={<Link to="/" />}>
            回到首页
          </Button>
        </EmptyContent>
      </Empty>
    </main>
  );
}
