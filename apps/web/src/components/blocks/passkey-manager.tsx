// FDE2E Hive web —— 账号安全页「通行密钥」管理卡
//
// 五态：加载（骨架）/ 不支持（禁用并说明原因）/ 出错（可重试）/ 空（引导添加）/
// 成功（列表：名称、创建时间、最近使用「从未使用」、备份徽标、凭据前缀）。
// 动作：添加（点击「添加通行密钥」展开名称输入 → 开始添加 → begin/authenticator/finish）、
// 内联重命名、AlertDialog 确认删除。名称输入不常驻，添加时才展开。
// 仅本人凭据；组件不自带鉴权，由 AccountPage 的已登录会话保证。
import { useEffect, useMemo, useState } from "react";
import { KeyRoundIcon, PencilIcon, PlusIcon, Trash2Icon } from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardAction,
  CardContent,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Input } from "@/components/ui/input";
import {
  Item,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemTitle,
} from "@/components/ui/item";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import {
  useWebAuthnCredentialRemove,
  useWebAuthnCredentialRename,
  useWebAuthnCredentials,
  useWebAuthnRegisterBegin,
  useWebAuthnRegisterFinish,
} from "@/lib/hooks";
import type { WebAuthnCredential } from "@/lib/api";
import {
  PasskeyUserCancelledError,
  createAttestationCredential,
  detectPasskeySupport,
} from "@/lib/webauthn-browser";

const MAX_NAME_LENGTH = 64;
const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

// 认证器传输方式 → 人话（服务端返回 usb/nfc/ble/hybrid/internal；未知值原样展示）。
const TRANSPORT_LABELS: Record<string, string> = {
  usb: "USB 安全密钥",
  nfc: "NFC",
  ble: "蓝牙",
  hybrid: "跨设备（手机）",
  internal: "设备内置",
};

function transportLabel(value: string): string {
  return TRANSPORT_LABELS[value] ?? value;
}

type InlineNotice = { kind: "error" | "success"; message: string } | null;

export function PasskeyManager() {
  const support = useMemo(() => detectPasskeySupport(), []);
  const credentials = useWebAuthnCredentials();
  const registerBegin = useWebAuthnRegisterBegin();
  const registerFinish = useWebAuthnRegisterFinish();
  const rename = useWebAuthnCredentialRename();
  const remove = useWebAuthnCredentialRemove();

  const [notice, setNotice] = useState<InlineNotice>(null);
  const [adding, setAdding] = useState(false);
  const [addingName, setAddingName] = useState("");
  const [editingId, setEditingId] = useState<string | null>(null);
  const [editingName, setEditingName] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<WebAuthnCredential | null>(null);

  const registerPending = registerBegin.isPending || registerFinish.isPending;
  const items = credentials.data?.items ?? [];

  /* 支持状态翻转或列表清空时收起添加表单，避免遗留不可见的展开态。 */
  useEffect(() => {
    if (!support.supported) {
      setAdding(false);
      setAddingName("");
    }
  }, [support.supported]);

  const closeAddForm = () => {
    setAdding(false);
    setAddingName("");
    setNotice(null);
  };

  const openAddForm = () => {
    setAdding(true);
    setAddingName("");
    setNotice(null);
  };

  const addPasskey = async () => {
    setNotice(null);
    const trimmed = addingName.trim();
    if (trimmed.length > MAX_NAME_LENGTH) {
      setNotice({ kind: "error", message: `名称不能超过 ${MAX_NAME_LENGTH} 个字符` });
      return;
    }
    try {
      const begin = await registerBegin.mutateAsync();
      const credential = await createAttestationCredential(
        begin.options as Parameters<typeof createAttestationCredential>[0],
      );
      await registerFinish.mutateAsync({
        ceremonyId: begin.ceremonyId,
        credential,
        ...(trimmed ? { name: trimmed } : {}),
      });
      setAdding(false);
      setAddingName("");
      setNotice(null);
      toast.success("已添加通行密钥");
    } catch (error) {
      if (error instanceof PasskeyUserCancelledError) {
        setNotice({ kind: "error", message: "已取消添加通行密钥" });
      } else {
        setNotice({ kind: "error", message: errorMessage(error) });
      }
    }
  };

  const startEditing = (credential: WebAuthnCredential) => {
    setEditingId(credential.id);
    setEditingName(credential.name);
    setNotice(null);
  };

  const saveRename = async (credential: WebAuthnCredential) => {
    const trimmed = editingName.trim();
    if (trimmed.length === 0) {
      setNotice({ kind: "error", message: "名称不能为空" });
      return;
    }
    if (trimmed.length > MAX_NAME_LENGTH) {
      setNotice({ kind: "error", message: `名称不能超过 ${MAX_NAME_LENGTH} 个字符` });
      return;
    }
    if (trimmed === credential.name) {
      setEditingId(null);
      return;
    }
    try {
      await rename.mutateAsync({ id: credential.id, name: trimmed });
      setEditingId(null);
      setNotice(null);
      toast.success("已重命名通行密钥");
    } catch (error) {
      setNotice({ kind: "error", message: errorMessage(error) });
    }
  };

  const confirmRemove = async () => {
    if (!deleteTarget) return;
    const target = deleteTarget;
    try {
      await remove.mutateAsync(target.id);
      setDeleteTarget(null);
      setNotice(null);
      toast.success(`已删除「${target.name || "未命名通行密钥"}」`);
    } catch (error) {
      setDeleteTarget(null);
      setNotice({ kind: "error", message: errorMessage(error) });
    }
  };

  /* 头部动作只在已有凭据且未展开表单时出现；空态的「添加通行密钥」在卡片内。 */
  const showHeaderAdd = support.supported && !adding && items.length > 0;
  const showEmptyAdd = support.supported && !adding && items.length === 0;

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">通行密钥</CardTitle>
        {showHeaderAdd && (
          <CardAction>
            <Button
              type="button"
              variant="outline"
              size="sm"
              className={TOUCH_BUTTON}
              onClick={openAddForm}
              disabled={registerPending}
            >
              <PlusIcon data-icon="inline-start" />
              添加通行密钥
            </Button>
          </CardAction>
        )}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {!support.supported && (
          <Alert>
            <AlertTitle>当前环境不支持通行密钥</AlertTitle>
            <AlertDescription>{support.reason}</AlertDescription>
          </Alert>
        )}

        {support.supported && adding && (
          <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
            <Input
              aria-label="新通行密钥名称（可选）"
              placeholder="可选：给新通行密钥起个名字"
              maxLength={MAX_NAME_LENGTH}
              value={addingName}
              onChange={(event) => setAddingName(event.target.value)}
              onKeyDown={(event) => {
                if (event.key === "Enter") {
                  event.preventDefault();
                  if (!registerPending) void addPasskey();
                }
                if (event.key === "Escape" && !registerPending) closeAddForm();
              }}
            />
            <Button
              type="button"
              variant="outline"
              className={TOUCH_BUTTON}
              onClick={() => void addPasskey()}
              disabled={registerPending}
            >
              {registerPending && <Spinner data-icon="inline-start" />}
              开始添加
            </Button>
            <Button
              type="button"
              variant="ghost"
              className={TOUCH_BUTTON}
              onClick={closeAddForm}
              disabled={registerPending}
            >
              取消
            </Button>
          </div>
        )}

        {notice && (
          <Alert variant="destructive" role="alert">
            <AlertTitle>操作未完成</AlertTitle>
            <AlertDescription>{notice.message}</AlertDescription>
          </Alert>
        )}

        {!support.supported ? null : credentials.isPending ? (
          <div className="flex flex-col gap-2" aria-busy="true">
            <Skeleton className="h-16 w-full" />
            <Skeleton className="h-16 w-full" />
          </div>
        ) : credentials.isError ? (
          <Alert variant="destructive">
            <AlertTitle>通行密钥列表加载失败</AlertTitle>
            <AlertDescription className="flex flex-col gap-2">
              <span>{errorMessage(credentials.error)}</span>
              <Button
                variant="outline"
                size="sm"
                className={TOUCH_BUTTON}
                onClick={() => void credentials.refetch()}
              >
                重试
              </Button>
            </AlertDescription>
          </Alert>
        ) : items.length === 0 ? (
          <Empty className="border border-dashed">
            <EmptyHeader>
              <EmptyMedia variant="icon">
                <KeyRoundIcon />
              </EmptyMedia>
              <EmptyTitle>还没有通行密钥</EmptyTitle>
              <EmptyDescription>用指纹、面部或安全密钥登录 FDE2E。</EmptyDescription>
            </EmptyHeader>
            {showEmptyAdd ? (
              <EmptyContent>
                <Button
                  type="button"
                  variant="outline"
                  className={TOUCH_BUTTON}
                  onClick={openAddForm}
                >
                  <PlusIcon data-icon="inline-start" />
                  添加通行密钥
                </Button>
              </EmptyContent>
            ) : null}
          </Empty>
        ) : (
          <ItemGroup>
            {items.map((credential) => {
              const editing = editingId === credential.id;
              return (
                <Item
                  key={credential.id}
                  variant="outline"
                  size="sm"
                  role="listitem"
                  title={credential.name || "未命名通行密钥"}
                  className="flex-col items-stretch sm:flex-row sm:items-center"
                >
                  <span
                    aria-hidden="true"
                    className="glass-control flex size-9 shrink-0 items-center justify-center self-start rounded-xl bg-(--glass-control) text-foreground sm:self-center"
                  >
                    <KeyRoundIcon className="size-4" aria-hidden="true" />
                  </span>
                  <ItemContent className="min-w-0">
                    {editing ? (
                      <div className="flex flex-wrap items-center gap-2">
                        <Input
                          aria-label={`重命名 ${credential.name || "通行密钥"}`}
                          value={editingName}
                          maxLength={MAX_NAME_LENGTH}
                          onChange={(event) => setEditingName(event.target.value)}
                          onKeyDown={(event) => {
                            if (event.key === "Enter") {
                              event.preventDefault();
                              void saveRename(credential);
                            }
                            if (event.key === "Escape") setEditingId(null);
                          }}
                        />
                        <Button
                          type="button"
                          size="sm"
                          className={TOUCH_BUTTON}
                          onClick={() => void saveRename(credential)}
                          disabled={rename.isPending}
                        >
                          {rename.isPending && <Spinner data-icon="inline-start" />}
                          保存
                        </Button>
                        <Button
                          type="button"
                          size="sm"
                          variant="ghost"
                          className={TOUCH_BUTTON}
                          onClick={() => setEditingId(null)}
                          disabled={rename.isPending}
                        >
                          取消
                        </Button>
                      </div>
                    ) : (
                      <ItemTitle className="flex w-full flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="min-w-0 break-words">{credential.name || "未命名通行密钥"}</span>
                        {credential.backupEligible ? (
                          credential.backupState ? (
                            <span className="text-xs text-muted-foreground">已备份</span>
                          ) : (
                            <Badge variant="destructive" className="shrink-0">
                              未备份
                            </Badge>
                          )
                        ) : (
                          <span className="text-xs text-muted-foreground">仅本设备</span>
                        )}
                      </ItemTitle>
                    )}
                    <ItemDescription className="flex flex-wrap gap-x-3 gap-y-1">
                      <span className="whitespace-nowrap">创建于 {formatDateTime(credential.createdAt)}</span>
                      <span className="whitespace-nowrap">
                        {credential.lastUsedAt
                          ? `最近使用 ${formatRelative(credential.lastUsedAt)}`
                          : "从未使用"}
                      </span>
                      <span className="font-mono break-all">前缀 {credential.credentialIdPrefix}</span>
                      {credential.transports.length > 0 && (
                        <span className="break-words">
                          传输方式 {credential.transports.map(transportLabel).join(" / ")}
                        </span>
                      )}
                    </ItemDescription>
                  </ItemContent>
                  {!editing && (
                    <div className="flex shrink-0 items-center gap-1 self-end sm:self-center">
                      <Button
                        type="button"
                        size="sm"
                        variant="outline"
                        className={TOUCH_BUTTON}
                        aria-label={`重命名 ${credential.name || "通行密钥"}`}
                        onClick={() => startEditing(credential)}
                      >
                        <PencilIcon data-icon="inline-start" />
                        重命名
                      </Button>
                      <Button
                        type="button"
                        size="sm"
                        variant="destructive"
                        className={TOUCH_BUTTON}
                        aria-label={`删除 ${credential.name || "通行密钥"}`}
                        onClick={() => setDeleteTarget(credential)}
                      >
                        <Trash2Icon data-icon="inline-start" />
                        删除
                      </Button>
                    </div>
                  )}
                </Item>
              );
            })}
          </ItemGroup>
        )}
      </CardContent>

      <AlertDialog
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open && remove.isPending) return;
          if (!open) setDeleteTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>删除通行密钥？</AlertDialogTitle>
            <AlertDialogDescription>
              删除后该设备或安全密钥将无法用于登录此账号；此操作不可撤销。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel disabled={remove.isPending}>取消</AlertDialogCancel>
            <AlertDialogAction
              variant="destructive"
              disabled={remove.isPending}
              onClick={() => void confirmRemove()}
            >
              {remove.isPending && <Spinner data-icon="inline-start" />}
              删除
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </Card>
  );
}
