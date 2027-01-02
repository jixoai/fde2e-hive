// FDE2E Hive web —— 管理端「AI 员工挂靠」/agent-attachments（change feat-agent-attachment-token-login W4）
//
// 契约：GET/POST /api/admin/agent-attachments、DELETE .../{id}、
//   POST .../{id}/token、POST .../{id}/token/rotate、DELETE .../{id}/token。
// 五态：加载骨架 / 空态（还没有挂靠的 AI 员工 + 添加挂靠）/ 可重试错误 / 权限不足（路由 AdminOnly
//   与页面内 403 兜底）/ 成功（列表 + 一次性令牌明文对话框）。
// 合法主体：AI 员工必须 internal、actor_kind=agent、active；受托方必须 internal、active（human 或 agent）。
// 令牌明文只出现一次（OneTimeSecretDialog），列表只显示前缀/作用域/到期/最近使用。
import { useMemo, useState } from "react";
import { useSearchParams } from "react-router";
import { parsePage } from "@/lib/list-params";
import { useQuery } from "@tanstack/react-query";
import { PlusIcon, RefreshCwIcon, SearchIcon, ShieldAlertIcon } from "lucide-react";
import { toast } from "sonner";

import { PaginationFooter } from "@/components/blocks/data-pagination";
import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { Skeleton } from "@/components/ui/skeleton";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownMenuItem, DropdownMenuSeparator } from "@/components/ui/dropdown-menu";
import { Empty } from "@/components/ui/empty";
import { EmptyContent, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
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
import { useIsMobile } from "@/hooks/use-mobile";
import { ApiError, api, type Account, type AgentAttachment } from "@/lib/api";
import { humanizeErrorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  useAdminAgentAttachments,
  useCreateAgentAttachment,
  useRevokeAgentAttachment,
  useRevokeAgentAttachmentToken,
  useRotateAgentAttachmentToken,
  useDebouncedValue,
} from "@/lib/hooks";
import {
  AgentAttachmentsEmpty,
  AttachmentStatusBadge,
  AttachmentTokenBadge,
  AttachmentTokenDialog,
  AttachmentTokenLine,
  RevokeAttachmentDialog,
  RevokeAttachmentTokenDialog,
  TOUCH,
} from "@/routes/admin/agent-attachments-shared";

const PAGE_SIZE = 20;

function isAgentAccountOption(account: Account): boolean {
  return account.realm === "internal" && account.actorKind === "agent" && !account.banned;
}

function isMentorAccountOption(account: Account): boolean {
  return account.realm === "internal" && !account.banned;
}

function accountLabel(account: Pick<Account, "displayName" | "username">): string {
  return `${account.displayName || account.username || "?"}（${account.username ?? "?"}）`;
}

/** 候选账号选择（按搜索词查 admin accounts，再按主体类型过滤；五态兜底）。 */
function useAccountOptions(need: "agent" | "mentor", search: string) {
  const debounced = useDebouncedValue(search.trim(), 250);
  const query = useQuery({
    queryKey: ["admin", "agent-attachment-options", need, debounced],
    queryFn: () => api.adminAccounts({ page: 1, pageSize: 100, search: debounced || undefined }),
    retry: false,
  });
  const items = useMemo(() => {
    const rows = query.data?.items ?? [];
    const filtered = rows.filter((item) =>
      need === "agent" ? isAgentAccountOption(item) : isMentorAccountOption(item),
    );
    return filtered;
  }, [query.data, need]);
  return { ...query, items };
}

export function AdminAgentAttachmentsPage() {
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
  const [createOpen, setCreateOpen] = useState(false);
  const [tokenDialog, setTokenDialog] = useState<{ token: string; attachment: AgentAttachment } | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<AgentAttachment | null>(null);
  const [revokeTokenTarget, setRevokeTokenTarget] = useState<AgentAttachment | null>(null);
  const [rotateTarget, setRotateTarget] = useState<AgentAttachment | null>(null);

  const query = useAdminAgentAttachments({ page, pageSize: PAGE_SIZE, agentAccountId: "", mentorAccountId: "" });
  const revoke = useRevokeAgentAttachment("admin");
  const revokeToken = useRevokeAgentAttachmentToken("admin");
  const rotateToken = useRotateAgentAttachmentToken("admin");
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
              <EmptyTitle>需要「管理 AI 员工挂靠」权限</EmptyTitle>
              <EmptyDescription>AI 员工挂靠仅对具备管理员权限的内部员工开放。</EmptyDescription>
            </EmptyHeader>
            <EmptyContent>
              <Button variant="outline" className={TOUCH} onClick={() => window.history.back()}>
                返回员工列表
              </Button>
            </EmptyContent>
          </Empty>
        </div>
      </div>
    );
  }

  return (
    <>
    <ListPageLayout
      isEmpty={items.length === 0 && !query.isPending && !query.isError}
      header={<PageHeader title="AI 员工挂靠" />}
      toolbar={
        <Toolbar>
          <span className="text-sm text-muted-foreground" aria-live="polite">
            {query.isError ? "列表暂不可用" : `共 ${total} 条挂靠`}
          </span>
          <div className="ml-auto flex flex-wrap gap-2">
            <Button
              variant="outline"
              size="sm"
              className={TOUCH}
              onClick={() => void query.refetch()}
            >
              <RefreshCwIcon data-icon="inline-start" />
              刷新
            </Button>
            <Button className={TOUCH} onClick={() => setCreateOpen(true)}>
              <PlusIcon data-icon="inline-start" />
              添加挂靠
            </Button>
          </div>
        </Toolbar>
      }
    >
      {query.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={4} />
        ) : (
          <div className="rounded-xl border">
            <TableSkeletonRows columns={6} rows={5} />
          </div>
        )
      ) : query.isError ? (
        <ErrorState
          title="挂靠列表加载失败"
          message={humanizeErrorMessage(query.error, "服务暂时不可用，没有修改任何挂靠关系。")}
          code={query.error instanceof ApiError ? query.error.code : null}
          onRetry={() => void query.refetch()}
        />
      ) : items.length === 0 ? (
        <AgentAttachmentsEmpty mode="admin" onCreate={() => setCreateOpen(true)} />
      ) : isMobile ? (
        <MobileCardList>
          {items.map((attachment) => (
            <div key={attachment.id} className="flex flex-col gap-3 rounded-xl border bg-surface-card p-4">
              <div className="flex items-start justify-between gap-2">
                <span className="flex min-w-0 flex-col">
                  <span className="truncate font-medium">{attachment.agentDisplayName || attachment.agentUsername}</span>
                  <span className="truncate text-xs text-muted-foreground">{attachment.agentUsername}</span>
                </span>
                <AttachmentStatusBadge attachment={attachment} />
              </div>
              <div className="flex flex-col gap-1 text-sm">
                <span>
                  受托方：{attachment.mentorDisplayName || attachment.mentorUsername}
                  {attachment.mentorActorKind === "agent" ? "（AI 员工）" : ""}
                </span>
                <span className="text-xs text-muted-foreground">挂靠时间：{formatDateTime(attachment.createdAt)}</span>
                <span className="text-xs text-muted-foreground">到期：{formatDateTime(attachment.expiresAt)}</span>
              </div>
              <div className="flex items-center justify-between gap-2">
                <span className="flex min-w-0 flex-col">
                  <AttachmentTokenBadge attachment={attachment} />
                </span>
                <AttachmentTokenLine attachment={attachment} />
              </div>
              <div className="flex flex-wrap gap-2">
                <Button
                  variant="outline"
                  className={TOUCH}
                  onClick={() => {
                    if (attachment.token?.status === "active") {
                      setRotateTarget(attachment);
                    } else {
                      void issueOrRotate(attachment, false, setTokenDialog);
                    }
                  }}
                >
                  {attachment.token?.status === "active" ? "轮换令牌" : "签发令牌"}
                </Button>
                <Button variant="outline" className={TOUCH} onClick={() => setRevokeTarget(attachment)}>
                  撤销挂靠
                </Button>
              </div>
            </div>
          ))}
        </MobileCardList>
      ) : (
        <div className="overflow-x-auto rounded-xl border">
          <Table>
            <TableCaption className="sr-only">AI 员工挂靠列表</TableCaption>
            <TableHeader>
              <TableRow>
                <TableHead>AI 员工</TableHead>
                <TableHead>受托方</TableHead>
                <TableHead>状态</TableHead>
                <TableHead>挂靠时间</TableHead>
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
                    <span className="flex min-w-0 flex-col">
                      <span className="truncate">
                        {attachment.mentorDisplayName || attachment.mentorUsername}
                        {attachment.mentorActorKind === "agent" ? (
                          <Badge variant="outline" className="ml-1.5">
                            AI 员工
                          </Badge>
                        ) : null}
                      </span>
                      <span className="truncate text-xs text-muted-foreground">
                        {attachment.mentorUsername}
                      </span>
                    </span>
                  </TableCell>
                  <TableCell>
                    <AttachmentStatusBadge attachment={attachment} />
                  </TableCell>
                  <TableCell className="text-sm text-muted-foreground">
                    {formatDateTime(attachment.createdAt)}
                  </TableCell>
                  <TableCell>
                    <span className="flex min-w-0 flex-col gap-1">
                      <AttachmentTokenLine attachment={attachment} />
                      <AttachmentTokenBadge attachment={attachment} />
                    </span>
                  </TableCell>
                  <TableCell className="text-right">
                    <RowActions label={`${attachment.agentDisplayName || attachment.agentUsername} 的更多操作`}>
                      {attachment.status === "active" ? (
                        attachment.token?.status === "active" ? (
                          <DropdownMenuItem onClick={() => setRotateTarget(attachment)}>
                            轮换令牌
                          </DropdownMenuItem>
                        ) : (
                          <DropdownMenuItem
                            onClick={() => void issueOrRotate(attachment, false, setTokenDialog)}
                          >
                            签发令牌
                          </DropdownMenuItem>
                        )
                      ) : null}
                      {attachment.token?.status === "active" ? (
                        <DropdownMenuItem onClick={() => setRevokeTokenTarget(attachment)}>
                          吊销令牌
                        </DropdownMenuItem>
                      ) : null}
                      <DropdownMenuSeparator />
                      <DropdownMenuItem
                        variant="destructive"
                        onClick={() => setRevokeTarget(attachment)}
                      >
                        撤销挂靠
                      </DropdownMenuItem>
                    </RowActions>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      {/* 添加挂靠对话框 */}
      {createOpen ? (
        <CreateAttachmentDialog
          onClose={() => setCreateOpen(false)}
          onCreated={(attachment) => {
            setCreateOpen(false);
            setPage(1);
            void query.refetch();
            toast.success(`已把「${attachment.agentDisplayName || attachment.agentUsername}」挂靠给 ${attachment.mentorDisplayName || attachment.mentorUsername}`);
          }}
        />
      ) : null}

      {/* 一次性令牌对话框 */}
      <AttachmentTokenDialog
        open={tokenDialog !== null}
        onOpenChange={(open) => {
          if (!open) setTokenDialog(null);
        }}
        token={tokenDialog?.token ?? null}
        attachment={tokenDialog?.attachment ?? null}
      />

      {/* 轮换确认（轮换后弹一次性明文） */}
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

      {/* 撤销挂靠确认 */}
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
              toast.success("已撤销挂靠，并吊销其访问令牌");
              void query.refetch();
            },
            onError: (err) => {
              toast.error(humanizeErrorMessage(err, "撤销挂靠失败，请稍后重试。"));
            },
          });
        }}
      />

      {/* 吊销令牌确认 */}
      <RevokeAttachmentTokenDialog
        open={revokeTokenTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTokenTarget(null);
        }}
        attachment={revokeTokenTarget}
        pending={revokeToken.isPending}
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

// Issue for a row that has no active token yet; result opens the one-time dialog.
async function issueOrRotate(
  attachment: AgentAttachment,
  rotate: boolean,
  onIssued: (value: { token: string; attachment: AgentAttachment }) => void,
) {
  try {
    const result = rotate
      ? await api.rotateAgentAttachmentToken(attachment.id)
      : await api.issueAgentAttachmentToken(attachment.id);
    onIssued(result);
    toast.success("访问令牌已生成（仅显示一次）");
  } catch (err) {
    toast.error(humanizeErrorMessage(err, "签发令牌失败，请稍后重试。"));
  }
}

/** 添加挂靠对话框：选 AI 员工 + 选受托方 + 可选到期。 */
function CreateAttachmentDialog({
  onClose,
  onCreated,
}: {
  onClose: () => void;
  onCreated: (attachment: AgentAttachment) => void;
}) {
  const [agentSearch, setAgentSearch] = useState("");
  const [mentorSearch, setMentorSearch] = useState("");
  const [agentId, setAgentId] = useState("");
  const [mentorId, setMentorId] = useState("");
  const [expiresAt, setExpiresAt] = useState("");
  const [submitted, setSubmitted] = useState(false);
  const agents = useAccountOptions("agent", agentSearch);
  const mentors = useAccountOptions("mentor", mentorSearch);
  const create = useCreateAgentAttachment();

  const error = create.error instanceof ApiError ? create.error : null;
  const agentError = submitted && agentId === "" ? "请选择 AI 员工" : null;
  const mentorError = submitted && mentorId === "" ? "请选择受托方" : null;
  const canSubmit = agentId !== "" && mentorId !== "" && agentId !== mentorId && !create.isPending;

  return (
    <Dialog
      open
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
    >
      <DialogContent layout="split" className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>添加 AI 员工挂靠</DialogTitle>
          <DialogDescription>
            受托方将获得该 AI 员工的访问令牌与快速登录链接；撤销挂靠会立即吊销令牌并使其登录链接失效。
          </DialogDescription>
        </DialogHeader>
        <DialogBody>
        <div className="flex flex-col gap-4">
          <Field data-invalid={agentError ? true : undefined}>
            <FieldLabel htmlFor="agent-attachment-agent">AI 员工</FieldLabel>
            <InputGroup>
              <InputGroupAddon align="inline-start">
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                id="agent-attachment-agent-search"
                aria-label="搜索 AI 员工"
                placeholder="搜索名称或用户名"
                value={agentSearch}
                onChange={(event) => setAgentSearch(event.target.value)}
              />
            </InputGroup>
            <Select
              value={agentId}
              onValueChange={(value) => setAgentId(value ?? "")}
              items={agents.items.map((account) => ({
                label: accountLabel(account),
                value: account.id,
              }))}
            >
              <SelectTrigger id="agent-attachment-agent" className="w-full" aria-label="选择 AI 员工">
                <SelectValue placeholder="选择 AI 员工" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {agents.items.map((account) => (
                    <SelectItem key={account.id} value={account.id}>
                      {accountLabel(account)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {agents.isError ? (
              <FieldDescription>候选加载失败，请重试搜索。</FieldDescription>
            ) : agents.isPending ? (
              <FieldDescription>正在加载候选…</FieldDescription>
            ) : agents.items.length === 0 ? (
              <FieldDescription>没有匹配的可用 AI 员工（internal、启用中）。</FieldDescription>
            ) : null}
            {agentError ? <FieldError>{agentError}</FieldError> : null}
          </Field>

          <Field data-invalid={mentorError ? true : undefined}>
            <FieldLabel htmlFor="agent-attachment-mentor">受托方（人类或 AI 员工）</FieldLabel>
            <InputGroup>
              <InputGroupAddon align="inline-start">
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                id="agent-attachment-mentor-search"
                aria-label="搜索受托方"
                placeholder="搜索名称或用户名"
                value={mentorSearch}
                onChange={(event) => setMentorSearch(event.target.value)}
              />
            </InputGroup>
            <Select
              value={mentorId}
              onValueChange={(value) => setMentorId(value ?? "")}
              items={mentors.items.map((account) => ({
                label: accountLabel(account),
                value: account.id,
              }))}
            >
              <SelectTrigger id="agent-attachment-mentor" className="w-full" aria-label="选择受托方">
                <SelectValue placeholder="选择受托方" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {mentors.items
                    .filter((account) => account.id !== agentId)
                    .map((account) => (
                      <SelectItem key={account.id} value={account.id}>
                        {accountLabel(account)}
                      </SelectItem>
                    ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {mentorError ? <FieldError>{mentorError}</FieldError> : null}
          </Field>

          <Field>
            <FieldLabel htmlFor="agent-attachment-expires">到期时间（可选）</FieldLabel>
            <Input
              id="agent-attachment-expires"
              type="datetime-local"
              value={expiresAt}
              onChange={(event) => setExpiresAt(event.target.value)}
            />
            <FieldDescription>留空表示不过期；到期后自动失效并吊销令牌。</FieldDescription>
          </Field>

          {error ? (
            <p className="text-sm text-destructive">
              {humanizeErrorMessage(error, "添加挂靠失败，请稍后重试。")}
            </p>
          ) : null}
        </div>
        </DialogBody>
        <DialogFooter>
          <Button variant="outline" className={TOUCH} onClick={onClose}>
            取消
          </Button>
          <Button
            className={TOUCH}
            disabled={!canSubmit}
            onClick={() => {
              setSubmitted(true);
              if (agentId === "" || mentorId === "") return;
              create.mutate(
                {
                  agentAccountId: agentId,
                  mentorAccountId: mentorId,
                  expiresAt: expiresAt ? new Date(expiresAt).toISOString() : undefined,
                },
                {
                  onSuccess: (result) => onCreated(result.attachment),
                  onError: (err) => {
                    toast.error(humanizeErrorMessage(err, "添加挂靠失败，请稍后重试。"));
                  },
                },
              );
            }}
          >
            {create.isPending ? <Spinner data-icon="inline-start" /> : null}
            {create.isPending ? "处理中…" : "挂靠"}
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** 供路由/测试引用的占位导出（保持模块可单独挂载）。 */
export { Skeleton as AttachmentListSkeleton };
export { TableStateRow as AttachmentTableStateRow };
