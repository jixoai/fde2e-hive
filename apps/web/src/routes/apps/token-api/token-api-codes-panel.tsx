// FDE2E Hive web —— Token API 授权码面板（列表/生成/显示复制/席位/设备/应用模板/注销恢复/删除）
import { useState, type ReactNode } from "react";
import {
  EyeIcon,
  KeySquareIcon,
  LayersIcon,
  MonitorSmartphoneIcon,
  PencilIcon,
  PlusIcon,
  RefreshCcwIcon,
  Trash2Icon,
  UnlinkIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardFooter,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import type { TokenAPICode, TokenAPICodeCreateResult } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

import { TokenApiApplyDialog } from "./token-api-apply-dialog";
import {
  TokenApiCreateCodeDialog,
  TokenApiEditCodeDialog,
  TokenApiRevealCodeDialog,
} from "./token-api-code-dialogs";
import { TokenApiDevicesDialog } from "./token-api-devices-dialog";
import {
  useDeleteTokenApiCode,
  useDetachTokenApiTemplate,
  useRestoreTokenApiCode,
  useRevealTokenApiCode,
  useRevokeTokenApiCode,
  useTokenApiCodes,
  useTokenApiTemplates,
} from "./token-api-hooks";
import { isTokenApiForbidden, TokenApiCardsSkeleton, TokenApiPanelError, TokenApiPermissionDenied } from "./token-api-states";

function TokenApiCodeCard({
  code,
  revealPending,
  detachPending,
  restorePending,
  onReveal,
  onDevices,
  onEdit,
  onApply,
  onDetach,
  onRevoke,
  onRestore,
  onDelete,
}: {
  code: TokenAPICode;
  revealPending: boolean;
  detachPending: boolean;
  restorePending: boolean;
  onReveal: () => void;
  onDevices: () => void;
  onEdit: () => void;
  onApply: () => void;
  onDetach: () => void;
  onRevoke: () => void;
  onRestore: () => void;
  onDelete: () => void;
}) {
  const active = code.status === "active";

  return (
    <Card className="min-w-0">
      <CardHeader className="gap-2">
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex min-w-0 flex-1 flex-col gap-1">
            <CardTitle className="break-words">{code.name}</CardTitle>
            <CardDescription className="font-mono break-all">{code.codeMasked}</CardDescription>
          </div>
          <StatusBadge tone={active ? "success" : "neutral"} label={active ? "有效" : "已注销"} />
        </div>
      </CardHeader>

      <CardContent className="flex flex-col gap-2">
        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm">
          <span className="text-muted-foreground">{`设备席位 ${code.deviceCount}/${code.maxDevices}`}</span>
          <span className="text-muted-foreground">{`在线 ${code.onlineCount}`}</span>
        </div>
        <div className="flex flex-wrap items-center gap-1.5 text-sm">
          <span className="text-muted-foreground">模板</span>
          {code.template ? (
            <span className="font-medium text-foreground">
              {`${code.template.name} v${code.template.version}`}
            </span>
          ) : (
            <span className="text-muted-foreground">未应用模板</span>
          )}
        </div>
        <p className="text-xs text-muted-foreground">{`创建于 ${formatDateTime(code.createdAt)}`}</p>
      </CardContent>

      <CardFooter className="grid grid-cols-2 gap-2 sm:grid-cols-3 lg:grid-cols-4">
        <Button variant="outline" size="sm" className="w-full justify-center" onClick={onReveal} disabled={revealPending}>
          {revealPending ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <EyeIcon data-icon="inline-start" />
          )}
          查看授权码
        </Button>
        <Button variant="outline" size="sm" className="w-full justify-center" onClick={onDevices}>
          <MonitorSmartphoneIcon data-icon="inline-start" />
          设备详情
        </Button>
        <Button variant="outline" size="sm" className="w-full justify-center" onClick={onEdit}>
          <PencilIcon data-icon="inline-start" />
          修改席位
        </Button>
        <Button variant="outline" size="sm" className="w-full justify-center" onClick={onApply}>
          <LayersIcon data-icon="inline-start" />
          应用模板
        </Button>
        {code.template ? (
          <Button variant="outline" size="sm" className="w-full justify-center" onClick={onDetach} disabled={detachPending}>
            {detachPending ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <UnlinkIcon data-icon="inline-start" />
            )}
            解除模板
          </Button>
        ) : null}
        {active ? (
          <Button variant="outline" size="sm" className="w-full justify-center" onClick={onRevoke}>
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
        <Button variant="destructive" size="sm" className="w-full justify-center" onClick={onDelete}>
          <Trash2Icon data-icon="inline-start" />
          删除
        </Button>
      </CardFooter>
    </Card>
  );
}

export function TokenApiCodesPanel({
  createOpen,
  onCreateOpenChange,
}: {
  createOpen: boolean;
  onCreateOpenChange: (open: boolean) => void;
}) {
  const codesQuery = useTokenApiCodes();
  const templatesQuery = useTokenApiTemplates();
  const reveal = useRevealTokenApiCode();
  const restore = useRestoreTokenApiCode();
  const detach = useDetachTokenApiTemplate();
  const remove = useDeleteTokenApiCode();
  const revoke = useRevokeTokenApiCode();

  const [editing, setEditing] = useState<TokenAPICode | null>(null);
  const [devicesTarget, setDevicesTarget] = useState<TokenAPICode | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<TokenAPICode | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<TokenAPICode | null>(null);
  const [applyTarget, setApplyTarget] = useState<{
    templateId: string | null;
    codeIds: string[];
  } | null>(null);
  const [created, setCreated] = useState<TokenAPICodeCreateResult | null>(null);
  const [revealTarget, setRevealTarget] = useState<TokenAPICode | null>(null);
  const [revealedPlaintext, setRevealedPlaintext] = useState<string | null>(null);
  const [revealError, setRevealError] = useState<string | null>(null);

  const items = codesQuery.data?.items ?? [];
  const templates = templatesQuery.data?.items ?? [];

  const handleReveal = (code: TokenAPICode) => {
    setRevealTarget(code);
    setRevealedPlaintext(null);
    setRevealError(null);
    reveal.mutate(code.id, {
      onSuccess: (result) => {
        setRevealedPlaintext(result.plaintext);
      },
      onError: (error) => {
        const message = errorMessage(error);
        setRevealError(message);
        toast.error(message);
      },
    });
  };

  const handleRestore = (code: TokenAPICode) => {
    restore.mutate(code.id, {
      onSuccess: () => toast.success(`已恢复授权码「${code.name}」`),
      onError: (error) => toast.error(errorMessage(error)),
    });
  };

  const handleDetach = (code: TokenAPICode) => {
    detach.mutate(code.id, {
      onSuccess: () => toast.success(`已解除授权码「${code.name}」的模板`),
      onError: (error) => toast.error(errorMessage(error)),
    });
  };

  let content: ReactNode;
  if (codesQuery.isPending && items.length === 0) {
    content = <TokenApiCardsSkeleton label="Token API 授权码加载中" />;
  } else if (isTokenApiForbidden(codesQuery.error)) {
    content = <TokenApiPermissionDenied onRetry={() => void codesQuery.refetch()} />;
  } else if (codesQuery.isError) {
    content = (
      <TokenApiPanelError
        title="Token API 授权码暂时无法加载"
        error={codesQuery.error}
        onRetry={() => void codesQuery.refetch()}
      />
    );
  } else if (items.length === 0) {
    content = (
      <EmptyState
        icon={<KeySquareIcon />}
        title="还没有授权码"
        description="生成授权码后，可在 Token API 客户端登录并绑定设备席位。"
        action={
          <Button variant="outline" onClick={() => onCreateOpenChange(true)}>
            <PlusIcon data-icon="inline-start" />
            生成授权码
          </Button>
        }
      />
    );
  } else {
    content = (
      <>
        <div className="flex flex-wrap items-center justify-between gap-2">
          <p className="text-sm text-muted-foreground" aria-live="polite">
            {`共 ${items.length} 个授权码`}
          </p>
          <Button
            variant="outline"
            size="sm"
            onClick={() => {
              void codesQuery.refetch();
              void templatesQuery.refetch();
            }}
            disabled={codesQuery.isFetching}
          >
            {codesQuery.isFetching ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <RefreshCcwIcon data-icon="inline-start" />
            )}
            刷新
          </Button>
        </div>
        <div className="grid gap-3 lg:grid-cols-2">
          {items.map((code) => (
            <TokenApiCodeCard
              key={code.id}
              code={code}
              revealPending={reveal.isPending && reveal.variables === code.id}
              detachPending={detach.isPending && detach.variables === code.id}
              restorePending={restore.isPending && restore.variables === code.id}
              onReveal={() => handleReveal(code)}
              onDevices={() => setDevicesTarget(code)}
              onEdit={() => setEditing(code)}
              onApply={() =>
                setApplyTarget({
                  templateId: code.template?.id ?? null,
                  codeIds: [code.id],
                })
              }
              onDetach={() => handleDetach(code)}
              onRevoke={() => setRevokeTarget(code)}
              onRestore={() => handleRestore(code)}
              onDelete={() => setDeleteTarget(code)}
            />
          ))}
        </div>
      </>
    );
  }

  return (
    <>
      {content}

      <TokenApiCreateCodeDialog
        open={createOpen}
        onOpenChange={onCreateOpenChange}
        onCreated={(result) => setCreated(result)}
      />

      {created ? (
        <OneTimeSecretDialog
          open
          onOpenChange={(next) => {
            if (!next) setCreated(null);
          }}
          title="授权码已创建"
          description={`授权码「${created.code.name}」已生成。`}
          fields={[{ label: "授权码", value: created.plaintext, copyLabel: "复制授权码" }]}
          alertTitle="可随时再次查看"
          note="之后可在授权码列表点击「查看授权码」随时再次查看完整明文；建议仍妥善保管。"
          confirmLabel="完成"
        />
      ) : null}

      <TokenApiRevealCodeDialog
        open={revealTarget !== null}
        code={revealTarget}
        plaintext={revealedPlaintext}
        pending={reveal.isPending}
        error={revealError}
        onOpenChange={(next) => {
          if (!next) {
            setRevealTarget(null);
            setRevealedPlaintext(null);
            setRevealError(null);
          }
        }}
      />

      <TokenApiEditCodeDialog
        open={editing !== null}
        code={editing}
        onOpenChange={(next) => {
          if (!next) setEditing(null);
        }}
      />

      <TokenApiDevicesDialog
        code={devicesTarget}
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
          codes={items}
          initialTemplateId={applyTarget.templateId}
          initialCodeIds={applyTarget.codeIds}
        />
      ) : null}

      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(next) => {
          if (!next) setRevokeTarget(null);
        }}
        title="注销授权码？"
        description={
          <>
            授权码「{revokeTarget?.name ?? ""}」将被注销，已绑定设备会立即断开且无法再登录；可稍后恢复。
          </>
        }
        confirmLabel="注销授权码"
        pending={revoke.isPending}
        onConfirm={() => {
          const target = revokeTarget;
          if (!target) return;
          revoke.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已注销授权码「${target.name}」`);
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
        title="删除授权码？"
        description={
          <>
            授权码「{deleteTarget?.name ?? ""}」将被永久删除，已绑定设备会失去访问权限。此操作不可撤销。
          </>
        }
        confirmLabel="删除授权码"
        pending={remove.isPending}
        onConfirm={() => {
          const target = deleteTarget;
          if (!target) return;
          remove.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已删除授权码「${target.name}」`);
              setDeleteTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}
