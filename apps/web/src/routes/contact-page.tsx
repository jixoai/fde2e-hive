// FDE2E Hive web —— 联系线索 `/contact`（change 2026-12-17-contact-hub）
//
// 工作区形态对齐 Webmail（components/webmail/*）：
// - ≥lg：左「线索箱」筛选栏 224px + 中紧凑列表 384px + 右阅读区；
// - 768：列表 + 阅读区两栏，左栏收进 Sheet；
// - <md：列表单栏，点选后阅读区全屏（带返回），左栏收进 Sheet。
// 权限只认能力：进入 contact:read；状态流转 contact:write；订阅写 contact:manage。
// 实时主通道是 `/api/admin/contact/events`（SSE），不支持时 queries 15s 轮询兜底。
import { useEffect, useMemo, useRef, useState, type FormEvent } from "react";
import { useSearchParams } from "react-router";
import {
  ArchiveIcon,
  Building2Icon,
  CheckCircle2Icon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ClockIcon,
  DownloadIcon,
  InboxIcon,
  LayersIcon,
  MailIcon,
  MenuIcon,
  MessageCircleIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  UserRoundIcon,
  XIcon,
} from "lucide-react";
import { toast } from "sonner";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { StatusBadge } from "@/components/blocks/status-badge";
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
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuLabel,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Input } from "@/components/ui/input";
import { Item } from "@/components/ui/item";
import { Label } from "@/components/ui/label";
import { ScrollArea } from "@/components/ui/scroll-area";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
import { Skeleton } from "@/components/ui/skeleton";
import { ApiError } from "@/lib/api";
import { CapabilityDenied, useCapabilities } from "@/lib/capability-gate";
import {
  contactApi,
  contactDisplayName,
  contactKindOf,
  contactPayloadOf,
  contactStatusMeta,
  CONTACT_EXPORT_FORMATS,
  CONTACT_STATUS_META,
  CONTACT_STATUS_VALUES,
  isContactStatus,
  type ContactExportFormat,
  type ContactKind,
  type ContactStatus,
  type ContactSubmission,
} from "@/lib/contact-api";
import {
  useAddContactSubscription,
  useContactEvents,
  useContactStats,
  useContactSubmissions,
  useContactSubscriptions,
  useDeleteContactSubscription,
  useUpdateContactStatus,
  type ContactStats,
} from "@/lib/contact-hooks";
import { humanizeErrorMessage } from "@/lib/errors";
import { formatDateTime, formatRelative } from "@/lib/format";
import { useDebouncedValue } from "@/lib/hooks";
import { DEFAULT_PAGE_SIZE, PAGE_SIZE_OPTIONS } from "@/lib/list-params";
import { cn } from "@/lib/utils";

const TOUCH_BUTTON = "max-md:min-h-11 pointer-coarse:min-h-11";
const TOUCH_ICON = "max-md:size-11 pointer-coarse:size-11";
const TOUCH_ITEM = "max-md:min-h-11 pointer-coarse:min-h-11";

/** 工作区高度：扣掉 AppShell 顶栏与内容安全区 `--content-inset`（<1024 16px / ≥1024 24px）；
   底部以 `-mb-(--content-inset)` 贴边（与壳层 `.app-content-safe` 的 padding 同源）。 */
const WORKSPACE_FRAME =
  "@container -mb-(--content-inset) flex h-[calc(100dvh-var(--header-height)-var(--content-inset))] min-h-0 overflow-hidden border-t";

const STATUS_ITEMS = [
  { value: "all", label: "全部" },
  ...CONTACT_STATUS_VALUES.map((status) => ({
    value: status,
    label: CONTACT_STATUS_META[status].label,
  })),
];

const STATUS_CHANGE_ITEMS = STATUS_ITEMS.filter((item) => item.value !== "all");

const STATUS_DOT: Record<string, string> = {
  success: "bg-success",
  warning: "bg-warning",
  danger: "bg-danger",
  info: "bg-info",
  neutral: "bg-muted-foreground/60",
};

const STATUS_ICONS = {
  all: InboxIcon,
  new: ClockIcon,
  reached: MessageCircleIcon,
  won: CheckCircle2Icon,
  archived: ArchiveIcon,
} as const;

type TypeFilter = ContactKind | "all";

function parsePage(raw: string | null): number {
  const value = Number(raw);
  return Number.isInteger(value) && value > 0 ? value : 1;
}

function parsePageSize(raw: string | null): number {
  const value = Number(raw);
  return (PAGE_SIZE_OPTIONS as readonly number[]).includes(value)
    ? value
    : DEFAULT_PAGE_SIZE;
}

function parseStatusFilter(raw: string | null): ContactStatus | "all" {
  return isContactStatus(raw) ? raw : "all";
}

function parseTypeFilter(raw: string | null): TypeFilter {
  return raw === "personal" || raw === "company" ? raw : "all";
}

/** payload 标量 → 可显示文本（jsonb 可能给 number/null）。 */
function textOf(value: unknown): string {
  if (typeof value === "string") return value.trim();
  if (typeof value === "number") return String(value);
  return "";
}

function recordsOf(value: unknown): Array<Record<string, unknown>> {
  if (!Array.isArray(value)) return [];
  return value.filter(
    (item): item is Record<string, unknown> => item !== null && typeof item === "object",
  );
}

function sourceLabel(source: ContactSubmission["source"]): string {
  return source === "email" ? "邮件来信" : "官网表单";
}

function filterLabel(
  statusFilter: ContactStatus | "all",
  typeFilter: TypeFilter,
): string {
  if (statusFilter !== "all") return CONTACT_STATUS_META[statusFilter].label;
  if (typeFilter === "personal") return "个人线索";
  if (typeFilter === "company") return "企业线索";
  return "全部线索";
}

/** 紧凑列表的一句话摘要：个人取留言首段，企业取诊断/痛点/人审。 */
function summaryOf(submission: ContactSubmission): string {
  const payload = contactPayloadOf(submission);
  const direct = textOf(payload.openA) || textOf(payload.freeChat);
  if (direct) return direct.replace(/\s+/g, " ").trim();
  if (contactKindOf(submission) === "personal") {
    return (
      [textOf(payload.profileRole), textOf(payload.profileIndustry)]
        .filter(Boolean)
        .join(" · ") || "个人留言"
    );
  }
  const pain = recordsOf(payload.painPoints)[0];
  if (pain) return textOf(pain.task) || "企业线索";
  return textOf(payload.humanReview) || textOf(payload.expectation) || "企业线索";
}

// —— 左栏：线索箱 ——

function SidebarButton({
  icon: Icon,
  label,
  count,
  loading,
  failed,
  active,
  onClick,
}: {
  icon: typeof InboxIcon;
  label: string;
  count: number | undefined;
  loading: boolean;
  failed: boolean;
  active: boolean;
  onClick: () => void;
}) {
  return (
    <Button
      type="button"
      variant="ghost"
      className={cn(
        "h-9 w-full justify-start gap-2.5 px-2.5 font-normal max-md:min-h-11 pointer-coarse:min-h-11",
        active && "bg-brand-500/10 text-brand-700 hover:bg-brand-500/15 dark:text-brand-400",
      )}
      aria-current={active ? "page" : undefined}
      onClick={onClick}
    >
      <Icon
        className={cn(
          "size-4",
          active
            ? "text-brand-600 dark:text-brand-400"
            : "text-muted-foreground",
        )}
      />
      <span className="truncate">{label}</span>
      {loading ? (
        <Skeleton className="ml-auto h-4 w-6" />
      ) : (
        <span
          className={cn(
            "ml-auto rounded-full px-1.5 text-xs font-medium tabular-nums",
            active
              ? "bg-brand-500/20 text-brand-700 dark:text-brand-300"
              : "bg-muted text-muted-foreground",
          )}
        >
          {failed ? "—" : (count ?? 0)}
        </span>
      )}
    </Button>
  );
}

function ContactSidebar({
  stats,
  statsPending,
  statsError,
  onRetryStats,
  statusFilter,
  typeFilter,
  onStatusChange,
  onTypeChange,
  canManage,
  onOpenSubscriptions,
  onNavigate,
}: {
  stats: ContactStats | undefined;
  statsPending: boolean;
  statsError: boolean;
  onRetryStats: () => void;
  statusFilter: ContactStatus | "all";
  typeFilter: TypeFilter;
  onStatusChange: (value: ContactStatus | "all") => void;
  onTypeChange: (value: TypeFilter) => void;
  canManage: boolean;
  onOpenSubscriptions: () => void;
  onNavigate?: () => void;
}) {
  const go = (action: () => void) => {
    action();
    onNavigate?.();
  };

  return (
    <div className="flex h-full min-h-0 flex-col gap-3">
      <div className="flex flex-col gap-0.5 px-1">
        <h2 className="text-lg font-semibold tracking-tight">线索箱</h2>
        <p className="text-xs text-muted-foreground">官网表单线索</p>
      </div>

      <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto">
        <nav aria-label="线索箱" className="flex flex-col gap-0.5">
          {(["all", ...CONTACT_STATUS_VALUES] as const).map((status) => {
            const meta = status === "all" ? null : CONTACT_STATUS_META[status];
            const count =
              status === "all" ? stats?.total : stats?.byStatus[status];
            return (
              <SidebarButton
                key={status}
                icon={STATUS_ICONS[status]}
                label={status === "all" ? "全部" : (meta?.label ?? "未知状态")}
                count={count}
                loading={statsPending}
                failed={statsError}
                active={statusFilter === status}
                onClick={() => go(() => onStatusChange(status))}
              />
            );
          })}
        </nav>

        <nav aria-label="线索类型" className="flex flex-col gap-0.5">
          <p className="px-2.5 pb-1 text-xs font-medium tracking-wide text-muted-foreground uppercase">
            类型
          </p>
          <SidebarButton
            icon={LayersIcon}
            label="全部类型"
            count={stats?.total}
            loading={statsPending}
            failed={statsError}
            active={typeFilter === "all"}
            onClick={() => go(() => onTypeChange("all"))}
          />
          <SidebarButton
            icon={UserRoundIcon}
            label="个人"
            count={stats?.personal}
            loading={statsPending}
            failed={statsError}
            active={typeFilter === "personal"}
            onClick={() => go(() => onTypeChange("personal"))}
          />
          <SidebarButton
            icon={Building2Icon}
            label="企业"
            count={stats?.company}
            loading={statsPending}
            failed={statsError}
            active={typeFilter === "company"}
            onClick={() => go(() => onTypeChange("company"))}
          />
        </nav>

        {statsError ? (
          <ErrorState
            title="统计加载失败"
            message="线索数量暂时无法统计；列表仍可继续使用。"
            onRetry={onRetryStats}
          />
        ) : null}
      </div>

      <Separator />
      <div className="flex flex-col gap-1 px-1">
        <Button
          variant="ghost"
          className="w-full justify-start text-muted-foreground max-md:min-h-11 pointer-coarse:min-h-11"
          aria-label="打开订阅邮箱"
          onClick={() => go(onOpenSubscriptions)}
        >
          <MailIcon className="size-4" />
          <span>订阅邮箱</span>
          <span className="ml-auto text-xs text-muted-foreground">
            {canManage ? "可管理" : "只读"}
          </span>
        </Button>
      </div>
    </div>
  );
}

// —— 中栏：紧凑列表 ——

function ContactListRow({
  submission,
  selected,
  checked,
  selectionMode,
  onSelect,
  onToggleChecked,
}: {
  submission: ContactSubmission;
  selected: boolean;
  checked: boolean;
  selectionMode: boolean;
  onSelect: () => void;
  onToggleChecked: () => void;
}) {
  const personal = contactKindOf(submission) === "personal";
  const title = contactDisplayName(submission);
  const status = contactStatusMeta(submission.status);
  const Icon = personal ? UserRoundIcon : Building2Icon;
  const summary = summaryOf(submission);
  const highlighted = selectionMode ? checked : selected;

  return (
    <Item
      role="listitem"
      size="sm"
      className={cn(
        "relative gap-0 rounded-none border-x-0 border-t-0 border-b-border/60 px-0 py-0",
        highlighted &&
          "bg-brand-500/12 before:absolute before:inset-y-0 before:left-0 before:w-0.5 before:bg-brand-500",
      )}
      data-contact-id={submission.id}
      data-selected={highlighted ? "true" : undefined}
    >
      {selectionMode ? (
        <div className="flex shrink-0 items-start py-2.5 pl-3">
          <Checkbox
            checked={checked}
            onCheckedChange={onToggleChecked}
            aria-label={`选择线索：${title}`}
            className="border-muted-foreground/60 dark:border-muted-foreground/70"
          />
        </div>
      ) : null}
      <button
        type="button"
        className={cn(
          "flex w-full min-w-0 items-start gap-2.5 px-3 py-2.5 text-left outline-none hover:bg-muted/35 focus-visible:bg-muted/50",
          TOUCH_ITEM,
        )}
        aria-current={selected && !selectionMode ? "true" : undefined}
        aria-label={`查看线索：${title}`}
        onClick={onSelect}
      >
        <span
          aria-hidden="true"
          className={cn(
            "mt-0.5 flex size-8 shrink-0 items-center justify-center rounded-full",
            selected
              ? "bg-brand-500/15 text-brand-700 dark:text-brand-300"
              : "bg-muted text-muted-foreground",
          )}
        >
          <Icon className="size-4" />
        </span>
        <span className="flex min-w-0 flex-1 flex-col gap-0.5">
          <span className="flex min-w-0 items-center gap-1.5">
            <span
              className={cn(
                "min-w-0 truncate text-sm",
                selected ? "font-semibold text-foreground" : "font-medium text-foreground/85",
              )}
            >
              {title}
            </span>
            <span
              className={cn("size-1.5 shrink-0 rounded-full", STATUS_DOT[status.tone])}
              title={status.label}
              aria-label={`状态：${status.label}`}
              role="img"
            />
            <span className="ml-auto shrink-0 text-xs text-muted-foreground tabular-nums">
              {formatRelative(submission.createdAt)}
            </span>
          </span>
          <span className="line-clamp-1 text-xs leading-relaxed text-muted-foreground">
            {summary}
          </span>
          <span className="flex items-center gap-1 text-xs text-muted-foreground">
            <span>{personal ? "个人" : "企业"}</span>
            {submission.industry && !personal ? (
              <>
                <span aria-hidden>·</span>
                <span className="truncate">{submission.industry}</span>
              </>
            ) : null}
          </span>
        </span>
      </button>
    </Item>
  );
}

function ContactListSkeleton() {
  return (
    <div className="flex flex-col p-3" role="status" aria-label="联系线索加载中">
      {Array.from({ length: 7 }, (_, index) => (
        <div key={index} className="flex items-start gap-2.5 border-b border-border/60 py-2.5">
          <Skeleton className="size-8 shrink-0 rounded-full" />
          <div className="flex min-w-0 flex-1 flex-col gap-1.5">
            <div className="flex items-center gap-2">
              <Skeleton className="h-3.5 w-24" />
              <Skeleton className="ml-auto h-3 w-10" />
            </div>
            <Skeleton className="h-3.5 w-4/5" />
            <Skeleton className="h-3 w-1/3" />
          </div>
        </div>
      ))}
    </div>
  );
}

function ContactListPagination({
  page,
  pageSize,
  total,
  onPageChange,
  onPageSizeChange,
}: {
  page: number;
  pageSize: number;
  total: number;
  onPageChange: (page: number) => void;
  onPageSizeChange: (pageSize: number) => void;
}) {
  if (total <= 0) return null;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const current = Math.min(page, pageCount);
  const from = (current - 1) * pageSize + 1;
  const to = Math.min(current * pageSize, total);

  return (
    <footer className="flex flex-wrap items-center justify-between gap-2 border-t px-3 py-2">
      <p className="text-xs text-muted-foreground tabular-nums">
        第 {from}–{to} / 共 {total}
      </p>
      <div className="flex items-center gap-1">
        <Select
          value={String(pageSize)}
          onValueChange={(value) => onPageSizeChange(Number(value))}
          items={PAGE_SIZE_OPTIONS.map((size) => ({
            label: `${size}/页`,
            value: String(size),
          }))}
        >
          <SelectTrigger
            size="sm"
            className={cn("w-20", TOUCH_BUTTON)}
            aria-label="每页条数"
          >
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {PAGE_SIZE_OPTIONS.map((size) => (
                <SelectItem
                  key={size}
                  value={String(size)}
                  className={TOUCH_ITEM}
                >
                  {size} 条/页
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Button
          variant="ghost"
          size="icon-sm"
          className={TOUCH_ICON}
          aria-label="上一页"
          disabled={current <= 1}
          onClick={() => onPageChange(current - 1)}
        >
          <ChevronLeftIcon />
        </Button>
        <span className="min-w-10 text-center text-xs text-muted-foreground tabular-nums">
          {current} / {pageCount}
        </span>
        <Button
          variant="ghost"
          size="icon-sm"
          className={TOUCH_ICON}
          aria-label="下一页"
          disabled={current >= pageCount}
          onClick={() => onPageChange(current + 1)}
        >
          <ChevronRightIcon />
        </Button>
      </div>
    </footer>
  );
}

/** 导出格式菜单：官方 DropdownMenu 承载 5 种格式（csv/xlsx/html/pdf/png），
 *  触发器沿用原来的导出按钮文案与无障碍名，执行中禁用并显示「导出中…」。 */
function ContactExportMenu({
  ariaLabel,
  label,
  disabled,
  onSelect,
}: {
  ariaLabel?: string;
  label: string;
  disabled: boolean;
  onSelect: (format: ContactExportFormat) => void;
}) {
  return (
    <DropdownMenu>
      <DropdownMenuTrigger
        render={
          <Button
            type="button"
            variant="ghost"
            size="xs"
            className={TOUCH_BUTTON}
            aria-label={ariaLabel}
            disabled={disabled}
          />
        }
      >
        <DownloadIcon data-icon="inline-start" className="size-3.5" />
        <span className="tabular-nums">{label}</span>
        <ChevronDownIcon data-icon="inline-end" className="size-3.5" />
      </DropdownMenuTrigger>
      <DropdownMenuContent align="end" className="w-64">
        <DropdownMenuGroup>
          <DropdownMenuLabel>选择导出格式</DropdownMenuLabel>
          {CONTACT_EXPORT_FORMATS.map((meta) => (
            <DropdownMenuItem
              key={meta.format}
              className={TOUCH_ITEM}
              onClick={() => onSelect(meta.format)}
            >
              <div className="flex flex-col gap-0.5">
                <span className="font-medium">
                  {meta.label} · {meta.ext}
                </span>
                <span className="text-xs text-muted-foreground">{meta.hint}</span>
              </div>
            </DropdownMenuItem>
          ))}
        </DropdownMenuGroup>
      </DropdownMenuContent>
    </DropdownMenu>
  );
}

function ContactListPane({
  items,
  total,
  page,
  pageSize,
  statusFilter,
  typeFilter,
  searchInput,
  filtersActive,
  isPending,
  isError,
  error,
  isFetching,
  selectedId,
  selectionMode,
  selectedIds,
  exporting,
  canWrite,
  batchPending,
  onSearchChange,
  onSelect,
  onToggleChecked,
  onToggleSelectionMode,
  onToggleSelectAll,
  onExport,
  onExportSelected,
  onArchiveSelected,
  onRefresh,
  onRetry,
  onClearFilters,
  onPageChange,
  onPageSizeChange,
  onOpenNav,
}: {
  items: ContactSubmission[];
  total: number;
  page: number;
  pageSize: number;
  statusFilter: ContactStatus | "all";
  typeFilter: TypeFilter;
  searchInput: string;
  filtersActive: boolean;
  isPending: boolean;
  isError: boolean;
  error: Error | null;
  isFetching: boolean;
  selectedId: string | null;
  selectionMode: boolean;
  selectedIds: Set<string>;
  exporting: boolean;
  canWrite: boolean;
  batchPending: boolean;
  onSearchChange: (value: string) => void;
  onSelect: (submission: ContactSubmission) => void;
  onToggleChecked: (id: string) => void;
  onToggleSelectionMode: () => void;
  onToggleSelectAll: () => void;
  onExport: (format: ContactExportFormat) => void;
  onExportSelected: (format: ContactExportFormat) => void;
  onArchiveSelected: () => void;
  onRefresh: () => void;
  onRetry: () => void;
  onClearFilters: () => void;
  onPageChange: (page: number) => void;
  onPageSizeChange: (pageSize: number) => void;
  onOpenNav: () => void;
}) {
  const selectedCount = selectedIds.size;
  const allSelected = items.length > 0 && items.every((item) => selectedIds.has(item.id));
  return (
    <section className="flex h-full min-h-0 w-full flex-col border-r" aria-label="联系线索列表">
      <header className="flex flex-col gap-2.5 border-b px-3 py-3">
        {selectionMode ? (
          <div
            role="toolbar"
            aria-label="批量操作"
            className="flex min-w-0 flex-wrap items-center gap-1.5 rounded-md bg-brand-500/10 px-2 py-1.5"
          >
            <Checkbox
              checked={allSelected}
              indeterminate={selectedCount > 0 && !allSelected}
              onCheckedChange={onToggleSelectAll}
              aria-label={allSelected ? "取消全选本页" : "全选本页线索"}
            />
            <span className="text-xs font-medium tabular-nums">{selectedCount} 条已选</span>
            <div className="ml-auto flex flex-wrap items-center gap-0.5">
              <ContactExportMenu
                label={exporting ? "导出中…" : "导出选中"}
                disabled={selectedCount === 0 || exporting}
                onSelect={onExportSelected}
              />
              {canWrite ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="xs"
                  className={TOUCH_BUTTON}
                  disabled={selectedCount === 0 || batchPending}
                  onClick={onArchiveSelected}
                >
                  <ArchiveIcon data-icon="inline-start" className="size-3.5" />
                  归档
                </Button>
              ) : null}
              <Button
                type="button"
                variant="ghost"
                size="icon-sm"
                className={TOUCH_ICON}
                aria-label="退出选择模式"
                onClick={onToggleSelectionMode}
              >
                <XIcon />
              </Button>
            </div>
          </div>
        ) : (
          <div className="flex min-w-0 items-center gap-1.5">
            <Button
              variant="ghost"
              size="icon-sm"
              className={cn(TOUCH_ICON, "@min-[900px]:hidden")}
              aria-label="打开线索箱筛选"
              onClick={onOpenNav}
            >
              <MenuIcon />
            </Button>
            <div className="min-w-0">
              <div className="flex items-center gap-2">
                <h2 className="truncate text-base font-semibold">
                  {filterLabel(statusFilter, typeFilter)}
                </h2>
                <Badge variant="secondary" className="tabular-nums">
                  {total}
                </Badge>
              </div>
            </div>
            <div className="ml-auto flex shrink-0 items-center gap-1">
              <ContactExportMenu
                ariaLabel={`导出当前筛选的 ${total} 条线索`}
                label={exporting ? "导出中…" : `导出 ${total} 条`}
                disabled={total === 0 || exporting}
                onSelect={onExport}
              />
              <Button
                type="button"
                variant="ghost"
                size="xs"
                className={cn(TOUCH_BUTTON, "max-md:min-w-11 pointer-coarse:min-w-11")}
                aria-pressed={false}
                disabled={items.length === 0}
                onClick={onToggleSelectionMode}
              >
                选择
              </Button>
              <Button
                variant="ghost"
                size="icon-sm"
                className={cn(TOUCH_ICON, "hidden sm:inline-flex")}
                aria-label="刷新联系线索"
                onClick={onRefresh}
                disabled={isFetching}
              >
                <RefreshCwIcon className={cn("size-4", isFetching && "animate-spin")} />
              </Button>
            </div>
          </div>
        )}

        <InputGroup className={cn("h-9", TOUCH_BUTTON)}>
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            type="search"
            placeholder="搜索姓名、公司或联系方式"
            aria-label="搜索联系线索"
            className={TOUCH_BUTTON}
            value={searchInput}
            onChange={(event) => onSearchChange(event.target.value)}
          />
          {searchInput ? (
            <InputGroupAddon align="inline-end" className="max-md:py-0 pointer-coarse:py-0">
              <Button
                variant="ghost"
                size="icon-xs"
                className={TOUCH_ICON}
                aria-label="清除搜索"
                onClick={() => onSearchChange("")}
              >
                <XIcon />
              </Button>
            </InputGroupAddon>
          ) : null}
        </InputGroup>

        <div
          className={cn(
            "flex min-h-5 items-center justify-between gap-2 text-xs text-muted-foreground",
            selectionMode && "max-sm:hidden",
          )}
        >
          <span>
            已显示 {items.length} / {total}
          </span>
          {filtersActive && items.length > 0 ? (
            <Button
              variant="ghost"
              size="xs"
              className={TOUCH_BUTTON}
              onClick={onClearFilters}
            >
              清除筛选
            </Button>
          ) : null}
        </div>
      </header>

      <div className="min-h-0 flex-1">
        <ScrollArea className="h-full" data-glass="flat">
          {isPending && items.length === 0 ? (
            <ContactListSkeleton />
          ) : isError ? (
            <div className="p-3">
              <ErrorState
                title="联系线索加载失败"
                message={humanizeErrorMessage(
                  error,
                  "联系线索暂时无法加载，请稍后重试。",
                )}
                code={error instanceof ApiError ? error.code : null}
                onRetry={onRetry}
              />
            </div>
          ) : items.length === 0 ? (
            <div className="p-3">
              <EmptyState
                icon={filtersActive ? <InboxIcon /> : <MailIcon />}
                title={filtersActive ? "没有匹配的联系线索" : "还没有联系线索"}
                description={
                  filtersActive
                    ? "当前筛选没有命中；清除筛选可看到全部线索。"
                    : "官网表单线索入库后会出现在这里。"
                }
                action={
                  filtersActive ? (
                    <Button variant="outline" className={TOUCH_BUTTON} onClick={onClearFilters}>
                      清除筛选
                    </Button>
                  ) : (
                    <Button variant="outline" className={TOUCH_BUTTON} onClick={onRefresh}>
                      <RefreshCwIcon data-icon="inline-start" />
                      刷新
                    </Button>
                  )
                }
              />
            </div>
          ) : (
            <div role="list" aria-label="联系线索">
              {items.map((submission) => (
                <ContactListRow
                  key={submission.id}
                  submission={submission}
                  selected={selectedId === submission.id}
                  checked={selectedIds.has(submission.id)}
                  selectionMode={selectionMode}
                  onSelect={() =>
                    selectionMode ? onToggleChecked(submission.id) : onSelect(submission)
                  }
                  onToggleChecked={() => onToggleChecked(submission.id)}
                />
              ))}
            </div>
          )}
        </ScrollArea>
      </div>

      <ContactListPagination
        page={page}
        pageSize={pageSize}
        total={total}
        onPageChange={onPageChange}
        onPageSizeChange={onPageSizeChange}
      />
    </section>
  );
}

// —— 右栏：阅读区 ——

function SectionLabel({ children }: { children: React.ReactNode }) {
  return (
    <h3 className="text-xs font-medium tracking-wide text-muted-foreground uppercase">
      {children}
    </h3>
  );
}

function TextBlock({ label, value }: { label: string; value: string }) {
  return (
    <section className="flex flex-col gap-1.5">
      <SectionLabel>{label}</SectionLabel>
      <p className="rounded-lg bg-muted/50 p-3 text-sm leading-relaxed whitespace-pre-wrap break-words">
        {value}
      </p>
    </section>
  );
}

function ContactReaderSkeleton() {
  return (
    <div className="flex h-full flex-col gap-4 p-5" aria-busy="true" aria-label="正在加载线索详情">
      <div className="flex items-center gap-2 border-b pb-3">
        <Skeleton className="size-8 rounded-full" />
        <div className="flex flex-1 flex-col gap-1.5">
          <Skeleton className="h-4 w-40" />
          <Skeleton className="h-3 w-56" />
        </div>
        <Skeleton className="h-7 w-24" />
      </div>
      <Skeleton className="h-4 w-24" />
      <Skeleton className="h-24 w-full" />
      <Skeleton className="h-4 w-20" />
      <Skeleton className="h-16 w-full" />
    </div>
  );
}

function ContactReaderEmpty() {
  return (
    <div className="flex h-full flex-col items-center justify-center gap-2 p-6 text-center">
      <InboxIcon className="size-5 text-muted-foreground/60" aria-hidden />
      <p className="text-sm font-medium">选择一条线索</p>
      <p className="max-w-xs text-xs leading-relaxed text-muted-foreground">
        从中间列表选择一条线索，这里会显示完整留言、画像与企业诊断。
      </p>
    </div>
  );
}

function ContactReader({
  submission,
  isPending,
  isError,
  error,
  canWrite,
  statusPending,
  onRetry,
  onBack,
  onStatusChange,
}: {
  submission: ContactSubmission | null;
  isPending: boolean;
  isError: boolean;
  error: Error | null;
  canWrite: boolean;
  statusPending: boolean;
  onRetry: () => void;
  onBack: () => void;
  onStatusChange: (submission: ContactSubmission, next: string) => void;
}) {
  if (!submission) {
    if (isPending) return <ContactReaderSkeleton />;
    if (isError) {
      return (
        <div className="flex h-full items-center justify-center p-6">
          <ErrorState
            title="线索详情加载失败"
            message={humanizeErrorMessage(error, "线索详情暂时无法加载，请稍后重试。")}
            code={error instanceof ApiError ? error.code : null}
            onRetry={onRetry}
            className="w-full max-w-md"
          />
        </div>
      );
    }
    return <ContactReaderEmpty />;
  }

  const personal = contactKindOf(submission) === "personal";
  const payload = contactPayloadOf(submission);
  const title = contactDisplayName(submission);
  const status = contactStatusMeta(submission.status);
  const message = textOf(payload.openA) || textOf(payload.freeChat);
  const depts = recordsOf(payload.depts);
  const fallbackDepartments = recordsOf(payload.departments);
  const departments = depts.length > 0 ? depts : fallbackDepartments;
  const painPoints = recordsOf(payload.painPoints);
  const humanReview = textOf(payload.humanReview);
  const expectation = textOf(payload.expectation);
  const profile = [
    { label: "公司", value: textOf(payload.profileCompany) },
    { label: "职务", value: textOf(payload.profileRole) },
    { label: "行业", value: textOf(payload.profileIndustry) },
  ].filter((entry) => entry.value !== "");

  return (
    <div
      className="flex h-full min-h-0 flex-col"
      role="region"
      aria-label="线索详情"
    >
      <header className="flex flex-col gap-2 border-b p-3 xl:flex-row xl:items-start xl:justify-between">
        <div className="flex min-w-0 items-start gap-1.5">
          <Button
            variant="ghost"
            size="icon-sm"
            className={cn(TOUCH_ICON, "@min-[640px]:hidden")}
            aria-label="返回线索列表"
            onClick={onBack}
          >
            <ChevronLeftIcon />
          </Button>
          <div className="flex min-w-0 flex-col gap-1">
            <div className="flex min-w-0 flex-wrap items-center gap-2">
              <h2 className="min-w-0 text-lg font-semibold tracking-tight break-words">
                {title}
              </h2>
              <Badge variant={personal ? "secondary" : "outline"}>
                {personal ? <UserRoundIcon aria-hidden /> : <Building2Icon aria-hidden />}
                {personal ? "个人" : "企业"}
              </Badge>
              {submission.source === "email" ? (
                <Badge variant="outline">邮件来信</Badge>
              ) : null}
            </div>
            <p className="flex flex-wrap items-center gap-x-2 gap-y-1 text-xs text-muted-foreground">
              <span className="max-w-full truncate" title={submission.contact}>
                {submission.contact || "未留联系方式"}
              </span>
              <span aria-hidden>·</span>
              <span>{sourceLabel(submission.source)}</span>
              <span aria-hidden>·</span>
              <span title={formatDateTime(submission.createdAt)}>
                {formatRelative(submission.createdAt)}
              </span>
            </p>
          </div>
        </div>
        <div className="flex shrink-0 items-center xl:pl-3">
          {canWrite ? (
            <Select
              value={submission.status}
              onValueChange={(value) => {
                if (value) onStatusChange(submission, value);
              }}
              items={STATUS_CHANGE_ITEMS}
              disabled={statusPending}
            >
              <SelectTrigger
                size="sm"
                className={cn("w-28", TOUCH_BUTTON)}
                aria-label={`更新「${title}」的跟进状态`}
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {STATUS_CHANGE_ITEMS.map((item) => (
                    <SelectItem
                      key={item.value}
                      value={item.value}
                      className={TOUCH_ITEM}
                    >
                      {item.label}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          ) : (
            <StatusBadge
              tone={status.tone}
              label={status.label}
              description={status.description}
            />
          )}
        </div>
      </header>

      <ScrollArea className="min-h-0 flex-1" data-glass="flat">
        <article className="flex flex-col gap-5 p-3 xl:p-6">
          {message ? (
            <>
              <TextBlock label={personal ? "留言" : "诊断摘要"} value={message} />
              <Separator />
            </>
          ) : null}

          <section className="flex flex-col gap-2">
            <SectionLabel>基本信息</SectionLabel>
            <dl className="grid grid-cols-1 gap-x-4 gap-y-2 text-sm xl:grid-cols-3">
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">行业</dt>
                <dd className="break-words">{submission.industry || "—"}</dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">规模</dt>
                <dd className="break-words">{textOf(payload.scale) || "—"}</dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">联系人</dt>
                <dd className="break-words">
                  {submission.contactName && submission.contactName !== title
                    ? submission.contactName
                    : "—"}
                </dd>
              </div>
              <div className="col-span-1 flex flex-col gap-0.5 xl:col-span-3">
                <dt className="text-xs text-muted-foreground">联系方式</dt>
                <dd className="break-all">{submission.contact || "—"}</dd>
              </div>
            </dl>
            {Array.isArray(payload.topics) && payload.topics.length > 0 ? (
              <div className="flex flex-wrap gap-1.5">
                {payload.topics
                  .map((topic) => textOf(topic))
                  .filter(Boolean)
                  .slice(0, 8)
                  .map((topic) => (
                    <Badge key={topic} variant="outline" className="font-normal">
                      {topic}
                    </Badge>
                  ))}
              </div>
            ) : null}
          </section>

          <Separator />

          {personal ? (
            <section className="flex flex-col gap-1.5">
              <SectionLabel>画像</SectionLabel>
              {profile.length > 0 ? (
                <div className="flex flex-wrap gap-1.5">
                  {profile.map((entry) => (
                    <Badge key={entry.label} variant="outline" className="font-normal">
                      {entry.label} · {entry.value}
                    </Badge>
                  ))}
                </div>
              ) : (
                <p className="text-sm text-muted-foreground">未填写公司/职务/行业画像。</p>
              )}
            </section>
          ) : (
            <>
              <section className="flex flex-col gap-1.5">
                <SectionLabel>部门结构</SectionLabel>
                {departments.length > 0 ? (
                  <div className="flex flex-wrap gap-1.5">
                    {departments.map((dept, index) => {
                      const name = textOf(dept.name);
                      const headcount = textOf(dept.headcount);
                      if (!name && !headcount) return null;
                      /* 历史表单的 0 表示「未填人数」，不渲染成「0 人」的假事实。 */
                      const headcountLabel =
                        headcount && headcount !== "0" ? ` · ${headcount} 人` : "";
                      return (
                        <Badge
                          key={`${name}-${index}`}
                          variant="outline"
                          className="font-normal"
                        >
                          {name}
                          {headcountLabel}
                        </Badge>
                      );
                    })}
                  </div>
                ) : (
                  <p className="text-sm text-muted-foreground">未填写部门结构。</p>
                )}
              </section>

              <section className="flex flex-col gap-1.5">
                <SectionLabel>繁琐任务</SectionLabel>
                {painPoints.length > 0 ? (
                  <ul className="flex flex-col gap-1.5 text-sm">
                    {painPoints.map((pain, index) => {
                      const task = textOf(pain.task);
                      if (!task) return null;
                      const freq = textOf(pain.freq);
                      const hours = textOf(pain.hours);
                      const note = textOf(pain.note);
                      return (
                        <li
                          key={`${task}-${index}`}
                          className="flex flex-wrap items-baseline gap-x-2 gap-y-0.5"
                        >
                          <span className="font-medium">{task}</span>
                          {freq ? (
                            <span className="text-xs text-muted-foreground">频率 {freq}</span>
                          ) : null}
                          {hours ? (
                            <span className="text-xs text-muted-foreground">耗时 {hours}</span>
                          ) : null}
                          {note ? (
                            <span className="text-xs text-muted-foreground">{note}</span>
                          ) : null}
                        </li>
                      );
                    })}
                  </ul>
                ) : (
                  <p className="text-sm text-muted-foreground">未填写繁琐任务。</p>
                )}
              </section>

              {humanReview ? (
                <TextBlock label="必须人审" value={humanReview} />
              ) : null}
              {expectation ? <TextBlock label="期望" value={expectation} /> : null}
            </>
          )}
        </article>
      </ScrollArea>
    </div>
  );
}

// —— 订阅抽屉 ——

function ContactSubscriptionsSheet({
  open,
  onOpenChange,
  canManage,
  refetchInterval,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  canManage: boolean;
  refetchInterval: number | false;
}) {
  const query = useContactSubscriptions(open, refetchInterval);
  const add = useAddContactSubscription();
  const remove = useDeleteContactSubscription();
  const [email, setEmail] = useState("");
  const [stopTarget, setStopTarget] = useState<{ id: string; email: string } | null>(null);
  const items = query.data?.items ?? [];

  const submit = (event: FormEvent<HTMLFormElement>) => {
    event.preventDefault();
    const value = email.trim();
    if (!value) return;
    add.mutate(value, {
      onSuccess: () => {
        setEmail("");
        toast.success("订阅邮箱已添加");
      },
      onError: (error) =>
        toast.error(humanizeErrorMessage(error, "订阅邮箱添加失败，请稍后重试。")),
    });
  };

  return (
    <>
      <Sheet open={open} onOpenChange={onOpenChange}>
        <SheetContent
          side="right"
          showCloseButton={false}
          className="w-full max-w-md gap-0 p-0"
        >
          <div className="flex items-start justify-between gap-2 border-b p-4">
            <SheetHeader className="p-0">
              <SheetTitle>联系订阅</SheetTitle>
              <SheetDescription>
                新表单提交与 contact@ 外部来信会通知全部接收中的订阅邮箱。
              </SheetDescription>
            </SheetHeader>
            <Button
              variant="ghost"
              size="icon-sm"
              className={TOUCH_ICON}
              aria-label="关闭订阅邮箱"
              onClick={() => onOpenChange(false)}
            >
              <XIcon />
            </Button>
          </div>

          <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto p-4">
            {canManage ? (
              <form className="flex flex-col gap-2" onSubmit={submit}>
                <Label htmlFor="contact-subscription-email">新增订阅邮箱</Label>
                <div className="flex gap-2">
                  <Input
                    id="contact-subscription-email"
                    type="email"
                    autoComplete="email"
                    placeholder="name@example.com"
                    value={email}
                    className={TOUCH_BUTTON}
                    onChange={(event) => setEmail(event.target.value)}
                  />
                  <Button
                    type="submit"
                    className={TOUCH_BUTTON}
                    disabled={add.isPending || email.trim() === ""}
                  >
                    {add.isPending ? (
                      "添加中…"
                    ) : (
                      <>
                        <PlusIcon data-icon="inline-start" />
                        添加
                      </>
                    )}
                  </Button>
                </div>
              </form>
            ) : (
              <Alert>
                <AlertTitle>订阅管理只读</AlertTitle>
                <AlertDescription>
                  当前账号可查看订阅邮箱；新增/停用需 contact:manage（管理联系订阅）能力。
                </AlertDescription>
              </Alert>
            )}

            {query.isPending ? (
              <div className="flex flex-col gap-2" role="status" aria-label="订阅邮箱加载中">
                {Array.from({ length: 3 }, (_, index) => (
                  <Skeleton key={index} className="h-14 w-full rounded-lg" />
                ))}
              </div>
            ) : query.isError ? (
              <ErrorState
                title="订阅邮箱加载失败"
                message={humanizeErrorMessage(
                  query.error,
                  "订阅邮箱暂时无法加载，请稍后重试。",
                )}
                code={query.error instanceof ApiError ? query.error.code : null}
                onRetry={() => void query.refetch()}
              />
            ) : items.length === 0 ? (
              <EmptyState
                icon={<MailIcon />}
                title="还没有订阅邮箱"
                description={
                  canManage
                    ? "在上方添加第一个邮箱；新线索与 contact@ 来信会转发给它。"
                    : "当前账号只能查看；新增/停用需 contact:manage 能力，请联系管理员。"
                }
              />
            ) : (
              <ul className="flex flex-col gap-2" aria-label="订阅邮箱列表">
                {items.map((item) => (
                  <li
                    key={item.id}
                    className="flex items-start justify-between gap-2 rounded-lg border p-2.5"
                  >
                    <div className="flex min-w-0 flex-col gap-0.5">
                      <span className="font-mono text-sm break-all">{item.email}</span>
                      <span className="text-xs text-muted-foreground">
                        {item.active ? "接收新线索通知" : "已停用"} ·{" "}
                        {item.createdByName ? `由 ${item.createdByName} 添加` : "由系统添加"} ·{" "}
                        {formatDateTime(item.createdAt)}
                      </span>
                    </div>
                    <div className="flex shrink-0 items-center gap-1">
                      <StatusBadge
                        tone={item.active ? "success" : "neutral"}
                        label={item.active ? "接收中" : "已停用"}
                      />
                      {canManage && item.active ? (
                        <Button
                          variant="ghost"
                          size="sm"
                          className={cn("text-muted-foreground", TOUCH_BUTTON)}
                          aria-label={`停用订阅 ${item.email}`}
                          disabled={remove.isPending}
                          onClick={() => setStopTarget({ id: item.id, email: item.email })}
                        >
                          停用
                        </Button>
                      ) : null}
                    </div>
                  </li>
                ))}
              </ul>
            )}
          </div>
        </SheetContent>
      </Sheet>

      <AlertDialog
        open={stopTarget !== null}
        onOpenChange={(next) => {
          if (!next) setStopTarget(null);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>停用订阅邮箱？</AlertDialogTitle>
            <AlertDialogDescription>
              停用后 <span className="font-mono break-all">{stopTarget?.email ?? ""}</span>{" "}
              不再接收新线索与 contact@ 转发邮件；之后可以重新添加恢复。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel className={TOUCH_BUTTON}>取消</AlertDialogCancel>
            <AlertDialogAction
              className={TOUCH_BUTTON}
              disabled={remove.isPending}
              onClick={() => {
                if (!stopTarget) return;
                remove.mutate(stopTarget.id, {
                  onSuccess: () => {
                    setStopTarget(null);
                    toast.success("订阅邮箱已停用");
                  },
                  onError: (error) =>
                    toast.error(
                      humanizeErrorMessage(error, "订阅邮箱停用失败，请稍后重试。"),
                    ),
                });
              }}
            >
              {remove.isPending ? "停用中…" : "停用"}
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </>
  );
}

// —— 页面 ——

function ContactPageSkeleton() {
  return (
    <div className={WORKSPACE_FRAME} aria-busy="true" aria-label="联系线索加载中">
      <aside className="hidden w-56 shrink-0 flex-col gap-2 border-r p-3 @min-[900px]:flex">
        <Skeleton className="h-5 w-24" />
        <Skeleton className="h-3 w-32" />
        {Array.from({ length: 7 }, (_, index) => (
          <Skeleton key={index} className="h-9 w-full" />
        ))}
      </aside>
      <section className="flex w-full min-w-0 flex-col gap-3 border-r p-3 @min-[640px]:w-72 @min-[640px]:shrink-0 @min-[1100px]:w-96">
        <Skeleton className="h-6 w-28" />
        <Skeleton className="h-9 w-full" />
        {Array.from({ length: 6 }, (_, index) => (
          <div key={index} className="flex items-start gap-2.5 border-b border-border/60 py-2.5">
            <Skeleton className="size-8 shrink-0 rounded-full" />
            <div className="flex min-w-0 flex-1 flex-col gap-1.5">
              <Skeleton className="h-4 w-24" />
              <Skeleton className="h-3 w-4/5" />
            </div>
          </div>
        ))}
      </section>
      <section className="hidden min-w-0 flex-1 flex-col gap-4 p-6 @min-[640px]:flex">
        <Skeleton className="h-7 w-40" />
        <Skeleton className="h-24 w-full" />
      </section>
    </div>
  );
}

export function ContactPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const page = parsePage(searchParams.get("page"));
  const pageSize = parsePageSize(searchParams.get("pageSize"));
  const statusFilter = parseStatusFilter(searchParams.get("status"));
  const typeFilter = parseTypeFilter(searchParams.get("type"));
  const qParam = searchParams.get("q") ?? "";
  const [search, setSearch] = useState(qParam);
  const debouncedSearch = useDebouncedValue(search.trim(), 400);
  /* 上一次由输入框写入 URL 的关键词。URL 被外部改（浏览器回退/分享链接）时只回填输入框，
     不能把旧的防抖值再写回去，否则回退会被立刻撤销。 */
  const lastWrittenSearch = useRef(qParam);

  const [selectedId, setSelectedId] = useState<string | null>(null);
  const [selectionMode, setSelectionMode] = useState(false);
  const [selectedIds, setSelectedIds] = useState<Set<string>>(() => new Set());
  const [mobileNavOpen, setMobileNavOpen] = useState(false);
  const [subscriptionsOpen, setSubscriptionsOpen] = useState(false);
  const [exporting, setExporting] = useState(false);

  const { can, isLoading: capabilitiesLoading } = useCapabilities();
  const canRead = can("contact:read");
  const canWrite = can("contact:write");
  const canManage = can("contact:manage");
  const queriesEnabled = !capabilitiesLoading && canRead;
  const realtimeStatus = useContactEvents(queriesEnabled);
  // SSE 未连通（不支持/重连中/被代理拦截）时用轮询兜底；连上后关闭轮询。
  const fallbackInterval = realtimeStatus === "open" ? false : 15_000;

  const updateParams = (
    patch: Record<string, string | undefined>,
    replace = false,
  ) => {
    const next = new URLSearchParams(searchParams);
    for (const [key, value] of Object.entries(patch)) {
      if (!value) next.delete(key);
      else next.set(key, value);
    }
    setSearchParams(next, { replace });
  };

  useEffect(() => {
    /* URL → 输入框：外部导航（回退/分享链接）优先，回填后不再写回旧值。 */
    if (qParam !== lastWrittenSearch.current) {
      lastWrittenSearch.current = qParam;
      setSearch(qParam);
      return;
    }
    /* 输入框 → URL：防抖值变化后回写（replace，不污染历史），并重置页码。 */
    if (debouncedSearch !== qParam) {
      lastWrittenSearch.current = debouncedSearch;
      updateParams({ q: debouncedSearch || undefined, page: undefined }, true);
    }
  }, [debouncedSearch, qParam]);

  const query = useContactSubmissions(
    {
      page,
      pageSize,
      status: statusFilter === "all" ? undefined : statusFilter,
      kind: typeFilter === "all" ? undefined : typeFilter,
      q: debouncedSearch || undefined,
    },
    queriesEnabled,
    fallbackInterval,
  );
  const stats = useContactStats(queriesEnabled, fallbackInterval);
  const updateStatus = useUpdateContactStatus();
  const items = query.data?.items ?? [];
  const total = query.data?.total ?? 0;
  const filtersActive =
    statusFilter !== "all" || typeFilter !== "all" || debouncedSearch !== "";
  const selected = useMemo(
    () => items.find((item) => item.id === selectedId) ?? null,
    [items, selectedId],
  );

  /* 筛选/分页变化后旧选中不在当前页：清掉，避免阅读区停在不可见对象上。 */
  const filterKey = `${statusFilter}|${typeFilter}|${debouncedSearch}|${page}|${pageSize}`;
  useEffect(() => {
    setSelectedId(null);
    setSelectionMode(false);
    setSelectedIds(new Set());
  }, [filterKey]);

  /* 实时更新可能把已选线索移出当前筛选：收敛集合，避免导出已不存在的行。 */
  useEffect(() => {
    if (!selectionMode) return;
    setSelectedIds((previous) => {
      const next = new Set(
        [...previous].filter((id) => items.some((item) => item.id === id)),
      );
      return next.size === previous.size ? previous : next;
    });
  }, [items, selectionMode]);

  /* 当前筛选中改状态后线索可能被过滤掉：数据回来时清掉失效选中，避免手机端
     列表被隐藏、阅读区却停在空对象。 */
  useEffect(() => {
    if (!selectedId || !query.isSuccess) return;
    if (!items.some((item) => item.id === selectedId)) setSelectedId(null);
  }, [items, query.isSuccess, selectedId]);

  const clearFilters = () => {
    setSearch("");
    updateParams(
      { status: undefined, type: undefined, q: undefined, page: undefined },
      true,
    );
  };

  const selectStatus = (value: ContactStatus | "all") => {
    updateParams({
      status: value === "all" ? undefined : value,
      page: undefined,
    });
  };

  const selectType = (value: TypeFilter) => {
    updateParams({
      type: value === "all" ? undefined : value,
      page: undefined,
    });
  };

  const changeStatus = (submission: ContactSubmission, next: string) => {
    if (!isContactStatus(next) || next === submission.status) return;
    updateStatus.mutate(
      { id: submission.id, status: next },
      {
        onSuccess: () =>
          toast.success(`状态已更新为「${contactStatusMeta(next).label}」`),
        onError: (error) =>
          toast.error(humanizeErrorMessage(error, "状态更新失败，请稍后重试。")),
      },
    );
  };

  const toggleSelectionMode = () => {
    if (selectionMode) {
      setSelectionMode(false);
      setSelectedIds(new Set());
      return;
    }
    setSelectedId(null);
    setSelectedIds(new Set());
    setSelectionMode(true);
  };

  const toggleChecked = (id: string) => {
    setSelectedIds((previous) => {
      const next = new Set(previous);
      if (next.has(id)) next.delete(id);
      else next.add(id);
      return next;
    });
  };

  const toggleSelectAll = () => {
    setSelectedIds((previous) => {
      const allSelected =
        items.length > 0 && items.every((item) => previous.has(item.id));
      return allSelected ? new Set() : new Set(items.map((item) => item.id));
    });
  };

  const archiveSelected = async () => {
    if (!canWrite || selectedIds.size === 0 || updateStatus.isPending) return;
    const ids = [...selectedIds];
    try {
      await Promise.all(
        ids.map((id) => updateStatus.mutateAsync({ id, status: "archived" })),
      );
      toast.success(`已归档 ${ids.length} 条线索`);
      setSelectionMode(false);
      setSelectedIds(new Set());
    } catch (error) {
      toast.error(humanizeErrorMessage(error, "批量归档失败，请稍后重试。"));
    }
  };

  const exportFile = async (format: ContactExportFormat, ids?: string[]) => {
    if (exporting) return;
    const selected = ids && ids.length > 0 ? ids : null;
    const count = selected ? selected.length : total;
    if (count === 0) return;
    setExporting(true);
    try {
      const { blob, filename } = await contactApi.exportSubmissions(
        format,
        selected
          ? { ids: selected }
          : {
              status: statusFilter === "all" ? undefined : statusFilter,
              kind: typeFilter === "all" ? undefined : typeFilter,
              q: debouncedSearch || undefined,
            },
      );
      const url = URL.createObjectURL(blob);
      const anchor = document.createElement("a");
      anchor.href = url;
      anchor.download = filename;
      document.body.append(anchor);
      anchor.click();
      anchor.remove();
      // Safari can cancel the download if the object URL is revoked in the same
      // task as click(); release it on the next macrotask instead.
      window.setTimeout(() => URL.revokeObjectURL(url), 1000);
      toast.success(`已导出 ${filename}（${count} 条）`);
    } catch (error) {
      toast.error(humanizeErrorMessage(error, "导出失败，请稍后重试。"));
    } finally {
      setExporting(false);
    }
  };

  if (capabilitiesLoading) return <ContactPageSkeleton />;

  if (!canRead) {
    return (
      <div className="flex h-[calc(100dvh-var(--header-height)-var(--content-inset))] items-center justify-center p-6">
        <CapabilityDenied
          need="contact:read"
          title="无法查看联系线索"
          description="查看联系线索需要「查看联系线索」能力；请联系管理员为你的账号开通。"
        />
      </div>
    );
  }

  return (
    <div className={WORKSPACE_FRAME}>
      <aside className="hidden w-56 shrink-0 border-r bg-muted/35 p-3 @min-[900px]:block">
        <ContactSidebar
          stats={stats.data}
          statsPending={stats.isPending}
          statsError={stats.isError}
          onRetryStats={() => void stats.refetch()}
          statusFilter={statusFilter}
          typeFilter={typeFilter}
          onStatusChange={selectStatus}
          onTypeChange={selectType}
          canManage={canManage}
          onOpenSubscriptions={() => setSubscriptionsOpen(true)}
        />
      </aside>

      <Sheet open={mobileNavOpen} onOpenChange={setMobileNavOpen}>
        <SheetContent
          side="left"
          showCloseButton={false}
          className="w-72 gap-0 p-3"
        >
          <div className="flex justify-end">
            <Button
              variant="ghost"
              size="icon-sm"
              className={TOUCH_ICON}
              aria-label="关闭线索箱"
              onClick={() => setMobileNavOpen(false)}
            >
              <XIcon />
            </Button>
          </div>
          <div className="min-h-0 flex-1">
            <ContactSidebar
              stats={stats.data}
              statsPending={stats.isPending}
              statsError={stats.isError}
              onRetryStats={() => void stats.refetch()}
              statusFilter={statusFilter}
              typeFilter={typeFilter}
              onStatusChange={selectStatus}
              onTypeChange={selectType}
              canManage={canManage}
              onOpenSubscriptions={() => setSubscriptionsOpen(true)}
              onNavigate={() => setMobileNavOpen(false)}
            />
          </div>
          <SheetTitle className="sr-only">线索箱与筛选</SheetTitle>
          <SheetDescription className="sr-only">
            选择线索状态、类型，或打开订阅邮箱。
          </SheetDescription>
        </SheetContent>
      </Sheet>

      <div
        className={cn(
          "h-full min-w-0 flex-col bg-card",
          selectedId
            ? "hidden @min-[640px]:flex @min-[640px]:w-72 @min-[640px]:shrink-0 @min-[1100px]:w-96"
            : "flex w-full @min-[640px]:w-72 @min-[640px]:shrink-0 @min-[1100px]:w-96",
        )}
      >
        <ContactListPane
          items={items}
          total={total}
          page={page}
          pageSize={pageSize}
          statusFilter={statusFilter}
          typeFilter={typeFilter}
          searchInput={search}
          filtersActive={filtersActive}
          isPending={query.isPending}
          isError={query.isError}
          error={query.error}
          isFetching={query.isFetching}
          selectedId={selectedId}
          selectionMode={selectionMode}
          selectedIds={selectedIds}
          exporting={exporting}
          canWrite={canWrite}
          batchPending={updateStatus.isPending}
          onSearchChange={setSearch}
          onSelect={(submission) => setSelectedId(submission.id)}
          onToggleChecked={toggleChecked}
          onToggleSelectionMode={toggleSelectionMode}
          onToggleSelectAll={toggleSelectAll}
          onExport={(format) => void exportFile(format)}
          onExportSelected={(format) => void exportFile(format, [...selectedIds])}
          onArchiveSelected={() => void archiveSelected()}
          onRefresh={() => void query.refetch()}
          onRetry={() => void query.refetch()}
          onClearFilters={clearFilters}
          onPageChange={(next) =>
            updateParams({ page: next <= 1 ? undefined : String(next) }, true)
          }
          onPageSizeChange={(next) =>
            updateParams(
              {
                pageSize: next === DEFAULT_PAGE_SIZE ? undefined : String(next),
                page: undefined,
              },
              true,
            )
          }
          onOpenNav={() => setMobileNavOpen(true)}
        />
      </div>

      <div
        className={cn(
          "h-full min-w-0 flex-1 flex-col bg-card",
          selectedId ? "flex" : "hidden @min-[640px]:flex",
        )}
      >
        <ContactReader
          submission={selected}
          isPending={query.isPending}
          isError={query.isError}
          error={query.error}
          canWrite={canWrite}
          statusPending={updateStatus.isPending}
          onRetry={() => void query.refetch()}
          onBack={() => setSelectedId(null)}
          onStatusChange={changeStatus}
        />
      </div>

      <ContactSubscriptionsSheet
        open={subscriptionsOpen}
        onOpenChange={setSubscriptionsOpen}
        canManage={canManage}
        refetchInterval={subscriptionsOpen ? fallbackInterval : false}
      />
    </div>
  );
}
