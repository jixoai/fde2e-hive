// FDE2E Hive web —— 受托人自助「挂靠的 AI 员工」/agent-attachments（change feat-agent-attachment-token-login W5）
//
// 数据源：GET /api/agent-attachments（服务端按 mentor=当前账号过滤 + 只返回 active 未过期）。
// 动作：签发/轮换令牌（一次性明文 + 快速登录链接）、吊销令牌、放弃挂靠（均需确认）。
// 入口：hive 侧栏「员工管理」组可见（任何 internal 账号；数据本身由服务端按受托关系过滤）；
// accounts 账户菜单也可进入（非 admin 侧栏/账户菜单入口）。
// 五态：加载骨架 / 空态 / 可重试错误 / 权限不足（403）/ 成功。
import { useState } from "react";
import { useSearchParams } from "react-router";
import { parsePage } from "@/lib/list-params";
import { RefreshCwIcon, UserRoundCheckIcon } from "lucide-react";
import { toast } from "sonner";

import { PaginationFooter } from "@/components/blocks/data-pagination";
import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { Toolbar } from "@/components/blocks/toolbar";
import { Empty } from "@/components/ui/empty";
import {
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Button } from "@/components/ui/button";
import { ShieldAlertIcon } from "lucide-react";
import { Skeleton } from "@/components/ui/skeleton";
import { TableSkeletonRows } from "@/components/blocks/table-states";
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
import { api, ApiError, type AgentAttachment } from "@/lib/api";
import { humanizeErrorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  useMyAgentAttachments,
  useRevokeAgentAttachment,
  useRevokeAgentAttachmentToken,
  useRotateAgentAttachmentToken,
} from "@/lib/hooks";
import {
  AgentAttachmentsEmpty,
  AttachmentStatusBadge,
  AttachmentTokenBadge,
  AttachmentTokenDialog,
  AttachmentTokenLine,
  RevokeAttachmentDialog,
  TOUCH,
} from "@/routes/admin/agent-attachments-shared";

const PAGE_SIZE = 20;

export function AgentAttachmentsPage() {
  /* 分页以 URL 为单一真相（page；每页固定 20 不写 pageSize）：PaginationFooter 真实链接可分享/直开。 */
  const [searchParams, setSearchParams] = useSearchParams();
  const page = parsePage(searchParams.get("page"));
  const setPage = (next: number) => {
    setSearchParams(
      (prev) => {
        const params = new URLSearchParams(prev);
        if (next <= 1) params.delete("page");
        else params.set("page", String(next));
        return params;
      },
      { replace: true },
    );
  };
  const [tokenDialog, setTokenDialog] = useState<{ token: string; attachment: AgentAttachment } | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<AgentAttachment | null>(null);
  const [rotateTarget, setRotateTarget] = useState<AgentAttachment | null>(null);
  const [revokeTokenTarget, setRevokeTokenTarget] = useState<AgentAttachment | null>(null);

  const query = useMyAgentAttachments({ page, pageSize: PAGE_SIZE });
  const revoke = useRevokeAgentAttachment("self");
  const revokeToken = useRevokeAgentAttachmentToken("self");
  const rotateToken = useRotateAgentAttachmentToken("self");
  const isMobile = useIsMobile();
  const forbidden = query.error instanceof ApiError && query.error.status === 403;

  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;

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
              <EmptyDescription>挂靠的 AI 员工面向内部账号开放。</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button variant="outline" className={TOUCH} onClick={() => window.history.back()}>
                返回首页
              </Button>
            </EmptyContent>
          </Empty>
        </div>
      </div>
    );
  }

  async function issue(attachment: AgentAttachment) {
    try {
      const result = await api.selfIssueAgentAttachmentToken(attachment.id);
      setTokenDialog({ token: result.token, attachment: result.attachment });
      toast.success("访问令牌已生成（仅显示一次）");
      void query.refetch();
    } catch (err) {
      toast.error(humanizeErrorMessage(err, "签发令牌失败，请稍后重试。"));
    }
  }

  return (
    <>
    <ListPageLayout
      isEmpty={items.length === 0 && !query.isPending && !query.isError}
      header={<PageHeader title="挂靠的 AI 员工" />}
      toolbar={
        <Toolbar>
          <span className="text-sm text-muted-foreground" aria-live="polite">
            {query.isError ? "列表暂不可用" : `共 ${total} 条挂靠`}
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
            <TableSkeletonRows columns={4} rows={3} />
          </div>
        )
      ) : query.isError ? (
        <ErrorState
          title="挂靠列表加载失败"
          message={humanizeErrorMessage(query.error, "服务暂时不可用，请稍后重试。")}
          code={query.error instanceof ApiError ? query.error.code : null}
          onRetry={() => void query.refetch()}
        />
      ) : items.length === 0 ? (
        <AgentAttachmentsEmpty mode="self" />
      ) : isMobile ? (
        <MobileCardList>
          {items.map((attachment) => (
            <div key={attachment.id} className="flex flex-col gap-3 rounded-xl border bg-surface-card p-4">
              <div className="flex items-start justify-between gap-2">
                <span className="flex min-w-0 flex-col">
                  <span className="truncate font-medium">
                    {attachment.agentDisplayName || attachment.agentUsername}
                  </span>
                  <span className="truncate text-xs text-muted-foreground">
                    {attachment.agentUsername}
                  </span>
                </span>
                <AttachmentStatusBadge attachment={attachment} />
              </div>
              <div className="flex items-center justify-between gap-2">
                <AttachmentTokenLine attachment={attachment} />
                <AttachmentTokenBadge attachment={attachment} />
              </div>
              <div className="flex flex-wrap gap-2">
                {attachment.token?.status === "active" ? (
                  <Button variant="outline" className={TOUCH} onClick={() => setRotateTarget(attachment)}>
                    轮换令牌
                  </Button>
                ) : (
                  <Button variant="outline" className={TOUCH} onClick={() => void issue(attachment)}>
                    签发令牌
                  </Button>
                )}
                {attachment.token?.status === "active" ? (
                  <Button variant="outline" className={TOUCH} onClick={() => setRevokeTokenTarget(attachment)}>
                    吊销令牌
                  </Button>
                ) : null}
                <Button variant="outline" className={TOUCH} onClick={() => setRevokeTarget(attachment)}>
                  放弃挂靠
                </Button>
              </div>
            </div>
          ))}
        </MobileCardList>
      ) : (
        <div className="overflow-x-auto rounded-xl border">
          <Table>
            <TableCaption className="sr-only">我受托的 AI 员工</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>AI 员工</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>访问令牌</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((attachment) => (
                <TableRow key={attachment.id}>
                  <TableCell>
                    <span className="flex min-w-0 flex-col">
                      <span className="truncate font-medium">
                        {attachment.agentDisplayName || attachment.agentUsername}
                      </span>
                      <span className="truncate text-xs text-muted-foreground">
                        {attachment.agentUsername}
                      </span>
                    </span>
                  </TableCell>
                  <TableCell>
                    <AttachmentStatusBadge attachment={attachment} />
                  </TableCell>
                  <TableCell>
                    <span className="flex min-w-0 flex-col gap-1">
                      <AttachmentTokenLine attachment={attachment} />
                      <AttachmentTokenBadge attachment={attachment} />
                    </span>
                  </TableCell>
                  <TableCell className="text-right">
                    <span className="flex flex-wrap justify-end gap-2">
                      {attachment.token?.status === "active" ? (
                        <>
                          <Button variant="outline" size="sm" className={TOUCH} onClick={() => setRotateTarget(attachment)}>
                            轮换令牌
                          </Button>
                          <Button variant="outline" size="sm" className={TOUCH} onClick={() => setRevokeTokenTarget(attachment)}>
                            吊销令牌
                          </Button>
                        </>
                      ) : (
                        <Button variant="outline" size="sm" className={TOUCH} onClick={() => void issue(attachment)}>
                          签发令牌
                        </Button>
                      )}
                      <Button variant="outline" size="sm" className={TOUCH} onClick={() => setRevokeTarget(attachment)}>
                        放弃挂靠
                      </Button>
                    </span>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      <AttachmentTokenDialog
        open={tokenDialog !== null}
        onOpenChange={(open) => {
          if (!open) setTokenDialog(null);
        }}
        token={tokenDialog?.token ?? null}
        attachment={tokenDialog?.attachment ?? null}
      />

      <ConfirmDestructive
        open={rotateTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRotateTarget(null);
        }}
        title="轮换访问令牌？"
        description={
          <>
            将吊销「{rotateTarget?.agentDisplayName || rotateTarget?.agentUsername || "该 AI 员工"}」当前访问令牌并签发新令牌；旧令牌及其快速登录链接立即失效。
          </>
        }
        confirmLabel="轮换令牌"
        pending={rotateToken.isPending}
        cancelClassName={TOUCH}
        confirmClassName={TOUCH}
        onConfirm={() => {
          const target = rotateTarget;
          if (!target) return;
          rotateToken.mutate(
            { id: target.id },
            {
              onSuccess: (result) => {
                setRotateTarget(null);
                setTokenDialog({ token: result.token, attachment: result.attachment });
                void query.refetch();
              },
              onError: (err) => {
                toast.error(humanizeErrorMessage(err, "轮换令牌失败，请稍后重试。"));
              },
            },
          );
        }}
      />

      <RevokeAttachmentDialog
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        attachment={revokeTarget}
        pending={revoke.isPending}
        onConfirm={() => {
          const target = revokeTarget;
          if (!target) return;
          revoke.mutate(target.id, {
            onSuccess: () => {
              setRevokeTarget(null);
              toast.success("已放弃挂靠，并吊销其访问令牌");
              void query.refetch();
            },
            onError: (err) => {
              toast.error(humanizeErrorMessage(err, "放弃挂靠失败，请稍后重试。"));
            },
          });
        }}
      />

      <ConfirmDestructive
        open={revokeTokenTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTokenTarget(null);
        }}
        title="吊销访问令牌？"
        description={
          <>
            将吊销「{revokeTokenTarget?.agentDisplayName || revokeTokenTarget?.agentUsername || "该 AI 员工"}」的挂靠访问令牌，其快速登录链接立即失效。
          </>
        }
        confirmLabel="吊销令牌"
        pending={revokeToken.isPending}
        cancelClassName={TOUCH}
        confirmClassName={TOUCH}
        onConfirm={() => {
          const target = revokeTokenTarget;
          if (!target) return;
          revokeToken.mutate(target.id, {
            onSuccess: () => {
              setRevokeTokenTarget(null);
              toast.success("已吊销访问令牌");
              void query.refetch();
            },
            onError: (err) => {
              toast.error(humanizeErrorMessage(err, "吊销令牌失败，请稍后重试。"));
            },
          });
        }}
      />
    </ListPageLayout>
      {!query.isError ? (
        <PaginationFooter
          page={page}
          pageSize={PAGE_SIZE}
          total={total}
          hrefFor={(next) => (next <= 1 ? "/agent-attachments" : `/agent-attachments?page=${next}`)}
          onPageChange={setPage}
        />
      ) : null}
    </>
  );
}

export { Skeleton as SelfAttachmentSkeleton };
export { UserRoundCheckIcon as SelfAttachmentIcon };
export { formatDateTime };
