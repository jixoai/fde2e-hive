// FDE2E Hive web —— Dive 面板共用状态（权限不足 / 错误 / 加载骨架）
import { ShieldAlertIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

export function isForbiddenError(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

export function DivePermissionDenied({ onRetry }: { onRetry?: () => void }) {
  return (
    <EmptyState
      icon={<ShieldAlertIcon />}
      title="权限不足"
      description="当前账号没有访问 Dive 远程配置的权限，请联系管理员确认能力分配后重试。"
      action={
        onRetry ? (
          <Button variant="outline" onClick={onRetry}>
            重试
          </Button>
        ) : undefined
      }
    />
  );
}

export function DivePanelError({
  title,
  error,
  onRetry,
}: {
  title: string;
  error: unknown;
  onRetry: () => void;
}) {
  return (
    <ErrorState
      title={title}
      message={errorMessage(error)}
      code={error instanceof ApiError ? error.code : null}
      onRetry={onRetry}
    />
  );
}

export function DiveCardsSkeleton({ label, count = 2 }: { label: string; count?: number }) {
  return (
    <div
      className="grid gap-3 lg:grid-cols-2"
      role="status"
      aria-label={label}
    >
      {Array.from({ length: count }).map((_, index) => (
        <Card key={index}>
          <CardHeader className="gap-2">
            <Skeleton className="h-5 w-40" />
            <Skeleton className="h-4 w-56" />
          </CardHeader>
          <CardContent className="flex flex-col gap-2">
            <Skeleton className="h-4 w-full" />
            <Skeleton className="h-4 w-3/4" />
            <Skeleton className="h-4 w-1/2" />
          </CardContent>
          <CardFooter className="gap-2">
            <Skeleton className="h-7 w-16" />
            <Skeleton className="h-7 w-20" />
          </CardFooter>
        </Card>
      ))}
    </div>
  );
}
