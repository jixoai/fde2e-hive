// FDE2E Hive web —— accounts 用户端「首页」（消费级扁平导航）
//
// 账号概览：名字/用户名 + 可用应用快捷。数据来自 GET /api/me/apps；未授权/内部应用不渲染卡片。
import { Link } from "react-router";
import { LayersIcon } from "lucide-react";
import { useQuery } from "@tanstack/react-query";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type AppState } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { useMe } from "@/lib/hooks";

const STATE_LABEL: Record<AppState, string> = {
  public_on: "可用",
  beta: "尝鲜名单",
  internal_only: "内部可用",
  public_off: "停止服务",
};

export function AccountsHomePage() {
  const me = useMe();
  const apps = useQuery({
    queryKey: ["me", "apps"],
    queryFn: () => api.myApps(),
    retry: false,
  });

  if (me.isPending) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-7 w-32" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  }
  if (me.isError || !me.data) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>加载失败</CardTitle>
        </CardHeader>
        <CardContent>
          <Button variant="outline" onClick={() => void me.refetch()}>
            重试
          </Button>
        </CardContent>
      </Card>
    );
  }
  const account = me.data.account;
  const items = apps.data?.items ?? [];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title={`你好，${account.displayName || account.username || "朋友"}`} />

      <Card>
        <CardHeader>
          <CardTitle className="text-base">账号信息</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex items-center justify-between gap-2 text-sm">
            <span className="text-muted-foreground">名字</span>
            <span className="font-medium">{account.displayName || "—"}</span>
          </div>
          <div className="flex items-center justify-between gap-2 text-sm">
            <span className="text-muted-foreground">用户名</span>
            <span className="font-mono">{account.username ?? "—"}</span>
          </div>
          <div>
            <Button variant="outline" size="sm" render={<Link to="/account" />} nativeButton={false}>
              查看账号信息
            </Button>
          </div>
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">我的应用</CardTitle>
        </CardHeader>
        <CardContent>
          {apps.isPending ? (
            <div className="flex flex-col gap-2" aria-busy="true">
              <Skeleton className="h-14 w-full" />
              <Skeleton className="h-14 w-full" />
            </div>
          ) : apps.isError ? (
            <ErrorState
              title="应用暂时无法加载"
              message={errorMessage(apps.error)}
              onRetry={() => void apps.refetch()}
            />
          ) : items.length === 0 ? (
            <EmptyState
              icon={<LayersIcon />}
              title="还没有可用应用"
              description="可用应用会出现在这里。"
            />
          ) : (
            <ItemGroup>
              {items.map((app) => (
                <Item key={app.key} variant="outline" size="sm">
                  <ItemContent>
                    <ItemTitle>{app.name}</ItemTitle>
                    {app.description ? <ItemDescription>{app.description}</ItemDescription> : null}
                  </ItemContent>
                  {app.state === "public_on" || app.state === "beta" ? (
                    app.entryUrl ? (
                      <Button
                        variant="outline"
                        size="sm"
                        render={<a href={app.entryUrl} />}
                        nativeButton={false}
                      >
                        打开
                      </Button>
                    ) : null
                  ) : (
                    <span className="text-xs text-muted-foreground">{STATE_LABEL[app.state]}</span>
                  )}
                </Item>
              ))}
            </ItemGroup>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
