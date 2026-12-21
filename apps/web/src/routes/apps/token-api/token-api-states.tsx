// FDE2E Hive web —— Token API 面板共用状态（错误 / 加载骨架）
import { ChevronDownIcon, ShieldAlertIcon, TriangleAlertIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { Alert, AlertAction, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import { Card, CardContent, CardFooter, CardHeader } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

export function isTokenApiForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

export function TokenApiPermissionDenied({ onRetry }: { onRetry?: () => void }) {
  return (
    <EmptyState
      icon={<ShieldAlertIcon />}
      title="权限不足"
      description={
        <>
          当前账号或 API 令牌没有 Token API 的读取/写入权限，请联系管理员确认{" "}
          <code className="font-mono whitespace-nowrap">tokenapi:read</code> /{" "}
          <code className="font-mono whitespace-nowrap">tokenapi:write</code>{" "}
          （查看授权码明文还需{" "}
          <code className="font-mono whitespace-nowrap">tokenapi:reveal</code>）授权后重试。
        </>
      }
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

export function TokenApiPanelError({
  title,
  error,
  onRetry,
}: {
  title: string;
  error: unknown;
  onRetry: () => void;
}) {
  const code = error instanceof ApiError ? error.code : null;

  return (
    <Alert variant="destructive">
      <TriangleAlertIcon aria-hidden="true" />
      <AlertTitle>{title}</AlertTitle>
      <AlertDescription>
        <p>{errorMessage(error)}</p>
        {code ? (
          <Collapsible className="mt-1.5">
            <CollapsibleTrigger className="inline-flex min-h-5 items-center gap-1 text-xs text-muted-foreground underline-offset-4 hover:underline max-md:min-h-11 pointer-coarse:min-h-11">
              技术详情
              <ChevronDownIcon className="size-3 text-muted-foreground transition-transform data-[panel-open]:rotate-180" />
            </CollapsibleTrigger>
            <CollapsibleContent className="mt-1 flex flex-col gap-1 text-xs text-muted-foreground">
              <span className="font-mono">错误码：{code}</span>
            </CollapsibleContent>
          </Collapsible>
        ) : null}
      </AlertDescription>
      <AlertAction>
        <Button
          variant="outline"
          size="sm"
          className="max-md:h-11 pointer-coarse:h-11"
          onClick={onRetry}
        >
          重试
        </Button>
      </AlertAction>
    </Alert>
  );
}

export function TokenApiCardsSkeleton({
  label,
  count = 2,
}: {
  label: string;
  count?: number;
}) {
  return (
    <div role="status" aria-label={label} className="flex flex-col gap-3">
      <div className="flex items-center justify-between gap-2">
        <Skeleton className="h-4 w-28" />
        <Skeleton className="h-7 w-16" />
      </div>
      <div className="grid gap-3 lg:grid-cols-2">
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
    </div>
  );
}
