// FDE2E Hive web —— 管理组 · 邀请码（design §2.3 /invites、§3.1/§3.2；spec console-ux）
//
// 组合层：PageHeader + Toolbar + 官方 Table/Dialog/ConfirmDestructive/Badge/Field 族。
// 契约：GET/POST /api/admin/invites、POST /api/admin/invites/:id/revoke；状态四态
//   active/revoked/expired/exhausted 由服务端计算随行返回。
// 行操作收敛为单一「⋯ 更多操作」菜单（design §3.2），吊销＝可逆确认（无需键入，§3.1）。
import { useCallback, useMemo, useState } from "react";
import { format, formatDistanceStrict } from "date-fns";
import { zhCN } from "date-fns/locale";
import {
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  Columns3Icon,
  CopyIcon,
  MoreHorizontalIcon,
  PlusIcon,
  SearchIcon,
  TicketIcon,
  XIcon,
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
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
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
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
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
  useAdminAccounts,
  useAdminCreateInvite,
  useAdminInvites,
  useAdminRevokeInvite,
  type Invite,
} from "@/lib/hooks";
import type { InviteStatus } from "@/lib/api";
import { capabilityLabelInfo } from "@/lib/capability-labels";
import { useListQueryState } from "@/lib/list-params";
import { toneFor } from "@/lib/status";

const features = tableFeatures({ columnVisibilityFeature });

const CAPABILITY_PATTERN = /^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$/;

const inviteSchema = z.object({
  note: z.string().max(200, "备注最长 200 字"),
  maxUses: z.number().int("使用次数须为整数").min(1, "至少 1 次").max(100, "最多 100 次"),
  expiresAt: z.string(),
});

type InviteFormValues = z.infer<typeof inviteSchema>;

const STATUS_VALUES = ["active", "exhausted", "expired", "revoked"] as const;

const STATUS_META: Record<InviteStatus, string> = {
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

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    toast.success("已复制到剪贴板");
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

export function AdminInvitesPage() {
  const isMobile = useIsMobile();
  const list = useListQueryState({
    basePath: "/invites",
    statusValues: STATUS_VALUES,
    searchable: true,
  });
  const [columnVisibility, setColumnVisibility] = useState<ColumnVisibilityState>({});
  const [revealCodes, setRevealCodes] = useState(false);
  const [createOpen, setCreateOpen] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<Invite | null>(null);

  const query = useAdminInvites({ page: list.page, pageSize: list.pageSize });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / list.pageSize));
  const revoke = useAdminRevokeInvite();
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

  /* 行操作＝**一个** `⋯` 菜单（design §3.2）；表格与 390 卡片共用同一份动作。 */
  const renderRowActions = useCallback(
    (invite: Invite, size: "icon-sm" | "icon-lg" = "icon-sm") => (
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              variant="ghost"
              size={size}
              aria-label={`邀请码 ${invite.code} 的更多操作`}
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
              吊销邀请码
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    ),
    [],
  );

  const columns = useMemo(() => {
    const columnHelper = createColumnHelper<typeof features, Invite>();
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
                <Button
                  variant="ghost"
                  size="icon-xs"
                  aria-label={`复制邀请码 ${invite.code}`}
                  onClick={() => void copyText(invite.code)}
                >
                  <CopyIcon />
                </Button>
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
            tone={toneFor("invite", row.original.status).tone}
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
            {format(new Date(row.original.createdAt), "yyyy-MM-dd HH:mm")}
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
        <EmptyTitle>还没有邀请码</EmptyTitle>
        <EmptyDescription>
          创建邀请码后复制发给他人在注册页使用；每个码可设置可用次数、过期时间与预置能力。
        </EmptyDescription>
      </EmptyHeader>
      <EmptyContent className="max-md:items-start">
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <PlusIcon data-icon="inline-start" />
          创建邀请码
        </Button>
      </EmptyContent>
    </Empty>
  );

  /* 筛选无果：解释范围（搜索作用于当前页）并给出清除入口。 */
  const filteredEmptyView = (
    <Empty className="border-0 max-md:items-start max-md:text-left">
      <EmptyHeader className="max-md:max-w-2xs max-md:items-start max-md:text-left">
        <EmptyTitle>当前页没有匹配的邀请码</EmptyTitle>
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
      <PageHeader
        title="邀请码"
        description="签发邀请码以控制谁能注册，并可为其预置初始能力。"
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            创建邀请码
          </Button>
        }
      />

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
          onValueChange={(value) => list.setStatus(value as InviteStatus | "all")}
          items={[
            { label: "全部状态", value: "all" },
            ...STATUS_VALUES.map((status) => ({ label: STATUS_META[status], value: status })),
          ]}
        >
          <SelectTrigger className="w-32" aria-label="筛选邀请码状态">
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
          <Switch id="invite-reveal" checked={revealCodes} onCheckedChange={setRevealCodes} />
          <Label htmlFor="invite-reveal" className="text-sm font-normal text-muted-foreground">
            显示完整码
          </Label>
        </div>
        <span className="ml-auto text-sm text-muted-foreground" aria-live="polite">
          {query.isError
            ? "列表暂不可用"
            : isFiltered
              ? `共 ${total} 个 · 本页命中 ${filtered.length} 个`
              : `共 ${total} 个邀请码`}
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
      </Toolbar>

      {query.isError ? (
        <ErrorState
          title="邀请码列表暂时无法加载"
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
                            tone={toneFor("invite", invite.status).tone}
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
                            创建 {format(new Date(invite.createdAt), "yyyy-MM-dd HH:mm")}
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
                        <Button
                          variant="ghost"
                          size="icon-lg"
                          aria-label={`复制邀请码 ${invite.code}`}
                          onClick={() => void copyText(invite.code)}
                        >
                          <CopyIcon />
                        </Button>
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
                <TableCaption className="sr-only">邀请码列表</TableCaption>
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

          {/* 空表不渲染分页控件（0 行时页码是纯噪声）。 */}
          {total > 0 ? (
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
                  <Label htmlFor="invites-rows-per-page" className="text-sm font-medium">
                    每页
                  </Label>
                  <Select
                    value={`${list.pageSize}`}
                    onValueChange={(value) => list.setPageSize(Number(value))}
                    items={[10, 20, 50].map((size) => ({ label: `${size}`, value: `${size}` }))}
                  >
                    <SelectTrigger size="sm" className="w-20" id="invites-rows-per-page">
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
          ) : null}
        </>
      )}

      <CreateInviteDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={() => void query.refetch()}
      />
      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="吊销邀请码？"
        description={
          <>
            <span className="block">
              邀请码 <span className="font-mono text-foreground">{revokeTarget?.code}</span>{" "}
              将立即失效；尚未注册的人再打开邀请链接会提示无效。
            </span>
            <span className="block">
              已用 {revokeTarget?.usedCount ?? 0} / {revokeTarget?.maxUses ?? 0} 次
              {revokeTarget?.expiresAt
                ? `；原过期时间 ${format(new Date(revokeTarget.expiresAt), "yyyy-MM-dd HH:mm")}`
                : "；不过期"}
              。已通过它注册的账户不受影响。
            </span>
            <span className="block font-medium text-foreground">吊销后无法恢复。</span>
          </>
        }
        confirmLabel="吊销邀请码"
        pending={revoke.isPending}
        onConfirm={() => {
          if (!revokeTarget) return;
          revoke.mutate(revokeTarget.id, {
            onSuccess: () => {
              toast.success("邀请码已吊销");
              setRevokeTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}

function CreateInviteDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => void;
}) {
  const createInvite = useAdminCreateInvite();
  const [values, setValues] = useState<InviteFormValues>({
    note: "",
    maxUses: 1,
    expiresAt: "",
  });
  const [grants, setGrants] = useState<string[]>([]);
  const [grantInput, setGrantInput] = useState("");
  const [grantError, setGrantError] = useState<string | null>(null);
  const [errors, setErrors] = useState<Partial<Record<keyof InviteFormValues, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const [created, setCreated] = useState<Invite | null>(null);

  /* 能力建议＝现有账户已持有能力的并集（管理员可见数据；端点缺能力目录时的可发现来源）。 */
  const accountsQuery = useAdminAccounts({ page: 1, pageSize: 50, search: "" }, open);
  const capabilitySuggestions = useMemo(() => {
    const counts = new Map<string, number>();
    for (const account of accountsQuery.data?.items ?? []) {
      for (const item of account.capabilities ?? []) {
        counts.set(item.capability, (counts.get(item.capability) ?? 0) + 1);
      }
    }
    return [...counts.entries()]
      .sort((a, b) => b[1] - a[1] || a[0].localeCompare(b[0]))
      .map(([name, count]) => ({ name, count }));
  }, [accountsQuery.data]);

  const reset = () => {
    setValues({ note: "", maxUses: 1, expiresAt: "" });
    setGrants([]);
    setGrantInput("");
    setGrantError(null);
    setErrors({});
    setServerError(null);
    setCreated(null);
  };

  const addGrant = () => {
    const candidate = grantInput.trim();
    if (!candidate) return;
    if (!CAPABILITY_PATTERN.test(candidate)) {
      setGrantError(`能力名不合法：${candidate}（小写字母开头，可含 . _ -）`);
      return;
    }
    setGrants((current) => (current.includes(candidate) ? current : [...current, candidate]));
    setGrantInput("");
    setGrantError(null);
  };

  const removeGrant = (capability: string) => {
    setGrants((current) => current.filter((item) => item !== capability));
  };

  const submit = () => {
    const parsed = inviteSchema.safeParse(values);
    if (!parsed.success) {
      const next: Partial<Record<keyof InviteFormValues, string>> = {};
      for (const issue of parsed.error.issues) {
        const key = issue.path[0] as keyof InviteFormValues;
        next[key] = issue.message;
      }
      setErrors(next);
      return;
    }
    /* 输入框里尚未「添加」的能力一并提交，避免用户以为已生效。 */
    const submittedGrants = [...grants];
    const typedGrant = grantInput.trim();
    if (typedGrant) {
      if (!CAPABILITY_PATTERN.test(typedGrant)) {
        setGrantError(`能力名不合法：${typedGrant}（小写字母开头，可含 . _ -）`);
        return;
      }
      if (!submittedGrants.includes(typedGrant)) submittedGrants.push(typedGrant);
    }
    setErrors({});
    setGrantError(null);
    setServerError(null);
    createInvite.mutate(
      {
        note: parsed.data.note.trim() || undefined,
        maxUses: parsed.data.maxUses,
        expiresAt: parsed.data.expiresAt ? new Date(parsed.data.expiresAt).toISOString() : undefined,
        grants: submittedGrants.length > 0 ? submittedGrants : undefined,
      },
      {
        onSuccess: (result) => {
          setCreated(result.invite);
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
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="sm:max-w-md">
        {created ? (
          <>
            <DialogHeader>
              <DialogTitle>邀请码已创建</DialogTitle>
              <DialogDescription>
                复制后通过安全渠道发给他人在注册页使用；也可随时在列表中再次复制。
              </DialogDescription>
            </DialogHeader>
            <Field>
              <FieldLabel htmlFor="created-invite-code">邀请码</FieldLabel>
              <InputGroup>
                <InputGroupInput
                  id="created-invite-code"
                  readOnly
                  value={created.code}
                  className="font-mono"
                />
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    aria-label="复制邀请码"
                    onClick={() => void copyText(created.code)}
                  >
                    <CopyIcon />
                    复制
                  </InputGroupButton>
                </InputGroupAddon>
              </InputGroup>
            </Field>
            <Alert>
              <TicketIcon />
              <AlertTitle>请安全送达</AlertTitle>
              <AlertDescription>该邀请码可在「邀请码」列表随时查看与复制。</AlertDescription>
            </Alert>
            <DialogFooter>
              <Button
                onClick={() => {
                  reset();
                  onOpenChange(false);
                }}
              >
                完成
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>创建邀请码</DialogTitle>
              <DialogDescription>
                默认单次使用；核销后预置能力将自动写入对方账户。
              </DialogDescription>
            </DialogHeader>
            {serverError && (
              <Alert variant="destructive">
                <AlertTitle>创建失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <Field data-invalid={errors.maxUses ? true : undefined}>
                <FieldLabel htmlFor="invite-max-uses">可用次数</FieldLabel>
                <Input
                  id="invite-max-uses"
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
                <FieldLabel htmlFor="invite-expires-at">过期时间（可选）</FieldLabel>
                <Input
                  id="invite-expires-at"
                  type="datetime-local"
                  lang="zh-CN"
                  value={values.expiresAt}
                  aria-invalid={errors.expiresAt ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({ ...current, expiresAt: event.target.value }))
                  }
                />
                <FieldDescription>留空表示不过期</FieldDescription>
                <FieldError>{errors.expiresAt}</FieldError>
              </Field>
              <Field data-invalid={grantError ? true : undefined}>
                <FieldLabel htmlFor="invite-grants">预置能力（可选）</FieldLabel>
                <div className="flex flex-col gap-2 rounded-md border p-2">
                  {grants.length > 0 ? (
                    <div className="flex flex-wrap gap-1">
                      {grants.map((capability) => {
                        const info = capabilityLabelInfo(capability);
                        return (
                          <Badge
                            key={capability}
                            variant="secondary"
                            className="gap-1 pr-1"
                            title={
                              info.known
                                ? `${info.label} · 技术标识 ${capability}`
                                : `未知能力 ${capability}`
                            }
                          >
                            <span>{info.label}</span>
                            {info.known ? (
                              <span className="font-mono text-xs text-muted-foreground">
                                {capability}
                              </span>
                            ) : (
                              <span className="text-xs text-muted-foreground">（未知能力）</span>
                            )}
                            <Button
                              type="button"
                              variant="ghost"
                              size="icon-xs"
                              aria-label={`移除 ${capability}`}
                              onClick={() => removeGrant(capability)}
                            >
                              <XIcon />
                            </Button>
                          </Badge>
                        );
                      })}
                    </div>
                  ) : (
                    <p className="text-xs text-muted-foreground">
                      尚未选择；可从下方现有能力中选择，或手动输入。
                    </p>
                  )}
                  <div className="flex gap-2">
                    <Input
                      id="invite-grants"
                      list="invite-capability-options"
                      placeholder={
                        capabilitySuggestions.length > 0 ? "选择或输入能力名" : "例如 chat.basic"
                      }
                      value={grantInput}
                      className="font-mono"
                      aria-invalid={grantError ? true : undefined}
                      onChange={(event) => {
                        setGrantInput(event.target.value);
                        setGrantError(null);
                      }}
                      onKeyDown={(event) => {
                        if (event.key === "Enter") {
                          event.preventDefault();
                          addGrant();
                        }
                      }}
                    />
                    <datalist id="invite-capability-options">
                      {capabilitySuggestions.map((suggestion) => {
                        const info = capabilityLabelInfo(suggestion.name);
                        return (
                          <option key={suggestion.name} value={suggestion.name}>
                            {info.known ? info.label : `${suggestion.name}（未知能力）`}（
                            {suggestion.count} 个账户已持有）
                          </option>
                        );
                      })}
                    </datalist>
                    <Button type="button" variant="outline" onClick={addGrant}>
                      <PlusIcon data-icon="inline-start" />
                      添加
                    </Button>
                  </div>
                  {capabilitySuggestions.length > 0 ? (
                    <div className="flex flex-wrap gap-1">
                      {capabilitySuggestions
                        .filter((suggestion) => !grants.includes(suggestion.name))
                        .slice(0, 6)
                        .map((suggestion) => {
                          const info = capabilityLabelInfo(suggestion.name);
                          return (
                            <Button
                              key={suggestion.name}
                              type="button"
                              variant="outline"
                              size="sm"
                              title={
                                info.known
                                  ? `${info.label} · 技术标识 ${suggestion.name}`
                                  : `未知能力 ${suggestion.name}`
                              }
                              onClick={() =>
                                setGrants((current) =>
                                  current.includes(suggestion.name)
                                    ? current
                                    : [...current, suggestion.name],
                                )
                              }
                            >
                              <PlusIcon data-icon="inline-start" />
                              {info.label}
                              {info.known ? (
                                <span className="font-mono text-xs text-muted-foreground">
                                  {suggestion.name}
                                </span>
                              ) : (
                                <span className="text-xs text-muted-foreground">
                                  （未知能力）
                                </span>
                              )}
                            </Button>
                          );
                        })}
                    </div>
                  ) : null}
                </div>
                <FieldDescription>
                  {accountsQuery.isPending
                    ? "正在加载现有能力…"
                    : accountsQuery.isError
                      ? "现有能力暂时无法加载，可手动输入；核销时自动写入对方账户。"
                      : capabilitySuggestions.length > 0
                        ? "从现有能力中选择，或手动输入；核销时自动写入对方账户。"
                        : "暂无现成能力可推荐，可手动输入；核销时自动写入对方账户。"}
                </FieldDescription>
                <FieldError>{grantError}</FieldError>
              </Field>
              <Field data-invalid={errors.note ? true : undefined}>
                <FieldLabel htmlFor="invite-note">备注（可选）</FieldLabel>
                <Textarea
                  id="invite-note"
                  placeholder="例如：发给市场部张三"
                  value={values.note}
                  aria-invalid={errors.note ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({ ...current, note: event.target.value }))
                  }
                />
                <FieldError>{errors.note}</FieldError>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button onClick={submit} disabled={createInvite.isPending}>
                {createInvite.isPending && <Spinner data-icon="inline-start" />}
                创建邀请码
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
