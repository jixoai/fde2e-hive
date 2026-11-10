// FDE2E Hive web —— 审计日志 `/audit`（change hive-console-redesign §审计页 / tasks G3.1）
//
// 组合层只用 shadcn 官方底座件：Card/Table/Badge/Button/Input/Label/Select/Checkbox/
// Collapsible/Sheet/Empty/Skeleton/Separator。数据源＝`GET /api/audit`（只读；普通用户本人，
// admin 默认全站）。
//
// 一级视图只放人话（基线 §5）：操作者只显示用户名、来源 IP 人话化（回环→「本机」）；
// 「对象 / 结果」有值才出列；事件 id / 原始类型 / subject id / 原始 IP 全部收进详情 Sheet
// 的「技术信息」区。表格时间用相对时间（精确时间保留在详情）。
import { useMemo, useState } from "react";
import {
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  EyeIcon,
  RefreshCcwIcon,
  ScrollTextIcon,
  ShieldAlertIcon,
} from "lucide-react";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ApiError, type AuditEvent } from "@/lib/api";
import {
  AUDIT_TYPE_FILTERS,
  auditActorLabel,
  auditIpLabel,
  auditSummaryFact,
  auditTypeLabel,
  auditTypeTone,
  formatAuditRelative,
  formatAuditTime,
} from "@/lib/audit-format";
import { useAudit, useMe } from "@/lib/hooks";

const PAGE_SIZES = [10, 20, 50] as const;

const DAY_MS = 24 * 60 * 60 * 1000;

const TIME_RANGE_ITEMS = [
  { value: "all", label: "全部时间" },
  { value: "24h", label: "近 24 小时" },
  { value: "7d", label: "近 7 天" },
  { value: "custom", label: "自定义…" },
] as const;

type TimeRange = (typeof TIME_RANGE_ITEMS)[number]["value"];

/** datetime-local（本地时区）→ ISO；空/非法值视为未设置 */
function toIso(value: string): string | undefined {
  if (!value) return undefined;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? undefined : date.toISOString();
}

function TypeBadge({ type }: { type: string }) {
  return <Badge variant={auditTypeTone(type)}>{auditTypeLabel(type)}</Badge>;
}

function FactCell({ event }: { event: AuditEvent }) {
  const fact = auditSummaryFact(event);
  if (!fact) return null;
  return (
    <span className="block max-w-64 truncate" title={fact}>
      {fact}
    </span>
  );
}

function EventDetailSheet({
  event,
  onOpenChange,
}: {
  event: AuditEvent | null;
  onOpenChange: (open: boolean) => void;
}) {
  const fact = event ? auditSummaryFact(event) : null;
  return (
    <Sheet open={event !== null} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="w-full sm:max-w-lg">
        <SheetHeader>
          <SheetTitle>审计事件详情</SheetTitle>
          <SheetDescription>
            只读事实；凭据类字段已在服务端按白名单剔除，不会出现在此处。
          </SheetDescription>
        </SheetHeader>
        {event && (
          <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
            <dl className="flex flex-col gap-3 text-sm">
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">时间</dt>
                <dd>
                  {formatAuditTime(event.createdAt)}
                  <span className="ml-2 text-xs text-muted-foreground">
                    （{formatAuditRelative(event.createdAt)}）
                  </span>
                </dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">事件</dt>
                <dd>
                  <TypeBadge type={event.type} />
                </dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">操作者</dt>
                <dd>{auditActorLabel(event)}</dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">来源</dt>
                <dd>{auditIpLabel(event.ip) ?? "—"}</dd>
              </div>
              {fact ? (
                <div className="flex flex-col gap-0.5">
                  <dt className="text-xs text-muted-foreground">对象 / 结果</dt>
                  <dd className="break-all">{fact}</dd>
                </div>
              ) : null}
            </dl>

            <Separator />

            <div className="flex flex-col gap-2">
              <span className="text-sm font-medium">技术信息</span>
              <dl className="flex flex-col gap-1 font-mono text-xs text-muted-foreground">
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0">事件 ID</dt>
                  <dd className="break-all">{event.id}</dd>
                </div>
                <div className="flex gap-2">
                  <dt className="w-20 shrink-0">原始类型</dt>
                  <dd className="break-all">{event.type}</dd>
                </div>
                {event.actor ? (
                  <div className="flex gap-2">
                    <dt className="w-20 shrink-0">操作者 ID</dt>
                    <dd className="break-all">{event.actor.id}</dd>
                  </div>
                ) : null}
                {event.ip ? (
                  <div className="flex gap-2">
                    <dt className="w-20 shrink-0">来源地址</dt>
                    <dd className="break-all">{event.ip}</dd>
                  </div>
                ) : null}
              </dl>
            </div>

            <div className="flex flex-col gap-2">
              <span className="text-sm font-medium">事件事实（meta）</span>
              <pre className="max-h-80 overflow-auto rounded-lg bg-muted p-3 font-mono text-xs whitespace-pre-wrap">
                {JSON.stringify(event.meta, null, 2)}
              </pre>
            </div>
          </div>
        )}
      </SheetContent>
    </Sheet>
  );
}

function LoadingRows() {
  return (
    <div className="flex flex-col gap-2" aria-label="审计日志加载中">
      {Array.from({ length: 6 }, (_, index) => (
        <Skeleton key={index} className="h-11 w-full" />
      ))}
    </div>
  );
}

function AuditEmptyState({ filtered, onReset }: { filtered: boolean; onReset: () => void }) {
  return (
    <Empty className="border">
      <EmptyHeader>
        <EmptyMedia variant="icon">
          <ScrollTextIcon />
        </EmptyMedia>
        <EmptyTitle>{filtered ? "没有匹配的审计记录" : "暂无审计记录"}</EmptyTitle>
        <EmptyDescription>
          {filtered
            ? "当前筛选条件下没有事件；调整类型或时间范围后再试。"
            : "账户、域名、通道等关键操作会记录在这里。"}
        </EmptyDescription>
      </EmptyHeader>
      {filtered && (
        <EmptyContent>
          <Button variant="outline" onClick={onReset}>
            清除筛选
          </Button>
        </EmptyContent>
      )}
    </Empty>
  );
}

function AuditErrorState({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const status = error instanceof ApiError ? error.status : null;
  const code = error instanceof ApiError ? error.code : null;
  if (status === 403) {
    return (
      <Empty className="border">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <ShieldAlertIcon />
          </EmptyMedia>
          <EmptyTitle>需要管理员权限</EmptyTitle>
          <EmptyDescription>当前账号没有访问全站审计的权限。</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          <Button variant="outline" onClick={onRetry}>
            以本人范围重试
          </Button>
        </EmptyContent>
      </Empty>
    );
  }
  return (
    <Alert variant="destructive">
      <AlertTitle>审计日志加载失败</AlertTitle>
      <AlertDescription>
        <p>{error instanceof Error ? error.message : "请稍后重试"}</p>
        <Button variant="outline" size="sm" className="mt-3" onClick={onRetry}>
          <RefreshCcwIcon data-icon="inline-start" />
          重试
        </Button>
        {code ? (
          <Collapsible className="mt-2">
            <CollapsibleTrigger className="inline-flex items-center gap-1 text-xs underline-offset-4 hover:underline">
              技术详情
              <ChevronDownIcon className="size-3" />
            </CollapsibleTrigger>
            <CollapsibleContent className="mt-1 font-mono text-xs">
              错误码：{code}
            </CollapsibleContent>
          </Collapsible>
        ) : null}
      </AlertDescription>
    </Alert>
  );
}

export function AuditPage() {
  const me = useMe();
  const isAdmin = String(me.data?.account.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");

  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [type, setType] = useState("");
  const [range, setRange] = useState<TimeRange>("all");
  const [rangeAnchor, setRangeAnchor] = useState(() => Date.now());
  const [since, setSince] = useState("");
  const [until, setUntil] = useState("");
  /**
   * admin 默认全站（审计页的意图是看全站）；显式取消后只看本人。
   * `null`＝未手动切换，跟随角色默认值。
   */
  const [allChoice, setAllChoice] = useState<boolean | null>(null);
  const [selected, setSelected] = useState<AuditEvent | null>(null);

  const allEvents = isAdmin && (allChoice ?? true);
  const sinceQuery = useMemo(() => {
    if (range === "24h") return new Date(rangeAnchor - DAY_MS).toISOString();
    if (range === "7d") return new Date(rangeAnchor - 7 * DAY_MS).toISOString();
    return toIso(since);
  }, [range, rangeAnchor, since]);
  const untilQuery = range === "custom" || range === "all" ? toIso(until) : undefined;

  const query = useAudit({
    page,
    pageSize,
    type: type || undefined,
    since: sinceQuery,
    until: untilQuery,
    all: allEvents,
  });
  const filtered = type !== "" || range !== "all" || (isAdmin && allChoice === false);
  const total = query.data?.total ?? 0;
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const showFactColumn = items.some((event) => auditSummaryFact(event) !== null);

  const resetFilters = () => {
    setType("");
    setRange("all");
    setSince("");
    setUntil("");
    setAllChoice(null);
    setPage(1);
  };

  return (
    <div className="flex flex-col gap-4">
      <div>
        <h1 className="cn-font-heading text-xl font-semibold tracking-tight">审计日志</h1>
        <p className="text-sm text-muted-foreground">
          关键操作的事实记录，只读不可修改；管理员默认查看全站事件，可切换为只看本人。
        </p>
      </div>

      <Card>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap items-center gap-2">
            <Select
              value={type}
              onValueChange={(value) => {
                setType(value ?? "");
                setPage(1);
              }}
              items={AUDIT_TYPE_FILTERS.map((entry) => ({
                label: entry.label,
                value: entry.prefix,
              }))}
            >
              <SelectTrigger id="audit-type" className="w-40" aria-label="筛选事件类型">
                <SelectValue placeholder="全部类型" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {AUDIT_TYPE_FILTERS.map((entry) => (
                    <SelectItem key={entry.prefix || "all"} value={entry.prefix}>
                      {entry.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>

            <Select
              value={range}
              onValueChange={(value) => {
                const next = (value ?? "all") as TimeRange;
                setRange(next);
                setRangeAnchor(Date.now());
                if (next !== "custom") {
                  setSince("");
                  setUntil("");
                }
                setPage(1);
              }}
              items={TIME_RANGE_ITEMS.map((entry) => ({
                label: entry.label,
                value: entry.value,
              }))}
            >
              <SelectTrigger className="w-36" aria-label="筛选时间范围">
                <SelectValue placeholder="全部时间" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {TIME_RANGE_ITEMS.map((entry) => (
                    <SelectItem key={entry.value} value={entry.value}>
                      {entry.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>

            {isAdmin ? (
              <>
                <Label htmlFor="audit-all" className="cursor-pointer">
                  <Checkbox
                    id="audit-all"
                    checked={allEvents}
                    onCheckedChange={(checked) => {
                      setAllChoice(checked === true);
                      setPage(1);
                    }}
                  />
                  全站事件（管理员）
                </Label>
                <span className="text-xs text-muted-foreground">
                  默认全站；取消后只看本人操作。
                </span>
              </>
            ) : (
              <span className="text-xs text-muted-foreground">仅显示你本人发起的操作。</span>
            )}

            <Button
              variant="ghost"
              size="sm"
              className="ml-auto"
              onClick={resetFilters}
              disabled={!filtered}
            >
              清除筛选
            </Button>
          </div>

          {/* 精确时间控件默认收起（避免占半屏）；快捷区间由上一行的「时间范围」驱动。 */}
          <Collapsible open={range === "custom"}>
            <CollapsibleContent keepMounted>
              <div className="grid gap-3 border-t pt-3 sm:grid-cols-2">
                <Field>
                  <FieldLabel htmlFor="audit-since">起始时间</FieldLabel>
                  <Input
                    id="audit-since"
                    type="datetime-local"
                    value={since}
                    onChange={(event) => {
                      setSince(event.target.value);
                      setPage(1);
                    }}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="audit-until">截止时间</FieldLabel>
                  <Input
                    id="audit-until"
                    type="datetime-local"
                    value={until}
                    onChange={(event) => {
                      setUntil(event.target.value);
                      setPage(1);
                    }}
                  />
                </Field>
              </div>
            </CollapsibleContent>
          </Collapsible>
        </CardContent>
      </Card>

      {query.isPending ? (
        <LoadingRows />
      ) : query.isError ? (
        <AuditErrorState
          error={query.error}
          onRetry={() => {
            if (allChoice === false) setAllChoice(null);
            void query.refetch();
          }}
        />
      ) : total === 0 ? (
        <AuditEmptyState filtered={filtered} onReset={resetFilters} />
      ) : (
        <Card>
          <CardContent className="flex flex-col gap-3">
            <div className="flex items-center justify-between gap-2">
              <span className="text-sm font-medium">事件流</span>
              <span className="text-xs text-muted-foreground tabular-nums">
                共 {total} 条{query.isFetching ? " · 刷新中…" : ""}
              </span>
            </div>
            {/* 宽屏：官方 Table；390：卡片列表（同一数据源，不渲染行操作） */}
            <div className="hidden md:block">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-32">时间</TableHead>
                    <TableHead className="w-32">事件</TableHead>
                    <TableHead>操作者</TableHead>
                    <TableHead className="hidden lg:table-cell">来源</TableHead>
                    {showFactColumn ? <TableHead>对象 / 结果</TableHead> : null}
                    <TableHead className="w-16 text-right">详情</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((event) => (
                    <TableRow key={event.id}>
                      <TableCell
                        className="text-xs whitespace-nowrap text-muted-foreground"
                        title={formatAuditTime(event.createdAt)}
                      >
                        {formatAuditRelative(event.createdAt)}
                      </TableCell>
                      <TableCell>
                        <TypeBadge type={event.type} />
                      </TableCell>
                      <TableCell>{auditActorLabel(event)}</TableCell>
                      <TableCell className="hidden text-xs text-muted-foreground lg:table-cell">
                        {auditIpLabel(event.ip) ?? "—"}
                      </TableCell>
                      {showFactColumn ? (
                        <TableCell className="text-muted-foreground">
                          <FactCell event={event} />
                        </TableCell>
                      ) : null}
                      <TableCell className="text-right">
                        <Button
                          variant="ghost"
                          size="sm"
                          aria-label={`查看事件 ${event.id}`}
                          onClick={() => setSelected(event)}
                        >
                          <EyeIcon />
                        </Button>
                      </TableCell>
                    </TableRow>
                  ))}
                </TableBody>
              </Table>
            </div>

            <ItemGroup className="md:hidden">
              {items.map((event) => {
                const fact = auditSummaryFact(event);
                return (
                  <Item key={event.id} variant="outline">
                    <ItemContent>
                      <div className="flex items-center justify-between gap-2">
                        <TypeBadge type={event.type} />
                        <span
                          className="text-xs text-muted-foreground"
                          title={formatAuditTime(event.createdAt)}
                        >
                          {formatAuditRelative(event.createdAt)}
                        </span>
                      </div>
                      {fact ? <ItemTitle>{fact}</ItemTitle> : null}
                      <ItemDescription>
                        {auditActorLabel(event)} · {auditIpLabel(event.ip) ?? "来源未记录"}
                      </ItemDescription>
                    </ItemContent>
                    <Button
                      variant="ghost"
                      size="sm"
                      aria-label={`查看事件 ${event.id}`}
                      onClick={() => setSelected(event)}
                    >
                      <EyeIcon data-icon="inline-start" />
                      详情
                    </Button>
                  </Item>
                );
              })}
            </ItemGroup>

            <div className="flex flex-wrap items-center justify-between gap-3 border-t pt-3">
              <div className="flex items-center gap-2 text-sm text-muted-foreground">
                <span className="tabular-nums">
                  第 {total === 0 ? 0 : (page - 1) * pageSize + 1}-{Math.min(page * pageSize, total)} 条
                </span>
                <span aria-hidden>·</span>
                <span className="tabular-nums" aria-live="polite">
                  第 {page} / {pageCount} 页
                </span>
              </div>
              <div className="flex items-center gap-2">
                <Label htmlFor="audit-page-size" className="text-xs text-muted-foreground">
                  每页
                </Label>
                <Select
                  value={String(pageSize)}
                  onValueChange={(value) => {
                    setPageSize(Number(value ?? "20"));
                    setPage(1);
                  }}
                  items={PAGE_SIZES.map((size) => ({ label: String(size), value: String(size) }))}
                >
                  <SelectTrigger id="audit-page-size" size="sm" className="w-20">
                    <SelectValue placeholder={String(pageSize)} />
                  </SelectTrigger>
                  <SelectContent side="top">
                    <SelectGroup>
                      {PAGE_SIZES.map((size) => (
                        <SelectItem key={size} value={String(size)}>
                          {size}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <Button
                  variant="outline"
                  size="icon"
                  aria-label="上一页"
                  onClick={() => setPage((current) => Math.max(1, current - 1))}
                  disabled={page <= 1}
                >
                  <ChevronLeftIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon"
                  aria-label="下一页"
                  onClick={() => setPage((current) => Math.min(pageCount, current + 1))}
                  disabled={page >= pageCount}
                >
                  <ChevronRightIcon />
                </Button>
              </div>
            </div>
          </CardContent>
        </Card>
      )}

      <EventDetailSheet event={selected} onOpenChange={(open) => !open && setSelected(null)} />
    </div>
  );
}
