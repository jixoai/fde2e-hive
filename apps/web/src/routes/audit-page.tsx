// FDE2E Hive web —— 审计日志 `/audit`（change hive-console-redesign §审计页 / tasks G3.1）
//
// 组合层只用 shadcn 官方底座件：PageHeader/Card/Table/Badge/Button/Input/Label/Select/
// Collapsible/Sheet/Empty/Skeleton/Separator。数据源＝`GET /api/audit`（只读；普通用户本人，
// admin 按顶栏作用域取全站）。
//
// 一级视图只放人话（基线 §5）：操作者只显示用户名、来源只显示「本机 / 外部网络」；
// 「对象 / 结果」有值才出列；事件 id / 原始类型 / subject id / 原始 IP 全部收进详情 Sheet
// 的「技术信息」区。表格时间用相对时间（精确时间保留在详情），并每 60s 重算一次。
//
// 作用域真源唯一（spec console-ux「作用域切换器与真源唯一」）：数据来源只由顶栏
// `ScopeSwitcher` 经 `useScope()` 决定，页面内不再提供第二个「全站」开关。
import { useEffect, useMemo, useState } from "react";
import {
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  EyeIcon,
  LogOutIcon,
  RefreshCcwIcon,
  ScrollTextIcon,
  ShieldAlertIcon,
} from "lucide-react";
import { useNavigate } from "react-router";

import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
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
import { Spinner } from "@/components/ui/spinner";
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
  auditTypeStatusTone,
  formatAuditRelative,
  formatAuditTime,
} from "@/lib/audit-format";
import { useAudit, useLogout } from "@/lib/hooks";
import { useScope } from "@/lib/scope";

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
  return <StatusBadge tone={auditTypeStatusTone(type)} label={auditTypeLabel(type)} />;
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
  now,
  onOpenChange,
}: {
  event: AuditEvent | null;
  now: number;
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
                    （{formatAuditRelative(event.createdAt, now)}）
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

/** 加载骨架与事件流同形（卡片壳 +「事件流」头 + 逐行多列占位），避免整块长条换版。 */
function LoadingRows({ showFactColumn }: { showFactColumn: boolean }) {
  // 列数与真实表头同源推导：`对象 / 结果` 列存在时表头是 6 列（时间/事件/操作者/来源/
  // 对象·结果/详情），骨架也要 6 列——否则加载态与内容态列宽/换行跳变。
  const gridClass = showFactColumn
    ? "grid h-10 grid-cols-[6rem_6rem_1fr] items-center gap-3 border-b last:border-0 md:grid-cols-[8rem_8rem_1fr_8rem_5rem_4rem]"
    : "grid h-10 grid-cols-[6rem_6rem_1fr] items-center gap-3 border-b last:border-0 md:grid-cols-[8rem_8rem_1fr_6rem_4rem]";
  return (
    <Card>
      <CardContent className="flex flex-col gap-3">
        <div className="flex items-center justify-between gap-2">
          <Skeleton className="h-5 w-20" />
          <Skeleton className="h-4 w-28" />
        </div>
        <div className="flex flex-col" role="status" aria-label="审计日志加载中">
          {Array.from({ length: 8 }, (_, index) => (
            <div key={index} className={gridClass}>
              <Skeleton className="h-4 w-24" />
              <Skeleton className="h-5 w-20" />
              <Skeleton className="h-4 w-28" />
              <Skeleton className="hidden h-4 w-16 md:block" />
              {showFactColumn ? <Skeleton className="hidden h-4 w-24 md:block" /> : null}
              <Skeleton className="hidden h-4 w-10 md:ml-auto md:block" />
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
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

function ErrorCodeDetails({ code }: { code: string }) {
  return (
    <Collapsible className="mt-2">
      <CollapsibleTrigger className="inline-flex items-center gap-1 text-xs underline-offset-4 hover:underline">
        技术详情
        <ChevronDownIcon className="size-3" />
      </CollapsibleTrigger>
      <CollapsibleContent className="mt-1 font-mono text-xs">错误码：{code}</CollapsibleContent>
    </Collapsible>
  );
}

/**
 * `E_TOKEN_SCOPE` 的恢复动作：文案要求「退出后用浏览器登录」，按钮就必须真的能退出并
 * 回到登录页——调用既有 logout（清会话）后跳 `/login`。不再放「重试」：同一凭据下重试
 * 必然再次 403，那种按钮按了也没用。
 */
function TokenScopeRelogin() {
  const logout = useLogout();
  const navigate = useNavigate();
  const signOut = () => {
    void logout
      .mutateAsync()
      .then(() => navigate("/login", { replace: true }))
      .catch(() => navigate("/login", { replace: true }));
  };
  return (
    <Button onClick={signOut} disabled={logout.isPending}>
      {logout.isPending ? (
        <Spinner data-icon="inline-start" />
      ) : (
        <LogOutIcon data-icon="inline-start" />
      )}
      退出并重新登录
    </Button>
  );
}

/**
 * 审计错误态：403 按**当前作用域**分流重试动作（B2）——
 * 全站 → 切回「我的资产」（`setScope`）后由查询键变化自动重拉；
 * 已是我的资产 → 只重试并说明无权限；`E_TOKEN_SCOPE` 是凭据形态问题，不走作用域切换，
 * 动作＝退出当前凭据并重新登录（与文案一致）。
 */
function AuditErrorState({
  error,
  scope,
  onSwitchToMine,
  onRetry,
}: {
  error: unknown;
  scope: "mine" | "all";
  onSwitchToMine: () => void;
  onRetry: () => void;
}) {
  const apiError = error instanceof ApiError ? error : null;
  const status = apiError?.status ?? null;
  const code = apiError?.code ?? null;

  if (status === 403) {
    const tokenScope = code === "E_TOKEN_SCOPE";
    const needsAdmin = !tokenScope && scope === "all";
    const title = tokenScope
      ? "请使用网页会话登录"
      : needsAdmin
        ? "需要管理员权限"
        : "没有权限查看审计日志";
    const description = tokenScope
      ? "审计日志只接受网页会话凭据；请退出后用浏览器登录控制台再试。"
      : needsAdmin
        ? "全站审计仅管理员可读；可切回「我的资产」，查看你本人发起的操作。"
        : "当前账号没有读取审计记录的权限；如需开通请联系管理员。";
    return (
      <Empty className="border">
        <EmptyHeader>
          <EmptyMedia variant="icon">
            <ShieldAlertIcon />
          </EmptyMedia>
          <EmptyTitle>{title}</EmptyTitle>
          <EmptyDescription>{description}</EmptyDescription>
        </EmptyHeader>
        <EmptyContent>
          {tokenScope ? (
            <TokenScopeRelogin />
          ) : needsAdmin ? (
            <Button variant="outline" onClick={onSwitchToMine}>
              查看我的资产
            </Button>
          ) : (
            <Button variant="outline" onClick={onRetry}>
              <RefreshCcwIcon data-icon="inline-start" />
              重试
            </Button>
          )}
          {code ? <ErrorCodeDetails code={code} /> : null}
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
        {code ? <ErrorCodeDetails code={code} /> : null}
      </AlertDescription>
    </Alert>
  );
}

/** 相对时间每分钟重算一次（长停留页面不显示过期描述；卸载即清理定时器）。 */
function useMinuteTick(): number {
  const [now, setNow] = useState(() => Date.now());
  useEffect(() => {
    const timer = window.setInterval(() => setNow(Date.now()), 60_000);
    return () => window.clearInterval(timer);
  }, []);
  return now;
}

export function AuditPage() {
  // 作用域唯一真源＝顶栏切换器（useScope）；页面不维护第二份选择，也不自带「全站」开关。
  const { scope, setScope, isAdmin } = useScope();
  const allEvents = scope === "all";
  const now = useMinuteTick();

  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [type, setType] = useState("");
  const [range, setRange] = useState<TimeRange>("all");
  const [rangeAnchor, setRangeAnchor] = useState(() => Date.now());
  const [since, setSince] = useState("");
  const [until, setUntil] = useState("");
  const [selected, setSelected] = useState<AuditEvent | null>(null);

  // 作用域切换后回到第一页：旧页码属于旧作用域的浏览位置，直接沿用会落到空页。
  useEffect(() => {
    setPage(1);
  }, [scope]);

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
  const filtered = type !== "" || range !== "all";
  const total = query.data?.total ?? 0;
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const showFactColumn = items.some((event) => auditSummaryFact(event) !== null);
  const scopeLabel = allEvents
    ? "全站事件（含所有账号）"
    : "我的资产（仅显示你本人发起的操作）";

  const resetFilters = () => {
    setType("");
    setRange("all");
    setSince("");
    setUntil("");
    setPage(1);
  };

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="审计日志"
        description={`关键操作的事实记录，只读不可修改。当前作用域：${scopeLabel}${isAdmin ? "；可在顶栏切换。" : "。"}`}
      />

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
        <LoadingRows showFactColumn={showFactColumn} />
      ) : query.isError ? (
        <AuditErrorState
          error={query.error}
          scope={scope}
          onSwitchToMine={() => {
            setScope("mine");
            setPage(1);
          }}
          onRetry={() => void query.refetch()}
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
                  {items.map((event, index) => (
                    <TableRow key={event.id}>
                      <TableCell
                        className="text-xs whitespace-nowrap text-muted-foreground"
                        title={formatAuditTime(event.createdAt)}
                      >
                        {formatAuditRelative(event.createdAt, now)}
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
                          aria-label={`查看第 ${index + 1} 行事件详情`}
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
              {items.map((event, index) => {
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
                          {formatAuditRelative(event.createdAt, now)}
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
                      aria-label={`查看第 ${index + 1} 行事件详情`}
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

      <EventDetailSheet
        event={selected}
        now={now}
        onOpenChange={(open) => !open && setSelected(null)}
      />
    </div>
  );
}
