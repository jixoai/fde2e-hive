// FDE2E Hive web —— 总览 `/`（产品骨架：身份一行 → 上手路径 / 关键指标 → 配额 → 最近活动）
//
// 首屏优先级（console-ux-v2 §D1）：
//   ① 身份一行：名字 + 角色人话 + 作用域 + 能力摘要；用户名/账户 id/原始能力标识折叠进「技术信息」。
//   ② 上手路径：隧道/令牌全为 0 时给 1-2-3 引导；任一有数据即退场，交给关键指标。
//   ③ 关键指标：只给**有值**的资源列成普通事实行（当前快照计数不做大字统计卡）；零值收敛成一行「尚未创建」；取数失败给就地重试。
//   ④ 配额与用量：带宽池/组织成员带口径与上限；「无数据 = 0」与「取数失败」分型呈现。
//   ⑤ 最近活动：人话摘要，每条可点进审计日志。
//   动作入口只保留页头一处（底部「快捷动作」已按去重要求移除）。
//
// 数据纪律：**只**用现有端点（`/api/auth/me`、`/api/tunnels`、`/api/tunnels/options`、
// `/api/tunnels/bandwidth`、`/api/accounts/sub`、`/api/tokens`、`/api/audit`）。无数据源的区块
// （TURN 日额度）不在总览占位——相关说明归 WebRTC 页；**不造**假指标、不自动签发 TURN 凭证。
import type * as React from "react";
import {
  CableIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  GlobeIcon,
  KeyRoundIcon,
  RadioTowerIcon,
  RefreshCcwIcon,
  ScrollTextIcon,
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
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Progress } from "@/components/ui/progress";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { auditSummary, auditTypeLabel, auditTypeTone } from "@/lib/audit-format";
import { isAdminAccount } from "@/lib/scope";
import { errorInfo } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  useAudit,
  useTunnelBandwidth,
  useTunnels,
  useTunnelsOptions,
  useMe,
  useSubAccounts,
  useTokens,
} from "@/lib/hooks";
import { createdViaLabel } from "@/lib/labels";
import { useScope } from "@/lib/scope";

const KIND_LABEL: Record<string, string> = {
  personal: "个人账号",
  orgMember: "组织成员",
};

const RECENT_LIMIT = 5;

/** 角色枚举 → 人话（原始 role 值只出现在「技术信息」）。 */
function roleLabel(role: string | null | undefined): string {
  const parts = String(role ?? "")
    .split(",")
    .map((part) => part.trim())
    .filter(Boolean);
  return parts.includes("admin") ? "管理员" : "普通用户";
}

/** 有值资源的事实行（当前快照计数不是历史时序，不做大字统计卡；口径/上限写在行内）。 */
function MetricFactRow({
  title,
  icon,
  value,
  hint,
}: {
  title: string;
  icon: React.ReactNode;
  value: number;
  hint: React.ReactNode;
}) {
  return (
    <div role="listitem" className="flex items-start justify-between gap-4 border-b py-2 last:border-b-0 sm:border-b-0 sm:py-1.5">
      <dt className="flex min-w-0 items-center gap-2">
        <span className="text-muted-foreground" aria-hidden="true">
          {icon}
        </span>
        <span className="text-sm font-medium">{title}</span>
        <span className="text-xs text-muted-foreground">{hint}</span>
      </dt>
      <dd className="shrink-0 text-sm font-medium tabular-nums">{value}</dd>
    </div>
  );
}

/** 事实行骨架：保留行排列（左标题 / 右数值）。 */
function MetricRowSkeleton({ titleWidth = "w-16" }: { titleWidth?: string }) {
  return (
    <div role="listitem" className="flex items-center justify-between gap-4 border-b py-2 last:border-b-0 sm:border-b-0 sm:py-1.5">
      <dt className="flex items-center gap-2">
        <Skeleton className="size-4 rounded-full" />
        <Skeleton className={`h-4 ${titleWidth}`} />
      </dt>
      <dd>
        <Skeleton className="h-4 w-8" />
      </dd>
    </div>
  );
}

/** 取数失败的事实行：与「0」明确区分，就地重试。 */
function MetricErrorRow({ title, onRetry }: { title: string; onRetry: () => void }) {
  return (
    <div role="listitem" className="flex items-center justify-between gap-4 border-b py-2 last:border-b-0 sm:border-b-0 sm:py-1.5">
      <dt className="flex min-w-0 items-center gap-2">
        <RefreshCcwIcon className="size-4 text-muted-foreground" aria-hidden="true" />
        <span className="text-sm font-medium">{title}</span>
        <span className="text-xs text-muted-foreground">暂时无法加载</span>
      </dt>
      <dd className="shrink-0">
        <Button variant="outline" size="xs" onClick={onRetry} aria-label={`重试加载${title}统计`}>
          重试
        </Button>
      </dd>
    </div>
  );
}

/** 配额行：加载骨架 / 取数失败（重试）/ 已用量与上限。 */
function QuotaRow({
  label,
  used,
  limit,
  isPending,
  isError,
  onRetry,
  caption,
}: {
  label: string;
  used: number | undefined;
  limit: number | undefined;
  isPending: boolean;
  isError: boolean;
  onRetry: () => void;
  caption: React.ReactNode;
}) {
  if (isPending) {
    return (
      <div className="flex flex-col gap-2" aria-label={`${label}配额加载中`}>
        <div className="flex items-center justify-between gap-2">
          <span className="text-sm font-medium">{label}</span>
          <Skeleton className="h-4 w-12" />
        </div>
        <Skeleton className="h-2 w-full" />
        <Skeleton className="h-3 w-40" />
      </div>
    );
  }
  if (isError) {
    return (
      <div className="flex flex-col gap-2">
        <div className="flex items-center justify-between gap-2">
          <span className="text-sm font-medium">{label}</span>
          <span className="text-sm text-muted-foreground">取数失败</span>
        </div>
        <Button variant="outline" size="xs" className="self-start" onClick={onRetry}>
          <RefreshCcwIcon data-icon="inline-start" />
          重试
        </Button>
        <p className="text-xs text-muted-foreground">这不是 0：配额暂时读不到，重试后再看占用。</p>
      </div>
    );
  }
  const safeLimit = limit && limit > 0 ? limit : 1;
  return (
    <div className="flex flex-col gap-2">
      <div className="flex items-center justify-between gap-2 text-sm">
        <span className="font-medium">{label}</span>
        <span className="tabular-nums text-muted-foreground">
          {used ?? 0} / {limit ?? "—"}
        </span>
      </div>
      <Progress value={used ?? 0} max={safeLimit} aria-label={`${label}配额`} />
      <p className="text-xs text-muted-foreground">{caption}</p>
    </div>
  );
}

/** 上手路径的单步（官方 Item 组合：序号 + 说明 + 动作）。 */
function OnboardingStep({
  index,
  title,
  description,
  to,
  action,
  primary,
}: {
  index: number;
  title: string;
  description: React.ReactNode;
  to: string;
  action: string;
  primary?: boolean;
}) {
  return (
    <Item role="listitem" variant="outline">
      <ItemMedia>
        <Badge
          variant="secondary"
          className="size-6 justify-center rounded-full px-0 tabular-nums"
          aria-hidden="true"
        >
          {index}
        </Badge>
      </ItemMedia>
      <ItemContent>
        <ItemTitle>{title}</ItemTitle>
        <ItemDescription>{description}</ItemDescription>
      </ItemContent>
      <ItemActions>
        <Button
          variant={primary ? "default" : "outline"}
          size="sm"
          render={<Link to={to} />}
          nativeButton={false}
        >
          {action}
        </Button>
      </ItemActions>
    </Item>
  );
}

export function DashboardPage() {
  const me = useMe();
  const { scope } = useScope();
  const account = me.data?.account;
  const isAdmin = isAdminAccount(account?.role);
  const isSub = account?.kind === "sub";
  const all = scope === "all";
  const scopeLabel = all ? "全站" : "我的资产";

  const tunnelsQuery = useTunnels({
    page: 1,
    pageSize: 1,
    status: "all",
    mode: "all",
    search: "",
    all,
    userId: "",
  });
  const tunnelsActiveQuery = useTunnels({
    page: 1,
    pageSize: 1,
    status: "active",
    mode: "all",
    search: "",
    all,
    userId: "",
  });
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
  const tunnelsOptions = useTunnelsOptions();
  const tunnelBandwidth = useTunnelBandwidth();
  const recent = useAudit({ page: 1, pageSize: RECENT_LIMIT });

  const capabilities = me.data?.capabilities ?? [];

  const tunnelTotal = tunnelsQuery.data?.total;
  const tunnelsActive = tunnelsActiveQuery.data?.total;
  const tokenTotal = tokens.data?.total ?? tokens.data?.items.length;
  const subTotal = subAccounts.data?.total;

  const bandwidth = tunnelBandwidth.data;
  const options = tunnelsOptions.data;
  const subLimit = subAccounts.data?.limit;

  /* 新账户（核心资源都确认为 0）才出上手路径；令牌属管理面，只有管理员参与判定。 */
  const statsSettled =
    tunnelsQuery.isSuccess && (isAdmin ? tokens.isSuccess : true);
  const showOnboarding =
    statsSettled && tunnelTotal === 0 && (isAdmin ? tokenTotal === 0 : true);

  const zeroAssets: Array<{ label: string; to: string }> = [];
  if (tunnelTotal === 0) zeroAssets.push({ label: "隧道", to: "/tunnels" });
  if (!isSub && subTotal === 0) zeroAssets.push({ label: "组织成员", to: "/orgs" });
  if (isAdmin && tokenTotal === 0) zeroAssets.push({ label: "API 令牌", to: "/tokens" });

  const scopeExplanation = all
    ? "当前统计全站所有成员的隧道与组织成员（仅管理员可切换作用域）。"
    : "当前统计你名下的资源；管理员可在顶栏切换到「全站」查看所有成员。";

  const recentItems = recent.data?.items ?? [];
  const recentError = recent.isError ? errorInfo(recent.error) : null;

  return (
    <div className="flex flex-col gap-5">
      <PageHeader
        title={`欢迎回来，${account?.displayName ?? "朋友"}`}
        description={
          isAdmin
            ? "管理接入、组织成员与平台治理；API 令牌可签发覆盖全部能力的机器凭据。"
            : "管理你的接入、组织成员与个人资源。"
        }
        actions={
          showOnboarding ? undefined : (
            <>
              <Button render={<Link to="/tunnels" />} nativeButton={false}>
                <GlobeIcon />
                创建隧道
              </Button>
              <Button variant="outline" render={<Link to="/webrtc" />} nativeButton={false}>
                <RadioTowerIcon />
                领取 TURN 凭证
              </Button>
            </>
          )
        }
      />

      {/* ① 身份一行：人话身份 + 作用域；内部标识折叠进「技术信息」 */}
      <section aria-label="身份与作用域" className="flex flex-col gap-1.5">
        <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
          <h2 className="text-base font-semibold">{account?.displayName ?? "—"}</h2>
          <Badge variant="secondary">{roleLabel(account?.role)}</Badge>
          <span className="text-sm text-muted-foreground">作用域：{scopeLabel}</span>
          <span className="text-sm text-muted-foreground" aria-hidden="true">
            ·
          </span>
          <span className="text-sm text-muted-foreground">
            {capabilities.length > 0 ? `${capabilities.length} 项能力` : "尚未分配能力"}
          </span>
          <Collapsible>
            <CollapsibleTrigger render={<Button variant="ghost" size="xs" />}>
              技术信息
              <ChevronDownIcon data-icon="inline-end" />
            </CollapsibleTrigger>
            <CollapsibleContent>
              <dl className="mt-3 grid gap-x-4 gap-y-2 rounded-lg border bg-muted/40 p-3 text-sm sm:grid-cols-[7rem_minmax(0,1fr)]">
                <dt className="text-muted-foreground">用户名</dt>
                <dd className="font-mono break-all">{account?.username ?? "—"}</dd>
                <dt className="text-muted-foreground">用户 ID</dt>
                <dd className="font-mono break-all">{account?.id ?? "—"}</dd>
                <dt className="text-muted-foreground">邮箱</dt>
                <dd className="break-all">{account?.email ?? "—"}</dd>
                <dt className="text-muted-foreground">账号类型</dt>
                <dd>
                  {KIND_LABEL[account?.kind ?? ""] ?? "账号"} · 注册方式：
                  {createdViaLabel(account?.createdVia)}
                </dd>
                <dt className="text-muted-foreground">角色标识</dt>
                <dd className="font-mono break-all">{account?.role ?? "—"}</dd>
                <dt className="text-muted-foreground">能力标识</dt>
                <dd className="font-mono break-all">
                  {capabilities.length > 0
                    ? capabilities.map((capability) => capability.capability).join("、")
                    : "未分配"}
                </dd>
                <dt className="text-muted-foreground">加入时间</dt>
                <dd>{account ? formatDateTime(account.createdAt) : "—"}</dd>
              </dl>
            </CollapsibleContent>
          </Collapsible>
        </div>
        <p className="text-sm text-muted-foreground">{scopeExplanation}</p>
      </section>

      {/* ② 上手路径（仅新账户） */}
      {showOnboarding ? (
        <Card>
          <CardHeader>
            <CardTitle>{isAdmin ? "三步接入" : "两步接入"}</CardTitle>
            <CardDescription>
              按顺序完成以下步骤，把服务接上公网并验证通话。已有数据后这里会自动换成关键指标。
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <ItemGroup>
              <OnboardingStep
                index={1}
                title="创建隧道"
                description="给线上服务一个专属公网地址（代理），或把本机服务穿透到公网（隧道）；名称与带宽即时校验。"
                to="/tunnels"
                action="去创建隧道"
                primary
              />
              <OnboardingStep
                index={2}
                title="领取 WebRTC 凭证"
                description={
                  bandwidth
                    ? `音视频通话需要临时 TURN 凭证；账号额度 ${Math.round(bandwidth.limitKbps / 1000)} Mbps，其中 TURN 预留 ${Math.round(bandwidth.turnKbps / 1000)} Mbps。`
                    : "音视频通话需要临时 TURN 凭证；在 WebRTC 页一键领取，用完即弃。"
                }
                to="/webrtc"
                action="去领取凭证"
              />
              {isAdmin ? (
                <OnboardingStep
                  index={3}
                  title="创建 API 令牌"
                  description="供脚本或 CLI 调用 Hive API；明文只在创建时显示一次，请立即保存。"
                  to="/tokens"
                  action="去创建令牌"
                />
              ) : null}
            </ItemGroup>
            <p className="text-xs text-muted-foreground">
              需要给同事开账号？可在
              <Link className="mx-1 underline underline-offset-4 hover:text-foreground" to="/orgs">
                组织成员
              </Link>
              中开通
              {subLimit !== undefined ? `（每个主账号最多 ${subLimit} 个）` : ""}。
            </p>
          </CardContent>
        </Card>
      ) : (
        /* ③ 关键指标：当前快照计数 → 普通事实行（不是历史时序，不做大字统计卡） */
        <section aria-label="关键指标" className="flex flex-col gap-3">
          <div className="flex flex-wrap items-baseline justify-between gap-2">
            <h2 className="text-sm font-medium">关键指标</h2>
            <span className="text-xs text-muted-foreground">口径：{scopeLabel}内的资源数量</span>
          </div>
          <dl className="flex flex-col sm:grid sm:grid-cols-2 sm:gap-x-8">
            {tunnelsQuery.isPending ? (
              <MetricRowSkeleton />
            ) : tunnelsQuery.isError ? (
              <MetricErrorRow title="隧道" onRetry={() => void tunnelsQuery.refetch()} />
            ) : tunnelTotal && tunnelTotal > 0 ? (
              <MetricFactRow
                title="隧道"
                icon={<GlobeIcon className="size-4" />}
                value={tunnelTotal}
                hint={
                  tunnelsActive !== undefined
                    ? `其中 ${tunnelsActive} 个生效中`
                    : "代理与隧道的统一入口"
                }
              />
            ) : null}
            {tunnelsActiveQuery.isPending ? (
              <MetricRowSkeleton titleWidth="w-20" />
            ) : tunnelsActiveQuery.isError ? (
              <MetricErrorRow
                title="生效隧道"
                onRetry={() => void tunnelsActiveQuery.refetch()}
              />
            ) : tunnelsActive && tunnelsActive > 0 ? (
              <MetricFactRow
                title="生效隧道"
                icon={<CableIcon className="size-4" />}
                value={tunnelsActive}
                hint={
                  bandwidth
                    ? `占用 ${Math.round(bandwidth.allocatedKbps / 1000)} Mbps 带宽`
                    : "公网可访问的隧道"
                }
              />
            ) : null}
            {isSub ? null : subAccounts.isPending ? (
              <MetricRowSkeleton />
            ) : subAccounts.isError ? (
              <MetricErrorRow title="组织成员" onRetry={() => void subAccounts.refetch()} />
            ) : subTotal && subTotal > 0 ? (
              <MetricFactRow
                title="组织成员"
                icon={<UsersIcon className="size-4" />}
                value={subTotal}
                hint={subLimit !== undefined ? `上限 ${subLimit} 个` : "为团队开通的账号"}
              />
            ) : null}
            {isAdmin && tokens.isPending ? (
              <MetricRowSkeleton titleWidth="w-20" />
            ) : isAdmin && tokens.isError ? (
              <MetricErrorRow title="API 令牌" onRetry={() => void tokens.refetch()} />
            ) : isAdmin && tokenTotal && tokenTotal > 0 ? (
              <MetricFactRow
                title="API 令牌"
                icon={<KeyRoundIcon className="size-4" />}
                value={tokenTotal}
                hint={all ? "个人令牌（按账号隔离）" : "供脚本与 CLI 调用 API"}
              />
            ) : null}
          </dl>
          {zeroAssets.length > 0 ? (
            <p className="text-xs text-muted-foreground">
              尚未创建：
              {zeroAssets.map((asset, index) => (
                <span key={asset.to}>
                  {index > 0 ? "、" : ""}
                  <Link className="underline underline-offset-4 hover:text-foreground" to={asset.to}>
                    {asset.label}
                  </Link>
                </span>
              ))}
              。可从右上角操作或侧栏开始。
            </p>
          ) : null}
        </section>
      )}

      <div className="grid items-start gap-4 lg:grid-cols-2">
        {/* ④ 配额与用量：无数据 = 0；取数失败 = 就地重试（不再用破折号含混） */}
        <Card>
          <CardHeader>
            <CardTitle>配额与用量</CardTitle>
            <CardDescription>
              带宽池由账号额度决定；TURN 预留可在隧道页调整，调整即时生效。
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            <QuotaRow
              label="隧道带宽（Mbps）"
              used={bandwidth ? Math.round(bandwidth.allocatedKbps / 1000) : undefined}
              limit={
                bandwidth
                  ? Math.max(0, Math.round((bandwidth.limitKbps - bandwidth.turnKbps) / 1000))
                  : undefined
              }
              isPending={tunnelBandwidth.isPending}
              isError={tunnelBandwidth.isError}
              onRetry={() => void tunnelBandwidth.refetch()}
              caption={
                bandwidth
                  ? `总额度 ${Math.round(bandwidth.limitKbps / 1000)} Mbps；TURN 预留 ${Math.round(
                      bandwidth.turnKbps / 1000,
                    )} Mbps；剩余可分配 ${Math.round(bandwidth.availableKbps / 1000)} Mbps。`
                  : options
                    ? `总额度 ${Math.round(options.accountBandwidthKbps / 1000)} Mbps；TURN 预留 ${Math.round(
                        options.turnBandwidthKbps / 1000,
                      )} Mbps。`
                    : "带宽额度来自部署配置。"
              }
            />

            <Separator />

            {isSub ? (
              <div className="flex flex-col gap-1">
                <span className="text-sm font-medium">组织成员</span>
                <p className="text-xs text-muted-foreground">组织成员不可再嵌套开通组织成员。</p>
              </div>
            ) : (
              <QuotaRow
                label="组织成员"
                used={subTotal}
                limit={subLimit}
                isPending={subAccounts.isPending}
                isError={subAccounts.isError}
                onRetry={() => void subAccounts.refetch()}
                caption={`每个主账号最多开通 ${subLimit ?? "—"} 个组织成员。`}
              />
            )}
          </CardContent>
        </Card>

        {/* ⑤ 最近活动：人话摘要，每条可点进审计日志 */}
        <Card>
          <CardHeader>
            <CardTitle>最近活动</CardTitle>
            <CardDescription>
              {isAdmin ? "全站关键操作记录；点击任意一条查看完整审计日志。" : "你账号的关键操作记录。"}
            </CardDescription>
            {isAdmin ? (
              <CardAction>
                <Button variant="ghost" size="sm" render={<Link to="/audit" />} nativeButton={false}>
                  查看审计日志
                </Button>
              </CardAction>
            ) : null}
          </CardHeader>
          <CardContent>
            {recent.isPending ? (
              <div className="flex flex-col gap-2" aria-label="最近活动加载中">
                {Array.from({ length: 3 }, (_, index) => (
                  <Skeleton key={index} className="h-12 w-full" />
                ))}
              </div>
            ) : recent.isError && recentError ? (
              <ErrorState
                title="最近活动暂时无法加载"
                message={recentError.message}
                hint={recentError.hint}
                code={recentError.code}
                onRetry={() => void recent.refetch()}
              />
            ) : recentItems.length === 0 ? (
              <Empty className="border">
                <EmptyHeader>
                  <EmptyMedia variant="icon">
                    <ScrollTextIcon />
                  </EmptyMedia>
                  <EmptyTitle>暂无活动记录</EmptyTitle>
                  <EmptyDescription>关键操作会记录在审计日志里。</EmptyDescription>
                </EmptyHeader>
              </Empty>
            ) : (
              <ItemGroup>
                {recentItems.map((event) => {
                  const summary = auditSummary(event);
                  return (
                    <div role="listitem" key={event.id}>
                      <Item
                        variant="outline"
                        size="sm"
                        {...(isAdmin ? { render: <Link to="/audit" /> } : {})}
                        className="hover:bg-muted/50"
                      >
                        <ItemMedia variant="icon">
                          <ScrollTextIcon className="text-muted-foreground" />
                        </ItemMedia>
                        <ItemContent>
                          <ItemTitle>
                            <Badge variant={auditTypeTone(event.type)}>
                              {auditTypeLabel(event.type)}
                            </Badge>
                            {summary !== "—" ? (
                              <span className="truncate text-muted-foreground">{summary}</span>
                            ) : null}
                          </ItemTitle>
                          <ItemDescription>
                            {formatDateTime(event.createdAt)}
                            {" · "}
                            {event.actor?.username ?? "系统"}
                          </ItemDescription>
                        </ItemContent>
                        <ItemActions>
                          <ChevronRightIcon className="text-muted-foreground" aria-hidden="true" />
                        </ItemActions>
                      </Item>
                    </div>
                  );
                })}
              </ItemGroup>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
