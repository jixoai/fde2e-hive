// FDE2E Hive web —— 管理组 · 邀请注册（design §2.3 /invite-registrations、§3.1/§3.2；spec console-ux）
//
// 组合层：PageHeader + Toolbar + 官方 Table/Dialog/ConfirmDestructive/Badge/Field 族。
// 契约：GET/POST /api/admin/invite-registrations、POST /api/admin/invite-registrations/:id/revoke；状态四态
//   active/revoked/expired/exhausted 由服务端计算随行返回。
// 行操作收敛为单一「⋯ 更多操作」菜单（design §3.2），吊销＝可逆确认（无需键入，§3.1）。
import { useCallback, useMemo, useRef, useState } from "react";
import { formatDistanceStrict } from "date-fns";
import { zhCN } from "date-fns/locale";
import {
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  Columns3Icon,
  MoreHorizontalIcon,
  PlusIcon,
  RefreshCcwIcon,
  SearchIcon,
  TicketIcon,
} from "lucide-react";
import { toast } from "sonner";
import {
  columnVisibilityFeature,
  createColumnHelper,
  FlexRender,
  tableFeatures,
  useTable,
  type ColumnVisibilityState,
} from "@tanstack/react-table";
import { z } from "zod";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { CopyButton } from "@/components/blocks/copy-button";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { PermissionPicker } from "@/components/blocks/permission-picker";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from "@/components/ui/item";
import { Label } from "@/components/ui/label";
import { Progress } from "@/components/ui/progress";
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
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
import { useIsMobile } from "@/hooks/use-mobile";
import { ApiError } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useAdminCreateInviteRegistration,
  useAdminInviteRegistrations,
  useAdminRevokeInviteRegistration,
  type InviteRegistration,
} from "@/lib/hooks";
import type { InviteRegistrationStatus } from "@/lib/api";
import { capabilityLabelInfo } from "@/lib/capability-labels";
import { formatDateTime } from "@/lib/format";
import {
  INVITE_REGISTRATION_GRANT_ITEMS,
  INVITE_REGISTRATION_GRANT_PRESETS,
  toInviteRegistrationGrantsPayload,
} from "@/lib/invite-registration-grants";
import { useListQueryState } from "@/lib/list-params";
import { toneFor } from "@/lib/status";

const features = tableFeatures({ columnVisibilityFeature });

const inviteRegistrationSchema = z.object({
  note: z.string().max(200, "备注最长 200 字"),
  maxUses: z.number().int("使用次数须为整数").min(1, "至少 1 次").max(100, "最多 100 次"),
  expiresAt: z.string(),
});

type InviteRegistrationFormValues = z.infer<typeof inviteRegistrationSchema>;

const STATUS_VALUES = ["active", "exhausted", "expired", "revoked"] as const;

const STATUS_META: Record<InviteRegistrationStatus, string> = {
  active: "有效",
  exhausted: "已用尽",
  expired: "已过期",
  revoked: "已吊销",
};

/** 能力徽章：一级视图只显示人话（与 /capabilities、令牌作用域同源）；原始标识只进 `title`。
 * 未收录的标识不伪装：原文 +「未知能力」提示（有意回退，不隐藏）。 */
function CapabilityBadge({ value }: { value: string }) {
  const info = capabilityLabelInfo(value);
  return (
    <Badge
      variant="outline"
      className={info.known ? "font-normal" : "border-dashed font-mono"}
      title={info.known ? `${info.label} · 技术标识 ${value}` : `未知能力 ${value}`}
    >
      {info.label}
      {info.known ? null : (
        <span className="text-xs text-muted-foreground">（未知能力）</span>
      )}
    </Badge>
  );
}

/** 打码：保留首尾段，中间段以 •••• 占位（防肩窥；复制仍取完整码）。 */
function maskInviteCode(code: string): string {
  const parts = code.split("-");
  if (parts.length > 2) {
    return [parts[0], ...parts.slice(1, -1).map(() => "••••"), parts[parts.length - 1]].join("-");
  }
  return code.length > 8 ? `${code.slice(0, 4)}••••${code.slice(-4)}` : code;
}

/** 过期时间＝相对时间（决策信息）；无过期时间显式写「不过期」。 */
function expiresLabel(value: string | null, now: number): { text: string; expired: boolean } {
  if (!value) return { text: "不过期", expired: false };
  const ts = new Date(value).getTime();
  if (!Number.isFinite(ts)) return { text: "时间未知", expired: false };
  if (ts <= now) return { text: `已过期 ${formatDistanceStrict(ts, now, { locale: zhCN })}`, expired: true };
  return { text: `剩余 ${formatDistanceStrict(ts, now, { locale: zhCN })}`, expired: false };
}

/** 列显隐菜单的中文标签（不暴露 TanStack 内部列 id）。 */
const COLUMN_LABELS: Record<string, string> = {
  code: "邀请码",
  status: "状态",
  usage: "用量进度",
  expiresAt: "过期",
  createdAt: "创建时间",
};

/**
 * 390 视口表格策略（与账户页逐字一致）：受控横向滚动 + 「操作」列常驻右侧。
 * 官方 Table 自身容器（overflow-x-auto）承担横滚；此处仅给行操作列加 sticky 与不透明底
 * （group-hover 用 --row-hover 不透明令牌），并以表级 min-w 稳定空/加载/列表三态列宽。
 */
const STICKY_ACTIONS_HEAD =
  "sticky right-0 border-l bg-surface-header max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-surface-header";
const STICKY_ACTIONS_CELL =
  "sticky right-0 border-l bg-surface-card group-hover:bg-row-hover max-lg:group-hover:before:to-row-hover max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-surface-card";

export function AdminInviteRegistrationsPage() {
  const isMobile = useIsMobile();
  const list = useListQueryState({
    basePath: "/invite-registrations",
    statusValues: STATUS_VALUES,
    searchable: true,
  });
  const [columnVisibility, setColumnVisibility] = useState<ColumnVisibilityState>({});
  const [revealCodes, setRevealCodes] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<InviteRegistration | null>(null);

  const query = useAdminInviteRegistrations({ page: list.page, pageSize: list.pageSize });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / list.pageSize));
  const revoke = useAdminRevokeInviteRegistration();
  const now = Date.now();

  const isFiltered = list.search.trim().length > 0 || list.status !== "all";
  /* 后端列表暂不支持 search/status 参数：筛选作用于**当前页**，页脚已显式标注范围。 */
  const filtered = useMemo(() => {
    const needle = list.search.trim().toLowerCase();
    return items.filter((invite) => {
      if (list.status !== "all" && invite.status !== list.status) return false;
      if (!needle) return true;
      const haystack = [invite.code, invite.note ?? "", invite.grants.join(" ")]
        .join(" ")
        .toLowerCase();
      return haystack.includes(needle);
    });
  }, [items, list.search, list.status]);

  /* 行操作＝**一个** `⋯` 菜单（design §3.2）；表格与 390 卡片共用同一份动作。
   * 读屏名固定且不含邀请码：打码只在视觉上生效是不够的，属性里也不能漏凭据。 */
  const renderRowActions = useCallback(
    (invite: InviteRegistration, size: "icon-sm" | "icon-lg" = "icon-sm") => (
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              variant="ghost"
              size={size}
              aria-label="打开邀请注册操作菜单"
            />
          }
        >
          <MoreHorizontalIcon />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-40">
          <DropdownMenuGroup>
            <DropdownMenuItem
              variant="destructive"
              disabled={invite.status === "revoked"}
              onClick={() => setRevokeTarget(invite)}
            >
              <TicketIcon />
              吊销邀请注册
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    ),
    [],
  );

  const columns = useMemo(() => {
    const columnHelper = createColumnHelper<typeof features, InviteRegistration>();
    return columnHelper.columns([
      columnHelper.accessor("code", {
        header: "邀请码",
        enableHiding: false,
        cell: ({ row }) => {
          const invite = row.original;
          return (
            <div className="flex flex-col gap-1">
              <div className="flex items-center gap-1">
                <span className="font-mono text-sm">
                  {revealCodes ? invite.code : maskInviteCode(invite.code)}
                </span>
                {/* 读屏名不带完整邀请码：打码在视觉上生效，也不能从 aria-label 漏出。 */}
                <CopyButton value={invite.code} label="复制邀请码" size="icon-xs" />
              </div>
              {invite.note ? (
                <span className="max-w-56 truncate text-xs text-muted-foreground">
                  {invite.note}
                </span>
              ) : null}
              {invite.grants.length > 0 ? (
                <div className="flex flex-wrap gap-1">
                  {invite.grants.map((grant) => (
                    <CapabilityBadge key={grant} value={grant} />
                  ))}
                </div>
              ) : null}
            </div>
          );
        },
      }),
      columnHelper.display({
        id: "status",
        header: "状态",
        cell: ({ row }) => (
          <StatusBadge
            tone={toneFor("invite-registration", row.original.status).tone}
            label={STATUS_META[row.original.status]}
          />
        ),
      }),
      columnHelper.display({
        id: "usage",
        header: "用量进度",
        cell: ({ row }) => {
          const { usedCount, maxUses } = row.original;
          const percent = maxUses > 0 ? Math.min(100, Math.round((usedCount / maxUses) * 100)) : 0;
          return (
            <div className="flex w-28 flex-col gap-1">
              <span className="text-xs tabular-nums text-muted-foreground">
                {usedCount} / {maxUses}
              </span>
              <Progress value={percent} aria-label={`已用 ${usedCount} / ${maxUses}`} />
            </div>
          );
        },
      }),
      columnHelper.accessor("expiresAt", {
        header: "过期",
        cell: ({ row }) => {
          const expiry = expiresLabel(row.original.expiresAt, now);
          return (
            <span className={expiry.expired ? "text-destructive" : "text-muted-foreground"}>
              {expiry.text}
            </span>
          );
        },
      }),
      columnHelper.accessor("createdAt", {
        header: "创建时间",
        cell: ({ row }) => (
          <span className="whitespace-nowrap text-muted-foreground">
            {formatDateTime(row.original.createdAt)}
          </span>
        ),
      }),
      columnHelper.display({
        id: "actions",
        header: () => <div className="text-right">操作</div>,
        enableHiding: false,
        cell: ({ row }) => <div className="flex justify-end">{renderRowActions(row.original)}</div>,
      }),
    ]);
  }, [renderRowActions, revealCodes, now]);

  const table = useTable({
    features,
    data: filtered,
    columns,
    state: { columnVisibility },
    getRowId: (row) => row.id,
    onColumnVisibilityChange: setColumnVisibility,
  });

  const rows = table.getRowModel().rows;

  const clearFilters = () => {
    list.setSearchInput("");
    list.setStatus("all");
  };

  /* 空态（表格整行与 390 卡片分支共用同一文案与动作）。 */
  const emptyView = (
    <Empty className="border-0 max-md:items-start max-md:text-left">
      <EmptyHeader className="max-md:max-w-2xs max-md:items-start max-md:text-left">
        <EmptyTitle>还没有邀请注册</EmptyTitle>
        <EmptyDescription>
          发起邀请注册后会生成邀请码，复制发给受邀者在注册页使用；每份邀请可设置可用次数、过期时间与预置能力。
        </EmptyDescription>
      </EmptyHeader>
      <EmptyContent className="max-md:items-start">
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <PlusIcon data-icon="inline-start" />
          创建邀请注册
        </Button>
      </EmptyContent>
    </Empty>
  );

  /* 筛选无果：解释范围（搜索作用于当前页）并给出清除入口。 */
  const filteredEmptyView = (
    <Empty className="border-0 max-md:items-start max-md:text-left">
      <EmptyHeader className="max-md:max-w-2xs max-md:items-start max-md:text-left">
        <EmptyTitle>当前页没有匹配的邀请注册</EmptyTitle>
        <EmptyDescription>
          搜索与状态筛选作用于已加载的当前页；可清除筛选，或翻页继续查找。
        </EmptyDescription>
      </EmptyHeader>
      <EmptyContent className="max-md:items-start">
        <Button variant="outline" size="sm" onClick={clearFilters}>
          清除筛选
        </Button>
      </EmptyContent>
    </Empty>
  );

  return (
    <>
      <ListPageLayout
        header={<PageHeader title="邀请注册" />}
        toolbar={
          <Toolbar>
            <InputGroup className="max-w-xs">
              <InputGroupAddon>
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                placeholder="搜索邀请码 / 备注 / 能力"
                aria-label="搜索邀请码"
                value={list.searchInput}
                onChange={(event) => list.setSearchInput(event.target.value)}
              />
            </InputGroup>
            <Select
              value={list.status}
              onValueChange={(value) => list.setStatus(value as InviteRegistrationStatus | "all")}
              items={[
                { label: "全部状态", value: "all" },
                ...STATUS_VALUES.map((status) => ({ label: STATUS_META[status], value: status })),
              ]}
            >
              <SelectTrigger className="w-32" aria-label="筛选邀请注册状态">
                <SelectValue placeholder="全部状态" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="all">全部状态</SelectItem>
                  {STATUS_VALUES.map((status) => (
                    <SelectItem key={status} value={status}>
                      {STATUS_META[status]}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            <div className="flex items-center gap-2">
              <Switch id="invite-registration-reveal" checked={revealCodes} onCheckedChange={setRevealCodes} />
              <Label htmlFor="invite-registration-reveal" className="text-sm font-normal text-muted-foreground">
                显示完整码
              </Label>
            </div>
            <div className="ml-auto flex flex-wrap items-center gap-2">
              <span className="text-sm text-muted-foreground" aria-live="polite">
                {query.isError
                  ? "列表暂不可用"
                  : isFiltered
                    ? `共 ${total} 个 · 本页命中 ${filtered.length} 个`
                    : `共 ${total} 个邀请注册`}
              </span>
              {/* 列显隐只作用于表格；390 卡片固定展示主字段，故窄屏隐藏该控件。 */}
              <div className="hidden md:block">
              <DropdownMenu>
                <DropdownMenuTrigger render={<Button variant="outline" size="sm" />}>
                  <Columns3Icon data-icon="inline-start" />
                  列
                  <ChevronDownIcon data-icon="inline-end" />
                </DropdownMenuTrigger>
                <DropdownMenuContent align="end" className="w-36">
                  <DropdownMenuGroup>
                    {table
                      .getAllColumns()
                      .filter((column) => column.getCanHide())
                      .map((column) => (
                        <DropdownMenuCheckboxItem
                          key={column.id}
                          checked={column.getIsVisible()}
                          onCheckedChange={(value) => column.toggleVisibility(!!value)}
                        >
                          {COLUMN_LABELS[column.id] ?? column.id}
                        </DropdownMenuCheckboxItem>
                      ))}
                  </DropdownMenuGroup>
                </DropdownMenuContent>
                </DropdownMenu>
              </div>
              <Button
                variant="outline"
                size="sm"
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={() => void query.refetch()}
                disabled={query.isFetching}
              >
                {query.isFetching ? (
                  <Spinner className="size-3" />
                ) : (
                  <RefreshCcwIcon data-icon="inline-start" />
                )}
                刷新
              </Button>
              <Button onClick={() => setCreateOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                创建邀请注册
              </Button>
            </div>
          </Toolbar>
        }
        isEmpty={total === 0}
        footer={
          /* 空表由 isEmpty 隐藏分页（0 行时页码是纯噪声）；错误态也不显示页码。 */
          query.isError ? null : (
            <div className="flex items-center justify-between px-1">
              <div className="hidden flex-1 text-sm text-muted-foreground lg:flex" aria-live="polite">
                {query.isFetching && items.length > 0 ? (
                  <span className="inline-flex items-center gap-1">
                    <Spinner className="size-3" /> 刷新中
                  </span>
                ) : (
                  <>
                    第 {(list.page - 1) * list.pageSize + 1}-
                    {Math.min(list.page * list.pageSize, total)} 条，共 {total} 条
                    {isFiltered ? `（本页命中 ${filtered.length} 条）` : null}
                  </>
                )}
              </div>
              <div className="flex w-full items-center gap-8 lg:w-fit">
                <div className="hidden items-center gap-2 lg:flex">
                  <Label htmlFor="invite-registrations-rows-per-page" className="text-sm font-medium">
                    每页
                  </Label>
                  <Select
                    value={`${list.pageSize}`}
                    onValueChange={(value) => list.setPageSize(Number(value))}
                    items={[10, 20, 50].map((size) => ({ label: `${size}`, value: `${size}` }))}
                  >
                    <SelectTrigger size="sm" className="w-20" id="invite-registrations-rows-per-page">
                      <SelectValue placeholder={list.pageSize} />
                    </SelectTrigger>
                    <SelectContent side="top">
                      <SelectGroup>
                        {[10, 20, 50].map((size) => (
                          <SelectItem key={size} value={`${size}`}>
                            {size}
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </div>
                <div
                  className="flex w-fit items-center justify-center text-sm font-medium"
                  aria-live="polite"
                >
                  第 {list.page} / {pageCount} 页
                </div>
                <div className="ml-auto flex items-center gap-2 lg:ml-0">
                  <Button
                    variant="outline"
                    size="icon"
                    className="hidden lg:flex"
                    onClick={() => list.setPage(1)}
                    disabled={list.page <= 1}
                  >
                    <span className="sr-only">首页</span>
                    <ChevronsLeftIcon />
                  </Button>
                  <Button
                    variant="outline"
                    size="icon"
                    onClick={() => list.setPage(Math.max(1, list.page - 1))}
                    disabled={list.page <= 1}
                  >
                    <span className="sr-only">上一页</span>
                    <ChevronLeftIcon />
                  </Button>
                  <Button
                    variant="outline"
                    size="icon"
                    onClick={() => list.setPage(Math.min(pageCount, list.page + 1))}
                    disabled={list.page >= pageCount}
                  >
                    <span className="sr-only">下一页</span>
                    <ChevronRightIcon />
                  </Button>
                  <Button
                    variant="outline"
                    size="icon"
                    className="hidden lg:flex"
                    onClick={() => list.setPage(pageCount)}
                    disabled={list.page >= pageCount}
                  >
                    <span className="sr-only">末页</span>
                    <ChevronsRightIcon />
                  </Button>
                </div>
              </div>
            </div>
          )
        }
      >

        {query.isError ? (
          <ErrorState
            title="邀请注册列表暂时无法加载"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : (
          <>
            {isMobile ? (
              /* 390 断点：卡片列表（官方 Item 行；复制与行操作均可达）。 */
              query.isPending && items.length === 0 ? (
                <MobileCardSkeleton />
              ) : rows.length === 0 ? (
                isFiltered ? filteredEmptyView : emptyView
              ) : (
                <MobileCardList>
                  {rows.map((row) => {
                    const invite = row.original;
                    const expiry = expiresLabel(invite.expiresAt, now);
                    const percent =
                      invite.maxUses > 0
                        ? Math.min(100, Math.round((invite.usedCount / invite.maxUses) * 100))
                        : 0;
                    return (
                      <Item role="listitem" key={row.id} variant="outline">
                        <ItemContent>
                          <ItemTitle className="font-mono">
                            {revealCodes ? invite.code : maskInviteCode(invite.code)}
                          </ItemTitle>
                          <ItemDescription>{invite.note || "无备注"}</ItemDescription>
                          <div className="flex flex-wrap items-center gap-1.5">
                            <StatusBadge
                              tone={toneFor("invite-registration", invite.status).tone}
                              label={STATUS_META[invite.status]}
                            />
                            <span
                              className={
                                expiry.expired
                                  ? "text-xs text-destructive"
                                  : "text-xs text-muted-foreground"
                              }
                            >
                              {expiry.text}
                            </span>
                            <span className="text-xs text-muted-foreground">
                              创建 {formatDateTime(invite.createdAt)}
                            </span>
                            {invite.grants.map((grant) => (
                              <CapabilityBadge key={grant} value={grant} />
                            ))}
                          </div>
                          <div className="flex items-center gap-2">
                            <Progress
                              value={percent}
                              aria-label={`已用 ${invite.usedCount} / ${invite.maxUses}`}
                              className="flex-1"
                            />
                            <span className="text-xs tabular-nums text-muted-foreground">
                              使用 {invite.usedCount} / {invite.maxUses}
                            </span>
                          </div>
                        </ItemContent>
                        <ItemActions>
                          {/* 读屏名不带完整邀请码（与表格分支同一修复）。 */}
                          <CopyButton value={invite.code} label="复制邀请码" size="icon-lg" />
                          {renderRowActions(invite, "icon-lg")}
                        </ItemActions>
                      </Item>
                    );
                  })}
                </MobileCardList>
              )
            ) : (
              <div className="overflow-hidden rounded-lg border">
                <Table className="min-w-2xl">
                  <TableCaption className="sr-only">邀请注册列表</TableCaption>
                  <TableHeader className="bg-muted">
                    {table.getHeaderGroups().map((headerGroup) => (
                      <TableRow key={headerGroup.id}>
                        {headerGroup.headers.map((header) => (
                          <TableHead
                            key={header.id}
                            scope="col"
                            colSpan={header.colSpan}
                            className={
                              header.column.id === "actions" ? STICKY_ACTIONS_HEAD : undefined
                            }
                          >
                            {header.isPlaceholder ? null : <FlexRender header={header} />}
                          </TableHead>
                        ))}
                      </TableRow>
                    ))}
                  </TableHeader>
                  <TableBody>
                    {query.isPending && items.length === 0 ? (
                      /* 骨架逐列同形（列宽节奏与真实列一致），避免整行长条与加载后列结构跳变。 */
                      <TableSkeletonRows
                        columns={columns.length}
                        widths={["w-40", "w-20", "w-28", "w-24", "w-32", "w-8"]}
                      />
                    ) : rows.length === 0 ? (
                      <TableRow>
                        <TableCell colSpan={columns.length} className="whitespace-normal">
                          {isFiltered ? filteredEmptyView : emptyView}
                        </TableCell>
                      </TableRow>
                    ) : (
                      rows.map((row) => (
                        <TableRow key={row.id} className="group">
                          {row.getVisibleCells().map((cell) => (
                            <TableCell
                              key={cell.id}
                              className={
                                cell.column.id === "actions" ? STICKY_ACTIONS_CELL : undefined
                              }
                            >
                              <FlexRender cell={cell} />
                            </TableCell>
                          ))}
                        </TableRow>
                      ))
                    )}
                  </TableBody>
                </Table>
              </div>
            )}

          </>
        )}
      </ListPageLayout>

      <CreateInviteRegistrationDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={() => void query.refetch()}
      />
      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="吊销邀请注册？"
        description={
          <>
            <span className="block">
              邀请码{" "}
              <span className="font-mono text-foreground">
                {maskInviteCode(revokeTarget?.code ?? "")}
              </span>{" "}
              将立即失效；尚未注册的受邀者再使用该邀请码会提示无效。
            </span>
            <span className="block">
              已用 {revokeTarget?.usedCount ?? 0} / {revokeTarget?.maxUses ?? 0} 次
              {revokeTarget?.expiresAt
                ? `；原过期时间 ${formatDateTime(revokeTarget.expiresAt)}`
                : "；不过期"}
              。已通过该邀请注册加入的账户不受影响。
            </span>
            <span className="block font-medium text-foreground">吊销后无法恢复。</span>
          </>
        }
        confirmLabel="吊销邀请注册"
        pending={revoke.isPending}
        onConfirm={() => {
          if (!revokeTarget) return;
          revoke.mutate(revokeTarget.id, {
            onSuccess: () => {
              toast.success("邀请注册已吊销");
              setRevokeTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}

function CreateInviteRegistrationDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => void;
}) {
  const createInvite = useAdminCreateInviteRegistration();
  const [values, setValues] = useState<InviteRegistrationFormValues>({
    note: "",
    maxUses: 1,
    expiresAt: "",
  });
  const [grants, setGrants] = useState<string[]>([]);
  const [errors, setErrors] = useState<Partial<Record<keyof InviteRegistrationFormValues, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const [created, setCreated] = useState<InviteRegistration | null>(null);
  const maxUsesRef = useRef<HTMLInputElement>(null);

  const reset = () => {
    setValues({ note: "", maxUses: 1, expiresAt: "" });
    setGrants([]);
    setErrors({});
    setServerError(null);
    setCreated(null);
  };

  /** 选择器「创建邀请注册」：先校验表单，再把 grants 原样提交。 */
  const submit = (nextGrants: readonly string[]) => {
    setGrants([...nextGrants]);
    const parsed = inviteRegistrationSchema.safeParse(values);
    if (!parsed.success) {
      const next: Partial<Record<keyof InviteRegistrationFormValues, string>> = {};
      for (const issue of parsed.error.issues) {
        const key = issue.path[0] as keyof InviteRegistrationFormValues;
        next[key] = issue.message;
      }
      setErrors(next);
      maxUsesRef.current?.focus();
      return;
    }
    setErrors({});
    setServerError(null);
    const payload = toInviteRegistrationGrantsPayload(nextGrants);
    createInvite.mutate(
      {
        note: parsed.data.note.trim() || undefined,
        maxUses: parsed.data.maxUses,
        expiresAt: parsed.data.expiresAt ? new Date(parsed.data.expiresAt).toISOString() : undefined,
        grants: payload.length > 0 ? payload : undefined,
      },
      {
        onSuccess: (result) => {
          setCreated(result.inviteRegistration);
          onCreated();
        },
        onError: (error) => {
          if (error instanceof ApiError && error.code === "E_VALIDATION") {
            setServerError(error.message);
            return;
          }
          setServerError(errorMessage(error));
        },
      },
    );
  };

  return (
    <>
      {created ? null : (
        <Dialog
          open={open}
          onOpenChange={(next) => {
            if (!next) reset();
            onOpenChange(next);
          }}
        >
          <DialogContent
            layout="split"
            className="w-[min(860px,calc(100vw-2rem))] sm:max-w-none max-md:max-h-[88vh] md:h-[min(760px,88vh)] md:max-h-[88vh]"
          >
            <DialogHeader>
              <DialogTitle>创建邀请注册</DialogTitle>
              <DialogDescription>
                默认单次使用；勾选预置能力后，核销时自动写入对方账户。
              </DialogDescription>
            </DialogHeader>
            <DialogBody className="flex flex-col gap-4 md:flex-row md:overflow-hidden">
            <div className="flex shrink-0 flex-col gap-3 md:w-60 md:min-h-0 md:overflow-y-auto">
              {serverError && (
                <Alert variant="destructive">
                  <AlertTitle>创建邀请注册失败</AlertTitle>
                  <AlertDescription>{serverError}</AlertDescription>
                </Alert>
              )}
              <Field data-invalid={errors.maxUses ? true : undefined}>
                <FieldLabel htmlFor="invite-registration-max-uses">可用次数</FieldLabel>
                <Input
                  id="invite-registration-max-uses"
                  ref={maxUsesRef}
                  type="number"
                  min={1}
                  max={100}
                  value={values.maxUses}
                  aria-invalid={errors.maxUses ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({
                      ...current,
                      maxUses: Number(event.target.value || 1),
                    }))
                  }
                />
                <FieldError>{errors.maxUses}</FieldError>
              </Field>
              <Field data-invalid={errors.expiresAt ? true : undefined}>
                <FieldLabel htmlFor="invite-registration-expires-at">过期时间（可选）</FieldLabel>
                <Input
                  id="invite-registration-expires-at"
                  type="datetime-local"
                  lang="zh-CN"
                  value={values.expiresAt}
                  aria-invalid={errors.expiresAt ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({ ...current, expiresAt: event.target.value }))
                  }
                />
                <FieldDescription>留空表示不过期。</FieldDescription>
                <FieldError>{errors.expiresAt}</FieldError>
              </Field>
              <Field data-invalid={errors.note ? true : undefined}>
                <FieldLabel htmlFor="invite-registration-note">备注（可选）</FieldLabel>
                <Textarea
                  id="invite-registration-note"
                  rows={2}
                  placeholder="例如：发给市场部张三"
                  value={values.note}
                  aria-invalid={errors.note ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({ ...current, note: event.target.value }))
                  }
                />
                <FieldError>{errors.note}</FieldError>
              </Field>
              {grants.length === 0 ? (
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => submit([])}
                >
                  不预置能力，直接创建
                </Button>
              ) : null}
            </div>
            <PermissionPicker
              variant="dialog"
              items={INVITE_REGISTRATION_GRANT_ITEMS}
              value={grants}
              onChange={(next) => setGrants(next)}
              baseline={[]}
              presets={INVITE_REGISTRATION_GRANT_PRESETS}
              title="选择预置能力"
              description="核销后自动写入对方账户；危险能力需二次确认。"
              saveLabel="创建邀请注册"
              saving={createInvite.isPending}
              onCancel={() => onOpenChange(false)}
              onSave={(next) => submit(next)}
              /* <md 与 /tokens 同步：卡片按内容自然长高，由外层 DialogBody 滚动；md+ 吃满右栏。 */
              className="min-h-0 max-md:flex-none md:flex-1"
            />
            </DialogBody>
          </DialogContent>
        </Dialog>
      )}

      <OneTimeSecretDialog
        open={open && created !== null}
        onOpenChange={(next) => {
          if (!next) {
            reset();
            onOpenChange(false);
          }
        }}
        title="邀请注册已创建"
        description="复制后通过安全渠道发给他人在注册页使用；也可随时在列表中再次复制。"
        fields={created ? [{ label: "邀请码", value: created.code }] : []}
        alertTitle="请安全送达"
        note="该邀请码可在「邀请注册」列表随时查看与复制。"
      />
    </>
  );
}
