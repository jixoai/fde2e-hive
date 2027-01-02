// FDE2E Hive web —— 使用记录（/apps/skills?view=activity，hive-app-integrations S4）
//
// 账本事件表（8 类）：时间 / 事件 / 技能 / 域名 / 来源 / 计数 / 操作者。
// 事实口径：
// - 账本没有 actor 列，空值显示「系统」，不编造人名；
// - 下载量是**事件计数聚合**，不是去重人数——表头与说明都标注「基于账本聚合」；
// - 按技能过滤在 BFF 侧执行（上游无该参数），响应 `filtered` 为真时如实提示。
import { useEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import {
  ActivityIcon,
  BanIcon,
  DatabaseIcon,
  DownloadIcon,
  EraserIcon,
  MessageSquareTextIcon,
  RefreshCcwIcon,
  ScanLineIcon,
  SearchIcon,
  ShieldCheckIcon,
  TrendingUpIcon,
} from "lucide-react";

import { PaginationFooter } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useDebouncedValue } from "@/lib/hooks";
import { DEFAULT_PAGE_SIZE, PAGE_SIZE_OPTIONS } from "@/lib/list-params";
import { useSkillsActivity } from "@/lib/skills-hooks";
import {
  SKILL_ACTIVITY_TYPES,
  activityActorLabel,
  activitySourceLabel,
  activityTypeLabel,
  activityTypeTone,
  type SkillActivityEvent,
} from "@/lib/skills-api";
import { SkillsErrorBlock } from "@/routes/apps/skills/skills-shared";

function parsePage(raw: string | null): number {
  const value = Number(raw);
  return Number.isInteger(value) && value > 0 ? value : 1;
}

function parsePageSize(raw: string | null): number {
  const value = Number(raw);
  return (PAGE_SIZE_OPTIONS as readonly number[]).includes(value) ? value : DEFAULT_PAGE_SIZE;
}

function useActivityState() {
  const [params, setParams] = useSearchParams();
  const type = params.get("type") ?? "";
  const skill = params.get("skill") ?? "";
  const page = parsePage(params.get("page"));
  const pageSize = parsePageSize(params.get("pageSize"));

  const [skillInput, setSkillInput] = useState(skill);
  const debounced = useDebouncedValue(skillInput.trim(), 500);
  const lastDebounced = useRef(debounced);

  useEffect(() => {
    setSkillInput((current) => (current.trim() === skill ? current : skill));
  }, [skill]);

  useEffect(() => {
    if (debounced === lastDebounced.current) return;
    lastDebounced.current = debounced;
    if (debounced === skill) return;
    const next = new URLSearchParams(params);
    if (debounced) next.set("skill", debounced);
    else next.delete("skill");
    next.delete("page");
    setParams(next, { replace: true });
  }, [debounced, skill, params, setParams]);

  const commit = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    next.delete("page");
    setParams(next);
  };

  return {
    type,
    skill,
    page,
    pageSize,
    skillInput,
    setSkillInput,
    setType: (value: string) => commit({ type: value === "" ? null : value }),
    setPage: (next: number) => {
      const search = new URLSearchParams(params);
      if (next <= 1) search.delete("page");
      else search.set("page", String(next));
      setParams(search, { replace: true });
    },
    setPageSize: (next: number) => {
      const search = new URLSearchParams(params);
      if (next === DEFAULT_PAGE_SIZE) search.delete("pageSize");
      else search.set("pageSize", String(next));
      search.delete("page");
      setParams(search, { replace: true });
    },
    resetFilters: () => {
      setSkillInput("");
      lastDebounced.current = "";
      commit({ type: null, skill: null });
    },
    hrefFor: (nextPage: number, nextPageSize: number) => {
      const next = new URLSearchParams(params);
      next.set("view", "activity");
      if (nextPage <= 1) next.delete("page");
      else next.set("page", String(nextPage));
      if (nextPageSize === DEFAULT_PAGE_SIZE) next.delete("pageSize");
      else next.set("pageSize", String(nextPageSize));
      const query = next.toString();
      return query ? `/apps/skills?${query}` : "/apps/skills?view=activity";
    },
  };
}

const EVENT_ICONS: Record<string, ReactNode> = {
  query: <SearchIcon aria-hidden />,
  download: <DownloadIcon aria-hidden />,
  sync_pull: <RefreshCcwIcon aria-hidden />,
  miss_signal: <TrendingUpIcon aria-hidden />,
  revoke: <BanIcon aria-hidden />,
  feedback: <MessageSquareTextIcon aria-hidden />,
  grant_change: <ShieldCheckIcon aria-hidden />,
  scan: <ScanLineIcon aria-hidden />,
};

function EventBadge({ type }: { type: string }) {
  return (
    <StatusBadge
      tone={activityTypeTone(type)}
      label={activityTypeLabel(type)}
      icon={EVENT_ICONS[type] ?? <ActivityIcon aria-hidden />}
    />
  );
}

function actorCell(event: SkillActivityEvent) {
  const label = activityActorLabel(event.actor);
  return label === "系统" ? (
    <span className="text-xs text-muted-foreground">系统</span>
  ) : (
    <span>{label}</span>
  );
}

function skillCell(event: SkillActivityEvent) {
  if (!event.skillId) return <span className="text-xs text-muted-foreground">—</span>;
  return (
    <Link
      to={`/apps/skills/${encodeURIComponent(event.skillId)}`}
      className="font-mono text-xs break-all hover:underline"
    >
      {event.skillId}
    </Link>
  );
}

function EventTable({ rows }: { rows: SkillActivityEvent[] }) {
  return (
    <Card>
      <CardContent className="flex flex-col gap-3">
        <div className="hidden md:block">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead className="w-40">时间</TableHead>
                <TableHead className="w-32">事件</TableHead>
                <TableHead>技能</TableHead>
                <TableHead className="w-40">域名</TableHead>
                <TableHead className="w-20">来源</TableHead>
                <TableHead className="w-16 text-right">计数</TableHead>
                <TableHead className="w-24">操作者</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((event) => (
                <TableRow key={event.id}>
                  <TableCell
                    className="text-xs whitespace-nowrap text-muted-foreground"
                    title={formatDateTime(event.ts, { seconds: true })}
                  >
                    {formatRelative(event.ts)}
                  </TableCell>
                  <TableCell>
                    <EventBadge type={event.type} />
                  </TableCell>
                  <TableCell>{skillCell(event)}</TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {event.domain ? (
                      <span className="font-mono break-all">{event.domain}</span>
                    ) : (
                      "—"
                    )}
                  </TableCell>
                  <TableCell className="text-xs text-muted-foreground">
                    {activitySourceLabel(event.source)}
                  </TableCell>
                  <TableCell className="text-right text-xs tabular-nums">
                    {event.count ?? 1}
                  </TableCell>
                  <TableCell className="text-sm">{actorCell(event)}</TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>

        <div className="flex flex-col gap-2 md:hidden">
          {rows.map((event) => (
            <div key={`m-${event.id}`} className="flex flex-col gap-1.5 rounded-lg border p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <EventBadge type={event.type} />
                <span
                  className="text-xs text-muted-foreground"
                  title={formatDateTime(event.ts, { seconds: true })}
                >
                  {formatRelative(event.ts)}
                </span>
              </div>
              {event.skillId ? skillCell(event) : null}
              <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
                <span>{activitySourceLabel(event.source)}</span>
                <span aria-hidden>·</span>
                <span>计数 {event.count ?? 1}</span>
                <span aria-hidden>·</span>
                <span>{actorCell(event)}</span>
                {event.domain ? (
                  <>
                    <span aria-hidden>·</span>
                    <span className="font-mono break-all">{event.domain}</span>
                  </>
                ) : null}
              </div>
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

export function ActivityPanel() {
  const state = useActivityState();
  const query = useSkillsActivity({
    type: state.type || undefined,
    skill: state.skill || undefined,
    page: state.page,
    pageSize: state.pageSize,
  });

  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const filtered = query.data?.filtered ?? false;
  const downloadCount = useMemo(
    () =>
      items
        .filter((event) => event.type === "download")
        .reduce((sum, event) => sum + (event.count ?? 1), 0),
    [items],
  );
  const anyFilter = state.type !== "" || state.skill !== "";

  return (
    <div className="flex min-w-0 flex-col gap-3">
      <Toolbar>
        <Select
          value={state.type || "all"}
          onValueChange={(value) => state.setType(value === "all" ? "" : (value ?? ""))}
          items={SKILL_ACTIVITY_TYPES.map((entry) => ({
            value: entry.value || "all",
            label: entry.label,
          }))}
        >
          <SelectTrigger className="w-40" aria-label="筛选事件类型">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {SKILL_ACTIVITY_TYPES.map((entry) => (
                <SelectItem key={entry.value || "all"} value={entry.value || "all"}>
                  {entry.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>

        <InputGroup className="w-full sm:w-72">
          <InputGroupAddon>
            <SearchIcon aria-hidden />
          </InputGroupAddon>
          <InputGroupInput
            value={state.skillInput}
            placeholder="按技能名精确过滤（如 a/b/c）"
            aria-label="按技能名过滤"
            onChange={(event) => state.setSkillInput(event.target.value)}
          />
        </InputGroup>

        <Button
          variant="ghost"
          size="sm"
          className="ml-auto"
          onClick={state.resetFilters}
          disabled={!anyFilter}
        >
          <EraserIcon data-icon="inline-start" />
          清除筛选
        </Button>
      </Toolbar>

      <p className="flex items-start gap-1.5 text-xs text-muted-foreground">
        <DatabaseIcon className="mt-0.5 size-3.5 shrink-0" aria-hidden />
        <span>
          下载量基于账本聚合（事件计数，非去重人数）。操作者取自 Hive 审计；账本本身没有
          actor，缺失时显示「系统」。
        </span>
      </p>

      {state.type === "download" || !state.type ? (
        <p className="text-xs text-muted-foreground">
          本页「下载」事件计数合计 <span className="font-medium tabular-nums">{downloadCount}</span>
          （基于账本聚合）。
        </p>
      ) : null}

      {filtered ? (
        <p className="text-xs text-muted-foreground">
          已按技能「{state.skill}」过滤。该过滤在 Hive 侧执行（上游账本没有此参数），分页总数仍为上游全量。
        </p>
      ) : null}

      {query.isPending ? (
        <Card>
          <CardContent>
            <div role="status" aria-label="使用记录加载中">
              <Table>
                <TableBody>
                  <TableSkeletonRows rows={6} columns={7} />
                </TableBody>
              </Table>
            </div>
          </CardContent>
        </Card>
      ) : query.isError ? (
        <SkillsErrorBlock error={query.error} onRetry={() => void query.refetch()} />
      ) : total === 0 || items.length === 0 ? (
        <Card>
          <CardContent>
            <Table>
              <TableBody>
                <TableStateRow columns={7}>
                  <EmptyState
                    icon={<ActivityIcon />}
                    title={anyFilter ? "没有匹配的账本事件" : "还没有使用记录"}
                    description={
                      anyFilter
                        ? "当前类型或技能条件下没有事件；清空筛选查看全部。"
                        : "消费方下载、同步、注入技能时会在这里记账；事件只增不改。"
                    }
                    action={
                      anyFilter ? (
                        <Button variant="outline" onClick={state.resetFilters}>
                          清除筛选
                        </Button>
                      ) : undefined
                    }
                  />
                </TableStateRow>
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      ) : (
        <>
          <EventTable rows={items} />
          <PaginationFooter
            page={state.page}
            pageSize={state.pageSize}
            total={total}
            hrefFor={state.hrefFor}
            onPageChange={state.setPage}
            onPageSizeChange={state.setPageSize}
          />
        </>
      )}
    </div>
  );
}
