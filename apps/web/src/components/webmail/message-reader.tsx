// FDE2E Hive web —— Webmail 阅读窗（方向 A：主题/发件人/正文/附件/引用折叠）
//
// 读信默认把未读标为已读（仅每封一次，失败不重试，保留手动切换）；工具栏提供
// 归档/删除/移动/星标/未读与上一封下一封。正文安全渲染见 `message-body.tsx`。
import { useEffect, useRef, useState } from "react";
import {
  ArchiveIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  DownloadIcon,
  FileTextIcon,
  ForwardIcon,
  MailIcon,
  MailOpenIcon,
  MoreHorizontalIcon,
  ReplyIcon,
  StarIcon,
  TagIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Item, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { formatBytes } from "@/lib/format";
import {
  useMoveWebmailEmail,
  useSetWebmailKeywords,
  useUpdateWebmailEmailLabels,
  useWebmailEmail,
} from "@/lib/webmail-hooks";
import {
  webmailAttachmentUrl,
  type WebmailAttachment,
  type WebmailEmail,
  type WebmailMailbox,
} from "@/lib/webmail-api";
import { cn } from "@/lib/utils";

import { MessageBody } from "./message-body";
import {
  attachmentExtension,
  findMailboxByRole,
  formatAddressList,
  formatMailDateTime,
  senderInitials,
  senderLabel,
  senderOf,
  subjectOrPlaceholder,
  webmailErrorMessage,
} from "./webmail-utils";

/** 窄屏/触控指针下图标按钮至少 44×44 CSS px；桌面保持原有密度。 */
const TOUCH_ICON = "max-md:size-11 pointer-coarse:size-11";

export function MessageReaderEmpty() {
  return (
    <div className="flex h-full items-center justify-center p-6">
      <EmptyState
        icon={<MailOpenIcon />}
        title="选择一封邮件开始阅读"
        description="列表中的未读、星标与附件标记会同步到这里；也可以直接回复或转发。"
        className="w-full max-w-xl"
      />
    </div>
  );
}

export function MessageReaderSkeleton() {
  return (
    <div className="flex h-full flex-col gap-4 p-5" aria-busy="true" aria-label="正在加载邮件">
      <div className="flex items-center gap-0.5 border-b pb-1.5">
        {Array.from({ length: 5 }, (_, index) => (
          <Skeleton key={index} className="size-7" />
        ))}
        <div className="ml-auto flex items-center gap-1">
          <Skeleton className="mr-1 h-3 w-9" />
          <Skeleton className="size-7" />
          <Skeleton className="size-7" />
        </div>
      </div>
      <Skeleton className="h-7 w-3/4" />
      <div className="flex items-center gap-3">
        <Skeleton className="size-10 rounded-full" />
        <div className="flex flex-1 flex-col gap-1.5">
          <Skeleton className="h-4 w-40" />
          <Skeleton className="h-3 w-56" />
        </div>
        <div className="flex flex-col items-end gap-1">
          <Skeleton className="h-3 w-16" />
          <Skeleton className="h-3 w-12" />
        </div>
      </div>
      <Separator />
      <div className="flex flex-col gap-2.5">
        {Array.from({ length: 8 }, (_, index) => (
          <Skeleton key={index} className={index === 7 ? "h-3 w-2/3" : "h-3.5 w-full"} />
        ))}
      </div>
      <div className="flex gap-2 border-t pt-4">
        <Skeleton className="h-8 w-16" />
        <Skeleton className="h-8 w-16" />
      </div>
    </div>
  );
}

function AttachmentRow({ attachment }: { attachment: WebmailAttachment }) {
  return (
    <Item variant="outline" size="sm" className="flex-nowrap">
      <span className="flex size-9 shrink-0 items-center justify-center rounded-md bg-muted">
        <FileTextIcon className="size-4 text-muted-foreground" />
      </span>
      <ItemContent className="min-w-0">
        <ItemTitle className="max-w-full truncate">{attachment.name}</ItemTitle>
        <ItemDescription className="line-clamp-1">
          {attachmentExtension(attachment.name)} · {formatBytes(attachment.size)}
        </ItemDescription>
      </ItemContent>
      <a
        className={buttonVariants({
          variant: "ghost",
          size: "icon-sm",
          className: TOUCH_ICON,
        })}
        aria-label={`下载附件 ${attachment.name}`}
        href={webmailAttachmentUrl(attachment.blobId, attachment.name)}
        download={attachment.name}
        rel="noreferrer"
      >
        <DownloadIcon />
      </a>
    </Item>
  );
}

function EmailHeader({
  email,
  mailboxName,
  unread,
  starred,
  onToggleStar,
}: {
  email: WebmailEmail;
  mailboxName: string;
  unread: boolean;
  starred: boolean;
  onToggleStar: () => void;
}) {
  return (
    <header className="flex flex-col gap-3">
      <div className="flex items-start gap-2">
        <h2 className="min-w-0 flex-1 text-xl font-semibold tracking-tight text-balance">
          {subjectOrPlaceholder(email.subject)}
        </h2>
        <Button
          variant="ghost"
          size="icon-sm"
          className={TOUCH_ICON}
          aria-label={starred ? "取消星标" : "星标"}
          aria-pressed={starred}
          onClick={onToggleStar}
        >
          <StarIcon
            className={cn("size-4", starred ? "fill-current text-warning" : "text-muted-foreground")}
          />
        </Button>
      </div>
      <div className="flex items-start gap-3">
        <Avatar size="lg" className={unread ? "bg-brand-500/15" : "bg-muted"}>
          <AvatarFallback
            className={cn(
              "bg-transparent text-sm font-medium",
              unread ? "text-brand-700 dark:text-brand-300" : "text-muted-foreground",
            )}
          >
            {senderInitials(email)}
          </AvatarFallback>
        </Avatar>
        <div className="min-w-0 flex-1">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="font-medium">{senderLabel(email)}</span>
            <span className="truncate font-mono text-xs text-muted-foreground">
              &lt;{senderOf(email)?.email ?? "—"}&gt;
            </span>
            {unread ? (
              <Badge className="bg-brand-500/15 text-brand-700 dark:text-brand-300">
                未读
              </Badge>
            ) : null}
          </div>
          <p className="mt-0.5 line-clamp-2 text-xs text-muted-foreground">
            发给 {formatAddressList(email.to)}
            {email.cc && email.cc.length > 0 ? ` · 抄送 ${formatAddressList(email.cc)}` : ""}
          </p>
        </div>
        <div className="shrink-0 text-right text-xs text-muted-foreground">
          <p>{formatMailDateTime(email.receivedAt)}</p>
          <p className="mt-0.5">{mailboxName}</p>
        </div>
      </div>
      <Separator />
    </header>
  );
}

export function MessageReader({
  emailId,
  mailboxes,
  mailboxName,
  position,
  onBack,
  onReply,
  onForward,
  onPrevious,
  onNext,
  hasPrevious,
  hasNext,
  onClose,
}: {
  emailId: string;
  mailboxes: WebmailMailbox[];
  mailboxName: string;
  position?: { index: number; total: number };
  onBack?: () => void;
  onReply?: (email: WebmailEmail) => void;
  onForward?: (email: WebmailEmail) => void;
  onPrevious?: () => void;
  onNext?: () => void;
  hasPrevious?: boolean;
  hasNext?: boolean;
  onClose?: () => void;
}) {
  const [allowRemoteImages, setAllowRemoteImages] = useState(false);
  const [labelsOpen, setLabelsOpen] = useState(false);
  const { data: email, isPending, isError, error, refetch, isFetching } = useWebmailEmail(
    emailId,
    { remoteImages: allowRemoteImages },
  );
  const keywords = useSetWebmailKeywords();
  const move = useMoveWebmailEmail();
  const labelUpdate = useUpdateWebmailEmailLabels();
  const markedReadFor = useRef<string | null>(null);

  const markRead = keywords.mutate;
  useEffect(() => {
    if (!email || !email.unread || markedReadFor.current === email.id) return;
    markedReadFor.current = email.id;
    markRead({ id: email.id, input: { add: ["$seen"] } });
  }, [email, markRead]);

  const archive = findMailboxByRole(mailboxes, "archive");
  const trash = findMailboxByRole(mailboxes, "trash");
  const currentMailboxIds = new Set(email?.mailboxIds ?? []);
  const moveTargets = mailboxes.filter((mailbox) => !currentMailboxIds.has(mailbox.id));
  const labels = mailboxes.filter((mailbox) => !mailbox.role);

  const toggleLabel = (label: WebmailMailbox, checked: boolean) => {
    if (!email) return;
    labelUpdate.mutate(
      { id: email.id, input: checked ? { add: [label.id] } : { remove: [label.id] } },
      { onError: (error) => toast.error(webmailErrorMessage(error, "标签更新失败，请稍后重试。")) },
    );
  };

  const toggleStar = () => {
    if (!email) return;
    const starred = email.starred ?? false;
    keywords.mutate({
      id: email.id,
      input: starred ? { remove: ["$flagged"] } : { add: ["$flagged"] },
    });
  };

  const toggleUnread = () => {
    if (!email) return;
    const unread = email.unread ?? false;
    keywords.mutate({
      id: email.id,
      input: unread ? { add: ["$seen"] } : { remove: ["$seen"] },
    });
  };

  const moveTo = (mailbox: WebmailMailbox) => {
    if (!email) return;
    move.mutate(
      { id: email.id, mailboxId: mailbox.id },
      {
        onSuccess: () => {
          toast.success(`已移动到「${mailbox.name}」`);
          onClose?.();
        },
        onError: (mutationError) => {
          toast.error("移动失败", {
            description: webmailErrorMessage(mutationError, "请稍后重试。"),
          });
        },
      },
    );
  };

  if (isPending) return <MessageReaderSkeleton />;
  if (isError || !email) {
    return (
      <div className="flex h-full items-center justify-center p-6">
        <ErrorState
          title="这封邮件加载失败"
          message={webmailErrorMessage(error, "邮件服务暂时没有响应，请稍后重试")}
          hint="邮件仍在邮箱里；可以重试，或返回列表选择其它邮件。"
          code={error && "code" in error ? String(error.code) : null}
          onRetry={() => void refetch()}
          className="w-full max-w-xl"
        />
      </div>
    );
  }

  const unread = email.unread ?? false;
  const starred = email.starred ?? false;
  const attachments = (email.attachments ?? []).filter(
    (attachment) => attachment.disposition !== "inline",
  );

  return (
    <div className="flex h-full min-h-0 flex-col" aria-label="邮件阅读窗">
      <div className="flex flex-wrap items-center gap-0.5 border-b px-2 py-1.5">
        {onBack ? (
          <Button
            variant="ghost"
            size="icon-sm"
            className={cn(TOUCH_ICON, "md:hidden")}
            aria-label="返回邮件列表"
            onClick={onBack}
          >
            <ChevronLeftIcon />
          </Button>
        ) : null}
        {archive ? (
          <Button
            variant="ghost"
            size="icon-sm"
            className={TOUCH_ICON}
            aria-label={`归档到 ${archive.name}`}
            onClick={() => moveTo(archive)}
            disabled={move.isPending}
          >
            <ArchiveIcon />
          </Button>
        ) : null}
        {trash ? (
          <Button
            variant="ghost"
            size="icon-sm"
            className={TOUCH_ICON}
            aria-label={`删除到 ${trash.name}`}
            onClick={() => moveTo(trash)}
            disabled={move.isPending}
          >
            <Trash2Icon />
          </Button>
        ) : null}
        <Separator orientation="vertical" className="mx-1.5 h-4" />
        <Button
          variant="ghost"
          size="icon-sm"
          className={TOUCH_ICON}
          aria-label={unread ? "标记为已读" : "标记为未读"}
          aria-pressed={unread}
          onClick={toggleUnread}
          disabled={keywords.isPending}
        >
          {unread ? <MailOpenIcon /> : <MailIcon />}
        </Button>
        <Button
          variant="ghost"
          size="icon-sm"
          className={TOUCH_ICON}
          aria-label={starred ? "取消星标" : "星标"}
          aria-pressed={starred}
          onClick={toggleStar}
          disabled={keywords.isPending}
        >
          <StarIcon className={starred ? "fill-current text-warning" : undefined} />
        </Button>
        <DropdownMenu>
          <DropdownMenuTrigger
            render={
              <Button
                variant="ghost"
                size="icon-sm"
                className={TOUCH_ICON}
                aria-label="移动到其它邮箱"
              />
            }
          >
            <MoreHorizontalIcon />
          </DropdownMenuTrigger>
          <DropdownMenuContent align="start" className="w-44">
            <DropdownMenuGroup>
              <DropdownMenuLabel>移动到</DropdownMenuLabel>
              <DropdownMenuSeparator />
              {moveTargets.length > 0 ? (
                moveTargets.map((mailbox) => (
                  <DropdownMenuItem
                    key={mailbox.id}
                    onClick={() => moveTo(mailbox)}
                    disabled={move.isPending}
                  >
                    {mailbox.name}
                  </DropdownMenuItem>
                ))
              ) : (
                <DropdownMenuItem disabled>没有其它邮箱</DropdownMenuItem>
              )}
            </DropdownMenuGroup>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => setLabelsOpen(true)}>
              <TagIcon />
              标签…
            </DropdownMenuItem>
            <DropdownMenuSeparator />
            <DropdownMenuItem onClick={() => void refetch()} disabled={isFetching}>
              {isFetching ? "刷新中…" : "刷新这封邮件"}
            </DropdownMenuItem>
          </DropdownMenuContent>
        </DropdownMenu>
        <div className="ml-auto flex items-center gap-1">
          {position ? (
            <span className="mr-1 font-mono text-xs text-muted-foreground">
              {position.index} / {position.total}
            </span>
          ) : null}
          <Button
            variant="ghost"
            size="icon-sm"
            className={TOUCH_ICON}
            aria-label="上一封"
            onClick={onPrevious}
            disabled={!hasPrevious}
          >
            <ChevronLeftIcon />
          </Button>
          <Button
            variant="ghost"
            size="icon-sm"
            className={TOUCH_ICON}
            aria-label="下一封"
            onClick={onNext}
            disabled={!hasNext}
          >
            <ChevronRightIcon />
          </Button>
        </div>
      </div>

      <ScrollArea className="min-h-0 flex-1" data-glass="flat">
        <article className="flex flex-col gap-5 p-4 md:p-6">
          <EmailHeader
            email={email}
            mailboxName={mailboxName}
            unread={unread}
            starred={starred}
            onToggleStar={toggleStar}
          />

          <MessageBody
            htmlBody={email.htmlBody}
            textBody={email.textBody}
            remoteImages={email.remoteImages}
            remoteImagesPending={isFetching}
            onLoadRemoteImages={() => setAllowRemoteImages(true)}
          />

          {attachments.length > 0 ? (
            <section className="flex flex-col gap-2" aria-label="附件">
              <h2 className="text-xs font-medium tracking-wide text-muted-foreground uppercase">
                附件 · {attachments.length}
              </h2>
              <div className="grid gap-2 sm:grid-cols-2">
                {attachments.map((attachment) => (
                  <AttachmentRow key={`${attachment.blobId}-${attachment.name}`} attachment={attachment} />
                ))}
              </div>
            </section>
          ) : null}

          <div className="flex flex-wrap items-center gap-2 border-t pt-4">
            <Button
              variant="outline"
              size="sm"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => onReply?.(email)}
            >
              <ReplyIcon data-icon="inline-start" />
              回复
            </Button>
            <Button
              variant="ghost"
              size="sm"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => onForward?.(email)}
            >
              <ForwardIcon data-icon="inline-start" />
              转发
            </Button>
            {keywords.isPending ? (
              <span className="ml-auto inline-flex items-center gap-1.5 text-xs text-muted-foreground">
                <Spinner className="size-3.5" />
                正在同步
              </span>
            ) : null}
          </div>
        </article>
      </ScrollArea>

      <Dialog open={labelsOpen} onOpenChange={setLabelsOpen}>
        <DialogContent layout="split" className="max-w-sm">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <TagIcon className="size-4 text-muted-foreground" />
              邮件标签
            </DialogTitle>
            <DialogDescription>
              添加标签不会把邮件移出收件箱；在「邮箱设置」里可以创建、重命名或删除标签。
            </DialogDescription>
          </DialogHeader>
          <DialogBody>
            {labels.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有自定义标签。</p>
            ) : (
              <div className="flex flex-col gap-1">
                {labels.map((label) => {
                  const checked = currentMailboxIds.has(label.id);
                  return (
                    <div
                      key={label.id}
                      className="flex items-center gap-2 rounded-md px-2 py-2 text-sm hover:bg-muted/60"
                    >
                      <Checkbox
                        checked={checked}
                        disabled={labelUpdate.isPending}
                        aria-label={`标签 ${label.name}`}
                        onCheckedChange={(value) => toggleLabel(label, value === true)}
                      />
                      <span className="min-w-0 flex-1 truncate">{label.name}</span>
                      <span className="text-xs text-muted-foreground">
                        {label.totalEmails ?? 0}
                      </span>
                    </div>
                  );
                })}
              </div>
            )}
          </DialogBody>
          <DialogFooter>
            <Button
              size="sm"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => setLabelsOpen(false)}
            >
              完成
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </div>
  );
}
