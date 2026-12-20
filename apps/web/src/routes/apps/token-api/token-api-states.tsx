// FDE2E Hive web —— Token API 面板共用状态（错误 / 加载骨架）
import { ErrorState } from "@/components/blocks/error-state";
import { Card, CardContent, CardFooter, CardHeader } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

export function TokenApiPanelError({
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

export function TokenApiCardsSkeleton({
  label,
  count = 2,
}: {
  label: string;
  count?: number;
}) {
  return (
    <div className="grid gap-3 lg:grid-cols-2" role="status" aria-label={label}>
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
