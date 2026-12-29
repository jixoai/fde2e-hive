// FDE2E Hive web —— 管理端「应用目录」/apps（hive-account-domains app-catalog）
//
// 应用目录按产品应用 / 集成服务 / 业务模块分类呈现（GET /api/admin/apps）；后端就绪前保持
// 可重试错误态，不伪造应用数据。发布状态枚举映射为中文（内部可用/尝鲜名单/公开/停止服务）。
import { useQuery } from "@tanstack/react-query";
import { LayoutGridIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type AppState } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

const STATE_LABEL: Record<AppState, string> = {
  internal_only: "内部可用",
  beta: "尝鲜名单",
  public_on: "公开",
  public_off: "停止服务",
};

export function AdminAppsPage() {
  const query = useQuery({
    queryKey: ["admin", "apps"],
    queryFn: () => api.adminApps(),
    retry: false,
  });
  const items = query.data?.items ?? [];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="应用目录" />
      {query.isPending ? (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3" aria-busy="true">
          <Skeleton className="h-32 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
        </div>
      ) : query.isError ? (
        <ErrorState
          title="应用目录暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState icon={<LayoutGridIcon />} title="还没有应用" description="应用登记后会出现在这里。" />
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {items.map((app) => (
            <Card key={app.key} size="sm" data-glass="flat">
              <CardContent className="flex flex-col gap-2">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-sm font-medium">{app.name}</span>
                  <span className="text-xs text-muted-foreground">{STATE_LABEL[app.state]}</span>
                </div>
                {app.category ? (
                  <span className="text-xs text-muted-foreground">{app.category}</span>
                ) : null}
                {app.description ? (
                  <p className="text-sm text-muted-foreground">{app.description}</p>
                ) : null}
              </CardContent>
            </Card>
          ))}
        </div>
      )}
    </div>
  );
}
