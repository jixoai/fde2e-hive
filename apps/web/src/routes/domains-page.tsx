// FDE2E Hive web —— 域名管理 `/domains`（AliDNS DNS 控制台）
//
// 权限门：进入需 domains:read（页面内 can 判定，保留 PageHeader 权限态）；写动作按
// domains:write 能力显示（admin 直通）。域名通道绑定通用阿里云 RAM 账户。
// 结构：页头（标题 + 通道/域名元信息 + 刷新）→ 通道上下文条（通道选择 / 绑定 RAM /
// 通道状态 / 测试 / 编辑 / 删除 / 新建通道）→ 双栏工作台（左域名列表，右解析记录：
// 搜索 / 类型筛选 chips / 表格或移动卡片 / 新建 / 编辑 / 删除）。
// 五态：加载骨架 / 引导式空态 / 错误可重试 / 权限不足 / 成功 toast。
import { withUrlTokenQuery } from "@/lib/url-token";
import { useUrlPagination } from "@/lib/list-params";
import { useCallback, useEffect, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Link, useSearchParams } from "react-router";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  ChevronRightIcon,
  ExternalLinkIcon,
  GlobeIcon,
  KeyRoundIcon,
  NetworkIcon,
  PencilIcon,
  PlusIcon,
  RefreshCcwIcon,
  SearchIcon,
  SearchXIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { PaginationFooter } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button, buttonVariants } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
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
import { CapabilityDenied, useCapabilities } from "@/lib/capability-gate";
import { hiveOrigin } from "@/lib/entry";
import { useEntry } from "@/lib/entry-context";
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
import { useDebouncedValue, useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";

const PAGE_TITLE = "域名管理";
const DEFAULT_ENDPOINT_PLACEHOLDER = "https://alidns.aliyuncs.com/";
const DNS_TYPES = ["A", "AAAA", "CNAME", "TXT", "MX", "NS", "SRV", "CAA"] as const;
const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";
const TTL_MIN = 600;
const TTL_MAX = 86400;
const TTL_ERROR = "TTL 须在 600–86400 秒";

const CHANNEL_STATUS: Record<string, { tone: "success" | "neutral"; label: string }> = {
  active: { tone: "success", label: "通道正常" },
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

function channelOptionLabel(channel: DomainChannel): string {
  return `${channel.name} · 优先级 ${channel.priority}`;
}

/** 入口感知的 RAM 账户管理链接：hive 入口走内部路由 /aliyun-ram；accounts 入口
 * 路由表没有 /aliyun-ram，改指向 hive 域的 RAM 页面，避免死链。 */
function RamAdminLink({ className, children }: { className: string; children: ReactNode }) {
  const entry = useEntry();
  if (entry === "hive") {
    return (
      <Link to="/aliyun-ram" className={className}>
        {children}
      </Link>
    );
  }
  return (
    <a href={withUrlTokenQuery(`${hiveOrigin()}/aliyun-ram`)} className={className}>
      {children}
    </a>
  );
}

/** 显式 TTL 必须是 600–86400 的整数；空/NaN/小数/越界统一拒绝。 */
function ttlErrorFor(raw: string): string | null {
  const trimmed = raw.trim();
  if (!trimmed) return TTL_ERROR;
  const value = Number(trimmed);
  if (!Number.isInteger(value) || value < TTL_MIN || value > TTL_MAX) return TTL_ERROR;
  return null;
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
  const isAdmin = isAdminAccount(useMe().data?.account.role);
  const [form, setForm] = useState<ChannelForm>(EMPTY_CHANNEL_FORM);
  const [formError, setFormError] = useState<string | null>(null);
  const [ramTouched, setRamTouched] = useState(false);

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
    setRamTouched(false);
  }

  const accounts = ramAccounts.data?.items ?? [];
  const activeCount = accounts.filter((account) => account.status === "active").length;
  const nameError = form.name.trim() ? null : "名称不能为空";
  const ramError = form.ramAccountId ? null : "请选择 RAM 账户";
  const invalid = Boolean(nameError || ramError);
  const pending = create.isPending || update.isPending;

  const submit = (event: FormEvent) => {
    event.preventDefault();
    setRamTouched(true);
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
      <DialogContent layout="split">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑域名通道" : "新建域名通道"}</DialogTitle>
          {editing && channel ? (
            <DialogDescription>
              {channel.name} · {channel.ramAccountName || "未绑定"} ·{" "}
              <span className="font-mono">{channel.accessKeyIdMask || "••••••••"}</span>
            </DialogDescription>
          ) : null}
        </DialogHeader>
        <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col" noValidate>
        <DialogBody>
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
          <Field data-invalid={ramTouched && ramError ? true : undefined}>
            <FieldLabel htmlFor="domain-channel-ram-account">RAM 账户</FieldLabel>
            <Select
              value={form.ramAccountId || null}
              onValueChange={(value) => {
                if (!value) return;
                setRamTouched(true);
                setForm((f) => ({ ...f, ramAccountId: value }));
              }}
              onOpenChange={(next) => {
                if (!next) setRamTouched(true);
              }}
              items={accounts.map((account) => ({
                label: ramAccountLabel(account),
                value: account.id,
              }))}
            >
              <SelectTrigger
                id="domain-channel-ram-account"
                className="w-full"
                aria-invalid={ramTouched && ramError ? true : undefined}
                onBlur={() => setRamTouched(true)}
              >
                <SelectValue
                  placeholder={ramAccounts.isPending ? "加载 RAM 账户…" : "选择 RAM 账户"}
                />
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
            {ramTouched && ramError ? <FieldError>{ramError}</FieldError> : null}
            {!ramAccounts.isPending && activeCount === 0 ? (
              <FieldDescription>
                请先在阿里云 RAM 管理登记账户
                {isAdmin ? (
                  <>
                    {" "}
                    <RamAdminLink className="inline-flex items-center gap-1 font-medium underline underline-offset-4">
                      管理 RAM 账户
                      <ExternalLinkIcon className="size-3" aria-hidden="true" />
                    </RamAdminLink>
                  </>
                ) : null}
              </FieldDescription>
            ) : isAdmin ? (
              <RamAdminLink className="inline-flex w-fit items-center gap-1 text-xs font-medium underline underline-offset-4">
                管理 RAM 账户
                <ExternalLinkIcon className="size-3" aria-hidden="true" />
              </RamAdminLink>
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
          </DialogBody>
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
  ttl: String(TTL_MIN),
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
  // 编辑历史记录（可能 TTL < 600）时，未改动的 TTL 保持原值：不校验、提交时省略，
  // 服务端省略 ttl 即保持原值；仅当用户显式改动 TTL 才按 600–86400 校验。
  const initialTtl = record ? String(record.ttl) : null;
  const ttlDirty = initialTtl === null || form.ttl !== initialTtl;
  const ttlError = ttlDirty ? ttlErrorFor(form.ttl) : null;
  const invalid = Boolean(rrError || valueError || ttlError);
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
      priority: Number(form.priority) || 0,
      line: form.line.trim() || "default",
      // 新建：显式提供校验过的 TTL；编辑：仅当 TTL 改动时提供，未改省略（服务端保持原值）。
      ...(initialTtl === null || form.ttl !== initialTtl ? { ttl: Number(form.ttl) } : {}),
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
      <DialogContent layout="split" className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑解析记录" : "新建解析记录"}</DialogTitle>
          <DialogDescription className="font-mono">{domainName}</DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex min-h-0 flex-1 flex-col" noValidate>
        <DialogBody>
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
          <div className="grid gap-4 sm:grid-cols-3">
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
            <Field data-invalid={ttlError ? true : undefined}>
              <FieldLabel htmlFor="dns-record-ttl">TTL</FieldLabel>
              <Input
                id="dns-record-ttl"
                type="number"
                min={TTL_MIN}
                max={TTL_MAX}
                step={1}
                value={form.ttl}
                aria-invalid={ttlError ? true : undefined}
                onChange={(event) => setForm((f) => ({ ...f, ttl: event.target.value }))}
              />
              {ttlError ? <FieldError>{ttlError}</FieldError> : null}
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
          {formError ? <FieldError>{formError}</FieldError> : null}
          </DialogBody>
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
// channel context bar
// ---------------------------------------------------------------------------

type RamDisplay = {
  name: string;
  mask: string;
  status: "active" | "disabled";
};

function ChannelContextBar({
  channels,
  activeChannel,
  ramDisplay,
  canWrite,
  isAdmin,
  testPending,
  onSelectChannel,
  onTest,
  onEdit,
  onDelete,
  onCreate,
}: {
  channels: DomainChannel[];
  activeChannel: DomainChannel;
  ramDisplay: RamDisplay;
  canWrite: boolean;
  isAdmin: boolean;
  testPending: boolean;
  onSelectChannel: (channelId: string) => void;
  onTest: () => void;
  onEdit: () => void;
  onDelete: () => void;
  onCreate: () => void;
}) {
  const meta = channelStatusMeta(activeChannel.status);
  const ramStatusActive = ramDisplay.status === "active";
  return (
    <Card role="region" aria-label="域名通道">
      <CardContent className="flex flex-wrap items-center gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <span className="whitespace-nowrap text-xs text-muted-foreground">域名通道</span>
          <div className="w-56 max-w-full">
            <Select
              value={activeChannel.id}
              onValueChange={(value) => value && onSelectChannel(value)}
              items={channels.map((channel) => ({
                label: channelOptionLabel(channel),
                value: channel.id,
              }))}
            >
              <SelectTrigger
                id="domain-channel-select"
                className="w-full max-md:h-11 pointer-coarse:h-11"
                aria-label="选择域名通道"
              >
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {channels.map((channel) => (
                    <SelectItem
                      key={channel.id}
                      value={channel.id}
                      label={channelOptionLabel(channel)}
                    >
                      {channelOptionLabel(channel)}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
        </div>

        <div className="flex min-w-0 flex-wrap items-center gap-1.5 text-xs text-muted-foreground">
          <KeyRoundIcon className="size-3.5" aria-hidden="true" />
          <span className="min-w-0 truncate">{ramDisplay.name}</span>
          <span aria-hidden="true">·</span>
          <span className="font-mono">{ramDisplay.mask}</span>
          <StatusBadge
            tone={ramStatusActive ? "success" : "danger"}
            label={ramStatusActive ? "启用" : "账户已停用"}
          />
          {isAdmin ? (
            <RamAdminLink className="inline-flex items-center gap-1 font-medium underline underline-offset-4">
              管理 RAM 账户
              <ExternalLinkIcon className="size-3" aria-hidden="true" />
            </RamAdminLink>
          ) : null}
        </div>

        <div className="ml-auto flex flex-wrap items-center gap-1.5">
          <StatusBadge tone={meta.tone} label={meta.label} />
          {canWrite ? (
            <>
              <Button size="sm" variant="outline" className={TOUCH_BUTTON} disabled={testPending} onClick={onTest}>
                <RefreshCcwIcon data-icon="inline-start" />
                测试
              </Button>
              <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={onEdit}>
                <PencilIcon data-icon="inline-start" />
                编辑
              </Button>
              <Button size="sm" variant="outline" className={TOUCH_BUTTON} onClick={onDelete}>
                <Trash2Icon data-icon="inline-start" />
                删除通道
              </Button>
              <Button size="sm" className={TOUCH_BUTTON} onClick={onCreate}>
                <PlusIcon data-icon="inline-start" />
                新建通道
              </Button>
            </>
          ) : null}
        </div>
      </CardContent>
    </Card>
  );
}

// ---------------------------------------------------------------------------
// records panel
// ---------------------------------------------------------------------------

function RecordsPanel({
  channelId,
  domainName,
  keyword,
  canWrite,
  isMobile,
  paginationActive,
  onActivate,
}: {
  channelId: string;
  domainName: string;
  keyword: string;
  canWrite: boolean;
  isMobile: boolean;
  /** 活动列表＝解析记录（同页双列表只挂一个 PaginationFooter，指针/焦点进入本面板即切换）。 */
  paginationActive: boolean;
  onActivate: () => void;
}) {
  const [rrInput, setRrInput] = useState("");
  const [valueInput, setValueInput] = useState("");
  const [typeFilter, setTypeFilter] = useState("all");
  /* 记录分页以 URL 为单一真相（page/pageSize；默认值不写 URL）：PaginationFooter 真实链接可分享/直开。 */
  const { page, pageSize, setPage, setPageSize, resetPage, hrefFor } = useUrlPagination({
    basePath: "/domains",
    /* 同路由双列表：记录分页用独立键，避免翻记录把域名列表也带到第 2 页。 */
    pageKey: "recordsPage",
    pageSizeKey: "recordsPageSize",
    /* 直开链接须还原到同一通道与域名及域名搜索（默认通道不写 URL）。 */
    extraParams: () => ({
      channelId: channelId,
      domain: domainName,
      keyword: keyword || undefined,
    }),
  });
  const rrKeyword = useDebouncedValue(rrInput.trim(), 400);
  const valueKeyword = useDebouncedValue(valueInput.trim(), 400);

  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<DnsRecord | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<DnsRecord | null>(null);
  const remove = useDeleteDnsRecord();

  const initialRecordsKey = useRef(`${channelId}|${domainName}`);
  useEffect(() => {
    const key = `${channelId}|${domainName}`;
    if (initialRecordsKey.current === key) return;
    initialRecordsKey.current = key;
    setRrInput("");
    setValueInput("");
    setTypeFilter("all");
    resetPage();
  }, [domainName, channelId, resetPage]);
  const initialRecordFilter = useRef(`${rrKeyword}|${valueKeyword}|${typeFilter}`);
  useEffect(() => {
    const key = `${rrKeyword}|${valueKeyword}|${typeFilter}`;
    if (initialRecordFilter.current === key) return;
    initialRecordFilter.current = key;
    resetPage();
  }, [rrKeyword, valueKeyword, typeFilter, resetPage]);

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
    resetPage();
  };

  const openCreate = () => {
    setEditing(null);
    setDialogOpen(true);
  };
  const openEdit = (record: DnsRecord) => {
    setEditing(record);
    setDialogOpen(true);
  };


  const pagination = !recordsQuery.isError ? (
    <PaginationFooter
      page={page}
      pageSize={pageSize}
      total={total}
      hrefFor={hrefFor}
      onPageChange={setPage}
      onPageSizeChange={setPageSize}
    />
  ) : null;

  return (
    <>
    <Card
      role="region"
      aria-label="解析记录"
      data-domain-name={domainName}
      className="min-w-0"
      onPointerEnter={onActivate}
      onPointerDown={onActivate}
      onFocusCapture={onActivate}
    >
      <CardHeader className="flex flex-row flex-wrap items-center justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <CardTitle className="min-w-0 truncate font-mono">{domainName}</CardTitle>
          <Badge variant="secondary" className="tabular-nums">
            {total} 条记录
          </Badge>
        </div>
        {canWrite ? (
          <Button size="sm" className={TOUCH_BUTTON} onClick={openCreate}>
            <PlusIcon data-icon="inline-start" />
            新建记录
          </Button>
        ) : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="flex flex-col gap-2">
          <div className="flex flex-col gap-2 sm:flex-row sm:flex-wrap sm:items-center">
            <div className="min-w-0 sm:max-w-xs">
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
            <div className="min-w-0 sm:max-w-xs">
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
          <div role="group" aria-label="记录类型" className="flex flex-wrap items-center gap-1.5">
            <Button
              size="xs"
              variant={typeFilter === "all" ? "secondary" : "outline"}
              aria-pressed={typeFilter === "all"}
              onClick={() => setTypeFilter("all")}
            >
              全部
            </Button>
            {DNS_TYPES.map((type) => (
              <Button
                key={type}
                size="xs"
                variant={typeFilter === type ? "secondary" : "outline"}
                aria-pressed={typeFilter === type}
                onClick={() => setTypeFilter(type)}
              >
                {type}
              </Button>
            ))}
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
        ) : isForbidden(recordsQuery.error) ? (
          <CapabilityDenied
            need="domains:read"
            title="无法查看解析记录"
            description="查看解析记录需要「读取域名」能力；请联系管理员授权。"
          />
        ) : recordsQuery.isError ? (
          <ErrorState
            title="解析记录暂时无法加载"
            message={errorMessage(recordsQuery.error)}
            onRetry={() => void recordsQuery.refetch()}
          />
        ) : items.length === 0 ? (
          <EmptyState
            icon={filtered ? <SearchXIcon /> : <NetworkIcon />}
            title={filtered ? "没有匹配的记录" : "这个域名还没有解析记录"}
            description={
              filtered
                ? "换一个关键词，或清除类型筛选。"
                : "添加第一条 A 或 CNAME 记录后，解析即可生效。"
            }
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
                    <p
                      className="break-all font-mono text-xs text-muted-foreground"
                      title={record.value}
                    >
                      {record.value}
                    </p>
                    <p className="text-xs text-muted-foreground">
                      线路 {record.line || "default"} · TTL {record.ttl} · 优先级 {record.priority}
                    </p>
                  </ItemContent>
                  {canWrite ? (
                    <ItemActions>
                      <div className="flex flex-wrap justify-end gap-1.5">
                        <Button
                          size="sm"
                          variant="outline"
                          className={TOUCH_BUTTON}
                          aria-label={`编辑记录 ${record.rr} ${record.type}`}
                          onClick={() => openEdit(record)}
                        >
                          <PencilIcon data-icon="inline-start" />
                          编辑
                        </Button>
                        <Button
                          size="sm"
                          variant="outline"
                          className={TOUCH_BUTTON}
                          aria-label={`删除记录 ${record.rr} ${record.type}`}
                          onClick={() => setDeleteTarget(record)}
                        >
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
          <Table className="min-w-2xl table-fixed">
            <TableHeader>
              <TableRow>
                <TableHead className="w-24">主机记录</TableHead>
                <TableHead className="w-20">类型</TableHead>
                <TableHead>记录值</TableHead>
                <TableHead className="w-16">线路</TableHead>
                <TableHead className="w-14 text-right">TTL</TableHead>
                <TableHead className="w-16 text-right">优先级</TableHead>
                <TableHead className="w-16">状态</TableHead>
                <TableHead className="w-24 text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {items.map((record) => {
                const meta = recordStatusMeta(record.status);
                return (
                  <TableRow key={record.recordId}>
                    <TableCell className="truncate font-mono text-xs" title={record.rr}>
                      {record.rr}
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline">{record.type}</Badge>
                    </TableCell>
                    <TableCell className="whitespace-normal">
                      <span
                        className="line-clamp-2 max-w-md break-all font-mono text-xs"
                        title={record.value}
                      >
                        {record.value}
                      </span>
                    </TableCell>
                    <TableCell className="truncate text-xs text-muted-foreground">
                      {record.line || "default"}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{record.ttl}</TableCell>
                    <TableCell className="text-right tabular-nums">{record.priority}</TableCell>
                    <TableCell>
                      <StatusBadge tone={meta.tone} label={meta.label} />
                    </TableCell>
                    <TableCell className="text-right">
                      {canWrite ? (
                        <div className="flex justify-end gap-1">
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            className={TOUCH_BUTTON}
                            aria-label={`编辑记录 ${record.rr} ${record.type}`}
                            onClick={() => openEdit(record)}
                          >
                            <PencilIcon />
                          </Button>
                          <Button
                            size="icon-sm"
                            variant="ghost"
                            className={`${TOUCH_BUTTON} text-destructive hover:text-destructive`}
                            aria-label={`删除记录 ${record.rr} ${record.type}`}
                            onClick={() => setDeleteTarget(record)}
                          >
                            <Trash2Icon />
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
    {paginationActive ? pagination : null}
    </>
  );
}

// ---------------------------------------------------------------------------
// loading skeleton
// ---------------------------------------------------------------------------

function DomainsSkeleton({ isMobile }: { isMobile: boolean }) {
  return (
    <div className="flex flex-col gap-4" role="status" aria-busy="true" aria-label="域名管理加载中">
      <Card size="sm">
        <CardContent className="flex flex-wrap items-center gap-3">
          <Skeleton className="h-5 w-24" />
          <Skeleton className="h-8 w-56" />
          <Skeleton className="h-4 w-36" />
          <Skeleton className="ml-auto h-7 w-20" />
        </CardContent>
      </Card>
      <div className="flex flex-col gap-4 @min-[844px]:grid @min-[844px]:grid-cols-[336px_minmax(0,1fr)]">
        <Card className="min-w-0">
          <CardHeader>
            <Skeleton className="h-5 w-16" />
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <Skeleton className="h-8 w-full" />
            {isMobile ? (
              <MobileCardSkeleton rows={3} />
            ) : (
              <div className="flex flex-col gap-2">
                <Skeleton className="h-8 w-full" />
                <Skeleton className="h-8 w-full" />
                <Skeleton className="h-8 w-full" />
              </div>
            )}
          </CardContent>
        </Card>
        <Card className="min-w-0">
          <CardHeader>
            <Skeleton className="h-5 w-32" />
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
            <div className="flex flex-wrap gap-2">
              <Skeleton className="h-8 w-56" />
              <Skeleton className="h-8 w-36" />
            </div>
            {isMobile ? (
              <MobileCardSkeleton rows={3} />
            ) : (
              <div className="flex flex-col gap-2">
                <Skeleton className="h-9 w-full" />
                <Skeleton className="h-9 w-full" />
                <Skeleton className="h-9 w-full" />
              </div>
            )}
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

// ---------------------------------------------------------------------------
// page
// ---------------------------------------------------------------------------

export function DomainsPage() {
  const isMobile = useIsMobile(1024);
  const { can, isLoading: capabilitiesLoading } = useCapabilities();
  const isAdmin = isAdminAccount(useMe().data?.account.role);
  const canRead = can("domains:read");
  const canWrite = can("domains:write");
  const readEnabled = !capabilitiesLoading && canRead;

  const channelsQuery = useDomainsChannels(readEnabled);
  const channels = channelsQuery.data?.items ?? [];
  const [searchParams, setSearchParams] = useSearchParams();
  const updateParams = (patch: Record<string, string | undefined>, replace = true) => {
    setSearchParams(
      (prev) => {
        const next = new URLSearchParams(prev);
        for (const [key, value] of Object.entries(patch)) {
          if (!value) next.delete(key);
          else next.set(key, value);
        }
        return next;
      },
      { replace },
    );
  };
  const defaultChannel = defaultDomainChannel(channels);
  const defaultChannelId = defaultChannel?.id ?? null;
  const channelIdParam = searchParams.get("channelId");
  const activeChannel =
    channels.find((channel) => channel.id === channelIdParam) ?? defaultChannel;
  const activeChannelId = activeChannel?.id ?? null;
  const activeChannelUsable = activeChannel?.status === "active";

  const ramAccountsQuery = useDomainsRamAccounts(readEnabled && channels.length > 0);
  const ramAccounts = ramAccountsQuery.data?.items ?? [];
  const keywordParam = searchParams.get("keyword") ?? "";

  /* 域名列表分页以 URL 为单一真相（page/pageSize；默认值不写 URL）：PaginationFooter 真实链接可分享/直开。 */
  const {
    page: domainPage,
    pageSize: domainPageSize,
    setPage: setDomainPageRaw,
    setPageSize: setDomainPageSizeRaw,
    hrefFor: domainHrefFor,
  } = useUrlPagination({
    basePath: "/domains",
    /* 直开链接还原到同一通道与域名搜索（有效通道/默认值不写 URL）。 */
    extraParams: () => ({
      channelId: activeChannelId && activeChannelId !== defaultChannelId ? activeChannelId : undefined,
      keyword: keywordParam || undefined,
    }),
    /* 翻页/改每页大小后旧选中的解析记录页码与域名不属于新一页，随 page 一次写入清掉（单次 replace）。 */
    clearKeys: ["recordsPage", "recordsPageSize", "domain"],
  });
  const [domainSearchInput, setDomainSearchInput] = useState(keywordParam);
  const domainKeyword = useDebouncedValue(domainSearchInput.trim(), 400);
  const lastWrittenKeyword = useRef(keywordParam);
  /* 同页双列表只挂一个 PaginationFooter：指针/焦点进入哪个列表卡片即切换活动列表（默认域名列表）。 */
  const [activeList, setActiveList] = useState<"domains" | "records">(() =>
    searchParams.has("recordsPage") || searchParams.has("domain") ? "records" : "domains",
  );
  const activateDomains = useCallback(() => setActiveList("domains"), []);
  const activateRecords = useCallback(() => setActiveList("records"), []);

  /* 域名搜索以 URL 为单一真相（?keyword=）：外部导航回填输入框，防抖后回写并回第 1 页。 */
  useEffect(() => {
    if (keywordParam !== lastWrittenKeyword.current) {
      lastWrittenKeyword.current = keywordParam;
      setDomainSearchInput(keywordParam);
      return;
    }
    if (domainKeyword !== keywordParam) {
      lastWrittenKeyword.current = domainKeyword;
      updateParams({ keyword: domainKeyword || undefined, page: undefined }, true);
    }
  }, [domainKeyword, keywordParam]);

  /* 翻页/改每页大小由 hook 单次写入（clearKeys 清 recordsPage/domain，不产生两次 navigate 竞争）。 */
  const setDomainPage = setDomainPageRaw;
  const setDomainPageSize = setDomainPageSizeRaw;
  const selectChannel = (channelId: string) => {
    updateParams(
      {
        channelId: channelId === defaultChannelId ? undefined : channelId,
        page: undefined,
        recordsPage: undefined,
        recordsPageSize: undefined,
        domain: undefined,
        keyword: undefined,
      },
      true,
    );
  };
  const selectDomain = (domainName: string) => {
    updateParams({ domain: domainName, recordsPage: undefined }, true);
    activateRecords();
  };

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
  // 仅当 URL 选中域名属于当前通道已加载的列表时才渲染记录面板；否则回落到首个域名
  //（默认选中列表里的第一个域名：进入即展示解析记录；空列表清空）。
  const domainParam = searchParams.get("domain");
  const activeSelectedDomain =
    domainParam && domains.some((domain) => domain.domainName === domainParam)
      ? domainParam
      : domainsQuery.data
        ? (domains[0]?.domainName ?? null)
        : null;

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

  const clearDomainSearch = () => {
    lastWrittenKeyword.current = "";
    setDomainSearchInput("");
    updateParams({ keyword: undefined, page: undefined, recordsPage: undefined, domain: undefined }, true);
  };

  if (capabilitiesLoading) {
    return (
      <div className="@container flex flex-col gap-4" data-app="domains">
        <PageHeader title={PAGE_TITLE} />
        <DomainsSkeleton isMobile={isMobile} />
      </div>
    );
  }

  if (!canRead) {
    return (
      <div className="@container flex flex-col gap-4" data-app="domains">
        <PageHeader title={PAGE_TITLE} />
        <CapabilityDenied
          need="domains:read"
          title="无法查看域名管理"
          description="查看域名管理需要「读取域名」能力；请联系管理员授权。"
          action={
            isAdmin ? (
              <RamAdminLink className={buttonVariants({ variant: "outline" })}>
                管理 RAM 账户
              </RamAdminLink>
            ) : undefined
          }
        />
      </div>
    );
  }

  if (channelsQuery.isPending) {
    return (
      <div className="@container flex flex-col gap-4" data-app="domains">
        <PageHeader title={PAGE_TITLE} />
        <DomainsSkeleton isMobile={isMobile} />
      </div>
    );
  }

  if (isForbidden(channelsQuery.error)) {
    return (
      <div className="@container flex flex-col gap-4" data-app="domains">
        <PageHeader title={PAGE_TITLE} />
        <CapabilityDenied
          need="domains:read"
          title="无法查看域名管理"
          description="查看域名管理需要「读取域名」能力；请联系管理员授权。"
          action={
            isAdmin ? (
              <RamAdminLink className={buttonVariants({ variant: "outline" })}>
                管理 RAM 账户
              </RamAdminLink>
            ) : undefined
          }
        />
      </div>
    );
  }

  if (channelsQuery.isError) {
    return (
      <div className="@container flex flex-col gap-4" data-app="domains">
        <PageHeader title={PAGE_TITLE} />
        <ErrorState
          title="域名通道暂时无法加载"
          message={errorMessage(channelsQuery.error)}
          onRetry={() => void channelsQuery.refetch()}
        />
      </div>
    );
  }

  if (channels.length === 0) {
    return (
      <div className="@container flex flex-col gap-4" data-app="domains">
        <PageHeader title={PAGE_TITLE} meta="0 个通道 · 0 个域名" />
        <EmptyState
          icon={<NetworkIcon />}
          title="还没有域名通道"
          description="绑定一个阿里云 RAM 账户来读取并管理域名解析。"
          action={
            canWrite ? (
              <Button className={TOUCH_BUTTON} onClick={openCreateChannel}>
                <PlusIcon data-icon="inline-start" />
                新建通道
              </Button>
            ) : undefined
          }
          secondaryAction={
            isAdmin ? (
              <RamAdminLink className={buttonVariants({ variant: "outline" })}>
                管理 RAM 账户
              </RamAdminLink>
            ) : undefined
          }
        />
      </div>
    );
  }

  const activeRamAccount: DomainRamAccount | undefined = activeChannel
    ? ramAccounts.find((account) => account.id === activeChannel.ramAccountId)
    : undefined;
  const ramDisplay: RamDisplay | null = activeChannel
    ? {
        name: activeRamAccount?.name || activeChannel.ramAccountName || "未绑定",
        mask: activeRamAccount?.accessKeyIdMask || activeChannel.accessKeyIdMask || "••••••••",
        status: activeRamAccount?.status ?? activeChannel.ramAccountStatus,
      }
    : null;

  const footerTarget: "domains" | "records" =
    activeList === "records" && activeSelectedDomain !== null ? "records" : "domains";

  return (
    <div className="@container flex flex-col gap-4" data-app="domains">
      <PageHeader
        title={PAGE_TITLE}
        meta={
          activeChannelUsable && domainsQuery.data
            ? `${channels.length} 个通道 · ${domainsTotal} 个域名`
            : `${channels.length} 个通道`
        }
        actions={
          <Button
            variant="outline"
            className={TOUCH_BUTTON}
            onClick={() => {
              void channelsQuery.refetch();
              if (activeChannelUsable && activeChannelId) void domainsQuery.refetch();
              void ramAccountsQuery.refetch();
            }}
          >
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
        }
      />

      {activeChannel && ramDisplay ? (
        <>
          <ChannelContextBar
            channels={channels}
            activeChannel={activeChannel}
            ramDisplay={ramDisplay}
            canWrite={canWrite}
            isAdmin={isAdmin}
            testPending={test.isPending}
            onSelectChannel={selectChannel}
            onTest={() =>
              test.mutate(activeChannel.id, {
                onSuccess: (result) =>
                  toast.success(`通道连通（${result.provider}，${result.latencyMs} ms）`),
                onError: (err) => toast.error(errorMessage(err)),
              })
            }
            onEdit={() => openEditChannel(activeChannel)}
            onDelete={() => setDeleteChannelTarget(activeChannel)}
            onCreate={openCreateChannel}
          />

          {activeChannel.status === "disabled" ? (
            <Alert variant="destructive">
              <AlertTitle>通道已停用</AlertTitle>
              <AlertDescription>
                停用的通道不会用于域名查询；选择一个已启用的通道，或编辑该通道并将其启用。
              </AlertDescription>
            </Alert>
          ) : null}
        </>
      ) : null}

      <div className="flex flex-col gap-4 @min-[844px]:grid @min-[844px]:grid-cols-[336px_minmax(0,1fr)]">
        <Card
          role="region"
          aria-label="域名"
          className="min-w-0"
          onPointerEnter={activateDomains}
          onPointerDown={activateDomains}
          onFocusCapture={activateDomains}
        >
          <CardHeader className="flex flex-row items-center justify-between gap-3">
            <CardTitle>域名</CardTitle>
            <Badge variant="secondary" className="tabular-nums">
              {domainsTotal}
            </Badge>
          </CardHeader>
          <CardContent className="flex flex-col gap-3">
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
            ) : isForbidden(domainsQuery.error) ? (
              <CapabilityDenied
                need="domains:read"
                title="无法查看域名列表"
                description="查看域名列表需要「读取域名」能力；请联系管理员授权。"
              />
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
                  const active = domain.domainName === activeSelectedDomain;
                  return (
                    <Item key={domain.domainId} variant="outline" role="listitem">
                      <ItemContent className="min-w-0">
                        <ItemTitle className="min-w-0 truncate font-mono">
                          {domain.domainName}
                        </ItemTitle>
                        <p className="truncate font-mono text-xs text-muted-foreground">
                          {domain.domainId}
                        </p>
                      </ItemContent>
                      <ItemActions>
                        <Button
                          size="sm"
                          variant={active ? "default" : "outline"}
                          className={TOUCH_BUTTON}
                          aria-label={`查看记录 ${domain.domainName}`}
                          aria-current={active ? "true" : undefined}
                          onClick={() => selectDomain(domain.domainName)}
                        >
                          查看记录
                        </Button>
                      </ItemActions>
                    </Item>
                  );
                })}
              </MobileCardList>
            ) : (
              <div role="list" aria-label="域名列表" className="flex flex-col gap-1">
                {domains.map((domain) => {
                  const active = domain.domainName === activeSelectedDomain;
                  return (
                    <div key={domain.domainId} role="listitem">
                      <Button
                        variant={active ? "secondary" : "ghost"}
                        className="w-full justify-between"
                        aria-current={active ? "true" : undefined}
                        onClick={() => selectDomain(domain.domainName)}
                      >
                        <span className="min-w-0 flex-1 truncate text-left font-mono text-xs">
                          {domain.domainName}
                        </span>
                        <ChevronRightIcon data-icon="inline-end" aria-hidden="true" />
                      </Button>
                    </div>
                  );
                })}
              </div>
            )}

          </CardContent>
        </Card>

        {activeChannelUsable && activeChannelId ? (
          activeSelectedDomain ? (
            <RecordsPanel
              key={`${activeChannelId}:${activeSelectedDomain}`}
              channelId={activeChannelId}
              domainName={activeSelectedDomain}
              keyword={keywordParam}
              canWrite={canWrite}
              isMobile={isMobile}
              paginationActive={footerTarget === "records"}
              onActivate={activateRecords}
            />
          ) : domainsQuery.isPending ? (
            <Card role="region" aria-label="解析记录" className="min-w-0">
              <CardHeader>
                <Skeleton className="h-5 w-32" />
              </CardHeader>
              <CardContent>
                {isMobile ? (
                  <MobileCardSkeleton rows={3} />
                ) : (
                  <Table>
                    <TableBody>
                      <TableSkeletonRows rows={3} columns={8} />
                    </TableBody>
                  </Table>
                )}
              </CardContent>
            </Card>
          ) : null
        ) : null}
      </div>

      {footerTarget === "domains" && !domainsQuery.isError ? (
        <PaginationFooter
          page={domainPage}
          pageSize={domainPageSize}
          total={domainsTotal}
          hrefFor={domainHrefFor}
          onPageChange={setDomainPage}
          onPageSizeChange={setDomainPageSize}
        />
      ) : null}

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
