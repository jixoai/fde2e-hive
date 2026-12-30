// FDE2E Hive web —— ChartStatCard：可溯源统计卡（汇总 + 迷你图 + 点击展开只读明细）
//
// 规范：fde2e-frontend-standards/references/stats-cards.md（Owner 2026-12-30）——
// 统计卡必须对应后端历史时序（按桶聚合），卡内嵌只读迷你图，点击整卡展开只读详细图表与
// 按天明细；后端给不出时序（series 缺失）就不渲染该卡；当前快照计数不做统计卡。
// 图表用 shadcn 官方 Chart（Recharts）与语义令牌（success/danger），方形柱、直线网格，
// 只从后端 series 渲染，不在前端拼造数据点（无数据的桶按窗口补零坐标，不伪造数值）。
import { useState } from "react";
import { ChartColumnIcon, ChevronRightIcon } from "lucide-react";
import { Bar, BarChart, CartesianGrid, XAxis, YAxis } from "recharts";

import { Button } from "@/components/ui/button";
import { Card } from "@/components/ui/card";
import {
  ChartContainer,
  ChartLegend,
  ChartLegendContent,
  ChartTooltip,
  ChartTooltipContent,
  type ChartConfig,
} from "@/components/ui/chart";
import {
  Dialog,
  DialogContent,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import type { SmsUsageDayBucket } from "@/lib/sms-api";
import { cn } from "@/lib/utils";

const DAY_MS = 24 * 60 * 60 * 1000;

/** 一条按 UTC 日聚合的可视化数据点（送达/失败堆叠；空桶为 0 高度坐标）。 */
export type UsageSeriesPoint = {
  day: string;
  label: string;
  total: number;
  delivered: number;
  failed: number;
  segments: number;
};

const USAGE_CHART_CONFIG = {
  delivered: { label: "已送达", color: "var(--color-success)" },
  failed: { label: "失败", color: "var(--color-danger)" },
} satisfies ChartConfig;

/** UTC 当日零点毫秒（按天分桶与后端 UTC 日口径一致）。 */
export function utcDayStartMs(now: Date = new Date()): number {
  return Date.UTC(now.getUTCFullYear(), now.getUTCMonth(), now.getUTCDate());
}

export function utcDayKey(date: Date): string {
  const y = date.getUTCFullYear();
  const m = String(date.getUTCMonth() + 1).padStart(2, "0");
  const d = String(date.getUTCDate()).padStart(2, "0");
  return `${y}-${m}-${d}`;
}

/** 后端 series → 图表点（不补零；仅渲染后端返回的桶）。 */
export function usagePointsFromSeries(series: SmsUsageDayBucket[]): UsageSeriesPoint[] {
  return series.map((bucket) => ({
    day: bucket.day,
    label: bucket.day.slice(5),
    total: bucket.total,
    delivered: bucket.delivered,
    failed: bucket.failed + bucket.deliveryFailed,
    segments: bucket.segments,
  }));
}

function utcDayMs(day: string): number {
  return Date.parse(`${day}T00:00:00Z`);
}

/**
 * 按后端 series 的最小~最大日期构造连续 UTC 日窗口（空桶补 0 高度），用于
 * 用量面板的按天图/表：坐标轴不跳过无数据日期，不伪造数据点。空 series → []。
 */
export function usageSeriesWindowFromEndpoints(
  series: SmsUsageDayBucket[],
  maxDays = 366,
): UsageSeriesPoint[] {
  if (series.length === 0) return [];
  const sorted = [...series].sort((a, b) => a.day.localeCompare(b.day));
  const end = utcDayMs(sorted[sorted.length - 1].day);
  // 超过 maxDays 时从末端向前锚定（保留最新日期，而不是从最早日截断丢最新数据）。
  const start = Math.max(utcDayMs(sorted[0].day), end - (maxDays - 1) * DAY_MS);
  const span = Math.floor((end - start) / DAY_MS) + 1;
  const byDay = new Map(sorted.map((bucket) => [bucket.day, bucket]));
  const points: UsageSeriesPoint[] = [];
  for (let offset = 0; offset < span; offset++) {
    const day = utcDayKey(new Date(start + offset * DAY_MS));
    const bucket = byDay.get(day);
    points.push({
      day,
      label: day.slice(5),
      total: bucket?.total ?? 0,
      delivered: bucket?.delivered ?? 0,
      failed: (bucket?.failed ?? 0) + (bucket?.deliveryFailed ?? 0),
      segments: bucket?.segments ?? 0,
    });
  }
  return points;
}

/**
 * 把后端的按天序列（空桶省略）铺进最近 N 个 UTC 日的连续坐标轴：
 * 无数据的日子是 0 高度（不伪造数据点），保证「近 N 天」的窗口语义完整。
 * series === undefined（后端未提供时序）→ 返回 undefined（调用方不渲染统计卡）。
 */
export function buildUsageSeriesWindow(
  series: SmsUsageDayBucket[] | undefined,
  days: number,
  now: Date = new Date(),
): UsageSeriesPoint[] | undefined {
  if (series === undefined) return undefined;
  const byDay = new Map(series.map((bucket) => [bucket.day, bucket]));
  const end = utcDayStartMs(now);
  const points: UsageSeriesPoint[] = [];
  for (let offset = days - 1; offset >= 0; offset--) {
    const day = utcDayKey(new Date(end - offset * DAY_MS));
    const bucket = byDay.get(day);
    points.push({
      day,
      label: day.slice(5),
      total: bucket?.total ?? 0,
      delivered: bucket?.delivered ?? 0,
      failed: (bucket?.failed ?? 0) + (bucket?.deliveryFailed ?? 0),
      segments: bucket?.segments ?? 0,
    });
  }
  return points;
}

function StackedBars() {
  return (
    <>
      <Bar
        dataKey="delivered"
        stackId="outcome"
        fill="var(--color-delivered)"
        radius={0}
        maxBarSize={28}
      />
      <Bar
        dataKey="failed"
        stackId="outcome"
        fill="var(--color-failed)"
        radius={0}
        maxBarSize={28}
      />
    </>
  );
}

/** 完整只读图表（坐标轴/图例/提示）；用于统计卡详情与用量面板。 */
export function UsageSeriesChart({
  points,
  className,
  ariaLabel,
}: {
  points: UsageSeriesPoint[];
  className?: string;
  ariaLabel: string;
}) {
  return (
    <ChartContainer
      config={USAGE_CHART_CONFIG}
      role="img"
      aria-label={ariaLabel}
      className={cn("aspect-auto h-56 w-full", className)}
    >
      <BarChart
        accessibilityLayer={false}
        data={points}
        margin={{ top: 8, right: 4, bottom: 0, left: -16 }}
      >
        <CartesianGrid vertical={false} />
        <XAxis dataKey="label" tickLine={false} axisLine={false} tickMargin={8} />
        <YAxis allowDecimals={false} tickLine={false} axisLine={false} width={36} />
        <ChartTooltip content={<ChartTooltipContent />} />
        <ChartLegend content={<ChartLegendContent />} />
        <StackedBars />
      </BarChart>
    </ChartContainer>
  );
}

/** 按天明细表（只读）；与图表同源（同 points）。 */
export function UsageSeriesTable({ points }: { points: UsageSeriesPoint[] }) {
  return (
    <Table aria-label="按天明细">
      <TableHeader>
        <TableRow>
          <TableHead>日期</TableHead>
          <TableHead className="text-right">发送</TableHead>
          <TableHead className="text-right">已送达</TableHead>
          <TableHead className="text-right">失败</TableHead>
          <TableHead className="text-right">分段</TableHead>
        </TableRow>
      </TableHeader>
      <TableBody>
        {points.map((point) => (
          <TableRow key={point.day}>
            <TableCell className="tabular-nums">{point.day}</TableCell>
            <TableCell className="text-right tabular-nums">{point.total}</TableCell>
            <TableCell className="text-right tabular-nums">{point.delivered}</TableCell>
            <TableCell className="text-right tabular-nums">{point.failed}</TableCell>
            <TableCell className="text-right tabular-nums">{point.segments}</TableCell>
          </TableRow>
        ))}
      </TableBody>
    </Table>
  );
}

/** 迷你图：卡内只读概览（无坐标轴、方形柱、达/败堆叠）。 */
function MiniUsageBars({ points, ariaLabel }: { points: UsageSeriesPoint[]; ariaLabel: string }) {
  return (
    <ChartContainer
      config={USAGE_CHART_CONFIG}
      role="img"
      aria-label={ariaLabel}
      className="aspect-auto h-10 w-full"
    >
      <BarChart
        accessibilityLayer={false}
        data={points}
        margin={{ top: 2, right: 0, bottom: 0, left: 0 }}
      >
        <StackedBars />
      </BarChart>
    </ChartContainer>
  );
}

export type ChartStatCardProps = {
  label: string;
  value: React.ReactNode;
  sub?: React.ReactNode;
  /** 后端按天序列铺好的连续窗口点；undefined = 后端无此时序 → 不渲染本卡。 */
  points: UsageSeriesPoint[] | undefined;
  /** 详情对话框里图表上方的汇总行（如 共 46 · 已送达 44 · 失败 2 · 分段 48）。 */
  detailSummary?: React.ReactNode;
  emptyHint?: string;
  className?: string;
};

/**
 * 可溯源统计卡：整卡是按钮（可键盘触发），卡内给汇总 + 迷你图；点击打开只读详情对话框
 * （完整图表 + 按天明细表）。后端没给 series 时直接不渲染（无历史不成卡）。
 */
export function ChartStatCard({
  label,
  value,
  sub,
  points,
  detailSummary,
  emptyHint = "窗口内没有发送记录",
  className,
}: ChartStatCardProps) {
  const [open, setOpen] = useState(false);
  if (points === undefined) return null;
  const hasData = points.some((point) => point.total > 0);
  return (
    <>
      <Card size="sm" className={cn("p-0", className)}>
        <button
          type="button"
          onClick={() => setOpen(true)}
          aria-label={`${label}：点击查看统计明细`}
          data-slot="chart-stat-card-trigger"
          className="flex w-full cursor-pointer flex-col gap-3 rounded-xl p-4 text-left transition-colors outline-none hover:bg-muted/40 focus-visible:ring-2 focus-visible:ring-ring"
        >
          <span className="flex items-center justify-between gap-2">
            <span className="text-sm text-muted-foreground">{label}</span>
            <span className="flex items-center gap-0.5 text-xs text-muted-foreground">
              查看明细
              <ChevronRightIcon className="size-3.5" aria-hidden="true" />
            </span>
          </span>
          <span className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
            <span className="text-2xl font-semibold tabular-nums">{value}</span>
            {sub ? <span className="text-xs text-muted-foreground">{sub}</span> : null}
          </span>
          <span className="flex items-end gap-2">
            <MiniUsageBars points={points} ariaLabel={`${label}迷你柱状图`} />
          </span>
        </button>
      </Card>
      <Dialog open={open} onOpenChange={setOpen}>
        <DialogContent showCloseButton={false} className="grid-cols-1 w-[calc(100vw-2rem)] sm:max-w-2xl overflow-y-auto">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <ChartColumnIcon className="size-4" aria-hidden="true" />
              {label}
            </DialogTitle>
          </DialogHeader>
          {detailSummary ? (
            <div className="text-sm text-muted-foreground">{detailSummary}</div>
          ) : null}
          {hasData ? (
            <>
              <UsageSeriesChart points={points} ariaLabel={`${label}详细图表`} />
              <UsageSeriesTable points={points} />
            </>
          ) : (
            <div className="py-8 text-center text-sm text-muted-foreground">{emptyHint}</div>
          )}
          <div className="flex justify-end">
            <Button variant="outline" size="sm" onClick={() => setOpen(false)}>
              关闭
            </Button>
          </div>
        </DialogContent>
      </Dialog>
    </>
  );
}
