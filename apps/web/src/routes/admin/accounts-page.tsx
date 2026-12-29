// FDE2E Hive web —— 员工管理 · 员工列表（/users；hive-account-domains employee-management）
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
// 危险操作分级（§3.1）：禁用员工＝可逆确认（含影响面，无需键入）；重置密码＝type-to-confirm 用户名
//   （半可逆·吊销全部会话），结果一次性明文（仅显示一次）。
import { useCallback, useEffect, useMemo, useState, type ReactNode } from "react";
import { useNavigate, useSearchParams } from "react-router";
import {
  BanIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  Columns3Icon,
  EllipsisIcon,
  EyeIcon,
  InfoIcon,
  RefreshCcwIcon,
  SearchIcon,
  ShieldCheckIcon,
  SparklesIcon,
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
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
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
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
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
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import {
  Sheet,
  SheetContent,
  SheetDescription,
  SheetFooter,
  SheetHeader,
  SheetTitle,
} from "@/components/ui/sheet";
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
import { formatDateTime } from "@/lib/format";
import {
  useAdminAccountDetail,
  useAdminAccounts,
  useAdminBanAccount,
  useAdminCreateAccount,
  useAdminResetInitialPassword,
  useAdminSetAccountRole,
  useAdminUnbanAccount,
  useDebouncedValue,
} from "@/lib/hooks";
import { useScope } from "@/lib/scope";
import { toneFor } from "@/lib/status";
import { AccountEmailIdentitySection } from "@/routes/admin/account-email-identities";

const features = tableFeatures({ columnVisibilityFeature });

const usernameSchema = z
  .string()
  .regex(/^[a-z0-9]{3,30}$/, "用户名须为 3-30 位小写字母或数字");

const createdViaLabel: Record<string, string> = {
  open: "开放注册",
  invite: "邀请注册",
  internal: "管理员代开",
};

/** 主体类型（actor_kind）与 realm 人话映射；不直出英文枚举。 */
const actorKindLabel: Record<string, string> = {
  human: "人类",
  agent: "AI 员工",
};
const realmLabel: Record<string, string> = {
  internal: "内部",
  external: "外部",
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
type ActorKindFilter = "all" | "human" | "agent";

const STATUS_OPTIONS: Array<{ label: string; value: StatusFilter }> = [
  { label: "全部状态", value: "all" },
  { label: "正常", value: "active" },
  { label: "已禁用", value: "banned" },
];

const ACTOR_KIND_OPTIONS: Array<{ label: string; value: ActorKindFilter }> = [
  { label: "全部主体", value: "all" },
  { label: "人类", value: "human" },
  { label: "AI 员工", value: "agent" },
];

/** 列显隐菜单的中文标签（不暴露 TanStack 内部列 id）。 */
const COLUMN_LABELS: Record<string, string> = {
  username: "员工",
  banned: "状态",
  role: "角色",
  capabilities: "能力",
  createdVia: "注册方式",
  createdAt: "创建时间",
};

/**
 * 390 视口表格策略（与邀请注册页逐字一致）：受控横向滚动 + 「操作」列常驻右侧。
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
  const [actorKindFilter, setActorKindFilter] = useState<ActorKindFilter>("all");
  const [columnVisibility, setColumnVisibility] = useState<ColumnVisibilityState>({});

  const [createOpen, setCreateOpen] = useState(false);
  const [detailTarget, setDetailTarget] = useState<AdminAccount | null>(null);
  const [roleTarget, setRoleTarget] = useState<AdminAccount | null>(null);
  const [roleValue, setRoleValue] = useState<"admin" | "user">("user");
  const [roleError, setRoleError] = useState<string | null>(null);
  const [resetTarget, setResetTarget] = useState<AdminAccount | null>(null);
  const [resetPassword, setResetPassword] = useState<string | null>(null);
  const [banTarget, setBanTarget] = useState<AdminAccount | null>(null);
  const [unbanTarget, setUnbanTarget] = useState<AdminAccount | null>(null);

  useEffect(() => {
    setPage(1);
  }, [debouncedSearch, pageSize, statusFilter, actorKindFilter]);

  const query = useAdminAccounts({
    page,
    pageSize,
    search: debouncedSearch,
    status: statusFilter === "all" ? undefined : statusFilter,
    actorKind: actorKindFilter === "all" ? undefined : actorKindFilter,
  });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const filteredItems = items;
  const filtersActive = statusFilter !== "all" || actorKindFilter !== "all";

  const unban = useAdminUnbanAccount();
  const ban = useAdminBanAccount();
  const resetPasswordMutation = useAdminResetInitialPassword();
  const setRoleMutation = useAdminSetAccountRole();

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
              aria-label={`员工 ${account.username ?? ""} 的更多操作`}
            className="max-md:size-11 pointer-coarse:size-11" />
          }
        >
          <EllipsisIcon />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-52">
          <DropdownMenuGroup>
            <DropdownMenuLabel>员工</DropdownMenuLabel>
            <DropdownMenuItem onClick={() => setDetailTarget(account)}>
              <EyeIcon />
              查看详情
            </DropdownMenuItem>
            <DropdownMenuItem onClick={() => navigate(`/capabilities?accountId=${account.id}`)}>
              <SparklesIcon />
              管理能力
            </DropdownMenuItem>
            {/* 角色变更仅 internal human 可用；外部账号与 AI 员工不显示入口。 */}
            {account.actorKind === "human" && account.realm !== "external" ? (
              <DropdownMenuItem
                onClick={() => {
                  setRoleTarget(account);
                  setRoleValue(isAdminRole(account.role) ? "admin" : "user");
                  setRoleError(null);
                }}
              >
                <ShieldCheckIcon />
                更改角色
              </DropdownMenuItem>
            ) : null}
          </DropdownMenuGroup>
          <DropdownMenuSeparator />
          <DropdownMenuGroup>
            <DropdownMenuLabel>需二次确认</DropdownMenuLabel>
            {account.banned ? (
              <DropdownMenuItem onClick={() => setUnbanTarget(account)}>
                <UnlockIcon />
                解禁员工
              </DropdownMenuItem>
            ) : (
              <DropdownMenuItem variant="destructive" onClick={() => setBanTarget(account)}>
                <BanIcon />
                禁用员工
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
        header: "员工",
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
          <span className="text-muted-foreground">{formatDateTime(row.original.createdAt)}</span>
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
          {debouncedSearch || filtersActive ? "没有匹配的员工" : "还没有员工"}
        </EmptyTitle>
        <EmptyDescription>
          {debouncedSearch || filtersActive ? "换个关键词，或清除筛选。" : "创建第一位员工。"}
        </EmptyDescription>
      </EmptyHeader>
      {!debouncedSearch && !filtersActive ? (
        <EmptyContent className="max-md:items-start">
          <Button size="sm" onClick={() => setCreateOpen(true)} className="max-md:h-11 pointer-coarse:h-11" >
            <UserPlusIcon data-icon="inline-start" />
            创建员工
          </Button>
        </EmptyContent>
      ) : null}
    </Empty>
  );

  /* 页头区：标题/主操作 + 作用域语义说明（同属页面头语境，随骨架 header 槽位渲染）。 */
  const header = (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="员工列表"

        actions={
          <Button onClick={() => setCreateOpen(true)} className="max-md:h-11 pointer-coarse:h-11" >
            <UserPlusIcon data-icon="inline-start" />
            创建员工
          </Button>
        }
      />

      {/* 作用域语义说明（员工列表固定全站视图）。
          账号管理没有「我的」子集，故页面固定全站；此处显式声明，避免顶栏开关成为无后果的空操作。 */}
      <Alert>
        <InfoIcon />
        <AlertTitle>{scope === "all" ? "当前作用域：全站" : "本页固定为全站视图"}</AlertTitle>
        <AlertDescription>
          {scope === "all" ? (
            "顶栏作用域为「全站」，与员工列表的全站数据一致。"
          ) : (
            <>
              顶栏当前为「我的资产」；员工列表是管理员的全站治理视图，展示范围不随作用域变化。
            </>
          )}
        </AlertDescription>
      </Alert>
    </div>
  );

  const toolbar = (
    <Toolbar>
      <InputGroup className="max-w-xs">
        <InputGroupAddon>
          <SearchIcon />
        </InputGroupAddon>
        <InputGroupInput
          placeholder="搜索用户名 / 显示名"
          aria-label="搜索员工"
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
        <SelectTrigger
          size="sm"
          className="w-32 max-md:min-h-11 pointer-coarse:min-h-11"
          aria-label="按状态筛选"
        >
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
        value={actorKindFilter}
        onValueChange={(value) => setActorKindFilter(value as ActorKindFilter)}
        items={ACTOR_KIND_OPTIONS}
      >
        <SelectTrigger
          size="sm"
          className="w-36 max-md:min-h-11 pointer-coarse:min-h-11"
          aria-label="按主体类型筛选"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {ACTOR_KIND_OPTIONS.map((option) => (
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
          <DropdownMenuTrigger render={<Button variant="outline" size="sm" className="max-md:h-11 pointer-coarse:h-11" />}>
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
  );

  /* 分页（footer 槽位；空列表由 ListPageLayout 统一隐藏分页）。 */
  const pagination = (
    <div className="flex items-center justify-between px-1">
      <div className="hidden flex-1 text-sm text-muted-foreground lg:flex" aria-live="polite">
        {query.isFetching && items.length > 0 ? (
          <span className="inline-flex items-center gap-1">
            <Spinner className="size-3" /> 刷新中
          </span>
        ) : filtersActive ? (
          `筛选结果共 ${total} 条`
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
            <SelectTrigger size="sm" className="max-md:min-h-11 pointer-coarse:min-h-11 w-20" id="rows-per-page">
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
            className="max-md:size-11 pointer-coarse:size-11 hidden lg:flex"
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
            disabled={page <= 1} className="max-md:size-11 pointer-coarse:size-11" >
            <span className="sr-only">上一页</span>
            <ChevronLeftIcon />
          </Button>
          <Button
            variant="outline"
            size="icon"
            onClick={() => setPage((current) => Math.min(pageCount, current + 1))}
            disabled={page >= pageCount} className="max-md:size-11 pointer-coarse:size-11" >
            <span className="sr-only">下一页</span>
            <ChevronRightIcon />
          </Button>
          <Button
            variant="outline"
            size="icon"
            className="max-md:size-11 pointer-coarse:size-11 hidden lg:flex"
            onClick={() => setPage(pageCount)}
            disabled={page >= pageCount}
          >
            <span className="sr-only">末页</span>
            <ChevronsRightIcon />
          </Button>
        </div>
      </div>
    </div>
  );

  return (
    <>
      <ListPageLayout
        header={header}
        toolbar={toolbar}
        isEmpty={total === 0}
        footer={pagination}
      >
        {query.isError ? (
          <ErrorState
            title="员工列表暂时无法加载"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : isMobile ? (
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
                        创建 {formatDateTime(account.createdAt)}
                      </p>
                    </ItemContent>
                    <ItemActions>{renderRowActions(account, "icon-lg")}</ItemActions>
                  </Item>
                );
              })}
            </MobileCardList>
          )
        ) : (
          <div className="overflow-hidden rounded-lg border">
            <Table className="min-w-2xl">
              <TableCaption className="sr-only">全站员工列表</TableCaption>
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
        )}

      </ListPageLayout>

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
      <Dialog
        open={roleTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setRoleTarget(null);
            setRoleError(null);
          }
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>更改「{roleTarget?.username}」的角色</DialogTitle>
            <DialogDescription>
              管理员可进入管理端；普通用户仅可使用 FDE2E 账号与应用。
            </DialogDescription>
          </DialogHeader>
          <Field>
            <FieldLabel>角色</FieldLabel>
            <Select
              value={roleValue}
              onValueChange={(value) => setRoleValue(value === "admin" ? "admin" : "user")}
              items={[
                { value: "user", label: ROLE_LABELS.user },
                { value: "admin", label: ROLE_LABELS.admin },
              ]}
            >
              <SelectTrigger aria-label="选择角色" className="max-md:min-h-11 pointer-coarse:min-h-11 w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="user">{ROLE_LABELS.user}</SelectItem>
                  <SelectItem value="admin">{ROLE_LABELS.admin}</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          {roleError ? <FieldError>{roleError}</FieldError> : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setRoleTarget(null)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button
              disabled={setRoleMutation.isPending}
              onClick={() => {

                if (!roleTarget) return;
                setRoleMutation.mutate(
                  { id: roleTarget.id, role: roleValue },
                  {
                    onSuccess: () => {
                      toast.success("角色已更新");
                      setRoleTarget(null);
                      setRoleError(null);
                      void query.refetch();
                    },
                    onError: (error) => setRoleError(errorMessage(error)),
                  },
                );
              }} className="max-md:h-11 pointer-coarse:h-11" >
              {setRoleMutation.isPending ? "保存中…" : "保存角色"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
      {/* 禁用员工：可逆（解禁）→ 含影响面说明＋**原因必填**的确认对话框，无需键入（design §3.1）。 */}
      <ConfirmDestructive
        open={banTarget !== null}
        onOpenChange={(open) => {
          if (!open) setBanTarget(null);
        }}
        title="禁用员工？"
        description={
          <>
            将立即吊销「{banTarget?.username}」的全部会话，被禁用员工无法登录，直至解禁。
          </>
        }
        confirmLabel="禁用员工"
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
      {/* 解禁员工：可逆（可再次禁用）→ 含影响面说明的确认对话框，无需键入（design §3.1）。 */}
      <ConfirmDestructive
        open={unbanTarget !== null}
        onOpenChange={(open) => {
          if (!open) setUnbanTarget(null);
        }}
        title="解禁员工？"
        description={
          <>
            将恢复「{unbanTarget?.username}」的登录与 API 访问；此前因禁用被吊销的会话不会恢复，对方需重新登录。
          </>
        }
        confirmLabel="解禁员工"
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
            将为员工「{resetTarget?.username}」生成新的初始密码，并吊销其全部会话；对方下次登录须修改密码。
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
  const detail = useAdminAccountDetail(target?.id ?? null);
  const account = detail.data?.account ?? target;
  const effective = detail.data?.effectiveCapabilities ?? [];
  return (
    <Sheet open={target !== null} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="w-full sm:max-w-lg">
        <SheetHeader>
          <SheetTitle>员工详情</SheetTitle>
          <SheetDescription>
            {account?.username} · {account?.displayName}
          </SheetDescription>
        </SheetHeader>
        {target ? (
          <div className="flex min-h-0 flex-1 flex-col gap-6 overflow-y-auto px-4 pb-4">
            {detail.isPending ? (
              <Skeleton className="h-40 w-full" />
            ) : detail.isError ? (
              <ErrorState
                title="员工详情暂时无法加载"
                message={errorMessage(detail.error)}
                onRetry={() => void detail.refetch()}
              />
            ) : account ? (
              <>
                <dl className="flex flex-col gap-3">
                  <DetailRow label="用户名">
                    <span className="font-mono">{account.username ?? "—"}</span>
                  </DetailRow>
                  <DetailRow label="显示名">{account.displayName || "—"}</DetailRow>
                  <DetailRow label="账号归属">
                    {account.realm ? (realmLabel[account.realm] ?? "未知") : "—"}
                  </DetailRow>
                  <DetailRow label="主体类型">
                    {account.actorKind ? (actorKindLabel[account.actorKind] ?? "未知") : "—"}
                  </DetailRow>
                  {account.contactName ? (
                    <DetailRow label="联系人">{account.contactName}</DetailRow>
                  ) : null}
                  {account.contactEmail ? (
                    <DetailRow label="联系邮箱">
                      <span className="font-mono">{account.contactEmail}</span>
                    </DetailRow>
                  ) : null}
                  {account.contactPhone ? (
                    <DetailRow label="联系电话">{account.contactPhone}</DetailRow>
                  ) : null}
                  <DetailRow label="角色">{roleBadge(account.role)}</DetailRow>
                  <DetailRow label="注册方式">
                    {createdViaLabel[account.createdVia ?? ""] ?? "未知"}
                  </DetailRow>
                  <DetailRow label="状态">
                    <span className="flex flex-wrap items-center justify-end gap-1.5">
                      {statusBadge(account)}
                      {account.banned && account.banReason ? (
                        <span className="text-xs font-normal text-muted-foreground">
                          {account.banReason}
                        </span>
                      ) : null}
                    </span>
                  </DetailRow>
                  <DetailRow label="创建时间">{formatDateTime(account.createdAt)}</DetailRow>
                  <DetailRow label="直接能力">
                    {account.capabilities.length === 0 ? (
                      "无"
                    ) : (
                      <span className="flex flex-wrap justify-end gap-1">
                        {account.capabilities.map((capability) => (
                          <Badge key={capability.capability} variant="outline" className="font-mono">
                            {capability.capability}
                          </Badge>
                        ))}
                      </span>
                    )}
                  </DetailRow>
                  <DetailRow label="有效能力">
                    {effective.length === 0 ? (
                      "无"
                    ) : (
                      <span className="flex flex-wrap justify-end gap-1">
                        {effective.map((capability) => (
                          <Badge key={capability.capability} variant="outline">
                            {capability.name ?? capability.capability}
                          </Badge>
                        ))}
                      </span>
                    )}
                  </DetailRow>
                </dl>
                <Separator />
                {/* 邮箱身份管理（change feat-hive-email-identity 任务 3.3）：
                    与员工事实同处一个详情面，避免为「加/停邮箱」另开页面。 */}
                <AccountEmailIdentitySection accountId={account.id} />
              </>
            ) : null}
          </div>
        ) : null}
        <SheetFooter className="flex-row justify-end border-t">
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => onOpenChange(false)}
          >
            关闭
          </Button>
        </SheetFooter>
      </SheetContent>
    </Sheet>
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
    <OneTimeSecretDialog
      open={password !== null}
      onOpenChange={onOpenChange}
      title="新的初始密码"
      description="仅显示一次；关闭后无法再次查看，请复制并通过安全渠道送达。对方首次登录须修改密码。"
      fields={password !== null ? [{ label: "初始密码", value: password }] : []}
      note="关闭本窗口后将无法再次查看该密码。"
    />
  );
}

/** 内部开号（design §3.3）：支持 realm/actorKind/联系方式，初始密码一次性展示 + 复制。 */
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
  const [realm, setRealm] = useState<"internal" | "external">("internal");
  const [actorKind, setActorKind] = useState<"human" | "agent">("human");
  const [contactName, setContactName] = useState("");
  const [contactEmail, setContactEmail] = useState("");
  const [contactPhone, setContactPhone] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);
  const [created, setCreated] = useState<{ username: string; password: string } | null>(null);

  const reset = () => {
    setUsername("");
    setDisplayName("");
    setRealm("internal");
    setActorKind("human");
    setContactName("");
    setContactEmail("");
    setContactPhone("");
    setFieldError(null);
    setServerError(null);
    setCreated(null);
  };

  const isAgent = actorKind === "agent";
  const effectiveRealm = isAgent ? "internal" : realm;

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
        realm: effectiveRealm,
        actorKind,
        ...(isAgent
          ? {}
          : {
              contactName: contactName.trim() || undefined,
              contactEmail: contactEmail.trim() || undefined,
              contactPhone: contactPhone.trim() || undefined,
            }),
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
    <>
      <Dialog
        open={open && created === null}
        onOpenChange={(next) => {
          if (!next) reset();
          onOpenChange(next);
        }}
      >
        <DialogContent className="sm:max-w-md">
          <DialogHeader>
            <DialogTitle>创建员工</DialogTitle>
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
            <Field>
              <FieldLabel>主体类型</FieldLabel>
              <Select
                value={actorKind}
                onValueChange={(value) => setActorKind(value === "agent" ? "agent" : "human")}
                items={[
                  { value: "human", label: "人类" },
                  { value: "agent", label: "AI 员工" },
                ]}
              >
                <SelectTrigger aria-label="选择主体类型" className="max-md:min-h-11 pointer-coarse:min-h-11 w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="human">人类</SelectItem>
                    <SelectItem value="agent">AI 员工</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel>账号归属</FieldLabel>
              <Select
                value={effectiveRealm}
                onValueChange={(value) => setRealm(value === "external" ? "external" : "internal")}
                items={[
                  { value: "internal", label: "内部" },
                  { value: "external", label: "外部" },
                ]}
              >
                <SelectTrigger
                  aria-label="选择账号归属"
                  className="max-md:min-h-11 pointer-coarse:min-h-11 w-full"
                  disabled={isAgent}
                >
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="internal">内部</SelectItem>
                    <SelectItem value="external">外部</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
              {isAgent ? (
                <FieldDescription>AI 员工固定为内部账号。</FieldDescription>
              ) : null}
            </Field>
            {!isAgent ? (
              <>
                <Field>
                  <FieldLabel htmlFor="create-contact-name">联系人姓名（可选）</FieldLabel>
                  <Input
                    id="create-contact-name"
                    value={contactName}
                    placeholder="例如 张三"
                    onChange={(event) => setContactName(event.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="create-contact-email">联系邮箱（可选）</FieldLabel>
                  <Input
                    id="create-contact-email"
                    type="email"
                    value={contactEmail}
                    placeholder="name@example.com"
                    onChange={(event) => setContactEmail(event.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="create-contact-phone">联系电话（可选）</FieldLabel>
                  <Input
                    id="create-contact-phone"
                    value={contactPhone}
                    placeholder="例如 13800000000"
                    onChange={(event) => setContactPhone(event.target.value)}
                  />
                </Field>
              </>
            ) : null}
          </FieldGroup>
          <DialogFooter>
            <Button variant="outline" onClick={() => onOpenChange(false)} className="max-md:h-11 pointer-coarse:h-11" >
              取消
            </Button>
            <Button onClick={submit} disabled={createAccount.isPending} className="max-md:h-11 pointer-coarse:h-11">
              {createAccount.isPending && <Spinner data-icon="inline-start" />}
              创建员工
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      {/* 创建结果：一次性明文（仅显示一次）+ 复制（design §5 一次性明文规范）。 */}
      <OneTimeSecretDialog
        open={created !== null}
        onOpenChange={(next) => {
          if (!next) {
            reset();
            onOpenChange(false);
          }
        }}
        title="员工已创建"
        description="以下初始密码只显示一次，请立即复制并通过安全渠道发给对方；对方首次登录须修改密码。"
        fields={
          created
            ? [
                { label: "用户名", value: created.username },
                { label: "初始密码", value: created.password },
              ]
            : []
        }
        note="关闭本窗口后将无法再次查看该密码。"
      />
    </>
  );
}
