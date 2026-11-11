// FDE2E Hive web —— 整块错误态（design §6/§8「错误分型」；tasks W2.1 的 ErrorState block 变体）
//
// 与 `error-state.tsx` 的分工（二者都保留，不合并）：
// - `ErrorState`：**行内/表单级**提示（官方 Alert，role=alert），放在页面局部；
// - `ErrorBlock`：**内容区整块替换**（大标题 + 影响面 + 主操作 + 技术详情折叠），
//   用于 `/tunnels` 的 TunnelsErrorState、`/audit` 的 AuditErrorState 等「整页读不出数据」。
// 之所以独立成件而不是给 ErrorState 加 variant：两者结构与语义不同（Alert vs Empty 大块），
// 硬塞一个 variant 会让基座件承担两套几何。
//
// 分型仍走 `lib/errors.ts::errorInfo()` 单源（E_* / 401/403/404/409/429/5xx/网络），
// 页面只负责覆盖标题/影响面/动作。原始错误码与原始信息只进「技术详情」折叠区。
import type * as React from "react";
import { ChevronDownIcon, CloudOffIcon, RefreshCcwIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { errorInfo } from "@/lib/errors";
import { cn } from "@/lib/utils";

export type ErrorBlockProps = {
  /** 原始错误：用于 errorInfo 分型与「技术详情」里的原始信息。 */
  error?: unknown;
  /** 图标（默认 CloudOffIcon）；403 类可换 ShieldAlertIcon。 */
  icon?: React.ReactNode;
  /** 覆盖分型标题（如「通道服务暂时不可用」）。 */
  title?: React.ReactNode;
  /** 覆盖原因/影响面（分型 hint 仍可作为补充）。 */
  message?: React.ReactNode;
  /** 覆盖建议动作；`null` 表示显式不显示（不传则用分型的 hint）。 */
  hint?: React.ReactNode | null;
  /** 主/次操作区（Button 组合）；不传且给了 onRetry 时渲染默认「重试」。 */
  actions?: React.ReactNode;
  onRetry?: () => void;
  retryLabel?: string;
  /** 覆盖错误码（一般由 error 推导，无需显式传）。 */
  code?: string | null;
  /** 附加技术详情（请求路径、上游响应等），只进折叠区。 */
  details?: React.ReactNode;
  className?: string;
};

/**
 * 整块错误态：人话标题 + 原因/影响面 + 操作 + 技术详情折叠。
 * 「技术详情」默认收起——原始错误码/异常信息不占一级版面。
 */
export function ErrorBlock({
  error,
  icon,
  title,
  message,
  hint,
  actions,
  onRetry,
  retryLabel = "重试",
  code,
  details,
  className,
}: ErrorBlockProps) {
  const info = error === undefined || error === null ? null : errorInfo(error);
  const resolvedTitle = title ?? info?.title ?? "加载失败";
  const resolvedMessage = message ?? info?.message ?? "请求失败，请稍后重试。";
  const resolvedHint = hint === null ? null : (hint ?? info?.hint ?? null);
  const resolvedCode = code ?? info?.code ?? null;
  const rawMessage = error instanceof Error ? error.message : null;
  const hasDetails = Boolean(resolvedCode || rawMessage || details);

  const resolvedActions =
    actions ??
    (onRetry ? (
      <Button onClick={onRetry}>
        <RefreshCcwIcon data-icon="inline-start" />
        {retryLabel}
      </Button>
    ) : null);

  return (
    <div
      role="alert"
      data-slot="error-block"
      className={cn("flex flex-col gap-4 rounded-xl border border-dashed p-6", className)}
    >
      <Empty className="border-0 p-0">
        <EmptyHeader>
          <EmptyMedia variant="icon">{icon ?? <CloudOffIcon />}</EmptyMedia>
          <EmptyTitle className="text-lg">{resolvedTitle}</EmptyTitle>
          <EmptyDescription>{resolvedMessage}</EmptyDescription>
          {resolvedHint ? <p className="text-sm text-muted-foreground">{resolvedHint}</p> : null}
        </EmptyHeader>
        {resolvedActions ? (
          <EmptyContent>
            <div className="flex flex-wrap items-center justify-center gap-2">{resolvedActions}</div>
          </EmptyContent>
        ) : null}
      </Empty>

      {hasDetails ? (
        <div className="flex flex-col gap-2 border-t pt-3 text-xs text-muted-foreground">
          <Collapsible>
            <CollapsibleTrigger className="inline-flex items-center gap-1 underline-offset-4 hover:underline">
              技术详情
              <ChevronDownIcon className="size-3 transition-transform data-[panel-open]:rotate-180" />
            </CollapsibleTrigger>
            <CollapsibleContent className="mt-1 flex flex-col gap-1 font-mono">
              {resolvedCode ? <span>错误码：{resolvedCode}</span> : null}
              {rawMessage ? <span className="break-all">原始信息：{rawMessage}</span> : null}
              {details}
            </CollapsibleContent>
          </Collapsible>
        </div>
      ) : null}
    </div>
  );
}
