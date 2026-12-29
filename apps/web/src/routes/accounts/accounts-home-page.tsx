// FDE2E Hive web —— accounts 用户端「首页」（消费级扁平导航）
//
// 账号概览：名字/用户名 + 可用应用快捷。数据来自 GET /api/me/apps；未授权/内部应用不渲染卡片。
import { Link } from "react-router";
import { LayersIcon, RefreshCcwIcon } from "lucide-react";
import { useQuery } from "@tanstack/react-query";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type AppState } from "@/lib/api";
import { useEntry } from "@/lib/entry-context";
import { errorMessage } from "@/lib/errors";
import { useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";
import { AppEntryAction } from "@/routes/accounts/app-entry-action";

const STATE_LABEL: Record<AppState, string> = {
  public_on: "可用",
  beta: "尝鲜名单",
  internal_only: "内部可用",
  public_off: "停止服务",
};

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

export function AccountsHomePage() {
  const me = useMe();
  const entry = useEntry();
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
          <Button variant="outline" className={TOUCH_BUTTON} onClick={() => void me.refetch()}>
            重试
          </Button>
        </CardContent>
      </Card>
    );
  }
  const account = me.data.account;
  const isInternalAdmin = isAdminAccount(account.role);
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
            <Button
              variant="outline"
              size="sm"
              className={TOUCH_BUTTON}
              render={<Link to="/account" />}
              nativeButton={false}
            >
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
              description="可用应用会出现在这里；开通后可直接从这里打开。"
              action={
                <Button
                  className={TOUCH_BUTTON}
                  onClick={() => void apps.refetch()}
                >
                  <RefreshCcwIcon data-icon="inline-start" />
                  刷新
                </Button>
              }
              secondaryAction={
                <Button
                  variant="outline"
                  className={TOUCH_BUTTON}
                  render={<Link to="/apps" />}
                  nativeButton={false}
                >
                  查看我的应用
                </Button>
              }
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
                    <AppEntryAction
                      app={app}
                      entry={entry}
                      isInternalAdmin={isInternalAdmin}
                      touchClassName={TOUCH_BUTTON}
                    />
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
