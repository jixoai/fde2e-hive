// FDE2E Hive web —— 治理收件箱（/apps/skills?view=inbox，hive-app-integrations S4）
//
// 三块聚合：待发布（scanned）/ 反馈 / 缺口。BFF 按块降级（`degraded`），本页也按块
// 呈现失败——一块读不出不遮另外两块。
//
// 治理写操作（发布 / 下架 / 吊销）是设计目标，但 BFF v1 只读：菜单项**禁用**并注明
// 「治理写操作待接入」，不造假成功、不发假请求。
import { useState } from "react";
import { Link } from "react-router";
import {
  AlertTriangleIcon,
  CheckCheckIcon,
  InboxIcon,
  TrendingUpIcon,
} from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { MobileCardList } from "@/components/blocks/mobile-card-list";
import { RowActions } from "@/components/blocks/row-actions";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useSkillsInbox } from "@/lib/skills-hooks";
import {
  feedbackStatusLabel,
  type SkillCard,
  type SkillFeedback,
  type SkillInboxResponse,
} from "@/lib/skills-api";
import {
  FactRow,
  ScanStatusBadge,
  SkillStateBadge,
  SkillsErrorBlock,
} from "@/routes/apps/skills/skills-shared";

function DegradedNotice({
  blocks,
  onRetry,
}: {
  blocks: string[];
  onRetry: () => void;
}) {
  const labels: Record<string, string> = {
    pendingPublish: "待发布",
    feedback: "反馈",
    miss: "缺口",
  };
  return (
    <Alert>
      <AlertTriangleIcon aria-hidden />
      <AlertTitle>部分数据未读取</AlertTitle>
      <AlertDescription>
        <p>
          {blocks.map((block) => labels[block] ?? block).join("、")}
          读取失败；其余区块已正常加载。可重试整块收件箱。
        </p>
        <Button variant="outline" size="sm" className="mt-2" onClick={onRetry}>
          重试
        </Button>
      </AlertDescription>
    </Alert>
  );
}

function BlockDegraded({ block }: { block: string }) {
  const labels: Record<string, string> = {
    pendingPublish: "待发布",
    feedback: "反馈",
    miss: "缺口",
  };
  return (
    <EmptyState
      icon={<AlertTriangleIcon />}
      title={`${labels[block] ?? block}数据未读取`}
      description="该聚合块读取失败（上游可能不可用或凭据不足）；其他区块不受影响。"
    />
  );
}

function PendingTable({ rows }: { rows: SkillCard[] }) {
  return (
    <Card>
      <CardContent className="flex flex-col gap-3">
        <div className="hidden md:block">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>技能</TableHead>
                <TableHead className="w-24">版本</TableHead>
                <TableHead className="w-36">扫描</TableHead>
                <TableHead className="w-24">发现项</TableHead>
                <TableHead className="w-40">更新时间</TableHead>
                <TableHead className="w-14 text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {rows.map((card) => {
                const findings = card.scanFindings?.length ?? 0;
                return (
                  <TableRow key={card.name}>
                    <TableCell>
                      <div className="flex min-w-0 flex-col gap-0.5">
                        <Link
                          to={`/apps/skills/${encodeURIComponent(card.name)}`}
                          className="font-mono text-sm break-all hover:underline"
                        >
                          {card.name}
                        </Link>
                        <span className="line-clamp-1 text-xs text-muted-foreground">
                          {card.description || "无简介"}
                        </span>
                      </div>
                    </TableCell>
                    <TableCell className="font-mono text-xs">{card.version}</TableCell>
                    <TableCell>
                      <span className="flex flex-wrap items-center gap-1.5">
                        <ScanStatusBadge exec={card.exec} />
                        <SkillStateBadge card={card} />
                      </span>
                    </TableCell>
                    <TableCell>
                      {findings > 0 ? (
                        <StatusBadge tone="warning" label={`${findings} 项`} />
                      ) : (
                        <span className="text-xs text-muted-foreground">0</span>
                      )}
                    </TableCell>
                    <TableCell
                      className="text-xs whitespace-nowrap text-muted-foreground"
                      title={formatDateTime(card.updatedAt, { seconds: true })}
                    >
                      {formatRelative(card.updatedAt)}
                    </TableCell>
                    <TableCell className="text-right">
                      <RowActions label={`${card.name} 的治理操作`}>
                        <DropdownMenuItem render={<Link to={`/apps/skills/${encodeURIComponent(card.name)}`} />}>
                          查看详情
                        </DropdownMenuItem>
                        <DropdownMenuSeparator />
                        <DropdownMenuItem disabled>发布（治理写操作待接入）</DropdownMenuItem>
                        <DropdownMenuItem disabled>下架（治理写操作待接入）</DropdownMenuItem>
                        <DropdownMenuItem disabled>吊销（治理写操作待接入）</DropdownMenuItem>
                      </RowActions>
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        </div>

        <MobileCardList>
          {rows.map((card) => (
            <div
              key={`m-${card.name}`}
              className="flex flex-col gap-2 rounded-lg border p-3 md:hidden"
            >
              <div className="flex items-start justify-between gap-2">
                <Link
                  to={`/apps/skills/${encodeURIComponent(card.name)}`}
                  className="min-w-0 font-mono text-sm break-all hover:underline"
                >
                  {card.name}
                </Link>
                <RowActions label={`${card.name} 的治理操作`} size="icon-lg">
                  <DropdownMenuItem render={<Link to={`/apps/skills/${encodeURIComponent(card.name)}`} />}>
                    查看详情
                  </DropdownMenuItem>
                  <DropdownMenuSeparator />
                  <DropdownMenuItem disabled>发布（治理写操作待接入）</DropdownMenuItem>
                </RowActions>
              </div>
              <p className="line-clamp-2 text-xs text-muted-foreground">
                {card.description || "无简介"}
              </p>
              <div className="flex flex-wrap items-center gap-1.5">
                <Badge variant="outline" className="font-mono">
                  v{card.version}
                </Badge>
                <ScanStatusBadge exec={card.exec} />
                {card.scanFindings && card.scanFindings.length > 0 ? (
                  <StatusBadge tone="warning" label={`${card.scanFindings.length} 项发现`} />
                ) : null}
              </div>
            </div>
          ))}
        </MobileCardList>

        <p className="border-t pt-3 text-xs text-muted-foreground">
          发布 / 下架 / 吊销是设计目标；BFF v1 只读，治理写操作待接入。
        </p>
      </CardContent>
    </Card>
  );
}

function FeedbackList({ rows }: { rows: SkillFeedback[] }) {
  if (rows.length === 0) {
    return (
      <EmptyState
        icon={<CheckCheckIcon />}
        title="没有待处理反馈"
        description="目录与表单提交的反馈会进入这里，并关联到具体技能。"
      />
    );
  }
  return (
    <Card>
      <CardContent className="flex flex-col divide-y">
        {rows.map((item) => (
          <div key={item.id} className="flex flex-col gap-2 py-3 first:pt-0 last:pb-0">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <p className="min-w-0 flex-1 text-sm whitespace-pre-wrap">{item.message}</p>
              <div className="flex flex-wrap items-center gap-1.5">
                {item.kind ? <Badge variant="secondary">{item.kind}</Badge> : null}
                <StatusBadge
                  tone={item.status === "new" ? "info" : "neutral"}
                  label={feedbackStatusLabel(item.status)}
                />
              </div>
            </div>
            <div className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
              {item.skillName ? (
                <Link
                  to={`/apps/skills/${encodeURIComponent(item.skillName)}`}
                  className="font-mono hover:underline"
                >
                  {item.skillName}
                </Link>
              ) : (
                <span>未关联技能</span>
              )}
              <span aria-hidden>·</span>
              <span>{formatDateTime(item.createdAt)}</span>
              {item.contact ? (
                <>
                  <span aria-hidden>·</span>
                  <span>联系：{item.contact}</span>
                </>
              ) : null}
            </div>
          </div>
        ))}
      </CardContent>
    </Card>
  );
}

function MissList({ rows }: { rows: SkillInboxResponse["miss"] }) {
  if (rows.length === 0) {
    return (
      <EmptyState
        icon={<TrendingUpIcon />}
        title="近期没有技能缺口"
        description="消费方请求了不存在的技能时会记录缺口；缺口榜用于决定下一批要造的技能。"
      />
    );
  }
  return (
    <Card>
      <CardContent className="flex flex-col gap-3">
        <p className="text-xs text-muted-foreground">
          按 miss 信号次数聚合（近 7 天，最多 20 行）；缺口来自消费方请求，不来自人工填报。
        </p>
        <div className="flex flex-col divide-y">
          {rows.map((item, index) => (
            <div key={item.domain} className="flex items-center gap-3 py-2 first:pt-0 last:pb-0">
              <span className="w-6 shrink-0 font-mono text-xs text-muted-foreground tabular-nums">
                {String(index + 1).padStart(2, "0")}
              </span>
              <div className="flex min-w-0 flex-1 flex-col gap-0.5">
                <span className="font-mono text-sm break-all">{item.domain}</span>
                <span className="text-xs text-muted-foreground">
                  最近一次 {formatDateTime(item.lastAt)}
                </span>
              </div>
              <span className="shrink-0 text-sm font-medium tabular-nums">{item.count}</span>
            </div>
          ))}
        </div>
      </CardContent>
    </Card>
  );
}

export function InboxPanel() {
  const query = useSkillsInbox();
  const [tab, setTab] = useState("pending");

  if (query.isPending) {
    return (
      <div className="flex min-w-0 flex-col gap-3">
        <dl className="grid gap-x-8 gap-y-2 sm:grid-cols-3">
          {Array.from({ length: 3 }, (_, index) => (
            <div key={index} className="flex flex-col gap-1.5">
              <dt>
                <Skeleton className="h-3 w-16" />
              </dt>
              <dd>
                <Skeleton className="h-4 w-14" />
              </dd>
              <dd>
                <Skeleton className="h-3 w-32" />
              </dd>
            </div>
          ))}
        </dl>
        <Card>
          <CardContent>
            <div role="status" aria-label="治理收件箱加载中">
              <Table>
                <TableBody>
                  <TableSkeletonRows rows={5} columns={6} />
                </TableBody>
              </Table>
            </div>
          </CardContent>
        </Card>
      </div>
    );
  }

  if (query.isError) {
    return (
      <div className="flex min-w-0 flex-col gap-3">
        <SkillsErrorBlock error={query.error} onRetry={() => void query.refetch()} />
      </div>
    );
  }

  const data = query.data;
  if (!data) return null;
  const degraded = data.degraded ?? [];
  const pendingCount = data.pendingPublish.length;
  const feedbackCount = data.feedback.length;
  const missTotal = data.miss.reduce((sum, item) => sum + item.count, 0);

  return (
    <div className="flex min-w-0 flex-col gap-3">
      {degraded.length > 0 ? (
        <DegradedNotice blocks={degraded} onRetry={() => void query.refetch()} />
      ) : null}

      <dl className="grid gap-x-8 gap-y-2 sm:grid-cols-3">
        <FactRow
          label="待发布"
          value={pendingCount}
          meta="扫描通过、尚未发布的技能包"
          tone={degraded.includes("pendingPublish") ? "warning" : "default"}
        />
        <FactRow
          label="待处理反馈"
          value={feedbackCount}
          meta="状态为 new 的反馈条数"
          tone={degraded.includes("feedback") ? "warning" : "default"}
        />
        <FactRow
          label="近 7 天缺口"
          value={missTotal}
          meta="miss 信号次数合计（近 7 天窗口，取前 20 域名）"
          tone={degraded.includes("miss") ? "warning" : "default"}
        />
      </dl>

      <Tabs value={tab} onValueChange={(value) => setTab(String(value))}>
        <TabsList>
          <TabsTrigger value="pending">待发布</TabsTrigger>
          <TabsTrigger value="feedback">反馈</TabsTrigger>
          <TabsTrigger value="miss">缺口</TabsTrigger>
        </TabsList>

        <TabsContent value="pending">
          {degraded.includes("pendingPublish") ? (
            <BlockDegraded block="pendingPublish" />
          ) : pendingCount === 0 ? (
            <EmptyState
              icon={<InboxIcon />}
              title="收件箱已清空"
              description="当前没有待发布的技能；新的扫描结果会自动进入这里。"
              action={
                <Button variant="outline" render={<Link to="/apps/skills" />} nativeButton={false}>
                  查看目录
                </Button>
              }
            />
          ) : (
            <PendingTable rows={data.pendingPublish} />
          )}
        </TabsContent>

        <TabsContent value="feedback">
          {degraded.includes("feedback") ? (
            <BlockDegraded block="feedback" />
          ) : (
            <FeedbackList rows={data.feedback} />
          )}
        </TabsContent>

        <TabsContent value="miss">
          {degraded.includes("miss") ? (
            <BlockDegraded block="miss" />
          ) : (
            <MissList rows={data.miss} />
          )}
        </TabsContent>
      </Tabs>
    </div>
  );
}
