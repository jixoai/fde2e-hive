// FDE2E Hive web —— Webmail 工作区（方向 A · Focus Inbox）
//
// 桌面三栏：邮箱侧栏 / 线程列表 / 阅读窗；<lg 收起邮箱侧栏（Sheet），<md 列表与阅读
// 单栏切换。写信桌面右下浮动、移动全屏。五态：骨架（页面级）、无邮箱、pending/停用、
// 列表/读信错误、成功（发送后卡片）；权限门在路由 `mail-page.tsx`。
import { useEffect, useMemo, useRef, useState } from "react";
import { MailIcon, PlusIcon, ShieldAlertIcon } from "lucide-react";
import { Link } from "react-router";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { Button } from "@/components/ui/button";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetTitle,
} from "@/components/ui/sheet";
import { useIsMobile } from "@/hooks/use-mobile";
import { ApiError } from "@/lib/api";
import { showNewMailNotification } from "@/lib/notifications";
import { useDebouncedValue } from "@/lib/hooks";
import {
  useMoveWebmailEmail,
  useWebmailEmails,
  useWebmailEmail,
  useWebmailEvents,
  useWebmailIdentities,
  useWebmailMailboxes,
  useSetWebmailKeywords,
  useWebmailSession,
  type WebmailEmailFilter,
} from "@/lib/webmail-hooks";
import type { WebmailEmail, WebmailMailbox } from "@/lib/webmail-api";

import { ComposeDialog } from "./compose-dialog";
import { MailboxNav } from "./mailbox-nav";
import { MessageList, type SearchScope, type WebmailBulkAction } from "./message-list";
import {
  MessageReader,
  MessageReaderEmpty,
  MessageReaderSkeleton,
} from "./message-reader";
import { KeyboardShortcutsDialog } from "./shortcuts-dialog";
import {
  buildComposeDraft,
  findMailboxByRole,
  mailboxDisplayName,
  webmailErrorMessage,
  type ComposeMode,
} from "./webmail-utils";
import {
  WebmailLoadError,
  WebmailNoMailbox,
  WebmailSkeleton,
  WebmailStatusScreen,
} from "./webmail-states";

type ComposeState = {
  key: string;
  mode: ComposeMode;
  email: WebmailEmail | null;
};

const NO_MAILBOX_CODES = new Set([
  "E_MAIL_NOT_FOUND",
  "E_WEBMAIL_MAILBOX_MISSING",
  "E_WEBMAIL_NOT_FOUND",
]);

function errorCode(error: Error | null | undefined): string | null {
  if (!error) return null;
  return "code" in error ? String((error as { code?: unknown }).code ?? "") : null;
}

function composeKey(mode: ComposeMode, email: WebmailEmail | null): string {
  return `${mode}:${email?.id ?? "new"}:${Date.now()}`;
}

type WebmailWorkspaceProps = {
  /** true＝管理员从邮箱管理打开 agent 邮箱（只读目标作用域由服务端校验）。 */
  impersonating?: boolean;
};

export function WebmailWorkspace({ impersonating = false }: WebmailWorkspaceProps = {}) {
  const isMobile = useIsMobile();
  const session = useWebmailSession();
  const active = session.data?.status === "active";
  const mailboxesQuery = useWebmailMailboxes(active);
  const identitiesQuery = useWebmailIdentities(active);
  const realtimeStatus = useWebmailEvents(active);

  const [mailboxId, setMailboxId] = useState<string | null>(null);
  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [search, setSearch] = useState("");
  const debouncedSearch = useDebouncedValue(search, 300);
  const [scope, setScope] = useState<SearchScope>("mailbox");
  const [filter, setFilter] = useState<WebmailEmailFilter>("all");
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [shortcutsOpen, setShortcutsOpen] = useState(false);
  const [compose, setCompose] = useState<ComposeState | null>(null);

  // Draft rows carry headers only; the composer needs the stored body and
  // attachments, so load the full Email before mounting the dialog.
  const composeDraftEmailId = compose?.mode === "draft" ? (compose.email?.id ?? null) : null;
  const composeEmailQuery = useWebmailEmail(composeDraftEmailId, {
    enabled: active && Boolean(composeDraftEmailId),
  });

  const mailboxes = mailboxesQuery.data?.mailboxes ?? [];
  const identities = identitiesQuery.data ?? [];
  const selectedMailbox = mailboxes.find((mailbox) => mailbox.id === mailboxId) ?? null;

  useEffect(() => {
    if (mailboxes.length === 0) return;
    if (mailboxId && mailboxes.some((mailbox) => mailbox.id === mailboxId)) return;
    const inbox = findMailboxByRole(mailboxes, "inbox") ?? mailboxes[0];
    setMailboxId(inbox.id);
  }, [mailboxId, mailboxes]);

  const listParams = useMemo(
    () => ({
      mailbox: scope === "all" ? null : mailboxId,
      search: debouncedSearch.trim(),
      filter,
      limit: 30,
    }),
    [scope, mailboxId, debouncedSearch, filter],
  );
  const emailsQuery = useWebmailEmails(listParams, {
    enabled: active && (scope === "all" || Boolean(mailboxId)),
  });
  const emails = emailsQuery.emails;

  const listIdentity = `${scope}|${mailboxId}|${debouncedSearch}|${filter}`;
  useEffect(() => {
    setSelectedId(null);
    setSelectedIds(new Set());
  }, [listIdentity]);

  useEffect(() => {
    // While a mailbox/search switch is still showing the previous page
    // (keepPreviousData), emails[0] belongs to the old scope. Auto-selecting it
    // would leave the reader on a message that is not in the visible list.
    if (isMobile || selectedId || emailsQuery.isPlaceholderData) return;
    const first = emails[0];
    if (first) setSelectedId(first.id);
  }, [emails, emailsQuery.isPlaceholderData, isMobile, selectedId]);

  useEffect(() => {
    // A selected snapshot can disappear when the draft is replaced (new JMAP
    // id), the message is moved, or another client deletes it. Clearing the id
    // prevents the reader from requesting a dead id and showing "不存在".
    if (!selectedId || emailsQuery.isPlaceholderData || emailsQuery.isFetching) return;
    if (!emails.some((email) => email.id === selectedId)) setSelectedId(null);
  }, [emails, emailsQuery.isFetching, emailsQuery.isPlaceholderData, selectedId]);

  const selectedIndex = selectedId
    ? emails.findIndex((email) => email.id === selectedId)
    : -1;
  const selectedSummary = selectedIndex >= 0 ? emails[selectedIndex] : null;
  const activeReader = selectedSummary ?? (!isMobile ? (emails[0] ?? null) : null);

  const mailboxName =
    scope === "all" ? "全部邮件" : selectedMailbox ? mailboxDisplayName(selectedMailbox) : "收件箱";
  const emptyDescription =
    scope === "all"
      ? "所有邮箱里还没有邮件。"
      : selectedMailbox?.role === "drafts"
        ? "还没有草稿；写信内容会自动保存到这里。"
        : selectedMailbox?.role === "sent"
          ? "还没有已发送邮件。"
          : selectedMailbox?.role === "trash"
            ? "垃圾箱是空的。"
            : selectedMailbox?.role === "archive"
              ? "还没有归档邮件。"
              : selectedMailbox?.role === "junk"
                ? "没有垃圾邮件。"
                : undefined;
  const unreadCount =
    scope === "all"
      ? mailboxes.reduce((sum, mailbox) => sum + (mailbox.unreadEmails ?? 0), 0)
      : (selectedMailbox?.unreadEmails ?? 0);

  const previousUnread = useRef<number | null>(null);
  useEffect(() => {
    const previous = previousUnread.current;
    previousUnread.current = unreadCount;
    if (previous === null || unreadCount <= previous) return;
    showNewMailNotification({ mailboxName, count: unreadCount - previous });
  }, [unreadCount, mailboxName]);

  const keywords = useSetWebmailKeywords();
  const moveEmail = useMoveWebmailEmail();

  const openCompose = (mode: ComposeMode, email: WebmailEmail | null = null) => {
    setCompose({ key: composeKey(mode, email), mode, email });
  };

  useEffect(() => {
    if (compose?.mode !== "draft" || !composeEmailQuery.isError) return;
    toast.error("草稿加载失败", {
      description: webmailErrorMessage(
        composeEmailQuery.error,
        "草稿暂时无法打开，请稍后重试。",
      ),
    });
    setCompose(null);
  }, [compose, composeEmailQuery.error, composeEmailQuery.isError]);

  const toggleSelected = (id: string) => {
    setSelectedIds((current) => {
      const next = new Set(current);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const runBulkAction = async (action: WebmailBulkAction) => {
    const ids = [...selectedIds];
    if (ids.length === 0) return;
    const targetRole = action === "archive" || action === "trash" ? action : null;
    const target = targetRole ? findMailboxByRole(mailboxes, targetRole) : null;
    if (targetRole && !target) {
      toast.error(targetRole === "archive" ? "当前邮箱没有归档文件夹" : "当前邮箱没有垃圾箱");
      return;
    }
    try {
      for (const id of ids) {
        if (targetRole && target) {
          await moveEmail.mutateAsync({ id, mailboxId: target.id });
          continue;
        }
        const input =
          action === "read"
            ? { add: ["$seen"] }
            : action === "unread"
              ? { remove: ["$seen"] }
              : action === "star"
                ? { add: ["$flagged"] }
                : { remove: ["$flagged"] };
        await keywords.mutateAsync({ id, input });
      }
      if (targetRole && selectedId && ids.includes(selectedId)) setSelectedId(null);
      setSelectedIds(new Set());
      const message: Record<WebmailBulkAction, string> = {
        read: `已将 ${ids.length} 封标为已读`,
        unread: `已将 ${ids.length} 封标为未读`,
        star: `已为 ${ids.length} 封加星标`,
        unstar: `已取消 ${ids.length} 封的星标`,
        archive: `已归档 ${ids.length} 封`,
        trash: `已将 ${ids.length} 封移入垃圾箱`,
      };
      toast.success(message[action]);
    } catch (error) {
      toast.error(
        webmailErrorMessage(error, "批量操作失败，请稍后重试。"),
      );
    }
  };

  const moveReaderToRole = (role: "archive" | "trash") => {
    const target = findMailboxByRole(mailboxes, role);
    if (!target || !activeReader) return;
    moveEmail.mutate(
      { id: activeReader.id, mailboxId: target.id },
      {
        onSuccess: () => {
          setSelectedId(null);
          toast.success(role === "archive" ? "已归档" : "已移入垃圾箱");
        },
        onError: (error) =>
          toast.error(webmailErrorMessage(error, "移动邮件失败，请稍后重试。")),
      },
    );
  };

  // Keyboard model (direction B absorbed into A): c compose, r reply, f forward,
  // j/k move the reader, e archive, # trash, / focus search. `?` belongs to the
  // console-wide shortcut help (components/blocks/shortcut-help.tsx).
  useEffect(() => {
    if (!active || compose || shortcutsOpen) return;
    const handler = (event: KeyboardEvent) => {
      if (event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey) return;
      // Any modal (this help, command palette, global shortcuts) owns keys
      // while it is open.
      if (document.querySelector('[role="dialog"]')) return;
      const target = event.target as HTMLElement | null;
      if (
        target &&
        (target.isContentEditable ||
          ["INPUT", "TEXTAREA", "SELECT"].includes(target.tagName))
      ) {
        return;
      }
      const key = event.key.toLowerCase();
      if (key === "c") {
        event.preventDefault();
        openCompose("new");
        return;
      }
      if (key === "r") {
        if (!activeReader) return;
        event.preventDefault();
        openCompose("reply", activeReader);
        return;
      }
      if (key === "f") {
        if (!activeReader) return;
        event.preventDefault();
        openCompose("forward", activeReader);
        return;
      }
      if (key === "j") {
        if (emails.length === 0) return;
        event.preventDefault();
        const next = selectedIndex < 0 ? 0 : Math.min(emails.length - 1, selectedIndex + 1);
        setSelectedId(emails[next]?.id ?? null);
        return;
      }
      if (key === "k") {
        if (emails.length === 0) return;
        event.preventDefault();
        const prev = selectedIndex < 0 ? 0 : Math.max(0, selectedIndex - 1);
        setSelectedId(emails[prev]?.id ?? null);
        return;
      }
      if (key === "e") {
        event.preventDefault();
        moveReaderToRole("archive");
        return;
      }
      if (key === "#") {
        event.preventDefault();
        moveReaderToRole("trash");
        return;
      }
      if (event.key === "/") {
        const input = document.querySelector<HTMLInputElement>('input[aria-label="搜索邮件"]');
        if (!input) return;
        event.preventDefault();
        input.focus();
      }
    };
    window.addEventListener("keydown", handler);
    return () => window.removeEventListener("keydown", handler);
  }, [active, compose, emails, selectedIndex, activeReader, mailboxes, shortcutsOpen]);

  if (session.isPending) return <WebmailSkeleton />;

  if (session.isError) {
    const error = session.error;
    const code = errorCode(error) ?? "";
    const status = error instanceof ApiError ? error.status : 0;
    if (code.includes("PENDING")) {
      return (
        <WebmailStatusScreen
          status="pending"
          onRetry={() => void session.refetch()}
        />
      );
    }
    if (code.includes("SUSPEND")) {
      return (
        <WebmailStatusScreen
          status="suspended"
          onRetry={() => void session.refetch()}
        />
      );
    }
    const notFound = status === 404 || NO_MAILBOX_CODES.has(code);
    if (notFound) {
      return <WebmailNoMailbox onRetry={() => void session.refetch()} />;
    }
    return (
      <WebmailLoadError
        message={webmailErrorMessage(error, "邮件服务暂时不可用，请稍后重试。")}
        code={code || null}
        onRetry={() => void session.refetch()}
      />
    );
  }

  const sessionData = session.data;
  if (!sessionData || sessionData.status !== "active") {
    const inactiveStatus: "pending" | "suspended" | "deleted" =
      sessionData?.status === "suspended" || sessionData?.status === "deleted"
        ? sessionData.status
        : "pending";
    return (
      <WebmailStatusScreen
        status={inactiveStatus}
        address={sessionData?.address}
        onRetry={() => void session.refetch()}
      />
    );
  }

  if (mailboxesQuery.isError) {
    return (
      <WebmailLoadError
        message={webmailErrorMessage(
          mailboxesQuery.error,
          "邮箱文件夹暂时无法加载，请稍后重试。",
        )}
        code={errorCode(mailboxesQuery.error)}
        onRetry={() => void mailboxesQuery.refetch()}
      />
    );
  }

  if (mailboxesQuery.isSuccess && mailboxes.length === 0) {
    return (
      <div className="flex h-full items-center justify-center p-6">
        <EmptyState
          icon={<MailIcon />}
          title="邮箱还没有可用的文件夹"
          description="邮件引擎刚刚初始化，或文件夹同步尚未完成。稍后重新检查；持续出现请联系管理员。"
          className="w-full max-w-xl"
          action={
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => void mailboxesQuery.refetch()}
            >
              重新检查
            </Button>
          }
        />
      </div>
    );
  }

  const composeDraftDetail =
    composeEmailQuery.data && composeEmailQuery.data.id === composeDraftEmailId
      ? composeEmailQuery.data
      : null;
  const composeSource = compose?.mode === "draft" ? composeDraftDetail : (compose?.email ?? null);
  const composeDraft =
    compose && (compose.mode !== "draft" || composeSource)
      ? buildComposeDraft({
          mode: compose.mode,
          email: composeSource,
          selfAddress: sessionData.address,
        })
      : null;
  const composeFromEmail =
    compose?.mode === "draft" ? (composeSource?.from?.[0]?.email?.toLowerCase() ?? null) : null;
  const composeIdentityId = composeFromEmail
    ? (identities.find((identity) => identity.email.toLowerCase() === composeFromEmail)?.id ?? null)
    : null;

  const selectMailbox = (mailbox: WebmailMailbox) => {
    setScope("mailbox");
    setMailboxId(mailbox.id);
    setFilter("all");
    setSelectedId(null);
  };

  const readerEmailId =
    selectedIndex >= 0 ? selectedId : (isMobile ? null : (emails[0]?.id ?? null));
  const readerSummary = activeReader;

  return (
    <div className="relative flex h-full min-h-0 overflow-hidden">
      {impersonating ? (
        <div className="pointer-events-none absolute inset-x-0 top-2 z-30 flex justify-center px-4">
          <div className="pointer-events-auto flex items-center gap-2 rounded-full border bg-background/95 px-3 py-1.5 text-xs shadow-sm backdrop-blur">
            <ShieldAlertIcon className="size-3.5 text-muted-foreground" aria-hidden="true" />
            <span>
              管理员代读
              <span className="ml-1 font-mono font-medium">{sessionData.address}</span>
            </span>
            <Button
              variant="ghost"
              size="sm"
              render={<Link to="/mail" />}
              nativeButton={false}
            >
              退出代读
            </Button>
          </div>
        </div>
      ) : null}
      <aside className="hidden w-56 shrink-0 border-r p-3 lg:block">
        <MailboxNav
          address={sessionData.address}
          displayName={sessionData.displayName}
          mailboxes={mailboxes}
          selectedMailboxId={mailboxId}
          filter={filter}
          quota={sessionData.quota}
          onSelectMailbox={selectMailbox}
          onSelectStarred={() => {
            setFilter("starred");
            setSelectedId(null);
          }}
          onCompose={() => openCompose("new")}
          onShowShortcuts={() => setShortcutsOpen(true)}
        />
      </aside>

      <Sheet open={mobileNavOpen} onOpenChange={setMobileNavOpen}>
        <SheetContent side="left" className="w-72 p-3">
          <SheetTitle className="sr-only">邮箱导航</SheetTitle>
          <SheetDescription className="sr-only">
            选择邮箱文件夹、星标视图或写邮件。
          </SheetDescription>
          <MailboxNav
            address={sessionData.address}
            displayName={sessionData.displayName}
            mailboxes={mailboxes}
            selectedMailboxId={mailboxId}
            filter={filter}
            quota={sessionData.quota}
            onSelectMailbox={selectMailbox}
            onSelectStarred={() => {
              setFilter("starred");
              setSelectedId(null);
            }}
            onCompose={() => openCompose("new")}
          onShowShortcuts={() => setShortcutsOpen(true)}
            onNavigate={() => setMobileNavOpen(false)}
          />
        </SheetContent>
      </Sheet>

      <div
        className={
          selectedId
            ? "hidden h-full w-full min-w-0 flex-col md:flex md:w-90 md:shrink-0"
            : "flex h-full w-full min-w-0 flex-col md:w-90 md:shrink-0"
        }
      >
        <MessageList
          mailboxName={mailboxName}
          emptyDescription={emptyDescription}
          emails={emails}
          total={emailsQuery.total}
          unreadCount={unreadCount}
          selectedId={selectedId}
          selectedIds={selectedIds}
          filter={filter}
          search={search}
          scope={scope}
          realtimeStatus={realtimeStatus}
          isPending={emailsQuery.isPending}
          isError={emailsQuery.isError}
          error={emailsQuery.error}
          isFetching={emailsQuery.isFetching}
          hasNextPage={emailsQuery.hasNextPage}
          isFetchingNextPage={emailsQuery.isFetchingNextPage}
          indexing={emailsQuery.indexing}
          bulkPending={keywords.isPending || moveEmail.isPending}
          onSelect={(email) => {
            if (email.draft) {
              openCompose("draft", email);
              return;
            }
            setSelectedId(email.id);
          }}
          onToggleSelected={toggleSelected}
          onToggleSelectAll={(ids) => setSelectedIds(new Set(ids))}
          onBulkAction={(action) => void runBulkAction(action)}
          onToggleStar={(email) =>
            keywords.mutate({
              id: email.id,
              input: email.starred ? { remove: ["$flagged"] } : { add: ["$flagged"] },
            })
          }
          onFilterChange={setFilter}
          onSearchChange={setSearch}
          onScopeChange={(next) => {
            setScope(next);
            setSelectedId(null);
          }}
          onRefresh={() => void emailsQuery.refetch()}
          onLoadMore={() => void emailsQuery.fetchNextPage()}
          onClearFilters={() => {
            setSearch("");
            setFilter("all");
          }}
          onOpenNav={() => setMobileNavOpen(true)}
        />
      </div>

      <div
        className={
          selectedId
            ? "flex h-full min-w-0 flex-1 flex-col"
            : "hidden h-full min-w-0 flex-1 flex-col md:flex"
        }
      >
        {readerEmailId ? (
          <MessageReader
            key={readerEmailId}
            emailId={readerEmailId}
            mailboxes={mailboxes}
            mailboxName={mailboxName}
            position={
              readerSummary && selectedIndex >= 0
                ? { index: selectedIndex + 1, total: emailsQuery.total }
                : undefined
            }
            onBack={isMobile ? () => setSelectedId(null) : undefined}
            onReply={(email) => openCompose("reply", email)}
            onForward={(email) => openCompose("forward", email)}
            onPrevious={
              selectedIndex > 0 ? () => setSelectedId(emails[selectedIndex - 1]?.id ?? null) : undefined
            }
            onNext={
              selectedIndex >= 0 && selectedIndex < emails.length - 1
                ? () => setSelectedId(emails[selectedIndex + 1]?.id ?? null)
                : undefined
            }
            hasPrevious={selectedIndex > 0}
            hasNext={selectedIndex >= 0 && (selectedIndex < emails.length - 1 || emailsQuery.hasNextPage)}
            onClose={() => setSelectedId(null)}
          />
        ) : emailsQuery.isPending ? (
          <MessageReaderSkeleton />
        ) : (
          <MessageReaderEmpty />
        )}
      </div>

      {!selectedId ? (
        <Button
          size="icon-lg"
          className="absolute right-4 bottom-6 z-10 size-12 rounded-full shadow-lg md:hidden"
          aria-label="写邮件"
          onClick={() => openCompose("new")}
        >
          <PlusIcon className="size-5" />
        </Button>
      ) : null}

      {composeDraft && compose ? (
        <ComposeDialog
          key={compose.key}
          open
          draft={composeDraft}
          selfAddress={sessionData.address}
          identities={identities}
          initialDraftId={compose.mode === "draft" ? (compose.email?.id ?? null) : null}
          initialIdentityId={composeIdentityId}
          onOpenChange={(open) => {
            if (!open) setCompose(null);
          }}
          onViewSent={() => {
            const sent = findMailboxByRole(mailboxes, "sent");
            if (sent) {
              setScope("mailbox");
              setMailboxId(sent.id);
              setFilter("all");
              setSelectedId(null);
            }
            setCompose(null);
          }}
        />
      ) : null}

      <KeyboardShortcutsDialog open={shortcutsOpen} onOpenChange={setShortcutsOpen} />
    </div>
  );
}
