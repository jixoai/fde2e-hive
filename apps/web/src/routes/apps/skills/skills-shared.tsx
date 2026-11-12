// FDE2E Hive web —— 技能库五屏共用展示件
//
// 只做「官方件组合 + 语义令牌」：状态徽章走 StatusBadge/status.ts 单源，
// 卡片/表格/空态/错误态全部复用 blocks 与 shadcn 底座；不新增材质、不硬编码颜色。
import type * as React from "react";
import { AlertTriangleIcon, PackageIcon, RefreshCcwIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorBlock } from "@/components/blocks/error-block";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button } from "@/components/ui/button";
import { Card, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import {
  deliveryClassLabel,
  effectiveSkillState,
  scanMeta,
  skillsErrorInfo,
  type SkillCard,
  type SkillExec,
} from "@/lib/skills-api";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

/** 技能生命周期徽章：已撤回优先于上游 state（不得显示为「已发布」）。 */
export function SkillStateBadge({ card }: { card: Pick<SkillCard, "state" | "revokedAt"> }) {
  const meta = toneFor("skill", effectiveSkillState(card));
  return <StatusBadge tone={meta.tone} label={meta.label} description={meta.description} />;
}

/** 扫描门结论徽章（exec.scanned.status）。 */
export function ScanStatusBadge({ exec }: { exec: SkillExec | null | undefined }) {
  const meta = scanMeta(exec?.scanned);
  return <StatusBadge tone={meta.tone} label={meta.label} />;
}

/** 投递方式徽章（T1 订阅同步 / T2 按需注入）。 */
export function DeliveryBadge({ value }: { value: string | null | undefined }) {
  return <StatusBadge tone="neutral" label={deliveryClassLabel(value)} />;
}

/** 指标卡（数字 + 口径 + 单位；禁止孤立数字）。 */
export function MetricCard({
  label,
  value,
  meta,
  tone = "default",
}: {
  label: string;
  value: React.ReactNode;
  meta: React.ReactNode;
  tone?: "default" | "warning";
}) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardDescription>{label}</CardDescription>
        <CardTitle
          className={cn(
            "text-2xl tabular-nums",
            tone === "warning" ? "text-[var(--color-warning-soft-foreground)]" : undefined,
          )}
        >
          {value}
        </CardTitle>
      </CardHeader>
      <p className="px-(--card-spacing) text-xs text-muted-foreground">{meta}</p>
    </Card>
  );
}

/** 键值行（详情元数据/网络节点）：窄屏两行，宽屏同一行，值可断行。 */
export function MetaRow({ label, children }: { label: string; children: React.ReactNode }) {
  return (
    <div className="flex flex-col gap-0.5 sm:flex-row sm:items-baseline sm:gap-3">
      <dt className="shrink-0 text-xs text-muted-foreground sm:w-24">{label}</dt>
      <dd className="min-w-0 text-sm break-words">{children}</dd>
    </div>
  );
}

/** 局部取数失败：整块人话错误 + 重试（应用错误码经 skillsErrorInfo 分型）。 */
export function SkillsErrorBlock({
  error,
  onRetry,
  title,
  message,
  actions,
}: {
  error: unknown;
  onRetry?: () => void;
  title?: React.ReactNode;
  message?: React.ReactNode;
  actions?: React.ReactNode;
}) {
  const info = skillsErrorInfo(error);
  return (
    <ErrorBlock
      error={error}
      title={title ?? info.title}
      message={message ?? info.message}
      hint={info.hint}
      onRetry={actions ? undefined : onRetry}
      actions={actions}
      code={info.code}
    />
  );
}

/** 目录首屏骨架：与卡片网格同形（3 列 / 390 单列），高度≈真实卡。 */
export function CatalogSkeleton({ rows = 9 }: { rows?: number }) {
  return (
    <div
      className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3"
      role="status"
      aria-label="技能目录加载中"
    >
      {Array.from({ length: rows }, (_, index) => (
        <div key={index} className="flex flex-col gap-3 rounded-xl bg-card p-4">
          <div className="flex items-center justify-between gap-2">
            <Skeleton className="size-8 rounded-lg" />
            <Skeleton className="h-5 w-16" />
          </div>
          <Skeleton className="h-4 w-3/4" />
          <Skeleton className="h-4 w-full" />
          <Skeleton className="h-4 w-2/3" />
          <div className="flex items-center justify-between gap-2">
            <Skeleton className="h-5 w-24" />
            <Skeleton className="h-4 w-16" />
          </div>
        </div>
      ))}
    </div>
  );
}

/** 文件树/正文骨架行。 */
export function LinesSkeleton({ rows = 6 }: { rows?: number }) {
  return (
    <div className="flex flex-col gap-2" role="status" aria-label="内容加载中">
      {Array.from({ length: rows }, (_, index) => (
        <Skeleton key={index} className={index % 4 === 3 ? "h-4 w-1/2" : "h-4 w-full"} />
      ))}
    </div>
  );
}

/** 「需申请文件浏览能力」态：不空白、不假装空目录。 */
export function FilesCredentialNotice({ message }: { message?: string }) {
  return (
    <EmptyState
      icon={<PackageIcon />}
      title="需申请文件浏览能力"
      description={
        message ??
        "Hive 持有的技能库凭据缺少文件读取能力，因此无法列出该技能的文件树。技能正文与元数据不受影响；请联系管理员为这条连接补充文件读取凭据。"
      }
    />
  );
}

/** 只读说明条（使用协议 Alert 的形态，不额外造容器）。 */
export function ReadonlyNote({ children }: { children: React.ReactNode }) {
  return (
    <p className="flex items-start gap-2 rounded-lg bg-muted/40 px-3 py-2 text-xs text-muted-foreground">
      <AlertTriangleIcon className="mt-0.5 size-3.5 shrink-0" aria-hidden />
      <span>{children}</span>
    </p>
  );
}

/** 行内「正在刷新」提示（配合刷新按钮；不遮内容）。 */
export function RefreshingHint({ active }: { active: boolean }) {
  if (!active) return null;
  return (
    <span className="text-xs text-muted-foreground" role="status">
      刷新中…
    </span>
  );
}

/** 刷新按钮（每个视图一个主操作；同一按钮文案按视图区分由调用方给）。 */
export function RefreshButton({
  onClick,
  label,
  pending,
}: {
  onClick: () => void;
  label: string;
  pending?: boolean;
}) {
  return (
    <Button variant="outline" onClick={onClick} disabled={pending}>
      <RefreshCcwIcon data-icon="inline-start" />
      {label}
    </Button>
  );
}
