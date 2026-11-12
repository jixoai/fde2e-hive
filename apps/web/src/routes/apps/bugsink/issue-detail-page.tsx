// FDE2E Hive web —— 错误监控 · issue 详情（/apps/bugsink/issues/:friendlyId，B4）
//
// 形态：PageHeader（type:value + culprit + 处置动作）→ 双栏（左：堆栈/事件/标签/历史 Tabs；
// 右：Key Info）。处置动作需 `bugtracker:triage`；只读账号看得到全部内容但没有写按钮。
//
// 堆栈契约：BFF 给的是上游服务端渲染的 `stacktraceMd`，本页按**等宽原文**渲染
// （`<pre>`，不做假 Markdown 高亮、不拆分帧结构）——上游文本是什么就展示什么，
// 阅读器可自行搜索；降级时按块提示而不是整页报错。
//
// 历史：上游 service token 写入的 `userDisplayName` 恒为 null，时间线标注「Hive 服务凭据」，
// 操作者认 Hive 审计（design §4.1）。评论前缀 `[Hive/<账号>]` 由 BFF 统一添加。
import { useState } from "react";
import {
  ArrowLeftIcon,
  BellOffIcon,
  CheckCheckIcon,
  ChevronDownIcon,
  ClockIcon,
  HistoryIcon,
  MessageSquareIcon,
  RefreshCcwIcon,
  SendIcon,
  ShieldAlertIcon,
  TagIcon,
  TerminalIcon,
} from "lucide-react";
import { Link, useParams } from "react-router";
import { toast } from "sonner";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorBlock } from "@/components/blocks/error-block";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardAction, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import type { BugsinkAction } from "@/lib/bugsink-api";
import {
  useBugsinkComment,
  useBugsinkEvent,
  useBugsinkIssue,
  useBugsinkIssueAction,
  useBugsinkIssueEvents,
  useBugsinkIssueHistory,
  useBugsinkProjects,
} from "@/lib/bugsink-hooks";
import { CapabilityDenied, CapabilityGate, useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useMe } from "@/lib/hooks";
import {
  IssueStateBadge,
  MUTE_PERIOD_OPTIONS,
  MissingValue,
  PlainTextBlock,
  ReleaseBadge,
  formatCount,
  issueStateMeta,
} from "@/routes/apps/bugsink/bugsink-shared";

/** 历史条目 kind → 人话（未知 kind 回退原文，不假装认识上游枚举）。 */
const HISTORY_KIND_LABEL: Record<string, string> = {
  created: "问题创建",
  resolved: "标记已解决",
  "resolved-in-next-release": "在下一个版本解决",
  "resolved-in-latest-release": "在最新版本解决",
  unresolved: "重新打开",
  muted: "静默",
  unmuted: "取消静默",
  manual_annotation: "评论",
  "issue-comments": "评论",
};

function historyKindLabel(kind: string): string {
  return HISTORY_KIND_LABEL[kind] ?? kind;
}

/** 事件的「可读时间」：优先上游事件时间，缺失回退摄入时间。 */
function eventTime(event: { timestamp: string; ingestedAt: string }): string {
  return event.timestamp || event.ingestedAt;
}

type ActionOptions = { action: BugsinkAction; label: string; periodId?: string };

export function BugsinkIssueDetailPage() {
  const params = useParams();
  const friendlyId = params.friendlyId ? decodeURIComponent(params.friendlyId) : undefined;
  return (
    <div className="flex flex-col gap-4" data-app="bugsink" data-screen="issue-detail">
      <CapabilityGate
        need="bugtracker:read"
        fallback={
          <CapabilityDenied
            need="bugtracker:read"
            title="当前账号没有错误监控权限"
            description="issue 详情需要「读取错误监控」能力，请联系管理员为你的账号开通后重试。"
          />
        }
      >
        <IssueDetailView friendlyId={friendlyId} />
      </CapabilityGate>
    </div>
  );
}

/** 详情主体：查询与写动作只在本组件内挂载（无读权限时不发请求）。 */
function IssueDetailView({ friendlyId }: { friendlyId: string | undefined }) {
  const { can } = useCapabilities();
  const canTriage = can("bugtracker:triage");
  const me = useMe();

  const query = useBugsinkIssue(friendlyId);
  const projects = useBugsinkProjects();
  const [tab, setTab] = useState("stack");
  const events = useBugsinkIssueEvents(friendlyId, tab === "events");
  const history = useBugsinkIssueHistory(friendlyId, tab === "history");
  const action = useBugsinkIssueAction();
  const comment = useBugsinkComment();

  const [eventId, setEventId] = useState<string | null>(null);
  const [commentDraft, setCommentDraft] = useState("");

  const detail = query.data;
  const issue = detail?.issue;
  const project = projects.data?.items.find((item) => item.id === issue?.projectId);
  const username = me.data?.account.username ?? "当前账号";

  const runAction = (options: ActionOptions) => {
    if (!issue) return;
    const period = options.periodId
      ? MUTE_PERIOD_OPTIONS.find((item) => item.id === options.periodId)?.period
      : undefined;
    action.mutate(
      { issueId: issue.friendlyId, action: options.action, period },
      {
        onSuccess: () => toast.success(options.label),
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  const submitComment = () => {
    if (!issue) return;
    const text = commentDraft.trim();
    if (!text) {
      toast.error("评论不能为空");
      return;
    }
    comment.mutate(
      { issueId: issue.friendlyId, comment: text },
      {
        onSuccess: () => {
          setCommentDraft("");
          toast.success("评论已提交，时间线已刷新");
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  if (query.isError) {
    return (
      <div className="flex flex-col gap-4" data-app="bugsink" data-screen="issue-detail">
        <ErrorBlock
          error={query.error}
          title="这条问题暂时无法加载"
          message="issue 详情读取失败；问题本身不会被改动，可重试或返回列表。"
          actions={
            <>
              <Button onClick={() => void query.refetch()}>
                <RefreshCcwIcon data-icon="inline-start" />
                重试
              </Button>
              <Button variant="outline" render={<Link to="/apps/bugsink/issues" />} nativeButton={false}>
                <ArrowLeftIcon data-icon="inline-start" />
                返回问题列表
              </Button>
            </>
          }
        />
      </div>
    );
  }

  if (query.isPending || !issue) {
    return (
      <div className="flex flex-col gap-4" data-app="bugsink" data-screen="issue-detail">
        <div className="flex flex-col gap-2">
          <Skeleton className="h-4 w-40" />
          <Skeleton className="h-7 w-2/3" />
          <Skeleton className="h-4 w-1/2" />
        </div>
        <div className="grid gap-4 lg:grid-cols-[minmax(0,1fr)_22rem]">
          <Skeleton className="h-80 w-full rounded-xl" />
          <Skeleton className="h-80 w-full rounded-xl" />
        </div>
      </div>
    );
  }

  const state = issueStateMeta(issue);
  const backPath = project ? `/apps/bugsink/issues?project=${project.id}` : "/apps/bugsink/issues";

  const primaryAction = issue.isMuted
    ? { action: "unmute" as const, label: "已取消静音" }
    : issue.isResolved
      ? null
      : { action: "resolve" as const, label: "问题已标记解决" };

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-col gap-4">
          <PageHeader
                title={
              <span className="break-words">
                <span className="font-mono text-base text-muted-foreground">
                  {issue.friendlyId}
                </span>
                <span className="text-muted-foreground"> · </span>
                <span className="text-muted-foreground">{issue.type}:</span>{" "}
                {issue.value || "（无异常值）"}
              </span>
            }
            description={
              <span className="block break-all font-mono text-xs">
                {issue.transaction || "未标注位置"}
              </span>
            }
            actions={
              <>
                {canTriage && primaryAction ? (
                  <Button
                    onClick={() => runAction(primaryAction)}
                    disabled={action.isPending}
                  >
                    {action.isPending ? (
                      <Spinner data-icon="inline-start" />
                    ) : issue.isMuted ? (
                      <BellOffIcon data-icon="inline-start" />
                    ) : (
                      <CheckCheckIcon data-icon="inline-start" />
                    )}
                    {issue.isMuted ? "取消静音" : "标记已解决"}
                  </Button>
                ) : null}
                {canTriage ? (
                  <DropdownMenu>
                    <DropdownMenuTrigger
                      render={<Button variant="outline" disabled={action.isPending} />}
                    >
                      更多处置
                      <ChevronDownIcon data-icon="inline-end" />
                    </DropdownMenuTrigger>
                    <DropdownMenuContent align="end" className="w-52">
                      <DropdownMenuGroup>
                        <DropdownMenuLabel>解决</DropdownMenuLabel>
                        <DropdownMenuItem
                          onClick={() => runAction({ action: "resolve", label: "问题已标记解决" })}
                        >
                          直接解决
                        </DropdownMenuItem>
                        <DropdownMenuItem
                          onClick={() =>
                            runAction({ action: "resolve-next", label: "已设为「下一个版本解决」" })
                          }
                        >
                          在下一个版本解决
                        </DropdownMenuItem>
                        <DropdownMenuItem
                          onClick={() =>
                            runAction({ action: "resolve-latest", label: "已设为「最新版本解决」" })
                          }
                        >
                          在最新版本解决
                        </DropdownMenuItem>
                      </DropdownMenuGroup>
                      <DropdownMenuSeparator />
                      <DropdownMenuGroup>
                        <DropdownMenuLabel>静默</DropdownMenuLabel>
                        {MUTE_PERIOD_OPTIONS.map((option) => (
                          <DropdownMenuItem
                            key={option.id}
                            onClick={() =>
                              runAction({
                                action: "mute-for",
                                periodId: option.id,
                                label: `已${option.label}`,
                              })
                            }
                          >
                            {option.label}
                          </DropdownMenuItem>
                        ))}
                      </DropdownMenuGroup>
                      {issue.isMuted ? (
                        <>
                          <DropdownMenuSeparator />
                          <DropdownMenuGroup>
                            <DropdownMenuItem
                              onClick={() => runAction({ action: "unmute", label: "已取消静音" })}
                            >
                              取消静音
                            </DropdownMenuItem>
                          </DropdownMenuGroup>
                        </>
                      ) : null}
                    </DropdownMenuContent>
                  </DropdownMenu>
                ) : null}
                <Button variant="outline" render={<Link to={backPath} />} nativeButton={false}>
                  <ArrowLeftIcon data-icon="inline-start" />
                  问题列表
                </Button>
              </>
            }
          />

          <div className="flex flex-wrap items-center gap-2">
            <IssueStateBadge issue={issue} />
            <ReleaseBadge issue={issue} />
            <StatusBadge
              tone="neutral"
              label={`归并 ${formatCount(issue.digestedEventCount)} 次`}
              description="同一指纹累计的事件次数"
            />
            <StatusBadge
              tone="neutral"
              label={`落库 ${formatCount(issue.storedEventCount)} 条`}
              description="仍可点开的事件数（上游可能已驱逐旧事件）"
            />
            {!canTriage ? (
              <span className="text-xs text-muted-foreground">
                只读：处置需要「处置错误问题」能力
              </span>
            ) : null}
          </div>

          {issue.isMuted ? (
            <Alert>
              <BellOffIcon />
              <AlertTitle>该问题已静默</AlertTitle>
              <AlertDescription>
                {issue.unmuteAfter
                  ? `静默至 ${formatDateTime(issue.unmuteAfter)}，到期后自动恢复通知。`
                  : "静默没有设定自动解除时间；需要恢复通知时手动取消静音。"}
              </AlertDescription>
            </Alert>
          ) : null}

          <div className="grid min-w-0 items-start gap-4 lg:grid-cols-[minmax(0,1fr)_22rem]">
            <Card className="min-w-0">
              <CardContent className="min-w-0">
                <Tabs value={tab} onValueChange={(value) => setTab(String(value))}>
                  <TabsList variant="line" aria-label="issue 详情分区">
                    <TabsTrigger value="stack">堆栈</TabsTrigger>
                    <TabsTrigger value="events">事件</TabsTrigger>
                    <TabsTrigger value="tags">标签</TabsTrigger>
                    <TabsTrigger value="history">历史</TabsTrigger>
                  </TabsList>

                  <TabsContent value="stack" className="flex flex-col gap-2 pt-3">
                    {detail?.stacktraceDegraded ? (
                      <Alert variant="destructive">
                        <ShieldAlertIcon />
                        <AlertTitle>堆栈暂时读不到</AlertTitle>
                        <AlertDescription>
                          上游堆栈读取失败（按块降级）；issue 其它信息正常，可重试。
                          <Button
                            variant="outline"
                            size="sm"
                            className="ml-2"
                            onClick={() => void query.refetch()}
                          >
                            <RefreshCcwIcon data-icon="inline-start" />
                            重试
                          </Button>
                        </AlertDescription>
                      </Alert>
                    ) : null}
                    {detail?.stacktraceMd ? (
                      <>
                        <div className="flex flex-wrap items-center gap-2 text-xs text-muted-foreground">
                          <span className="inline-flex items-center gap-1">
                            <TerminalIcon className="size-3.5" />
                            上游服务端渲染文本（原文展示，不做高亮）
                          </span>
                          <CopyButton
                            value={detail.stacktraceMd}
                            label="复制堆栈原文"
                            showLabel
                            size="sm"
                            variant="outline"
                          />
                        </div>
                        <PlainTextBlock maxHeight="md">{detail.stacktraceMd}</PlainTextBlock>
                      </>
                    ) : detail?.stacktraceDegraded ? null : (
                      <p className="text-sm text-muted-foreground">
                        这条问题没有可展示的堆栈文本（上游未返回或事件已被驱逐）。
                      </p>
                    )}
                  </TabsContent>

                  <TabsContent value="events" className="flex flex-col gap-3 pt-3">
                    <EventsPanel
                      events={events}
                      onOpenEvent={(id) => setEventId(id)}
                    />
                  </TabsContent>

                  <TabsContent value="tags" className="flex flex-col gap-3 pt-3">
                    {detail?.tagsDegraded ? (
                      <Alert>
                        <ShieldAlertIcon />
                        <AlertTitle>标签读取降级</AlertTitle>
                        <AlertDescription>
                          上游标签聚合读取失败；这里只展示已知部分，可稍后刷新。
                        </AlertDescription>
                      </Alert>
                    ) : null}
                    {detail && detail.tags.length > 0 ? (
                      <div className="overflow-hidden rounded-lg border">
                        <Table>
                          <TableCaption className="sr-only">issue 标签聚合</TableCaption>
                          <TableHeader className="bg-muted">
                            <TableRow>
                              <TableHead scope="col">标签键</TableHead>
                              <TableHead scope="col">值</TableHead>
                              <TableHead scope="col" className="text-right">
                                事件数
                              </TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {detail.tags.map((tag) => (
                              <TableRow key={`${tag.key}:${tag.value}`}>
                                <TableCell className="font-mono text-xs">{tag.key}</TableCell>
                                <TableCell className="max-w-96">
                                  <span className="block truncate" title={tag.value}>
                                    {tag.value || "（空值）"}
                                  </span>
                                </TableCell>
                                <TableCell className="text-right tabular-nums text-muted-foreground">
                                  {formatCount(tag.count)}
                                </TableCell>
                              </TableRow>
                            ))}
                          </TableBody>
                        </Table>
                      </div>
                    ) : detail?.tagsDegraded ? null : (
                      <p className="text-sm text-muted-foreground">这个 issue 还没有聚合标签。</p>
                    )}
                  </TabsContent>

                  <TabsContent value="history" className="flex flex-col gap-4 pt-3">
                    <HistoryPanel history={history} />
                    <Separator />
                    <Field>
                      <FieldLabel htmlFor="bugsink-comment">添加评论</FieldLabel>
                      <Textarea
                        id="bugsink-comment"
                        value={commentDraft}
                        onChange={(event) => setCommentDraft(event.target.value)}
                        rows={3}
                        maxLength={4000}
                        placeholder="补充复现路径、修复计划或关联工单…"
                        disabled={!canTriage || comment.isPending}
                      />
                      <FieldDescription>
                        评论以「[Hive/{username}]」前缀写入上游；Hive 审计只记长度与摘要，不记正文。
                      </FieldDescription>
                    </Field>
                    <div className="flex items-center justify-between gap-2">
                      <span className="text-xs text-muted-foreground">
                        {canTriage ? "提交后时间线会自动刷新" : "没有「处置错误问题」能力，评论不可用"}
                      </span>
                      <Button
                        onClick={submitComment}
                        disabled={!canTriage || comment.isPending || commentDraft.trim() === ""}
                      >
                        {comment.isPending ? (
                          <Spinner data-icon="inline-start" />
                        ) : (
                          <SendIcon data-icon="inline-start" />
                        )}
                        添加评论
                      </Button>
                    </div>
                  </TabsContent>
                </Tabs>
              </CardContent>
            </Card>

            <Card className="h-fit">
              <CardHeader>
                <CardTitle>关键信息</CardTitle>
                <CardAction>
                  <StatusBadge tone={state.tone} label={state.label} />
                </CardAction>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                <dl className="grid grid-cols-[auto_minmax(0,1fr)] gap-x-3 gap-y-2 text-sm">
                  <dt className="text-muted-foreground">问题 ID</dt>
                  <dd className="flex min-w-0 items-center gap-1">
                    <span className="truncate font-mono text-xs">{issue.friendlyId}</span>
                    <CopyButton value={issue.friendlyId} label="复制问题 ID" size="icon-xs" />
                  </dd>
                  <dt className="text-muted-foreground">项目</dt>
                  <dd className="min-w-0 truncate">
                    {project ? (
                      <Link
                        to={`/apps/bugsink/issues?project=${project.id}`}
                        className="underline-offset-4 hover:underline"
                      >
                        {project.name}
                      </Link>
                    ) : (
                      <span className="font-mono text-xs">{issue.projectId}</span>
                    )}
                  </dd>
                  <dt className="text-muted-foreground">归并次数</dt>
                  <dd className="tabular-nums">{formatCount(issue.digestedEventCount)}</dd>
                  <dt className="text-muted-foreground">落库事件</dt>
                  <dd className="tabular-nums">{formatCount(issue.storedEventCount)}</dd>
                  <dt className="text-muted-foreground">首次出现</dt>
                  <dd className="min-w-0">
                    <span className="block text-xs" title={formatDateTime(issue.firstSeen)}>
                      {formatDateTime(issue.firstSeen)}
                    </span>
                    <span className="text-xs text-muted-foreground">
                      {formatRelative(issue.firstSeen)}
                    </span>
                  </dd>
                  <dt className="text-muted-foreground">最近出现</dt>
                  <dd className="min-w-0">
                    <span className="block text-xs" title={formatDateTime(issue.lastSeen)}>
                      {formatDateTime(issue.lastSeen)}
                    </span>
                    <span className="text-xs text-muted-foreground">
                      {formatRelative(issue.lastSeen)}
                    </span>
                  </dd>
                  <dt className="text-muted-foreground">release</dt>
                  <dd className="min-w-0">
                    {issue.eventsAt.length > 0 ? (
                      <span className="block break-all font-mono text-xs">
                        {issue.eventsAt.filter(Boolean).join(", ") || "未标注版本"}
                      </span>
                    ) : (
                      <MissingValue />
                    )}
                  </dd>
                  <dt className="text-muted-foreground">静默到期</dt>
                  <dd className="min-w-0 text-xs">
                    {issue.isMuted ? (
                      issue.unmuteAfter ? (
                        formatDateTime(issue.unmuteAfter)
                      ) : (
                        "手动取消"
                      )
                    ) : (
                      <MissingValue />
                    )}
                  </dd>
                </dl>
                <Separator />
                <div className="flex items-start gap-2 text-xs text-muted-foreground">
                  <TagIcon className="mt-0.5 size-3.5 shrink-0" />
                  <span>
                    标签聚合与堆栈由上游服务端渲染；事件数据已由 Hive 脱敏（地址/凭据/URL 查询串）。
                  </span>
                </div>
              </CardContent>
            </Card>
          </div>
      </div>

      <EventDialog eventId={eventId} onOpenChange={(open) => (open ? null : setEventId(null))} />
    </div>
  );
}

/* ------------------------------------------------------------------------- */
/* 事件面板                                                                    */
/* ------------------------------------------------------------------------- */

function EventsPanel({
  events,
  onOpenEvent,
}: {
  events: ReturnType<typeof useBugsinkIssueEvents>;
  onOpenEvent: (eventId: string) => void;
}) {
  const rows = events.data?.pages.flatMap((page) => page.items) ?? [];

  if (events.isError) {
    return (
      <ErrorBlock
        error={events.error}
        title="事件列表暂时无法加载"
        message="读取事件失败；issue 状态与堆栈不受影响，可重试。"
        actions={
          <Button onClick={() => void events.refetch()}>
            <RefreshCcwIcon data-icon="inline-start" />
            重试
          </Button>
        }
      />
    );
  }

  if (events.isPending) {
    return (
      <div className="flex flex-col gap-2" role="status" aria-label="事件加载中">
        {Array.from({ length: 4 }).map((_, index) => (
          <Skeleton key={index} className="h-11 w-full" />
        ))}
      </div>
    );
  }

  if (rows.length === 0) {
    return (
      <p className="text-sm text-muted-foreground">
        这条问题没有可点开的事件（上游可能已驱逐旧事件）。
      </p>
    );
  }

  return (
    <>
      <div className="overflow-hidden rounded-lg border">
        <Table>
          <TableCaption className="sr-only">issue 事件列表</TableCaption>
          <TableHeader className="bg-muted">
            <TableRow>
              <TableHead scope="col">事件</TableHead>
              <TableHead scope="col">发生时间</TableHead>
              <TableHead scope="col" className="max-xl:hidden">
                摄入时间
              </TableHead>
              <TableHead scope="col" className="text-right">
                分组序
              </TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {rows.map((event) => (
              <TableRow
                key={event.id}
                className="cursor-pointer"
                onClick={() => onOpenEvent(event.id)}
              >
                <TableCell>
                  <span className="block truncate font-mono text-xs" title={event.eventId || event.id}>
                    {event.eventId || event.id}
                  </span>
                </TableCell>
                <TableCell className="whitespace-nowrap text-muted-foreground">
                  {formatDateTime(eventTime(event), { seconds: true })}
                </TableCell>
                <TableCell className="whitespace-nowrap text-muted-foreground max-xl:hidden">
                  {formatDateTime(event.ingestedAt, { seconds: true })}
                </TableCell>
                <TableCell className="text-right tabular-nums text-muted-foreground">
                  {formatCount(event.digestOrder)}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      </div>
      {events.hasNextPage ? (
        <Button
          variant="outline"
          onClick={() => void events.fetchNextPage()}
          disabled={events.isFetchingNextPage}
        >
          {events.isFetchingNextPage ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <ChevronDownIcon data-icon="inline-start" />
          )}
          加载更多事件
        </Button>
      ) : null}
    </>
  );
}

/* ------------------------------------------------------------------------- */
/* 历史时间线                                                                  */
/* ------------------------------------------------------------------------- */

function HistoryPanel({ history }: { history: ReturnType<typeof useBugsinkIssueHistory> }) {
  const rows = history.data?.pages.flatMap((page) => page.items) ?? [];

  if (history.isError) {
    return (
      <ErrorBlock
        error={history.error}
        title="时间线暂时无法加载"
        message="读取历史失败；评论与处置记录仍在上游，可重试。"
        actions={
          <Button onClick={() => void history.refetch()}>
            <RefreshCcwIcon data-icon="inline-start" />
            重试
          </Button>
        }
      />
    );
  }

  if (history.isPending) {
    return (
      <div className="flex flex-col gap-2" role="status" aria-label="时间线加载中">
        {Array.from({ length: 3 }).map((_, index) => (
          <Skeleton key={index} className="h-12 w-full" />
        ))}
      </div>
    );
  }

  if (rows.length === 0) {
    return <p className="text-sm text-muted-foreground">还没有状态变更或评论记录。</p>;
  }

  return (
    <ol className="flex flex-col gap-3">
      {rows.map((item) => {
        const isComment = item.kind === "manual_annotation" || item.kind === "issue-comments";
        return (
          <li key={item.id} className="flex gap-2.5">
            <span className="mt-0.5 flex size-6 shrink-0 items-center justify-center rounded-full bg-muted text-muted-foreground">
              {isComment ? (
                <MessageSquareIcon className="size-3.5" />
              ) : item.kind.includes("resolve") ? (
                <CheckCheckIcon className="size-3.5" />
              ) : item.kind.includes("mute") ? (
                <BellOffIcon className="size-3.5" />
              ) : item.kind === "created" ? (
                <HistoryIcon className="size-3.5" />
              ) : (
                <ClockIcon className="size-3.5" />
              )}
            </span>
            <div className="flex min-w-0 flex-col gap-0.5">
              <div className="flex flex-wrap items-baseline gap-2">
                <span className="text-sm font-medium">{historyKindLabel(item.kind)}</span>
                <span className="text-xs text-muted-foreground">
                  {item.userDisplayName ?? "Hive 服务凭据"}
                </span>
                <span className="text-xs text-muted-foreground" title={formatDateTime(item.timestamp, { seconds: true })}>
                  {formatDateTime(item.timestamp)}
                </span>
              </div>
              {item.comment ? (
                <p className="break-words text-sm text-foreground">{item.comment}</p>
              ) : item.triggeringEvent ? (
                <p className="font-mono text-xs text-muted-foreground">
                  触发事件 {item.triggeringEvent}
                </p>
              ) : null}
            </div>
          </li>
        );
      })}
    </ol>
  );
}

/* ------------------------------------------------------------------------- */
/* 事件详情对话框                                                              */
/* ------------------------------------------------------------------------- */

function EventDialog({
  eventId,
  onOpenChange,
}: {
  eventId: string | null;
  onOpenChange: (open: boolean) => void;
}) {
  const query = useBugsinkEvent(eventId);
  /* 先取出 refetch：后面分支把 query 收窄成 never 时仍能绑定重试回调。 */
  const retry = () => void query.refetch();
  const event = query;

  return (
    <Dialog open={eventId !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-2xl">
        <DialogHeader>
          <DialogTitle>事件详情</DialogTitle>
          <DialogDescription className="break-all font-mono text-xs">
            {event.data?.eventId || eventId}
          </DialogDescription>
        </DialogHeader>
        {event.isError ? (
          <ErrorBlock
            error={event.error}
            title="事件详情暂时无法加载"
            message="上游事件读取失败，可重试。"
            actions={
              <Button onClick={retry}>
                <RefreshCcwIcon data-icon="inline-start" />
                重试
              </Button>
            }
          />
        ) : event.isPending ? (
          <div className="flex flex-col gap-2" role="status" aria-label="事件详情加载中">
            <Skeleton className="h-5 w-40" />
            <Skeleton className="h-48 w-full" />
          </div>
        ) : event.data ? (
          <div className="flex max-h-96 flex-col gap-3 overflow-y-auto">
            <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
              <span>发生 {formatDateTime(eventTime(event.data), { seconds: true })}</span>
              <span>摄入 {formatDateTime(event.data.ingestedAt, { seconds: true })}</span>
            </div>
            <section className="flex flex-col gap-1">
              <h3 className="text-sm font-medium">堆栈</h3>
              {event.data.stacktraceMd ? (
                <PlainTextBlock maxHeight="md">{event.data.stacktraceMd}</PlainTextBlock>
              ) : (
                <p className="text-sm text-muted-foreground">该事件没有堆栈文本。</p>
              )}
            </section>
            <section className="flex flex-col gap-1">
              <h3 className="text-sm font-medium">事件数据（已脱敏）</h3>
              <PlainTextBlock maxHeight="md">
                {JSON.stringify(event.data.data, null, 2)}
              </PlainTextBlock>
            </section>
          </div>
        ) : (
          <EmptyState
            className="border-0"
            icon={<ShieldAlertIcon />}
            title="没有拿到事件内容"
            description="上游返回了空事件；可以关闭后重试。"
            action={
              <Button variant="outline" onClick={retry}>
                重试
              </Button>
            }
          />
        )}
      </DialogContent>
    </Dialog>
  );
}
