// FDE2E Hive web —— Webmail 线程列表（方向 A：阅读优先、低噪声）
//
// 列表头部＝邮箱标题/未读/实时状态 + 搜索 + 范围（当前邮箱/全部）+ 过滤 Tabs。
// 行＝官方 Item 组合；未读/星标/附件用图标与语义色，选中行只借品牌 teal 的软底。
import {
  ArchiveIcon,
  InboxIcon,
  MailIcon,
  MailOpenIcon,
  MenuIcon,
  PaperclipIcon,
  RefreshCwIcon,
  SearchIcon,
  SearchXIcon,
  StarIcon,
  Trash2Icon,
  XIcon,
} from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Item } from "@/components/ui/item";
import { ScrollArea } from "@/components/ui/scroll-area";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { WebmailRealtimeStatus, WebmailEmailFilter } from "@/lib/webmail-hooks";
import type { WebmailEmailSummary } from "@/lib/webmail-api";
import { cn } from "@/lib/utils";

import {
  formatMailTime,
  previewOrPlaceholder,
  senderInitials,
  senderLabel,
  subjectOrPlaceholder,
  unreadBadgeCount,
  webmailErrorMessage,
} from "./webmail-utils";

export type SearchScope = "mailbox" | "all";

const REALTIME_LABEL: Record<WebmailRealtimeStatus, string> = {
  open: "实时同步",
  connecting: "连接中…",
  reconnecting: "重连中…",
  unsupported: "",
};

function RealtimeDot({ status }: { status: WebmailRealtimeStatus }) {
  if (status === "unsupported") return null;
  return (
    <span className="inline-flex items-center gap-1 text-xs text-muted-foreground">
      <span
        aria-hidden="true"
        className={cn(
          "size-1.5 rounded-full",
          status === "open"
            ? "bg-success"
            : status === "reconnecting"
              ? "bg-warning"
              : "bg-muted-foreground/60",
        )}
      />
      <span aria-live="polite">{REALTIME_LABEL[status]}</span>
    </span>
  );
}

export type WebmailBulkAction = "read" | "unread" | "star" | "unstar" | "archive" | "trash";

function MessageRow({
  email,
  selected,
  checked,
  onSelect,
  onToggleStar,
  onToggleChecked,
}: {
  email: WebmailEmailSummary;
  selected: boolean;
  checked: boolean;
  onSelect: () => void;
  onToggleStar: () => void;
  onToggleChecked: () => void;
}) {
  const unread = email.unread ?? false;
  const starred = email.starred ?? false;
  return (
    <Item
      role="listitem"
      size="sm"
      className={cn(
        "gap-0 rounded-none border-x-0 border-t-0 border-b-border/60 px-0 py-0",
        selected && "bg-brand-500/10",
      )}
      data-selected={selected ? "true" : undefined}
    >
      <div className="flex shrink-0 items-start py-2.5 pl-3">
        <Checkbox
          checked={checked}
          onCheckedChange={onToggleChecked}
          aria-label={`选择邮件：${subjectOrPlaceholder(email.subject)}`}
          className="border-muted-foreground/60 dark:border-muted-foreground/70"
        />
      </div>
      <button
        type="button"
        className="flex min-w-0 flex-1 items-start gap-2.5 px-3 py-2.5 text-left outline-none focus-visible:bg-muted/50"
        aria-current={selected ? "true" : undefined}
        aria-label={`${unread ? "未读邮件" : "邮件"}：${senderLabel(email)}，${subjectOrPlaceholder(
          email.subject,
        )}`}
        onClick={onSelect}
      >
        <span
          aria-hidden="true"
          className={cn(
            "mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-full text-xs font-medium",
            unread
              ? "bg-brand-500/15 text-brand-700 dark:text-brand-300"
              : "bg-muted text-muted-foreground",
          )}
        >
          {senderInitials(email)}
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex items-center gap-1.5">
            <span
              className={cn(
                "truncate text-sm",
                unread ? "font-semibold text-foreground" : "font-medium text-foreground/85",
              )}
            >
              {senderLabel(email)}
            </span>
            {unread ? (
              <span aria-label="未读" className="size-1.5 shrink-0 rounded-full bg-brand-500" />
            ) : null}
            <span className="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums">
              {formatMailTime(email.receivedAt)}
            </span>
          </span>
          <span
            className={cn(
              "truncate text-[13px]",
              unread ? "font-medium text-foreground" : "text-foreground/80",
            )}
          >
            {subjectOrPlaceholder(email.subject)}
          </span>
          <span className="line-clamp-2 text-xs leading-relaxed text-muted-foreground">
            {previewOrPlaceholder(email.preview)}
          </span>
          <span className="mt-0.5 flex items-center gap-1.5">
            {email.threadCount && email.threadCount > 1 ? (
              <Badge variant="outline">
                会话 {email.threadCount} 封
              </Badge>
            ) : null}
            {email.hasAttachment ? (
              <PaperclipIcon
                className="size-3 text-muted-foreground"
                aria-label="含附件"
                role="img"
              />
            ) : null}
            {starred ? (
              <StarIcon
                className="size-3 fill-current text-warning"
                aria-label="已星标"
                role="img"
              />
            ) : null}
          </span>
        </span>
      </button>
      <div className="flex shrink-0 items-start px-1.5 py-2">
        <Button
          type="button"
          variant="ghost"
          size="icon-sm"
          className="max-md:size-11 pointer-coarse:size-11"
          aria-label={starred ? "取消星标" : "星标"}
          aria-pressed={starred}
          onClick={onToggleStar}
        >
          <StarIcon className={cn("size-4", starred ? "fill-current text-warning" : "text-muted-foreground")} />
        </Button>
      </div>
    </Item>
  );
}

export function MessageList({
  mailboxName,
  emptyDescription,
  emails,
  total,
  unreadCount,
  selectedId,
  selectedIds,
  filter,
  search,
  scope,
  realtimeStatus,
  isPending,
  isError,
  error,
  isFetching,
  hasNextPage,
  isFetchingNextPage,
  indexing,
  bulkPending,
  onSelect,
  onToggleStar,
  onToggleSelected,
  onToggleSelectAll,
  onBulkAction,
  onFilterChange,
  onSearchChange,
  onScopeChange,
  onRefresh,
  onLoadMore,
  onClearFilters,
  onOpenNav,
}: {
  mailboxName: string;
  /** 空列表时按文件夹解释；缺省为收件箱口径 */
  emptyDescription?: string;
  emails: WebmailEmailSummary[];
  total: number;
  unreadCount?: number | null;
  selectedId: string | null;
  selectedIds: Set<string>;
  filter: WebmailEmailFilter;
  search: string;
  scope: SearchScope;
  realtimeStatus: WebmailRealtimeStatus;
  isPending: boolean;
  isError: boolean;
  error: Error | null;
  isFetching: boolean;
  hasNextPage: boolean;
  isFetchingNextPage: boolean;
  indexing: boolean;
  bulkPending?: boolean;
  onSelect: (email: WebmailEmailSummary) => void;
  onToggleStar: (email: WebmailEmailSummary) => void;
  onToggleSelected: (id: string) => void;
  onToggleSelectAll: (ids: string[]) => void;
  onBulkAction: (action: WebmailBulkAction) => void;
  onFilterChange: (filter: WebmailEmailFilter) => void;
  onSearchChange: (value: string) => void;
  onScopeChange: (scope: SearchScope) => void;
  onRefresh: () => void;
  onLoadMore: () => void;
  onClearFilters: () => void;
  onOpenNav?: () => void;
}) {
  const unread = unreadBadgeCount(unreadCount);
  const isFiltered = Boolean(search.trim()) || filter !== "all";
  const selectedCount = selectedIds.size;
  const allSelected = emails.length > 0 && emails.every((email) => selectedIds.has(email.id));

  const bulkButton = (action: WebmailBulkAction, label: string, icon: React.ReactNode) => (
    <Button
      type="button"
      variant="ghost"
      size="xs"
      className="max-md:h-11 pointer-coarse:h-11"
      disabled={bulkPending}
      onClick={() => onBulkAction(action)}
    >
      {icon}
      {label}
    </Button>
  );

  return (
    <section className="flex h-full min-h-0 w-full flex-col border-r" aria-label="邮件列表">
      <header className="flex flex-col gap-2.5 border-b px-3 py-3">
        {selectedCount > 0 ? (
          <div
            role="toolbar"
            aria-label="批量操作"
            className="flex flex-wrap items-center gap-1 rounded-md bg-brand-500/10 px-2 py-1.5"
          >
            <Checkbox
              checked={allSelected}
              onCheckedChange={() => onToggleSelectAll(allSelected ? [] : emails.map((email) => email.id))}
              aria-label="全选本页邮件"
            />
            <span className="text-xs font-medium">{selectedCount} 封已选</span>
            <div className="ml-auto flex flex-wrap items-center gap-0.5">
              {bulkButton("read", "已读", <MailOpenIcon className="size-3.5" />)}
              {bulkButton("unread", "未读", <MailIcon className="size-3.5" />)}
              {bulkButton("star", "星标", <StarIcon className="size-3.5" />)}
              {bulkButton("archive", "归档", <ArchiveIcon className="size-3.5" />)}
              {bulkButton("trash", "删除", <Trash2Icon className="size-3.5" />)}
              <Button
                type="button"
                variant="ghost"
                size="icon-xs"
                className="max-md:size-11 pointer-coarse:size-11"
                aria-label="取消选择"
                onClick={() => onToggleSelectAll([])}
              >
                <XIcon />
              </Button>
            </div>
          </div>
        ) : null}
        <div className="flex items-center gap-2">
          {onOpenNav ? (
            <Button
              variant="ghost"
              size="icon-sm"
              className="max-md:size-11 pointer-coarse:size-11 lg:hidden"
              aria-label="打开邮箱侧栏"
              onClick={onOpenNav}
            >
              <MenuIcon />
            </Button>
          ) : null}
          <h2 className="truncate text-base font-semibold">{mailboxName}</h2>
          {unread ? (
            <Badge className="bg-brand-500/15 font-medium text-brand-700 dark:text-brand-300">
              {unread} 未读
            </Badge>
          ) : null}
          <div className="ml-auto flex items-center gap-2">
            <RealtimeDot status={realtimeStatus} />
            <Button
              variant="ghost"
              size="icon-sm"
              className="max-md:size-11 pointer-coarse:size-11"
              aria-label="刷新邮件"
              onClick={onRefresh}
              disabled={isFetching}
            >
              <RefreshCwIcon className={cn("size-4", isFetching && "animate-spin")} />
            </Button>
          </div>
        </div>

        <InputGroup className="h-9 max-md:h-11 pointer-coarse:h-11">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            type="search"
            placeholder={scope === "all" ? "搜索全部邮件（跨文件夹）" : "搜索发件人、主题或正文"}
            aria-label="搜索邮件"
            value={search}
            onChange={(event) => onSearchChange(event.target.value)}
          />
          {search ? (
            <InputGroupAddon align="inline-end">
              <Button
                variant="ghost"
                size="icon-xs"
                aria-label="清除搜索"
                onClick={() => onSearchChange("")}
              >
                <XIcon />
              </Button>
            </InputGroupAddon>
          ) : null}
        </InputGroup>

        <div className="flex min-w-0 flex-wrap items-center gap-1.5">
          <div className="flex items-center gap-1" role="group" aria-label="搜索范围">
            <Button
              type="button"
              size="xs"
              className="max-md:h-11 pointer-coarse:h-11"
              variant={scope === "mailbox" ? "secondary" : "ghost"}
              aria-pressed={scope === "mailbox"}
              onClick={() => onScopeChange("mailbox")}
            >
              当前邮箱
            </Button>
            <Button
              type="button"
              size="xs"
              className="max-md:h-11 pointer-coarse:h-11"
              variant={scope === "all" ? "secondary" : "ghost"}
              aria-pressed={scope === "all"}
              onClick={() => onScopeChange("all")}
            >
              全部邮件
            </Button>
          </div>
          <span className="ml-auto text-xs text-muted-foreground">
            {isPending ? "正在同步" : `已显示 ${emails.length} / ${total}`}
          </span>
        </div>

        <Tabs
          value={filter}
          onValueChange={(value) => onFilterChange(value as WebmailEmailFilter)}
        >
          <TabsList
            variant="line"
            aria-label="邮件过滤"
            className="w-fit justify-start gap-3 max-md:h-12 max-md:w-full"
          >
            <TabsTrigger value="all" className="max-md:h-11 pointer-coarse:h-11">
              全部
            </TabsTrigger>
            <TabsTrigger value="unread" className="max-md:h-11 pointer-coarse:h-11">
              未读{unread ? ` ${unread}` : ""}
            </TabsTrigger>
            <TabsTrigger value="starred" className="max-md:h-11 pointer-coarse:h-11">
              星标
            </TabsTrigger>
          </TabsList>
        </Tabs>
        {indexing ? (
          <p className="text-xs text-muted-foreground" role="status">
            全文索引可能尚未包含刚收到的邮件（约 2 秒），稍后会出现在结果里。
          </p>
        ) : null}
      </header>

      <div className="min-h-0 flex-1 pb-20 md:pb-0">
        <ScrollArea className="h-full" data-glass="flat">
        {isPending ? (
          <div className="flex flex-col p-3" aria-busy="true" aria-label="正在加载邮件列表">
            {Array.from({ length: 6 }, (_, index) => (
              <div
                key={index}
                className="flex items-start gap-2.5 border-b border-border/60 py-2.5"
              >
                <Skeleton className="size-4 shrink-0 rounded-sm" />
                <Skeleton className="size-8 shrink-0 rounded-full" />
                <div className="flex min-w-0 flex-1 flex-col gap-1.5">
                  <div className="flex items-center gap-2">
                    <Skeleton className="h-3.5 w-24" />
                    <Skeleton className="ml-auto h-3 w-10" />
                  </div>
                  <Skeleton className="h-4 w-4/5" />
                  <Skeleton className="h-3 w-full" />
                  <Skeleton className="h-3 w-2/3" />
                </div>
                <Skeleton className="mt-1 size-7 shrink-0 rounded-md" />
              </div>
            ))}
          </div>
        ) : isError ? (
          <div className="p-3">
            <ErrorState
              title="邮件列表加载失败"
              message={webmailErrorMessage(error, "邮件服务暂时不可用，请稍后重试")}
              hint="你的邮件没有丢失；可以重试，或切换邮箱后再回来。"
              code={error instanceof Error && "code" in error ? String(error.code) : null}
              onRetry={onRefresh}
            />
          </div>
        ) : emails.length === 0 ? (
          <div className="p-3">
            <EmptyState
              icon={isFiltered ? <SearchXIcon /> : <InboxIcon />}
              title={isFiltered ? "没有匹配的邮件" : "这里还没有邮件"}
              description={
                isFiltered
                  ? "换个关键词，或把范围切到「全部邮件」；也可以清除过滤条件。"
                  : (emptyDescription ?? "新邮件会自动出现在这里；也可以先从写邮件开始。")
              }
              action={
                isFiltered ? (
                  <Button
                    variant="outline"
                    className="max-md:h-11 pointer-coarse:h-11"
                    onClick={onClearFilters}
                  >
                    清除过滤
                  </Button>
                ) : (
                  <Button
                    variant="outline"
                    className="max-md:h-11 pointer-coarse:h-11"
                    onClick={onRefresh}
                  >
                    <RefreshCwIcon data-icon="inline-start" />
                    重新检查
                  </Button>
                )
              }
            />
          </div>
        ) : (
          <div role="list" aria-label="邮件">
            {emails.map((email) => (
              <MessageRow
                key={email.id}
                email={email}
                selected={selectedId === email.id}
                checked={selectedIds.has(email.id)}
                onSelect={() => onSelect(email)}
                onToggleStar={() => onToggleStar(email)}
                onToggleChecked={() => onToggleSelected(email.id)}
              />
            ))}
            {hasNextPage ? (
              <div className="p-3">
                <Button
                  variant="outline"
                  className="w-full max-md:h-11 pointer-coarse:h-11"
                  onClick={onLoadMore}
                  disabled={isFetchingNextPage}
                >
                  {isFetchingNextPage ? (
                    <>
                      <Spinner data-icon="inline-start" />
                      正在加载…
                    </>
                  ) : (
                    "加载更多"
                  )}
                </Button>
              </div>
            ) : (
              <p className="px-3 py-4 text-center text-xs text-muted-foreground">
                已全部加载
              </p>
            )}
          </div>
        )}
        </ScrollArea>
      </div>
    </section>
  );
}
