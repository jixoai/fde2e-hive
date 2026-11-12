// FDE2E Hive web —— 错误监控页共享语汇（状态/计数/静默周期/代码块）
//
// 只放「四屏共用且必须一致」的映射与展示件；页面自身不重写三元与颜色类。
// 状态色调走 `StatusBadge`（语义令牌），不自造徽章；堆栈/DSN 一律等宽原文，
// 不做假 Markdown 高亮（上游 `stacktraceMd` 是服务端渲染文本，前端只承载）。
import type * as React from "react";
import { EyeOffIcon, GitBranchIcon, ShieldCheckIcon } from "lucide-react";

import { StatusBadge } from "@/components/blocks/status-badge";
import type { BugsinkIssue, BugsinkMutePeriod } from "@/lib/bugsink-api";
import type { StatusTone } from "@/lib/status";
import { cn } from "@/lib/utils";

/** 计数展示：千分位；null/负数不猜，回退 0 由调用方决定。 */
export function formatCount(value: number): string {
  return new Intl.NumberFormat("zh-CN").format(value);
}

export type IssueStateMeta = {
  tone: StatusTone;
  label: string;
  description: string;
};

/** issue 的一个人话状态（静默优先于解决：静默中的已解决 issue 仍在静默期内）。 */
export function issueStateMeta(issue: BugsinkIssue): IssueStateMeta {
  if (issue.isMuted) {
    return {
      tone: "info",
      label: "已静默",
      description: issue.unmuteAfter
        ? `静默至 ${issue.unmuteAfter}，到期自动恢复通知。`
        : "已静默，不再触发通知。",
    };
  }
  if (issue.isResolved) {
    return {
      tone: "success",
      label: "已解决",
      description: issue.isResolvedByNextRelease
        ? "由下一个 release 解决：之后的新事件会重新打开该问题。"
        : issue.isResolvedUnconditionally
          ? "已无条件标记解决。"
          : "已标记解决。",
    };
  }
  return {
    tone: "warning",
    label: "未处理",
    description: "仍有新事件归入此问题，需要分诊。",
  };
}

export function IssueStateBadge({ issue }: { issue: BugsinkIssue }) {
  const meta = issueStateMeta(issue);
  return (
    <StatusBadge
      tone={meta.tone}
      label={meta.label}
      description={meta.description}
      icon={issue.isMuted ? <EyeOffIcon /> : undefined}
    />
  );
}

/** 最近出现过的 release（空串表示未标注版本）。 */
export function latestRelease(issue: BugsinkIssue): string {
  for (let index = issue.eventsAt.length - 1; index >= 0; index -= 1) {
    const value = issue.eventsAt[index];
    if (value) return value;
  }
  return "";
}

/** 修复版本标记（fixedAt 取最近一条）。 */
export function fixedRelease(issue: BugsinkIssue): string {
  for (let index = issue.fixedAt.length - 1; index >= 0; index -= 1) {
    const value = issue.fixedAt[index];
    if (value) return value;
  }
  return "";
}

export function ReleaseBadge({ issue }: { issue: BugsinkIssue }) {
  const fixed = fixedRelease(issue);
  if (fixed) {
    return (
      <StatusBadge
        tone="success"
        label={fixed}
        description={`已标记在 ${fixed} 修复。`}
        icon={<ShieldCheckIcon />}
      />
    );
  }
  const release = latestRelease(issue);
  if (!release) {
    return <span className="text-xs text-muted-foreground">未标注版本</span>;
  }
  return (
    <StatusBadge
      tone="neutral"
      label={release}
      description="最近一次出现该异常的 release。"
      icon={<GitBranchIcon />}
    />
  );
}

/** 项目可见性 → 人话（上游枚举未知时回退原文，不假装认识）。 */
export function visibilityLabel(visibility: string): string {
  switch (visibility) {
    case "public":
      return "公开";
    case "private":
      return "私有";
    case "team":
      return "团队可见";
    default:
      return visibility || "未标注";
  }
}

/** 批量选择上限（BFF `POST /issues/batch` 限 1–50 条）。 */
export const BUGSINK_BATCH_LIMIT = 50;

/** 静默周期（与处置菜单、批量菜单同源；periodName 对齐上游 Django 周期单位）。 */
export const MUTE_PERIOD_OPTIONS: ReadonlyArray<{
  id: string;
  label: string;
  period: BugsinkMutePeriod;
}> = [
  { id: "1d", label: "静默 1 天", period: { periodName: "day", nrOfPeriods: 1 } },
  { id: "1w", label: "静默 1 周", period: { periodName: "week", nrOfPeriods: 1 } },
  { id: "1m", label: "静默 1 个月", period: { periodName: "month", nrOfPeriods: 1 } },
  { id: "3m", label: "静默 3 个月", period: { periodName: "month", nrOfPeriods: 3 } },
];

/** 等宽原文块（堆栈 / 事件数据 / DSN）：内容逐字，不做 Markdown 渲染。 */
export function PlainTextBlock({
  children,
  className,
  maxHeight = "none",
}: {
  children: React.ReactNode;
  className?: string;
  maxHeight?: "none" | "sm" | "md";
}) {
  return (
    <pre
      data-slot="bugsink-plain-text"
      className={cn(
        "overflow-auto rounded-lg bg-muted/50 p-3 font-mono text-xs leading-relaxed break-words whitespace-pre-wrap text-foreground",
        maxHeight === "sm" && "max-h-72",
        maxHeight === "md" && "max-h-[28rem]",
        className,
      )}
    >
      {children}
    </pre>
  );
}

/** 空数据占位（局部小节，不是整页五态）：只用于「字段级无值」。 */
export function MissingValue() {
  return <span className="text-muted-foreground">—</span>;
}
