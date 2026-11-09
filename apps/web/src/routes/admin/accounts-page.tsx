// FDE2E Hive web —— 管理台 · 账户管理（官方 dashboard-01 的 data-table 模式）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/dashboard-01.json
//   （components/data-table.tsx 的 Table/Toolbar/Columns 下拉/分页脚 模式）
// 机械适配：import 路径改本仓别名；IconPlaceholder → lucide 单色（直接 import）。
// 业务接线（允许的组合层）：TanStack Table 9（服务端分页/搜索）→ /api/admin/accounts；
//   行操作＝禁用/解禁（ban/unban）、重置初始密码（一次性密码 Dialog + 复制）、管理能力；
//   开账号（内部注册）＝一次性初始密码只展示一次（design §3.3、spec「管理员代开账号」）。
//   官方 class/结构/状态语义逐字保留（toolbar/footer/table 三件套）。
import { useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import { useNavigate, useSearchParams } from "react-router";
import {
  BanIcon,
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  Columns3Icon,
  CopyIcon,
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
  DropdownMenuSeparator,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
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

/**
 * 390 视口表格策略（与 invites 页逐字一致）：受控横向滚动 + 「操作」列常驻右侧。
 * 官方 Table 自身容器（overflow-x-auto）承担横滚；此处仅给行操作列加 sticky 与不透明底
 * （group-hover 用 --row-hover 不透明令牌，避免中间宽度下被覆盖列透出），并以表级 min-w
 * 稳定空/加载/列表三态列宽；页面级不横溢。
 * 可横滚视口（<lg 的平板/手机窗宽，此时 min-w-2xl 溢出）在 sticky 列左缘加一段指向列底色的渐隐，
 * 让被覆盖列的残字/徽章尾缘读成「还有内容」，而不是硬切的裁切痕迹。
 */
const STICKY_ACTIONS_HEAD =
  "sticky right-0 border-l bg-muted max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-muted";
const STICKY_ACTIONS_CELL =
  "sticky right-0 border-l bg-background group-hover:bg-row-hover max-lg:group-hover:before:to-row-hover max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-background";

/** 列显隐菜单的中文标签（与表头文案同源；不暴露 TanStack 内部列 id）。 */
const COLUMN_LABELS: Record<string, string> = {
  username: "账户",
  banned: "状态",
  createdVia: "注册方式",
  capabilities: "能力",
  createdAt: "创建时间",
};

export function AdminAccountsPage() {
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [search, setSearch] = useState(searchParams.get("search") ?? "");
  const debouncedSearch = useDebouncedValue(search, 400);
  const [columnVisibility, setColumnVisibility] = useState<ColumnVisibilityState>({});

  const [createOpen, setCreateOpen] = useState(false);
  const [resetTarget, setResetTarget] = useState<AdminAccount | null>(null);
  const [banTarget, setBanTarget] = useState<AdminAccount | null>(null);

  useEffect(() => {
    setPage(1);
  }, [debouncedSearch, pageSize]);

  const query = useAdminAccounts({ page, pageSize, search: debouncedSearch });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  const unban = useAdminUnbanAccount();

  const columns = useMemo(
    () => {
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
          cell: ({ row }) =>
            row.original.banned ? (
              <Badge variant="destructive">
                <BanIcon data-icon="inline-start" />
                已禁用
              </Badge>
            ) : (
              <Badge variant="secondary">正常</Badge>
            ),
        }),
        columnHelper.accessor("createdVia", {
          header: "注册方式",
          cell: ({ row }) => (
            <Badge variant="outline">
              {createdViaLabel[row.original.createdVia ?? ""] ?? "未知"}
            </Badge>
          ),
        }),
        columnHelper.display({
          id: "capabilities",
          header: "能力",
          cell: ({ row }) =>
            row.original.capabilities.length === 0 ? (
              <span className="text-muted-foreground">-</span>
            ) : (
              <div className="flex flex-wrap gap-1">
                {row.original.capabilities.slice(0, 2).map((capability) => (
                  <Badge key={capability.capability} variant="outline" className="font-mono">
                    {capability.capability}
                  </Badge>
                ))}
                {row.original.capabilities.length > 2 && (
                  <Badge variant="outline">+{row.original.capabilities.length - 2}</Badge>
                )}
              </div>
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
            return (
              <div className="flex justify-end">
                <DropdownMenu>
                  <DropdownMenuTrigger
                    render={<Button variant="ghost" size="icon-sm" aria-label="行操作" />}
                  >
                    <ChevronDownIcon />
                  </DropdownMenuTrigger>
                  <DropdownMenuContent align="end" className="w-44">
                    <DropdownMenuGroup>
                      {account.banned ? (
                        <DropdownMenuItem
                          onClick={() => {
                            unban.mutate(account.id, {
                              onSuccess: () => toast.success(`已解禁 ${account.username}`),
                              onError: (error) => toast.error(errorMessage(error)),
                            });
                          }}
                        >
                          <UnlockIcon />
                          解禁账号
                        </DropdownMenuItem>
                      ) : (
                        <DropdownMenuItem
                          variant="destructive"
                          onClick={() => {
                            setBanTarget(account);
                          }}
                        >
                          <BanIcon />
                          禁用账号
                        </DropdownMenuItem>
                      )}
                      <DropdownMenuItem
                        onClick={() => {
                          setResetTarget(account);
                        }}
                      >
                        <RefreshCcwIcon />
                        重置初始密码
                      </DropdownMenuItem>
                    </DropdownMenuGroup>
                    <DropdownMenuSeparator />
                    <DropdownMenuGroup>
                      <DropdownMenuItem
                        onClick={() => {
                          navigate(`/admin/capabilities?accountId=${account.id}`);
                        }}
                      >
                        <SparklesIcon />
                        管理能力
                      </DropdownMenuItem>
                    </DropdownMenuGroup>
                  </DropdownMenuContent>
                </DropdownMenu>
              </div>
            );
          },
        }),
      ]);
    },
    [navigate, unban],
  );

  const table = useTable({
    features,
    data: items,
    columns,
    state: { columnVisibility },
    getRowId: (row) => row.id,
    onColumnVisibilityChange: setColumnVisibility,
  });

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="cn-font-heading text-lg font-semibold">账户管理</h1>
          <p className="text-sm text-muted-foreground">
            {query.isError ? "列表暂不可用" : `共 ${total} 个账户`}
          </p>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <UserPlusIcon data-icon="inline-start" />
          开账号
        </Button>
      </div>

      <div className="flex items-center gap-2">
        <InputGroup className="max-w-xs">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            placeholder="搜索用户名 / 显示名 / 邮箱"
            value={search}
            onChange={(event) => {
              setSearch(event.target.value);
              setSearchParams(event.target.value ? { search: event.target.value } : {}, {
                replace: true,
              });
            }}
          />
        </InputGroup>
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

      {query.isError && (
        <Alert variant="destructive">
          <AlertTitle>账户列表加载失败</AlertTitle>
          <AlertDescription>
            {errorMessage(query.error)}
            <Button
              variant="outline"
              size="sm"
              className="ml-2"
              onClick={() => void query.refetch()}
            >
              重试
            </Button>
          </AlertDescription>
        </Alert>
      )}

      {!query.isError && (
        <>
          <p className="text-xs text-muted-foreground md:hidden">
            左右滑动查看全部列（「操作」固定在右侧）
          </p>

          <div className="overflow-hidden rounded-lg border">
            <Table className="min-w-2xl">
              <TableHeader className="bg-muted">
                {table.getHeaderGroups().map((headerGroup) => (
                  <TableRow key={headerGroup.id}>
                    {headerGroup.headers.map((header) => (
                      <TableHead
                        key={header.id}
                        colSpan={header.colSpan}
                        className={header.column.id === "actions" ? STICKY_ACTIONS_HEAD : undefined}
                      >
                        {header.isPlaceholder ? null : <FlexRender header={header} />}
                      </TableHead>
                    ))}
                  </TableRow>
                ))}
              </TableHeader>
              <TableBody>
                {query.isPending && items.length === 0 ? (
                  Array.from({ length: 5 }).map((_, index) => (
                    <TableRow key={`skeleton-${index}`}>
                      <TableCell colSpan={columns.length}>
                        <Skeleton className="h-6 w-full" />
                      </TableCell>
                    </TableRow>
                  ))
                ) : table.getRowModel().rows.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={columns.length} className="whitespace-normal">
                      <Empty className="border-0 max-md:items-start max-md:text-left">
                        <EmptyHeader className="max-md:max-w-2xs max-md:items-start max-md:text-left">
                          <EmptyTitle>{debouncedSearch ? "没有匹配的账户" : "暂无账户"}</EmptyTitle>
                          <EmptyDescription>
                            {debouncedSearch
                              ? `未找到与「${debouncedSearch}」相关的账户`
                              : "点击右上角「开账号」创建第一个内部账号"}
                          </EmptyDescription>
                        </EmptyHeader>
                      </Empty>
                    </TableCell>
                  </TableRow>
                ) : (
                  table.getRowModel().rows.map((row) => (
                    <TableRow key={row.id} className="group">
                      {row.getVisibleCells().map((cell) => (
                        <TableCell
                          key={cell.id}
                          className={cell.column.id === "actions" ? STICKY_ACTIONS_CELL : undefined}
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

          <div className="flex items-center justify-between px-1">
            <div className="hidden flex-1 text-sm text-muted-foreground lg:flex">
              {query.isFetching && items.length > 0 ? (
                <span className="inline-flex items-center gap-1">
                  <Spinner className="size-3" /> 刷新中
                </span>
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
              <div className="flex w-fit items-center justify-center text-sm font-medium">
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
      <ResetPasswordDialog
        target={resetTarget}
        onOpenChange={(open) => {
          if (!open) setResetTarget(null);
        }}
      />
      <BanAccountDialog
        target={banTarget}
        onOpenChange={(open) => {
          if (!open) setBanTarget(null);
        }}
      />
    </div>
  );
}

/** 内部开号（design §3.3）：初始密码一次性展示 + 复制 */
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
              <DialogTitle>账号已创建</DialogTitle>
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
              <Alert>
                <TriangleAlertIcon />
                <AlertTitle>仅显示一次</AlertTitle>
                <AlertDescription>关闭本窗口后将无法再次查看该密码。</AlertDescription>
              </Alert>
            </FieldGroup>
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
              <DialogTitle>开账号（内部账号）</DialogTitle>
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
                创建
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** 重置初始密码（一次性密码 + 复制；design §1.4 管理面路径） */
function ResetPasswordDialog({
  target,
  onOpenChange,
}: {
  target: AdminAccount | null;
  onOpenChange: (open: boolean) => void;
}) {
  const resetPassword = useAdminResetInitialPassword();
  const [password, setPassword] = useState<string | null>(null);

  useEffect(() => {
    setPassword(null);
  }, [target?.id]);

  return (
    <Dialog open={target !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        {password === null ? (
          <>
            <DialogHeader>
              <DialogTitle>重置初始密码</DialogTitle>
              <DialogDescription>
                将为账号「{target?.username}」生成新的初始密码，并吊销其全部会话；对方下次登录须修改密码。
              </DialogDescription>
            </DialogHeader>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button
                disabled={resetPassword.isPending}
                onClick={() => {
                  if (!target) return;
                  resetPassword.mutate(target.id, {
                    onSuccess: (result) => setPassword(result.initialPassword),
                    onError: (error) => toast.error(errorMessage(error)),
                  });
                }}
              >
                {resetPassword.isPending && <Spinner data-icon="inline-start" />}
                生成新初始密码
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>新的初始密码</DialogTitle>
              <DialogDescription>
                只显示一次，请立即复制并安全送达；对方首次登录须修改密码。
              </DialogDescription>
            </DialogHeader>
            <Field>
              <FieldLabel htmlFor="reset-initial-password" className="sr-only">
                新的初始密码
              </FieldLabel>
              <InputGroup>
                <InputGroupInput
                  id="reset-initial-password"
                  readOnly
                  value={password}
                  className="font-mono"
                />
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    aria-label="复制初始密码"
                    onClick={() => void copyText(password)}
                  >
                    <CopyIcon />
                    复制
                  </InputGroupButton>
                </InputGroupAddon>
              </InputGroup>
            </Field>
            <DialogFooter>
              <Button onClick={() => onOpenChange(false)}>完成</Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

/** 禁用账号（可附理由；spec「禁用/解禁账户」） */
function BanAccountDialog({
  target,
  onOpenChange,
}: {
  target: AdminAccount | null;
  onOpenChange: (open: boolean) => void;
}) {
  const ban = useAdminBanAccount();
  const [reason, setReason] = useState("");

  useEffect(() => {
    setReason("");
  }, [target?.id]);

  return (
    <Dialog open={target !== null} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        <DialogHeader>
          <DialogTitle>禁用账号</DialogTitle>
          <DialogDescription>
            将立即吊销「{target?.username}」的全部会话；被禁用账号无法登录。
          </DialogDescription>
        </DialogHeader>
        <Field>
          <FieldLabel htmlFor="ban-reason">原因（可选）</FieldLabel>
          <Textarea
            id="ban-reason"
            placeholder="例如：违规使用、临时冻结"
            value={reason}
            onChange={(event) => setReason(event.target.value)}
          />
        </Field>
        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button
            variant="destructive"
            disabled={ban.isPending}
            onClick={() => {
              if (!target) return;
              ban.mutate(
                { id: target.id, reason: reason.trim() || undefined },
                {
                  onSuccess: () => {
                    toast.success(`已禁用 ${target.username}`);
                    onOpenChange(false);
                  },
                  onError: (error) => toast.error(errorMessage(error)),
                },
              );
            }}
          >
            {ban.isPending && <Spinner data-icon="inline-start" />}
            确认禁用
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
