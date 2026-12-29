// FDE2E Hive web —— 管理端「企业管理」/orgs（hive-account-domains org-management）
//
// 组织列表（GET /api/admin/orgs）；status 含 active/suspended/dissolved，中文映射。
// 后端切片未就绪时保持可重试错误/空态，不伪造组织数据。
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { Building2Icon, RefreshCcwIcon, SearchIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { PageHeader } from "@/components/blocks/page-header";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button } from "@/components/ui/button";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type OrgStatus } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

const STATUS_LABEL: Record<OrgStatus, string> = {
  active: "生效中",
  suspended: "已停用",
  dissolved: "已解散",
};

export function AdminOrgsPage() {
  const [search, setSearch] = useState("");
  const query = useQuery({
    queryKey: ["admin", "orgs", search],
    queryFn: () => api.adminOrgs({ page: 1, pageSize: 20, search: search.trim() || undefined }),
    retry: false,
  });
  const items = query.data?.items ?? [];

  return (
    <ListPageLayout
      header={<PageHeader title="组织列表" />}
      toolbar={
        <Toolbar>
          <InputGroup className="max-w-xs">
            <InputGroupAddon>
              <SearchIcon />
            </InputGroupAddon>
            <InputGroupInput
              placeholder="搜索组织名称"
              aria-label="搜索组织"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </InputGroup>
          <Button
            variant="outline"
            className="ml-auto"
            onClick={() => void query.refetch()}
            disabled={query.isFetching}
          >
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
        </Toolbar>
      }
      isEmpty={items.length === 0}
    >
      {query.isPending ? (
        <div className="flex flex-col gap-2" aria-busy="true">
          <Skeleton className="h-16 w-full rounded-xl" />
          <Skeleton className="h-16 w-full rounded-xl" />
        </div>
      ) : query.isError ? (
        <ErrorState
          title="组织列表暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<Building2Icon />}
          title="还没有组织"
          description="客户创建组织后会出现在这里。"
        />
      ) : (
        <ItemGroup>
          {items.map((org) => (
            <Item key={org.id} variant="outline" size="sm" role="listitem">
              <ItemContent className="min-w-0">
                <ItemTitle>{org.name}</ItemTitle>
                <ItemDescription className="flex flex-wrap gap-x-3">
                  <span>{STATUS_LABEL[org.status]}</span>
                  {org.seatLimit !== null ? (
                    <span>
                      席位 {org.seatsUsed}/{org.seatLimit}
                    </span>
                  ) : null}
                </ItemDescription>
              </ItemContent>
            </Item>
          ))}
        </ItemGroup>
      )}
    </ListPageLayout>
  );
}
