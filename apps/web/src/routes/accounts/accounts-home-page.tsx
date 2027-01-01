// FDE2E Hive web —— accounts 用户端「首页」（消费级扁平导航）
//
// 设计原型：hero（头像首字母 + 名字 + 用户名）＋「我的应用」两列快捷卡（图标 tile + 名称 +
// 状态徽标 + chevron，整卡链接，按 resolveAppEntry 解析）＋「常用入口」（修改密码/通行密钥 →
// 安全页锚点）。数据来自 GET /api/me/apps；未授权/内部应用不渲染卡片。
import { Link } from "react-router";
import {
  ChevronRightIcon,
  FingerprintIcon,
  LayersIcon,
  LockIcon,
  RefreshCcwIcon,
} from "lucide-react";
import { useQuery } from "@tanstack/react-query";

import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { AppIcon } from "@/components/blocks/app-icon";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Avatar, AvatarFallback, AvatarImage } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { api, type AppState, type MyApp } from "@/lib/api";
import { resolveAppEntry, safeExternalHref } from "@/lib/app-entry";
import { avatarImageUrl, initialsOf } from "@/lib/avatar";
import { useEntry } from "@/lib/entry-context";
import { errorMessage } from "@/lib/errors";
import { useMe } from "@/lib/hooks";
import { canAccessHive, isAdminAccount } from "@/lib/scope";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

const SHORTCUT_CLASS =
  "flex min-h-14 items-center gap-3 rounded-xl bg-card p-4 text-left ring-1 ring-foreground/10 transition-colors hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none max-md:min-h-14 pointer-coarse:min-h-14";

function ShortcutBadge({ state }: { state: AppState }) {
  if (state === "beta") return <StatusBadge tone="info" label="尝鲜" />;
  if (state === "public_off") return <StatusBadge tone="warning" label="停止服务" />;
  return null;
}

type LinkableApp = {
  app: MyApp;
  kind: "external" | "route";
  href: string;
};

/** 按 resolveAppEntry 解析成可点击入口；不可用/未知 key 跳过（不渲染死链）。 */
function linkableApps(
  items: MyApp[],
  entry: ReturnType<typeof useEntry>,
  isInternalAdmin: boolean,
  isInternal: boolean,
): LinkableApp[] {
  const out: LinkableApp[] = [];
  for (const app of items) {
    const resolution = resolveAppEntry(app, { entry, isInternalAdmin, isInternal });
    if (resolution.kind === "external" || resolution.kind === "hive") {
      const href = safeExternalHref(resolution.href);
      if (href) out.push({ app, kind: "external", href });
      continue;
    }
    if (resolution.kind === "route" || resolution.kind === "stopped") {
      out.push({ app, kind: "route", href: resolution.to });
    }
    /* unavailable / unknown：不渲染卡片。 */
  }
  return out;
}

function shortcutInner(app: MyApp) {
  return (
    <>
      <AppIcon appKey={app.key} />
      <span className="min-w-0 flex-1 text-base leading-snug font-semibold break-words">
        {app.name}
      </span>
      <ShortcutBadge state={app.state} />
      <ChevronRightIcon className="size-4 shrink-0 text-muted-foreground" aria-hidden="true" />
    </>
  );
}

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
      <div className="flex flex-col gap-4" aria-busy="true">
        <div className="flex flex-col items-center gap-1.5 py-6 pb-2">
          <Skeleton className="size-18 rounded-full" />
          <Skeleton className="h-7 w-32" />
          <Skeleton className="h-4 w-24" />
        </div>
        <div className="grid gap-3 sm:grid-cols-2">
          <Skeleton className="h-14 w-full rounded-xl" />
          <Skeleton className="h-14 w-full rounded-xl" />
        </div>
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
  const isInternal = canAccessHive(account);
  const displayName = account.displayName || account.username || "朋友";
  const avatarSrc = avatarImageUrl(account.avatarUrl, 256, account.avatarUpdatedAt);
  const items = apps.data?.items ?? [];
  const shortcuts = linkableApps(items, entry, isInternalAdmin, isInternal);

  return (
    <div className="flex flex-col gap-6">
      <div className="flex w-full max-w-full min-w-0 flex-col items-center gap-1.5 px-2 py-6 pb-2 text-center">
        <div className="flex items-center gap-2 pb-2">
          <AccountBrandMark className="size-9" />
          <span className="text-sm font-medium">FDE2E 账号</span>
        </div>
        <Avatar size="xl">
          {avatarSrc ? (
            <AvatarImage
              src={avatarSrc}
              alt="头像"
              keepMounted
              className="absolute inset-0 data-error:hidden"
            />
          ) : null}
          <AvatarFallback className="font-medium">{initialsOf(displayName)}</AvatarFallback>
        </Avatar>
        <h2 className="cn-font-heading max-w-full min-w-0 text-2xl leading-snug font-semibold break-words">
          {displayName}
        </h2>
        <span className="max-w-full text-sm text-muted-foreground break-all">
          {account.username ?? ""}
        </span>
      </div>

      <section aria-labelledby="home-apps-title" className="flex flex-col gap-3">
        <h2 id="home-apps-title" className="cn-font-heading text-base font-semibold">
          我的应用
        </h2>
        {apps.isPending ? (
          <div className="grid gap-3 sm:grid-cols-2" aria-busy="true">
            <Skeleton className="h-14 w-full rounded-xl" />
            <Skeleton className="h-14 w-full rounded-xl" />
          </div>
        ) : apps.isError ? (
          <ErrorState
            title="应用暂时无法加载"
            message={errorMessage(apps.error)}
            onRetry={() => void apps.refetch()}
          />
        ) : shortcuts.length === 0 ? (
          <EmptyState
            icon={<LayersIcon />}
            title="还没有可用应用"
            description="可用应用会出现在这里；开通后可直接从这里打开。"
            action={
              <Button className={TOUCH_BUTTON} onClick={() => void apps.refetch()}>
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
          <div className="grid gap-3 sm:grid-cols-2">
            {shortcuts.map(({ app, kind, href }) =>
              kind === "external" ? (
                <a key={app.key} href={href} className={SHORTCUT_CLASS}>
                  {shortcutInner(app)}
                </a>
              ) : (
                <Link key={app.key} to={href} className={SHORTCUT_CLASS}>
                  {shortcutInner(app)}
                </Link>
              ),
            )}
          </div>
        )}
      </section>

      <section aria-labelledby="home-quick-title" className="flex flex-col gap-3">
        <h2 id="home-quick-title" className="cn-font-heading text-base font-semibold">
          常用入口
        </h2>
        <div className="flex flex-wrap gap-2">
          <Button
            variant="outline"
            className={TOUCH_BUTTON}
            render={<Link to="/account/security#password" />}
            nativeButton={false}
          >
            <LockIcon data-icon="inline-start" />
            修改密码
          </Button>
          <Button
            variant="outline"
            className={TOUCH_BUTTON}
            render={<Link to="/account/security#passkey" />}
            nativeButton={false}
          >
            <FingerprintIcon data-icon="inline-start" />
            通行密钥
          </Button>
        </div>
      </section>
    </div>
  );
}
