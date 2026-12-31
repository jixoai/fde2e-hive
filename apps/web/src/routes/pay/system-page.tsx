// FDE2E Hive web —— 交易系统 `/pay/system`（feat-hive-pay W6）
//
// 结构：PageHeader → 系统状态（GET /api/pay/system/status：status/db/summary/time，
// 只读；有权限即可看）→ 手动查账（仅 pay:admin：选择渠道 → POST /api/pay/jobs
// {kind:"scan_channel", channelId} → 展示任务并轮询 GET /api/pay/jobs/{id} 至完成）→
// 交易审计（仅 pay:admin：GET /api/pay/audit，过滤 pay.* 事件；并提供跳转 /audit 的入口）。
// 五态：骨架 / 空（无渠道时手动查账区给引导）/ 错 / 权限不足（pay:admin 区域）/ 成功。
import { useState } from "react";
import { Link } from "react-router";
import { ActivityIcon, ScrollTextIcon, ServerCogIcon, RefreshCcwIcon } from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { Item, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import { useIsMobile } from "@/hooks/use-mobile";
import { useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import type { PayJob } from "@/lib/pay-api";
import {
  useCreatePayJob,
  usePayAudit,
  usePayChannels,
  usePayJob,
  usePaySystemStatus,
} from "@/routes/pay/pay-hooks";
import {
  PAY_TABLE_TERTIARY,
  PAY_TABLE_TH,
  PAY_TABLE_WRAP,
  PAY_TOUCH_BUTTON,
  PayCardsSkeleton,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
} from "@/routes/pay/pay-shared";
import { PAY_JOB_STATUS, safeMetaText } from "@/routes/pay/pay-format";

const AUDIT_PAGE_SIZE = 10;

function summaryEntries(summary: Record<string, unknown>): Array<{ label: string; value: string }> {
  const labels: Record<string, string> = {
    apps: "交易应用",
    channels: "交易渠道",
    assignedApps: "被分配的应用",
    openOrdersSampled: "待支付订单（采样）",
  };
  return Object.entries(summary).map(([key, value]) => ({
    label: labels[key] ?? key,
    value: safeMetaText(value),
  }));
}

export function SystemPage() {
  const { can } = useCapabilities();
  const isMobile = useIsMobile(1024);
  const canAdmin = can("pay:admin");

  const statusQuery = usePaySystemStatus();
  const channelsQuery = usePayChannels();
  const createJob = useCreatePayJob();
  const [channelId, setChannelId] = useState("");
  const [job, setJob] = useState<PayJob | null>(null);
  const jobQuery = usePayJob(job?.id ?? null, Boolean(job));
  const [auditPage, setAuditPage] = useState(1);
  const auditQuery = usePayAudit(auditPage, AUDIT_PAGE_SIZE, canAdmin);

  const channels = channelsQuery.data?.items ?? [];
  const forbidden = isPayForbidden(statusQuery.error);
  const activeJob = jobQuery.data?.job ?? job;
  const audit = auditQuery.data;
  const auditTotal = audit?.total ?? 0;
  const auditPageCount = Math.max(1, Math.ceil(auditTotal / AUDIT_PAGE_SIZE));

  if (forbidden) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="system">
        <PageHeader eyebrow="业务 · 交易" title="交易系统" description="系统状态、手动查账与审计。" />
        <PayForbidden description="查看交易系统状态需要「查看交易」能力。" />
      </div>
    );
  }

  const startJob = () => {
    if (!channelId) {
      toast.error("请先选择要查账的渠道");
      return;
    }
    createJob.mutate(
      { kind: "scan_channel", channelId },
      {
        onSuccess: (result) => {
          setJob(result.job);
          toast.success("已请求手动查账任务");
        },
        onError: (err) => toast.error(errorMessage(err)),
      },
    );
  };

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="system">
      <PageHeader
        eyebrow="业务 · 交易"
        title="交易系统"
        description="交易系统的运行状态、手动查账任务与交易审计记录；手动查账与审计仅管理员可用。"
        actions={
          <Button
            variant="outline"
            className={`${PAY_TOUCH_BUTTON} max-md:w-full`}
            onClick={() => {
              void statusQuery.refetch();
              void channelsQuery.refetch();
              if (canAdmin) void auditQuery.refetch();
            }}
          >
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
        }
      />

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <ActivityIcon className="size-4 text-muted-foreground" />
            系统状态
          </CardTitle>
          <CardDescription>系统健康与汇总计数。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-4">
          {statusQuery.isPending ? (
            <div role="status" aria-label="系统状态加载中" className="flex flex-col gap-2">
              <Skeleton className="h-6 w-40" />
              <Skeleton className="h-16 w-full" />
            </div>
          ) : statusQuery.isError ? (
            <PayPanelError
              title="交易系统状态暂时无法加载"
              error={statusQuery.error}
              onRetry={() => void statusQuery.refetch()}
            />
          ) : (
            <>
              <div className="flex flex-wrap items-center gap-2 text-sm">
                <StatusBadge
                  tone={statusQuery.data.status === "ok" ? "success" : "danger"}
                  label={statusQuery.data.status === "ok" ? "系统正常" : "系统降级"}
                />
                <StatusBadge
                  tone={statusQuery.data.db === "ok" ? "success" : "danger"}
                  label={statusQuery.data.db === "ok" ? "数据库正常" : "数据库异常"}
                />
                <span className="text-muted-foreground">
                  服务器时间 {formatDateTime(statusQuery.data.time, { seconds: true })}
                </span>
              </div>
              {summaryEntries(statusQuery.data.summary).length > 0 ? (
                <dl className="grid gap-2 sm:grid-cols-2 lg:grid-cols-4">
                  {summaryEntries(statusQuery.data.summary).map((entry) => (
                    <div key={entry.label} className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5 rounded-lg bg-muted/40 px-3 py-2">
                      <dt className="text-xs text-muted-foreground">{entry.label}</dt>
                      <dd className="text-sm font-medium tabular-nums">{entry.value}</dd>
                    </div>
                  ))}
                </dl>
              ) : (
                <p className="text-sm text-muted-foreground">当前账号没有可汇总的交易资源；创建应用/渠道后会出现计数。</p>
              )}
            </>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="flex items-center gap-2">
            <ServerCogIcon className="size-4 text-muted-foreground" />
            手动查账
          </CardTitle>
          <CardDescription>由调度器拉取支付宝账务流水并自动匹配订单。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {!canAdmin ? (
            <p className="text-sm text-muted-foreground">手动查账与任务查询需要「管理交易」能力；当前账号只能查看系统状态。</p>
          ) : channelsQuery.isPending ? (
            <PayCardsSkeleton label="渠道加载中" count={1} />
          ) : channelsQuery.isError ? (
            <PayPanelError
              title="交易渠道暂时无法加载"
              error={channelsQuery.error}
              onRetry={() => void channelsQuery.refetch()}
            />
          ) : channels.length === 0 ? (
            <EmptyState
              icon={<ServerCogIcon />}
              title="还没有可查账的渠道"
              description="先创建交易渠道并配置支付宝凭据，才能发起手动查账。"
              action={<Button className={PAY_TOUCH_BUTTON} render={<Link to="/pay/channels" />} nativeButton={false}>创建交易渠道</Button>}
            />
          ) : (
            <>
              <div className="flex flex-wrap items-end gap-2">
                <div className="flex min-w-52 flex-col gap-1">
                  <span className="text-xs text-muted-foreground">渠道</span>
                  <Select
                    value={channelId || "__none__"}
                    onValueChange={(next) => setChannelId(!next || next === "__none__" ? "" : next)}
                    items={[
                      { value: "__none__", label: "选择渠道" },
                      ...channels.map((channel) => ({ value: channel.id, label: channel.label })),
                    ]}
                  >
                    <SelectTrigger aria-label="选择查账渠道" className={`w-56 ${PAY_TOUCH_BUTTON}`}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="__none__">选择渠道</SelectItem>
                        {channels.map((channel) => (
                          <SelectItem key={channel.id} value={channel.id}>{channel.label}</SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
                <Button className={PAY_TOUCH_BUTTON} onClick={startJob} disabled={createJob.isPending || !channelId}>
                  {createJob.isPending ? <Spinner data-icon="inline-start" /> : null}
                  发起查账任务
                </Button>
              </div>
              {activeJob ? (
                <div className="flex flex-col gap-2 bg-muted/40 p-3">
                  <div className="flex flex-wrap items-center justify-between gap-2">
                    <span className="text-sm font-medium">查账任务</span>
                    <PayStatusBadge
                      meta={PAY_JOB_STATUS[activeJob.status as keyof typeof PAY_JOB_STATUS] ?? { tone: "neutral", label: activeJob.status }}
                      raw={activeJob.status}
                    />
                  </div>
                  <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
                    <span className="font-mono break-all">ID {activeJob.id}</span>
                    <span>创建 {formatDateTime(activeJob.createdAt)}</span>
                    <span>开始 {formatDateTime(activeJob.startedAt)}</span>
                    <span>结束 {formatDateTime(activeJob.finishedAt)}</span>
                  </div>
                  {activeJob.error ? (
                    <p className="text-sm text-danger break-words">错误：{activeJob.error}</p>
                  ) : null}
                  {activeJob.status === "queued" || activeJob.status === "running" ? (
                    <p className="text-xs text-muted-foreground">任务尚未完成，状态会自动更新…</p>
                  ) : null}
                </div>
              ) : null}
            </>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <div className="flex flex-wrap items-start justify-between gap-2">
            <div className="flex flex-col gap-1">
              <CardTitle className="flex items-center gap-2">
                <ScrollTextIcon className="size-4 text-muted-foreground" />
                交易审计
              </CardTitle>
              <CardDescription>交易相关审计事件；完整筛选与详情到审计日志页。</CardDescription>
            </div>
            {canAdmin ? (
              <a className={buttonVariants({ variant: "outline", size: "sm", className: PAY_TOUCH_BUTTON })} href="/audit">
                前往审计日志
              </a>
            ) : null}
          </div>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {!canAdmin ? (
            <p className="text-sm text-muted-foreground">查看交易审计需要「管理交易」能力。</p>
          ) : auditQuery.isPending ? (
            isMobile ? <MobileCardSkeleton rows={3} /> : <PayCardsSkeleton label="交易审计加载中" count={2} />
          ) : auditQuery.isError ? (
            <PayPanelError
              title="交易审计暂时无法加载"
              error={auditQuery.error}
              onRetry={() => void auditQuery.refetch()}
            />
          ) : auditTotal === 0 ? (
            <EmptyState
              icon={<ScrollTextIcon />}
              title="还没有交易审计事件"
              description="应用、渠道、认款与通知操作会记录在这里。"
              action={
                <Button className={PAY_TOUCH_BUTTON} render={<Link to="/pay/orders" />} nativeButton={false}>
                  查看交易订单
                </Button>
              }
            />
          ) : (
            <>
              {isMobile ? (
                <MobileCardList>
                  {(audit?.items ?? []).map((event) => (
                    <Item key={event.id} variant="outline" role="listitem">
                      <ItemContent className="min-w-0">
                        <ItemTitle className="min-w-0 max-w-full truncate">
                          {event.type}
                        </ItemTitle>
                        <ItemDescription>
                          {event.actor?.username || event.actor?.id || "系统"}
                        </ItemDescription>
                        <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs text-muted-foreground">
                          <span>{formatDateTime(event.createdAt, { seconds: true })}</span>
                          {safeMetaText(event.meta?.summary, "") ? (
                            <span className="break-words">{safeMetaText(event.meta?.summary, "")}</span>
                          ) : null}
                        </div>
                      </ItemContent>
                    </Item>
                  ))}
                </MobileCardList>
              ) : (
                <div className={PAY_TABLE_WRAP}>
                  <Table>
                    <TableCaption className="sr-only">交易审计事件列表</TableCaption>
                    <TableHeader className={PAY_TABLE_TH}>
                      <TableRow>
                        <TableHead scope="col">时间</TableHead>
                        <TableHead scope="col">事件类型</TableHead>
                        <TableHead scope="col">操作者</TableHead>
                        <TableHead scope="col" className={PAY_TABLE_TERTIARY}>摘要</TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {(audit?.items ?? []).map((event) => (
                        <TableRow key={event.id}>
                          <TableCell className="tabular-nums whitespace-nowrap">{formatDateTime(event.createdAt, { seconds: true })}</TableCell>
                          <TableCell className="max-w-40 truncate font-mono text-xs" title={event.type}>{event.type}</TableCell>
                          <TableCell>{event.actor?.username || event.actor?.id || "系统"}</TableCell>
                          <TableCell className={PAY_TABLE_TERTIARY}>
                            <span className="line-clamp-1 font-mono text-xs text-muted-foreground">
                              {safeMetaText(event.meta?.summary, Object.keys(event.meta ?? {}).join(", ") || "—")}
                            </span>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}
              <div className="flex flex-wrap items-center justify-between gap-2 px-1">
                <p className="text-sm text-muted-foreground" aria-live="polite">
                  第 {(auditPage - 1) * AUDIT_PAGE_SIZE + 1}–{(auditPage - 1) * AUDIT_PAGE_SIZE + (audit?.items.length ?? 0)} 条，共 {auditTotal} 条
                </p>
                <div className="flex items-center gap-2">
                  <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} disabled={auditPage <= 1} onClick={() => setAuditPage((p) => Math.max(1, p - 1))}>
                    上一页
                  </Button>
                  <span className="text-sm tabular-nums text-muted-foreground">第 {auditPage} / {auditPageCount} 页</span>
                  <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} disabled={auditPage >= auditPageCount} onClick={() => setAuditPage((p) => Math.min(auditPageCount, p + 1))}>
                    下一页
                  </Button>
                </div>
              </div>
            </>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
