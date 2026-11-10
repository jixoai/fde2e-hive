// FDE2E Hive web —— 总览「最近活动」（change hive-console-redesign §总览 ④）
//
// 数据源＝`GET /api/audit?pageSize=5`（登录用户自身事件）；空态保持引导文案。
// 只读：行内无操作，详情跳 `/audit` 查看。
import { format } from "date-fns";
import { RefreshCcwIcon, ScrollTextIcon } from "lucide-react";
import { Link } from "react-router";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import {
  auditSummary,
  auditTypeLabel,
  auditTypeTone,
} from "@/lib/audit-format";
import { useAudit } from "@/lib/hooks";

const RECENT_LIMIT = 5;

export function RecentActivity() {
  const query = useAudit({ page: 1, pageSize: RECENT_LIMIT });
  const items = query.data?.items ?? [];

  return (
    <Card>
      <CardHeader>
        <CardTitle>最近活动</CardTitle>
        <CardDescription>账户、域名与通道的关键操作会记录在审计日志。</CardDescription>
        <CardAction>
          <Button variant="ghost" size="sm" render={<Link to="/audit" />} nativeButton={false}>
            查看审计日志
          </Button>
        </CardAction>
      </CardHeader>
      <CardContent>
        {query.isPending ? (
          <div className="flex flex-col gap-2" aria-label="最近活动加载中">
            {Array.from({ length: 3 }, (_, index) => (
              <Skeleton key={index} className="h-12 w-full" />
            ))}
          </div>
        ) : query.isError ? (
          <Alert variant="destructive">
            <AlertTitle>最近活动加载失败</AlertTitle>
            <AlertDescription>
              {query.error instanceof Error ? query.error.message : "请稍后重试"}
              <Button
                variant="outline"
                size="sm"
                className="mt-3"
                onClick={() => void query.refetch()}
              >
                <RefreshCcwIcon data-icon="inline-start" />
                重试
              </Button>
            </AlertDescription>
          </Alert>
        ) : items.length === 0 ? (
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <ScrollTextIcon />
              </EmptyMedia>
              <EmptyTitle>暂无审计记录</EmptyTitle>
              <EmptyDescription>关键操作会记录在这里。</EmptyDescription>
            </EmptyHeader>
          </Empty>
        ) : (
          <ItemGroup>
            {items.map((event) => (
              <Item role="listitem" key={event.id} variant="outline" size="sm">
                <ItemContent>
                  <ItemTitle>
                    <Badge variant={auditTypeTone(event.type)}>{auditTypeLabel(event.type)}</Badge>
                    <span className="truncate text-muted-foreground">{auditSummary(event)}</span>
                  </ItemTitle>
                  <ItemDescription>
                    {format(new Date(event.createdAt), "yyyy-MM-dd HH:mm")}
                    {" · "}
                    {event.actor?.username ?? "系统"}
                  </ItemDescription>
                </ItemContent>
              </Item>
            ))}
          </ItemGroup>
        )}
      </CardContent>
    </Card>
  );
}
