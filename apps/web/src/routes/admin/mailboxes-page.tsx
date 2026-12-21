// FDE2E Hive web —— 邮箱管理（admin，change feat-hive-mail-service）
//
// 列表（筛选/分页）→ 开通（账号或 AI 员工）→ 停用/恢复 → 重置密码（一次性）
// → 别名维护 → 删除（键入地址确认）→ 健康条（引擎/MX/SPF/DMARC/中继/任务）。
// 桌面表格 + 390 卡片双分支；开通后由 reconciler 异步激活，pending 行 5s 轮询。
import { useEffect, useMemo, useState } from "react";
import { useNavigate, useSearchParams } from "react-router";
import {
  AtSignIcon,
  BanIcon,
  BotIcon,
  EyeIcon,
  EyeOffIcon,
  KeyRoundIcon,
  MailIcon,
  MailOpenIcon,
  PlusIcon,
  RefreshCwIcon,
  RotateCcwIcon,
  SearchIcon,
  Trash2Icon,
  UsersIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Input } from "@/components/ui/input";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemTitle,
} from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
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
import type { Mailbox, MailboxOwnerType } from "@/lib/api";
import { humanizeErrorMessage } from "@/lib/errors";
import { formatBytes, formatDateTime } from "@/lib/format";
import {
  useAdminAccounts,
  useAdminCreateMailbox,
  useAdminCreateMailAlias,
  useAdminDeleteMailAlias,
  useAdminDeleteMailbox,
  useAdminMailAliases,
  useAdminMailboxes,
  useAdminMailHealth,
  useAdminReconcileMail,
  useAdminResetMailboxPassword,
  useAdminRetryMailJobs,
  useAdminUpdateMailbox,
  useDebouncedValue,
} from "@/lib/hooks";
import { useIsMobile } from "@/hooks/use-mobile";
import { toneFor } from "@/lib/status";

const STATUS_OPTIONS = [
  { value: "all", label: "全部状态" },
  { value: "pending", label: "开通中" },
  { value: "active", label: "正常" },
  { value: "suspended", label: "已停用" },
  { value: "deleted", label: "已删除" },
];

const OWNER_OPTIONS = [
  { value: "all", label: "全部归属" },
  { value: "account", label: "账号" },
  { value: "agent", label: "AI 员工" },
];

const OWNER_TYPE_OPTIONS = [
  { value: "account", label: "Hive 账号" },
  { value: "agent", label: "AI 员工" },
];

/** 列表行的密码语义：agent 邮箱没有 Hive 身份，只能用于邮件客户端。 */
function passwordHint(mailbox: Mailbox): string {
  if (mailbox.ownerType === "agent") return "客户端登录（IMAP/SMTP）";
  return mailbox.passwordFollowsHive ? "与 Hive 密码同步" : "独立邮箱密码";
}

export function AdminMailboxesPage() {
  const isMobile = useIsMobile(1024);
  const navigate = useNavigate();
  const [searchParams, setSearchParams] = useSearchParams();
  const page = Math.max(1, Number(searchParams.get("page") ?? "1") || 1);
  const pageSize = Math.max(1, Number(searchParams.get("pageSize") ?? "20") || 20);
  const statusFilter = searchParams.get("status") ?? "all";
  const ownerFilter = searchParams.get("ownerType") ?? "all";
  const qParam = searchParams.get("q") ?? "";
  const [search, setSearch] = useState(qParam);
  const debouncedSearch = useDebouncedValue(search, 400);

  const updateParams = (patch: Record<string, string | undefined>, replace = false) => {
    const next = new URLSearchParams(searchParams);
    for (const [key, value] of Object.entries(patch)) {
      if (!value) next.delete(key);
      else next.set(key, value);
    }
    setSearchParams(next, { replace });
  };

  useEffect(() => {
    if (debouncedSearch !== qParam) {
      updateParams({ q: debouncedSearch || undefined, page: "1" }, true);
    }
  }, [debouncedSearch]);

  const query = useAdminMailboxes({
    page,
    pageSize,
    status: statusFilter === "all" ? "" : statusFilter,
    ownerType: ownerFilter === "all" ? "" : ownerFilter,
    q: debouncedSearch,
  });
  const health = useAdminMailHealth();
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const filtersActive = Boolean(
    statusFilter !== "all" || ownerFilter !== "all" || debouncedSearch,
  );

  const createMutation = useAdminCreateMailbox();
  const updateMutation = useAdminUpdateMailbox();
  const deleteMutation = useAdminDeleteMailbox();
  const resetMutation = useAdminResetMailboxPassword();
  const reconcileMutation = useAdminReconcileMail();
  const createAliasMutation = useAdminCreateMailAlias();
  const deleteAliasMutation = useAdminDeleteMailAlias();

  const [createOpen, setCreateOpen] = useState(false);
  const [ownerType, setOwnerType] = useState<MailboxOwnerType>("account");
  const [ownerAccountId, setOwnerAccountId] = useState("");
  const [ownerRef, setOwnerRef] = useState("");
  const [localPart, setLocalPart] = useState("");
  const [displayName, setDisplayName] = useState("");
  const [quotaMiB, setQuotaMiB] = useState("");
  const [aliasTarget, setAliasTarget] = useState<Mailbox | null>(null);
  const [aliasInput, setAliasInput] = useState("");
  const [deleteTarget, setDeleteTarget] = useState<Mailbox | null>(null);
  const [resetTarget, setResetTarget] = useState<Mailbox | null>(null);
  const [resetMode, setResetMode] = useState<"random" | "manual">("random");
  const [resetPasswordValue, setResetPasswordValue] = useState("");
  const [resetPasswordConfirm, setResetPasswordConfirm] = useState("");
  const [showResetPassword, setShowResetPassword] = useState(false);
  const [secret, setSecret] = useState<string | null>(null);

  const accountsQuery = useAdminAccounts({ page: 1, pageSize: 100, search: "" }, createOpen);
  const accountItems = useMemo(
    () =>
      (accountsQuery.data?.items ?? []).map((account) => ({
        value: account.id,
        label: `${account.username} · ${account.displayName}`,
      })),
    [accountsQuery.data],
  );

  const aliasesQuery = useAdminMailAliases(aliasTarget?.id ?? null);
  const aliases = aliasesQuery.data?.items ?? [];

  const openCreate = () => {
    setOwnerType("account");
    setOwnerAccountId("");
    setOwnerRef("");
    setLocalPart("");
    setDisplayName("");
    setQuotaMiB("");
    createMutation.reset();
    setCreateOpen(true);
  };

  const submitCreate = () => {
    const quota = Number(quotaMiB);
    createMutation.mutate(
      {
        ownerType,
        ownerAccountId: ownerType === "account" ? ownerAccountId : undefined,
        ownerRef: ownerType === "agent" ? ownerRef : undefined,
        localPart: localPart || undefined,
        displayName: displayName || undefined,
        quotaBytes: quota > 0 ? Math.round(quota * 1024 * 1024) : undefined,
      },
      {
        onSuccess: () => {
          setCreateOpen(false);
          toast.success("已提交开通；reconciler 通常几秒内完成");
          void query.refetch();
          void health.refetch();
        },
        onError: (error) =>
          toast.error(humanizeErrorMessage(error, "邮箱开通失败，请稍后重试。")),
      },
    );
  };

  const openResetPassword = (mailbox: Mailbox) => {
    setResetMode("random");
    setResetPasswordValue("");
    setResetPasswordConfirm("");
    setShowResetPassword(false);
    resetMutation.reset();
    setResetTarget(mailbox);
  };

  const submitResetPassword = () => {
    if (!resetTarget) return;
    resetMutation.mutate(
      {
        id: resetTarget.id,
        mode: resetMode,
        newPassword: resetMode === "manual" ? resetPasswordValue : undefined,
        confirmPassword: resetMode === "manual" ? resetPasswordConfirm : undefined,
      },
      {
        onSuccess: (result) => {
          if (result.password) {
            setSecret(result.password);
          } else {
            toast.success("邮箱密码已更新");
          }
          setResetTarget(null);
          void query.refetch();
        },
        onError: (error) =>
          toast.error(humanizeErrorMessage(error, "邮箱密码设置失败，请稍后重试。")),
      },
    );
  };

  const toggleStatus = (mailbox: Mailbox) => {
    const next = mailbox.status === "active" ? "suspended" : "active";
    updateMutation.mutate(
      { id: mailbox.id, patch: { status: next } },
      {
        onSuccess: () => {
          toast.success(next === "suspended" ? "邮箱已停用" : "邮箱已恢复");
          void query.refetch();
        },
        onError: (error) =>
          toast.error(humanizeErrorMessage(error, "邮箱状态更新失败，请稍后重试。")),
      },
    );
  };

  const reconcile = () => {
    reconcileMutation.mutate(undefined, {
      onSuccess: () => {
        toast.success("已触发同步");
        void query.refetch();
        void health.refetch();
      },
      onError: (error) =>
        toast.error(humanizeErrorMessage(error, "同步失败，请稍后重试。")),
    });
  };

  const header = (
    <PageHeader
      eyebrow="管理"
      title="邮箱管理"
      description="为账号或 AI 员工开通 @fde2e.com 工作邮箱；停用、配额、别名与一次性密码重置都在这里。"
      actions={
        <>
          <Button
            variant="outline"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={reconcile}
            disabled={reconcileMutation.isPending}
          >
            <RefreshCwIcon data-icon="inline-start" />
            {reconcileMutation.isPending ? "同步中…" : "同步"}
          </Button>
          <Button
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={openCreate}
          >
            <PlusIcon data-icon="inline-start" />
            新建邮箱
          </Button>
        </>
      }
    />
  );

  const toolbar = (
    <Toolbar>
      <InputGroup className="w-full sm:w-64">
        <InputGroupAddon>
          <SearchIcon />
        </InputGroupAddon>
        <InputGroupInput
          placeholder="搜索地址 / 归属"
          aria-label="搜索邮箱"
          value={search}
          onChange={(event) => setSearch(event.target.value)}
        />
      </InputGroup>
      <Select
        value={statusFilter}
        onValueChange={(value) =>
          updateParams({ status: value && value !== "all" ? value : undefined, page: "1" })
        }
        items={STATUS_OPTIONS}
      >
        <SelectTrigger
          size="sm"
          className="w-32 max-sm:w-auto max-sm:min-w-0 max-sm:flex-1 max-md:min-h-11 pointer-coarse:min-h-11"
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
        value={ownerFilter}
        onValueChange={(value) =>
          updateParams({ ownerType: value && value !== "all" ? value : undefined, page: "1" })
        }
        items={OWNER_OPTIONS}
      >
        <SelectTrigger
          size="sm"
          className="w-32 max-sm:w-auto max-sm:min-w-0 max-sm:flex-1 max-md:min-h-11 pointer-coarse:min-h-11"
          aria-label="按归属筛选"
        >
          <SelectValue />
        </SelectTrigger>
        <SelectContent>
          <SelectGroup>
            {OWNER_OPTIONS.map((option) => (
              <SelectItem key={option.value} value={option.value}>
                {option.label}
              </SelectItem>
            ))}
          </SelectGroup>
        </SelectContent>
      </Select>
      <Button
        variant="outline"
        size="sm"
        className="max-sm:size-11 max-sm:px-0 max-md:h-11 pointer-coarse:h-11"
        aria-label="刷新邮箱列表"
        onClick={() => void query.refetch()}
      >
        <RefreshCwIcon data-icon="inline-start" className="max-sm:size-4" />
        <span className="max-sm:sr-only">刷新</span>
      </Button>
    </Toolbar>
  );

  const clearFilters = () => {
    setSearch("");
    updateParams({ status: undefined, ownerType: undefined, q: undefined, page: "1" }, true);
  };

  const emptyView = (
    <EmptyState
      icon={<MailIcon />}
      title={filtersActive ? "没有匹配的邮箱" : "还没有工作邮箱"}
      description={
        filtersActive
          ? "当前筛选没有命中；清除筛选可看到全部邮箱。"
          : "为账号或 AI 员工开通第一个 @fde2e.com 邮箱。"
      }
      action={
        filtersActive ? (
          <Button variant="outline" onClick={clearFilters}>
            清除筛选
          </Button>
        ) : (
          <Button onClick={openCreate}>
            <PlusIcon data-icon="inline-start" />
            新建邮箱
          </Button>
        )
      }
    />
  );

  const pagination = (
    <DataPagination
      page={page}
      pageSize={pageSize}
      total={total}
      hrefFor={(nextPage, nextPageSize) => {
        const next = new URLSearchParams(searchParams);
        next.set("page", String(nextPage));
        next.set("pageSize", String(nextPageSize));
        return `/mailboxes?${next.toString()}`;
      }}
      onPageChange={(nextPage) => updateParams({ page: String(nextPage) }, true)}
      onPageSizeChange={(nextPageSize) => updateParams({ pageSize: String(nextPageSize), page: "1" }, true)}
    />
  );

  return (
    <>
      <ListPageLayout header={header} toolbar={toolbar} isEmpty={total === 0} footer={pagination}>
        <MailHealthBar health={health} />
        {query.isError ? (
          <ErrorState
            title="邮箱列表加载失败"
            message={humanizeErrorMessage(
              query.error,
              "邮箱列表暂时无法加载，请稍后重试。",
            )}
            code={query.error instanceof Error && "code" in query.error ? String(query.error.code) : null}
            onRetry={() => void query.refetch()}
          />
        ) : isMobile ? (
          query.isPending && items.length === 0 ? (
            <MobileCardSkeleton />
          ) : items.length === 0 ? (
            emptyView
          ) : (
            <MobileCardList>
              {items.map((mailbox) => (
                <Item role="listitem" key={mailbox.id} variant="outline">
                  <ItemContent>
                    <ItemTitle className="font-mono">{mailbox.address}</ItemTitle>
                    <ItemDescription>
                      {mailbox.ownerType === "agent"
                        ? `AI 员工 · ${mailbox.ownerRef ?? "—"}`
                        : `${mailbox.ownerUsername ?? "—"} · ${mailbox.ownerDisplayName ?? ""}`}
                    </ItemDescription>
                    <div className="flex flex-wrap items-center gap-1.5">
                      <StatusBadge
                        tone={toneFor("mailbox", mailbox.status).tone}
                        label={toneFor("mailbox", mailbox.status).label}
                      />
                      <span className="text-xs text-muted-foreground">
                        {formatBytes(mailbox.usedBytes)} / {formatBytes(mailbox.quotaBytes)}
                      </span>
                    </div>
                    <span className="text-xs text-muted-foreground">
                      {passwordHint(mailbox)}
                    </span>
                  </ItemContent>
                  <ItemActions>{renderRowActions(mailbox, "icon-lg")}</ItemActions>
                </Item>
              ))}
            </MobileCardList>
          )
        ) : (
          <div className="overflow-hidden rounded-lg border">
            <Table className="min-w-2xl">
              <TableCaption className="sr-only">工作邮箱列表</TableCaption>
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead scope="col">地址</TableHead>
                  <TableHead scope="col">归属</TableHead>
                  <TableHead scope="col">状态</TableHead>
                  <TableHead scope="col">配额</TableHead>
                  <TableHead scope="col" className="hidden lg:table-cell">
                    创建时间
                  </TableHead>
                  <TableHead scope="col" className="text-right">
                    操作
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.isPending && items.length === 0 ? (
                  <TableSkeletonRows rows={4} columns={6} twoLineFirstCell />
                ) : items.length === 0 ? (
                  <TableStateRow columns={6}>{emptyView}</TableStateRow>
                ) : (
                  items.map((mailbox) => {
                    const status = toneFor("mailbox", mailbox.status);
                    return (
                      <TableRow key={mailbox.id}>
                        <TableCell>
                          <div className="flex flex-col gap-0.5">
                            <span className="font-mono font-medium">{mailbox.address}</span>
                            <span className="text-xs text-muted-foreground">
                              {mailbox.displayName || "—"} ·{" "}
                              {passwordHint(mailbox)}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell>
                          <div className="flex items-center gap-1.5 text-sm">
                            {mailbox.ownerType === "agent" ? <BotIcon /> : <UsersIcon />}
                            <span>
                              {mailbox.ownerType === "agent"
                                ? mailbox.ownerRef ?? "—"
                                : mailbox.ownerUsername ?? "—"}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell>
                          <StatusBadge tone={status.tone} label={status.label} description={status.description} />
                        </TableCell>
                        <TableCell className="text-sm tabular-nums">
                          {formatBytes(mailbox.usedBytes)} / {formatBytes(mailbox.quotaBytes)}
                        </TableCell>
                        <TableCell className="hidden text-sm text-muted-foreground lg:table-cell">
                          {formatDateTime(mailbox.createdAt)}
                        </TableCell>
                        <TableCell className="text-right">
                          {renderRowActions(mailbox, "icon-sm")}
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </div>
        )}
      </ListPageLayout>

      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>新建工作邮箱</DialogTitle>
            <DialogDescription>
              选择归属并提交；邮箱由后台 reconciler 开通，创建后可用「设置密码」选择同步 Hive 密码或生成一次性密码。
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3">
            <Field>
              <FieldLabel>归属类型</FieldLabel>
              <Select
                value={ownerType}
                onValueChange={(value) => setOwnerType(value as MailboxOwnerType)}
                items={OWNER_TYPE_OPTIONS}
              >
                <SelectTrigger aria-label="归属类型">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {OWNER_TYPE_OPTIONS.map((option) => (
                      <SelectItem key={option.value} value={option.value}>
                        {option.label}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            {ownerType === "account" ? (
              <Field>
                <FieldLabel>账号</FieldLabel>
                <Select
                  value={ownerAccountId}
                  onValueChange={(value) => setOwnerAccountId(value ?? "")}
                  items={accountItems}
                >
                  <SelectTrigger aria-label="选择账号">
                    <SelectValue placeholder="选择账号" />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {accountItems.map((item) => (
                        <SelectItem key={item.value} value={item.value}>
                          {item.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
                <FieldDescription>
                  {accountsQuery.isPending
                    ? "正在加载账号…"
                    : accountItems.length === 0
                      ? "没有可用账号（开放注册或管理员代开后可选）。"
                      : "只列出正常状态账号。"}
                </FieldDescription>
              </Field>
            ) : (
              <Field>
                <FieldLabel>AI 员工标识</FieldLabel>
                <Input
                  value={ownerRef}
                  placeholder="echo"
                  onChange={(event) => setOwnerRef(event.target.value)}
                />
                <FieldDescription>稳定标识（如 echo / lens）；地址默认取它。</FieldDescription>
              </Field>
            )}
            <Field>
              <FieldLabel>地址前缀（可选）</FieldLabel>
              <Input
                value={localPart}
                placeholder={ownerType === "account" ? "默认取用户名" : "默认取员工标识"}
                onChange={(event) => setLocalPart(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel>显示名（可选）</FieldLabel>
              <Input
                value={displayName}
                placeholder="如 Echo 客服"
                onChange={(event) => setDisplayName(event.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel>配额（MiB，可选）</FieldLabel>
              <Input
                type="number"
                inputMode="numeric"
                min={64}
                value={quotaMiB}
                placeholder="512"
                onChange={(event) => setQuotaMiB(event.target.value)}
              />
              <FieldDescription>默认 512 MiB；上限由服务端配置决定。</FieldDescription>
            </Field>
            {createMutation.error ? (
              <p className="text-sm text-destructive">
                {humanizeErrorMessage(createMutation.error, "邮箱开通失败，请稍后重试。")}
              </p>
            ) : null}
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setCreateOpen(false)}>
              取消
            </Button>
            <Button
              disabled={
                createMutation.isPending ||
                (ownerType === "account" ? !ownerAccountId : ownerRef.trim() === "")
              }
              onClick={submitCreate}
            >
              {createMutation.isPending ? "提交中…" : "提交开通"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <Dialog
        open={aliasTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setAliasTarget(null);
            setAliasInput("");
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>邮箱别名</DialogTitle>
            <DialogDescription>
              {aliasTarget?.address ?? ""} 的收信别名；只收不发。
            </DialogDescription>
          </DialogHeader>
          <div className="flex gap-2">
            <Input
              value={aliasInput}
              placeholder="hello"
              onChange={(event) => setAliasInput(event.target.value)}
            />
            <Button
              disabled={createAliasMutation.isPending || aliasInput.trim() === "" || !aliasTarget}
              onClick={() => {
                if (!aliasTarget) return;
                createAliasMutation.mutate(
                  { mailboxId: aliasTarget.id, address: aliasInput.trim() },
                  {
                    onSuccess: () => {
                      setAliasInput("");
                      toast.success("别名已添加");
                      void aliasesQuery.refetch();
                    },
                    onError: (error) =>
                      toast.error(humanizeErrorMessage(error, "别名添加失败，请稍后重试。")),
                  },
                );
              }}
            >
              添加
            </Button>
          </div>
          {aliasesQuery.isPending ? (
            <Skeleton className="h-16 w-full" />
          ) : aliasesQuery.isError ? (
            <ErrorState
              title="别名加载失败"
              message={humanizeErrorMessage(
                aliasesQuery.error,
                "别名暂时无法加载，请稍后重试。",
              )}
              code={
                aliasesQuery.error instanceof Error && "code" in aliasesQuery.error
                  ? String(aliasesQuery.error.code)
                  : null
              }
              onRetry={() => void aliasesQuery.refetch()}
            />
          ) : aliases.length === 0 ? (
            <p className="text-sm text-muted-foreground">
              还没有别名。输入前缀（如 hello）后点「添加」，即可得到一个只收不发的收信地址。
            </p>
          ) : (
            <ul className="flex flex-col gap-2">
              {aliases.map((alias) => (
                <li key={alias.id} className="flex items-center justify-between gap-2 rounded-md border p-2">
                  <span className="font-mono text-sm">{alias.address}</span>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`删除别名 ${alias.address}`}
                    disabled={deleteAliasMutation.isPending}
                    onClick={() => {
                      deleteAliasMutation.mutate(alias.id, {
                        onSuccess: () => {
                          toast.success("别名已删除");
                          void aliasesQuery.refetch();
                        },
                        onError: (error) =>
                          toast.error(humanizeErrorMessage(error, "别名删除失败，请稍后重试。")),
                      });
                    }}
                  >
                    <Trash2Icon />
                  </Button>
                </li>
              ))}
            </ul>
          )}
        </DialogContent>
      </Dialog>

      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title="删除工作邮箱"
        description={
          <>
            将删除 <span className="font-mono">{deleteTarget?.address ?? ""}</span> 及其邮件数据；
            此操作不可恢复。
          </>
        }
        confirmLabel="删除邮箱"
        confirmWord={deleteTarget?.address}
        confirmWordHint="键入完整邮箱地址以确认。"
        pending={deleteMutation.isPending}
        onConfirm={() => {
          if (!deleteTarget) return;
          deleteMutation.mutate(
            { id: deleteTarget.id, confirmAddress: deleteTarget.address },
            {
              onSuccess: () => {
                setDeleteTarget(null);
                toast.success("邮箱已删除");
                void query.refetch();
              },
              onError: (error) =>
                toast.error(humanizeErrorMessage(error, "邮箱删除失败，请稍后重试。")),
            },
          );
        }}
      />

      <Dialog
        open={resetTarget !== null}
        onOpenChange={(open) => {
          if (!open) {
            setResetTarget(null);
            resetMutation.reset();
          }
        }}
      >
        <DialogContent>
          <DialogHeader>
            <DialogTitle>设置邮箱密码</DialogTitle>
            <DialogDescription>
              {resetTarget?.address ?? ""}：管理员可生成一次性随机密码或手动设置独立密码；
              不能把邮箱密码设为用户的 Hive 密码。
            </DialogDescription>
          </DialogHeader>
          {resetTarget?.ownerType === "agent" ? (
            <div className="rounded-lg border bg-muted/40 p-3 text-xs leading-relaxed text-muted-foreground">
              <p className="font-medium text-foreground">AI 员工邮箱没有 Hive 账号，此密码用于邮件客户端，不能登录 Hive 控制台。</p>
              {resetTarget.client ? (
                <dl className="mt-2 grid grid-cols-[auto_1fr] gap-x-3 gap-y-1 font-mono">
                  <dt>IMAP</dt>
                  <dd>
                    {resetTarget.client.imapHost}:{resetTarget.client.imapPort}
                    {resetTarget.client.imapSecure ? "（SSL/TLS）" : "（STARTTLS）"}
                  </dd>
                  <dt>SMTP</dt>
                  <dd>
                    {resetTarget.client.smtpHost}:{resetTarget.client.submissionPort}
                    {resetTarget.client.smtpSecure ? "（SSL/TLS）" : "（STARTTLS）"}
                  </dd>
                  <dt>用户名</dt>
                  <dd>{resetTarget.client.username}</dd>
                </dl>
              ) : null}
            </div>
          ) : null}
          <Field>
            <FieldLabel>密码模式</FieldLabel>
            <RadioGroup
              value={resetMode}
              onValueChange={(value) => setResetMode(value as "random" | "manual")}
              aria-label="邮箱密码模式"
            >
              <label className="flex items-start gap-2 rounded-lg border p-3 text-sm">
                <RadioGroupItem value="random" className="mt-0.5" />
                <span>
                  <span className="font-medium">生成随机密码</span>
                  <span className="block text-muted-foreground">只显示一次，交给邮箱使用者。</span>
                </span>
              </label>
              <label className="flex items-start gap-2 rounded-lg border p-3 text-sm">
                <RadioGroupItem value="manual" className="mt-0.5" />
                <span>
                  <span className="font-medium">手动设置独立密码</span>
                  <span className="block text-muted-foreground">不返回明文，也不再跟随 Hive 改密。</span>
                </span>
              </label>
            </RadioGroup>
          </Field>
          {resetMode === "manual" ? (
            <>
              <Field>
                <FieldLabel htmlFor="admin-mail-new-password">新邮箱密码</FieldLabel>
                <Input
                  id="admin-mail-new-password"
                  type={showResetPassword ? "text" : "password"}
                  autoComplete="new-password"
                  value={resetPasswordValue}
                  onChange={(event) => setResetPasswordValue(event.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="admin-mail-confirm-password">确认新邮箱密码</FieldLabel>
                <Input
                  id="admin-mail-confirm-password"
                  type={showResetPassword ? "text" : "password"}
                  autoComplete="new-password"
                  value={resetPasswordConfirm}
                  onChange={(event) => setResetPasswordConfirm(event.target.value)}
                />
                <Button
                  type="button"
                  variant="ghost"
                  size="sm"
                  onClick={() => setShowResetPassword((value) => !value)}
                >
                  {showResetPassword ? <EyeOffIcon data-icon="inline-start" /> : <EyeIcon data-icon="inline-start" />}
                  {showResetPassword ? "隐藏密码" : "显示密码"}
                </Button>
              </Field>
            </>
          ) : null}
          {resetMutation.error ? (
            <p className="text-sm text-destructive">
                {humanizeErrorMessage(resetMutation.error, "邮箱密码设置失败，请稍后重试。")}
              </p>
          ) : null}
          <DialogFooter>
            <Button variant="outline" onClick={() => setResetTarget(null)}>
              取消
            </Button>
            <Button
              disabled={
                resetMutation.isPending ||
                (resetMode === "manual" &&
                  (resetPasswordValue.length < 10 ||
                    resetPasswordValue !== resetPasswordConfirm))
              }
              onClick={submitResetPassword}
            >
              {resetMutation.isPending ? "处理中…" : "保存"}
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <OneTimeSecretDialog
        open={secret !== null}
        onOpenChange={(open) => {
          if (!open) setSecret(null);
        }}
        title="邮箱密码已重置"
        description="把密码交给邮箱使用者；Hive 不会再次展示它。"
        fields={[{ label: "邮箱密码", value: secret ?? "" }]}
      />
    </>
  );

  function renderRowActions(mailbox: Mailbox, size: "icon-sm" | "icon-lg") {
    return (
      <RowActions label={`操作 ${mailbox.address}`} size={size}>
        {mailbox.ownerType === "agent" && mailbox.status === "active" ? (
          <DropdownMenuItem
            onClick={() => navigate(`/mail?mailbox=${encodeURIComponent(mailbox.id)}`)}
          >
            <MailOpenIcon />
            打开邮箱
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuItem
          disabled={mailbox.status !== "active" || resetMutation.isPending}
          onClick={() => openResetPassword(mailbox)}
        >
          <KeyRoundIcon />
          设置密码
        </DropdownMenuItem>
        <DropdownMenuItem onClick={() => setAliasTarget(mailbox)}>
          <AtSignIcon />
          管理别名
        </DropdownMenuItem>
        {mailbox.status === "active" ? (
          <DropdownMenuItem
            onClick={() => toggleStatus(mailbox)}
            disabled={updateMutation.isPending}
          >
            <BanIcon />
            停用
          </DropdownMenuItem>
        ) : null}
        {mailbox.status === "suspended" ? (
          <DropdownMenuItem
            onClick={() => toggleStatus(mailbox)}
            disabled={updateMutation.isPending}
          >
            <RotateCcwIcon />
            恢复
          </DropdownMenuItem>
        ) : null}
        <DropdownMenuSeparator />
        <DropdownMenuItem variant="destructive" onClick={() => setDeleteTarget(mailbox)}>
          <Trash2Icon />
          删除
        </DropdownMenuItem>
      </RowActions>
    );
  }
}

const MIB = 1024 * 1024;

function toMiB(bytes: number): string {
  return `${Math.round((bytes / MIB) * 10) / 10} MiB`;
}

/** 仅在服务端下发内存字段时展示；缺字段不伪造数值。 */
function memorySummary(data: {
  memoryUsedBytes?: number;
  memoryAllocBytes?: number;
  memorySysBytes?: number;
  memoryLimitBytes?: number;
}): string | null {
  const used = data.memoryUsedBytes ?? data.memoryAllocBytes ?? data.memorySysBytes;
  if (used === undefined) return null;
  if (data.memoryLimitBytes === undefined) return toMiB(used);
  return `${toMiB(used)} / ${toMiB(data.memoryLimitBytes)}`;
}

function MailHealthBar({ health }: { health: ReturnType<typeof useAdminMailHealth> }) {
  const retry = useAdminRetryMailJobs();
  if (health.isPending) return <Skeleton className="h-12 w-full" />;
  if (health.isError) {
    return (
      <Alert variant="destructive">
        <AlertTitle>邮件健康检查失败</AlertTitle>
        <AlertDescription>
          {humanizeErrorMessage(health.error, "健康检查暂时无法完成，请稍后重试。")}
        </AlertDescription>
      </Alert>
    );
  }
  const data = health.data;
  if (!data) return null;
  return (
    <Card>
      <CardContent className="flex flex-wrap items-center gap-x-4 gap-y-2 p-3 text-sm">
        <StatusBadge
          tone={data.engineOk ? "success" : "danger"}
          label={data.engineOk ? "引擎正常" : "引擎不可用"}
          description={data.engineError}
        />
        <span className={data.mxHost ? "text-muted-foreground" : "text-destructive"}>
          MX：{data.mxHost ?? data.mxError ?? "—"}
        </span>
        <span className={data.spfOk ? "text-muted-foreground" : "text-destructive"}>
          SPF：{data.spfOk ? "通过" : "缺失"}
        </span>
        <span className={data.dmarcOk ? "text-muted-foreground" : "text-destructive"}>
          DMARC：{data.dmarcOk ? "通过" : "缺失"}
        </span>
        <span className="text-muted-foreground">
          中继：{data.relayConfigured ? data.relayHost ?? "已配置" : "未配置"}
          {data.relayError ? `（${data.relayError}）` : data.relayOk ? "（连通）" : ""}
        </span>
        <span className="text-muted-foreground">
          出站限额：{data.dailySendLimit ? `${data.dailySendLimit} 封/日/邮箱` : "未启用"}
        </span>
        {memorySummary(data) ? (
          <span
            className={data.memoryWarning ? "text-destructive" : "text-muted-foreground"}
            title={data.memoryWarning ? "进程内存接近上限，建议检查邮件服务负载或调高内存限额。" : undefined}
          >
            内存：{memorySummary(data)}
            {data.memoryWarning ? "（接近上限）" : ""}
          </span>
        ) : null}
        <span className={data.failedJobs > 0 ? "text-destructive" : "text-muted-foreground"}>
          后台任务：待处理 {data.pendingJobs} / 失败 {data.failedJobs}
        </span>
        {data.failedJobs > 0 ? (
          <Button
            variant="outline"
            size="sm"
            disabled={retry.isPending}
            onClick={() =>
              retry.mutate(undefined, { onSuccess: () => void health.refetch() })
            }
          >
            {retry.isPending ? "重试中…" : "重试失败任务"}
          </Button>
        ) : null}
      </CardContent>
    </Card>
  );
}
