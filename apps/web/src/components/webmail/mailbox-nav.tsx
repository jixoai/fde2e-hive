// FDE2E Hive web —— Webmail 邮箱侧栏（方向 A：安静、编辑感）
//
// 结构：写邮件主操作 → 系统邮箱（role）→ 星标视图 → 自定义标签 → 配额/设置。
// 全部用官方 Button/Badge/Progress 组合；品牌 teal 只出现在「选中/未读」与主操作。
import { useState } from "react";
import {
  ArchiveIcon,
  BellIcon,
  BellRingIcon,
  FileTextIcon,
  FolderIcon,
  InboxIcon,
  KeyboardIcon,
  PlusIcon,
  SendIcon,
  SettingsIcon,
  ShieldAlertIcon,
  StarIcon,
  Trash2Icon,
  type LucideIcon,
} from "lucide-react";
import { Link } from "react-router";

import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import { Progress } from "@/components/ui/progress";
import { Separator } from "@/components/ui/separator";
import { formatBytes } from "@/lib/format";
import {
  notificationPermission,
  notificationsSupported,
  requestNotificationPermission,
} from "@/lib/notifications";
import type { WebmailMailbox, WebmailQuota } from "@/lib/webmail-api";
import type { WebmailEmailFilter } from "@/lib/webmail-hooks";
import { cn } from "@/lib/utils";

import { mailboxDisplayName, sortMailboxes, unreadBadgeCount } from "./webmail-utils";

const ROLE_ICONS: Record<string, LucideIcon> = {
  inbox: InboxIcon,
  drafts: FileTextIcon,
  sent: SendIcon,
  archive: ArchiveIcon,
  junk: ShieldAlertIcon,
  trash: Trash2Icon,
};

function MailboxButton({
  icon: Icon,
  label,
  count,
  active,
  onClick,
}: {
  icon: LucideIcon;
  label: string;
  count?: number | null;
  active: boolean;
  onClick: () => void;
}) {
  const badge = unreadBadgeCount(count);
  return (
    <Button
      type="button"
      variant="ghost"
      className={cn(
        "h-9 max-md:h-11 pointer-coarse:h-11 w-full justify-start gap-2.5 px-2.5 font-normal",
        active && "bg-brand-500/10 text-brand-700 hover:bg-brand-500/15 dark:text-brand-400",
      )}
      aria-current={active ? "page" : undefined}
      onClick={onClick}
    >
      <Icon className={cn("size-4", active ? "text-brand-600 dark:text-brand-400" : "text-muted-foreground")} />
      <span className="truncate">{label}</span>
      {badge ? (
        <span
          className={cn(
            "ml-auto rounded-full px-1.5 text-xs font-medium tabular-nums",
            active
              ? "bg-brand-500/20 text-brand-700 dark:text-brand-300"
              : "bg-muted text-muted-foreground",
          )}
        >
          {badge}
        </span>
      ) : null}
    </Button>
  );
}

export function MailboxNav({
  address,
  displayName,
  mailboxes,
  selectedMailboxId,
  filter,
  quota,
  onSelectMailbox,
  onSelectStarred,
  onCompose,
  onNavigate,
  onShowShortcuts,
}: {
  address: string;
  displayName?: string | null;
  mailboxes: WebmailMailbox[];
  selectedMailboxId: string | null;
  filter: WebmailEmailFilter;
  quota?: WebmailQuota | null;
  onSelectMailbox: (mailbox: WebmailMailbox) => void;
  onSelectStarred: () => void;
  onCompose: () => void;
  /** 移动端点击后关闭 Sheet；桌面端无需动作 */
  onNavigate?: () => void;
  onShowShortcuts?: () => void;
}) {
  const sorted = sortMailboxes(mailboxes);
  const system = sorted.filter((mailbox) => Boolean(mailbox.role));
  const labels = sorted.filter((mailbox) => !mailbox.role);
  const percent =
    quota && quota.limitBytes > 0
      ? Math.min(100, Math.max(0, Math.round((quota.usedBytes / quota.limitBytes) * 100)))
      : 0;
  const initials = Array.from(displayName?.trim() || address || "?")[0]?.toUpperCase() ?? "?";

  return (
    <div className="flex h-full min-h-0 flex-col gap-3">
      <div className="flex items-center gap-2 px-1">
        <Avatar size="sm" className="bg-brand-500/15 text-brand-700 dark:text-brand-300">
          <AvatarFallback className="bg-transparent text-xs font-medium text-brand-700 dark:text-brand-300">
            {initials}
          </AvatarFallback>
        </Avatar>
        <div className="min-w-0">
          <p className="truncate text-sm font-medium">{displayName?.trim() || "我的邮箱"}</p>
          <p className="truncate font-mono text-xs text-muted-foreground">{address}</p>
        </div>
      </div>

      <Button className="w-full justify-start max-md:h-11 pointer-coarse:h-11" onClick={onCompose}>
        <PlusIcon data-icon="inline-start" />
        写邮件
      </Button>

      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
        <nav aria-label="邮箱文件夹" className="flex flex-col gap-0.5">
          <p className="px-2.5 pb-1 text-xs font-medium tracking-wide text-muted-foreground uppercase">
            邮箱
          </p>
          <MailboxButton
            icon={StarIcon}
            label="星标"
            active={filter === "starred"}
            onClick={() => {
              onSelectStarred();
              onNavigate?.();
            }}
          />
          {system.map((mailbox) => {
            const Icon = ROLE_ICONS[mailbox.role ?? ""] ?? FolderIcon;
            return (
              <MailboxButton
                key={mailbox.id}
                icon={Icon}
                label={mailboxDisplayName(mailbox)}
                count={mailbox.unreadEmails}
                active={filter !== "starred" && selectedMailboxId === mailbox.id}
                onClick={() => {
                  onSelectMailbox(mailbox);
                  onNavigate?.();
                }}
              />
            );
          })}
        </nav>

        {labels.length > 0 ? (
          <nav aria-label="自定义标签" className="flex flex-col gap-0.5">
            <p className="px-2.5 pb-1 text-xs font-medium tracking-wide text-muted-foreground uppercase">
              标签
            </p>
            {labels.map((mailbox) => (
              <MailboxButton
                key={mailbox.id}
                icon={FolderIcon}
                label={mailboxDisplayName(mailbox)}
                count={mailbox.unreadEmails}
                active={filter !== "starred" && selectedMailboxId === mailbox.id}
                onClick={() => {
                  onSelectMailbox(mailbox);
                  onNavigate?.();
                }}
              />
            ))}
          </nav>
        ) : null}
      </div>

      <Separator />
      <div className="flex flex-col gap-1.5 px-1">
        <div className="flex flex-wrap items-center justify-between gap-x-2 text-xs text-muted-foreground">
          <span>邮箱配额</span>
          <span className="font-mono">
            {quota
              ? `${formatBytes(quota.usedBytes)} / ${formatBytes(quota.limitBytes)} · ${percent}%`
              : "—"}
          </span>
        </div>
        <Progress
          value={percent}
          aria-label="邮箱配额使用率"
          aria-valuetext={`${percent}%`}
          className="[&_[data-slot=progress-indicator]]:min-w-1"
        />
        <NotificationToggle />
        {onShowShortcuts ? (
          <Button
            variant="ghost"
            size="sm"
            className="w-full justify-start text-muted-foreground max-md:h-11 pointer-coarse:h-11"
            onClick={onShowShortcuts}
          >
            <KeyboardIcon className="size-4" />
            快捷键
          </Button>
        ) : null}
        <Button
          variant="ghost"
          size="sm"
          className="mt-1 w-full justify-start text-muted-foreground max-md:h-11 pointer-coarse:h-11"
          render={<Link to="/mail/settings" />}
          nativeButton={false}
        >
          <SettingsIcon className="size-4" />
          邮箱设置
          <span className="ml-auto font-mono text-xs">{percent}%</span>
        </Button>
      </div>
    </div>
  );
}

function NotificationToggle() {
  const [permission, setPermission] = useState(notificationPermission);
  if (!notificationsSupported()) return null;
  if (permission === "granted") {
    return (
      <p className="flex items-center gap-2 px-2 text-xs text-muted-foreground">
        <BellRingIcon className="size-3.5 text-success" />
        桌面通知已开启
      </p>
    );
  }
  if (permission === "denied") {
    return (
      <p className="px-2 text-xs text-muted-foreground">
        桌面通知已被浏览器阻止
      </p>
    );
  }
  return (
    <Button
      variant="ghost"
      size="sm"
      className="w-full justify-start text-muted-foreground max-md:h-11 pointer-coarse:h-11"
      onClick={() =>
        void requestNotificationPermission().then((next) => setPermission(next))
      }
    >
      <BellIcon className="size-4" />
      开启桌面通知
    </Button>
  );
}
