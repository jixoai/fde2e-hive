// FDE2E Hive web —— 能力门（design §6 `CapabilityGate` / tasks B8、W2.2）
//
// 前端的条件渲染**只认能力集**，不枚举身份（禁止 `role === "admin"` / `kind === "sub"`
// 式分支）：/api/auth/me 下发 `capabilities[]`，页面用 `can("domains:write")` 或
// `<CapabilityGate need=...>` 决定「动作是否可用」。匿名/钥匙/未来授权等级都只是
// 「能力集不同的 Provider 实例」（主仓 AGENTS.md「前端能力门＝Provider 模式」）。
//
// 与 lib/scope.tsx 的关系（不冲突、不替代，本批不改 scope.tsx）：
// - scope 是**导航维度**（我的资产 / 全站），语义是「看谁的数据」，由顶栏作用域切换器
//   唯一控制；其 `isAdmin` 是壳层传参（role 派生），用于「是否允许切换全站」。
// - capability 是**动作级授权**，语义是「能不能做这件事」（写域名、发令牌、读全站审计…）。
// - 两者数据源不同；A2 可先在动作点接本件。后续若后端把 admin 能力也下发到 capabilities，
//   再把壳层 isAdmin 改为 `can("admin:*")` 属于单独 change，不在本次共享契约内。
//
// 失败关闭（fail closed）：能力过期时间非法（无法解析）视为不可用；`/me` 未就绪或未登录
// 也视为不可用。`isLoading` 期间渲染 `pendingFallback`（默认 null），避免「权限不足」闪烁。
import { useCallback, useMemo } from "react";
import type * as React from "react";
import { ShieldAlertIcon } from "lucide-react";

import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import type { Capability } from "@/lib/api";
import { capabilityLabel } from "@/lib/capability-labels";
import { useMe } from "@/lib/hooks";
import { cn } from "@/lib/utils";

/** 单个能力标识，或多个能力（数组＝**全部满足**，AND 语义）。 */
export type CapabilityNeed = string | readonly string[];

export type UseCapabilitiesResult = {
  /** 原始能力列表（含过期项；展示用途请按 `can` 过滤）。 */
  capabilities: Capability[];
  /** 是否具备所需能力；空数组视为 true（没有要求）。 */
  can: (need: CapabilityNeed) => boolean;
  /** /me 尚未返回（首屏骨架期）；失败/未登录时为 false。 */
  isLoading: boolean;
};

function normalizeNeed(need: CapabilityNeed): string[] {
  return typeof need === "string" ? [need] : [...need];
}

/**
 * 单个能力是否满足：精确匹配，或以 `:*` 结尾的前缀通配（如 `pay.app:*`
 * 匹配任一 `pay.app:<appid>:<role>` 派生摘要）。通配只在能力集内匹配，不跨族。
 */
function capabilityMatches(active: ReadonlySet<string>, required: string): boolean {
  if (active.has(required)) return true;
  if (required.endsWith(":*")) {
    const prefix = required.slice(0, -1);
    for (const capability of active) {
      if (capability.startsWith(prefix)) return true;
    }
  }
  return false;
}

/** 能力是否当前生效：无过期时间＝永久；过期时间非法＝失败关闭。 */
function isCapabilityActive(capability: Capability, now: number): boolean {
  if (!capability.expiresAt) return true;
  const expiresAt = new Date(capability.expiresAt).getTime();
  if (Number.isNaN(expiresAt)) return false;
  return expiresAt > now;
}

/** 当前会话的能力集与判定函数（数据源：`useMe()` → `/api/auth/me`）。 */
export function useCapabilities(): UseCapabilitiesResult {
  const me = useMe();
  const capabilities = useMemo(() => me.data?.capabilities ?? [], [me.data]);

  const can = useCallback(
    (need: CapabilityNeed): boolean => {
      const required = normalizeNeed(need);
      if (required.length === 0) return true;
      const now = Date.now();
      const active = new Set(
        capabilities
          .filter((capability) => isCapabilityActive(capability, now))
          .map((capability) => capability.capability),
      );
      return required.every((capability) => capabilityMatches(active, capability));
    },
    [capabilities],
  );

  return { capabilities, can, isLoading: me.isPending };
}

export type CapabilityDeniedProps = {
  need: CapabilityNeed;
  title?: React.ReactNode;
  /** 覆盖默认说明；默认写清「缺哪项能力 + 找谁开通」。 */
  description?: React.ReactNode;
  /** 可选申请动作（如「复制申请说明」「联系管理员」链接）。 */
  action?: React.ReactNode;
  className?: string;
};

/**
 * 「权限不足」默认态：说明缺哪项能力 + 申请路径。只讲能力，不讲角色。
 * 能力名走 `lib/capability-labels`（与账户页/令牌作用域同源），未知标识回退原文。
 */
export function CapabilityDenied({
  need,
  title = "权限不足",
  description,
  action,
  className,
}: CapabilityDeniedProps) {
  const labels = normalizeNeed(need)
    .map((capability) => capabilityLabel(capability))
    .join("、");

  return (
    <Empty data-slot="capability-denied" className={cn("border", className)}>
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <ShieldAlertIcon />
        </EmptyMedia>
        <EmptyTitle>{title}</EmptyTitle>
        <EmptyDescription>
          {description ??
            `此操作需要「${labels}」能力；请联系管理员为你的账号开通后重试。`}
        </EmptyDescription>
      </EmptyHeader>
      {action ? <EmptyContent>{action}</EmptyContent> : null}
    </Empty>
  );
}

export type CapabilityGateProps = {
  /** 所需能力（数组＝全部满足）。 */
  need: CapabilityNeed;
  /** 有能力时渲染的内容。 */
  children: React.ReactNode;
  /** 无能力时的替代内容；默认 `<CapabilityDenied need={need} />`。 */
  fallback?: React.ReactNode;
  /** /me 加载中的占位（默认 null：不闪「权限不足」）。 */
  pendingFallback?: React.ReactNode;
};

/**
 * 能力门：有 `need` 能力渲染 children，否则渲染 fallback。
 * 典型用法：`<CapabilityGate need="domains:write"><Button>申请域名</Button></CapabilityGate>`
 * 或表格行内只对可写用户显示「吊销」动作。
 */
export function CapabilityGate({
  need,
  children,
  fallback,
  pendingFallback = null,
}: CapabilityGateProps) {
  const { can, isLoading } = useCapabilities();
  if (isLoading) return <>{pendingFallback}</>;
  if (!can(need)) return <>{fallback ?? <CapabilityDenied need={need} />}</>;
  return <>{children}</>;
}
