// FDE2E Hive web —— 错误监控 · 问题列表（/apps/bugsink/issues，hive-app-integrations B4）
//
// 形态：PageHeader → 状态 Tabs（未处理/已解决/已静默）→ Toolbar（项目/搜索/排序/刷新）
// → 选择条（批量处置，≤50）→ 官方 Table（桌面）或 390 卡片列表 → 游标翻页页脚。
//
// 数据契约：`GET /api/apps/bugsink/issues?project=&status=&q=&sort=&cursor=`（cursor 透传上游，
// 响应只有 hasMore，**没有 total**）。筛选进 URL（可分享/回退），游标只存内存态。
//
// API gap（不造假）：BFF 未提供 sparkline / 按小时桶的事件计数，所以本页**不渲染事件密度曲线**，
// 只显示真实的归并次数与仍落库事件数；补数据需求记在交付报告 API gap 一节。
import { useEffect, useMemo, useState } from "react";
import {
  ArrowLeftIcon,
  BugIcon,
  ChevronDownIcon,
  ChevronRightIcon,
  EyeOffIcon,
  RefreshCcwIcon,
  SearchIcon,
} from "lucide-react";
import { Link, useNavigate, useSearchParams } from "react-router";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorBlock } from "@/components/blocks/error-block";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Item, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useIsMobile } from "@/hooks/use-mobile";
import type { BugsinkIssueSort, BugsinkIssueStatus } from "@/lib/bugsink-api";
import {
  useBugsinkBatch,
  useBugsinkIssueAction,
  useBugsinkIssues,
  useBugsinkProjects,
} from "@/lib/bugsink-hooks";
import { CapabilityDenied, CapabilityGate, useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useDebouncedValue } from "@/lib/hooks";
import {
  BUGSINK_BATCH_LIMIT,
  IssueStateBadge,
  MUTE_PERIOD_OPTIONS,
  ReleaseBadge,
  formatCount,
} from "@/routes/apps/bugsink/bugsink-shared";

const STATUS_TABS: ReadonlyArray<{ value: BugsinkIssueStatus; label: string }> = [
  { value: "unresolved", label: "未处理" },
  { value: "resolved", label: "已解决" },
  { value: "muted", label: "已静默" },
];

const SORTS: ReadonlyArray<{ id: string; label: string; sort: BugsinkIssueSort; order: "asc" | "desc" }> = [
  { id: "last", label: "最近发生", sort: "last_seen", order: "desc" },
  { id: "events", label: "出现最多", sort: "most_events", order: "desc" },
  { id: "digest", label: "最早分组", sort: "digest_order", order: "asc" },
];

function parseStatus(raw: string | null): BugsinkIssueStatus {
  return raw === "resolved" || raw === "muted" || raw === "unresolved" ? raw : "unresolved";
}

function parseSort(raw: string | null): (typeof SORTS)[number] {
  return SORTS.find((option) => option.id === raw) ?? SORTS[0];
}

export function issueDetailPath(friendlyId: string): string {
  return `/apps/bugsink/issues/${encodeURIComponent(friendlyId)}`;
}

export function BugsinkIssuesPage() {
  return (
    <div className="flex flex-col gap-4" data-app="bugsink" data-screen="issues">
      <CapabilityGate
        need="bugtracker:read"
        fallback={
          <CapabilityDenied
            need="bugtracker:read"
            title="当前账号没有错误监控权限"
            description="问题列表需要「读取错误监控」能力，请联系管理员为你的账号开通后重试。"
          />
        }
      >
        <IssuesView />
      </CapabilityGate>
    </div>
  );
}

/** 问题列表主体：查询/选择/批量只在本组件挂载（无读权限时不发请求）。 */
function IssuesView() {
  const isMobile = useIsMobile();
  const navigate = useNavigate();
  const { can } = useCapabilities();
  const canTriage = can("bugtracker:triage");

  const [params, setParams] = useSearchParams();
  const project = params.get("project") ?? "";
  const status = parseStatus(params.get("status"));
  const search = params.get("q") ?? "";
  const sortOption = parseSort(params.get("sort"));

  const [searchInput, setSearchInput] = useState(search);
  const debouncedSearch = useDebouncedValue(searchInput.trim(), 300);

  const commit = (patch: Record<string, string | null>) => {
    const next = new URLSearchParams(params);
    for (const [key, value] of Object.entries(patch)) {
      if (value === null || value === "") next.delete(key);
      else next.set(key, value);
    }
    setParams(next, { replace: true });
  };

  /* 输入框 → URL（防抖 300ms）；URL 外部变化时输入框对齐回来（回退/分享链接）。 */
  useEffect(() => {
    if (debouncedSearch === (params.get("q") ?? "")) return;
    const next = new URLSearchParams(params);
    if (debouncedSearch) next.set("q", debouncedSearch);
    else next.delete("q");
    setParams(next, { replace: true });
  }, [debouncedSearch, params, setParams]);

  useEffect(() => {
    const urlSearch = params.get("q") ?? "";
    setSearchInput((current) => (current.trim() === urlSearch ? current : urlSearch));
  }, [params]);

  const query = useBugsinkIssues({
    project,
    status,
    q: search,
    sort: sortOption.sort,
    order: sortOption.order,
  });
  const projects = useBugsinkProjects();

  const rows = useMemo(
    () => query.data?.pages.flatMap((page) => page.items) ?? [],
    [query.data],
  );
  const currentProject = projects.data?.items.find(
    (item) => String(item.id) === project || item.slug === project,
  );

  /* 选择态与筛选同寿：换项目/状态/搜索/排序就清空，避免对看不见的行下手。 */
  const [selected, setSelected] = useState<Set<string>>(() => new Set());
  useEffect(() => {
    setSelected(new Set());
  }, [project, status, search, sortOption.id]);

  const batch = useBugsinkBatch();
  const action = useBugsinkIssueAction();
  const [batchBusy, setBatchBusy] = useState(false);

  const toggleOne = (friendlyId: string) => {
    const next = new Set(selected);
    if (next.has(friendlyId)) {
      next.delete(friendlyId);
    } else if (next.size >= BUGSINK_BATCH_LIMIT) {
      toast.error(`一次最多处置 ${BUGSINK_BATCH_LIMIT} 个问题，请先取消部分选择`);
      return;
    } else {
      next.add(friendlyId);
    }
    setSelected(next);
  };

  const toggleAll = () => {
    const visible = rows.map((row) => row.friendlyId);
    const allSelected = visible.length > 0 && visible.every((id) => selected.has(id));
    if (allSelected) {
      const next = new Set(selected);
      for (const id of visible) next.delete(id);
      setSelected(next);
      return;
    }
    const next = new Set(selected);
    let truncated = false;
    for (const id of visible) {
      if (next.has(id)) continue;
      if (next.size >= BUGSINK_BATCH_LIMIT) {
        truncated = true;
        break;
      }
      next.add(id);
    }
    setSelected(next);
    if (truncated) {
      toast.error(`一次最多处置 ${BUGSINK_BATCH_LIMIT} 个问题，只选中了前 ${BUGSINK_BATCH_LIMIT} 个`);
    }
  };

  const selectedIds = useMemo(() => [...selected], [selected]);

  const runBatchResolve = async () => {
    if (selectedIds.length === 0) return;
    setBatchBusy(true);
    try {
      const result = await batch.mutateAsync(
        selectedIds.map((issueId) => ({ issueId, action: "resolve" as const })),
      );
      if (result.failedCount === 0) {
        toast.success(`已解决 ${formatCount(result.okCount)} 个问题`);
      } else {
        toast.error(
          `已解决 ${formatCount(result.okCount)} 个，${formatCount(result.failedCount)} 个失败；失败项保持原状态`,
        );
      }
      setSelected(new Set());
    } catch (error) {
      toast.error(errorMessage(error));
    } finally {
      setBatchBusy(false);
    }
  };

  /**
   * 批量静默：BFF 的批量接口只透传 action（没有周期体），所以带时长的静默逐条调用单条动作接口
   * （mute-for + periodName/nrOfPeriods），顺序执行以免冲击上游；失败项逐条汇总。
   * （API gap：批量接口补齐周期参数后可收敛成一次请求。）
   */
  const runBatchMute = async (periodId: string) => {
    const option = MUTE_PERIOD_OPTIONS.find((item) => item.id === periodId);
    if (!option || selectedIds.length === 0) return;
    setBatchBusy(true);
    let ok = 0;
    const failed: string[] = [];
    try {
      for (const issueId of selectedIds) {
        try {
          await action.mutateAsync({ issueId, action: "mute-for", period: option.period });
          ok += 1;
        } catch {
          failed.push(issueId);
        }
      }
      if (failed.length === 0) {
        toast.success(`已静默 ${formatCount(ok)} 个问题（${option.label}）`);
      } else {
        toast.error(
          `${formatCount(ok)} 个已静默，${formatCount(failed.length)} 个失败：${failed
            .slice(0, 3)
            .join("、")}${failed.length > 3 ? "…" : ""}`,
        );
      }
      setSelected(new Set());
    } finally {
      setBatchBusy(false);
    }
  };

  const projectItems = [
    { label: "全部项目", value: "all" },
    ...(projects.data?.items ?? []).map((item) => ({ label: item.name, value: String(item.id) })),
  ];

  const emptyView = (
    <EmptyState
      className="border-0"
      icon={<BugIcon />}
      title="当前筛选下没有问题"
      description={
        status === "unresolved"
          ? "没有未处理的问题；切换状态或清空搜索可以查看其它问题。"
          : "调整状态或搜索词后再试，也可以回到项目列表换一个项目。"
      }
      action={
        <Button
          variant="outline"
          onClick={() => {
            setSearchInput("");
            commit({ q: null, status: null, project: null });
          }}
        >
          清空筛选
        </Button>
      }
      secondaryAction={
        <Button render={<Link to="/apps/bugsink" />} nativeButton={false}>
          返回项目列表
        </Button>
      }
    />
  );

  const headerActions = (
    <Button variant="outline" render={<Link to="/apps/bugsink" />} nativeButton={false}>
      <ArrowLeftIcon data-icon="inline-start" />
      项目列表
    </Button>
  );

  const content = (
    <>
      <PageHeader
        title={currentProject ? currentProject.name : "全部问题"}
        description="按状态查看异常：计数区分「归并次数」与「仍落库事件」；选中后批量处置，行内进入详情。"
        actions={headerActions}
      />

      <ListPageLayout
        toolbar={
          <>
            <Toolbar>
              {STATUS_TABS.length > 0 ? (
                <Tabs
                  value={status}
                  onValueChange={(value) => commit({ status: String(value) === "unresolved" ? null : String(value) })}
                >
                  <TabsList variant="line" aria-label="按状态筛选问题">
                    {STATUS_TABS.map((tab) => (
                      <TabsTrigger key={tab.value} value={tab.value}>
                        {tab.label}
                      </TabsTrigger>
                    ))}
                  </TabsList>
                </Tabs>
              ) : null}

              <Select
                value={project || "all"}
                onValueChange={(value) => commit({ project: String(value) === "all" ? null : String(value) })}
                items={projectItems}
              >
                <SelectTrigger className="w-40" aria-label="按项目筛选问题">
                  <SelectValue placeholder="全部项目" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {projectItems.map((item) => (
                      <SelectItem key={item.value} value={item.value}>
                        {item.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>

              <InputGroup className="w-full sm:w-64">
                <InputGroupAddon>
                  <SearchIcon />
                </InputGroupAddon>
                <InputGroupInput
                  aria-label="搜索问题"
                  placeholder="搜索 friendly id、类型或位置"
                  value={searchInput}
                  onChange={(event) => setSearchInput(event.target.value)}
                />
              </InputGroup>

              <Select
                value={sortOption.id}
                onValueChange={(value) => commit({ sort: String(value) === "last" ? null : String(value) })}
                items={SORTS.map((option) => ({ label: option.label, value: option.id }))}
              >
                <SelectTrigger className="w-32" aria-label="排序方式">
                  <SelectValue placeholder="最近发生" />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {SORTS.map((option) => (
                      <SelectItem key={option.id} value={option.id}>
                        {option.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>

              <Button
                variant="outline"
                className="ml-auto"
                onClick={() => void query.refetch()}
                disabled={query.isFetching}
              >
                {query.isFetching ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <RefreshCcwIcon data-icon="inline-start" />
                )}
                刷新
              </Button>
            </Toolbar>

            {canTriage && selected.size > 0 ? (
              <div
                role="status"
                className="flex flex-wrap items-center gap-2 rounded-lg bg-muted/50 px-3 py-2"
              >
                <span className="text-sm font-medium">
                  已选择 {formatCount(selected.size)} 个问题
                </span>
                <span className="text-xs text-muted-foreground">
                  一次最多 {BUGSINK_BATCH_LIMIT} 个 · 处置会立即写入上游状态
                </span>
                <div className="ml-auto flex flex-wrap items-center gap-2">
                  <Button size="sm" onClick={() => void runBatchResolve()} disabled={batchBusy}>
                    {batchBusy ? <Spinner data-icon="inline-start" /> : null}
                    标记已解决
                  </Button>
                  <DropdownMenu>
                    <DropdownMenuTrigger render={<Button size="sm" variant="outline" disabled={batchBusy} />}>
                      静默
                      <ChevronDownIcon data-icon="inline-end" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="w-44">
                      {MUTE_PERIOD_OPTIONS.map((option) => (
                        <DropdownMenuItem
                          key={option.id}
                          onClick={() => void runBatchMute(option.id)}
                        >
                          {option.label}
                        </DropdownMenuItem>
                      ))}
                      <DropdownMenuSeparator />
                      <DropdownMenuItem onClick={() => setSelected(new Set())}>
                        取消选择
                      </DropdownMenuItem>
                    </DropdownMenuContent>
                  </DropdownMenu>
                  <Button size="sm" variant="ghost" onClick={() => setSelected(new Set())}>
                    取消
                  </Button>
                </div>
              </div>
            ) : null}
          </>
        }
        isEmpty={query.isPending || query.isError || rows.length === 0}
        footer={
          query.isError ? undefined : (
          <div className="flex flex-wrap items-center justify-between gap-2">
            <p className="text-xs text-muted-foreground">
              已载入 {formatCount(rows.length)} 条
              {query.hasNextPage ? "，还有更多" : "，已到末尾"} · 上游不提供总数（按游标翻页）
            </p>
            {query.hasNextPage ? (
              <Button
                variant="outline"
                onClick={() => void query.fetchNextPage()}
                disabled={query.isFetchingNextPage}
              >
                {query.isFetchingNextPage ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <ChevronDownIcon data-icon="inline-start" />
                )}
                加载更多
              </Button>
            ) : null}
          </div>
          )
        }
      >
        {query.isError ? (
          <ErrorBlock
            error={query.error}
            title="问题列表暂时无法加载"
            message="读取 issue 失败；状态筛选与搜索条件仍保留，可重试。"
            actions={
              <Button onClick={() => void query.refetch()}>
                <RefreshCcwIcon data-icon="inline-start" />
                重试
              </Button>
            }
          />
        ) : isMobile ? (
          query.isPending ? (
            <MobileCardSkeleton />
          ) : rows.length === 0 ? (
            emptyView
          ) : (
            <MobileCardList>
              {rows.map((issue) => {
                const checked = selected.has(issue.friendlyId);
                return (
                  <Item
                    variant="outline"
                    key={issue.id}
                    className="cursor-pointer"
                    onClick={() => navigate(issueDetailPath(issue.friendlyId))}
                  >
                    <ItemContent className="min-w-0">
                      <div className="flex min-w-0 items-start gap-2">
                        {canTriage ? (
                          <span onClick={(event) => event.stopPropagation()}>
                            {/* 触控热区 44px：只扩命中区，不改官方勾选件几何 */}
                            <Checkbox
                              checked={checked}
                              onCheckedChange={() => toggleOne(issue.friendlyId)}
                              aria-label={`选择 ${issue.friendlyId}`}
                              className="mt-1 after:-inset-3.5"
                            />
                          </span>
                        ) : null}
                        <div className="flex min-w-0 flex-1 flex-col gap-1">
                          <ItemTitle className="min-w-0">
                            <Link
                              to={issueDetailPath(issue.friendlyId)}
                              className="underline-offset-4 hover:underline"
                            >
                              <span className="font-mono text-xs text-muted-foreground">
                                {issue.friendlyId}
                              </span>
                              <span aria-hidden="true"> · </span>
                              <span className="break-words">{issue.type}</span>
                            </Link>
                          </ItemTitle>
                          <ItemDescription className="break-words">
                            {issue.value || "（无异常值）"}
                          </ItemDescription>
                          <span className="break-all text-xs text-muted-foreground">
                            {issue.transaction || "未标注位置"}
                          </span>
                        </div>
                      </div>
                      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                        <span className="tabular-nums">
                          归并 {formatCount(issue.digestedEventCount)} 次
                        </span>
                        <span className="tabular-nums">
                          落库 {formatCount(issue.storedEventCount)} 条
                        </span>
                        <span>首次 {formatDateTime(issue.firstSeen)}</span>
                        <span>最近 {formatRelative(issue.lastSeen)}</span>
                      </div>
                      <div className="flex flex-wrap items-center gap-1.5">
                        <IssueStateBadge issue={issue} />
                        <ReleaseBadge issue={issue} />
                      </div>
                    </ItemContent>
                    <ChevronRightIcon
                      aria-hidden="true"
                      className="mt-1 size-4 shrink-0 self-start text-muted-foreground"
                    />
                  </Item>
                );
              })}
            </MobileCardList>
          )
        ) : (
          <div className="overflow-hidden rounded-lg border">
            {/* table-fixed + 显式列宽：1440 全列可读、1024 只隐藏次列（时间段/release），
                任何断点都不出现表格内横向裁切（VISUAL-CONTRACT §3.2 列优先级）。 */}
            <Table className="table-fixed">
              <TableCaption className="sr-only">错误 issue 列表</TableCaption>
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead scope="col" className="w-10">
                    {canTriage ? (
                      <Checkbox
                        checked={
                          rows.length > 0 && rows.every((row) => selected.has(row.friendlyId))
                        }
                        onCheckedChange={toggleAll}
                        aria-label="选择当前列表的全部问题（最多 50 个）"
                      />
                    ) : (
                      <span className="sr-only">选择</span>
                    )}
                  </TableHead>
                  <TableHead scope="col">问题</TableHead>
                  <TableHead scope="col" className="w-24 text-right">
                    发生次数
                  </TableHead>
                  <TableHead scope="col" className="w-32 max-xl:hidden">
                    首次出现
                  </TableHead>
                  <TableHead scope="col" className="w-32 max-xl:hidden">
                    最近出现
                  </TableHead>
                  <TableHead scope="col" className="w-32 max-xl:hidden">
                    release
                  </TableHead>
                  <TableHead scope="col" className="w-12">
                    <span className="sr-only">操作</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.isPending ? (
                  <TableSkeletonRows columns={7} twoLineFirstCell />
                ) : rows.length === 0 ? (
                  <TableStateRow columns={7}>{emptyView}</TableStateRow>
                ) : (
                  rows.map((issue) => (
                    <TableRow
                      key={issue.id}
                      className="group cursor-pointer"
                      onClick={() => navigate(issueDetailPath(issue.friendlyId))}
                    >
                      <TableCell onClick={(event) => event.stopPropagation()}>
                        {canTriage ? (
                          <Checkbox
                            checked={selected.has(issue.friendlyId)}
                            onCheckedChange={() => toggleOne(issue.friendlyId)}
                            aria-label={`选择 ${issue.friendlyId}`}
                          />
                        ) : null}
                      </TableCell>
                      <TableCell>
                        <div className="flex min-w-0 flex-col">
                          <span className="flex min-w-0 items-center gap-1.5">
                            <Link
                              to={issueDetailPath(issue.friendlyId)}
                              className="shrink-0 font-mono text-xs text-muted-foreground underline-offset-4 hover:underline"
                              onClick={(event) => event.stopPropagation()}
                            >
                              {issue.friendlyId}
                            </Link>
                            {issue.isMuted ? (
                              <span className="inline-flex shrink-0 items-center gap-1 text-xs text-info">
                                <EyeOffIcon className="size-3" />
                                已静默
                              </span>
                            ) : null}
                            <span className="shrink-0 text-sm font-medium">{issue.type}</span>
                            <span
                              className="min-w-0 flex-1 truncate text-sm text-muted-foreground"
                              title={issue.value}
                            >
                              {issue.value}
                            </span>
                          </span>
                          <span className="flex min-w-0 items-center gap-1.5 text-xs text-muted-foreground">
                            <span className="min-w-0 flex-1 truncate" title={issue.transaction}>
                              {issue.transaction || "未标注位置"}
                            </span>
                          </span>
                        </div>
                      </TableCell>
                      <TableCell className="text-right">
                        <span className="flex flex-col items-end tabular-nums">
                          <span title="归并后的事件次数">{formatCount(issue.digestedEventCount)}</span>
                          <span
                            className="text-xs text-muted-foreground"
                            title="仍可点开的事件数（上游可能已驱逐旧事件）"
                          >
                            落库 {formatCount(issue.storedEventCount)}
                          </span>
                        </span>
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-muted-foreground max-xl:hidden">
                        <span title={formatDateTime(issue.firstSeen)}>
                          {formatRelative(issue.firstSeen)}
                        </span>
                      </TableCell>
                      <TableCell className="whitespace-nowrap text-muted-foreground max-xl:hidden">
                        <span title={formatDateTime(issue.lastSeen)}>
                          {formatRelative(issue.lastSeen)}
                        </span>
                      </TableCell>
                      <TableCell className="max-xl:hidden">
                        <ReleaseBadge issue={issue} />
                      </TableCell>
                      <TableCell>
                        <div className="flex justify-end">
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`查看 ${issue.friendlyId} 详情`}
                            render={<Link to={issueDetailPath(issue.friendlyId)} />}
                            nativeButton={false}
                            onClick={(event) => event.stopPropagation()}
                          >
                            <ChevronRightIcon />
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>
    </>
  );

  return content;
}
