// FDE2E Hive web —— Token API 启用概览（真实列表数据计算的 KPI + 双入口叙事）
//
// 两种启用方式共用同一套设备席位与配置模板：
//   - 企业成员账号：成员用 FDE2E 账号密码直接登录（无授权码明文）
//   - 访客授权码：TK 码登录并绑定设备
// 数值只来自 /api/token-api/members 与 /api/token-api/codes；任一失败显示不可用，
// 双侧失败/无权限时整体隐藏（面板自己渲染错误/权限态），绝不编造数字。
import type * as React from "react";
import { ArrowRightIcon, KeySquareIcon, UserRoundIcon } from "lucide-react";

import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import type { TokenAPICode } from "@/lib/api";

import { useTokenApiCodes, useTokenApiMembers } from "./token-api-hooks";
import type { TokenApiTab } from "./token-api-model";

function countOnline(items: readonly TokenAPICode[]): number {
  return items.reduce((sum, item) => sum + (item.onlineCount || 0), 0);
}

function countActive(items: readonly TokenAPICode[]): number {
  return items.filter((item) => item.status === "active").length;
}

function countDevices(items: readonly TokenAPICode[]): number {
  return items.reduce((sum, item) => sum + (item.deviceCount || 0), 0);
}

function countSeats(items: readonly TokenAPICode[]): number {
  return items.reduce((sum, item) => sum + (item.maxDevices || 0), 0);
}

function OverviewEntry({
  active,
  icon,
  title,
  description,
  metricLabel,
  metricValue,
  detail,
  actionLabel,
  loading,
  error,
  onClick,
}: {
  active: boolean;
  icon: React.ReactNode;
  title: string;
  description: string;
  metricLabel: string;
  metricValue: number | null;
  detail: string | null;
  actionLabel: string;
  loading: boolean;
  error: boolean;
  onClick: () => void;
}) {
  return (
    <button
      type="button"
      onClick={onClick}
      aria-pressed={active}
      data-active={active ? "true" : undefined}
      className="group/entry flex w-full min-w-0 flex-col gap-3 rounded-none p-4 text-left transition-colors outline-none hover:bg-muted/40 focus-visible:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring focus-visible:ring-inset md:p-5"
    >
      <span className="flex items-start gap-3">
        <span
          aria-hidden="true"
          className="flex size-10 shrink-0 items-center justify-center rounded-lg bg-muted text-foreground"
        >
          {icon}
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-1">
          <span className="text-sm font-medium break-words text-foreground">{title}</span>
          <span className="text-sm break-words text-muted-foreground">{description}</span>
        </span>
      </span>

      <span className="flex flex-wrap items-baseline justify-between gap-x-4 gap-y-2">
        <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-0.5">
          {loading ? (
            <Skeleton className="h-4 w-32" />
          ) : error || metricValue === null ? (
            <span className="text-sm text-muted-foreground">暂时无法加载</span>
          ) : (
            <>
              <span className="text-sm font-medium tabular-nums text-foreground">
                {metricValue}
              </span>
              <span className="text-xs text-muted-foreground">{metricLabel}</span>
            </>
          )}
          {!loading && !error && detail ? (
            <span className="text-xs text-muted-foreground tabular-nums">{detail}</span>
          ) : null}
        </span>
        <span className="inline-flex items-center gap-1 text-sm font-medium text-foreground">
          {actionLabel}
          <ArrowRightIcon
            aria-hidden="true"
            className="size-3.5 transition-transform group-hover/entry:translate-x-0.5"
          />
        </span>
      </span>
    </button>
  );
}

export function TokenApiOverview({
  activeTab,
  onSelectTab,
}: {
  activeTab: TokenApiTab;
  onSelectTab: (tab: TokenApiTab) => void;
}) {
  const membersQuery = useTokenApiMembers();
  const codesQuery = useTokenApiCodes();

  const members = membersQuery.data?.items ?? [];
  const codes = codesQuery.data?.items ?? [];
  const membersPending = membersQuery.isPending && !membersQuery.data;
  const codesPending = codesQuery.isPending && !codesQuery.data;
  const membersError = membersQuery.isError;
  const codesError = codesQuery.isError;

  // 双侧都失败（含权限不足）：整体隐藏，由各 Tab 面板展示错误/权限态。
  if (membersError && codesError) return null;

  const bothLoaded = membersQuery.data !== undefined && codesQuery.data !== undefined;
  const onlineTotal = countOnline(members) + countOnline(codes);
  const seatsUsed = countDevices(members) + countDevices(codes);
  const seatsTotal = countSeats(members) + countSeats(codes);

  return (
    <Card className="@container min-w-0 overflow-hidden" data-slot="token-api-overview">
      <CardHeader className="border-b">
        <div className="flex flex-wrap items-center justify-between gap-2">
          <CardTitle role="heading" aria-level={2} className="text-sm">
            启用概览
          </CardTitle>
          {bothLoaded ? (
            <p className="text-xs text-muted-foreground tabular-nums">
              {`在线设备 ${onlineTotal} 台 · 已用席位 ${seatsUsed}/${seatsTotal}`}
            </p>
          ) : membersPending || codesPending ? (
            <Skeleton className="h-4 w-40" />
          ) : (
            <p className="text-xs text-muted-foreground">部分数据暂时无法加载</p>
          )}
        </div>
      </CardHeader>
      <CardContent className="p-0">
        <div className="grid @3xl:grid-cols-2">
          <OverviewEntry
            active={activeTab === "members"}
            icon={<UserRoundIcon className="size-5" />}
            title="企业成员账号"
            description="成员使用 Hive 用户名与密码直接登录，无需访客授权码。"
            metricLabel="个有效成员账号"
            metricValue={membersError ? null : countActive(members)}
            detail={membersError ? null : `共 ${members.length} 个 · 在线 ${countOnline(members)} 台`}
            actionLabel="管理成员账号"
            loading={membersPending}
            error={membersError}
            onClick={() => onSelectTab("members")}
          />
          <div className="border-t @3xl:border-t-0 @3xl:border-l">
            <OverviewEntry
              active={activeTab === "codes"}
              icon={<KeySquareIcon className="size-5" />}
              title="访客授权码"
              description="访客使用 TK 授权码登录并绑定设备席位，可按需查看与复制明文。"
              metricLabel="个有效授权码"
              metricValue={codesError ? null : countActive(codes)}
              detail={codesError ? null : `共 ${codes.length} 个 · 在线 ${countOnline(codes)} 台`}
              actionLabel="管理授权码"
              loading={codesPending}
              error={codesError}
              onClick={() => onSelectTab("codes")}
            />
          </div>
        </div>
      </CardContent>
    </Card>
  );
}
