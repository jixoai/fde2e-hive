// FDE2E Hive web —— 收款模块共用状态与小组件
//
// 五态契约（加载/空/错/权限不足/成功）在各页显式实现；本文件只收公共件：
// - PayEntryGate：进入 /pay 的入口能力门（pay:read 或分配派生的 pay.app:*）；
// - PayForbidden / PayPanelError / PayLoadingCards：权限态、错误态、卡片骨架；
// - AmountTriple：金额三栏（原价/应付/实收）+ 来源标注；
// - 角色/能力判定小工具（页面与动作按钮共用）。
// 材质与颜色只用语义令牌；图标只用 lucide 单色；不硬编码颜色。
import type * as React from "react";
import { ShieldAlertIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { CapabilityDenied, useCapabilities } from "@/lib/capability-gate";
import { errorInfo } from "@/lib/errors";
import type { PayRole } from "@/lib/pay-api";
import { formatCents, PAY_BASIS, type PayStatusMeta } from "@/routes/pay/pay-format";

/** 进入收款模块的入口能力：全局 pay:read 或任一应用分配派生 pay.app:*。 */
export function PayEntryGate({ children }: { children: React.ReactNode }) {
  const { can, isLoading } = useCapabilities();
  if (isLoading) {
    return (
      <div className="flex flex-col gap-3" role="status" aria-label="权限校验中">
        <Skeleton className="h-8 w-48" />
        <Skeleton className="h-24 w-full rounded-lg" />
      </div>
    );
  }
  if (can("pay:read") || can("pay.app:*")) return <>{children}</>;
  return (
    <CapabilityDenied
      need="pay:read"
      title="当前账号没有收款权限"
      description="进入收款模块需要「查看收款」能力，或被分配到某个收款应用；请联系管理员为你的账号开通。"
    />
  );
}

/** 接口 403：权限不足态（页面级兜底，与入口门同口径）。 */
export function PayForbidden({ description }: { description?: React.ReactNode }) {
  return (
    <EmptyState
      icon={<ShieldAlertIcon />}
      title="权限不足"
      description={
        description ??
        "当前账号没有执行此操作的权限；收款按能力与应用角色开放，请联系管理员确认授权。"
      }
    />
  );
}

export function isPayForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

/** 页面级错误块：人话标题 + 原因 + 技术详情（错误码）+ 重试。 */
export function PayPanelError({
  title,
  error,
  onRetry,
}: {
  title: string;
  error: unknown;
  onRetry: () => void;
}) {
  const info = errorInfo(error);
  return (
    <ErrorState
      title={title}
      message={info.message}
      hint={info.hint}
      code={info.code}
      onRetry={onRetry}
    />
  );
}

/** 卡片列表骨架（与内容同形的占位）。 */
export function PayCardsSkeleton({ label, count = 3 }: { label: string; count?: number }) {
  return (
    <div role="status" aria-label={label} className="flex flex-col gap-3">
      {Array.from({ length: count }).map((_, index) => (
        <Skeleton key={index} className="h-24 w-full rounded-lg" />
      ))}
    </div>
  );
}

/** 状态徽章：未知态回退「未知状态」并保留原文 title。 */
export function PayStatusBadge({
  meta,
  raw,
}: {
  meta: PayStatusMeta;
  raw?: string;
}) {
  return (
    <StatusBadge
      tone={meta.tone}
      label={meta.label}
      description={meta.description ?? raw}
    />
  );
}

/** 金额三栏：实收 / 应付 / 原价，附来源（basis）标注。 */
export function AmountTriple({
  requestedCents,
  payableCents,
  receivedCents,
  basis,
  compact = false,
}: {
  requestedCents: number;
  payableCents: number;
  receivedCents?: number | null;
  basis?: string | null;
  compact?: boolean;
}) {
  const basisMeta =
    basis && basis in PAY_BASIS ? PAY_BASIS[basis as keyof typeof PAY_BASIS] : null;
  const showBasis = basisMeta !== null && !(basis === "NONE" && receivedCents == null);
  return (
    <div className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 whitespace-nowrap">
      <span className={compact ? "text-sm tabular-nums" : "text-base font-medium tabular-nums"}>
        {receivedCents == null ? "实收 —" : `实收 ${formatCents(receivedCents)}`}
      </span>
      <span className="text-xs text-muted-foreground tabular-nums">
        应付 {formatCents(payableCents)}
      </span>
      <span className="text-xs text-muted-foreground tabular-nums">
        原价 {formatCents(requestedCents)}
      </span>
      {showBasis && basisMeta ? (
        <StatusBadge tone={basisMeta.tone} label={basisMeta.label} description={basisMeta.description} />
      ) : basis && !basisMeta ? (
        <StatusBadge tone="neutral" label={basis} description={`来源：${basis}`} />
      ) : null}
    </div>
  );
}

const ROLE_RANK: Record<string, number> = { read: 1, operate: 2, manage: 3 };

/** 应用角色至少达到要求（owner/admin 由后端投影为 manage）。 */
export function roleAtLeast(role: string | null | undefined, required: PayRole): boolean {
  return (ROLE_RANK[role ?? ""] ?? 0) >= (ROLE_RANK[required] ?? 0);
}

/**
 * 页面动作是否可用：全局能力（pay:operate/pay:reconcile/pay:secrets）或应用分配角色
 * （myRole 达到要求）二者满足其一。服务端按同一规则二次校验。
 */
export function canOperateWithRole(can: (need: string) => boolean, myRole?: string | null): boolean {
  return can("pay:operate") || roleAtLeast(myRole, "operate");
}

export function canManageWithRole(can: (need: string) => boolean, myRole?: string | null): boolean {
  return can("pay:operate") || roleAtLeast(myRole, "manage");
}

/** 触控面 class 组合（移动端 ≥44px；按钮/链接/选择器共用）。 */
export function payTouch(base?: string): string {
  return base ? `${PAY_TOUCH_BUTTON} ${base}` : PAY_TOUCH_BUTTON;
}

/** 生成幂等操作号（reconcile / reverse 用）；无 crypto.randomUUID 时退化为时间随机串。 */
export function newOperationId(prefix = "ui"): string {
  if (typeof crypto !== "undefined" && typeof crypto.randomUUID === "function") {
    return `${prefix}-${crypto.randomUUID()}`;
  }
  return `${prefix}-${Date.now().toString(36)}-${Math.random().toString(36).slice(2, 10)}`;
}

/** 提交按钮/链接触控面（移动端 ≥44px）。 */
export const PAY_TOUCH_BUTTON = "max-md:min-h-11 pointer-coarse:min-h-11";
export const PAY_TOUCH_LINK = "max-md:min-h-11 pointer-coarse:min-h-11 max-md:inline-flex max-md:items-center";
export const PAY_TOUCH_ICON = "max-md:size-11 pointer-coarse:size-11";

/** 表格统一外壳：圆角描边 + 表头弱底 + 横向滚动收敛在表内（tokens 页同款）。 */
export const PAY_TABLE_WRAP = "overflow-hidden rounded-lg border";
export const PAY_TABLE_TH = "bg-muted";
export const PAY_TABLE_SECONDARY = "max-lg:hidden";
