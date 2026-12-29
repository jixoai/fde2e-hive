// FDE2E Hive web —— 管理端「权限模板」/permission-templates（hive-account-domains）
//
// 持久化权限模板列表（GET /api/admin/permission-templates）；后端未就绪保持错误/空态，
// 不伪造模板数据。scope 枚举映射为 内部 / 外部 / 通用。
import { useQuery } from "@tanstack/react-query";
import { BadgeCheckIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { PageHeader } from "@/components/blocks/page-header";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type PermissionTemplate } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

const SCOPE_LABEL: Record<PermissionTemplate["scope"], string> = {
  internal: "内部",
  external: "外部",
  both: "通用",
};

export function AdminPermissionTemplatesPage() {
  const query = useQuery({
    queryKey: ["admin", "permission-templates"],
    queryFn: () => api.adminPermissionTemplates(),
    retry: false,
  });
  const items = query.data?.items ?? [];

  return (
    <ListPageLayout
      header={<PageHeader title="权限模板" />}
      isEmpty={items.length === 0}
    >
      {query.isPending ? (
        <div className="flex flex-col gap-2" aria-busy="true">
          <Skeleton className="h-16 w-full rounded-xl" />
          <Skeleton className="h-16 w-full rounded-xl" />
        </div>
      ) : query.isError ? (
        <ErrorState
          title="权限模板暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<BadgeCheckIcon />}
          title="还没有权限模板"
          description="种子模板或新建模板会出现在这里。"
        />
      ) : (
        <ItemGroup>
          {items.map((template) => (
            <Item key={template.id} variant="outline" size="sm" role="listitem">
              <ItemContent className="min-w-0">
                <ItemTitle>{template.name}</ItemTitle>
                <ItemDescription className="flex flex-wrap gap-x-3">
                  <span>{SCOPE_LABEL[template.scope]}</span>
                  <span>{template.slugs.length} 项能力</span>
                </ItemDescription>
              </ItemContent>
            </Item>
          ))}
        </ItemGroup>
      )}
    </ListPageLayout>
  );
}
