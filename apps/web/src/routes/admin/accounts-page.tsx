// FDE2E Hive web —— 管理组 · 账户管理（design §2.3 /users、§3.1/§3.2/§5；spec console-ux）
//
// 组合层：PageHeader + Toolbar + 官方 Table/Dialog/DropdownMenu/Field 族。
// 契约（既有端点）：GET /api/admin/accounts（page/pageSize/search）、POST .../ban、.../unban、
//   .../reset-initial-password、POST /api/admin/accounts（内部代开）；能力分配走 /capabilities。
//   服务端仅支持搜索 + 分页 + createdAt 倒序，故**不**渲染表头排序（design §3.2 禁客户端假排序）；
//   状态 / 注册方式筛选为**本页内**客户端筛选（口径已在页脚标注）。
// 作用域（spec console-ux「作用域切换器与真源唯一」）：本页是 admin 的全站账号治理视图（design §5.8）；
//   `GET /api/admin/accounts` 不接受作用域参数、DTO 也不含创建者字段——账户没有「我的」子集。
//   故页面固定全站并在页头显式声明，个人身份入口指向 /account，避免顶栏作用域切换在本页
//   成为无可见后果的空操作。
// 危险操作分级（§3.1）：禁用账户＝可逆确认（含影响面，无需键入）；重置密码＝type-to-confirm 用户名
//   （半可逆·吊销全部会话），结果一次性明文（仅显示一次）。
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { format } from "date-fns";
import { Link, useNavigate, useSearchParams } from "react-router";
import {
  BanIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  Columns3Icon,
  CopyIcon,
  EllipsisIcon,
  EyeIcon,
  InfoIcon,
  RefreshCcwIcon,
  SearchIcon,
  SparklesIcon,
  TriangleAlertIcon,
  UnlockIcon,
  UserPlusIcon,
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
  DropdownMenuLabel,
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import { ApiError, type AdminAccount } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useAdminAccounts,
  useAdminBanAccount,
  useAdminCreateAccount,
  useAdminResetInitialPassword,
  useAdminUnbanAccount,
  useDebouncedValue,
} from "@/lib/hooks";
import { useScope } from "@/lib/scope";
import { toneFor } from "@/lib/status";

const features = tableFeatures({ columnVisibilityFeature });

const usernameSchema = z
  .string()
  .regex(/^[a-z0-9]{3,30}$/, "用户名须为 3-30 位小写字母或数字");

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    toast.success("已复制到剪贴板");
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

const createdViaLabel: Record<string, string> = {
  open: "开放注册",
  invite: "邀请注册",
  internal: "管理员代开",
};

const kindLabel: Record<string, string> = {
  personal: "个人账号",
  sub: "子账号",
};

/** 角色枚举中文化（主视图与详情共用；未知角色归为「自定义角色」，不直出原始值）。 */
const ROLE_LABELS: Record<string, string> = {
  admin: "管理员",
  user: "普通用户",
};

function isAdminRole(role: string | null | undefined): boolean {
  return String(role ?? "")
    .split(",")
    .map((part) => part.trim())
    .includes("admin");
}

function roleLabel(role: string | null | undefined): string {
  const roles = String(role ?? "")
    .split(",")
    .map((part) => part.trim())
    .filter(Boolean);
  if (roles.length === 0) return ROLE_LABELS.user;
  const labels = roles.map((entry) => ROLE_LABELS[entry]);
  if (labels.some((label) => label === undefined)) return "自定义角色";
  return labels.join("、");
}

/** 能力数摘要（0 显示「无」；数量不是状态，保持中性文本，不用徽章）。 */
function capabilitySummary(account: AdminAccount) {
  const count = account.capabilities.length;
  if (count === 0) {
    return <span className="text-muted-foreground">无</span>;
  }
  return <span className="tabular-nums">{count} 项</span>;
}

/** 状态徽章单源（表格列、390 卡片与详情共用；account 状态语义见 lib/status）。 */
function statusBadge(account: AdminAccount) {
  const meta = account.banned
    ? toneFor("account", "banned")
    : account.mustChangePassword
      ? toneFor("account", "must-change-password")
      : toneFor("account", "active");
  return (
    <StatusBadge
      tone={meta.tone}
      label={meta.label}
      description={meta.description}
      icon={account.banned ? <BanIcon data-icon="inline-start" /> : undefined}
    />
  );
}

/** 角色不是状态也是身份语义：管理员 info、其余 neutral（不把「普通」染成成功色）。 */
function roleBadge(role: string | null | undefined) {
  return isAdminRole(role) ? (
    <StatusBadge tone="info" label="管理员" description="管理员角色，可进入管理面。" />
  ) : (
    <StatusBadge tone="neutral" label={roleLabel(role)} />
  );
}

type StatusFilter = "all" | "active" | "banned";
type ViaFilter = "all" | "open" | "invite" | "internal";

const STATUS_OPTIONS: Array<{ label: string; value: StatusFilter }> = [
  { label: "全部状态", value: "all" },
  { label: "正常", value: "active" },
  { label: "已禁用", value: "banned" },
];

const VIA_OPTIONS: Array<{ label: string; value: ViaFilter }> = [
  { label: "全部注册方式", value: "all" },
  { label: "开放注册", value: "open" },
  { label: "邀请注册", value: "invite" },
  { label: "管理员代开", value: "internal" },
];

/** 列显隐菜单的中文标签（不暴露 TanStack 内部列 id）。 */
const COLUMN_LABELS: Record<string, string> = {
  username: "账户",
  banned: "状态",
  role: "角色",
  capabilities: "能力",
  createdVia: "注册方式",
  createdAt: "创建时间",
};

/**
 * 390 视口表格策略（与邀请码页逐字一致）：受控横向滚动 + 「操作」列常驻右侧。
 * 官方 Table 自身容器（overflow-x-auto）承担横滚；此处仅给行操作列加 sticky 与不透明底
 * （group-hover 用 --row-hover 不透明令牌），并以表级 min-w 稳定空/加载/列表三态列宽。
 * 表头粘性格用 `bg-surface-header`：表头整行是半透明 `bg-muted`，粘性格再叠一层会
 * 双倍加色（亮色偏深 13 级、暗色偏亮 15 级），而 `bg-surface-card` 又与表头差 17/10 级；
 * 该令牌是「muted 叠容器面板」的不透明实采色（亮 222,225,229 / 暗 39,39,39），无接缝。
 */
const STICKY_ACTIONS_HEAD =
  "sticky right-0 border-l bg-surface-header max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-surface-header";
const STICKY_ACTIONS_CELL =
  "sticky right-0 border-l bg-surface-card group-hover:bg-row-hover max-lg:group-hover:before:to-row-hover max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-surface-card";

export function AdminAccountsPage() {
  const navigate = useNavigate();
  const isMobile = useIsMobile();
  const { scope } = useScope();
  const [searchParams, setSearchParams] = useSearchParams();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [search, setSearch] = useState(searchParams.get("search") ?? "");
  const debouncedSearch = useDebouncedValue(search, 400);
  const [statusFilter, setStatusFilter] = useState<StatusFilter>("all");
  const [viaFilter, setViaFilter] = useState<ViaFilter>("all");
  const [columnVisibility, setColumnVisibility] = useState<ColumnVisibilityState>({});

  const [createOpen, setCreateOpen] = useState(false);
  const [detailTarget, setDetailTarget] = useState<AdminAccount | null>(null);
  const [resetTarget, setResetTarget] = useState<AdminAccount | null>(null);
  const [resetPassword, setResetPassword] = useState<string | null>(null);
  const [banTarget, setBanTarget] = useState<AdminAccount | null>(null);
  const [unbanTarget, setUnbanTarget] = useState<AdminAccount | null>(null);

  useEffect(() => {
    setPage(1);
  }, [debouncedSearch, pageSize]);

  const query = useAdminAccounts({ page, pageSize, search: debouncedSearch });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  /* 本页内客户端筛选（服务端未提供状态/注册方式过滤参数）。 */
  const filtersActive = statusFilter !== "all" || viaFilter !== "all";
  const filteredItems = useMemo(
    () =>
      items.filter((account) => {
        if (statusFilter === "active" && account.banned) return false;
        if (statusFilter === "banned" && !account.banned) return false;
        if (viaFilter !== "all" && (account.createdVia ?? "") !== viaFilter) return false;
        return true;
      }),
    [items, statusFilter, viaFilter],
  );

  const unban = useAdminUnbanAccount();
  const ban = useAdminBanAccount();
  const resetPasswordMutation = useAdminResetInitialPassword();

  /* 行操作＝**一个** `⋯` 菜单（design §3.2）；表格与 390 卡片共用同一份动作。
     卡片上触发器取官方 `icon-lg`（触控目标更大），表格保持 `icon-sm`（密集档）。 */
  const renderRowActions = useCallback(
    (account: AdminAccount, size: "icon-sm" | "icon-lg" = "icon-sm") => (
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              variant="ghost"
              size={size}
              aria-label={`账户 ${account.username ?? ""} 的更多操作`}
            />
          }
        >
          <EllipsisIcon />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-52">
          <DropdownMenuGroup>
            <DropdownMenuLabel>账户</DropdownMenuLabel>
            <DropdownMenuItem onClick={() => setDetailTarget(account)}>
              <EyeIcon />
              查看详情
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => navigate(`/capabilities?accountId=${account.id}`)}>
              <SparklesIcon />
              管理能力
            </DropdownMenuItem>
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuLabel>危险操作 · 需二次确认</DropdownMenuLabel>
            {account.banned ? (
              <DropdownMenuItem onClick={() => setUnbanTarget(account)}>
                <UnlockIcon />
                解禁账户
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem variant="destructive" onClick={() => setBanTarget(account)}>
                <BanIcon />
                禁用账户
              </DropdownMenuItem>
            )}
            <DropdownMenuItem variant="destructive" onClick={() => setResetTarget(account)}>
              <RefreshCcwIcon />
              重置密码
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    ),
    [navigate, unban],
  );

  const columns = useMemo(() => {
    const columnHelper = createColumnHelper<typeof features, AdminAccount>();
    return columnHelper.columns([
      columnHelper.accessor("username", {
        header: "账户",
        enableHiding: false,
        cell: ({ row }) => (
          <div className="flex min-w-0 flex-col">
            <span className="truncate font-medium">{row.original.username}</span>
            <span className="truncate text-xs text-muted-foreground">
              {row.original.displayName}
            </span>
          </div>
        ),
      }),
      columnHelper.accessor("banned", {
        header: "状态",
        cell: ({ row }) => statusBadge(row.original),
      }),
      columnHelper.accessor("role", {
        header: "角色",
        cell: ({ row }) => roleBadge(row.original.role),
      }),
      columnHelper.display({
        id: "capabilities",
        header: "能力",
        cell: ({ row }) => capabilitySummary(row.original),
      }),
      columnHelper.accessor("createdVia", {
        header: "注册方式",
        cell: ({ row }) => (
          <span className="text-muted-foreground">
            {createdViaLabel[row.original.createdVia ?? ""] ?? "未知"}
          </span>
        ),
      }),
      columnHelper.accessor("createdAt", {
        header: "创建时间",
        cell: ({ row }) => (
          <span className="text-muted-foreground">
            {format(new Date(row.original.createdAt), "yyyy-MM-dd HH:mm")}
          </span>
        ),
      }),
      columnHelper.display({
        id: "actions",
        header: () => <div className="text-right">操作</div>,
        enableHiding: false,
        cell: ({ row }) => {
          const account = row.original;
          return <div className="flex justify-end">{renderRowActions(account)}</div>;
        },
      }),
    ]);
  }, [renderRowActions]);

  const table = useTable({
    features,
    data: filteredItems,
    columns,
    state: { columnVisibility },
    getRowId: (row) => row.id,
    onColumnVisibilityChange: setColumnVisibility,
  });

  const rows = table.getRowModel().rows;

  /* 空态（表格整行与 390 卡片分支共用同一文案与动作）。 */
  const emptyView = (
    <Empty className="border-0 max-md:items-start max-md:text-left">
      <EmptyHeader className="max-md:max-w-2xs max-md:items-start max-md:text-left">
        <EmptyTitle>
          {debouncedSearch || filtersActive ? "没有匹配的账户" : "还没有账户"}
        </EmptyTitle>
        <EmptyDescription>
          {debouncedSearch || filtersActive
            ? "换个关键词，或清除筛选。"
            : "创建第一个账户，或邀请成员注册。"}
        </EmptyDescription>
      </EmptyHeader>
      {!debouncedSearch && !filtersActive ? (
        <EmptyContent className="max-md:items-start">
          <Button size="sm" onClick={() => setCreateOpen(true)}>
            <UserPlusIcon data-icon="inline-start" />
            创建账户
          </Button>
        </EmptyContent>
      ) : null}
    </Empty>
  );

  return (
    <>
      <PageHeader
        title="账户管理"
        description="全站账号视图：管理所有账户的详情、状态、角色、能力与登录凭证。"
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <UserPlusIcon data-icon="inline-start" />
            创建账户
          </Button>
        }
      />

      {/* 作用域语义说明（design §5.8：本页 Job＝全站账号治理）。
          账号管理没有「我的」子集，故页面固定全站；此处显式声明，避免顶栏开关成为无后果的空操作。 */}
      <Alert>
        <InfoIcon />
        <AlertTitle>{scope === "all" ? "当前作用域：全站" : "本页固定为全站视图"}</AlertTitle>
        <AlertDescription>
          {scope === "all" ? (
            "顶栏作用域为「全站」，与账户管理的全站数据一致。"
          ) : (
            <>
              顶栏当前为「我的资产」；账户管理是管理员的全站治理视图，展示范围不随作用域变化。
              查看本人身份与能力请前往{" "}
              <Link to="/account" className="underline underline-offset-4">
                我的账户
              </Link>
              。
            </>
          )}
        </AlertDescription>
      </Alert>

      <Toolbar>
        <InputGroup className="max-w-xs">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            placeholder="搜索用户名 / 显示名"
            aria-label="搜索账户"
            value={search}
            onChange={(event) => {
              setSearch(event.target.value);
              setSearchParams(event.target.value ? { search: event.target.value } : {}, {
                replace: true,
              });
            }}
          />
        </InputGroup>
        <Select
          value={statusFilter}
          onValueChange={(value) => setStatusFilter(value as StatusFilter)}
          items={STATUS_OPTIONS}
        >
          <SelectTrigger size="sm" className="w-32" aria-label="按状态筛选">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {STATUS_OPTIONS.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
        <Select
          value={viaFilter}
          onValueChange={(value) => setViaFilter(value as ViaFilter)}
          items={VIA_OPTIONS}
        >
          <SelectTrigger size="sm" className="w-36" aria-label="按注册方式筛选">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              {VIA_OPTIONS.map((option) => (
                <SelectItem key={option.value} value={option.value}>
                  {option.label}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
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
          title="账户列表暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <>
          {isMobile ? (
            /* 390 断点：卡片列表（字段少、逐条卡片比横滚可读；官方 Item 行）。 */
            query.isPending && items.length === 0 ? (
              <MobileCardSkeleton />
            ) : rows.length === 0 ? (
              emptyView
            ) : (
              <MobileCardList>
                {rows.map((row) => {
                  const account = row.original;
                  return (
                    <Item role="listitem" key={row.id} variant="outline">
                      <ItemContent>
                        <ItemTitle className="font-mono">{account.username}</ItemTitle>
                        <ItemDescription>{account.displayName}</ItemDescription>
                        <div className="flex flex-wrap items-center gap-1.5">
                          {statusBadge(account)}
                          {roleBadge(account.role)}
                          <span className="text-xs text-muted-foreground">
                            {account.capabilities.length === 0
                              ? "无能力"
                              : `${account.capabilities.length} 项能力`}
                          </span>
                          <span className="text-xs text-muted-foreground">
                            {createdViaLabel[account.createdVia ?? ""] ?? "未知"}
                          </span>
                        </div>
                        <p className="text-xs text-muted-foreground">
                          创建 {format(new Date(account.createdAt), "yyyy-MM-dd HH:mm")}
                        </p>
                      </ItemContent>
                      <ItemActions>{renderRowActions(account, "icon-lg")}</ItemActions>
                    </Item>
                  );
                })}
              </MobileCardList>
            )
          ) : (
            <>
              <div className="overflow-hidden rounded-lg border">
                <Table className="min-w-2xl">
                  <TableCaption className="sr-only">全站账户列表</TableCaption>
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
                      /* 骨架逐列同形（与真实列宽节奏一致），避免整行长条与加载后列结构跳变。 */
                      <TableSkeletonRows
                        columns={columns.length}
                        widths={["w-40", "w-16", "w-20", "w-12", "w-24", "w-28", "w-8"]}
                      />
                    ) : rows.length === 0 ? (
                      <TableRow>
                        <TableCell colSpan={columns.length} className="whitespace-normal">
                          {emptyView}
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
            </>
          )}

          <div className="flex items-center justify-between px-1">
            <div className="hidden flex-1 text-sm text-muted-foreground lg:flex" aria-live="polite">
              {query.isFetching && items.length > 0 ? (
                <span className="inline-flex items-center gap-1">
                  <Spinner className="size-3" /> 刷新中
                </span>
              ) : filtersActive ? (
                `筛选后本页 ${filteredItems.length} 条 · 共 ${total} 条`
              ) : (
                `第 ${total === 0 ? 0 : (page - 1) * pageSize + 1}-${Math.min(page * pageSize, total)} 条，共 ${total} 条`
              )}
            </div>
            <div className="flex w-full items-center gap-8 lg:w-fit">
              <div className="hidden items-center gap-2 lg:flex">
                <Label htmlFor="rows-per-page" className="text-sm font-medium">
                  每页
                </Label>
                <Select
                  value={`${pageSize}`}
                  onValueChange={(value) => setPageSize(Number(value))}
                  items={[10, 20, 50].map((size) => ({ label: `${size}`, value: `${size}` }))}
                >
                  <SelectTrigger size="sm" className="w-20" id="rows-per-page">
                    <SelectValue placeholder={pageSize} />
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
                第 {page} / {pageCount} 页
              </div>
              <div className="ml-auto flex items-center gap-2 lg:ml-0">
                <Button
                  variant="outline"
                  size="icon"
                  className="hidden lg:flex"
                  onClick={() => setPage(1)}
                  disabled={page <= 1}
                >
                  <span className="sr-only">首页</span>
                  <ChevronsLeftIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon"
                  onClick={() => setPage((current) => Math.max(1, current - 1))}
                  disabled={page <= 1}
                >
                  <span className="sr-only">上一页</span>
                  <ChevronLeftIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon"
                  onClick={() => setPage((current) => Math.min(pageCount, current + 1))}
                  disabled={page >= pageCount}
                >
                  <span className="sr-only">下一页</span>
                  <ChevronRightIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon"
                  className="hidden lg:flex"
                  onClick={() => setPage(pageCount)}
                  disabled={page >= pageCount}
                >
                  <span className="sr-only">末页</span>
                  <ChevronsRightIcon />
                </Button>
              </div>
            </div>
          </div>
        </>
      )}

      <CreateAccountDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={() => void query.refetch()}
      />
      <AccountDetailDialog
        target={detailTarget}
        onOpenChange={(open) => {
          if (!open) setDetailTarget(null);
        }}
      />
      {/* 禁用账户：可逆（解禁）→ 含影响面说明＋**原因必填**的确认对话框，无需键入（design §3.1）。 */}
      <ConfirmDestructive
        open={banTarget !== null}
        onOpenChange={(open) => {
          if (!open) setBanTarget(null);
        }}
        title="禁用账户？"
        description={
          <>
            将立即吊销「{banTarget?.username}」的全部会话，被禁用账号无法登录，直至解禁。
          </>
        }
        confirmLabel="禁用账户"
        requireReason
        reasonLabel="禁用原因"
        reasonHint="必填；随审计事件记录，供后续追溯。"
        reasonPlaceholder="例如：违反使用条款 / 安全风险待查"
        pending={ban.isPending}
        onConfirm={(reason) => {
          if (!banTarget) return;
          ban.mutate(
            { id: banTarget.id, reason },
            {
              onSuccess: () => {
                toast.success(`已禁用 ${banTarget.username}`);
                setBanTarget(null);
              },
              onError: (error) => toast.error(errorMessage(error)),
            },
          );
        }}
      />
      {/* 解禁账户：可逆（可再次禁用）→ 含影响面说明的确认对话框，无需键入（design §3.1）。 */}
      <ConfirmDestructive
        open={unbanTarget !== null}
        onOpenChange={(open) => {
          if (!open) setUnbanTarget(null);
        }}
        title="解禁账户？"
        description={
          <>
            将恢复「{unbanTarget?.username}」的登录与 API 访问；此前因禁用被吊销的会话不会恢复，对方需重新登录。
          </>
        }
        confirmLabel="解禁账户"
        pending={unban.isPending}
        onConfirm={() => {
          if (!unbanTarget) return;
          unban.mutate(unbanTarget.id, {
            onSuccess: () => {
              toast.success(`已解禁 ${unbanTarget.username}`);
              setUnbanTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
      {/* 重置密码：半可逆（吊销全部会话）→ type-to-confirm 用户名（design §3.1）。 */}
      <ConfirmDestructive
        open={resetTarget !== null}
        onOpenChange={(open) => {
          if (!open) setResetTarget(null);
        }}
        title="重置密码？"
        description={
          <>
            将为账户「{resetTarget?.username}」生成新的初始密码，并吊销其全部会话；对方下次登录须修改密码。
          </>
        }
        confirmLabel="重置密码"
        confirmWord={resetTarget?.username ?? undefined}
        confirmWordHint="键入目标用户名方可确认；确认后不可撤销。"
        pending={resetPasswordMutation.isPending}
        onConfirm={() => {
          if (!resetTarget) return;
          const username = resetTarget.username ?? "";
          resetPasswordMutation.mutate(resetTarget.id, {
            onSuccess: (result) => {
              setResetPassword(result.initialPassword);
              setResetTarget(null);
              toast.success(`已重置 ${username} 的密码`);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
      <ResetPasswordResultDialog
        password={resetPassword}
        onOpenChange={(open) => {
          if (!open) setResetPassword(null);
        }}
      />
    </>
  );
}

/** 只读键值行（详情面板；语义 dl/dt/dd，非可选项行）。 */
function DetailRow({ label, children }: { label: string; children: ReactNode }) {
  return (
    <div className="flex items-start justify-between gap-4 text-sm">
      <dt className="shrink-0 text-muted-foreground">{label}</dt>
      <dd className="min-w-0 text-right font-medium break-words">{children}</dd>
    </div>
  );
}

function AccountDetailDialog({
  target,
  onOpenChange,
}: {
  target: AdminAccount | null;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={target !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>账户详情</DialogTitle>
          <DialogDescription>
            {target?.username} · {target?.displayName}
          </DialogDescription>
        </DialogHeader>
        {target ? (
          <dl className="flex flex-col gap-3">
            <DetailRow label="用户名">
              <span className="font-mono">{target.username ?? "—"}</span>
            </DetailRow>
            <DetailRow label="显示名">{target.displayName || "—"}</DetailRow>
            <DetailRow label="邮箱（系统生成）">
              <span className="font-mono">{target.email || "—"}</span>
            </DetailRow>
            <DetailRow label="类型">{kindLabel[target.kind] ?? "账号"}</DetailRow>
            <DetailRow label="角色">{roleBadge(target.role)}</DetailRow>
            <DetailRow label="注册方式">
              {createdViaLabel[target.createdVia ?? ""] ?? "未知"}
            </DetailRow>
            <DetailRow label="状态">
              <span className="flex flex-wrap items-center justify-end gap-1.5">
                {statusBadge(target)}
                {target.banned && target.banReason ? (
                  <span className="text-xs font-normal text-muted-foreground">
                    {target.banReason}
                  </span>
                ) : null}
              </span>
            </DetailRow>
            <DetailRow label="创建时间">
              {format(new Date(target.createdAt), "yyyy-MM-dd HH:mm")}
            </DetailRow>
            <DetailRow label="能力">
              {target.capabilities.length === 0 ? (
                "无"
              ) : (
                <span className="flex flex-wrap justify-end gap-1">
                  {target.capabilities.map((capability) => (
                    <Badge key={capability.capability} variant="outline" className="font-mono">
                      {capability.capability}
                    </Badge>
                  ))}
                </span>
              )}
            </DetailRow>
          </dl>
        ) : null}
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            关闭
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** 重置结果：一次性明文（仅显示一次）+ 复制（design §5 一次性明文规范）。 */
function ResetPasswordResultDialog({
  password,
  onOpenChange,
}: {
  password: string | null;
  onOpenChange: (open: boolean) => void;
}) {
  return (
    <Dialog open={password !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>新的初始密码</DialogTitle>
          <DialogDescription>
            仅显示一次；关闭后无法再次查看，请复制并通过安全渠道送达。对方首次登录须修改密码。
          </DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel htmlFor="reset-initial-password">初始密码</FieldLabel>
          <InputGroup>
            <InputGroupInput
              id="reset-initial-password"
              readOnly
              value={password ?? ""}
              className="font-mono"
            />
            <InputGroupAddon align="inline-end">
              <InputGroupButton
                aria-label="复制初始密码"
                onClick={() => void copyText(password ?? "")}
              >
                <CopyIcon />
                复制
              </InputGroupButton>
            </InputGroupAddon>
          </InputGroup>
        </Field>
        <Alert>
          <TriangleAlertIcon />
          <AlertTitle>仅显示一次</AlertTitle>
          <AlertDescription>关闭本窗口后将无法再次查看该密码。</AlertDescription>
        </Alert>
        <DialogFooter>
          <Button onClick={() => onOpenChange(false)}>完成</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

/** 内部开号（design §3.3）：初始密码一次性展示 + 复制。 */
function CreateAccountDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => void;
}) {
  const createAccount = useAdminCreateAccount();
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);
  const [created, setCreated] = useState<{ username: string; password: string } | null>(null);

  const reset = () => {
    setUsername("");
    setDisplayName("");
    setFieldError(null);
    setServerError(null);
    setCreated(null);
  };

  const submit = () => {
    const parsed = usernameSchema.safeParse(username.trim().toLowerCase());
    if (!parsed.success) {
      setFieldError(parsed.error.issues[0]?.message ?? "用户名不合法");
      return;
    }
    setFieldError(null);
    setServerError(null);
    createAccount.mutate(
      {
        username: parsed.data,
        displayName: displayName.trim() || undefined,
      },
      {
        onSuccess: (result) => {
          setCreated({
            username: result.account.username ?? parsed.data,
            password: result.initialPassword,
          });
          onCreated();
        },
        onError: (error) => {
          if (error instanceof ApiError && error.code === "E_USERNAME_TAKEN") {
            setFieldError(error.message);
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
              <DialogTitle>账户已创建</DialogTitle>
              <DialogDescription>
                以下初始密码只显示一次，请立即复制并通过安全渠道发给对方；对方首次登录须修改密码。
              </DialogDescription>
            </DialogHeader>
            <FieldGroup className="gap-2">
              <Field>
                <FieldLabel htmlFor="created-username">用户名</FieldLabel>
                <Input id="created-username" readOnly value={created.username} className="font-mono" />
              </Field>
              <Field>
                <FieldLabel htmlFor="created-password">初始密码</FieldLabel>
                <InputGroup>
                  <InputGroupInput
                    id="created-password"
                    readOnly
                    value={created.password}
                    className="font-mono"
                  />
                  <InputGroupAddon align="inline-end">
                    <InputGroupButton
                      aria-label="复制初始密码"
                      onClick={() => void copyText(created.password)}
                    >
                      <CopyIcon />
                      复制
                    </InputGroupButton>
                  </InputGroupAddon>
                </InputGroup>
              </Field>
            </FieldGroup>
            <Alert>
              <TriangleAlertIcon />
              <AlertTitle>仅显示一次</AlertTitle>
              <AlertDescription>关闭本窗口后将无法再次查看该密码。</AlertDescription>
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
              <DialogTitle>创建账户</DialogTitle>
              <DialogDescription>
                系统将生成一次性初始密码；对方首次登录将被强制修改密码。
              </DialogDescription>
            </DialogHeader>
            {serverError && (
              <Alert variant="destructive">
                <AlertTitle>创建失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <Field data-invalid={fieldError ? true : undefined}>
                <FieldLabel htmlFor="create-username">用户名</FieldLabel>
                <Input
                  id="create-username"
                  placeholder="例如 zhangsan"
                  value={username}
                  aria-invalid={fieldError ? true : undefined}
                  onChange={(event) => setUsername(event.target.value)}
                />
                <FieldError>{fieldError}</FieldError>
              </Field>
              <Field>
                <FieldLabel htmlFor="create-display-name">显示名</FieldLabel>
                <Input
                  id="create-display-name"
                  placeholder="可选，默认为用户名"
                  value={displayName}
                  onChange={(event) => setDisplayName(event.target.value)}
                />
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button onClick={submit} disabled={createAccount.isPending}>
                {createAccount.isPending && <Spinner data-icon="inline-start" />}
                创建账户
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
