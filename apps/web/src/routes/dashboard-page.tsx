// FDE2E Hive web —— 总览 `/`（design §2.3 总览行：身份条 + 指标卡组 + 配额用量 + 最近活动 + 快捷动作）
//
// 数据纪律：**只**用现有端点（`/api/auth/me`、`/api/domains`、`/api/tunnels`、
// `/api/accounts/sub`、`/api/tokens`、`/api/tunnels/options`）。无数据源的区块（TURN 日额度、
// 审计最近活动）一律渲染官方 Empty 并标注「待接入」——**不造**假指标、不自动签发 TURN 凭证
// （领取会消耗配额，总览加载不能有副作用）。
//
// 作用域：指标按顶栏作用域取数（`全站` 仅 admin）；令牌与 TURN 是个人资产，卡片显式说明。
import type * as React from "react";
import { format } from "date-fns";
import {
  CableIcon,
  GlobeIcon,
  KeyRoundIcon,
  RadioTowerIcon,
  RefreshCcwIcon,
  ScrollTextIcon,
  UserRoundIcon,
  UsersIcon,
} from "lucide-react";
import { Link } from "react-router";

import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Progress } from "@/components/ui/progress";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { errorMessage } from "@/lib/errors";
import {
  useDomains,
  useMe,
  useSubAccounts,
  useTokens,
  useTunnelOptions,
  useTunnels,
} from "@/lib/hooks";
import { useScope } from "@/lib/scope";

const KIND_LABEL: Record<string, string> = {
  personal: "个人账号",
  sub: "子账号",
};

function formatTime(value: string): string {
  return format(new Date(value), "yyyy-MM-dd HH:mm");
}

/** 指标卡（加载骨架 / 错误重试 / 真实数字 + 空态引导）。 */
function StatCard({
  title,
  icon,
  value,
  isLoading,
  isError,
  onRetry,
  hint,
  emptyAction,
}: {
  title: string;
  icon: React.ReactNode;
  value: number | undefined;
  isLoading: boolean;
  isError: boolean;
  onRetry: () => void;
  hint?: React.ReactNode;
  emptyAction?: React.ReactNode;
}) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardDescription>{title}</CardDescription>
        <CardAction>{icon}</CardAction>
      </CardHeader>
      <CardContent className="flex flex-col gap-1.5">
        {isLoading ? (
          <Skeleton className="h-8 w-20" />
        ) : isError ? (
          <Button variant="outline" size="sm" aria-label={`重试加载${title}统计`} onClick={onRetry}>
            <RefreshCcwIcon data-icon="inline-start" />
            加载失败，重试
          </Button>
        ) : (
          <span className="text-2xl font-semibold tabular-nums">{value ?? "—"}</span>
        )}
        {!isLoading && !isError ? (
          value === 0 && emptyAction ? emptyAction : hint ? (
            <span className="text-xs text-muted-foreground">{hint}</span>
          ) : null
        ) : null}
      </CardContent>
    </Card>
  );
}

export function DashboardPage() {
  const me = useMe();
  const { scope } = useScope();
  const account = me.data?.account;
  const isSub = account?.kind === "sub";
  const all = scope === "all";
  const scopeLabel = all ? "全站" : "我的资产";

  const domains = useDomains({ page: 1, pageSize: 1, status: "all", all });
  const tunnelsTotal = useTunnels({ page: 1, pageSize: 1, status: "all", all });
  const tunnelsActive = useTunnels({ page: 1, pageSize: 1, status: "active", all });
  const tokens = useTokens();
  const subAccounts = useSubAccounts(
    {
      page: 1,
      pageSize: 1,
      search: "",
      parentAccountId: all ? "" : (account?.id ?? ""),
    },
    !isSub,
  );
  const tunnelOptions = useTunnelOptions();

  const capabilities = me.data?.capabilities ?? [];
  const shownCapabilities = capabilities.slice(0, 5);
  const remainingCapabilities = capabilities.length - shownCapabilities.length;

  const domainTotal = domains.data?.total;
  const tunnelTotal = tunnelsTotal.data?.total;
  const activeTunnels = tunnelsActive.data?.total;
  const tokenTotal = tokens.data?.total ?? tokens.data?.items.length;
  const subTotal = subAccounts.data?.total;

  const maxChannels = tunnelOptions.data?.maxActiveChannels;
  const dailyCreateLimit = tunnelOptions.data?.dailyCreateLimit;
  const subLimit = subAccounts.data?.limit;

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={`欢迎回来，${account?.displayName ?? "朋友"}`}
        description={`当前以「${scopeLabel}」作用域查看域名、通道与身份；数据来自 Hive 现有接口。`}
        actions={
          <>
            <Button render={<Link to="/domains" />} nativeButton={false}>
              <GlobeIcon />
              申请域名
            </Button>
            <Button variant="outline" render={<Link to="/tunnels" />} nativeButton={false}>
              <CableIcon />
              创建通道
            </Button>
          </>
        }
      />

      {/* ① 身份条：账户 / 类型 / 角色 / 作用域 + 能力摘要 */}
      <Card>
        <CardHeader>
          <CardTitle>身份与能力</CardTitle>
          <CardDescription>
            登录主体、当前数据作用域与已生效能力；能力由管理员或邀请码分配。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-base font-semibold">{account?.displayName ?? "—"}</span>
            <Badge variant="secondary" className="font-mono">
              {account?.username ?? "—"}
            </Badge>
            <Badge variant="outline">{KIND_LABEL[account?.kind ?? ""] ?? "账号"}</Badge>
            <Badge variant="outline">作用域：{scopeLabel}</Badge>
            {account?.role ? <Badge variant="outline">角色：{account.role}</Badge> : null}
          </div>
          <p className="text-sm text-muted-foreground">
            {account?.email ?? "—"} · 加入于{" "}
            {account ? formatTime(account.createdAt) : "—"}
          </p>
          <Separator />
          <div className="flex flex-wrap items-center gap-2">
            <span className="text-sm text-muted-foreground">能力</span>
            {capabilities.length === 0 ? (
              <span className="text-sm text-muted-foreground">
                暂未分配能力，分配后会显示在这里。
              </span>
            ) : (
              <>
                {shownCapabilities.map((capability) => (
                  <Badge
                    key={capability.capability}
                    variant={capability.inheritedFromParent ? "outline" : "secondary"}
                    className="font-mono"
                  >
                    {capability.capability}
                    {capability.inheritedFromParent ? " · 继承" : ""}
                  </Badge>
                ))}
                {remainingCapabilities > 0 ? (
                  <span className="text-sm text-muted-foreground">
                    等 {remainingCapabilities} 项
                  </span>
                ) : null}
              </>
            )}
          </div>
        </CardContent>
      </Card>

      {/* ② 指标卡组 */}
      <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-4">
        <StatCard
          title="域名"
          icon={<GlobeIcon className="text-muted-foreground" />}
          value={domainTotal}
          isLoading={domains.isPending}
          isError={domains.isError}
          onRetry={() => void domains.refetch()}
          emptyAction={
            <Link className="text-xs text-primary underline-offset-4 hover:underline" to="/domains">
              还没有域名 · 申请域名
            </Link>
          }
        />
        <StatCard
          title="通道"
          icon={<CableIcon className="text-muted-foreground" />}
          value={tunnelTotal}
          isLoading={tunnelsTotal.isPending}
          isError={tunnelsTotal.isError}
          onRetry={() => void tunnelsTotal.refetch()}
          emptyAction={
            <Link className="text-xs text-primary underline-offset-4 hover:underline" to="/tunnels">
              还没有通道 · 创建通道
            </Link>
          }
        />
        <StatCard
          title="子账号"
          icon={<UsersIcon className="text-muted-foreground" />}
          value={isSub ? undefined : subTotal}
          isLoading={!isSub && subAccounts.isPending}
          isError={!isSub && subAccounts.isError}
          onRetry={() => void subAccounts.refetch()}
          hint={isSub ? "子账号不可再嵌套开通" : undefined}
          emptyAction={
            <Link
              className="text-xs text-primary underline-offset-4 hover:underline"
              to="/subaccounts"
            >
              还没有子账号 · 开通子账号
            </Link>
          }
        />
        <StatCard
          title="API 令牌"
          icon={<KeyRoundIcon className="text-muted-foreground" />}
          value={tokenTotal}
          isLoading={tokens.isPending}
          isError={tokens.isError}
          onRetry={() => void tokens.refetch()}
          hint={all ? "个人令牌（按账号隔离）" : undefined}
          emptyAction={
            <Link className="text-xs text-primary underline-offset-4 hover:underline" to="/tokens">
              还没有令牌 · 创建令牌
            </Link>
          }
        />
      </div>

      <div className="grid gap-4 lg:grid-cols-2">
        {/* ③ 配额与用量 */}
        <Card>
          <CardHeader>
            <CardTitle>配额与用量</CardTitle>
            <CardDescription>
              上限来自部署配置；24 小时滚动额度按滚动窗口重置。
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            {tunnelOptions.isError ? (
              <ErrorState
                title="通道配额暂时无法加载"
                message={errorMessage(tunnelOptions.error)}
                onRetry={() => void tunnelOptions.refetch()}
              />
            ) : (
              <div className="flex flex-col gap-2">
                <div className="flex items-center justify-between gap-2 text-sm">
                  <span className="font-medium">生效通道</span>
                  <span className="tabular-nums text-muted-foreground">
                    {activeTunnels ?? "—"} / {maxChannels ?? "—"}
                  </span>
                </div>
                <Progress
                  value={activeTunnels ?? 0}
                  max={maxChannels ?? 1}
                  aria-label="生效通道配额"
                />
                <p className="text-xs text-muted-foreground">
                  {dailyCreateLimit !== undefined
                    ? `24 小时滚动最多创建 ${dailyCreateLimit} 条；到期自动吊销。`
                    : "创建上限来自部署配置。"}
                </p>
              </div>
            )}

            <Separator />

            {isSub ? (
              <div className="flex flex-col gap-1">
                <span className="text-sm font-medium">子账号</span>
                <p className="text-xs text-muted-foreground">子账号不可再嵌套开通子账号。</p>
              </div>
            ) : subAccounts.isError ? (
              <ErrorState
                title="子账号配额暂时无法加载"
                message={errorMessage(subAccounts.error)}
                onRetry={() => void subAccounts.refetch()}
              />
            ) : (
              <div className="flex flex-col gap-2">
                <div className="flex items-center justify-between gap-2 text-sm">
                  <span className="font-medium">子账号</span>
                  <span className="tabular-nums text-muted-foreground">
                    {subTotal ?? "—"} / {subLimit ?? "—"}
                  </span>
                </div>
                <Progress value={subTotal ?? 0} max={subLimit ?? 1} aria-label="子账号配额" />
                <p className="text-xs text-muted-foreground">
                  每个主账号最多开通 {subLimit ?? "—"} 个子账号。
                </p>
              </div>
            )}

            <Separator />

            <Empty className="border">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <RadioTowerIcon />
                </EmptyMedia>
                <EmptyTitle>TURN 日额度 · 待接入</EmptyTitle>
                <EmptyDescription>
                  暂无只读配额端点；TURN 凭证领取会消耗额度，总览不会自动签发。请到 WebRTC
                  页按需领取后查看配额。
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          </CardContent>
        </Card>

        {/* ④ 最近活动（审计读面未接入） */}
        <Card>
          <CardHeader>
            <CardTitle>最近活动</CardTitle>
            <CardDescription>账户、域名与通道的关键操作会记录在审计日志。</CardDescription>
            <CardAction>
              <Button variant="ghost" size="sm" render={<Link to="/audit" />} nativeButton={false}>
                查看审计日志
              </Button>
            </CardAction>
          </CardHeader>
          <CardContent>
            <Empty className="border">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <ScrollTextIcon />
                </EmptyMedia>
                <EmptyTitle>暂无审计记录 · 待接入</EmptyTitle>
                <EmptyDescription>
                  审计读面尚未接入本控制台；关键操作已在后台记录，接入后这里显示最近 5
                  条事件。
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          </CardContent>
        </Card>
      </div>

      {/* ⑤ 快捷动作 */}
      <Card>
        <CardHeader>
          <CardTitle>快捷动作</CardTitle>
          <CardDescription>从最常见的四件事开始。</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
            <Button variant="outline" render={<Link to="/domains" />} nativeButton={false}>
              <GlobeIcon data-icon="inline-start" />
              申请域名
            </Button>
            <Button variant="outline" render={<Link to="/tunnels" />} nativeButton={false}>
              <CableIcon data-icon="inline-start" />
              创建通道
            </Button>
            <Button variant="outline" render={<Link to="/tokens" />} nativeButton={false}>
              <KeyRoundIcon data-icon="inline-start" />
              创建令牌
            </Button>
            {isSub ? (
              <Button variant="outline" render={<Link to="/account" />} nativeButton={false}>
                <UserRoundIcon data-icon="inline-start" />
                我的账户
              </Button>
            ) : (
              <Button variant="outline" render={<Link to="/subaccounts" />} nativeButton={false}>
                <UsersIcon data-icon="inline-start" />
                开通子账号
              </Button>
            )}
          </div>
        </CardContent>
      </Card>
    </div>
  );
}
