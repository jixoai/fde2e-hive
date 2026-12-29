// FDE2E Hive web —— accounts 用户端「我的应用」/apps（消费级扁平导航）
//
// 只渲染当前账号可用的应用（GET /api/me/apps）；未授权/内部应用由服务端不返回，不出现卡片或
// 「联系管理员开通」引导。入口按 app-entry 解析（产品 origin / accounts 路由 / hive 管理端），
// 停止服务应用呈现可读状态，未知 key 不渲染死链。
import { Link } from "react-router";
import { useQuery } from "@tanstack/react-query";
import { LayersIcon, RefreshCcwIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type AppState } from "@/lib/api";
import { useEntry } from "@/lib/entry-context";
import { errorMessage } from "@/lib/errors";
import { useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";
import { AppEntryAction } from "@/routes/accounts/app-entry-action";

const STATE_LABEL: Record<AppState, string> = {
  public_on: "公开",
  beta: "尝鲜名单",
  internal_only: "内部可用",
  public_off: "停止服务",
};

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

export function MyAppsPage() {
  const entry = useEntry();
  const me = useMe();
  const isInternalAdmin = Boolean(me.data?.account && isAdminAccount(me.data.account.role));
  const apps = useQuery({
    queryKey: ["me", "apps"],
    queryFn: () => api.myApps(),
    retry: false,
  });
  const items = apps.data?.items ?? [];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="我的应用" />
      {apps.isPending ? (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3" aria-busy="true">
          <Skeleton className="h-32 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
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
              render={<Link to="/" />}
              nativeButton={false}
            >
              返回首页
            </Button>
          }
          secondaryAction={
            <Button variant="outline" className={TOUCH_BUTTON} onClick={() => void apps.refetch()}>
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
          }
        />
      ) : (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
          {items.map((app) => {
            const stopped = app.state === "public_off";
            return (
              <Card key={app.key} size="sm" data-glass="flat">
                <CardContent className="flex flex-col gap-3">
                  <div className="flex flex-col gap-1">
                    <span className="text-sm font-medium">{app.name}</span>
                    {app.description ? (
                      <span className="text-sm text-muted-foreground">{app.description}</span>
                    ) : null}
                  </div>
                  <div className="flex items-center justify-between gap-2">
                    {stopped ? (
                      <span className="text-xs text-muted-foreground">{STATE_LABEL[app.state]}</span>
                    ) : null}
                    <AppEntryAction
                      app={app}
                      entry={entry}
                      isInternalAdmin={isInternalAdmin}
                      touchClassName={TOUCH_BUTTON}
                    />
                  </div>
                </CardContent>
              </Card>
            );
          })}
        </div>
      )}
    </div>
  );
}

/** 停止服务应用状态页（public_off）：可读状态与返回入口，不请求业务接口。 */
export function AppStoppedPage() {
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="停止服务" />
      <Card>
        <CardContent>
          <EmptyState
            icon={<LayersIcon />}
            title="该应用已停止服务"
            description="暂时无法打开这个应用。"
            secondaryAction={
              <Button
                variant="outline"
                className={TOUCH_BUTTON}
                render={<Link to="/apps" />}
                nativeButton={false}
              >
                返回我的应用
              </Button>
            }
          />
        </CardContent>
      </Card>
    </div>
  );
}
