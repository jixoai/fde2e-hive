// FDE2E Hive web —— 子账号（design §2.3 子账号为 canonical 页，作用域自适应）
//
// 形态：PageHeader + Toolbar（搜索回写 URL，防抖 400ms；刷新）+ 官方 Table（行操作收敛为
// 单一 `⋯` 菜单）+ 服务端分页。390 断点＝**卡片列表**（`<md` 用官方 Item 行，见 design
// §3.5 取舍：子账号字段少、逐条卡片比横滚更可读；域名/通道这类宽表则走横滚+粘性列）。
//
// 作用域：`我的资产`＝本人的子账号（admin 亦须限定到自身）；`全站`＝全库（仅 admin）。
// 子账号访问＝权限不足态（官方 Empty + 归位动作，非裸 Alert）。
import { useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import {
  CopyIcon,
  RefreshCcwIcon,
  SearchIcon,
  SparklesIcon,
  UserPlusIcon,
  UsersIcon,
} from "lucide-react";
import { Link } from "react-router";
import { toast } from "sonner";

import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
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
import { DropdownMenuItem } from "@/components/ui/dropdown-menu";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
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
import { Skeleton } from "@/components/ui/skeleton";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { ApiError, type SubAccount } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { createdViaLabel } from "@/lib/labels";
import { useListQueryState, useResetPageOnChange } from "@/lib/list-params";
import { useAdminAccounts, useCreateSubAccount, useMe, useSubAccounts } from "@/lib/hooks";
import { useIsMobile } from "@/hooks/use-mobile";
import { useScope, type Scope } from "@/lib/scope";

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-muted";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-background group-hover:bg-row-hover";
const USERNAME_PATTERN = /^[a-z0-9]{3,30}$/;

async function copyText(text: string, label: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(label);
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

function formatTime(value: string): string {
  return format(new Date(value), "yyyy-MM-dd HH:mm");
}

function statusBadge(account: SubAccount) {
  return account.banned ? (
    <Badge variant="destructive">已禁用</Badge>
  ) : (
    <Badge variant="secondary">正常</Badge>
  );
}

export function SubAccountsPage() {
  const me = useMe();
  const { isAdmin, scope } = useScope();

  if (me.isPending) {
    return <SubAccountsSkeleton />;
  }

  if (me.data?.account.kind === "sub") {
    return (
      <EmptyState
        icon={<UsersIcon />}
        title="子账号不能管理子账号"
        description="当前登录的是子账号；子账号不可再嵌套，请使用主账号或管理员账号。"
        action={
          <Button variant="outline" render={<Link to="/" />} nativeButton={false}>
            返回总览
          </Button>
        }
      />
    );
  }

  return <SubAccountsList isAdmin={isAdmin} scope={scope} accountId={me.data?.account.id ?? ""} />;
}

/** 只读子账号列表；`我的资产` 下 admin 也须把作用域限定到自身（parentAccountId=self）。 */
function SubAccountsList({
  isAdmin,
  scope,
  accountId,
}: {
  isAdmin: boolean;
  scope: Scope;
  accountId: string;
}) {
  const parentAccountId = isAdmin && scope === "mine" ? accountId : "";
  const isMobile = useIsMobile();

  const list = useListQueryState({
    basePath: "/subaccounts",
    statusValues: [],
    searchable: true,
  });
  useResetPageOnChange(`${scope}:${parentAccountId}`, list.setPage);

  const query = useSubAccounts({
    page: list.page,
    pageSize: list.pageSize,
    search: list.search,
    parentAccountId,
  });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const limit = query.data?.limit ?? null;
  const columns = 6;

  const [createOpen, setCreateOpen] = useState(false);

  const renderRowActions = (account: SubAccount, size: "icon-sm" | "icon-lg" = "icon-sm") => (
    <RowActions label={`子账号 ${account.username ?? ""} 的更多操作`} size={size}>
      <DropdownMenuItem
        onClick={() => void copyText(account.username ?? "", "已复制用户名")}
      >
        <CopyIcon />
        复制用户名
      </DropdownMenuItem>
      {isAdmin && account.username ? (
        <DropdownMenuItem
          render={
            <Link to={`/capabilities?accountId=${encodeURIComponent(account.id)}`} />
          }
        >
          <SparklesIcon />
          管理能力
        </DropdownMenuItem>
      ) : null}
    </RowActions>
  );

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="子账号"
        description={
          limit !== null
            ? `子账号使用独立用户名与一次性初始密码；能力继承父账号。每个主账号最多 ${limit} 个。`
            : "子账号使用独立用户名与一次性初始密码；能力继承父账号，可在管理台单独追加。"
        }
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <UserPlusIcon data-icon="inline-start" />
            开通子账号
          </Button>
        }
      />

      <Toolbar>
        <InputGroup className="w-full max-w-xs">
          <InputGroupAddon align="inline-start">
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            placeholder="搜索用户名或显示名"
            aria-label="搜索子账号"
            value={list.searchInput}
            onChange={(event) => list.setSearchInput(event.target.value)}
          />
        </InputGroup>
        <Button
          variant="outline"
          className="ml-auto"
          onClick={() => void query.refetch()}
          disabled={query.isFetching}
        >
          {query.isFetching ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCcwIcon data-icon="inline-start" />
          )}
          刷新
        </Button>
      </Toolbar>

      {query.isError ? (
        <ErrorState
          title="子账号暂时无法加载"
          message={errorMessage(query.error)}
          code={query.error instanceof ApiError ? query.error.code : null}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <>
          {query.isPending && items.length === 0 ? (
            isMobile ? (
              <MobileCardSkeleton />
            ) : (
              <div className="overflow-hidden rounded-lg border">
                <Table className="min-w-2xl">
                  <TableCaption className="sr-only">子账号列表</TableCaption>
                  <TableHeader className="bg-muted">
                    <TableRow>
                      <TableHead scope="col">子账号</TableHead>
                      <TableHead scope="col">父账号</TableHead>
                      <TableHead scope="col">注册方式</TableHead>
                      <TableHead scope="col">状态</TableHead>
                      <TableHead scope="col">创建时间</TableHead>
                      <TableHead scope="col" className={STICKY_ACTIONS_HEAD}>
                        <span className="block text-right">操作</span>
                      </TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    <TableSkeletonRows columns={columns} />
                  </TableBody>
                </Table>
              </div>
            )
          ) : items.length === 0 ? (
            <EmptyState
              icon={<UsersIcon />}
              title={list.search.trim() ? "没有匹配的子账号" : "还没有子账号"}
              description={
                list.search.trim()
                  ? "换个关键词，或清除搜索条件。"
                  : "开通第一个子账号，它拥有独立用户名与一次性初始密码。"
              }
              action={
                list.search.trim() ? (
                  <Button variant="outline" onClick={() => list.setSearchInput("")}>
                    清除搜索
                  </Button>
                ) : (
                  <Button onClick={() => setCreateOpen(true)}>
                    <UserPlusIcon data-icon="inline-start" />
                    开通子账号
                  </Button>
                )
              }
            />
          ) : (
            <>
              {isMobile ? (
                /* 390 断点：卡片列表——字段少，逐条卡片比横滚更可读（官方 Item 行） */
                <MobileCardList>
                  {items.map((account) => (
                    <Item role="listitem" key={account.id} variant="outline">
                      <ItemContent>
                        <ItemTitle>{account.username}</ItemTitle>
                        <ItemDescription>{account.displayName}</ItemDescription>
                        <div className="flex flex-wrap items-center gap-2">
                          <Badge variant="outline">{createdViaLabel(account.createdVia)}</Badge>
                          {statusBadge(account)}
                          {account.mustChangePassword ? (
                            <Badge variant="outline" className="text-muted-foreground">
                              待改初始密码
                            </Badge>
                          ) : null}
                          <span className="text-xs text-muted-foreground">
                            {formatTime(account.createdAt)}
                          </span>
                        </div>
                      </ItemContent>
                      <ItemActions>{renderRowActions(account, "icon-lg")}</ItemActions>
                    </Item>
                  ))}
                </MobileCardList>
              ) : (
                /* ≥md：官方表格 */
                <div className="overflow-hidden rounded-lg border">
                  <Table className="min-w-2xl">
                    <TableCaption className="sr-only">子账号列表</TableCaption>
                    <TableHeader className="bg-muted">
                      <TableRow>
                        <TableHead scope="col">子账号</TableHead>
                        <TableHead scope="col">父账号</TableHead>
                        <TableHead scope="col">注册方式</TableHead>
                        <TableHead scope="col">状态</TableHead>
                        <TableHead scope="col">创建时间</TableHead>
                        <TableHead scope="col" className={STICKY_ACTIONS_HEAD}>
                          <span className="block text-right">操作</span>
                        </TableHead>
                      </TableRow>
                    </TableHeader>
                    <TableBody>
                      {items.map((account) => (
                        <TableRow key={account.id} className="group">
                          <TableCell>
                            <div className="flex min-w-0 flex-col">
                              <span className="truncate font-medium">{account.username}</span>
                              <span className="truncate text-xs text-muted-foreground">
                                {account.displayName}
                              </span>
                            </div>
                          </TableCell>
                          <TableCell className="text-muted-foreground">
                            {account.parentUsername ?? account.parentAccountId ?? "—"}
                          </TableCell>
                          <TableCell>
                            <Badge variant="outline">{createdViaLabel(account.createdVia)}</Badge>
                          </TableCell>
                          <TableCell>
                            <div className="flex items-center gap-2">
                              {statusBadge(account)}
                              {account.mustChangePassword ? (
                                <Badge variant="outline" className="text-muted-foreground">
                                  待改初始密码
                                </Badge>
                              ) : null}
                            </div>
                          </TableCell>
                          <TableCell className="text-muted-foreground">
                            {formatTime(account.createdAt)}
                          </TableCell>
                          <TableCell className={STICKY_ACTIONS_CELL}>
                            <div className="flex justify-end">{renderRowActions(account)}</div>
                          </TableCell>
                        </TableRow>
                      ))}
                    </TableBody>
                  </Table>
                </div>
              )}

              <DataPagination
                page={list.page}
                pageSize={list.pageSize}
                total={total}
                hrefFor={list.hrefFor}
                onPageChange={list.setPage}
                onPageSizeChange={list.setPageSize}
              />
            </>
          )}
        </>
      )}

      <CreateSubAccountDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        isAdmin={isAdmin}
        limit={limit}
      />
    </div>
  );
}

function SubAccountsSkeleton() {
  return (
    <div className="flex flex-col gap-4" role="status" aria-label="加载中">
      <div className="flex flex-col gap-2">
        <Skeleton className="h-6 w-28" />
        <Skeleton className="h-4 w-72" />
      </div>
      <Skeleton className="h-8 w-full max-w-xs rounded-lg" />
      <Skeleton className="h-64 w-full rounded-lg" />
    </div>
  );
}

function CreateSubAccountDialog({
  open,
  onOpenChange,
  isAdmin,
  limit,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  isAdmin: boolean;
  limit: number | null;
}) {
  const createSubAccount = useCreateSubAccount();
  const parentsQuery = useAdminAccounts({ page: 1, pageSize: 100, search: "" }, isAdmin && open);
  const [username, setUsername] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [parentAccountId, setParentAccountId] = useState("self");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);
  const [created, setCreated] = useState<{ username: string; password: string } | null>(null);

  const candidates = useMemo(
    () =>
      (parentsQuery.data?.items ?? []).filter(
        (account) => account.kind !== "sub" && !account.banned,
      ),
    [parentsQuery.data],
  );

  useEffect(() => {
    if (!open) return;
    setUsername("");
    setDisplayName("");
    setParentAccountId("self");
    setFieldError(null);
    setServerError(null);
    setCreated(null);
  }, [open]);

  const submit = () => {
    const normalized = username.trim().toLowerCase();
    if (!USERNAME_PATTERN.test(normalized)) {
      setFieldError("用户名须为 3-30 位小写字母或数字");
      return;
    }
    setFieldError(null);
    setServerError(null);
    createSubAccount.mutate(
      {
        username: normalized,
        displayName: displayName.trim() || undefined,
        parentAccountId: parentAccountId === "self" ? undefined : parentAccountId,
      },
      {
        onSuccess: (result) => {
          setCreated({
            username: result.account.username ?? normalized,
            password: result.initialPassword,
          });
        },
        onError: (error) => {
          if (error instanceof ApiError && error.code === "E_USERNAME_TAKEN") {
            setFieldError(error.message);
            return;
          }
          if (error instanceof ApiError && error.code === "E_USERNAME_INVALID") {
            setFieldError(error.message);
            return;
          }
          setServerError(errorMessage(error));
        },
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="sm:max-w-md">
        {created ? (
          <>
            <DialogHeader>
              <DialogTitle>子账号已创建</DialogTitle>
              <DialogDescription>
                以下初始密码仅显示一次，请立即复制并通过安全渠道发给对方；对方首次登录须修改密码。
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-2">
              <Label>用户名</Label>
              <Input readOnly value={created.username} className="font-mono" />
              <Label>初始密码</Label>
              <InputGroup>
                <InputGroupInput readOnly value={created.password} className="font-mono" />
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    aria-label="复制初始密码"
                    onClick={() => void copyText(created.password, "已复制初始密码")}
                  >
                    <CopyIcon />
                    复制
                  </InputGroupButton>
                </InputGroupAddon>
              </InputGroup>
              <Alert>
                <AlertTitle>仅显示一次</AlertTitle>
                <AlertDescription>关闭本窗口后将无法再次查看该密码。</AlertDescription>
              </Alert>
            </div>
            <DialogFooter>
              <Button onClick={() => onOpenChange(false)}>完成</Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>开通子账号</DialogTitle>
              <DialogDescription>
                子账号拥有独立用户名与登录凭证；能力继承父账号，可在管理台单独追加。
                {limit !== null ? `每个主账号最多 ${limit} 个。` : ""}
              </DialogDescription>
            </DialogHeader>
            {serverError ? (
              <Alert variant="destructive">
                <AlertTitle>开通失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            ) : null}
            <div className="flex flex-col gap-4">
              {isAdmin ? (
                <Field>
                  <FieldLabel htmlFor="sub-parent">父账号</FieldLabel>
                  <Select
                    value={parentAccountId}
                    onValueChange={(value) => setParentAccountId(String(value))}
                    items={candidates.map((account) => ({
                      label: `${account.username}（${account.displayName}）`,
                      value: account.id,
                    }))}
                  >
                    <SelectTrigger id="sub-parent" className="w-full">
                      <SelectValue placeholder="默认：我自己" />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="self">默认：我自己</SelectItem>
                        {candidates.map((account) => (
                          <SelectItem key={account.id} value={account.id}>
                            {account.username}（{account.displayName}）
                          </SelectItem>
                        ))}
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                  <FieldDescription>
                    管理员可为任意主账号开通；不选则归属当前管理员账号。
                  </FieldDescription>
                </Field>
              ) : null}
              <Field data-invalid={fieldError ? true : undefined}>
                <FieldLabel htmlFor="sub-username">用户名</FieldLabel>
                <Input
                  id="sub-username"
                  placeholder="例如 zhangsan01"
                  value={username}
                  aria-invalid={fieldError ? true : undefined}
                  onChange={(event) => setUsername(event.target.value)}
                />
                <FieldDescription>3-30 位小写字母或数字，创建后不可修改。</FieldDescription>
                <FieldError>{fieldError}</FieldError>
              </Field>
              <Field>
                <FieldLabel htmlFor="sub-display-name">显示名</FieldLabel>
                <Input
                  id="sub-display-name"
                  placeholder="可选，默认为用户名"
                  value={displayName}
                  onChange={(event) => setDisplayName(event.target.value)}
                />
              </Field>
            </div>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button onClick={submit} disabled={createSubAccount.isPending}>
                {createSubAccount.isPending ? <Spinner data-icon="inline-start" /> : null}
                开通子账号
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
