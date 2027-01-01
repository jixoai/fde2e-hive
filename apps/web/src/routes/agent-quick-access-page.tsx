// FDE2E Hive web —— 「AI 员工直达」/agent-quick-access（change feat-agent-default-quick-access）
//
// 数据源：GET /api/agent-quick-access（服务端按受托方 mentor 关系返回有效挂靠 +
// 可推导的快速登录令牌明文，no-store）。与是否 admin 无关：有挂靠关系就有这个入口。
// 每条挂靠提供三条直达链接（FDE2E 账号 / Hive 管理端 / 工作邮箱），新标签页打开并
// 可复制链接；链接含访问令牌并保留在地址栏中，需提示妥善保管。
// 五态：加载骨架 / 空态（引导 /agent-attachments） / 可重试错误 / 权限不足（403） /
// 成功；移动端卡片列表、44px 触控、无横向溢出。
import { Link } from "react-router";
import { RefreshCwIcon, ShieldAlertIcon, SquareArrowOutUpRightIcon, UserRoundCheckIcon } from "lucide-react";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import { ApiError, type AgentQuickAccessItem } from "@/lib/api";
import { quickLoginLinks } from "@/lib/entry";
import { humanizeErrorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useAgentQuickAccess } from "@/lib/hooks";
import { cn } from "@/lib/utils";

const TOUCH = "max-md:h-11 pointer-coarse:h-11";

function initialOf(item: AgentQuickAccessItem): string {
  const source = (item.agentDisplayName || item.agentUsername || "?").trim();
  return source.slice(0, 1).toUpperCase();
}

/** 每个 AI 员工的三条直达链接（labels 与 quickLoginLinks 同源：FDE2E 账号 / Hive 管理端 / 工作邮箱）。 */
function linksFor(item: AgentQuickAccessItem) {
  return quickLoginLinks(item.quickLoginToken);
}

function QuickLinkActions({ item }: { item: AgentQuickAccessItem }) {
  const links = linksFor(item);
  return (
    <div className="flex flex-col gap-2">
      <div className="flex flex-wrap gap-2">
        {links.map((link) => (
          <span key={link.key} className="inline-flex items-center gap-1">
            {/* 官方 buttonVariants 形态的真实链接：保留「链接」语义、中键/新标签页直开、
                target=_blank + rel noopener noreferrer（不经过按钮组件改 role）。 */}
            <a
              href={link.url}
              target="_blank"
              rel="noopener noreferrer"
              className={cn(buttonVariants({ variant: "outline", size: "sm" }), TOUCH)}
            >
              <SquareArrowOutUpRightIcon data-icon="inline-start" />
              {link.label}
            </a>
            <CopyButton
              value={link.url}
              label={`复制${link.label}直达链接`}
              size="icon-sm"
              variant="ghost"
              className={TOUCH}
            />
          </span>
        ))}
      </div>
      <span className="text-xs text-muted-foreground">
        链接包含访问令牌并保留在地址栏中，请妥善保管、勿公开分享。令牌到期：
        {formatDateTime(item.quickLoginTokenExpiresAt)}
      </span>
    </div>
  );
}

export function AgentQuickAccessPage() {
  /* silent=false：页面需要呈现 403（权限不足）与可重试错误态（导航侧用默认静默）。 */
  const query = useAgentQuickAccess({ silent: false });
  const isMobile = useIsMobile();
  const forbidden = query.error instanceof ApiError && query.error.status === 403;
  const items = query.data?.items ?? [];

  if (forbidden) {
    return (
      <div className="flex flex-1 items-center justify-center p-6">
        <div className="w-full max-w-3xl">
          <Empty className="border">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <ShieldAlertIcon />
              </EmptyMedia>
              <EmptyTitle>没有访问权限</EmptyTitle>
              <EmptyDescription>AI 员工直达仅面向拥有挂靠关系的内部账号开放。</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button variant="outline" className={TOUCH} onClick={() => window.history.back()}>
                返回上一页
              </Button>
            </EmptyContent>
          </Empty>
        </div>
      </div>
    );
  }

  return (
    <ListPageLayout
      isEmpty={items.length === 0 && !query.isPending && !query.isError}
      header={
        <PageHeader
          title="AI 员工直达"
          meta={query.isPending ? undefined : `${items.length} 个 AI 员工`}
          metaText={query.isPending ? undefined : `${items.length} 个 AI 员工`}
        />
      }
      toolbar={
        <Toolbar>
          <span className="text-sm text-muted-foreground" aria-live="polite">
            {query.isPending
              ? "正在准备直达链接"
              : query.isError
                ? "列表暂不可用"
                : `共 ${items.length} 个 AI 员工`}
          </span>
          <Button
            variant="outline"
            size="sm"
            className={`${TOUCH} ml-auto`}
            onClick={() => void query.refetch()}
          >
            <RefreshCwIcon data-icon="inline-start" />
            刷新
          </Button>
        </Toolbar>
      }
    >
      {query.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={3} />
        ) : (
          <div className="rounded-xl border">
            <TableSkeletonRows columns={2} rows={3} widths={["w-40", "w-64"]} twoLineFirstCell />
          </div>
        )
      ) : query.isError ? (
        <ErrorState
          title="AI 员工直达加载失败"
          message={humanizeErrorMessage(query.error, "服务暂时不可用，请稍后重试。")}
          code={query.error instanceof ApiError ? query.error.code : null}
          onRetry={() => void query.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<UserRoundCheckIcon />}
          title="还没有挂靠的 AI 员工"
          description="管理员把 AI 员工挂靠给你后，会在这里出现，可直接以该 AI 员工身份打开 FDE2E 账号、Hive 管理端与工作邮箱。"
          action={
            <Link
              to="/agent-attachments"
              className={cn(buttonVariants({ variant: "outline" }), TOUCH)}
            >
              管理挂靠关系
            </Link>
          }
        />
      ) : isMobile ? (
        <MobileCardList>
          {items.map((item) => (
            <div key={item.id} className="flex flex-col gap-3 rounded-xl border bg-surface-card p-4">
              <div className="flex items-start gap-2">
                <Avatar size="sm">
                  <AvatarFallback>{initialOf(item)}</AvatarFallback>
                </Avatar>
                <span className="flex min-w-0 flex-col">
                  <span className="truncate font-medium">
                    {item.agentDisplayName || item.agentUsername}
                  </span>
                  <span className="truncate text-xs text-muted-foreground">{item.agentUsername}</span>
                </span>
                <Badge variant="outline" className="ml-auto shrink-0 font-mono text-xs">
                  {item.quickLoginTokenPrefix}…
                </Badge>
              </div>
              <QuickLinkActions item={item} />
            </div>
          ))}
        </MobileCardList>
      ) : (
        <div className="overflow-x-auto rounded-xl border">
          <Table>
            <TableCaption className="sr-only">我挂靠的 AI 员工直达链接</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>AI 员工</TableHead>
                <TableHead>直达与复制</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((item) => (
                <TableRow key={item.id}>
                  <TableCell className="align-top">
                    <span className="flex min-w-0 items-center gap-2">
                      <Avatar size="sm">
                        <AvatarFallback>{initialOf(item)}</AvatarFallback>
                      </Avatar>
                      <span className="flex min-w-0 flex-col">
                        <span className="truncate font-medium">
                          {item.agentDisplayName || item.agentUsername}
                        </span>
                        <span className="truncate text-xs text-muted-foreground">
                          {item.agentUsername}
                        </span>
                      </span>
                    </span>
                  </TableCell>
                  <TableCell>
                    <QuickLinkActions item={item} />
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}
    </ListPageLayout>
  );
}
