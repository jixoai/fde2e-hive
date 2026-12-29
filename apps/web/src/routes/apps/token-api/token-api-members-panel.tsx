// FDE2E Hive web —— Token API 成员账号面板（列表/启用/名称与席位/设备/应用模板/注销恢复/删除）
//
// 成员没有授权码明文：这里不出现「查看授权码」、复制授权码或一次性明文弹窗。
import { useState, type ReactNode } from "react";
import {
  LayersIcon,
  MonitorSmartphoneIcon,
  PencilIcon,
  PlusIcon,
  RefreshCcwIcon,
  Trash2Icon,
  UserRoundIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardFooter,
} from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import type { TokenAPICode } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

import { TokenApiApplyDialog } from "./token-api-apply-dialog";
import { TokenApiDevicesDialog } from "./token-api-devices-dialog";
import {
  useDeleteTokenApiMember,
  useRestoreTokenApiMember,
  useRevokeTokenApiMember,
  useTokenApiMembers,
  useTokenApiTemplates,
} from "./token-api-hooks";
import {
  TokenApiCreateMemberDialog,
  TokenApiEditMemberDialog,
  TokenApiMemberCreatedDialog,
} from "./token-api-member-dialogs";
import {
  isTokenApiForbidden,
  TokenApiCardsSkeleton,
  TokenApiPanelError,
  TokenApiPermissionDenied,
} from "./token-api-states";
import { TokenApiSubjectHeader, TokenApiSubjectParams } from "./token-api-subject";

function TokenApiMemberCard({
  member,
  restorePending,
  revokePending,
  onDevices,
  onEdit,
  onApply,
  onRevoke,
  onRestore,
  onDelete,
}: {
  member: TokenAPICode;
  restorePending: boolean;
  revokePending: boolean;
  onDevices: () => void;
  onEdit: () => void;
  onApply: () => void;
  onRevoke: () => void;
  onRestore: () => void;
  onDelete: () => void;
}) {
  const active = member.status === "active";

  return (
    <Card className="min-w-0">
      <TokenApiSubjectHeader subject={member} className="gap-2" />

      <CardContent className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
          <span className="text-muted-foreground tabular-nums">{`设备席位 ${member.deviceCount}/${member.maxDevices}`}</span>
          <span className="text-muted-foreground tabular-nums">{`在线 ${member.onlineCount}`}</span>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 text-sm">
          <span className="text-muted-foreground">模板</span>
          {member.template ? (
            <span className="font-medium break-words text-foreground">
              {`${member.template.name} v${member.template.version}`}
            </span>
          ) : (
            <span className="text-muted-foreground">未应用模板</span>
          )}
        </div>
        <TokenApiSubjectParams subject={member} />
        <p className="text-xs text-muted-foreground">
          {`创建于 ${formatDateTime(member.createdAt)}`}
        </p>
      </CardContent>

      <CardFooter className="grid grid-cols-2 gap-2 sm:grid-cols-3">
        <Button
          variant="outline"
          size="sm"
          className="w-full justify-center"
          onClick={onDevices}
        >
          <MonitorSmartphoneIcon data-icon="inline-start" />
          查看设备
        </Button>
        <Button variant="outline" size="sm" className="w-full justify-center" onClick={onApply}>
          <LayersIcon data-icon="inline-start" />
          应用模板
        </Button>
        <Button variant="outline" size="sm" className="w-full justify-center" onClick={onEdit}>
          <PencilIcon data-icon="inline-start" />
          修改席位
        </Button>
        {active ? (
          <Button
            variant="outline"
            size="sm"
            className="w-full justify-center"
            onClick={onRevoke}
            disabled={revokePending}
          >
            {revokePending ? <Spinner data-icon="inline-start" /> : null}
            注销
          </Button>
        ) : (
          <Button
            variant="outline"
            size="sm"
            className="w-full justify-center"
            onClick={onRestore}
            disabled={restorePending}
          >
            {restorePending ? <Spinner data-icon="inline-start" /> : null}
            恢复
          </Button>
        )}
        <Button
          variant="destructive"
          size="sm"
          className="col-span-2 w-full justify-center sm:col-span-2"
          onClick={onDelete}
        >
          <Trash2Icon data-icon="inline-start" />
          删除
        </Button>
      </CardFooter>
    </Card>
  );
}

export function TokenApiMembersPanel({
  createOpen,
  onCreateOpenChange,
}: {
  createOpen: boolean;
  onCreateOpenChange: (open: boolean) => void;
}) {
  const membersQuery = useTokenApiMembers();
  const templatesQuery = useTokenApiTemplates();
  const restore = useRestoreTokenApiMember();
  const revoke = useRevokeTokenApiMember();
  const remove = useDeleteTokenApiMember();

  const [editing, setEditing] = useState<TokenAPICode | null>(null);
  const [devicesTarget, setDevicesTarget] = useState<TokenAPICode | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<TokenAPICode | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<TokenAPICode | null>(null);
  const [applyTarget, setApplyTarget] = useState<{
    templateId: string | null;
    memberId: string;
  } | null>(null);
  const [created, setCreated] = useState<TokenAPICode | null>(null);

  const items = membersQuery.data?.items ?? [];
  const templates = templatesQuery.data?.items ?? [];

  const handleRestore = (member: TokenAPICode) => {
    restore.mutate(member.id, {
      onSuccess: () => toast.success(`已恢复成员账号「${member.name}」`),
      onError: (error) => toast.error(errorMessage(error)),
    });
  };

  let content: ReactNode;
  if (membersQuery.isPending && items.length === 0) {
    content = <TokenApiCardsSkeleton label="Token API 成员账号加载中" />;
  } else if (isTokenApiForbidden(membersQuery.error)) {
    content = <TokenApiPermissionDenied onRetry={() => void membersQuery.refetch()} />;
  } else if (membersQuery.isError) {
    content = (
      <TokenApiPanelError
        title="Token API 成员账号暂时无法加载"
        error={membersQuery.error}
        onRetry={() => void membersQuery.refetch()}
      />
    );
  } else if (items.length === 0) {
    content = (
      <EmptyState
        icon={<UserRoundIcon />}
        title="还没有成员账号"
        description="启用企业成员账号后，成员可在 Token API 客户端使用 FDE2E 账号密码直接登录，无需访客授权码。"
        action={
          <Button variant="outline" onClick={() => onCreateOpenChange(true)}>
            <PlusIcon data-icon="inline-start" />
            启用成员账号
          </Button>
        }
      />
    );
  } else {
    content = (
      <>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm text-muted-foreground tabular-nums" aria-live="polite">
            {`共 ${items.length} 个成员账号`}
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void membersQuery.refetch();
              void templatesQuery.refetch();
            }}
            disabled={membersQuery.isFetching}
          >
            {membersQuery.isFetching ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCcwIcon data-icon="inline-start" />
            )}
            刷新
          </Button>
        </div>
        <div className="grid gap-3 lg:grid-cols-2">
          {items.map((member) => (
            <TokenApiMemberCard
              key={member.id}
              member={member}
              restorePending={restore.isPending && restore.variables === member.id}
              revokePending={revoke.isPending && revoke.variables === member.id}
              onDevices={() => setDevicesTarget(member)}
              onEdit={() => setEditing(member)}
              onApply={() =>
                setApplyTarget({
                  templateId: member.template?.id ?? null,
                  memberId: member.id,
                })
              }
              onRevoke={() => setRevokeTarget(member)}
              onRestore={() => handleRestore(member)}
              onDelete={() => setDeleteTarget(member)}
            />
          ))}
        </div>
      </>
    );
  }

  return (
    <>
      {content}

      <TokenApiCreateMemberDialog
        open={createOpen}
        onOpenChange={onCreateOpenChange}
        onCreated={(member) => setCreated(member)}
      />

      <TokenApiMemberCreatedDialog member={created} onClose={() => setCreated(null)} />

      <TokenApiEditMemberDialog
        open={editing !== null}
        member={editing}
        onOpenChange={(next) => {
          if (!next) setEditing(null);
        }}
      />

      <TokenApiDevicesDialog
        subject={devicesTarget}
        onOpenChange={(next) => {
          if (!next) setDevicesTarget(null);
        }}
      />

      {applyTarget ? (
        <TokenApiApplyDialog
          open
          onOpenChange={(next) => {
            if (!next) setApplyTarget(null);
          }}
          templates={templates}
          codes={items.filter((item) => item.id === applyTarget.memberId)}
          initialTemplateId={applyTarget.templateId}
          initialCodeIds={[applyTarget.memberId]}
          lockSelection
          title="应用模板"
        />
      ) : null}

      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(next) => {
          if (!next) setRevokeTarget(null);
        }}
        title="注销成员账号？"
        description={
          <>
            成员账号「{revokeTarget?.name ?? ""}」将被注销，已绑定设备会立即断开且无法再登录 Token API；可稍后恢复。
          </>
        }
        confirmLabel="注销成员账号"
        pending={revoke.isPending}
        onConfirm={() => {
          const target = revokeTarget;
          if (!target) return;
          revoke.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已注销成员账号「${target.name}」`);
              setRevokeTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />

      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
        title="删除成员账号？"
        description={
          <>
            成员账号「{deleteTarget?.name ?? ""}」的 Token API 访问将被永久删除，已绑定设备会失去访问权限；成员 FDE2E 账号本身不受影响。此操作不可撤销。
          </>
        }
        confirmLabel="删除成员账号"
        pending={remove.isPending}
        onConfirm={() => {
          const target = deleteTarget;
          if (!target) return;
          remove.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已删除成员账号「${target.name}」`);
              setDeleteTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}
