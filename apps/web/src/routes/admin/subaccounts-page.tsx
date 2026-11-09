// FDE2E Hive web —— 子账号（change tenant-domains-and-site-worker）
//
// 组合层（官方件）：Card/Table/Dialog/Badge/Field/Select/Empty/Skeleton/Alert/InputGroup。
// 契约：GET/POST /api/accounts/sub（主账号看/开自己的孩子；admin 可指定父账号并看全部）。
import { useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import { CopyIcon, RefreshCcwIcon, SparklesIcon, UserPlusIcon, UsersIcon } from "lucide-react";
import { Link } from "react-router";
import { toast } from "sonner";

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
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/components/ui/input-group";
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
import { ApiError } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useAdminAccounts,
  useCreateSubAccount,
  useDebouncedValue,
  useMe,
  useSubAccounts,
} from "@/lib/hooks";

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-muted";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-background group-hover:bg-muted/50";
const USERNAME_PATTERN = /^[a-z0-9]{3,30}$/;

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    toast.success("已复制到剪贴板");
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

export function SubAccountsPage() {
  const me = useMe();
  const isAdmin = String(me.data?.account.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");
  const isSub = me.data?.account.kind === "sub";

  const [page, setPage] = useState(1);
  const pageSize = 20;
  const [search, setSearch] = useState("");
  const debouncedSearch = useDebouncedValue(search, 400);
  const [createOpen, setCreateOpen] = useState(false);

  useEffect(() => {
    setPage(1);
  }, [debouncedSearch]);

  const query = useSubAccounts({
    page,
    pageSize,
    search: debouncedSearch,
    parentAccountId: "",
  });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  if (me.isPending) {
    return <SubAccountsSkeleton />;
  }

  if (isSub) {
    return (
      <Alert>
        <AlertTitle>子账号不能管理子账号</AlertTitle>
        <AlertDescription>当前账号是子账号；请联系主账号或管理员。</AlertDescription>
      </Alert>
    );
  }

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="cn-font-heading text-lg font-semibold">子账号</h1>
          <p className="text-sm text-muted-foreground">
            {query.isError
              ? "列表暂不可用"
              : `${isAdmin ? "全站" : ""}共 ${total} 个子账号`}
            {!query.isError && query.data ? ` · 每个主账号最多 ${query.data.limit} 个` : ""}
          </p>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <UserPlusIcon data-icon="inline-start" />
          开通子账号
        </Button>
      </div>

      <div className="flex flex-wrap items-center gap-2">
        <Input
          className="w-full max-w-xs"
          placeholder="搜索用户名 / 显示名"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
        <Button
          variant="outline"
          size="sm"
          onClick={() => void query.refetch()}
          disabled={query.isFetching}
        >
          <RefreshCcwIcon data-icon="inline-start" />
          刷新
        </Button>
      </div>

      {query.isError && (
        <Alert variant="destructive">
          <AlertTitle>子账号列表加载失败</AlertTitle>
          <AlertDescription>
            {errorMessage(query.error)}
            <Button variant="outline" size="sm" className="ml-2" onClick={() => void query.refetch()}>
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
            <Table className="min-w-[44rem]">
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead>子账号</TableHead>
                  <TableHead>父账号</TableHead>
                  <TableHead>注册方式</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead>创建时间</TableHead>
                  <TableHead className={STICKY_ACTIONS_HEAD}>
                    <div className="text-right">操作</div>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.isPending && items.length === 0 ? (
                  Array.from({ length: 4 }).map((_, index) => (
                    <TableRow key={`skeleton-${index}`}>
                      <TableCell colSpan={6}>
                        <Skeleton className="h-6 w-full" />
                      </TableCell>
                    </TableRow>
                  ))
                ) : items.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={6} className="whitespace-normal">
                      <Empty className="border-0">
                        <EmptyHeader>
                          <EmptyMedia variant="icon">
                            <UsersIcon />
                          </EmptyMedia>
                          <EmptyTitle>
                            {debouncedSearch ? "没有匹配的子账号" : "还没有子账号"}
                          </EmptyTitle>
                          <EmptyDescription>
                            点击右上角「开通子账号」创建第一个；子账号使用独立用户名与一次性初始密码。
                          </EmptyDescription>
                        </EmptyHeader>
                      </Empty>
                    </TableCell>
                  </TableRow>
                ) : (
                  items.map((account) => (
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
                        <Badge variant="outline" className="px-1.5 text-muted-foreground">
                          {account.createdVia === "internal" ? "管理员代开" : account.createdVia ?? "—"}
                        </Badge>
                      </TableCell>
                      <TableCell>
                        {account.banned ? (
                          <Badge variant="destructive">已禁用</Badge>
                        ) : (
                          <Badge variant="secondary">正常</Badge>
                        )}
                      </TableCell>
                      <TableCell className="text-muted-foreground">
                        {format(new Date(account.createdAt), "yyyy-MM-dd HH:mm")}
                      </TableCell>
                      <TableCell className={STICKY_ACTIONS_CELL}>
                        <div className="flex justify-end">
                          {isAdmin && (
                            <Button
                              variant="ghost"
                              size="sm"
                              render={
                                <Link to={`/admin/capabilities?accountId=${encodeURIComponent(account.id)}`} />
                              }
                            >
                              <SparklesIcon data-icon="inline-start" />
                              管理能力
                            </Button>
                          )}
                        </div>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </div>

          <div className="flex items-center justify-between px-1">
            <div className="text-sm text-muted-foreground">
              {query.isFetching && items.length > 0 ? (
                <span className="inline-flex items-center gap-1">
                  <Spinner className="size-3" /> 刷新中
                </span>
              ) : (
                `第 ${total === 0 ? 0 : (page - 1) * pageSize + 1}-${Math.min(page * pageSize, total)} 条，共 ${total} 条`
              )}
            </div>
            <div className="flex items-center gap-2">
              <Button
                variant="outline"
                size="sm"
                onClick={() => setPage((current) => Math.max(1, current - 1))}
                disabled={page <= 1}
              >
                上一页
              </Button>
              <span className="text-sm font-medium">
                第 {page} / {pageCount} 页
              </span>
              <Button
                variant="outline"
                size="sm"
                onClick={() => setPage((current) => Math.min(pageCount, current + 1))}
                disabled={page >= pageCount}
              >
                下一页
              </Button>
            </div>
          </div>
        </>
      )}

      <CreateSubAccountDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        isAdmin={isAdmin}
        limit={query.data?.limit ?? null}
      />
    </div>
  );
}

function SubAccountsSkeleton() {
  return (
    <div className="flex flex-col gap-4">
      <Skeleton className="h-8 w-40" />
      <Skeleton className="h-10 w-full" />
      <Skeleton className="h-64 w-full rounded-xl" />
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

  const reset = () => {
    setUsername("");
    setDisplayName("");
    setParentAccountId("self");
    setFieldError(null);
    setServerError(null);
    setCreated(null);
  };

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
              <DialogTitle>子账号已创建</DialogTitle>
              <DialogDescription>
                以下初始密码只显示一次，请立即复制并通过安全渠道发给对方；对方首次登录须修改密码。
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
                    onClick={() => void copyText(created.password)}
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
              <DialogTitle>开通子账号</DialogTitle>
              <DialogDescription>
                子账号拥有独立用户名与登录凭证；能力继承父账号，可在管理台单独追加。
                {limit !== null ? `每个主账号最多 ${limit} 个。` : ""}
              </DialogDescription>
            </DialogHeader>
            {serverError && (
              <Alert variant="destructive">
                <AlertTitle>开通失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            )}
            <div className="flex flex-col gap-4">
              {isAdmin && (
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
              )}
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
                {createSubAccount.isPending && <Spinner />}
                创建
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
