// FDE2E Hive web —— 交易应用详情 `/pay/apps/:id`（feat-hive-pay W4）
//
// 分区：基本信息（appid/回调域/回跳域/易支付商户号/品牌/状态）→ 密钥区（按需查看 +
// 轮换，永远额外要求 pay:secrets；明文 60 秒后自动清除、标签页隐藏清除、关闭清除，
// 响应 Cache-Control: no-store）→ 渠道绑定（PUT 替换）→ 账号分配（PUT 替换）→
// 易支付凭据（只写；查看明文走密钥区 epay）。
// 权限口径：read 可看；manage（owner/admin/分配 manage）可改配置/绑定/分配/轮换；
// 所有写操作还要求全局 pay:operate（admin 直通）。
import { useEffect, useRef, useState, type ReactNode } from "react";
import { Link, useParams } from "react-router";
import {
  ArrowLeftIcon,
  EyeIcon,
  KeyRoundIcon,
  PlusIcon,
  RefreshCcwIcon,
  RotateCcwIcon,
  Trash2Icon,
  WebhookIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import { useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import type {
  PayApp,
  PayAppChannelBinding,
  PayAppChannelPutBinding,
  PayAppUpdateInput,
  PayAssignment,
  PayAssignmentPutItem,
  PayBindingMode,
  PayRole,
  PaySecretKind,
  PaySecretView,
} from "@/lib/pay-api";
import {
  useDeletePayApp,
  usePayApp,
  usePayAppAssignments,
  usePayAppChannels,
  usePayChannels,
  usePutPayAppAssignments,
  usePutPayAppChannels,
  useRotatePaySecret,
  useUpdatePayApp,
  useViewPaySecret,
} from "@/routes/pay/pay-hooks";
import {
  PAY_TOUCH_LINK,
  PayCardsSkeleton,
  PayForbidden,
  PayPanelError,
  PayStatusBadge,
  isPayForbidden,
  PAY_TOUCH_BUTTON,
  PAY_TOUCH_ICON,
  roleAtLeast,
} from "@/routes/pay/pay-shared";
import {
  PAY_APP_STATUS,
  PAY_BINDING_MODE,
  PAY_ROLE,
  safeMetaText,
} from "@/routes/pay/pay-format";

const SECRET_REVEAL_SECONDS = 60;

function FieldRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex flex-col gap-1 text-sm">
      <span className="text-xs text-muted-foreground">{label}</span>
      <span className="min-w-0 break-words">{children}</span>
    </div>
  );
}

/** 密钥明文对话框：60 秒倒计时 + 关闭/标签页隐藏即清（父组件负责清状态）。 */
function SecretRevealDialog({
  revealed,
  title,
  description,
  countdown,
  onClose,
}: {
  revealed: PaySecretView | null;
  title: string;
  description: string;
  countdown: number;
  onClose: () => void;
}) {
  const fields = revealed
    ? [
        { label: "密钥类型", value: revealed.kind },
        ...(revealed.keyId ? [{ label: "密钥标识", value: revealed.keyId }] : []),
        { label: "明文", value: revealed.secret, multiline: revealed.secret.length > 80 },
        ...(revealed.fingerprint ? [{ label: "指纹", value: revealed.fingerprint }] : []),
      ]
    : [];
  return (
    <OneTimeSecretDialog
      open={revealed !== null}
      onOpenChange={(open) => {
        if (!open) onClose();
      }}
      title={title}
      description={description}
      fields={fields}
      alertTitle={`${countdown} 秒后自动隐藏`}
      note="明文仅在本次展示期间可见：关闭对话框、切换标签页或倒计时结束都会立即清除。"
    />
  );
}

function SecretsCard({ app, canManage, canSecrets }: {
  app: PayApp;
  canManage: boolean;
  canSecrets: boolean;
}) {
  const view = useViewPaySecret();
  const rotate = useRotatePaySecret();
  const [revealed, setRevealed] = useState<{ view: PaySecretView; title: string; description: string } | null>(null);
  const [countdown, setCountdown] = useState(SECRET_REVEAL_SECONDS);
  const [rotateTarget, setRotateTarget] = useState<PaySecretKind | null>(null);

  // 60 秒自动清除
  useEffect(() => {
    if (!revealed) return;
    setCountdown(SECRET_REVEAL_SECONDS);
    const started = Date.now();
    const timer = window.setInterval(() => {
      const left = SECRET_REVEAL_SECONDS - Math.floor((Date.now() - started) / 1000);
      if (left <= 0) {
        window.clearInterval(timer);
        setCountdown(0);
        setRevealed(null);
      } else {
        setCountdown(left);
      }
    }, 1000);
    return () => window.clearInterval(timer);
  }, [revealed]);

  // 标签页隐藏立即清除（防止截图/共享屏幕残留）
  useEffect(() => {
    if (!revealed) return;
    const onVisibility = () => {
      if (document.visibilityState === "hidden") setRevealed(null);
    };
    document.addEventListener("visibilitychange", onVisibility);
    return () => document.removeEventListener("visibilitychange", onVisibility);
  }, [revealed]);

  const reveal = (kind: PaySecretKind, title: string, description: string) => {
    if (!canSecrets) {
      toast.error("当前账号无法查看密钥明文");
      return;
    }
    view.mutate(
      { id: app.id, kind },
      {
        onSuccess: (result) => setRevealed({ view: result, title, description }),
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  const doRotate = () => {
    if (!rotateTarget) return;
    const kind = rotateTarget;
    rotate.mutate(
      { id: app.id, kind },
      {
        onSuccess: (result) => {
          setRotateTarget(null);
          toast.success(kind === "api" ? "API 密钥已轮换，旧值立即失效" : "通知签名密钥已轮换，旧 key 宽限 24 小时");
          setRevealed({
            view: result,
            title: "密钥已轮换",
            description: "新密钥已生效；关闭后仍可按需再次查看。",
          });
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  const secretRows: Array<{ kind: PaySecretKind; label: string; mask: string; fingerprint: string; note: string }> = [
    {
      kind: "api",
      label: "API 密钥",
      mask: app.apiSecretPrefix ? `${app.apiSecretPrefix}…` : "••••••••",
      fingerprint: app.apiSecretFingerprint,
      note: "应用对接网关签名用；轮换后旧值立即失效。",
    },
    {
      kind: "webhook",
      label: "通知签名密钥",
      mask: "pp_wh_…（按密钥标识轮换）",
      fingerprint: app.webhookKeyFingerprint,
      note: "回调签名用；轮换后旧 key 宽限 24 小时。",
    },
    {
      kind: "epay",
      label: "易支付凭据配置",
      mask: app.epayPid ? `商户号 ${app.epayPid}` : "未配置",
      fingerprint: "—",
      note: "按需查看明文；更新请在下方易支付凭据区写入。",
    },
  ];

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <KeyRoundIcon className="size-4 text-muted-foreground" />
          密钥
        </CardTitle>
        <CardDescription>明文仅按需短时显示，60 秒后自动清除。</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {!canSecrets ? (
          <Alert>
            <AlertDescription>当前账号只能查看掩码与指纹，无法查看或轮换明文。</AlertDescription>
          </Alert>
        ) : null}
        {secretRows.map((row) => (
          <div key={row.kind} className="flex flex-col gap-2 border-b border-border pb-4 last:border-0 last:pb-0">
            <div className="flex flex-wrap items-start justify-between gap-2">
              <div className="flex min-w-0 flex-col gap-1">
                <span className="text-sm font-medium">{row.label}</span>
                <span className="font-mono text-xs text-muted-foreground break-all">{row.mask}</span>
                {row.fingerprint && row.fingerprint !== "—" ? (
                  <span className="font-mono text-xs text-muted-foreground break-all">
                    指纹 {row.fingerprint}
                  </span>
                ) : null}
                <span className="text-xs text-muted-foreground">{row.note}</span>
              </div>
              <div className="flex flex-wrap items-center gap-2">
                <Button
                  variant="outline"
                  size="sm"
                  className={PAY_TOUCH_BUTTON}
                  disabled={view.isPending || !canSecrets}
                  onClick={() => reveal(row.kind, `${row.label} 明文`, "明文仅短时显示，关闭或 60 秒后清除。")}
                >
                  {view.isPending ? <Spinner data-icon="inline-start" /> : <EyeIcon data-icon="inline-start" />}
                  查看
                </Button>
                {row.kind !== "epay" ? (
                  <Button
                    variant="outline"
                    size="sm"
                    className={PAY_TOUCH_BUTTON}
                    disabled={!canSecrets || !canManage}
                    onClick={() => setRotateTarget(row.kind)}
                  >
                    <RotateCcwIcon data-icon="inline-start" />
                    轮换
                  </Button>
                ) : null}
              </div>
            </div>
          </div>
        ))}
      </CardContent>

      <SecretRevealDialog
        revealed={revealed?.view ?? null}
        title={revealed?.title ?? "密钥明文"}
        description={revealed?.description ?? ""}
        countdown={countdown}
        onClose={() => setRevealed(null)}
      />
      <ConfirmDestructive
        open={rotateTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRotateTarget(null);
        }}
        title={rotateTarget === "api" ? "轮换 API 密钥？" : "轮换通知签名密钥？"}
        description={
          rotateTarget === "api"
            ? "旧 API 密钥将立即失效；所有使用旧密钥的签名请求会被拒绝。新密钥在轮换响应返回，之后可随时按需查看。"
            : "新签名密钥立即生效；旧 key 在 24 小时宽限期内仍可验签在途重试，到期失效。新密钥在轮换响应返回，之后可随时按需查看。"
        }
        confirmLabel={rotateTarget === "api" ? "轮换 API 密钥" : "轮换通知签名密钥"}
        pending={rotate.isPending}
        onConfirm={doRotate}
      />
    </Card>
  );
}

function BasicInfoCard({ app, canManage }: { app: PayApp; canManage: boolean }) {
  const update = useUpdatePayApp();
  const [editing, setEditing] = useState(false);
  const [name, setName] = useState(app.name);
  const [status, setStatus] = useState(app.status);
  const [notificationOrigin, setNotificationOrigin] = useState(app.notificationOrigin ?? "");
  const [returnOrigin, setReturnOrigin] = useState(app.returnOrigin ?? "");
  const [epayPid, setEpayPid] = useState(app.epayPid ?? "");
  const [brandName, setBrandName] = useState(
    typeof app.brand?.displayName === "string" ? app.brand.displayName : "",
  );
  const [brandColor, setBrandColor] = useState(
    typeof app.brand?.primaryColor === "string" ? app.brand.primaryColor : "",
  );
  const [error, setError] = useState<string | null>(null);

  useEffect(() => {
    if (!editing) {
      setName(app.name);
      setStatus(app.status);
      setNotificationOrigin(app.notificationOrigin ?? "");
      setReturnOrigin(app.returnOrigin ?? "");
      setEpayPid(app.epayPid ?? "");
      setBrandName(typeof app.brand?.displayName === "string" ? app.brand.displayName : "");
      setBrandColor(typeof app.brand?.primaryColor === "string" ? app.brand.primaryColor : "");
      setError(null);
    }
  }, [app, editing]);

  const save = () => {
    const trimmed = name.trim();
    if (!trimmed) {
      setError("应用名称不能为空");
      return;
    }
    setError(null);
    const patch: PayAppUpdateInput = {
      name: trimmed,
      status,
      notificationOrigin: notificationOrigin.trim(),
      returnOrigin: returnOrigin.trim(),
      epayPid: epayPid.trim(),
      brand: { ...app.brand, displayName: brandName.trim(), primaryColor: brandColor.trim() },
    };
    update.mutate(
      { id: app.id, patch },
      {
        onSuccess: () => {
          toast.success("应用配置已保存");
          setEditing(false);
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };

  const editable = canManage;

  return (
    <Card>
      <CardHeader>
        <div className="flex flex-wrap items-start justify-between gap-2">
          <div className="flex flex-col gap-1">
            <CardTitle>基本信息</CardTitle>
            <CardDescription>appid 创建后不可修改；回调域与回跳域须为 https（开发环境允许 localhost）。</CardDescription>
          </div>
          {editable && !editing ? (
            <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={() => setEditing(true)}>
              编辑配置
            </Button>
          ) : null}
        </div>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        {!editing ? (
          <div className="grid gap-4 sm:grid-cols-2">
            <FieldRow label="appid">
              <span className="inline-flex flex-wrap items-center gap-1">
                <span className="font-mono break-all">{app.appid}</span>
                <CopyButton value={app.appid} label="复制 appid" size="icon-sm" className={PAY_TOUCH_ICON} />
              </span>
            </FieldRow>
            <FieldRow label="状态">
              <PayStatusBadge meta={PAY_APP_STATUS[app.status as keyof typeof PAY_APP_STATUS] ?? { tone: "neutral", label: app.status }} raw={app.status} />
            </FieldRow>
            <FieldRow label="通知回调域">{app.notificationOrigin || "未设置"}</FieldRow>
            <FieldRow label="回跳域">{app.returnOrigin || "未设置"}</FieldRow>
            <FieldRow label="易支付商户号（pid）">{app.epayPid || "未设置"}</FieldRow>
            <FieldRow label="品牌展示名">{safeMetaText(app.brand?.displayName, "未设置")}</FieldRow>
            <FieldRow label="品牌主色">{safeMetaText(app.brand?.primaryColor, "未设置")}</FieldRow>
            <FieldRow label="归属账号">
              <span className="font-mono text-xs">{app.ownerAccountId}</span>
            </FieldRow>
            <FieldRow label="我的角色">{PAY_ROLE[app.myRole as PayRole]?.label ?? app.myRole}</FieldRow>
            <FieldRow label="最近更新">{formatDateTime(app.updatedAt)}</FieldRow>
          </div>
        ) : (
          <div className="flex flex-col gap-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="pay-app-edit-name">应用名称</FieldLabel>
                <Input className={PAY_TOUCH_BUTTON} id="pay-app-edit-name" value={name} onChange={(event) => setName(event.target.value)} />
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-app-edit-status">状态</FieldLabel>
                <Select
                  value={status}
                  onValueChange={(next) => setStatus(next as PayApp["status"])}
                  items={[
                    { value: "active", label: PAY_APP_STATUS.active.label },
                    { value: "paused", label: PAY_APP_STATUS.paused.label },
                    { value: "disabled", label: PAY_APP_STATUS.disabled.label },
                  ]}
                >
                  <SelectTrigger id="pay-app-edit-status" aria-label="应用状态" className={PAY_TOUCH_BUTTON}>
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {(["active", "paused", "disabled"] as const).map((value) => (
                        <SelectItem key={value} value={value}>{PAY_APP_STATUS[value].label}</SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-app-edit-notify">通知回调域</FieldLabel>
                <Input
                  id="pay-app-edit-notify"
                  className={`font-mono ${PAY_TOUCH_BUTTON}`}
                  value={notificationOrigin}
                  placeholder="https://example.com"
                  onChange={(event) => setNotificationOrigin(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-app-edit-return">回跳域</FieldLabel>
                <Input
                  id="pay-app-edit-return"
                  className={`font-mono ${PAY_TOUCH_BUTTON}`}
                  value={returnOrigin}
                  placeholder="https://example.com"
                  onChange={(event) => setReturnOrigin(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-app-edit-pid">易支付商户号（pid）</FieldLabel>
                <Input
                  id="pay-app-edit-pid"
                  className={`font-mono ${PAY_TOUCH_BUTTON}`}
                  value={epayPid}
                  placeholder="留空表示清除"
                  onChange={(event) => setEpayPid(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-app-edit-brand-name">品牌展示名</FieldLabel>
                <Input className={PAY_TOUCH_BUTTON} id="pay-app-edit-brand-name" value={brandName} onChange={(event) => setBrandName(event.target.value)} />
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-app-edit-brand-color">品牌主色</FieldLabel>
                <Input id="pay-app-edit-brand-color" className={`font-mono ${PAY_TOUCH_BUTTON}`} value={brandColor} placeholder="可选，十六进制颜色值" onChange={(event) => setBrandColor(event.target.value)} />
                <FieldDescription>非敏感展示字段；不参与权限与安全策略。</FieldDescription>
              </Field>
            </div>
            {error ? <FieldError>{error}</FieldError> : null}
          </div>
        )}
      </CardContent>
      {editing ? (
        <CardFooter className="flex flex-wrap gap-2">
          <Button className={PAY_TOUCH_BUTTON} onClick={save} disabled={update.isPending}>
            {update.isPending ? <Spinner data-icon="inline-start" /> : null}
            保存配置
          </Button>
          <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => setEditing(false)} disabled={update.isPending}>
            取消
          </Button>
        </CardFooter>
      ) : null}
    </Card>
  );
}

function ChannelsBindingCard({ app, canManage, canAdmin }: { app: PayApp; canManage: boolean; canAdmin: boolean }) {
  const bindingsQuery = usePayAppChannels(app.id);
  const channelsQuery = usePayChannels();
  const put = usePutPayAppChannels();
  const [rows, setRows] = useState<PayAppChannelPutBinding[]>([]);
  const [dirty, setDirty] = useState(false);
  const syncedRef = useRef(false);

  useEffect(() => {
    if (syncedRef.current || dirty) return;
    if (bindingsQuery.data) {
      setRows(
        bindingsQuery.data.items.map((item: PayAppChannelBinding) => ({
          channelId: item.channelId,
          mode: item.mode,
          weight: item.weight,
          enabled: item.enabled,
        })),
      );
      syncedRef.current = true;
    }
  }, [bindingsQuery.data, dirty]);

  const channels = channelsQuery.data?.items ?? [];
  // Backend rejects binding another account's channel: only the app owner's
  // channels are selectable (admins may bind any).
  const bindable = canAdmin ? channels : channels.filter((ch) => ch.ownerAccountId === app.ownerAccountId);
  const channelLabel = (id: string) => channels.find((ch) => ch.id === id)?.label ?? id;
  const editable = canManage;

  const addRow = () => {
    const used = new Set(rows.map((row) => row.channelId));
    const candidate = bindable.find((ch) => !used.has(ch.id));
    if (!candidate) {
      toast.error(
        canAdmin
          ? "没有可绑定的渠道；请先在「交易渠道」创建渠道"
          : "没有可绑定的渠道；只有应用归属账号名下的渠道可绑定，请先在「交易渠道」创建渠道",
      );
      return;
    }
    setRows((current) => [
      ...current,
      { channelId: candidate.id, mode: "fixed", weight: 1, enabled: true },
    ]);
    setDirty(true);
  };

  const updateRow = (index: number, patch: Partial<PayAppChannelPutBinding>) => {
    setRows((current) => current.map((row, i) => (i === index ? { ...row, ...patch } : row)));
    setDirty(true);
  };

  const removeRow = (index: number) => {
    setRows((current) => current.filter((_, i) => i !== index));
    setDirty(true);
  };

  const save = () => {
    put.mutate(
      { id: app.id, bindings: rows },
      {
        onSuccess: () => {
          toast.success("渠道绑定已保存");
          setDirty(false);
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex items-center gap-2">
          <WebhookIcon className="size-4 text-muted-foreground" />
          渠道绑定
        </CardTitle>
        <CardDescription>保存后未列出的绑定会被移除。</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {bindingsQuery.isPending ? (
          <PayCardsSkeleton label="渠道绑定加载中" count={1} />
        ) : isPayForbidden(bindingsQuery.error) ? (
          <p className="text-sm text-muted-foreground">没有查看渠道绑定的权限。</p>
        ) : bindingsQuery.isError ? (
          <PayPanelError title="渠道绑定暂时无法加载" error={bindingsQuery.error} onRetry={() => void bindingsQuery.refetch()} />
        ) : rows.length === 0 ? (
          <EmptyState
            icon={<WebhookIcon />}
            title="还没有绑定渠道"
            description="绑定至少一个启用渠道后，应用才能下单收款；同一归属账号下的渠道才可绑定。"
            action={
              editable ? (
                <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={addRow}>
                  <PlusIcon data-icon="inline-start" />
                  添加渠道
                </Button>
              ) : undefined
            }
          />
        ) : (
          <ul className="flex flex-col gap-3">
            {rows.map((row, index) => (
              <li key={`${row.channelId}-${index}`} className="flex flex-col gap-2 border-b border-border pb-3 last:border-0 last:pb-0">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  {editable ? (
                    <Select
                      value={row.channelId ?? ""}
                      onValueChange={(next) => updateRow(index, { channelId: next ?? "" })}
                      items={bindable.map((ch) => ({ value: ch.id, label: ch.label }))}
                    >
                      <SelectTrigger aria-label="绑定渠道" className={`w-64 max-w-full ${PAY_TOUCH_BUTTON}`}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {bindable.map((ch) => (
                            <SelectItem key={ch.id} value={ch.id}>{ch.label}</SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  ) : (
                    <span className="font-medium">{channelLabel(row.channelId)}</span>
                  )}
                  {editable ? (
                    <Button variant="ghost" size="icon-sm" className={PAY_TOUCH_ICON} aria-label={`移除渠道 ${channelLabel(row.channelId)}`} onClick={() => removeRow(index)}>
                      <Trash2Icon />
                    </Button>
                  ) : null}
                </div>
                <div className="flex flex-wrap items-end gap-3">
                  <Field className="min-w-32">
                    <FieldLabel htmlFor={`pay-bind-mode-${index}`}>分配模式</FieldLabel>
                    <Select
                      value={row.mode ?? "fixed"}
                      onValueChange={(next) => updateRow(index, { mode: next as PayBindingMode })}
                      items={(Object.keys(PAY_BINDING_MODE) as PayBindingMode[]).map((value) => ({
                        value,
                        label: PAY_BINDING_MODE[value].label,
                      }))}
                      disabled={!editable}
                    >
                      <SelectTrigger id={`pay-bind-mode-${index}`} aria-label="分配模式" className={`w-32 ${PAY_TOUCH_BUTTON}`}>
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectGroup>
                          {(Object.keys(PAY_BINDING_MODE) as PayBindingMode[]).map((value) => (
                            <SelectItem key={value} value={value}>{PAY_BINDING_MODE[value].label}</SelectItem>
                          ))}
                        </SelectGroup>
                      </SelectContent>
                    </Select>
                  </Field>
                  <Field className="w-28">
                    <FieldLabel htmlFor={`pay-bind-weight-${index}`}>权重</FieldLabel>
                    <Input
                      id={`pay-bind-weight-${index}`}
                      className={PAY_TOUCH_BUTTON}
                      type="number"
                      min={0}
                      max={1000}
                      inputMode="numeric"
                      value={String(row.weight ?? 1)}
                      disabled={!editable || (row.mode ?? "fixed") !== "weighted"}
                      onChange={(event) => updateRow(index, { weight: Number(event.target.value) || 0 })}
                    />
                  </Field>
                  <label className="flex min-h-8 cursor-pointer items-center gap-2 pb-1 max-md:min-h-11 pointer-coarse:min-h-11">
                    <Switch
                      className="max-md:min-h-11 max-md:min-w-11 pointer-coarse:min-h-11 pointer-coarse:min-w-11"
                      checked={row.enabled !== false}
                      disabled={!editable}
                      onCheckedChange={(checked) => updateRow(index, { enabled: checked })}
                      aria-label="绑定启用"
                    />
                    <span className="text-sm">{row.enabled !== false ? "启用" : "停用"}</span>
                  </label>
                </div>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
      {editable ? (
        <CardFooter className="flex flex-wrap gap-2">
          <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={addRow} disabled={bindingsQuery.isPending}>
            <PlusIcon data-icon="inline-start" />
            添加渠道
          </Button>
          <Button size="sm" className={PAY_TOUCH_BUTTON} onClick={save} disabled={!dirty || put.isPending}>
            {put.isPending ? <Spinner data-icon="inline-start" /> : null}
            保存绑定
          </Button>
        </CardFooter>
      ) : null}
    </Card>
  );
}

function AssignmentsCard({ app, canManage }: { app: PayApp; canManage: boolean }) {
  const query = usePayAppAssignments(app.id, canManage);
  const put = usePutPayAppAssignments();
  const [rows, setRows] = useState<PayAssignmentPutItem[]>([]);
  const [dirty, setDirty] = useState(false);
  const [newAccountId, setNewAccountId] = useState("");
  const [newRole, setNewRole] = useState<PayRole>("read");
  const [error, setError] = useState<string | null>(null);
  const syncedRef = useRef(false);

  useEffect(() => {
    if (syncedRef.current || dirty) return;
    if (query.data) {
      setRows(query.data.items.map((item: PayAssignment) => ({ accountId: item.accountId, role: item.role })));
      syncedRef.current = true;
    }
  }, [query.data, dirty]);

  const editable = canManage;

  const add = () => {
    const id = newAccountId.trim();
    if (!id) {
      setError("请输入被分配账号的 id");
      return;
    }
    if (rows.some((row) => row.accountId === id)) {
      setError("该账号已在分配列表中");
      return;
    }
    setError(null);
    setRows((current) => [...current, { accountId: id, role: newRole }]);
    setNewAccountId("");
    setDirty(true);
  };

  const save = () => {
    put.mutate(
      { id: app.id, assignments: rows },
      {
        onSuccess: () => {
          toast.success("应用分配已保存");
          setDirty(false);
        },
        onError: (err) => toast.error(errorMessage(err)),
      },
    );
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>账号分配</CardTitle>
        <CardDescription>保存后未列出的分配会被撤销。</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {!canManage ? (
          <p className="text-sm text-muted-foreground">当前账号没有管理该应用的权限。</p>
        ) : query.isPending ? (
          <PayCardsSkeleton label="应用分配加载中" count={1} />
        ) : query.isError ? (
          <PayPanelError title="应用分配暂时无法加载" error={query.error} onRetry={() => void query.refetch()} />
        ) : (
          <>
            {rows.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有分配任何账号。</p>
            ) : (
              <ul className="flex flex-col gap-2">
                {rows.map((row, index) => (
                  <li key={row.accountId} className="flex flex-wrap items-center justify-between gap-2 border-b border-border pb-2 last:border-0 last:pb-0">
                    <span className="font-mono text-xs break-all">{row.accountId}</span>
                    <div className="flex items-center gap-2">
                      <Select
                        value={row.role}
                        onValueChange={(next) => {
                          setRows((current) => current.map((item, i) => (i === index ? { ...item, role: next as PayRole } : item)));
                          setDirty(true);
                        }}
                        items={(Object.keys(PAY_ROLE) as PayRole[]).map((value) => ({ value, label: PAY_ROLE[value].label }))}
                        disabled={!editable}
                      >
                        <SelectTrigger aria-label={`账号 ${row.accountId} 的角色`} className={`w-24 ${PAY_TOUCH_BUTTON}`}>
                          <SelectValue />
                        </SelectTrigger>
                        <SelectContent>
                          <SelectGroup>
                            {(Object.keys(PAY_ROLE) as PayRole[]).map((value) => (
                              <SelectItem key={value} value={value}>{PAY_ROLE[value].label}</SelectItem>
                            ))}
                          </SelectGroup>
                        </SelectContent>
                      </Select>
                      {editable ? (
                        <Button
                          variant="ghost"
                          size="icon-sm"
                          className={PAY_TOUCH_ICON}
                          aria-label={`移除分配 ${row.accountId}`}
                          onClick={() => {
                            setRows((current) => current.filter((_, i) => i !== index));
                            setDirty(true);
                          }}
                        >
                          <Trash2Icon />
                        </Button>
                      ) : null}
                    </div>
                  </li>
                ))}
              </ul>
            )}
            {editable ? (
              <div className="flex flex-wrap items-end gap-2">
                <Field className="min-w-48 flex-1">
                  <FieldLabel htmlFor="pay-assign-account">账号标识</FieldLabel>
                  <Input
                    id="pay-assign-account"
                    className={`font-mono ${PAY_TOUCH_BUTTON}`}
                    value={newAccountId}
                    placeholder="00000000-0000-0000-0000-000000000000"
                    onChange={(event) => setNewAccountId(event.target.value)}
                  />
                </Field>
                <Field className="w-32">
                  <FieldLabel htmlFor="pay-assign-role">角色</FieldLabel>
                  <Select
                    value={newRole}
                    onValueChange={(next) => setNewRole(next as PayRole)}
                    items={(Object.keys(PAY_ROLE) as PayRole[]).map((value) => ({ value, label: PAY_ROLE[value].label }))}
                  >
                    <SelectTrigger id="pay-assign-role" aria-label="新分配角色" className={`w-32 ${PAY_TOUCH_BUTTON}`}>
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        {(Object.keys(PAY_ROLE) as PayRole[]).map((value) => (
                          <SelectItem key={value} value={value}>{PAY_ROLE[value].label}</SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={add}>
                  <PlusIcon data-icon="inline-start" />
                  添加分配
                </Button>
              </div>
            ) : null}
            {error ? <FieldError>{error}</FieldError> : null}
            {editable ? (
              <div>
                <Button size="sm" className={PAY_TOUCH_BUTTON} onClick={save} disabled={!dirty || put.isPending}>
                  {put.isPending ? <Spinner data-icon="inline-start" /> : null}
                  保存分配
                </Button>
              </div>
            ) : null}
          </>
        )}
      </CardContent>
    </Card>
  );
}

function EpayCard({ app, canManage }: { app: PayApp; canManage: boolean }) {
  const update = useUpdatePayApp();
  const [v1Key, setV1Key] = useState("");
  const [v2PrivateKey, setV2PrivateKey] = useState("");
  const [v2AppPublicKey, setV2AppPublicKey] = useState("");
  const [error, setError] = useState<string | null>(null);
  const editable = canManage;

  const save = () => {
    const epayConfig: Record<string, string> = {};
    if (v1Key.trim()) epayConfig.v1Key = v1Key.trim();
    if (v2PrivateKey.trim()) epayConfig.v2PrivateKey = v2PrivateKey.trim();
    if (v2AppPublicKey.trim()) epayConfig.v2AppPublicKey = v2AppPublicKey.trim();
    if (Object.keys(epayConfig).length === 0) {
      setError("至少填写一项凭据字段后再保存");
      return;
    }
    setError(null);
    update.mutate(
      { id: app.id, patch: { epayConfig } },
      {
        onSuccess: () => {
          toast.success("易支付凭据已写入（加密存储，不回显）");
          setV1Key("");
          setV2PrivateKey("");
          setV2AppPublicKey("");
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };

  const clear = () => {
    update.mutate(
      { id: app.id, patch: { clearEpayConfig: true } },
      {
        onSuccess: () => toast.success("易支付凭据已清除"),
        onError: (err) => toast.error(errorMessage(err)),
      },
    );
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>易支付凭据</CardTitle>
        <CardDescription>
          只写不回显。当前状态：{app.epayPid ? "已配置" : "未配置"}（商户号 {app.epayPid || "未设置"}）。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {!editable ? (
          <p className="text-sm text-muted-foreground">当前账号没有管理该应用的权限。</p>
        ) : (
          <>
            <div className="grid gap-3 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="pay-epay-v1">易支付 V1 密钥（MD5）</FieldLabel>
                <Input
                  id="pay-epay-v1"
                  className={PAY_TOUCH_BUTTON}
                  type="password"
                  autoComplete="off"
                  value={v1Key}
                  onChange={(event) => setV1Key(event.target.value)}
                />
                <FieldDescription>写入时密封存储，保存后不回显。</FieldDescription>
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-epay-v2-priv">V2 应用私钥（PEM）</FieldLabel>
                <Input
                  id="pay-epay-v2-priv"
                  className={PAY_TOUCH_BUTTON}
                  type="password"
                  autoComplete="off"
                  value={v2PrivateKey}
                  onChange={(event) => setV2PrivateKey(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="pay-epay-v2-pub">V2 平台公钥（PEM）</FieldLabel>
                <Input
                  id="pay-epay-v2-pub"
                  className={PAY_TOUCH_BUTTON}
                  type="password"
                  autoComplete="off"
                  value={v2AppPublicKey}
                  onChange={(event) => setV2AppPublicKey(event.target.value)}
                />
              </Field>
            </div>
            {error ? <FieldError>{error}</FieldError> : null}
            <div className="flex flex-wrap gap-2">
              <Button size="sm" className={PAY_TOUCH_BUTTON} onClick={save} disabled={update.isPending}>
                {update.isPending ? <Spinner data-icon="inline-start" /> : null}
                写入凭据
              </Button>
              <Button variant="outline" size="sm" className={PAY_TOUCH_BUTTON} onClick={clear} disabled={update.isPending || !app.epayPid}>
                清除已存配置
              </Button>
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}

function AppDetailView({ id }: { id: string }) {
  const appQuery = usePayApp(id);
  const { can } = useCapabilities();
  const canSecrets = can("pay:secrets");
  const deleteApp = useDeletePayApp();
  const [deleteOpen, setDeleteOpen] = useState(false);

  if (appQuery.isPending) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="app-detail">
        <SkeletonHeader />
        <PayCardsSkeleton label="应用详情加载中" count={2} />
      </div>
    );
  }
  if (isPayForbidden(appQuery.error)) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="app-detail">
        <SkeletonHeader />
        <PayForbidden description="当前账号未被分配该应用，也没有全局交易权限。" />
      </div>
    );
  }
  if (appQuery.isError || !appQuery.data) {
    return (
      <div className="flex flex-col gap-4" data-app="pay" data-screen="app-detail">
        <SkeletonHeader />
        <PayPanelError title="应用详情暂时无法加载" error={appQuery.error} onRetry={() => void appQuery.refetch()} />
      </div>
    );
  }

  const app = appQuery.data.app;
  const canManage = can("pay:admin") || roleAtLeast(app.myRole, "manage");

  return (
    <div className="flex flex-col gap-4" data-app="pay" data-screen="app-detail">
      <PageHeader
        eyebrow="业务 · 交易 · 应用"
        title={app.name}
        description={`appid ${app.appid} · 角色 ${PAY_ROLE[app.myRole as PayRole]?.label ?? app.myRole}`}
        actions={
          <>
            <Button variant="outline" className={PAY_TOUCH_BUTTON} render={<Link to="/pay/apps" />} nativeButton={false}>
              <ArrowLeftIcon data-icon="inline-start" />
              返回列表
            </Button>
            <Button variant="outline" className={PAY_TOUCH_BUTTON} onClick={() => void appQuery.refetch()}>
              <RefreshCcwIcon data-icon="inline-start" />
              刷新
            </Button>
          </>
        }
      />

      <BasicInfoCard app={app} canManage={canManage} />
      <SecretsCard app={app} canManage={canManage} canSecrets={canSecrets} />
      <ChannelsBindingCard app={app} canManage={canManage} canAdmin={can("pay:admin")} />
      <EpayCard app={app} canManage={canManage} />
      <AssignmentsCard app={app} canManage={canManage} />

      <Card>
        <CardHeader>
          <CardTitle>停用应用</CardTitle>
          <CardDescription>停用后应用不再接单；已有订单与历史数据保留。</CardDescription>
        </CardHeader>
        <CardContent>
          <Button
            variant="destructive"
            size="sm"
            className={PAY_TOUCH_BUTTON}
            disabled={!canManage || app.status === "disabled"}
            onClick={() => setDeleteOpen(true)}
          >
            <Trash2Icon data-icon="inline-start" />
            停用应用
          </Button>
        </CardContent>
      </Card>

      <ConfirmDestructive
        open={deleteOpen}
        onOpenChange={setDeleteOpen}
        title="停用交易应用？"
        description={`应用「${app.name}」将变为已停用状态，不再接受新订单。`}
        confirmLabel="停用应用"
        confirmWord={app.name}
        pending={deleteApp.isPending}
        onConfirm={() => {
          deleteApp.mutate(app.id, {
            onSuccess: () => {
              setDeleteOpen(false);
              toast.success("应用已停用");
              void appQuery.refetch();
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
    </div>
  );
}

function SkeletonHeader() {
  return (
    <div className="flex flex-col gap-2">
      <Link to="/pay/apps" className={`inline-flex items-center gap-1 text-sm text-muted-foreground hover:underline ${PAY_TOUCH_LINK}`}>
        <ArrowLeftIcon className="size-3.5" />
        返回列表
      </Link>
      <h1 className="text-2xl font-semibold tracking-tight">应用详情</h1>
    </div>
  );
}

export function AppDetailPage() {
  const { id } = useParams<{ id: string }>();
  if (!id) {
    return (
      <EmptyState
        icon={<KeyRoundIcon />}
        title="缺少应用标识"
        description="请从交易应用列表进入应用详情。"
        action={<Button render={<Link to="/pay/apps" />} nativeButton={false}>返回列表</Button>}
      />
    );
  }
  return <AppDetailView id={id} />;
}
