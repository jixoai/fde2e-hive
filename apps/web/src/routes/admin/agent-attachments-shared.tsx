// FDE2E Hive web —— AI 员工挂靠共享展示件（change feat-agent-attachment-token-login）
//
// 列表表格/卡片行 + 状态徽章 + 一次性令牌对话框（含三条快速登录链接）+ 撤销确认。
// 官方 shadcn 件组合（OneTimeSecretDialog/CopyButton/StatusBadge/ConfirmDestructive），
// 不手写玻璃，不复用设计原型 CSS。
import { LinkIcon, UserRoundCheckIcon } from "lucide-react";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { CopyButton } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Button } from "@/components/ui/button";
import { Field, FieldLabel } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import type { AgentAttachment, AgentAttachmentToken } from "@/lib/api";
import { quickLoginLinks } from "@/lib/entry";
import { formatDateTime } from "@/lib/format";
import type { StatusTone } from "@/lib/status";

export const TOUCH = "max-md:h-11 pointer-coarse:h-11";

/** 挂靠状态 → 语义徽章 tone（已挂靠 success / 已撤销 danger / 已过期 warning）。 */
export function attachmentTone(status: AgentAttachment["status"]): StatusTone {
  switch (status) {
    case "active":
      return "success";
    case "expired":
      return "warning";
    case "revoked":
      return "danger";
    default:
      return "neutral";
  }
}

export function AttachmentStatusBadge({ attachment }: { attachment: AgentAttachment }) {
  return (
    <StatusBadge
      tone={attachmentTone(attachment.status)}
      label={attachment.statusLabel}
      description={attachment.revokedAt ? `撤销于 ${formatDateTime(attachment.revokedAt)}` : undefined}
    />
  );
}

/** 令牌状态徽章（有效 success / 即将过期 warning / 已吊销 danger / 未生成 neutral）。 */
export function AttachmentTokenBadge({ attachment }: { attachment: AgentAttachment }) {
  const tone = attachmentTokenTone(attachment);
  const token = attachment.token;
  if (!token) return <StatusBadge tone="neutral" label="未生成" />;
  return <StatusBadge tone={tone} label={token.statusLabel || token.status} />;
}

export function attachmentTokenTone(attachment: AgentAttachment): StatusTone {
  const token = attachment.token;
  if (!token) return "neutral";
  if (token.status === "active") return "success";
  if (token.status === "expired") return "warning";
  return "danger";
}

/** 挂靠列表空态。 */
export function AgentAttachmentsEmpty({
  mode,
  onCreate,
}: {
  mode: "admin" | "self";
  onCreate?: () => void;
}) {
  if (mode === "self") {
    return (
      <EmptyState
        icon={<UserRoundCheckIcon />}
        title="还没有挂靠的 AI 员工"
        description="管理员把 AI 员工挂靠给你后，会在这里出现；你可以为其签发访问令牌与快速登录链接。"
      />
    );
  }
  return (
    <EmptyState
      icon={<UserRoundCheckIcon />}
      title="还没有挂靠的 AI 员工"
      description="把缺少人权的 AI 员工挂靠给一个内部账号，受托方即可获得其访问令牌与快速登录链接。"
      action={
        onCreate ? (
          <Button className={TOUCH} onClick={onCreate}>
            添加挂靠
          </Button>
        ) : undefined
      }
    />
  );
}

/** 一次性令牌对话框：明文 + 三条快速登录链接（accounts / hive / mail）+ 仅显示一次。 */
export function AttachmentTokenDialog({
  open,
  onOpenChange,
  token,
  attachment,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  token: string | null;
  attachment: AgentAttachment | null;
}) {
  const links = token ? quickLoginLinks(token) : [];
  const agentName = attachment?.agentDisplayName || attachment?.agentUsername || "AI 员工";
  const fields = token
    ? [
        { label: "访问令牌", value: token, copyLabel: "复制令牌" },
        ...links.map((link) => ({
          label: `快速登录链接 · ${link.label}`,
          value: link.url,
          copyLabel: `复制${link.label}快速登录链接`,
        })),
      ]
    : [];
  return (
    <OneTimeSecretDialog
      open={open}
      onOpenChange={onOpenChange}
      title="访问令牌已生成"
      description={`这是「${agentName}」的访问令牌与快速登录链接；关闭后只能看到前缀。`}
      fields={fields}
      note="仅显示一次。关闭后无法再次查看，请交给受托方妥善保存；登录链接包含令牌，请勿公开分享。"
      confirmLabel="我已保存，关闭"
    >
      <div className="flex flex-wrap gap-2 text-xs text-muted-foreground">
        <LinkIcon className="size-3.5" aria-hidden />
        <span>快速登录链接在浏览器打开即以免密方式以该 AI 员工身份访问；令牌会保留在地址栏中作为凭证（不写入浏览器存储），同一浏览器可同时打开多个 AI 员工的链接互不冲突。请妥善保管，勿公开分享。</span>
      </div>
    </OneTimeSecretDialog>
  );
}

/** 撤销挂靠确认（破坏性：吊销令牌并终止其 URL 令牌登录身份）。 */
export function RevokeAttachmentDialog({
  open,
  onOpenChange,
  attachment,
  pending,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  attachment: AgentAttachment | null;
  pending: boolean;
  onConfirm: () => void;
}) {
  const agentName = attachment?.agentDisplayName || attachment?.agentUsername || "该 AI 员工";
  const mentorName = attachment?.mentorDisplayName || attachment?.mentorUsername || "受托方";
  return (
    <ConfirmDestructive
      open={open}
      onOpenChange={onOpenChange}
      title="撤销挂靠？"
      description={
        <>
          将撤销「{agentName}」挂靠给 {mentorName} 的关系，并立即吊销该 AI 员工的访问令牌、结束其 URL 令牌登录身份。
        </>
      }
      confirmLabel="撤销挂靠"
      pending={pending}
      cancelClassName={TOUCH}
      confirmClassName={TOUCH}
      onConfirm={onConfirm}
    />
  );
}

/** 吊销令牌确认。 */
export function RevokeAttachmentTokenDialog({
  open,
  onOpenChange,
  attachment,
  pending,
  onConfirm,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  attachment: AgentAttachment | null;
  pending: boolean;
  onConfirm: () => void;
}) {
  return (
    <ConfirmDestructive
      open={open}
      onOpenChange={onOpenChange}
      title="吊销访问令牌？"
      description={
        <>
          将吊销「{attachment?.agentDisplayName || attachment?.agentUsername || "该 AI 员工"}」的挂靠访问令牌，其快速登录链接立即失效。
        </>
      }
      confirmLabel="吊销令牌"
      pending={pending}
      cancelClassName={TOUCH}
      confirmClassName={TOUCH}
      onConfirm={onConfirm}
    />
  );
}

/** 令牌元数据摘要（前缀/到期/最近使用；不含明文）。 */
export function AttachmentTokenLine({ attachment }: { attachment: AgentAttachment }) {
  const token: AgentAttachmentToken | undefined = attachment.token ?? undefined;
  if (!token) {
    return <span className="text-sm text-muted-foreground">未生成</span>;
  }
  return (
    <span className="flex min-w-0 flex-col gap-0.5">
      <span className="truncate font-mono text-xs">{token.prefix}…</span>
      <span className="truncate text-xs text-muted-foreground">到期：{formatDateTime(token.expiresAt)}</span>
      <span className="truncate text-xs text-muted-foreground">
        最近使用：{formatDateTime(token.lastUsedAt)}
      </span>
    </span>
  );
}

/** 前缀只读展示 + 复制（非凭据）。 */
export function AttachmentPrefix({ value }: { value: string }) {
  return (
    <Field>
      <FieldLabel>前缀</FieldLabel>
      <InputGroup>
        <InputGroupInput readOnly value={value} aria-label="令牌前缀" className="font-mono" />
        <InputGroupAddon align="inline-end">
          <CopyButton value={value} label="复制前缀" size="xs" variant="ghost" showLabel />
        </InputGroupAddon>
      </InputGroup>
    </Field>
  );
}
