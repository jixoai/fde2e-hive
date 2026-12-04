// FDE2E Hive web —— Webmail 写信/回复/转发浮层（桌面右下浮动，移动全屏）
//
// 发送链路（design.md §3）：附件先经 BFF 上传拿 blobId → BFF `Email/set` 草稿 +
// `EmailSubmission/set` + 显式写 Sent。前端用幂等键防重复；失败保留收件人/正文/附件，
// 可重试；成功后展示可追溯卡片（主题/收件人/提交 id）而不是只弹 toast。
import { useEffect, useRef, useState } from "react";
import {
  CheckCircle2Icon,
  ChevronDownIcon,
  PaperclipIcon,
  SendIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Textarea } from "@/components/ui/textarea";
import { formatBytes } from "@/lib/format";
import {
  isWebmailApiError,
  useDeleteWebmailDraft,
  useSaveWebmailDraft,
  useSendWebmailEmail,
  useUploadWebmailAttachment,
  useWebmailContacts,
  useWebmailRecipients,
} from "@/lib/webmail-hooks";
import {
  newIdempotencyKey,
  type WebmailApiError,
  type WebmailAttachment,
  type WebmailDraftInput,
  type WebmailIdentity,
  type WebmailSendInput,
  type WebmailSendResult,
} from "@/lib/webmail-api";

import {
  buildComposeDraft,
  formatAddressList,
  invalidRecipients,
  isValidEmail,
  parseRecipientList,
  WEBMAIL_MAX_ATTACHMENT_BYTES,
  webmailErrorMessage,
  type ComposeDraft,
  type ComposeMode,
} from "./webmail-utils";

function signatureOf(identity: WebmailIdentity | null): string {
  return identity?.textSignature?.trim() ?? "";
}

function stripSignature(text: string, signature: string): string {
  if (!signature) return text;
  return text.endsWith(signature) ? text.slice(0, -signature.length).trimEnd() : text;
}

/** Put the signature above the quoted reply/forward block, below the new body. */
function insertSignature(text: string, signature: string): string {
  if (!signature) return text;
  const lines = text.split("\n");
  const quoteIndex = lines.findIndex(
    (line) => line.startsWith(">") || line.startsWith("---------- 转发邮件"),
  );
  if (quoteIndex < 0) return `${text.trimEnd()}\n\n${signature}`;
  const head = lines.slice(0, quoteIndex).join("\n").trimEnd();
  const tail = lines.slice(quoteIndex).join("\n");
  return `${head}\n\n${signature}\n\n${tail}`;
}

const MODE_TITLE: Record<ComposeMode, string> = {
  new: "新邮件",
  reply: "回复",
  replyAll: "全部回复",
  forward: "转发",
  draft: "草稿",
};

function smtpReplies(error: WebmailApiError): string[] {
  if (!error.deliveryStatus) return [];
  return Object.entries(error.deliveryStatus)
    .map(([recipient, status]) =>
      status.smtpReply ? `${recipient}：${status.smtpReply}` : null,
    )
    .filter((line): line is string => Boolean(line));
}

type SendFailure = Error & { code?: string; requestId?: string | null };

export function ComposeDialog({
  open,
  draft,
  selfAddress,
  identities,
  initialDraftId = null,
  initialIdentityId = null,
  onOpenChange,
  onSent,
  onViewSent,
}: {
  open: boolean;
  draft: ComposeDraft;
  selfAddress: string;
  identities: WebmailIdentity[];
  /** 编辑草稿时传入草稿箱 Email id；首次保存会替换它 */
  initialDraftId?: string | null;
  /** 草稿原始发件身份；多身份时不回落到主身份 */
  initialIdentityId?: string | null;
  onOpenChange: (open: boolean) => void;
  onSent?: (result: WebmailSendResult, input: WebmailSendInput) => void;
  onViewSent?: () => void;
}) {
  const defaultIdentity =
    identities.find((candidate) => candidate.id === initialIdentityId) ??
    identities.find((candidate) => candidate.email === selfAddress) ??
    identities[0] ??
    null;
  const [identityId, setIdentityId] = useState(defaultIdentity?.id ?? "");
  const [mode, setMode] = useState<ComposeMode>(draft.mode);
  const [to, setTo] = useState(draft.to);
  const [cc, setCc] = useState(draft.cc);
  const [bcc, setBcc] = useState(draft.bcc);
  const [subject, setSubject] = useState(draft.subject);
  const [text, setText] = useState(() =>
    draft.mode === "draft"
      ? draft.text
      : insertSignature(draft.text, signatureOf(defaultIdentity)),
  );
  const [showCopies, setShowCopies] = useState(Boolean(draft.cc || draft.bcc));
  const [attachments, setAttachments] = useState<WebmailAttachment[]>(draft.attachments);
  const [uploading, setUploading] = useState(false);
  const [attachmentError, setAttachmentError] = useState<string | null>(null);
  const [sendError, setSendError] = useState<SendFailure | null>(null);
  const [sent, setSent] = useState<WebmailSendResult | null>(null);
  const [idempotencyKey, setIdempotencyKey] = useState(() => newIdempotencyKey());
  const [, setDraftId] = useState<string | null>(initialDraftId);
  const [draftStatus, setDraftStatus] = useState<"idle" | "saving" | "saved" | "error">("idle");
  const [draftSavedAt, setDraftSavedAt] = useState<Date | null>(null);
  const [dirty, setDirty] = useState(false);
  const fileRef = useRef<HTMLInputElement>(null);
  const draftIdRef = useRef<string | null>(initialDraftId);
  const savedFingerprintRef = useRef("");
  const saveChainRef = useRef<Promise<boolean>>(Promise.resolve(true));
  const send = useSendWebmailEmail();
  const saveDraft = useSaveWebmailDraft();
  const deleteDraft = useDeleteWebmailDraft();
  const upload = useUploadWebmailAttachment();
  const recentRecipients = useWebmailRecipients(open, 20).data ?? [];
  const contacts = useWebmailContacts(open).data ?? [];
  const suggestions = (() => {
    const seen = new Set<string>();
    const out: Array<{ name: string | null; email: string }> = [];
    const add = (name: string | null | undefined, email: string) => {
      const key = email.trim().toLowerCase();
      if (!key || seen.has(key)) return;
      seen.add(key);
      out.push({ name: name?.trim() || null, email: email.trim() });
    };
    for (const contact of contacts) {
      for (const email of contact.emails) add(contact.name, email);
    }
    for (const recipient of recentRecipients) add(recipient.name, recipient.email);
    return out;
  })();

  const identity = identities.find((candidate) => candidate.id === identityId) ?? defaultIdentity;
  const totalAttachmentBytes = attachments.reduce((sum, attachment) => sum + attachment.size, 0);

  const validTo = parseRecipientList(to).filter(isValidEmail);
  const validCc = parseRecipientList(cc).filter(isValidEmail);
  const validBcc = parseRecipientList(bcc).filter(isValidEmail);
  const signature = signatureOf(identity);
  const bodyWithoutSignature = stripSignature(text, signature).trim();
  const meaningful =
    validTo.length + validCc.length + validBcc.length > 0 ||
    subject.trim() !== "" ||
    bodyWithoutSignature !== "" ||
    attachments.length > 0;
  const fingerprint = JSON.stringify({
    identityId: identity?.id ?? "",
    to: validTo,
    cc: validCc,
    bcc: validBcc,
    subject,
    text,
    attachments: attachments.map((attachment) => attachment.blobId),
  });

  // Refs let the queued save always read the newest composer state, even if
  // several keystrokes land while a previous request is still in flight.
  const draftInputRef = useRef<WebmailDraftInput>({
    to: validTo,
    subject,
    text,
  });
  draftInputRef.current = {
    draftId: draftIdRef.current ?? undefined,
    identityId: identity?.id,
    to: validTo,
    cc: validCc.length > 0 ? validCc : undefined,
    bcc: validBcc.length > 0 ? validBcc : undefined,
    subject,
    text,
    attachments:
      attachments.length > 0
        ? attachments.map(({ blobId, name, type, size }) => ({ blobId, name, type, size }))
        : undefined,
  };
  const meaningfulRef = useRef(meaningful);
  meaningfulRef.current = meaningful;
  const fingerprintRef = useRef(fingerprint);
  fingerprintRef.current = fingerprint;
  const saveRef = useRef(saveDraft.mutateAsync);
  saveRef.current = saveDraft.mutateAsync;

  const queueSave = (): Promise<boolean> => {
    saveChainRef.current = saveChainRef.current.then(async () => {
      const currentFingerprint = fingerprintRef.current;
      // Signature-only edits and fully-empty composers never become drafts.
      if (!meaningfulRef.current || currentFingerprint === savedFingerprintRef.current) {
        return true;
      }
      setDraftStatus("saving");
      try {
        const result = await saveRef.current(draftInputRef.current);
        draftIdRef.current = result.id;
        setDraftId(result.id);
        savedFingerprintRef.current = currentFingerprint;
        setDraftStatus("saved");
        setDraftSavedAt(new Date());
        setDirty(false);
        return true;
      } catch (error) {
        setDraftStatus("error");
        toast.error("草稿保存失败", {
          description: webmailErrorMessage(
            error,
            "网络异常，草稿未能保存；关闭前请重试。",
          ),
        });
        return false;
      }
    });
    return saveChainRef.current;
  };
  const queueSaveRef = useRef(queueSave);
  queueSaveRef.current = queueSave;

  useEffect(() => {
    if (!open || sent || send.isPending || uploading || !dirty || !meaningful) return;
    const timer = window.setTimeout(() => {
      void queueSaveRef.current();
    }, 1500);
    return () => window.clearTimeout(timer);
  }, [fingerprint, open, sent, send.isPending, uploading, dirty, meaningful]);

  const requestClose = async () => {
    if (send.isPending) return;
    if (sent) {
      onOpenChange(false);
      return;
    }
    if (!dirty) {
      onOpenChange(false);
      return;
    }
    if (!meaningful) {
      const currentID = draftIdRef.current;
      if (currentID) {
        try {
          await deleteDraft.mutateAsync(currentID);
          draftIdRef.current = null;
          setDraftId(null);
        } catch {
          // The draft stays in Drafts; the list still allows deleting it.
        }
      }
      onOpenChange(false);
      return;
    }
    const saved = await queueSaveRef.current();
    if (!saved) return; // Keep the composer open so nothing is silently lost.
    onOpenChange(false);
  };

  const saveAndClose = async () => {
    if (send.isPending) return;
    if (meaningful && dirty) {
      const saved = await queueSaveRef.current();
      if (!saved) return;
    }
    onOpenChange(false);
  };

  const resetForNew = () => {
    const next = buildComposeDraft({ mode: "new", selfAddress });
    setMode("new");
    setTo(next.to);
    setCc(next.cc);
    setBcc(next.bcc);
    setSubject(next.subject);
    setText(insertSignature(next.text, signatureOf(identity)));
    setAttachments(next.attachments);
    setShowCopies(false);
    setAttachmentError(null);
    setSendError(null);
    setSent(null);
    setIdempotencyKey(newIdempotencyKey());
    draftIdRef.current = null;
    setDraftId(null);
    savedFingerprintRef.current = "";
    setDraftStatus("idle");
    setDraftSavedAt(null);
    setDirty(false);
  };

  const switchIdentity = (nextID: string) => {
    const next = identities.find((candidate) => candidate.id === nextID) ?? null;
    setText((current) =>
      insertSignature(stripSignature(current, signatureOf(identity)), signatureOf(next)),
    );
    setIdentityId(nextID);
    setDirty(true);
  };

  const handleFiles = async (files: FileList | null) => {
    if (!files || files.length === 0) return;
    setAttachmentError(null);
    setUploading(true);
    let total = totalAttachmentBytes;
    const uploaded: WebmailAttachment[] = [];
    for (const file of Array.from(files)) {
      if (total + file.size > WEBMAIL_MAX_ATTACHMENT_BYTES) {
        setAttachmentError(
          `附件总计超过 50 MB 上限：${file.name}（${formatBytes(file.size)}）未上传。请移除大文件或改用共享链接。`,
        );
        continue;
      }
      try {
        const attachment = await upload.mutateAsync(file);
        uploaded.push(attachment);
        total += attachment.size;
      } catch (error) {
        setAttachmentError(
          webmailErrorMessage(error, "附件上传失败，请重试。"),
        );
      }
    }
    if (uploaded.length > 0) {
      setAttachments((previous) => [...previous, ...uploaded]);
      setDirty(true);
    }
    setUploading(false);
    if (fileRef.current) fileRef.current.value = "";
  };

  const handleSend = async () => {
    setSendError(null);
    setAttachmentError(null);
    const toList = parseRecipientList(to);
    const ccList = parseRecipientList(cc);
    const bccList = parseRecipientList(bcc);
    const invalid = [
      ...invalidRecipients(to),
      ...invalidRecipients(cc),
      ...invalidRecipients(bcc),
    ];
    if (toList.length === 0) {
      setSendError(new Error("请至少填写一个收件人。"));
      return;
    }
    if (invalid.length > 0) {
      setSendError(new Error(`收件人地址格式有误：${invalid.join("、")}`));
      return;
    }
    if (totalAttachmentBytes > WEBMAIL_MAX_ATTACHMENT_BYTES) {
      setSendError(new Error("附件总计超过 50 MB 上限，请移除大文件或改用共享链接。"));
      return;
    }

    const input: WebmailSendInput = {
      identityId: identity?.id,
      draftId: draftIdRef.current ?? undefined,
      to: toList,
      cc: ccList.length > 0 ? ccList : undefined,
      bcc: bccList.length > 0 ? bccList : undefined,
      subject,
      text,
      inReplyTo: draft.inReplyTo,
      references: draft.references.length > 0 ? draft.references : undefined,
      attachments:
        attachments.length > 0
          ? attachments.map(({ blobId, name, type, size }) => ({ blobId, name, type, size }))
          : undefined,
    };

    try {
      const result = await send.mutateAsync({ input, idempotencyKey });
      setSent(result);
      // BFF retires the composer draft after a successful submission.
      draftIdRef.current = null;
      setDraftId(null);
      savedFingerprintRef.current = fingerprintRef.current;
      setDirty(false);
      setIdempotencyKey(newIdempotencyKey());
      if (result.sent === false) {
        // SMTP 已接收但 Sent 副本写入失败：不能让用户误以为整封没发出去。
        toast.warning("邮件已发送，但未能保存到「已发送」", {
          description: result.sentError || "可稍后在「已发送」中重试保存。",
        });
      } else {
        const delivery = Object.entries(result.deliveryStatus ?? {});
        const failed = delivery.filter(([, status]) =>
          ["no", "failed", "rejected"].includes(String(status.delivered ?? "").toLowerCase()),
        );
        const pending = delivery.filter(([, status]) => {
          const state = String(status.delivered ?? "").toLowerCase();
          return state === "queued" || state === "pending" || state === "unknown";
        });
        if (failed.length > 0) {
          toast.error("部分收件人投递失败", {
            description: failed.map(([email]) => email).join("、"),
          });
        } else if (pending.length > 0) {
          // 提交成功 ≠ 已投递：外部收件人仍需等 MTA/中继返回最终结果。
          toast.warning("邮件已提交，等待投递", {
            description: "服务器已受理；最终投递结果以退信通知为准。",
          });
        } else {
          toast.success("邮件已发送", { description: "已保存到「已发送」。" });
        }
      }
      onSent?.(result, input);
    } catch (error) {
      setSendError(error as SendFailure);
    }
  };

  const draftLabel =
    draftStatus === "saving"
      ? "草稿保存中…"
      : draftStatus === "error"
        ? "草稿未保存"
        : draftStatus === "saved" && draftSavedAt
          ? `草稿已保存 ${draftSavedAt.toLocaleTimeString("zh-CN", {
              hour: "2-digit",
              minute: "2-digit",
            })}`
          : null;

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (next) onOpenChange(true);
        else void requestClose();
      }}
    >
      <DialogContent
        showCloseButton={false}
        className="flex h-[min(640px,calc(100dvh-3rem))] w-[min(560px,calc(100vw-2rem))] max-w-[560px] flex-col gap-0 p-0 sm:top-auto sm:right-6 sm:bottom-6 sm:left-auto sm:max-w-[560px] sm:translate-x-0 sm:translate-y-0 max-sm:inset-0 max-sm:h-dvh max-sm:w-full max-sm:max-w-none max-sm:translate-x-0 max-sm:translate-y-0 max-sm:rounded-none"
      >
        <DialogHeader className="flex-row items-center gap-2 border-b px-4 py-3">
          <DialogTitle className="text-sm font-semibold">{MODE_TITLE[mode]}</DialogTitle>
          <DialogDescription className="sr-only">
            撰写邮件并发送；发送失败时草稿与附件会保留。
          </DialogDescription>
          <Badge variant="outline">
            纯文本
          </Badge>
          {identity && identities.length > 1 ? (
            <span className="min-w-0 max-w-56">
              <Select
                value={identity.id}
                items={identities.map((candidate) => ({
                  value: candidate.id,
                  label: candidate.email,
                }))}
                onValueChange={(value) => value !== null && switchIdentity(value)}
              >
                <SelectTrigger
                  size="sm"
                  aria-label="发件身份"
                  className="border-none bg-transparent font-mono max-md:h-11 pointer-coarse:h-11"
                >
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
            </span>
          ) : identity ? (
            <span className="truncate font-mono text-xs text-muted-foreground">
              {identity.email}
            </span>
          ) : null}
          <Button
            variant="ghost"
            size="icon-sm"
            className="ml-auto max-md:size-11 pointer-coarse:size-11"
            aria-label="关闭写信"
            onClick={() => void requestClose()}
            disabled={send.isPending}
          >
            <XIcon />
          </Button>
        </DialogHeader>

        {sent ? (
          <div className="flex flex-1 flex-col items-center justify-center gap-4 overflow-y-auto p-6">
            <span className="flex size-12 items-center justify-center rounded-full bg-brand-500/15 text-brand-600 dark:text-brand-300">
              <CheckCircle2Icon className="size-6" />
            </span>
            <div className="text-center">
              <h3 className="text-base font-semibold">邮件已发送</h3>
              <p className="mt-1 text-sm text-muted-foreground">
                已保存到「已发送」。发送记录已写入审计，可追溯到邮箱与提交 ID。
              </p>
            </div>
            <dl className="w-full max-w-sm rounded-lg border p-3 text-sm">
              <div className="flex gap-2 py-1">
                <dt className="w-16 shrink-0 text-muted-foreground">主题</dt>
                <dd className="min-w-0 truncate">{subject.trim() || "（无主题）"}</dd>
              </div>
              <div className="flex gap-2 py-1">
                <dt className="w-16 shrink-0 text-muted-foreground">收件人</dt>
                <dd className="min-w-0 truncate">
                  {formatAddressList(to ? parseRecipientList(to).map((email) => ({ email })) : [])}
                </dd>
              </div>
              <div className="flex gap-2 py-1">
                <dt className="w-16 shrink-0 text-muted-foreground">提交 ID</dt>
                <dd className="min-w-0 truncate font-mono text-xs">
                  {sent.submissionId || sent.emailId || "—"}
                </dd>
              </div>
            </dl>
            <div className="flex flex-wrap items-center justify-center gap-2">
              {onViewSent ? (
                <Button
                  variant="outline"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={onViewSent}
                >
                  查看已发送
                </Button>
              ) : null}
              <Button
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={resetForNew}
              >
                再写一封
              </Button>
            </div>
          </div>
        ) : (
          <>
            <div className="flex min-h-0 flex-1 flex-col gap-3 overflow-y-auto p-4">
              <Field>
                <FieldLabel htmlFor="webmail-compose-to">
                  收件人
                  {cc || bcc ? <span className="text-xs text-muted-foreground">（含抄送/密送）</span> : null}
                </FieldLabel>
                <Input
                  id="webmail-compose-to"
                  value={to}
                  onChange={(event) => {
                    setTo(event.target.value);
                    setDirty(true);
                  }}
                  className="max-md:h-11 pointer-coarse:h-11"
                  placeholder="name@example.com，多个地址用逗号分隔"
                  autoComplete="off"
                  inputMode="email"
                  list="webmail-recipient-suggestions"
                />
                <datalist id="webmail-recipient-suggestions">
                  {suggestions.map((recipient) => (
                    <option key={recipient.email} value={recipient.email}>
                      {recipient.name || recipient.email}
                    </option>
                  ))}
                </datalist>
              </Field>

              <Button
                type="button"
                variant="ghost"
                size="xs"
                className="max-md:h-11 pointer-coarse:h-11 self-start text-muted-foreground"
                aria-expanded={showCopies}
                onClick={() => setShowCopies((value) => !value)}
              >
                <ChevronDownIcon
                  className={showCopies ? "rotate-180 transition-transform" : "transition-transform"}
                />
                添加抄送 / 密送
              </Button>

              {showCopies ? (
                <div className="grid gap-3 sm:grid-cols-2">
                  <Field>
                    <FieldLabel htmlFor="webmail-compose-cc">抄送</FieldLabel>
                    <Input
                      id="webmail-compose-cc"
                      value={cc}
                      onChange={(event) => {
                        setCc(event.target.value);
                        setDirty(true);
                      }}
                      className="max-md:h-11 pointer-coarse:h-11"
                      placeholder="cc@example.com"
                      autoComplete="off"
                      list="webmail-recipient-suggestions"
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="webmail-compose-bcc">密送</FieldLabel>
                    <Input
                      id="webmail-compose-bcc"
                      value={bcc}
                      onChange={(event) => {
                        setBcc(event.target.value);
                        setDirty(true);
                      }}
                      className="max-md:h-11 pointer-coarse:h-11"
                      placeholder="bcc@example.com"
                      autoComplete="off"
                      list="webmail-recipient-suggestions"
                    />
                  </Field>
                </div>
              ) : null}

              <Field>
                <FieldLabel htmlFor="webmail-compose-subject">主题</FieldLabel>
                <Input
                  id="webmail-compose-subject"
                  value={subject}
                  onChange={(event) => {
                    setSubject(event.target.value);
                    setDirty(true);
                  }}
                  className="max-md:h-11 pointer-coarse:h-11"
                  placeholder="主题"
                  autoComplete="off"
                />
              </Field>

              <Field className="min-h-0 flex-1">
                <FieldLabel htmlFor="webmail-compose-body" className="sr-only">
                  正文
                </FieldLabel>
                <Textarea
                  id="webmail-compose-body"
                  value={text}
                  onChange={(event) => {
                    setText(event.target.value);
                    setDirty(true);
                  }}
                  placeholder="写点什么…"
                  className="min-h-44 flex-1 resize-none"
                />
              </Field>

              {attachments.length > 0 ? (
                <section className="flex flex-col gap-1.5" aria-label="已添加附件">
                  {attachments.map((attachment) => (
                    <Item key={`${attachment.blobId}-${attachment.name}`} size="xs" variant="outline">
                      <ItemContent className="min-w-0">
                        <ItemTitle className="max-w-full truncate">{attachment.name}</ItemTitle>
                        <ItemDescription className="line-clamp-1">
                          {formatBytes(attachment.size)}
                        </ItemDescription>
                      </ItemContent>
                      <Button
                        type="button"
                        variant="ghost"
                        size="icon-xs"
                        className="max-md:size-11 pointer-coarse:size-11"
                        aria-label={`移除附件 ${attachment.name}`}
                        onClick={() => {
                          setAttachments((previous) =>
                            previous.filter(
                              (item) =>
                                !(item.blobId === attachment.blobId && item.name === attachment.name),
                            ),
                          );
                          setDirty(true);
                        }}
                      >
                        <XIcon />
                      </Button>
                    </Item>
                  ))}
                  <p className="text-xs text-muted-foreground">
                    合计 {formatBytes(totalAttachmentBytes)} / 上限 50 MB
                  </p>
                </section>
              ) : null}

              {attachmentError ? (
                <Alert variant="destructive">
                  <PaperclipIcon />
                  <AlertTitle>附件未添加</AlertTitle>
                  <AlertDescription>{attachmentError}</AlertDescription>
                </Alert>
              ) : null}

              {sendError ? (
                <Alert variant="destructive">
                  <SendIcon />
                  <AlertTitle>发送失败</AlertTitle>
                  <AlertDescription>
                    <p>{webmailErrorMessage(sendError, "邮件发送失败，请稍后重试。")}</p>
                    {sendError.code ? (
                      <p className="font-mono text-xs">错误码：{sendError.code}</p>
                    ) : null}
                    {sendError.requestId ? (
                      <p className="font-mono text-xs">请求 ID：{sendError.requestId}</p>
                    ) : null}
                    {isWebmailApiError(sendError) && smtpReplies(sendError).length > 0 ? (
                      <p className="text-xs">{smtpReplies(sendError).join("；")}</p>
                    ) : null}
                    <p className="mt-1 text-xs">
                      草稿与已选附件已保留，可直接重试；如果持续失败，请稍后再试或联系管理员。
                    </p>
                  </AlertDescription>
                </Alert>
              ) : null}
            </div>

            <footer className="flex items-center gap-1.5 border-t px-3 py-2.5">
              <input
                ref={fileRef}
                type="file"
                multiple
                className="sr-only"
                aria-label="选择附件"
                onChange={(event) => void handleFiles(event.target.files)}
              />
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className="max-md:size-11 pointer-coarse:size-11"
                aria-label="添加附件"
                disabled={uploading || send.isPending}
                onClick={() => fileRef.current?.click()}
              >
                {uploading ? <Spinner className="size-4" /> : <PaperclipIcon />}
              </Button>
              <span className="min-w-0 truncate text-xs text-muted-foreground">
                {uploading
                  ? "附件上传中…"
                  : attachments.length > 0
                    ? `${attachments.length} 个附件`
                    : "纯文本邮件"}
              </span>
              {draftLabel ? (
                <span className="hidden truncate text-xs text-muted-foreground sm:inline">
                  {draftLabel}
                </span>
              ) : null}
              <Button
                className="ml-auto max-md:h-11 pointer-coarse:h-11 max-md:px-4 pointer-coarse:px-4"
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => void saveAndClose()}
                disabled={saveDraft.isPending || send.isPending || uploading}
              >
                存草稿
              </Button>
              <Button
                size="sm"
                className="max-md:h-11 pointer-coarse:h-11 max-md:px-4 pointer-coarse:px-4"
                onClick={() => void handleSend()}
                disabled={send.isPending || uploading}
              >
                {send.isPending ? (
                  <>
                    <Spinner data-icon="inline-start" />
                    发送中…
                  </>
                ) : (
                  <>
                    <SendIcon data-icon="inline-start" />
                    发送
                  </>
                )}
              </Button>
            </footer>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
