// FDE2E Hive web —— 域名管理 `/domains`（AliDNS 域名与解析记录）
//
// 权限门：进入需 domains:read（页面内 can 判定，保留 PageHeader 权限态）；写动作按
// domains:write 能力显示（admin 直通）。域名通道绑定通用阿里云 RAM 账户。
// 五态：加载骨架 / 引导式空态 / 错误可重试 / 权限不足 / 成功 toast。
import { useEffect, useState, type FormEvent } from "react";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  GlobeIcon,
  NetworkIcon,
  PencilIcon,
  PlusIcon,
  RefreshCcwIcon,
  SearchIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Item, ItemActions, ItemContent, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Separator } from "@/components/ui/separator";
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
import { CapabilityDenied, useCapabilities } from "@/lib/capability-gate";
import {
  useCreateDnsRecord,
  useCreateDomainChannel,
  useDeleteDnsRecord,
  useDeleteDomainChannel,
  useDnsDomains,
  useDnsRecords,
  useDomainsChannels,
  useDomainsRamAccounts,
  useTestDomainChannel,
  useUpdateDnsRecord,
  useUpdateDomainChannel,
} from "@/lib/domains-hooks";
import type {
  DnsRecord,
  DnsRecordInput,
  DomainChannel,
  DomainRamAccount,
} from "@/lib/domains-api";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useDebouncedValue } from "@/lib/hooks";

const PAGE_TITLE = "域名管理";
const DEFAULT_ENDPOINT_PLACEHOLDER = "https://alidns.aliyuncs.com/";
const DEFAULT_PAGE_SIZE = 20;
const DNS_TYPES = ["A", "AAAA", "CNAME", "TXT", "MX", "NS", "SRV", "CAA"] as const;
const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

const CHANNEL_STATUS: Record<string, { tone: "success" | "neutral"; label: string }> = {
  active: { tone: "success", label: "启用" },
  disabled: { tone: "neutral", label: "已停用" },
};

const RECORD_STATUS: Record<string, { tone: "success" | "neutral"; label: string }> = {
  ENABLE: { tone: "success", label: "启用" },
  DISABLE: { tone: "neutral", label: "停用" },
  active: { tone: "success", label: "启用" },
  disabled: { tone: "neutral", label: "停用" },
};

function channelStatusMeta(status: string) {
  return CHANNEL_STATUS[status] ?? { tone: "neutral" as const, label: status };
}

function recordStatusMeta(status: string) {
  return RECORD_STATUS[status] ?? { tone: "neutral" as const, label: status };
}

function isForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

function ramAccountLabel(account: DomainRamAccount): string {
  const statusLabel = account.status === "active" ? "启用" : "已停用";
  const mask = account.accessKeyIdMask || "••••••••";
  return `${account.name} · ${mask} · ${statusLabel}`;
}

/** 默认域名通道＝最高优先级的 active 通道（与后端 ActiveChannel 同序：priority
 *  DESC, createdAt ASC）；没有 active 通道时退回最高优先级通道，便于在页面上编辑启用。 */
function defaultDomainChannel(channels: DomainChannel[]): DomainChannel | null {
  const byPriority = [...channels].sort(
    (a, b) =>
      b.priority - a.priority || a.createdAt.localeCompare(b.createdAt) || a.id.localeCompare(b.id),
  );
  return byPriority.find((channel) => channel.status === "active") ?? byPriority[0] ?? null;
}

// ---------------------------------------------------------------------------
// channel dialog
// ---------------------------------------------------------------------------

type ChannelForm = {
  name: string;
  ramAccountId: string;
  endpoint: string;
  status: "active" | "disabled";
  priority: string;
};

const EMPTY_CHANNEL_FORM: ChannelForm = {
  name: "",
  ramAccountId: "",
  endpoint: "",
  status: "active",
  priority: "100",
};

function DomainChannelDialog({
  open,
  channel,
  onOpenChange,
}: {
  open: boolean;
  channel: DomainChannel | null;
  onOpenChange: (open: boolean) => void;
}) {
  const editing = channel !== null;
  const create = useCreateDomainChannel();
  const update = useUpdateDomainChannel();
  const ramAccounts = useDomainsRamAccounts(open);
  const [form, setForm] = useState<ChannelForm>(EMPTY_CHANNEL_FORM);
  const [formError, setFormError] = useState<string | null>(null);

  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${open ? "open" : "closed"}:${channel?.id ?? "new"}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    setForm(
      channel
        ? {
            name: channel.name,
            ramAccountId: channel.ramAccountId ?? "",
            endpoint: channel.endpoint ?? "",
            status: channel.status === "disabled" ? "disabled" : "active",
            priority: String(channel.priority),
          }
        : EMPTY_CHANNEL_FORM,
    );
    setFormError(null);
  }

  const accounts = ramAccounts.data?.items ?? [];
  const activeCount = accounts.filter((account) => account.status === "active").length;
  const nameError = form.name.trim() ? null : "名称不能为空";
  const ramError = form.ramAccountId ? null : "请选择 RAM 账户";
  const invalid = Boolean(nameError || ramError);
  const pending = create.isPending || update.isPending;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (invalid || pending) return;
    setFormError(null);
    const payload = {
      name: form.name.trim(),
      endpoint: form.endpoint.trim(),
      status: form.status,
      priority: Number(form.priority) || 0,
    };
    if (editing && channel) {
      update.mutate(
        {
          id: channel.id,
          input: {
            ...payload,
            // 仅在改绑时提交 ramAccountId：既存绑定停用后仍可改其它字段。
            ramAccountId:
              form.ramAccountId !== channel.ramAccountId ? form.ramAccountId : undefined,
          },
        },
        {
          onSuccess: () => {
            toast.success(`已更新通道 ${payload.name}`);
            onOpenChange(false);
          },
          onError: (error) => setFormError(errorMessage(error)),
        },
      );
      return;
    }
    create.mutate(
      { ...payload, provider: "aliyun", ramAccountId: form.ramAccountId },
      {
        onSuccess: () => {
          toast.success(`已创建通道 ${payload.name}`);
          onOpenChange(false);
        },
        onError: (error) => setFormError(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑域名通道" : "新建域名通道"}</DialogTitle>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <Field data-invalid={nameError ? true : undefined}>
            <FieldLabel htmlFor="domain-channel-name">名称</FieldLabel>
            <Input
              id="domain-channel-name"
              value={form.name}
              placeholder="如 主域名通道"
              autoComplete="off"
              aria-invalid={nameError ? true : undefined}
              onChange={(event) => setForm((f) => ({ ...f, name: event.target.value }))}
            />
            {nameError ? <FieldError>{nameError}</FieldError> : null}
          </Field>
          <Field data-invalid={ramError ? true : undefined}>
            <FieldLabel htmlFor="domain-channel-ram-account">RAM 账户</FieldLabel>
            <Select
              value={form.ramAccountId}
              onValueChange={(value) => value && setForm((f) => ({ ...f, ramAccountId: value }))}
              items={accounts.map((account) => ({
                label: ramAccountLabel(account),
                value: account.id,
              }))}
            >
              <SelectTrigger id="domain-channel-ram-account" className="w-full" aria-invalid={ramError ? true : undefined}>
                <SelectValue placeholder={ramAccounts.isPending ? "加载 RAM 账户…" : "选择 RAM 账户"} />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {accounts.map((account) => (
                    <SelectItem
                      key={account.id}
                      value={account.id}
                      label={ramAccountLabel(account)}
                      disabled={account.status !== "active"}
                    >
                      {ramAccountLabel(account)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {!ramAccounts.isPending && activeCount === 0 ? (
              <FieldDescription>请先在阿里云 RAM 管理登记账户</FieldDescription>
            ) : null}
          </Field>
          <Field>
            <FieldLabel htmlFor="domain-channel-endpoint">Endpoint（可选）</FieldLabel>
            <Input
              id="domain-channel-endpoint"
              value={form.endpoint}
              placeholder={DEFAULT_ENDPOINT_PLACEHOLDER}
              autoComplete="off"
              onChange={(event) => setForm((f) => ({ ...f, endpoint: event.target.value }))}
            />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="domain-channel-status">状态</FieldLabel>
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
                <SelectTrigger id="domain-channel-status" className="w-full">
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
            <Field>
              <FieldLabel htmlFor="domain-channel-priority">优先级（0–10000）</FieldLabel>
              <Input
                id="domain-channel-priority"
                type="number"
                min={0}
                max={10000}
                value={form.priority}
                onChange={(event) => setForm((f) => ({ ...f, priority: event.target.value }))}
              />
            </Field>
          </div>
          {formError ? <FieldError>{formError}</FieldError> : null}
          <DialogFooter>
            <Button type="button" variant="outline" className={TOUCH_BUTTON} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" className={TOUCH_BUTTON} disabled={invalid || pending}>
              {pending ? <Spinner /> : null}
              {editing ? "保存修改" : "创建通道"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// record dialog
// ---------------------------------------------------------------------------

type RecordForm = {
  rr: string;
  type: string;
  value: string;
  ttl: string;
  priority: string;
  line: string;
};

const EMPTY_RECORD_FORM: RecordForm = {
  rr: "",
  type: "A",
  value: "",
  ttl: "600",
  priority: "0",
  line: "default",
};

function RecordDialog({
  open,
  domainName,
  channelId,
  record,
  onOpenChange,
}: {
  open: boolean;
  domainName: string;
  channelId: string;
  record: DnsRecord | null;
  onOpenChange: (open: boolean) => void;
}) {
  const editing = record !== null;
  const create = useCreateDnsRecord();
  const update = useUpdateDnsRecord();
  const [form, setForm] = useState<RecordForm>(EMPTY_RECORD_FORM);
  const [formError, setFormError] = useState<string | null>(null);

  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${open ? "open" : "closed"}:${record?.recordId ?? "new"}:${domainName}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    setForm(
      record
        ? {
            rr: record.rr,
            type: record.type,
            value: record.value,
            ttl: String(record.ttl),
            priority: String(record.priority),
            line: record.line || "default",
          }
        : EMPTY_RECORD_FORM,
    );
    setFormError(null);
  }

  const rrError = form.rr.trim() ? null : "主机记录不能为空";
  const valueError = form.value.trim() ? null : "记录值不能为空";
  const invalid = Boolean(rrError || valueError);
  const pending = create.isPending || update.isPending;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (invalid || pending) return;
    setFormError(null);
    const input: DnsRecordInput = {
      channelId,
      rr: form.rr.trim(),
      type: form.type,
      value: form.value.trim(),
      ttl: Number(form.ttl) || 600,
      priority: Number(form.priority) || 0,
      line: form.line.trim() || "default",
    };
    if (editing && record) {
      update.mutate(
        { recordId: record.recordId, input },
        {
          onSuccess: () => {
            toast.success("已更新解析记录");
            onOpenChange(false);
          },
          onError: (error) => setFormError(errorMessage(error)),
        },
      );
      return;
    }
    create.mutate(
      { domainName, input },
      {
        onSuccess: () => {
          toast.success("已创建解析记录");
          onOpenChange(false);
        },
        onError: (error) => setFormError(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 w-[calc(100vw-2rem)] sm:max-w-lg overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑解析记录" : "新建解析记录"}</DialogTitle>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field data-invalid={rrError ? true : undefined}>
              <FieldLabel htmlFor="dns-record-rr">主机记录</FieldLabel>
              <Input
                id="dns-record-rr"
                value={form.rr}
                placeholder="www 或 @"
                autoComplete="off"
                aria-invalid={rrError ? true : undefined}
                onChange={(event) => setForm((f) => ({ ...f, rr: event.target.value }))}
              />
              {rrError ? <FieldError>{rrError}</FieldError> : null}
            </Field>
            <Field>
              <FieldLabel htmlFor="dns-record-type">类型</FieldLabel>
              <Select
                value={form.type}
                onValueChange={(value) => value && setForm((f) => ({ ...f, type: value }))}
                items={DNS_TYPES.map((type) => ({ label: type, value: type }))}
              >
                <SelectTrigger id="dns-record-type" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    {DNS_TYPES.map((type) => (
                      <SelectItem key={type} value={type} label={type}>
                        {type}
                      </SelectItem>
                    ))}
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
          </div>
          <Field data-invalid={valueError ? true : undefined}>
            <FieldLabel htmlFor="dns-record-value">记录值</FieldLabel>
            <Input
              id="dns-record-value"
              value={form.value}
              placeholder="203.0.113.10 或 host.example.com"
              autoComplete="off"
              aria-invalid={valueError ? true : undefined}
              onChange={(event) => setForm((f) => ({ ...f, value: event.target.value }))}
            />
            {valueError ? <FieldError>{valueError}</FieldError> : null}
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="dns-record-ttl">TTL</FieldLabel>
              <Input
                id="dns-record-ttl"
                type="number"
                min={1}
                value={form.ttl}
                onChange={(event) => setForm((f) => ({ ...f, ttl: event.target.value }))}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="dns-record-priority">优先级</FieldLabel>
              <Input
                id="dns-record-priority"
                type="number"
                min={0}
                value={form.priority}
                onChange={(event) => setForm((f) => ({ ...f, priority: event.target.value }))}
              />
            </Field>
          </div>
          <Field>
            <FieldLabel htmlFor="dns-record-line">线路</FieldLabel>
            <Input
              id="dns-record-line"
              value={form.line}
              placeholder="default"
              autoComplete="off"
              onChange={(event) => setForm((f) => ({ ...f, line: event.target.value }))}
            />
          </Field>
          {formError ? <FieldError>{formError}</FieldError> : null}
          <DialogFooter>
            <Button type="button" variant="outline" className={TOUCH_BUTTON} onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" className={TOUCH_BUTTON} disabled={invalid || pending}>
              {pending ? <Spinner /> : null}
              {editing ? "保存修改" : "创建记录"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// records section
// ---------------------------------------------------------------------------

function RecordsSection({
  channelId,
  domainName,
  canWrite,
  isMobile,
}: {
  channelId: string;
  domainName: string;
  canWrite: boolean;
  isMobile: boolean;
}) {
  const [rrInput, setRrInput] = useState("");
  const [valueInput, setValueInput] = useState("");
  const [typeFilter, setTypeFilter] = useState("all");
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(DEFAULT_PAGE_SIZE);
  const rrKeyword = useDebouncedValue(rrInput.trim(), 400);
  const valueKeyword = useDebouncedValue(valueInput.trim(), 400);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<DnsRecord | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DnsRecord | null>(null);
  const remove = useDeleteDnsRecord();

  useEffect(() => {
    setRrInput("");
    setValueInput("");
    setTypeFilter("all");
    setPage(1);
  }, [domainName, channelId]);
  useEffect(() => {
    setPage(1);
  }, [rrKeyword, valueKeyword, typeFilter]);

  const recordsQuery = useDnsRecords(domainName, {
    channelId,
    rrKeyword: rrKeyword || undefined,
    typeKeyword: typeFilter === "all" ? undefined : typeFilter,
    valueKeyword: valueKeyword || undefined,
    page,
    pageSize,
  });
  const items = recordsQuery.data?.items ?? [];
  const total = recordsQuery.data?.total ?? 0;
  const filtered = Boolean(rrKeyword || valueKeyword || typeFilter !== "all");

  const clearFilters = () => {
    setRrInput("");
    setValueInput("");
    setTypeFilter("all");
    setPage(1);
  };

  const openCreate = () => {
    setEditing(null);
    setDialogOpen(true);
  };
  const openEdit = (record: DnsRecord) => {
    setEditing(record);
    setDialogOpen(true);
  };

  const hrefFor = (nextPage: number, nextPageSize: number) => {
    const params = new URLSearchParams();
    params.set("channelId", channelId);
    params.set("domain", domainName);
    if (nextPage > 1) params.set("page", String(nextPage));
    if (nextPageSize !== DEFAULT_PAGE_SIZE) params.set("pageSize", String(nextPageSize));
    return `/domains?${params.toString()}`;
  };

  return (
    <Card>
      <CardHeader className="flex flex-row items-start justify-between gap-3">
        <CardTitle>{`解析记录 · ${domainName}`}</CardTitle>
        {canWrite ? (
          <Button size="sm" className={TOUCH_BUTTON} onClick={openCreate}>
            <PlusIcon data-icon="inline-start" />
            新建记录
          </Button>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <div className="max-w-xs">
            <InputGroup>
              <InputGroupAddon align="inline-start">
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                value={rrInput}
                placeholder="搜索主机记录"
                aria-label="搜索主机记录"
                onChange={(event) => setRrInput(event.target.value)}
              />
            </InputGroup>
          </div>
          <div className="w-36">
            <Select
              value={typeFilter}
              onValueChange={(value) => value && setTypeFilter(value)}
              items={[
                { label: "全部类型", value: "all" },
                ...DNS_TYPES.map((type) => ({ label: type, value: type })),
              ]}
            >
              <SelectTrigger className="w-full" aria-label="记录类型">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="all">全部类型</SelectItem>
                  {DNS_TYPES.map((type) => (
                    <SelectItem key={type} value={type} label={type}>
                      {type}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
          <div className="max-w-xs">
            <InputGroup>
              <InputGroupAddon align="inline-start">
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                value={valueInput}
                placeholder="搜索记录值"
                aria-label="搜索记录值"
                onChange={(event) => setValueInput(event.target.value)}
              />
            </InputGroup>
          </div>
        </div>

        {recordsQuery.isPending ? (
          isMobile ? (
            <MobileCardSkeleton rows={3} />
          ) : (
            <Table>
              <TableBody>
                <TableSkeletonRows rows={3} columns={8} />
              </TableBody>
            </Table>
          )
        ) : recordsQuery.isError ? (
          <ErrorState
            title="解析记录暂时无法加载"
            message={errorMessage(recordsQuery.error)}
            onRetry={() => void recordsQuery.refetch()}
          />
        ) : items.length === 0 ? (
          <EmptyState
            icon={<NetworkIcon />}
            title={filtered ? "没有匹配的解析记录" : "还没有解析记录"}
            description={filtered ? undefined : "当前域名下没有解析记录。"}
            action={
              filtered ? (
                <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={clearFilters}>
                  清除筛选
                </Button>
              ) : canWrite ? (
                <Button size="sm" className={TOUCH_BUTTON} onClick={openCreate}>
                  <PlusIcon data-icon="inline-start" />
                  新建记录
                </Button>
              ) : undefined
            }
          />
        ) : isMobile ? (
          <MobileCardList>
            {items.map((record) => {
              const meta = recordStatusMeta(record.status);
              return (
                <Item key={record.recordId} variant="outline" role="listitem">
                  <ItemContent className="min-w-0">
                    <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                      <ItemTitle className="min-w-0 truncate font-mono">{record.rr}</ItemTitle>
                      <Badge variant="outline">{record.type}</Badge>
                      <StatusBadge tone={meta.tone} label={meta.label} />
                    </div>
                    <p className="font-mono text-xs text-muted-foreground break-all">
                      {record.value}
                    </p>
                    <p className="text-xs text-muted-foreground">
                      线路 {record.line || "default"} · TTL {record.ttl} · 优先级 {record.priority}
                    </p>
                  </ItemContent>
                  {canWrite ? (
                    <ItemActions>
                      <div className="flex flex-wrap justify-end gap-1.5">
                        <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={() => openEdit(record)}>
                          <PencilIcon data-icon="inline-start" />
                          编辑
                        </Button>
                        <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={() => setDeleteTarget(record)}>
                          <Trash2Icon data-icon="inline-start" />
                          删除记录
                        </Button>
                      </div>
                    </ItemActions>
                  ) : null}
                </Item>
              );
            })}
          </MobileCardList>
        ) : (
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>主机记录</TableHead>
                <TableHead>类型</TableHead>
                <TableHead>记录值</TableHead>
                <TableHead>线路</TableHead>
                <TableHead>TTL</TableHead>
                <TableHead>优先级</TableHead>
                <TableHead>状态</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((record) => {
                const meta = recordStatusMeta(record.status);
                return (
                  <TableRow key={record.recordId}>
                    <TableCell className="font-mono text-xs">{record.rr}</TableCell>
                    <TableCell>
                      <Badge variant="outline">{record.type}</Badge>
                    </TableCell>
                    <TableCell className="max-w-md break-all font-mono text-xs">
                      {record.value}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      {record.line || "default"}
                    </TableCell>
                    <TableCell className="tabular-nums">{record.ttl}</TableCell>
                    <TableCell className="tabular-nums">{record.priority}</TableCell>
                    <TableCell>
                      <StatusBadge tone={meta.tone} label={meta.label} />
                    </TableCell>
                    <TableCell className="text-right">
                      {canWrite ? (
                        <div className="flex flex-wrap justify-end gap-1.5">
                          <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={() => openEdit(record)}>
                            <PencilIcon data-icon="inline-start" />
                            编辑
                          </Button>
                          <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={() => setDeleteTarget(record)}>
                            <Trash2Icon data-icon="inline-start" />
                            删除记录
                          </Button>
                        </div>
                      ) : (
                        <span className="text-xs text-muted-foreground">—</span>
                      )}
                    </TableCell>
                  </TableRow>
                );
              })}
            </TableBody>
          </Table>
        )}

        <DataPagination
          page={page}
          pageSize={pageSize}
          total={total}
          hrefFor={hrefFor}
          onPageChange={setPage}
          onPageSizeChange={(next) => {
            setPageSize(next);
            setPage(1);
          }}
        />

        <RecordDialog
          open={dialogOpen}
          domainName={domainName}
          channelId={channelId}
          record={editing}
          onOpenChange={setDialogOpen}
        />
        <ConfirmDestructive
          open={deleteTarget !== null}
          onOpenChange={(next) => {
            if (!next) setDeleteTarget(null);
          }}
          title="删除解析记录"
          description={
            <>
              将删除记录「{deleteTarget ? `${deleteTarget.rr}.${domainName}` : ""}」。
            </>
          }
          confirmLabel="删除记录"
          pending={remove.isPending}
          onConfirm={() => {
            if (!deleteTarget) return;
            remove.mutate(
              { recordId: deleteTarget.recordId, channelId },
              {
                onSuccess: () => {
                  toast.success("已删除解析记录");
                  setDeleteTarget(null);
                },
                onError: (err) => toast.error(errorMessage(err)),
              },
            );
          }}
        />
      </CardContent>
    </Card>
  );
}

// ---------------------------------------------------------------------------
// page
// ---------------------------------------------------------------------------

export function DomainsPage() {
  const isMobile = useIsMobile(1024);
  const { can, isLoading: capabilitiesLoading } = useCapabilities();
  const canRead = can("domains:read");
  const canWrite = can("domains:write");
  const readEnabled = !capabilitiesLoading && canRead;

  const channelsQuery = useDomainsChannels(readEnabled);
  const channels = channelsQuery.data?.items ?? [];
  const [selectedChannelId, setSelectedChannelId] = useState<string | null>(null);
  const defaultChannel = defaultDomainChannel(channels);
  const activeChannel =
    channels.find((channel) => channel.id === selectedChannelId) ?? defaultChannel;
  const activeChannelId = activeChannel?.id ?? null;
  const activeChannelUsable = activeChannel?.status === "active";

  const [domainSearchInput, setDomainSearchInput] = useState("");
  const [domainPage, setDomainPage] = useState(1);
  const [domainPageSize, setDomainPageSize] = useState(DEFAULT_PAGE_SIZE);
  const domainKeyword = useDebouncedValue(domainSearchInput.trim(), 400);
  const [selectedDomain, setSelectedDomain] = useState<string | null>(null);

  useEffect(() => {
    setDomainSearchInput("");
    setDomainPage(1);
    setSelectedDomain(null);
  }, [activeChannelId]);
  useEffect(() => {
    setDomainPage(1);
  }, [domainKeyword]);

  const domainsQuery = useDnsDomains(
    {
      channelId: activeChannelId ?? undefined,
      keyword: domainKeyword || undefined,
      page: domainPage,
      pageSize: domainPageSize,
    },
    readEnabled && Boolean(activeChannelId) && activeChannelUsable,
  );
  const domains = domainsQuery.data?.items ?? [];
  const domainsTotal = domainsQuery.data?.total ?? 0;

  const test = useTestDomainChannel();
  const removeChannel = useDeleteDomainChannel();
  const [channelDialogOpen, setChannelDialogOpen] = useState(false);
  const [editingChannel, setEditingChannel] = useState<DomainChannel | null>(null);
  const [deleteChannelTarget, setDeleteChannelTarget] = useState<DomainChannel | null>(null);

  const openCreateChannel = () => {
    setEditingChannel(null);
    setChannelDialogOpen(true);
  };
  const openEditChannel = (channel: DomainChannel) => {
    setEditingChannel(channel);
    setChannelDialogOpen(true);
  };

  const domainHrefFor = (nextPage: number, nextPageSize: number) => {
    const params = new URLSearchParams();
    if (activeChannelId) params.set("channelId", activeChannelId);
    if (domainKeyword) params.set("keyword", domainKeyword);
    if (nextPage > 1) params.set("page", String(nextPage));
    if (nextPageSize !== DEFAULT_PAGE_SIZE) params.set("pageSize", String(nextPageSize));
    const qs = params.toString();
    return qs ? `/domains?${qs}` : "/domains";
  };

  const clearDomainSearch = () => {
    setDomainSearchInput("");
    setDomainPage(1);
  };

  if (capabilitiesLoading) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={PAGE_TITLE} />
        {isMobile ? (
          <MobileCardSkeleton rows={3} />
        ) : (
          <Table>
            <TableBody>
              <TableSkeletonRows rows={3} columns={4} />
            </TableBody>
          </Table>
        )}
      </div>
    );
  }

  if (!canRead) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={PAGE_TITLE} />
        <CapabilityDenied
          need="domains:read"
          title="无法查看域名管理"
          description="查看域名管理需要「读取域名」能力；请联系管理员授权。"
        />
      </div>
    );
  }

  const channelsForbidden = isForbidden(channelsQuery.error);

  return (
    <div className="flex flex-col gap-4" data-app="domains">
      <PageHeader
        title={PAGE_TITLE}
        actions={
          <Button
            variant="outline"
            className={TOUCH_BUTTON}
            onClick={() => {
              void channelsQuery.refetch();
              if (activeChannelId) void domainsQuery.refetch();
            }}
          >
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
        }
      />

      {channelsQuery.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={3} />
        ) : (
          <Table>
            <TableBody>
              <TableSkeletonRows rows={3} columns={4} />
            </TableBody>
          </Table>
        )
      ) : channelsForbidden ? (
        <CapabilityDenied
          need="domains:read"
          title="无法查看域名管理"
          description="查看域名管理需要「读取域名」能力；请联系管理员授权。"
        />
      ) : channelsQuery.isError ? (
        <ErrorState
          title="域名通道暂时无法加载"
          message={errorMessage(channelsQuery.error)}
          onRetry={() => void channelsQuery.refetch()}
        />
      ) : channels.length === 0 ? (
        <EmptyState
          icon={<NetworkIcon />}
          title="还没有域名通道"
          description="绑定阿里云 RAM 账户后读取域名与解析记录。"
          action={
            canWrite ? (
              <Button className={TOUCH_BUTTON} onClick={openCreateChannel}>
                <PlusIcon data-icon="inline-start" />
                新建通道
              </Button>
            ) : undefined
          }
        />
      ) : (
        <>
          <Card>
            <CardHeader className="flex flex-row items-start justify-between gap-3">
              <CardTitle>域名通道</CardTitle>
              {canWrite ? (
                <Button size="sm" className={TOUCH_BUTTON} onClick={openCreateChannel}>
                  <PlusIcon data-icon="inline-start" />
                  新建通道
                </Button>
              ) : null}
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              <div className="flex flex-wrap gap-2">
                {channels.map((channel) => {
                  const meta = channelStatusMeta(channel.status);
                  const active = channel.id === activeChannel?.id;
                  return (
                    <Button
                      key={channel.id}
                      size="sm"
                      variant={active ? "default" : "outline"}
                      className={TOUCH_BUTTON}
                      onClick={() => setSelectedChannelId(channel.id)}
                    >
                      <span className="flex min-w-0 flex-wrap items-center gap-1.5">
                        <span className="truncate">{channel.name}</span>
                        <StatusBadge tone={meta.tone} label={meta.label} />
                        <span className="font-mono text-xs opacity-80">
                          {channel.accessKeyIdMask || "••••••••"}
                        </span>
                      </span>
                    </Button>
                  );
                })}
              </div>
              {activeChannel ? (
                <>
                  <Separator />
                  <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
                    <span>优先级 {activeChannel.priority}</span>
                    <span className="break-all font-mono text-xs">
                      {activeChannel.endpoint || "默认 Endpoint"}
                    </span>
                    {activeChannel.lastCheckedAt ? (
                      <span className="text-xs">
                        最近检测 {formatDateTime(activeChannel.lastCheckedAt)} ·{" "}
                        {activeChannel.lastCheckOk === true
                          ? "成功"
                          : activeChannel.lastCheckOk === false
                            ? "失败"
                            : "结果未知"}
                      </span>
                    ) : null}
                  </div>
                  {activeChannel.status === "disabled" ? (
                    <Alert variant="destructive">
                      <AlertTitle>通道已停用</AlertTitle>
                      <AlertDescription>
                        停用的通道不会用于域名查询；选择一个已启用的通道，或编辑该通道并将其启用。
                      </AlertDescription>
                    </Alert>
                  ) : null}
                  {canWrite ? (
                    <div className="flex flex-wrap justify-end gap-1.5">
                      <Button
                        size="sm"
                        variant="outline"
                        className={TOUCH_BUTTON}
                        disabled={test.isPending}
                        onClick={() =>
                          test.mutate(activeChannel.id, {
                            onSuccess: (result) =>
                              toast.success(
                                `通道连通（${result.provider}，${result.latencyMs} ms）`,
                              ),
                            onError: (err) => toast.error(errorMessage(err)),
                          })
                        }
                      >
                        测试
                      </Button>
                      <Button
                        size="sm"
                        variant="outline"
                        className={TOUCH_BUTTON}
                        onClick={() => openEditChannel(activeChannel)}
                      >
                        <PencilIcon data-icon="inline-start" />
                        编辑
                      </Button>
                      <Button
                        size="sm"
                        variant="outline"
                        className={TOUCH_BUTTON}
                        onClick={() => setDeleteChannelTarget(activeChannel)}
                      >
                        <Trash2Icon data-icon="inline-start" />
                        删除通道
                      </Button>
                    </div>
                  ) : null}
                </>
              ) : null}
            </CardContent>
          </Card>

          <Card>
            <CardHeader className="flex flex-row items-start justify-between gap-3">
              <CardTitle>域名</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              <div className="max-w-sm">
                <InputGroup>
                  <InputGroupAddon align="inline-start">
                    <SearchIcon />
                  </InputGroupAddon>
                  <InputGroupInput
                    value={domainSearchInput}
                    placeholder="搜索域名"
                    aria-label="搜索域名"
                    onChange={(event) => setDomainSearchInput(event.target.value)}
                  />
                </InputGroup>
              </div>

              {!activeChannelUsable ? (
                <EmptyState
                  icon={<NetworkIcon />}
                  title="当前域名通道已停用"
                  description="选择一个已启用的通道，或编辑该通道并将其启用后再查看域名。"
                />
              ) : domainsQuery.isPending ? (
                isMobile ? (
                  <MobileCardSkeleton rows={3} />
                ) : (
                  <Table>
                    <TableBody>
                      <TableSkeletonRows rows={3} columns={3} />
                    </TableBody>
                  </Table>
                )
              ) : domainsQuery.isError ? (
                <ErrorState
                  title="域名列表暂时无法加载"
                  message={errorMessage(domainsQuery.error)}
                  onRetry={() => void domainsQuery.refetch()}
                />
              ) : domains.length === 0 ? (
                <EmptyState
                  icon={<GlobeIcon />}
                  title={domainKeyword ? "没有匹配的域名" : "还没有域名"}
                  description={
                    domainKeyword ? "换个关键词再试。" : "当前通道下没有可管理的域名。"
                  }
                  action={
                    domainKeyword ? (
                      <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={clearDomainSearch}>
                        清除搜索
                      </Button>
                    ) : (
                      <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={() => void domainsQuery.refetch()}>
                        <RefreshCcwIcon data-icon="inline-start" />
                        刷新
                      </Button>
                    )
                  }
                />
              ) : isMobile ? (
                <MobileCardList>
                  {domains.map((domain) => {
                    const active = domain.domainName === selectedDomain;
                    return (
                      <Item key={domain.domainId} variant="outline" role="listitem">
                        <ItemContent className="min-w-0">
                          <ItemTitle className="min-w-0 truncate font-mono">
                            {domain.domainName}
                          </ItemTitle>
                          <p className="font-mono text-xs text-muted-foreground break-all">
                            {domain.domainId}
                          </p>
                        </ItemContent>
                        <ItemActions>
                          <Button
                            size="sm"
                            variant={active ? "default" : "outline"}
                            className={TOUCH_BUTTON}
                            onClick={() => setSelectedDomain(domain.domainName)}
                          >
                            查看记录
                          </Button>
                        </ItemActions>
                      </Item>
                    );
                  })}
                </MobileCardList>
              ) : (
                <Table>
                  <TableHeader>
                    <TableRow>
                      <TableHead>域名</TableHead>
                      <TableHead>域名 ID</TableHead>
                      <TableHead className="text-right">操作</TableHead>
                    </TableRow>
                  </TableHeader>
                  <TableBody>
                    {domains.map((domain) => {
                      const active = domain.domainName === selectedDomain;
                      return (
                        <TableRow key={domain.domainId}>
                          <TableCell className="font-mono text-xs">{domain.domainName}</TableCell>
                          <TableCell className="font-mono text-xs text-muted-foreground">
                            {domain.domainId}
                          </TableCell>
                          <TableCell className="text-right">
                            <Button
                              size="sm"
                              variant={active ? "default" : "outline"}
                              className={TOUCH_BUTTON}
                              onClick={() => setSelectedDomain(domain.domainName)}
                            >
                              查看记录
                            </Button>
                          </TableCell>
                        </TableRow>
                      );
                    })}
                  </TableBody>
                </Table>
              )}

              <DataPagination
                page={domainPage}
                pageSize={domainPageSize}
                total={domainsTotal}
                hrefFor={domainHrefFor}
                onPageChange={setDomainPage}
                onPageSizeChange={(next) => {
                  setDomainPageSize(next);
                  setDomainPage(1);
                }}
              />
            </CardContent>
          </Card>

          {selectedDomain && activeChannelId && activeChannelUsable ? (
            <RecordsSection
              channelId={activeChannelId}
              domainName={selectedDomain}
              canWrite={canWrite}
              isMobile={isMobile}
            />
          ) : null}
        </>
      )}

      <DomainChannelDialog
        open={channelDialogOpen}
        channel={editingChannel}
        onOpenChange={setChannelDialogOpen}
      />
      <ConfirmDestructive
        open={deleteChannelTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteChannelTarget(null);
        }}
        title="删除域名通道"
        description={<>将删除通道「{deleteChannelTarget?.name ?? ""}」。</>}
        confirmLabel="删除通道"
        pending={removeChannel.isPending}
        onConfirm={() => {
          if (!deleteChannelTarget) return;
          removeChannel.mutate(deleteChannelTarget.id, {
            onSuccess: () => {
              toast.success(`已删除通道 ${deleteChannelTarget.name}`);
              setDeleteChannelTarget(null);
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
    </div>
  );
}
