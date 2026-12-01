// FDE2E Hive web —— 工作邮箱（自助页，change feat-hive-mail-service）
//
// 五态：加载骨架 / 空（管理员未开通）/ 错误（可重试）/ 权限不足（缺 mail.basic）/
// 成功（地址、状态、配额、客户端参数、别名、webmail、一次性密码重置）。
// 邮箱密码与 Hive 登录密码分离：重置需当前 Hive 密码，明文只显示一次。
import { useId, useState } from "react";
import {
  ExternalLinkIcon,
  KeyRoundIcon,
  MailIcon,
  RefreshCwIcon,
} from "lucide-react";
import { toast } from "sonner";

import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError, type Mailbox } from "@/lib/api";
import { CapabilityGate, useCapabilities } from "@/lib/capability-gate";
import { formatBytes } from "@/lib/format";
import { useMailMe, useResetMailPassword } from "@/lib/hooks";
import { toneFor } from "@/lib/status";

export function MailPage() {
  const caps = useCapabilities();
  const mail = useMailMe(!caps.isLoading && caps.can("mail.basic"));
  const reset = useResetMailPassword();
  const passwordId = useId();
  const [resetOpen, setResetOpen] = useState(false);
  const [currentPassword, setCurrentPassword] = useState("");
  const [secret, setSecret] = useState<string | null>(null);

  const notFound = mail.error instanceof ApiError && mail.error.code === "E_MAIL_NOT_FOUND";

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        eyebrow="账户"
        title="工作邮箱"
        description="你的公司邮箱地址、配额与客户端设置。邮箱密码与 Hive 登录密码分离。"
        actions={
          <Button variant="outline" size="sm" onClick={() => void mail.refetch()}>
            <RefreshCwIcon data-icon="inline-start" />
            刷新
          </Button>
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
                <Button variant="outline" onClick={() => void mail.refetch()}>
                  重新检查
                </Button>
              }
            />
          ) : (
            <ErrorState
              title="工作邮箱加载失败"
              message={mail.error.message}
              code={mail.error instanceof ApiError ? mail.error.code : null}
              onRetry={() => void mail.refetch()}
            />
          )
        ) : mail.data ? (
          <MailContent
            mailbox={mail.data}
            onReset={() => setResetOpen(true)}
            resetDisabled={reset.isPending}
          />
        ) : null}
      </CapabilityGate>

      <Dialog
        open={resetOpen}
        onOpenChange={(open) => {
          setResetOpen(open);
          if (!open) {
            setCurrentPassword("");
            reset.reset();
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>重置邮箱密码</DialogTitle>
            <DialogDescription>
              先验证当前 Hive 登录密码；新邮箱密码只显示一次，请立即复制保存。
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel htmlFor={passwordId}>当前 Hive 密码</FieldLabel>
            <Input
              id={passwordId}
              type="password"
              autoComplete="current-password"
              value={currentPassword}
              onChange={(event) => setCurrentPassword(event.target.value)}
            />
          </Field>
          {reset.error ? (
            <p className="text-sm text-destructive">{reset.error.message}</p>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setResetOpen(false)}>
              取消
            </Button>
            <Button
              disabled={reset.isPending || currentPassword.length < 10}
              onClick={() => {
                reset.mutate(
                  { currentPassword },
                  {
                    onSuccess: (result) => {
                      setSecret(result.password);
                      setResetOpen(false);
                      setCurrentPassword("");
                      toast.success("邮箱密码已重置");
                    },
                  },
                );
              }}
            >
              {reset.isPending ? "重置中…" : "重置密码"}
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
        description="用下面的密码登录网页邮箱或配置 IMAP/SMTP；Hive 登录密码不受影响。"
        fields={[{ label: "邮箱密码", value: secret ?? "" }]}
      />
    </div>
  );
}

function MailSkeleton() {
  return (
    <div className="flex flex-col gap-4">
      <Skeleton className="h-32 w-full" />
      <Skeleton className="h-40 w-full" />
    </div>
  );
}

function MailContent({
  mailbox,
  onReset,
  resetDisabled,
}: {
  mailbox: Mailbox;
  onReset: () => void;
  resetDisabled: boolean;
}) {
  const status = toneFor("mailbox", mailbox.status);
  const percent =
    mailbox.quotaBytes > 0
      ? Math.min(100, Math.round((mailbox.usedBytes / mailbox.quotaBytes) * 100))
      : 0;
  const client = mailbox.client;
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
            <CopyButton value={mailbox.address} label="复制邮箱地址" size="sm" variant="outline" showLabel />
            {mailbox.webmailUrl ? (
              <a
                className={buttonVariants({ variant: "outline", size: "sm" })}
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
              onClick={onReset}
              disabled={resetDisabled || mailbox.status !== "active"}
            >
              <KeyRoundIcon data-icon="inline-start" />
              重置邮箱密码
            </Button>
          </div>
          <div className="flex flex-col gap-1.5">
            <Progress
              value={percent}
              aria-label="邮箱配额使用率"
              aria-valuetext={`${percent}%`}
            />
            <p className="text-xs text-muted-foreground">
              已用 {formatBytes(mailbox.usedBytes)} / {formatBytes(mailbox.quotaBytes)}（{percent}%）
            </p>
          </div>
          {mailbox.passwordSetAt ? (
            <p className="text-xs text-muted-foreground">
              最近重置：{new Date(mailbox.passwordSetAt).toLocaleString()}
            </p>
          ) : (
            <p className="text-xs text-muted-foreground">
              还没有可用邮箱密码；请点「重置邮箱密码」获取一次。
            </p>
          )}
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
              <CopyButton value={clientText} label="复制客户端配置" size="sm" variant="outline" showLabel />
            </div>
          </CardContent>
        </Card>
      ) : null}

      <Card>
        <CardHeader>
          <CardTitle>别名</CardTitle>
          <CardDescription>别名只收不发；由管理员在「邮箱管理」里维护。</CardDescription>
        </CardHeader>
        <CardContent>
          {mailbox.aliases && mailbox.aliases.length > 0 ? (
            <ul className="flex flex-col gap-2 text-sm">
              {mailbox.aliases.map((alias) => (
                <li key={alias.id} className="flex items-center justify-between gap-2">
                  <span className="font-mono">{alias.address}</span>
                  <CopyButton value={alias.address} label={`复制 ${alias.address}`} size="icon-sm" />
                </li>
              ))}
            </ul>
          ) : (
            <p className="text-sm text-muted-foreground">暂无别名。</p>
          )}
        </CardContent>
      </Card>
    </div>
  );
}
