// FDE2E Hive web —— 邮箱设置（自助页，change feat-hive-mail-service；Webmail 入口在 /mail）
//
// 五态：加载骨架 / 空（管理员未开通）/ 错误（可重试）/ 权限不足（缺 mail.basic）/
// 成功（地址、状态、配额、客户端参数、别名、webmail、一次性密码重置）。
// 邮箱密码与 FDE2E 登录密码分离：重置需当前 FDE2E 密码，明文只显示一次。
import { useEffect, useId, useState } from "react";
import {
  ExternalLinkIcon,
  EyeIcon,
  EyeOffIcon,
  KeyRoundIcon,
  MailIcon,
  PencilIcon,
  RefreshCwIcon,
  Trash2Icon,
  UserPlusIcon,
} from "lucide-react";
import { Link } from "react-router";
import { toast } from "sonner";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { SaveBar } from "@/components/blocks/page-footer";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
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
import { Button, buttonVariants } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Progress } from "@/components/ui/progress";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Textarea } from "@/components/ui/textarea";
import { ApiError, type Mailbox } from "@/lib/api";
import { CapabilityGate, useCapabilities } from "@/lib/capability-gate";
import { humanizeErrorMessage } from "@/lib/errors";
import { formatBytes } from "@/lib/format";
import { useMailMe, useMe, useResetMailPassword } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";
import type { WebmailIdentity, WebmailMailbox } from "@/lib/webmail-api";
import {
  useCreateWebmailContact,
  useCreateWebmailMailbox,
  useDeleteWebmailContact,
  useDeleteWebmailMailbox,
  useRenameWebmailMailbox,
  useUpdateWebmailIdentity,
  useWebmailContacts,
  useWebmailIdentities,
  useWebmailMailboxes,
  useWebmailSession,
} from "@/lib/webmail-hooks";
import { toneFor } from "@/lib/status";

export function MailSettingsPage() {
  const caps = useCapabilities();
  const mail = useMailMe(!caps.isLoading && caps.can("mail.basic"));
  const reset = useResetMailPassword();
  const passwordId = useId();
  /* 邮件签名草稿（页面级脏态）：SaveBar 只在有未保存签名时渲染（壳层沉浸式页脚），
     签名保存/还原按钮随之进入底部操作条而不是卡片内自写一行。
     能力门/空态不发 webmail 探测：仅当 `mail.basic` 通过且 `/api/mail/me` 返回 active
     邮箱时才启用会话查询（无权限、未开通、开通中/停用均不请求 /api/mail/webmail/session）。 */
  const signatureMailboxActive = mail.data?.status === "active";
  const signatureSession = useWebmailSession(signatureMailboxActive);
  const signatureActive = signatureMailboxActive && signatureSession.data?.status === "active";
  const identitiesQuery = useWebmailIdentities(signatureActive);
  const identities = identitiesQuery.data ?? [];
  const signatureUpdate = useUpdateWebmailIdentity();
  const [signatureIdentityId, setSignatureIdentityId] = useState("");
  const signatureIdentity =
    identities.find((candidate) => candidate.id === signatureIdentityId) ?? identities[0] ?? null;
  const [signatureDraft, setSignatureDraft] = useState("");
  useEffect(() => {
    if (!signatureIdentity) return;
    setSignatureIdentityId(signatureIdentity.id);
    setSignatureDraft(signatureIdentity.textSignature ?? "");
  }, [signatureIdentity?.id, signatureIdentity?.textSignature]);
  const signatureDirty =
    Boolean(signatureIdentity) && signatureDraft !== (signatureIdentity?.textSignature ?? "");
  const saveSignature = async () => {
    if (!signatureIdentity) return;
    try {
      await signatureUpdate.mutateAsync({ id: signatureIdentity.id, textSignature: signatureDraft });
      toast.success("签名已保存");
    } catch (error) {
      toast.error(humanizeErrorMessage(error, "签名保存失败，请稍后重试。"));
    }
  };
  const revertSignature = () => {
    if (!signatureIdentity) return;
    setSignatureDraft(signatureIdentity.textSignature ?? "");
  };
  const [resetOpen, setResetOpen] = useState(false);
  const [currentPassword, setCurrentPassword] = useState("");
  const [mode, setMode] = useState<"random" | "manual">("random");
  const [newPassword, setNewPassword] = useState("");
  const [confirmPassword, setConfirmPassword] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);

  const notFound = mail.error instanceof ApiError && mail.error.code === "E_MAIL_NOT_FOUND";

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="邮箱设置"
        actions={
          <div className="flex flex-wrap gap-2">
            <Button
              variant="outline"
              size="sm"
              className="max-md:h-11 pointer-coarse:h-11"
              render={<Link to="/mail" />}
              nativeButton={false}
            >
              <MailIcon data-icon="inline-start" />
              进入邮箱
            </Button>
            <Button
              variant="outline"
              size="sm"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => void mail.refetch()}
            >
              <RefreshCwIcon data-icon="inline-start" />
              刷新
            </Button>
          </div>
        }
      />

      <CapabilityGate need="mail.basic" pendingFallback={<MailSkeleton />}>
        {mail.isPending ? (
          <MailSkeleton />
        ) : mail.error ? (
          notFound ? (
            <EmptyState
              icon={<MailIcon />}
              title="还没有工作邮箱"
              description="管理员开通后会自动出现在这里；开通通常几秒内完成。"
              action={
                <Button
                  variant="outline"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => void mail.refetch()}
                >
                  重新检查
                </Button>
              }
            />
          ) : (
            <ErrorState
              title="工作邮箱加载失败"
              message={humanizeErrorMessage(
                mail.error,
                "工作邮箱信息暂时无法加载，请稍后重试。",
              )}
              code={mail.error instanceof ApiError ? mail.error.code : null}
              onRetry={() => void mail.refetch()}
            />
          )
        ) : mail.data ? (
          <MailContent
            mailbox={mail.data}
            onReset={() => setResetOpen(true)}
            resetDisabled={reset.isPending}
            signature={{
              identities,
              identitiesPending: identitiesQuery.isPending,
              identitiesError: identitiesQuery.isError ? identitiesQuery.error : null,
              identity: signatureIdentity,
              identityId: signatureIdentity?.id ?? "",
              onIdentityChange: setSignatureIdentityId,
              draft: signatureDraft,
              onDraftChange: setSignatureDraft,
            }}
          />
        ) : null}
      </CapabilityGate>

      {/* 统一 SaveBar：仅当签名有未保存改动时出现（壳层沉浸式页脚，slideInUp 进场）；
          无改动时不渲染页脚、不占位（保存成功由 toast 承担）。 */}
      <SaveBar
        dirty={signatureActive && signatureDirty}
        pending={signatureUpdate.isPending}
        saveLabel="保存签名"
        description="保存后写信时自动使用最新签名。"
        testId="mail-signature-save-bar"
        onSave={() => void saveSignature()}
        onRevert={revertSignature}
      />

      <Dialog
        open={resetOpen}
        onOpenChange={(open) => {
          setResetOpen(open);
          if (!open) {
            setCurrentPassword("");
            setMode("random");
            setNewPassword("");
            setConfirmPassword("");
            setShowPassword(false);
            reset.reset();
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>设置邮箱密码</DialogTitle>
            <DialogDescription>
              {mode === "random"
                ? "生成一次性随机邮箱密码；关闭后无法再次查看。"
                : "手动设置独立邮箱密码；FDE2E 改密不会覆盖它。"}
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor={passwordId}>当前 FDE2E 密码</FieldLabel>
            <Input
              id={passwordId}
              type="password"
              autoComplete="current-password"
              value={currentPassword}
              onChange={(event) => setCurrentPassword(event.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel>密码模式</FieldLabel>
            <RadioGroup
              value={mode}
              onValueChange={(value) => setMode(value as "random" | "manual")}
              aria-label="邮箱密码模式"
            >
              <label className="flex items-start gap-2 rounded-lg border p-3 text-sm">
                <RadioGroupItem value="random" className="mt-0.5" />
                <span className="font-medium">生成随机密码</span>
              </label>
              <label className="flex items-start gap-2 rounded-lg border p-3 text-sm">
                <RadioGroupItem value="manual" className="mt-0.5" />
                <span className="font-medium">手动设置独立密码</span>
              </label>
            </RadioGroup>
          </Field>
          {mode === "manual" ? (
            <>
              <Field>
                <FieldLabel htmlFor={`${passwordId}-new`}>新邮箱密码</FieldLabel>
                <Input
                  id={`${passwordId}-new`}
                  type={showPassword ? "text" : "password"}
                  autoComplete="new-password"
                  value={newPassword}
                  onChange={(event) => setNewPassword(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor={`${passwordId}-confirm`}>确认新邮箱密码</FieldLabel>
                <Input
                  id={`${passwordId}-confirm`}
                  type={showPassword ? "text" : "password"}
                  autoComplete="new-password"
                  value={confirmPassword}
                  onChange={(event) => setConfirmPassword(event.target.value)}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => setShowPassword((value) => !value)}
                >
                  {showPassword ? <EyeOffIcon data-icon="inline-start" /> : <EyeIcon data-icon="inline-start" />}
                  {showPassword ? "隐藏密码" : "显示密码"}
                </Button>
              </Field>
            </>
          ) : null}
          {reset.error ? (
            <p className="text-sm text-destructive">
              {humanizeErrorMessage(
                reset.error,
                "密码设置失败，请检查当前密码后重试。",
              )}
            </p>
          ) : null}
          <DialogFooter>
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => setResetOpen(false)}
            >
              取消
            </Button>
            <Button
              className="max-md:h-11 pointer-coarse:h-11"
              disabled={
                reset.isPending ||
                currentPassword.length < 10 ||
                (mode === "manual" &&
                  (newPassword.length < 10 || newPassword !== confirmPassword))
              }
              onClick={() => {
                reset.mutate(
                  {
                    currentPassword,
                    mode,
                    newPassword: mode === "manual" ? newPassword : undefined,
                    confirmPassword: mode === "manual" ? confirmPassword : undefined,
                  },
                  {
                    onSuccess: (result) => {
                      if (result.password) setSecret(result.password);
                      setResetOpen(false);
                      setCurrentPassword("");
                      setNewPassword("");
                      setConfirmPassword("");
                      toast.success("邮箱密码已更新");
                    },
                  },
                );
              }}
            >
              {reset.isPending ? "处理中…" : "保存"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <OneTimeSecretDialog
        open={secret !== null}
        onOpenChange={(open) => {
          if (!open) setSecret(null);
        }}
        title="邮箱密码已重置"
        description="用下面的密码登录网页邮箱或配置 IMAP/SMTP。"
        fields={[{ label: "邮箱密码", value: secret ?? "" }]}
      />
    </div>
  );
}

function MailSkeleton() {
  return (
    <div
      className="flex flex-col gap-4"
      aria-busy="true"
      aria-label="正在加载工作邮箱"
    >
      <Card>
        <CardHeader>
          <Skeleton className="h-5 w-56 max-w-full" />
          <Skeleton className="h-4 w-72 max-w-full" />
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap gap-2">
            <Skeleton className="h-7 w-28" />
            <Skeleton className="h-7 w-28" />
            <Skeleton className="h-7 w-24" />
          </div>
          <Skeleton className="h-1 w-full rounded-full" />
          <Skeleton className="h-3 w-56 max-w-full" />
          <Skeleton className="h-3 w-40 max-w-full" />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <Skeleton className="h-5 w-28" />
          <Skeleton className="h-4 w-64 max-w-full" />
        </CardHeader>
        <CardContent className="grid gap-3 lg:grid-cols-2">
          {Array.from({ length: 4 }, (_, index) => (
            <div key={index} className="flex flex-col gap-1">
              <Skeleton className="h-3 w-16" />
              <Skeleton className="h-4 w-44 max-w-full" />
            </div>
          ))}
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <Skeleton className="h-5 w-20" />
          <Skeleton className="h-4 w-64 max-w-full" />
        </CardHeader>
        <CardContent className="flex flex-col gap-2">
          <Skeleton className="h-4 w-52 max-w-full" />
          <Skeleton className="h-3 w-36 max-w-full" />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <Skeleton className="h-5 w-12" />
          <Skeleton className="h-4 w-72 max-w-full" />
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <Skeleton className="h-3 w-20" />
          <Skeleton className="h-24 w-full" />
          <Skeleton className="h-7 w-24" />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <Skeleton className="h-5 w-12" />
          <Skeleton className="h-4 w-64 max-w-full" />
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-col gap-2 sm:flex-row">
            <Skeleton className="h-8 flex-1" />
            <Skeleton className="h-8 flex-1" />
            <Skeleton className="h-8 w-20" />
          </div>
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </CardContent>
      </Card>
      <Card>
        <CardHeader>
          <Skeleton className="h-5 w-10" />
          <Skeleton className="h-4 w-72 max-w-full" />
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-col gap-2 sm:flex-row">
            <Skeleton className="h-8 flex-1" />
            <Skeleton className="h-8 w-24" />
          </div>
          <Skeleton className="h-12 w-full" />
        </CardContent>
      </Card>
      <span className="sr-only">正在加载邮箱地址、配额与客户端设置…</span>
    </div>
  );
}

type SignatureDraft = {
  identities: WebmailIdentity[];
  identitiesPending: boolean;
  identitiesError: Error | null;
  identity: WebmailIdentity | null;
  identityId: string;
  onIdentityChange: (id: string) => void;
  draft: string;
  onDraftChange: (value: string) => void;
};

function MailContent({
  mailbox,
  onReset,
  resetDisabled,
  signature,
}: {
  mailbox: Mailbox;
  onReset: () => void;
  resetDisabled: boolean;
  signature: SignatureDraft;
}) {
  const status = toneFor("mailbox", mailbox.status);
  const webmailSession = useWebmailSession();
  const sendQuota = webmailSession.data?.sendQuota;
  const percent =
    mailbox.quotaBytes > 0
      ? Math.min(100, Math.round((mailbox.usedBytes / mailbox.quotaBytes) * 100))
      : 0;
  const me = useMe();
  const isAdmin = isAdminAccount(me.data?.account?.role);
  const tokenLogin = me.data?.tokenLogin === true;
  const client = mailbox.client;
  const aliasDomain = mailbox.address.split("@")[1] || "你的域名";
  const clientText = client
    ? [
        `IMAP：${client.imapHost}:${client.imapPort}（${client.imapSecure ? "SSL/TLS" : "明文"}）`,
        `SMTP：${client.smtpHost}:${client.smtpPort}（${client.smtpSecure ? "SSL/TLS" : "明文"}）`,
        `提交端口：${client.submissionPort}`,
        `用户名：${client.username}`,
        "密码：通过「重置邮箱密码」获取",
      ].join("\n")
    : "";

  return (
    <div className="flex flex-col gap-4">
      {tokenLogin ? (
        <Alert>
          <MailIcon />
          <AlertTitle>令牌登录</AlertTitle>
          <AlertDescription>
            当前以登录链接的令牌身份访问，可查看邮箱设置与收发邮件；重置邮箱密码需要重新以 FDE2E 账号登录并校验当前密码。
          </AlertDescription>
        </Alert>
      ) : null}
      {mailbox.status === "pending" ? (
        <Alert>
          <MailIcon />
          <AlertTitle>邮箱正在开通</AlertTitle>
          <AlertDescription>邮件引擎正在创建邮箱，页面每 5 秒自动刷新。</AlertDescription>
        </Alert>
      ) : null}
      {mailbox.status === "suspended" ? (
        <Alert variant="destructive">
          <MailIcon />
          <AlertTitle>邮箱已停用</AlertTitle>
          <AlertDescription>当前无法收发邮件；如需恢复请联系管理员。</AlertDescription>
        </Alert>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle className="flex flex-wrap items-center gap-2">
            <span className="font-mono">{mailbox.address}</span>
            <StatusBadge tone={status.tone} label={status.label} description={status.description} />
          </CardTitle>
          <CardDescription>
            {mailbox.displayName || mailbox.address} · 配额 {formatBytes(mailbox.quotaBytes)}
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          <div className="flex flex-wrap gap-2">
            <CopyButton
              value={mailbox.address}
              label="复制邮箱地址"
              size="sm"
              variant="outline"
              showLabel
              className="max-md:h-11 pointer-coarse:h-11"
            />
            {mailbox.webmailUrl ? (
              <a
                className={buttonVariants({
                  variant: "outline",
                  size: "sm",
                  className: "max-md:h-11 pointer-coarse:h-11",
                })}
                href={mailbox.webmailUrl}
                target="_blank"
                rel="noreferrer"
              >
                <ExternalLinkIcon data-icon="inline-start" />
                打开网页邮箱
              </a>
            ) : null}
            <Button
              variant="outline"
              size="sm"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={onReset}
              disabled={resetDisabled || mailbox.status !== "active" || tokenLogin}
              title={tokenLogin ? "令牌登录身份不能重置邮箱密码，请使用 FDE2E 账号登录后操作" : undefined}
            >
              <KeyRoundIcon data-icon="inline-start" />
              设置邮箱密码
            </Button>
          </div>
          <div className="flex flex-col gap-1.5">
            <Progress
              value={percent}
              aria-label="邮箱配额使用率"
              aria-valuetext={`${percent}%`}
              className="[&_[data-slot=progress-indicator]]:min-w-2"
            />
            <p className="text-xs text-muted-foreground">
              已用 {formatBytes(mailbox.usedBytes)} / {formatBytes(mailbox.quotaBytes)}（{percent}%
              {mailbox.usedBytes === 0 ? "，尚未使用" : ""}）
            </p>
          </div>
          {sendQuota ? (
            <p className="text-xs text-muted-foreground">
              今日发送 {sendQuota.used} / {sendQuota.limit} 封，剩余 {sendQuota.remaining} 封；
              UTC 00:00 重置。
            </p>
          ) : null}
          <p className="text-xs text-muted-foreground">
            {mailbox.passwordSetAt
              ? `独立邮箱密码，最近更新：${new Date(mailbox.passwordSetAt).toLocaleString()}`
              : "独立邮箱密码，尚未设置"}
          </p>
        </CardContent>
      </Card>

      {client ? (
        <Card>
          <CardHeader>
            <CardTitle>客户端设置</CardTitle>
            <CardDescription>网页邮箱之外，也可用 Apple Mail / Thunderbird 等客户端。</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <dl className="grid gap-3 text-sm lg:grid-cols-2">
              <div>
                <dt className="text-muted-foreground">IMAP 收信</dt>
                <dd className="font-mono">
                  {client.imapHost}:{client.imapPort}（{client.imapSecure ? "SSL/TLS" : "明文"}）
                </dd>
              </div>
              <div>
                <dt className="text-muted-foreground">SMTP 发信</dt>
                <dd className="font-mono">
                  {client.smtpHost}:{client.smtpPort}（{client.smtpSecure ? "SSL/TLS" : "明文"}）
                </dd>
              </div>
              <div>
                <dt className="text-muted-foreground">提交端口</dt>
                <dd className="font-mono">{client.submissionPort}</dd>
              </div>
              <div>
                <dt className="text-muted-foreground">用户名</dt>
                <dd className="font-mono">{client.username}</dd>
              </div>
            </dl>
            <div>
              <CopyButton
                value={clientText}
                label="复制客户端配置"
                size="sm"
                variant="outline"
                showLabel
                className="max-md:h-11 pointer-coarse:h-11"
              />
            </div>
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle>别名</CardTitle>
          <CardDescription>别名只收不发。</CardDescription>
        </CardHeader>
        <CardContent>
          {mailbox.aliases && mailbox.aliases.length > 0 ? (
            <ul className="flex flex-col gap-2 text-sm">
              {mailbox.aliases.map((alias) => (
                <li key={alias.id} className="flex items-center justify-between gap-2">
                  <span className="font-mono">{alias.address}</span>
                  <CopyButton
                    value={alias.address}
                    label={`复制 ${alias.address}`}
                    size="icon-sm"
                    className="max-md:size-11 pointer-coarse:size-11"
                  />
                </li>
              ))}
            </ul>
          ) : isAdmin ? (
            <div className="flex flex-col items-start gap-2">
              <p className="text-sm text-muted-foreground">
                还没有别名。为
                <span className="font-mono"> {mailbox.address} </span>
                创建第一个别名（例如 <span className="font-mono">hello@{aliasDomain}</span>）。
              </p>
              <Button
                variant="outline"
                size="sm"
                className="max-md:h-11 pointer-coarse:h-11"
                render={<Link to="/mailboxes" />}
                nativeButton={false}
              >
                去邮箱管理 → 管理别名
              </Button>
            </div>
          ) : (
            <p className="text-sm text-muted-foreground">
              还没有别名。如需使用别名收信，请联系管理员开通。
            </p>
          )}
        </CardContent>
      </Card>

      <MailSignatureCard enabled={mailbox.status === "active"} signature={signature} />
      <MailContactsCard enabled={mailbox.status === "active"} />
      <MailLabelsCard enabled={mailbox.status === "active"} />
    </div>
  );
}

function MailSignatureCard({
  enabled,
  signature,
}: {
  enabled: boolean;
  signature: SignatureDraft;
}) {
  if (!enabled) return null;
  const {
    identities,
    identitiesPending,
    identitiesError,
    identity,
    identityId,
    onIdentityChange,
    draft,
    onDraftChange,
  } = signature;
  return (
    <Card>
      <CardHeader>
        <CardTitle>邮件签名</CardTitle>
        <CardDescription>
          纯文本签名，写信时自动插入到引用/转发内容之前；最多 2000 个字符。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {identitiesPending ? (
          <Skeleton className="h-24 w-full" />
        ) : identitiesError ? (
          <p className="text-sm text-muted-foreground">
            签名暂时无法加载：
            {humanizeErrorMessage(identitiesError, "请稍后重试。")}
          </p>
        ) : identities.length === 0 ? (
          <p className="text-sm text-muted-foreground">邮箱引擎暂未返回发件身份。</p>
        ) : (
          <>
            {identities.length > 1 ? (
              <Field>
                <FieldLabel>发件身份</FieldLabel>
                <Select
                  value={identityId}
                  items={identities.map((candidate) => ({
                    value: candidate.id,
                    label: candidate.email,
                  }))}
                  onValueChange={(value) => value !== null && onIdentityChange(value)}
                >
                  <SelectTrigger aria-label="签名发件身份">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    {identities.map((candidate) => (
                      <SelectItem key={candidate.id} value={candidate.id}>
                        {candidate.email}
                      </SelectItem>
                    ))}
                  </SelectContent>
                </Select>
              </Field>
            ) : (
              <p className="font-mono text-xs text-muted-foreground">{identity?.email}</p>
            )}
            <Field>
              <FieldLabel htmlFor="mail-signature">签名内容</FieldLabel>
              <Textarea
                id="mail-signature"
                rows={4}
                maxLength={2000}
                value={draft}
                placeholder={"-- \n陈屿 · FDE2E"}
                onChange={(event) => onDraftChange(event.target.value)}
              />
              <span className="text-xs text-muted-foreground">{draft.length}/2000</span>
            </Field>
          </>
        )}
      </CardContent>
    </Card>
  );
}

function MailContactsCard({ enabled }: { enabled: boolean }) {
  const session = useWebmailSession(enabled);
  const active = enabled && session.data?.status === "active";
  const contactsQuery = useWebmailContacts(active);
  const create = useCreateWebmailContact();
  const remove = useDeleteWebmailContact();
  const [name, setName] = useState("");
  const [email, setEmail] = useState("");
  const contacts = contactsQuery.data ?? [];

  if (!enabled) return null;

  const submit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!email.trim()) return;
    try {
      await create.mutateAsync({ name: name.trim() || undefined, email: email.trim() });
      setName("");
      setEmail("");
      toast.success("联系人已添加");
    } catch (error) {
      toast.error(humanizeErrorMessage(error, "联系人添加失败，请稍后重试。"));
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>通讯录</CardTitle>
        <CardDescription>
          写信时自动补全收件人；联系人保存在邮箱默认地址簿，最多读取 200 条。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form className="flex flex-col gap-2 sm:flex-row sm:items-end" onSubmit={(event) => void submit(event)}>
          <Field className="min-w-0 flex-1">
            <FieldLabel htmlFor="contact-name">姓名</FieldLabel>
            <Input
              id="contact-name"
              value={name}
              maxLength={200}
              placeholder="例如 张三"
              autoComplete="off"
              onChange={(event) => setName(event.target.value)}
            />
          </Field>
          <Field className="min-w-0 flex-1">
            <FieldLabel htmlFor="contact-email">邮箱</FieldLabel>
            <Input
              id="contact-email"
              type="email"
              required
              value={email}
              maxLength={320}
              placeholder="name@example.com"
              autoComplete="off"
              onChange={(event) => setEmail(event.target.value)}
            />
          </Field>
          <Button
            type="submit"
            className="max-md:h-11 pointer-coarse:h-11"
            disabled={create.isPending || !email.trim()}
          >
            <UserPlusIcon data-icon="inline-start" />
            {create.isPending ? "添加中…" : "添加"}
          </Button>
        </form>

        {contactsQuery.isPending ? (
          <Skeleton className="h-20 w-full" />
        ) : contactsQuery.isError ? (
          <p className="text-sm text-muted-foreground">
            通讯录暂时无法加载：
            {humanizeErrorMessage(contactsQuery.error, "请稍后重试。")}
          </p>
        ) : contacts.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            通讯录还是空的；添加后写信时会自动补全。
          </p>
        ) : (
          <ul className="flex flex-col divide-y rounded-md border">
            {contacts.map((contact) => (
              <li key={contact.id} className="flex items-center gap-3 px-3 py-2">
                <div className="min-w-0 flex-1">
                  <p className="truncate text-sm font-medium">{contact.name || contact.emails[0]}</p>
                  <p className="truncate font-mono text-xs text-muted-foreground">
                    {contact.emails[0]}
                    {contact.emails.length > 1 ? ` +${contact.emails.length - 1}` : ""}
                  </p>
                </div>
                <Button
                  type="button"
                  variant="ghost"
                  size="icon-sm"
                  className="max-md:size-11 pointer-coarse:size-11"
                  aria-label={`删除联系人 ${contact.name || contact.emails[0]}`}
                  disabled={remove.isPending}
                  onClick={() => {
                    remove.mutate(contact.id, {
                      onSuccess: () => toast.success("联系人已删除"),
                      onError: (error) =>
                        toast.error(humanizeErrorMessage(error, "联系人删除失败，请稍后重试。")),
                    });
                  }}
                >
                  <Trash2Icon />
                </Button>
              </li>
            ))}
          </ul>
        )}
      </CardContent>
    </Card>
  );
}

function MailLabelsCard({ enabled }: { enabled: boolean }) {
  const session = useWebmailSession(enabled);
  const active = enabled && session.data?.status === "active";
  const mailboxesQuery = useWebmailMailboxes(active);
  const create = useCreateWebmailMailbox();
  const rename = useRenameWebmailMailbox();
  const remove = useDeleteWebmailMailbox();
  const [name, setName] = useState("");
  const [editing, setEditing] = useState<WebmailMailbox | null>(null);
  const [editingName, setEditingName] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<WebmailMailbox | null>(null);
  const labels = (mailboxesQuery.data?.mailboxes ?? []).filter((mailbox) => !mailbox.role);

  if (!enabled) return null;

  const submit = async (event: React.FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    if (!name.trim()) return;
    try {
      await create.mutateAsync({ name: name.trim() });
      setName("");
      toast.success("标签已创建");
    } catch (error) {
      toast.error(humanizeErrorMessage(error, "标签创建失败，请稍后重试。"));
    }
  };

  const startRename = (mailbox: WebmailMailbox) => {
    setEditing(mailbox);
    setEditingName(mailbox.name);
  };

  const saveRename = async () => {
    if (!editing || !editingName.trim()) return;
    try {
      await rename.mutateAsync({ id: editing.id, name: editingName.trim() });
      toast.success("标签已重命名");
      setEditing(null);
    } catch (error) {
      toast.error(humanizeErrorMessage(error, "标签重命名失败，请稍后重试。"));
    }
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>标签</CardTitle>
        <CardDescription>
          自定义标签/文件夹；读信时可添加标签，邮件仍保留在收件箱。删除标签不会删除邮件。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <form className="flex flex-col gap-2 sm:flex-row" onSubmit={(event) => void submit(event)}>
          <Input
            id="label-name"
            value={name}
            maxLength={100}
            placeholder="新标签名称，例如 客户 / 待办"
            autoComplete="off"
            onChange={(event) => setName(event.target.value)}
          />
          <Button
            type="submit"
            className="max-md:h-11 pointer-coarse:h-11"
            disabled={create.isPending || !name.trim()}
          >
            {create.isPending ? "创建中…" : "创建标签"}
          </Button>
        </form>

        {mailboxesQuery.isPending ? (
          <Skeleton className="h-20 w-full" />
        ) : mailboxesQuery.isError ? (
          <p className="text-sm text-muted-foreground">
            标签暂时无法加载：
            {humanizeErrorMessage(mailboxesQuery.error, "请稍后重试。")}
          </p>
        ) : labels.length === 0 ? (
          <p className="text-sm text-muted-foreground">还没有自定义标签。</p>
        ) : (
          <ul className="flex flex-col divide-y rounded-md border">
            {labels.map((label) => (
              <li key={label.id} className="flex items-center gap-2 px-3 py-2">
                {editing?.id === label.id ? (
                  <>
                    <Input
                      value={editingName}
                      maxLength={100}
                      aria-label={`重命名 ${label.name}`}
                      onChange={(event) => setEditingName(event.target.value)}
                    />
                    <Button
                      size="sm"
                      disabled={rename.isPending || !editingName.trim()}
                      onClick={() => void saveRename()}
                    >
                      保存
                    </Button>
                    <Button size="sm" variant="ghost" onClick={() => setEditing(null)}>
                      取消
                    </Button>
                  </>
                ) : (
                  <>
                    <div className="min-w-0 flex-1">
                      <p className="truncate text-sm font-medium">{label.name}</p>
                      <p className="text-xs text-muted-foreground">
                        {label.totalEmails ?? 0} 封邮件
                      </p>
                    </div>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      className="max-md:size-11 pointer-coarse:size-11"
                      aria-label={`重命名标签 ${label.name}`}
                      onClick={() => startRename(label)}
                    >
                      <PencilIcon />
                    </Button>
                    <Button
                      type="button"
                      variant="ghost"
                      size="icon-sm"
                      className="max-md:size-11 pointer-coarse:size-11"
                      aria-label={`删除标签 ${label.name}`}
                      onClick={() => setDeleteTarget(label)}
                    >
                      <Trash2Icon />
                    </Button>
                  </>
                )}
              </li>
            ))}
          </ul>
        )}

        <AlertDialog
          open={deleteTarget !== null}
          onOpenChange={(open) => {
            if (!open) setDeleteTarget(null);
          }}
        >
          <AlertDialogContent>
            <AlertDialogHeader>
              <AlertDialogTitle>删除标签「{deleteTarget?.name}」？</AlertDialogTitle>
              <AlertDialogDescription>
                邮件不会被删除，只是不再属于这个标签；此操作不可撤销。
              </AlertDialogDescription>
            </AlertDialogHeader>
            <AlertDialogFooter>
              <AlertDialogCancel>取消</AlertDialogCancel>
              <AlertDialogAction
                className={buttonVariants({ variant: "destructive" })}
                onClick={() => {
                  const target = deleteTarget;
                  if (!target) return;
                  remove.mutate(target.id, {
                    onSuccess: () => toast.success("标签已删除"),
                    onError: (error) =>
                      toast.error(humanizeErrorMessage(error, "标签删除失败，请稍后重试。")),
                  });
                  setDeleteTarget(null);
                }}
              >
                删除标签
              </AlertDialogAction>
            </AlertDialogFooter>
          </AlertDialogContent>
        </AlertDialog>
      </CardContent>
    </Card>
  );
}
