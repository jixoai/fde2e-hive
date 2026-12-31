// FDE2E Hive web —— accounts 用户端「我的应用」/apps（消费级扁平导航）
//
// 只渲染当前账号可用的应用（GET /api/me/apps）；未授权/内部应用由服务端不返回，不出现卡片或
// 「联系管理员开通」引导。internal 账号的 hive 控制台应用由服务端聚合为单一「Hive」卡
// （entryUrl "/" → 打开跳 hive 管理端首页）；入口按 app-entry 解析（产品 origin / accounts 路由 /
// hive 管理端），停止服务应用呈现可读状态，无法打开（unavailable/unknown）的 key 不渲染卡片
// （避免「可用」却无打开按钮的死链），未知 key 不渲染死链。
// 卡片按设计原型：图标 tile（母图或 lucide 字形）+ 名称 + 状态行 + 打开/查看状态；不展示描述长句。
import { Link } from "react-router";
import { useQuery } from "@tanstack/react-query";
import { LayersIcon, RefreshCcwIcon } from "lucide-react";

import { AppIcon } from "@/components/blocks/app-icon";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type AppState } from "@/lib/api";
import { resolveAppEntry } from "@/lib/app-entry";
import { useEntry } from "@/lib/entry-context";
import { errorMessage } from "@/lib/errors";
import { useMe } from "@/lib/hooks";
import { canAccessHive, isAdminAccount } from "@/lib/scope";
import { AppEntryAction } from "@/routes/accounts/app-entry-action";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

/** 状态行口径：public_on 为「可用」文本；beta/公开停服给语义徽标；internal_only 不显示徽标。 */
function AppStateBadge({ state }: { state: AppState }) {
  if (state === "public_on") return <span className="text-xs text-muted-foreground">可用</span>;
  if (state === "beta") return <StatusBadge tone="info" label="尝鲜" />;
  if (state === "public_off") return <StatusBadge tone="warning" label="停止服务" />;
  return null;
}

export function MyAppsPage() {
  const entry = useEntry();
  const me = useMe();
  const isInternalAdmin = Boolean(me.data?.account && isAdminAccount(me.data.account.role));
  const isInternal = canAccessHive(me.data?.account);
  const apps = useQuery({
    queryKey: ["me", "apps"],
    queryFn: () => api.myApps(),
    retry: false,
  });
  const items = (apps.data?.items ?? []).filter((app) => {
    const resolution = resolveAppEntry(app, { entry, isInternalAdmin, isInternal });
    return resolution.kind !== "unavailable" && resolution.kind !== "unknown";
  });

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="我的应用" />
      {apps.isPending ? (
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3" aria-busy="true">
          {[0, 1, 2].map((index) => (
            <Card key={index} data-glass="flat">
              <CardContent className="flex items-start gap-3">
                <Skeleton className="size-10 shrink-0 rounded-xl" />
                <div className="flex min-w-0 flex-1 flex-col gap-2">
                  <Skeleton className="h-4 w-24" />
                  <Skeleton className="h-3 w-16" />
                </div>
              </CardContent>
            </Card>
          ))}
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
          description="开通的应用会出现在这里。"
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
        <div className="grid gap-4 sm:grid-cols-2 xl:grid-cols-3">
          {items.map((app) => (
            <Card key={app.key} data-glass="flat">
              <CardContent className="flex flex-col gap-3.5">
                <div className="flex items-start gap-3">
                  <AppIcon appKey={app.key} />
                  <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                    <h2 className="cn-font-heading text-base leading-snug font-medium break-words">
                      {app.name}
                    </h2>
                  </div>
                </div>
                <div className="flex min-h-6 items-center gap-2">
                  <AppStateBadge state={app.state} />
                </div>
                <div className="mt-auto flex flex-wrap items-center gap-2">
                  <AppEntryAction
                    app={app}
                    entry={entry}
                    isInternalAdmin={isInternalAdmin}
                    isInternal={isInternal}
                    touchClassName={TOUCH_BUTTON}
                  />
                </div>
              </CardContent>
            </Card>
          ))}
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
