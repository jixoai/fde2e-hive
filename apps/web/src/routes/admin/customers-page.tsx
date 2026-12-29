// FDE2E Hive web —— 管理端「客户管理」/customers（hive-account-domains）
//
// 外部客户列表（GET /api/admin/customers）；个人/企业由服务端按「拥有或属于非 dissolved 组织」
// 判定。后端切片未就绪时呈现可重试错误态，不伪造数据。
import { useState } from "react";
import { useQuery } from "@tanstack/react-query";
import { RefreshCcwIcon, SearchIcon, UserRoundIcon } from "lucide-react";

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
import { api } from "@/lib/api";
import { errorMessage } from "@/lib/errors";

export function AdminCustomersPage() {
  const [search, setSearch] = useState("");
  const query = useQuery({
    queryKey: ["admin", "customers", search],
    queryFn: () => api.adminCustomers({ page: 1, pageSize: 20, search: search.trim() || undefined }),
    retry: false,
  });
  const items = query.data?.items ?? [];

  return (
    <ListPageLayout
      header={<PageHeader title="客户列表" />}
      toolbar={
        <Toolbar>
          <InputGroup className="max-w-xs">
            <InputGroupAddon>
              <SearchIcon />
            </InputGroupAddon>
            <InputGroupInput
              placeholder="搜索用户名或显示名"
              aria-label="搜索客户"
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
          title="客户列表暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<UserRoundIcon />}
          title="还没有客户"
          description="外部客户注册或由管理员开通后会显示在这里。"
        />
      ) : (
        <ItemGroup>
          {items.map((customer) => (
            <Item key={customer.id} variant="outline" size="sm" role="listitem">
              <ItemContent className="min-w-0">
                <ItemTitle>{customer.displayName || customer.username || customer.id}</ItemTitle>
                <ItemDescription className="flex flex-wrap gap-x-3">
                  <span className="font-mono">{customer.username ?? "—"}</span>
                  <span>{customer.kind === "enterprise" ? "企业客户" : "个人客户"}</span>
                </ItemDescription>
              </ItemContent>
            </Item>
          ))}
        </ItemGroup>
      )}
    </ListPageLayout>
  );
}
