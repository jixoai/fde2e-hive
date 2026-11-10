// FDE2E Hive web —— 审计日志 `/audit`（change hive-console-redesign §审计页 / tasks G3.1）
//
// 组合层只用 shadcn 官方底座件：Card/Table/Badge/Button/Input/Label/Select/Switch/Sheet/
// Empty/Skeleton/Separator。数据源＝`GET /api/audit`（只读；普通用户本人，admin 可全站）。
// 行内无编辑/删除操作；meta 经服务端白名单脱敏后，以 Sheet 详情原样展示。
import { useMemo, useState } from "react";
import {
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
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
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
  auditSummary,
  auditTypeLabel,
  auditTypeTone,
  formatAuditTime,
} from "@/lib/audit-format";
import { useAudit, useMe } from "@/lib/hooks";

const PAGE_SIZES = [10, 20, 50] as const;

/** datetime-local（本地时区）→ ISO；空/非法值视为未设置 */
function toIso(value: string): string | undefined {
  if (!value) return undefined;
  const date = new Date(value);
  return Number.isNaN(date.getTime()) ? undefined : date.toISOString();
}

function TypeBadge({ type }: { type: string }) {
  return <Badge variant={auditTypeTone(type)}>{auditTypeLabel(type)}</Badge>;
}

function ActorCell({ event }: { event: AuditEvent }) {
  if (!event.actor) return <span className="text-muted-foreground">系统</span>;
  return (
    <div className="flex flex-col">
      <span>{event.actor.username ?? event.actor.id}</span>
      <span className="font-mono text-xs text-muted-foreground">{event.actor.id}</span>
    </div>
  );
}

function EventDetailSheet({
  event,
  onOpenChange,
}: {
  event: AuditEvent | null;
  onOpenChange: (open: boolean) => void;
}) {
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
            <dl className="grid grid-cols-[6rem_1fr] gap-x-3 gap-y-2 text-sm">
              <dt className="text-muted-foreground">事件 ID</dt>
              <dd className="font-mono text-xs">{event.id}</dd>
              <dt className="text-muted-foreground">类型</dt>
              <dd>
                <span className="font-mono text-xs">{event.type}</span>
                <Badge variant={auditTypeTone(event.type)} className="ml-2">
                  {auditTypeLabel(event.type)}
                </Badge>
              </dd>
              <dt className="text-muted-foreground">操作者</dt>
              <dd>
                {event.actor
                  ? `${event.actor.username ?? event.actor.id}（${event.actor.id}）`
                  : "系统"}
              </dd>
              <dt className="text-muted-foreground">来源 IP</dt>
              <dd className="font-mono text-xs">{event.ip ?? "—"}</dd>
              <dt className="text-muted-foreground">时间</dt>
              <dd>{formatAuditTime(event.createdAt)}</dd>
              <dt className="text-muted-foreground">摘要</dt>
              <dd>{auditSummary(event)}</dd>
            </dl>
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
        <Button variant="outline" onClick={onReset}>
          清除筛选
        </Button>
      )}
    </Empty>
  );
}

function AuditErrorState({ error, onRetry }: { error: unknown; onRetry: () => void }) {
  const status = error instanceof ApiError ? error.status : null;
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
        <Button variant="outline" onClick={onRetry}>
          以本人范围重试
        </Button>
      </Empty>
    );
  }
  return (
    <Alert variant="destructive">
      <AlertTitle>审计日志加载失败</AlertTitle>
      <AlertDescription>
        {error instanceof Error ? error.message : "请稍后重试"}
        <Button variant="outline" size="sm" className="mt-3" onClick={onRetry}>
          <RefreshCcwIcon data-icon="inline-start" />
          重试
        </Button>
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
  const [since, setSince] = useState("");
  const [until, setUntil] = useState("");
  const [all, setAll] = useState(false);
  const [selected, setSelected] = useState<AuditEvent | null>(null);

  const query = useAudit({
    page,
    pageSize,
    type: type || undefined,
    since: toIso(since),
    until: toIso(until),
    all: isAdmin && all,
  });
  const filtered = type !== "" || since !== "" || until !== "" || (isAdmin && all);
  const total = query.data?.total ?? 0;
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  const resetFilters = () => {
    setType("");
    setSince("");
    setUntil("");
    setAll(false);
    setPage(1);
  };

  return (
    <div className="flex flex-col gap-4">
      <div>
        <h1 className="cn-font-heading text-xl font-semibold tracking-tight">审计日志</h1>
        <p className="text-sm text-muted-foreground">
          关键操作的事实记录，只读不可修改；登录用户默认查看本人事件。
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>筛选</CardTitle>
          <CardDescription>按事件类型前缀与时间范围收敛事件流。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-3">
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="audit-type">事件类型</Label>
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
                <SelectTrigger id="audit-type" className="w-full" aria-label="筛选事件类型">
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
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="audit-since">起始时间</Label>
              <Input
                id="audit-since"
                type="datetime-local"
                value={since}
                onChange={(event) => {
                  setSince(event.target.value);
                  setPage(1);
                }}
              />
            </div>
            <div className="flex flex-col gap-1.5">
              <Label htmlFor="audit-until">截止时间</Label>
              <Input
                id="audit-until"
                type="datetime-local"
                value={until}
                onChange={(event) => {
                  setUntil(event.target.value);
                  setPage(1);
                }}
              />
            </div>
          </div>
          <div className="flex flex-wrap items-center justify-between gap-3">
            {isAdmin ? (
              <Label htmlFor="audit-all" className="cursor-pointer">
                <Checkbox
                  id="audit-all"
                  checked={all}
                  onCheckedChange={(checked) => {
                    setAll(checked === true);
                    setPage(1);
                  }}
                />
                全站事件（管理员）
              </Label>
            ) : (
              <span className="text-xs text-muted-foreground">仅显示你本人发起的操作。</span>
            )}
            <Button variant="ghost" size="sm" onClick={resetFilters} disabled={!filtered}>
              清除筛选
            </Button>
          </div>
        </CardContent>
      </Card>

      {query.isPending ? (
        <LoadingRows />
      ) : query.isError ? (
        <AuditErrorState
          error={query.error}
          onRetry={() => {
            if (all) setAll(false);
            void query.refetch();
          }}
        />
      ) : total === 0 ? (
        <AuditEmptyState filtered={filtered} onReset={resetFilters} />
      ) : (
        <Card>
          <CardHeader>
            <CardTitle>事件流</CardTitle>
            <CardDescription className="flex items-center gap-2">
              <span className="tabular-nums">共 {total} 条</span>
              {query.isFetching && <span className="text-xs">刷新中…</span>}
            </CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            {/* 宽屏：官方 Table；390：卡片列表（同一数据源，不渲染行操作） */}
            <div className="hidden md:block">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-44">时间</TableHead>
                    <TableHead>事件</TableHead>
                    <TableHead>操作者</TableHead>
                    <TableHead className="hidden lg:table-cell">来源 IP</TableHead>
                    <TableHead>摘要</TableHead>
                    <TableHead className="w-16 text-right">详情</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((event) => (
                    <TableRow key={event.id}>
                      <TableCell className="text-xs whitespace-nowrap text-muted-foreground">
                        {formatAuditTime(event.createdAt)}
                      </TableCell>
                      <TableCell>
                        <TypeBadge type={event.type} />
                      </TableCell>
                      <TableCell>
                        <ActorCell event={event} />
                      </TableCell>
                      <TableCell className="hidden font-mono text-xs lg:table-cell">
                        {event.ip ?? "—"}
                      </TableCell>
                      <TableCell className="max-w-64 truncate text-muted-foreground">
                        {auditSummary(event)}
                      </TableCell>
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
              {items.map((event) => (
                <Item key={event.id} variant="outline">
                  <ItemContent>
                    <div className="flex items-center justify-between gap-2">
                      <TypeBadge type={event.type} />
                      <span className="text-xs text-muted-foreground">
                        {formatAuditTime(event.createdAt)}
                      </span>
                    </div>
                    <ItemTitle>{auditSummary(event)}</ItemTitle>
                    <ItemDescription>
                      {event.actor?.username ?? "系统"} · {event.ip ?? "—"}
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
              ))}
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
