// FDE2E Hive web —— 阿里云 RAM 凭据池 /aliyun-ram（仅管理员，由路由 AdminOnly 兜底）
//
// 分层作业台：左「凭据池」表（使用情况聚合可跳转 /sms、/domains），右「服务绑定」「最近凭据测试」
// 聚合卡。密钥只写不读：列表只显示掩码，编辑时「更换 AccessKey」折叠、留空保持不变。
// 五态：加载骨架 / 引导式空态 / 错误重试 / 成功 / 无权限（AdminOnly 兜底）。
import { Fragment, useState, type ReactNode } from "react";
import { Link } from "react-router";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  ChevronRightIcon,
  KeyRoundIcon,
  MessageSquareIcon,
  NetworkIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  SearchIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Collapsible,
  CollapsibleContent,
  CollapsibleTrigger,
} from "@/components/ui/collapsible";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemMedia,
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
import type {
  AliyunRamAccount,
  AliyunRamAccountCreateInput,
  AliyunRamAccountUpdateInput,
} from "@/lib/aliyun-ram-api";
import {
  useAliyunRamAccounts,
  useCreateAliyunRamAccount,
  useDeleteAliyunRamAccount,
  useTestAliyunRamAccount,
  useUpdateAliyunRamAccount,
} from "@/lib/aliyun-ram-hooks";
import { errorInfo, errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";

const PAGE_TITLE = "阿里云 RAM";

const RAM_STATUS: Record<string, { tone: "success" | "warning" | "danger" | "neutral" | "info"; label: string }> = {
  active: { tone: "success", label: "启用" },
  disabled: { tone: "neutral", label: "已停用" },
};

function statusMeta(status: string) {
  return RAM_STATUS[status] ?? { tone: "neutral" as const, label: status };
}

function checkMeta(item: AliyunRamAccount): { tone: "success" | "danger" | "neutral"; label: string } | null {
  if (!item.lastCheckedAt) return null;
  if (item.lastCheckOk === true) return { tone: "success", label: "凭据有效" };
  if (item.lastCheckOk === false) return { tone: "danger", label: "校验失败" };
  return { tone: "neutral", label: "结果未知" };
}

type UsageEntry = {
  key: string;
  label: string;
  count: number;
  to?: string;
  icon?: ReactNode;
};

function usageEntries(item: AliyunRamAccount): UsageEntry[] {
  const counts = new Map<string, { label: string; count: number; to?: string; icon?: ReactNode }>();
  for (const entry of item.usedBy) {
    const key = entry.service === "sms" ? "sms" : entry.service === "domain" || entry.service === "domains" ? "domain" : entry.service;
    const meta =
      key === "sms"
        ? { label: "短信通道", to: "/sms", icon: <MessageSquareIcon /> }
        : key === "domain"
          ? { label: "域名通道", to: "/domains", icon: <NetworkIcon /> }
          : { label: entry.service, to: undefined, icon: undefined };
    const current = counts.get(key);
    counts.set(key, { ...meta, count: (current?.count ?? 0) + entry.count });
  }
  return [...counts.entries()].map(([key, value]) => ({ key, ...value }));
}

function usageBreakdown(item: AliyunRamAccount): string {
  return item.usedBy
    .map((entry) => `${entry.service}/${entry.resource}：${entry.count}`)
    .join(" · ");
}

function UsageLinks({ item }: { item: AliyunRamAccount }) {
  const entries = usageEntries(item);
  if (entries.length === 0) {
    return <span className="text-xs text-muted-foreground">未绑定</span>;
  }
  return (
    <div className="flex flex-wrap items-center gap-x-2 gap-y-1" title={usageBreakdown(item) || undefined}>
      {entries.map((entry, index) => (
        <Fragment key={entry.key}>
          {index > 0 ? (
            <span className="text-xs text-muted-foreground" aria-hidden="true">
              ·
            </span>
          ) : null}
          {entry.to ? (
            <Link
              to={entry.to}
              className="inline-flex items-center gap-1 text-xs font-medium underline underline-offset-4"
            >
              <span className="[&_svg]:size-3">{entry.icon}</span>
              {entry.label} {entry.count}
            </Link>
          ) : (
            <span className="text-xs">
              {entry.label} {entry.count}
            </span>
          )}
        </Fragment>
      ))}
    </div>
  );
}

function CheckResult({ item }: { item: AliyunRamAccount }) {
  const meta = checkMeta(item);
  if (!item.lastCheckedAt || !meta) {
    return <StatusBadge tone="neutral" label="未检测" />;
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <span className="text-xs text-muted-foreground">{formatDateTime(item.lastCheckedAt)}</span>
      <StatusBadge tone={meta.tone} label={meta.label} />
    </div>
  );
}

function bindingCounts(items: AliyunRamAccount[]) {
  let sms = 0;
  let domain = 0;
  for (const item of items) {
    for (const entry of item.usedBy) {
      if (entry.service === "sms") sms += entry.count;
      else if (entry.service === "domain" || entry.service === "domains") domain += entry.count;
    }
  }
  return { sms, domain };
}

// ---------------------------------------------------------------------------
// create / edit dialog
// ---------------------------------------------------------------------------

type RamForm = {
  name: string;
  description: string;
  accessKeyId: string;
  accessKeySecret: string;
  status: "active" | "disabled";
};

const EMPTY_RAM_FORM: RamForm = {
  name: "",
  description: "",
  accessKeyId: "",
  accessKeySecret: "",
  status: "active",
};

function AliyunRamDialog({
  open,
  account,
  onOpenChange,
}: {
  open: boolean;
  account: AliyunRamAccount | null;
  onOpenChange: (open: boolean) => void;
}) {
  const editing = account !== null;
  const create = useCreateAliyunRamAccount();
  const update = useUpdateAliyunRamAccount();
  const [form, setForm] = useState<RamForm>(EMPTY_RAM_FORM);
  const [formError, setFormError] = useState<string | null>(null);
  const [keyOpen, setKeyOpen] = useState(false);

  // Re-seed the form when the dialog opens or the target changes.
  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${open ? "open" : "closed"}:${account?.id ?? "new"}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    setKeyOpen(false);
    setForm(
      account
        ? {
            name: account.name,
            description: account.description,
            accessKeyId: "",
            accessKeySecret: "",
            status: account.status,
          }
        : EMPTY_RAM_FORM,
    );
    setFormError(null);
  }

  const hasAccessKeyId = form.accessKeyId.trim() !== "";
  const hasAccessKeySecret = form.accessKeySecret.trim() !== "";
  const pairMismatch = hasAccessKeyId !== hasAccessKeySecret;
  const nameError = form.name.trim() ? null : "账户名称不能为空";
  const keyError = editing
    ? pairMismatch
      ? "AccessKeyId 与 AccessKeySecret 必须同时提供"
      : null
    : !hasAccessKeyId || !hasAccessKeySecret
      ? "新账户需要填写 AccessKeyId 与 AccessKeySecret"
      : null;
  const invalid = Boolean(nameError || keyError);
  const pending = create.isPending || update.isPending;

  const submit = () => {
    if (invalid || pending) return;
    setFormError(null);
    const name = form.name.trim();
    const description = form.description.trim();
    if (editing && account) {
      const patch: AliyunRamAccountUpdateInput = {
        name,
        description,
        status: form.status,
      };
      if (hasAccessKeyId && hasAccessKeySecret) {
        patch.accessKeyId = form.accessKeyId.trim();
        patch.accessKeySecret = form.accessKeySecret.trim();
      }
      update.mutate(
        { id: account.id, input: patch },
        {
          onSuccess: () => {
            toast.success(`已更新 ${name}`);
            onOpenChange(false);
          },
          onError: (error) => setFormError(errorMessage(error)),
        },
      );
      return;
    }
    const input: AliyunRamAccountCreateInput = {
      name,
      description,
      accessKeyId: form.accessKeyId.trim(),
      accessKeySecret: form.accessKeySecret.trim(),
      status: form.status,
    };
    create.mutate(input, {
      onSuccess: () => {
        toast.success(`已新增 ${name}`);
        onOpenChange(false);
      },
      onError: (error) => setFormError(errorMessage(error)),
    });
  };

  const keyFields = (
    <div className="grid gap-3 sm:grid-cols-2">
      <Field data-invalid={keyError ? true : undefined}>
        <FieldLabel htmlFor="aliyun-ram-access-key-id">AccessKeyId</FieldLabel>
        <Input
          id="aliyun-ram-access-key-id"
          value={form.accessKeyId}
          autoComplete="off"
          placeholder={editing ? "留空保持不变" : "LTAI…"}
          aria-invalid={keyError ? true : undefined}
          onChange={(event) => setForm((f) => ({ ...f, accessKeyId: event.target.value }))}
        />
      </Field>
      <Field data-invalid={keyError ? true : undefined}>
        <FieldLabel htmlFor="aliyun-ram-access-key-secret">AccessKeySecret</FieldLabel>
        <Input
          id="aliyun-ram-access-key-secret"
          type="password"
          value={form.accessKeySecret}
          autoComplete="new-password"
          placeholder={editing ? "留空保持不变" : "填写 AccessKeySecret"}
          aria-invalid={keyError ? true : undefined}
          onChange={(event) => setForm((f) => ({ ...f, accessKeySecret: event.target.value }))}
        />
        {keyError ? <FieldError>{keyError}</FieldError> : null}
      </Field>
    </div>
  );

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 w-[calc(100vw-2rem)] sm:max-w-xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑 RAM 账户" : "新增 RAM 账户"}</DialogTitle>
          {editing && account ? (
            <DialogDescription>
              {account.name} · {account.secretsConfigured ? account.accessKeyIdMask || "••••••••" : "未配置"}
            </DialogDescription>
          ) : null}
        </DialogHeader>
        {formError ? (
          <Alert variant="destructive">
            <AlertTitle>{editing ? "保存失败" : "创建失败"}</AlertTitle>
            <AlertDescription>{formError}</AlertDescription>
          </Alert>
        ) : null}
        <form
          className="flex min-w-0 flex-col gap-3"
          noValidate
          onSubmit={(event) => {
            event.preventDefault();
            submit();
          }}
        >
          <FieldGroup className="gap-3">
            <div className="grid gap-3 sm:grid-cols-2">
              <Field data-invalid={nameError ? true : undefined}>
                <FieldLabel htmlFor="aliyun-ram-name">名称</FieldLabel>
                <Input
                  id="aliyun-ram-name"
                  value={form.name}
                  placeholder="如 短信主账号"
                  autoComplete="off"
                  aria-invalid={nameError ? true : undefined}
                  onChange={(event) => setForm((f) => ({ ...f, name: event.target.value }))}
                />
                {nameError ? <FieldError>{nameError}</FieldError> : null}
              </Field>
              <Field>
                <FieldLabel htmlFor="aliyun-ram-status">状态</FieldLabel>
                <Select
                  value={form.status}
                  onValueChange={(value) =>
                    setForm((f) => ({
                      ...f,
                      status: value === "disabled" ? "disabled" : "active",
                    }))
                  }
                  items={[
                    { label: "启用", value: "active" },
                    { label: "已停用", value: "disabled" },
                  ]}
                >
                  <SelectTrigger id="aliyun-ram-status" className="w-full">
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="active">启用</SelectItem>
                      <SelectItem value="disabled">已停用</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
            </div>
            <Field>
              <FieldLabel htmlFor="aliyun-ram-description">描述（可选）</FieldLabel>
              <Textarea
                id="aliyun-ram-description"
                value={form.description}
                placeholder="用途、负责人等备注"
                maxLength={500}
                onChange={(event) => setForm((f) => ({ ...f, description: event.target.value }))}
              />
            </Field>
            {editing ? (
              <Collapsible open={keyOpen} onOpenChange={setKeyOpen}>
                <CollapsibleTrigger
                  render={
                    <Button
                      type="button"
                      variant="ghost"
                      size="sm"
                      className="group w-full justify-between"
                    />
                  }
                >
                  <span className="flex items-center gap-1">
                    <ChevronRightIcon
                      data-icon="inline-start"
                      className="transition-transform group-data-[panel-open]:rotate-90"
                    />
                    更换 AccessKey
                  </span>
                  <span className="text-xs font-normal text-muted-foreground">留空保持不变</span>
                </CollapsibleTrigger>
                <CollapsibleContent className="pt-3">{keyFields}</CollapsibleContent>
              </Collapsible>
            ) : (
              keyFields
            )}
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={invalid || pending}>
              {pending ? <Spinner /> : null}
              {editing ? "保存修改" : "创建账户"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// page sub-blocks
// ---------------------------------------------------------------------------

function accountActions({
  item,
  testingId,
  testPending,
  onTest,
  onEdit,
  onDelete,
}: {
  item: AliyunRamAccount;
  testingId: string | null;
  testPending: boolean;
  onTest: (item: AliyunRamAccount) => void;
  onEdit: (item: AliyunRamAccount) => void;
  onDelete: (item: AliyunRamAccount) => void;
}) {
  return (
    <div className="flex flex-wrap justify-end gap-1.5">
      <Button
        variant="outline"
        size="sm"
        aria-label={`测试 ${item.name}`}
        disabled={testPending || testingId === item.id}
        onClick={() => onTest(item)}
      >
        {testingId === item.id ? (
          <Spinner data-icon="inline-start" />
        ) : (
          <RefreshCwIcon data-icon="inline-start" />
        )}
        测试
      </Button>
      <Button
        variant="outline"
        size="sm"
        aria-label={`编辑 ${item.name}`}
        onClick={() => onEdit(item)}
      >
        <PencilIcon data-icon="inline-start" />
        编辑
      </Button>
      <Button
        variant="destructive"
        size="sm"
        aria-label={`删除 ${item.name}`}
        onClick={() => onDelete(item)}
      >
        <Trash2Icon data-icon="inline-start" />
        删除
      </Button>
    </div>
  );
}

function ServiceBindingsCard({ items }: { items: AliyunRamAccount[] }) {
  const counts = bindingCounts(items);
  const rows: Array<{ key: string; title: string; count: number; to: string; icon: ReactNode }> = [
    { key: "sms", title: "短信服务", count: counts.sms, to: "/sms", icon: <MessageSquareIcon /> },
    { key: "domain", title: "域名管理", count: counts.domain, to: "/domains", icon: <NetworkIcon /> },
  ];
  return (
    <Card>
      <CardHeader>
        <CardTitle>服务绑定</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-1">
        {rows.map((row) => (
          <Item key={row.key} variant="default">
            <ItemMedia variant="icon">{row.icon}</ItemMedia>
            <ItemContent>
              <ItemTitle>{row.title}</ItemTitle>
              <ItemDescription>{row.count} 个通道</ItemDescription>
            </ItemContent>
            <ItemActions>
              <Button
                variant="ghost"
                size="sm"
                render={<Link to={row.to} />}
                nativeButton={false}
                aria-label={`查看${row.title}`}
              >
                查看
                <ChevronRightIcon data-icon="inline-end" />
              </Button>
            </ItemActions>
          </Item>
        ))}
      </CardContent>
    </Card>
  );
}

function LatestCheckCard({ items }: { items: AliyunRamAccount[] }) {
  const latest =
    items
      .filter((item) => item.lastCheckedAt)
      .sort(
        (a, b) =>
          new Date(b.lastCheckedAt ?? 0).getTime() - new Date(a.lastCheckedAt ?? 0).getTime(),
      )[0] ?? null;
  const meta = latest ? checkMeta(latest) : null;
  return (
    <Card>
      <CardHeader>
        <CardTitle className="flex flex-wrap items-center gap-2">
          最近凭据测试
          {meta ? <StatusBadge tone={meta.tone} label={meta.label} /> : null}
        </CardTitle>
      </CardHeader>
      <CardContent>
        {latest ? (
          <dl className="flex flex-col gap-2.5 text-sm">
            <div className="flex flex-col gap-0.5">
              <dt className="text-xs text-muted-foreground">账户</dt>
              <dd>{latest.name}</dd>
            </div>
            <div className="flex flex-col gap-0.5">
              <dt className="text-xs text-muted-foreground">探测接口</dt>
              <dd className="font-mono text-xs">STS GetCallerIdentity</dd>
            </div>
            <div className="flex flex-col gap-0.5">
              <dt className="text-xs text-muted-foreground">检测时间</dt>
              <dd>{formatDateTime(latest.lastCheckedAt)}</dd>
            </div>
          </dl>
        ) : (
          <p className="text-sm text-muted-foreground">未检测</p>
        )}
      </CardContent>
    </Card>
  );
}

function LoadingPool() {
  return (
    <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_18.5rem]" role="status" aria-busy="true">
      <Card>
        <CardHeader>
          <CardTitle>凭据池</CardTitle>
        </CardHeader>
        <CardContent>
          <Table>
            <TableBody>
              <TableSkeletonRows rows={3} columns={6} />
            </TableBody>
          </Table>
        </CardContent>
      </Card>
      <div className="grid gap-4 lg:grid-cols-2 xl:grid-cols-1">
        <Card>
          <CardHeader>
            <CardTitle>服务绑定</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <Skeleton className="h-10 w-full" />
            <Skeleton className="h-10 w-full" />
          </CardContent>
        </Card>
        <Card>
          <CardHeader>
            <CardTitle>最近凭据测试</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-2">
            <Skeleton className="h-4 w-24" />
            <Skeleton className="h-4 w-40" />
            <Skeleton className="h-4 w-32" />
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

const STATUS_FILTERS: Array<{ value: "all" | "active" | "disabled"; label: string }> = [
  { value: "all", label: "全部" },
  { value: "active", label: "启用" },
  { value: "disabled", label: "已停用" },
];

// ---------------------------------------------------------------------------
// page
// ---------------------------------------------------------------------------

export function AliyunRamPage() {
  const isMobile = useIsMobile(1024);
  const accounts = useAliyunRamAccounts();
  const test = useTestAliyunRamAccount();
  const remove = useDeleteAliyunRamAccount();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<AliyunRamAccount | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<AliyunRamAccount | null>(null);
  const [testingId, setTestingId] = useState<string | null>(null);
  const [statusFilter, setStatusFilter] = useState<"all" | "active" | "disabled">("all");
  const [query, setQuery] = useState("");
  const items = accounts.data?.items ?? [];
  const loading = accounts.isPending;

  const activeCount = items.filter((item) => item.status === "active").length;
  const disabledCount = items.filter((item) => item.status === "disabled").length;
  const boundCount = items.filter((item) => item.usedBy.length > 0).length;
  const meta = loading
    ? "加载中…"
    : accounts.isError
      ? "加载失败"
      : items.length === 0
        ? "0 个账户"
        : `${items.length} 个账户 · 启用 ${activeCount} · 已停用 ${disabledCount} · 已绑定 ${boundCount}`;

  const needle = query.trim().toLowerCase();
  const filteredItems = items.filter((item) => {
    if (statusFilter !== "all" && item.status !== statusFilter) return false;
    if (!needle) return true;
    return [item.name, item.description, item.accessKeyIdMask].some((value) =>
      value.toLowerCase().includes(needle),
    );
  });
  const visibleItems = isMobile ? items : filteredItems;

  const openCreate = () => {
    setEditing(null);
    setDialogOpen(true);
  };
  const openEdit = (item: AliyunRamAccount) => {
    setEditing(item);
    setDialogOpen(true);
  };
  const runTest = (item: AliyunRamAccount) => {
    setTestingId(item.id);
    test.mutate(item.id, {
      onSuccess: (result) => {
        toast.success(`凭据有效（${result.provider}，${result.latencyMs} ms）`);
      },
      onError: (error) => toast.error(errorMessage(error)),
      onSettled: () => setTestingId(null),
    });
  };

  const actionsFor = (item: AliyunRamAccount) =>
    accountActions({
      item,
      testingId,
      testPending: test.isPending,
      onTest: runTest,
      onEdit: openEdit,
      onDelete: setDeleteTarget,
    });

  const showHeaderCreate = !accounts.isError && (loading || items.length > 0);
  const boundReason = deleteTarget
    ? usageEntries(deleteTarget)
        .map((entry) => `${entry.label} ${entry.count}`)
        .join(" · ")
    : "";
  const deleteBlocked = Boolean(deleteTarget && deleteTarget.usedBy.length > 0);

  return (
    <div className="flex flex-col gap-4" data-app="aliyun-ram">
      <PageHeader
        title={
          <span className="flex flex-wrap items-center gap-2">
            {PAGE_TITLE}
            <Badge variant="outline">仅管理员</Badge>
          </span>
        }
        description={meta}
        actions={
          showHeaderCreate ? (
            <Button onClick={openCreate} disabled={loading}>
              {loading ? <Spinner data-icon="inline-start" /> : <PlusIcon data-icon="inline-start" />}
              新增账户
            </Button>
          ) : undefined
        }
      />

      {accounts.isError ? (
        <ErrorState
          title="阿里云 RAM 账户列表暂时无法加载"
          message={errorInfo(accounts.error).message}
          hint={errorInfo(accounts.error).hint}
          code={errorInfo(accounts.error).code}
          onRetry={() => void accounts.refetch()}
        />
      ) : loading ? (
        <LoadingPool />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<KeyRoundIcon />}
          title="还没有 RAM 账户"
          description="短信通道与域名通道都从这里取凭据。"
          action={
            <Button onClick={openCreate}>
              <PlusIcon data-icon="inline-start" />
              新增账户
            </Button>
          }
          secondaryAction={
            <Button variant="outline" render={<Link to="/sms" />} nativeButton={false}>
              前往短信服务
            </Button>
          }
        />
      ) : (
        <div className="grid gap-4 xl:grid-cols-[minmax(0,1fr)_18.5rem]">
          <Card>
            <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-2">
              <div className="flex items-center gap-2">
                <CardTitle>凭据池</CardTitle>
                <Badge variant="secondary">共 {items.length} 个</Badge>
              </div>
              <div className="hidden flex-wrap items-center gap-2 lg:flex">
                <InputGroup>
                  <InputGroupAddon>
                    <SearchIcon />
                  </InputGroupAddon>
                  <InputGroupInput
                    aria-label="搜索账户"
                    placeholder="搜索账户"
                    value={query}
                    onChange={(event) => setQuery(event.target.value)}
                  />
                </InputGroup>
                <div className="flex items-center gap-1">
                  {STATUS_FILTERS.map((filter) => (
                    <Button
                      key={filter.value}
                      variant={statusFilter === filter.value ? "secondary" : "outline"}
                      size="sm"
                      aria-pressed={statusFilter === filter.value}
                      onClick={() => setStatusFilter(filter.value)}
                    >
                      {filter.label}
                    </Button>
                  ))}
                </div>
              </div>
            </CardHeader>
            <CardContent>
              {isMobile ? (
                <MobileCardList>
                  {visibleItems.map((item) => {
                    const meta = statusMeta(item.status);
                    const check = checkMeta(item);
                    return (
                      <Item key={item.id} variant="outline" role="listitem">
                        <ItemContent className="min-w-0">
                          <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                            <ItemTitle className="min-w-0 truncate">{item.name}</ItemTitle>
                            <StatusBadge tone={meta.tone} label={meta.label} />
                          </div>
                          {item.description ? (
                            <ItemDescription>{item.description}</ItemDescription>
                          ) : null}
                          <p className="font-mono text-xs text-muted-foreground">
                            {item.secretsConfigured
                              ? item.accessKeyIdMask || "••••••••"
                              : "未配置 AccessKey"}
                          </p>
                          <UsageLinks item={item} />
                          <p className="text-xs text-muted-foreground">
                            最近检测：
                            {check
                              ? `${formatDateTime(item.lastCheckedAt)} · ${check.label}`
                              : "未检测"}
                          </p>
                        </ItemContent>
                        <ItemActions>{actionsFor(item)}</ItemActions>
                      </Item>
                    );
                  })}
                </MobileCardList>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>名称 / 描述</TableHead>
                      <TableHead>AccessKeyId</TableHead>
                      <TableHead>状态</TableHead>
                      <TableHead>使用情况</TableHead>
                      <TableHead>最近检测</TableHead>
                      <TableHead className="text-right">操作</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {visibleItems.length === 0 ? (
                      <TableStateRow columns={6}>
                        <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
                          没有匹配的账户
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => {
                              setQuery("");
                              setStatusFilter("all");
                            }}
                          >
                            清除筛选
                          </Button>
                        </div>
                      </TableStateRow>
                    ) : null}
                    {visibleItems.map((item) => {
                      const meta = statusMeta(item.status);
                      return (
                        <TableRow key={item.id}>
                          <TableCell>
                            <div className="flex flex-col gap-0.5">
                              <span className="font-medium">{item.name}</span>
                              <span className="text-xs text-muted-foreground">
                                {item.description || "—"}
                              </span>
                            </div>
                          </TableCell>
                          <TableCell>
                            {item.secretsConfigured ? (
                              <span className="font-mono text-xs">
                                {item.accessKeyIdMask || "••••••••"}
                              </span>
                            ) : (
                              <Badge variant="secondary">未配置</Badge>
                            )}
                          </TableCell>
                          <TableCell>
                            <StatusBadge tone={meta.tone} label={meta.label} />
                          </TableCell>
                          <TableCell>
                            <UsageLinks item={item} />
                          </TableCell>
                          <TableCell>
                            <CheckResult item={item} />
                          </TableCell>
                          <TableCell>
                            <div className="flex justify-end">{actionsFor(item)}</div>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              )}
            </CardContent>
          </Card>
          <div className="grid gap-4 lg:grid-cols-2 xl:grid-cols-1">
            <ServiceBindingsCard items={items} />
            <LatestCheckCard items={items} />
          </div>
        </div>
      )}

      <AliyunRamDialog open={dialogOpen} account={editing} onOpenChange={setDialogOpen} />
      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title="删除 RAM 账户？"
        description={
          deleteTarget
            ? deleteBlocked
              ? `将删除「${deleteTarget.name}」（${deleteTarget.accessKeyIdMask || "无凭据"}）。仍有服务绑定该阿里云 RAM 账户（${boundReason}），不能删除。`
              : `将删除「${deleteTarget.name}」（${deleteTarget.accessKeyIdMask || "无凭据"}）。`
            : ""
        }
        confirmLabel="删除账户"
        confirmDisabled={deleteBlocked}
        pending={remove.isPending}
        onConfirm={() => {
          if (!deleteTarget || deleteBlocked) return;
          remove.mutate(deleteTarget.id, {
            onSuccess: () => {
              toast.success(`已删除 ${deleteTarget.name}`);
              setDeleteTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </div>
  );
}
