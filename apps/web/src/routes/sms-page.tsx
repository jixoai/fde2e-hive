// FDE2E Hive web —— 短信服务 `/sms`（标准短信管理：分组/频道、通道、签名、模板、发送、记录、用量）
//
// 权限门：进入需 sms:read 或任一短信分组成员（/api/auth/me 派生）。写动作按分组能力
// （canSend/canWrite/canManage）与全局 sms:* 能力显示；服务端仍二次校验。
// 五态：加载骨架 / 引导式空态 / 错误可重试 / 权限不足 / 成功 toast。
import { useLayoutEffect, useMemo, useState, type FormEvent } from "react";
import { Link } from "react-router";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  ActivityIcon,
  FileTextIcon,
  MessageSquareIcon,
  PencilIcon,
  PlusIcon,
  RadioTowerIcon,
  RefreshCcwIcon,
  SendIcon,
  ServerIcon,
  ShieldIcon,
  Trash2Icon,
  UsersIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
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
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { ApiError } from "@/lib/api";
import { CapabilityDenied, useCapabilities } from "@/lib/capability-gate";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useMe } from "@/lib/hooks";
import { isAdminAccount } from "@/lib/scope";
import {
  useApproveSmsTemplate,
  useCreateSmsChannel,
  useCreateSmsGroup,
  useCreateSmsSignature,
  useCreateSmsTemplate,
  useDeleteSmsChannel,
  useDeleteSmsGroup,
  useDeleteSmsSignature,
  useDeleteSmsTemplate,
  useRemoveSmsMember,
  useSetSmsMember,
  useSmsChannels,
  useSmsGroups,
  useSmsMembers,
  useSmsMessage,
  useSmsMessages,
  useSmsSend,
  useSmsSignatures,
  useSmsTemplates,
  useSmsUsage,
  useSyncSmsMessage,
  useSmsRamAccounts,
  useTestSmsChannel,
  useUpdateSmsChannel,
  useUpdateSmsSignature,
} from "@/lib/sms-hooks";
import type {
  SmsChannel,
  SmsGroup,
  SmsMessage,
  SmsRamAccount,
  SmsSignature,
  SmsTemplate,
} from "@/lib/sms-api";

const PAGE_TITLE = "短信服务";
const PAGE_DESC =
  "按分组（频道）管理上游短信通道、签名与标准模板（{{var}} 方言），通过已审核模板发送并追踪送达状态与用量。";

const GROUP_STATUS_LABEL: Record<string, { tone: "success" | "neutral"; label: string }> = {
  active: { tone: "success", label: "生效中" },
  disabled: { tone: "neutral", label: "已停用" },
};

const ROLE_LABEL: Record<string, string> = {
  viewer: "只读",
  operator: "可发送",
  manager: "管理员",
};

const CHANNEL_STATUS: Record<string, { tone: "success" | "warning" | "neutral"; label: string }> = {
  draft: { tone: "warning", label: "草稿" },
  active: { tone: "success", label: "启用" },
  disabled: { tone: "neutral", label: "停用" },
};

const SIGNATURE_STATUS: Record<
  string,
  { tone: "success" | "warning" | "danger" | "neutral" | "info"; label: string }
> = {
  draft: { tone: "neutral", label: "草稿" },
  submitted: { tone: "info", label: "审核中" },
  approved: { tone: "success", label: "已通过" },
  rejected: { tone: "danger", label: "已拒绝" },
  disabled: { tone: "neutral", label: "已停用" },
};

const TEMPLATE_STATUS: Record<string, { tone: "success" | "warning" | "neutral"; label: string }> = {
  draft: { tone: "warning", label: "待审核" },
  approved: { tone: "success", label: "已通过" },
  disabled: { tone: "neutral", label: "已停用" },
};

const CATEGORY_LABEL: Record<string, string> = {
  otp: "验证码",
  notification: "通知",
  marketing: "营销",
};

const OUTCOME_LABEL: Record<string, string> = {
  sent: "已发送",
  delivered: "已送达",
  failed: "发送失败",
  delivery_failed: "送达失败",
};

const MESSAGE_STATUS: Record<
  string,
  { tone: "success" | "warning" | "danger" | "info" | "neutral"; label: string }
> = {
  sent: { tone: "info", label: "已发送" },
  delivered: { tone: "success", label: "已送达" },
  failed: { tone: "danger", label: "发送失败" },
  delivery_failed: { tone: "danger", label: "送达失败" },
};

function isForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

// ---------------------------------------------------------------------------
// group create dialog
// ---------------------------------------------------------------------------

function GroupCreateDialog({
  open,
  onOpenChange,
  onSubmit,
  pending,
  error,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onSubmit: (input: { slug: string; name: string; description: string }) => void;
  pending: boolean;
  error: string | null;
}) {
  const [slug, setSlug] = useState("");
  const [name, setName] = useState("");
  const [description, setDescription] = useState("");
  useLayoutEffect(() => {
    if (!open) return;
    setSlug("");
    setName("");
    setDescription("");
  }, [open]);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    onSubmit({ slug: slug.trim(), name: name.trim(), description: description.trim() });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent>
        <DialogHeader>
          <DialogTitle>新建短信分组</DialogTitle>
          <DialogDescription>
            分组（频道）是授权的边界：不同账号可被授予不同分组的查看、发送或管理权限。
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="sms-group-slug">分组标识</FieldLabel>
            <Input
              id="sms-group-slug"
              value={slug}
              onChange={(event) => setSlug(event.target.value)}
              placeholder="如 marketing / verification"
              autoComplete="off"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="sms-group-name">分组名称</FieldLabel>
            <Input
              id="sms-group-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="如 营销短信"
            />
          </Field>
          <Field>
            <FieldLabel htmlFor="sms-group-desc">描述（可选）</FieldLabel>
            <Input
              id="sms-group-desc"
              value={description}
              onChange={(event) => setDescription(event.target.value)}
            />
          </Field>
          {error ? <FieldError>{error}</FieldError> : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={pending || !slug.trim() || !name.trim()}>
              {pending ? <Spinner /> : null}
              创建分组
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// channel dialog
// ---------------------------------------------------------------------------

function ramAccountLabel(account: SmsRamAccount): string {
  const statusLabel = account.status === "active" ? "启用" : "已停用";
  const mask = account.accessKeyIdMask || "••••••••";
  return `${account.name} · ${mask} · ${statusLabel}`;
}

function RamAccountSelectField({
  id,
  value,
  onValueChange,
  accounts,
  loading,
  isAdmin,
}: {
  id: string;
  value: string;
  onValueChange: (value: string) => void;
  accounts: SmsRamAccount[];
  loading: boolean;
  isAdmin: boolean;
}) {
  const items = accounts.map((account) => ({
    label: ramAccountLabel(account),
    value: account.id,
  }));
  const activeCount = accounts.filter((account) => account.status === "active").length;
  return (
    <Field>
      <FieldLabel htmlFor={id}>RAM 账户</FieldLabel>
      <Select value={value} onValueChange={(next) => next && onValueChange(next)} items={items}>
        <SelectTrigger id={id} className="w-full">
          <SelectValue placeholder={loading ? "加载 RAM 账户…" : "选择 RAM 账户"} />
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
      {!loading && activeCount === 0 ? (
        <FieldDescription>
          请先在 阿里云 RAM 管理 登记账户
          {isAdmin ? (
            <>
              {" "}
              <Link to="/aliyun-ram" className="underline underline-offset-4">
                前往阿里云 RAM 管理
              </Link>
            </>
          ) : null}
        </FieldDescription>
      ) : null}
    </Field>
  );
}

function ChannelCreateDialog({
  open,
  onOpenChange,
  groupId,
  onSubmit,
  pending,
  error,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  groupId: string;
  onSubmit: (input: {
    name: string;
    provider: string;
    region: string;
    endpoint: string;
    ramAccountId: string;
    defaultSignName: string;
    status: string;
    priority: number;
  }) => void;
  pending: boolean;
  error: string | null;
}) {
  const ramAccounts = useSmsRamAccounts(open);
  const isAdmin = isAdminAccount(useMe().data?.account.role);
  const [name, setName] = useState("");
  const [region, setRegion] = useState("cn-hangzhou");
  const [endpoint, setEndpoint] = useState("");
  const [ramAccountId, setRamAccountId] = useState("");
  const [defaultSign, setDefaultSign] = useState("");
  const [status, setStatus] = useState("draft");
  const [priority, setPriority] = useState("100");
  useLayoutEffect(() => {
    if (!open) return;
    setName("");
    setRegion("cn-hangzhou");
    setEndpoint("");
    setRamAccountId("");
    setDefaultSign("");
    setStatus("draft");
    setPriority("100");
  }, [open]);
  const accounts = ramAccounts.data?.items ?? [];
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!ramAccountId) return;
    onSubmit({
      name: name.trim(),
      provider: "aliyun",
      region: region.trim(),
      endpoint: endpoint.trim(),
      ramAccountId,
      defaultSignName: defaultSign.trim(),
      status,
      priority: Number(priority) || 0,
    });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>新建上游通道</DialogTitle>
          <DialogDescription>
            分组 {groupId} 的上游适配器实例（首个为阿里云）。通道绑定已登记的阿里云 RAM 账户；密钥只写不读。
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="sms-channel-name">通道名称</FieldLabel>
            <Input id="sms-channel-name" value={name} onChange={(e) => setName(e.target.value)} />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="sms-channel-region">区域</FieldLabel>
              <Input
                id="sms-channel-region"
                value={region}
                placeholder="cn-hangzhou"
                autoComplete="off"
                onChange={(e) => setRegion(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="sms-channel-endpoint">Endpoint（可选）</FieldLabel>
              <Input
                id="sms-channel-endpoint"
                value={endpoint}
                placeholder="https://dysmsapi.aliyuncs.com/"
                autoComplete="off"
                onChange={(e) => setEndpoint(e.target.value)}
              />
            </Field>
          </div>
          <RamAccountSelectField
            id="sms-channel-ram-account"
            value={ramAccountId}
            onValueChange={setRamAccountId}
            accounts={accounts}
            loading={ramAccounts.isPending}
            isAdmin={isAdmin}
          />
          <Field>
            <FieldLabel htmlFor="sms-channel-sign">默认签名（可选）</FieldLabel>
            <Input
              id="sms-channel-sign"
              value={defaultSign}
              onChange={(e) => setDefaultSign(e.target.value)}
            />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="sms-channel-status">状态</FieldLabel>
              <Select
                value={status}
                onValueChange={(value) => value && setStatus(value)}
                items={[
                  { label: "草稿", value: "draft" },
                  { label: "启用", value: "active" },
                  { label: "停用", value: "disabled" },
                ]}
              >
                <SelectTrigger id="sms-channel-status" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="draft">草稿</SelectItem>
                    <SelectItem value="active">启用</SelectItem>
                    <SelectItem value="disabled">停用</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="sms-channel-priority">优先级（0–10000）</FieldLabel>
              <Input
                id="sms-channel-priority"
                type="number"
                value={priority}
                onChange={(e) => setPriority(e.target.value)}
              />
            </Field>
          </div>
          {error ? <FieldError>{error}</FieldError> : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={pending || !name.trim() || !ramAccountId}>
              {pending ? <Spinner /> : null}
              创建通道
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ChannelEditDialog({
  open,
  channel,
  onOpenChange,
  onSubmit,
  pending,
  error,
}: {
  open: boolean;
  channel: SmsChannel | null;
  onOpenChange: (open: boolean) => void;
  onSubmit: (input: {
    name: string;
    region: string;
    endpoint: string;
    ramAccountId: string;
    defaultSignName: string;
    status: string;
    priority: number;
  }) => void;
  pending: boolean;
  error: string | null;
}) {
  const ramAccounts = useSmsRamAccounts(open);
  const isAdmin = isAdminAccount(useMe().data?.account.role);
  const [name, setName] = useState("");
  const [region, setRegion] = useState("cn-hangzhou");
  const [endpoint, setEndpoint] = useState("");
  const [ramAccountId, setRamAccountId] = useState("");
  const [defaultSign, setDefaultSign] = useState("");
  const [status, setStatus] = useState("draft");
  const [priority, setPriority] = useState("100");
  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${open ? "open" : "closed"}:${channel?.id ?? ""}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    if (channel) {
      setName(channel.name);
      setRegion(channel.region ?? "");
      setEndpoint(channel.endpoint ?? "");
      setRamAccountId(channel.ramAccountId ?? "");
      setDefaultSign(channel.config?.defaultSignName ?? "");
      setStatus(channel.status);
      setPriority(String(channel.priority));
    }
  }
  const accounts = ramAccounts.data?.items ?? [];
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!channel || !ramAccountId) return;
    onSubmit({
      name: name.trim(),
      region: region.trim(),
      endpoint: endpoint.trim(),
      ramAccountId,
      defaultSignName: defaultSign.trim(),
      status,
      priority: Number(priority) || 0,
    });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>编辑上游通道</DialogTitle>
          <DialogDescription>
            修改通道名称、绑定的 RAM 账户、默认签名、状态或优先级。切换绑定账户时新账户必须处于启用状态。
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="sms-channel-edit-name">通道名称</FieldLabel>
            <Input
              id="sms-channel-edit-name"
              value={name}
              onChange={(e) => setName(e.target.value)}
            />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="sms-channel-edit-region">区域</FieldLabel>
              <Input
                id="sms-channel-edit-region"
                value={region}
                placeholder="cn-hangzhou"
                autoComplete="off"
                onChange={(e) => setRegion(e.target.value)}
              />
            </Field>
            <Field>
              <FieldLabel htmlFor="sms-channel-edit-endpoint">Endpoint（可选）</FieldLabel>
              <Input
                id="sms-channel-edit-endpoint"
                value={endpoint}
                placeholder="留空保持原值"
                autoComplete="off"
                onChange={(e) => setEndpoint(e.target.value)}
              />
            </Field>
          </div>
          <RamAccountSelectField
            id="sms-channel-edit-ram-account"
            value={ramAccountId}
            onValueChange={setRamAccountId}
            accounts={accounts}
            loading={ramAccounts.isPending}
            isAdmin={isAdmin}
          />
          <Field>
            <FieldLabel htmlFor="sms-channel-edit-sign">默认签名（可选）</FieldLabel>
            <Input
              id="sms-channel-edit-sign"
              value={defaultSign}
              onChange={(e) => setDefaultSign(e.target.value)}
            />
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field>
              <FieldLabel htmlFor="sms-channel-edit-status">状态</FieldLabel>
              <Select
                value={status}
                onValueChange={(value) => value && setStatus(value)}
                items={[
                  { label: "草稿", value: "draft" },
                  { label: "启用", value: "active" },
                  { label: "停用", value: "disabled" },
                ]}
              >
                <SelectTrigger id="sms-channel-edit-status" className="w-full">
                  <SelectValue />
                </SelectTrigger>
                <SelectContent>
                  <SelectGroup>
                    <SelectItem value="draft">草稿</SelectItem>
                    <SelectItem value="active">启用</SelectItem>
                    <SelectItem value="disabled">停用</SelectItem>
                  </SelectGroup>
                </SelectContent>
              </Select>
            </Field>
            <Field>
              <FieldLabel htmlFor="sms-channel-edit-priority">优先级（0–10000）</FieldLabel>
              <Input
                id="sms-channel-edit-priority"
                type="number"
                value={priority}
                onChange={(e) => setPriority(e.target.value)}
              />
            </Field>
          </div>
          {error ? <FieldError>{error}</FieldError> : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={pending || !name.trim() || !ramAccountId}>
              {pending ? <Spinner /> : null}
              保存修改
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// send dialog
// ---------------------------------------------------------------------------

function SendDialog({
  open,
  onOpenChange,
  group,
  templates,
  onSubmit,
  pending,
  error,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  group: SmsGroup;
  templates: SmsTemplate[];
  onSubmit: (input: {
    templateId: string;
    to: string;
    params: Record<string, string>;
    requestId: string;
  }) => void;
  pending: boolean;
  error: string | null;
}) {
  const [templateId, setTemplateId] = useState("");
  const [to, setTo] = useState("");
  const [requestId, setRequestId] = useState("");
  const [paramValues, setParamValues] = useState<Record<string, string>>({});
  useLayoutEffect(() => {
    if (!open) return;
    setTemplateId("");
    setTo("");
    setRequestId("");
    setParamValues({});
  }, [open, group.id]);
  const approved = useMemo(
    () => templates.filter((template) => template.status === "approved"),
    [templates],
  );
  const effectiveTemplateId = templateId || approved[0]?.id || "";
  const selected = approved.find((template) => template.id === effectiveTemplateId) ?? null;
  const submit = (event: FormEvent) => {
    event.preventDefault();
    onSubmit({
      templateId: effectiveTemplateId,
      to: to.trim(),
      params: paramValues,
      requestId: requestId.trim(),
    });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>发送短信</DialogTitle>
          <DialogDescription>
            分组「{group.name}」只能使用已审核通过的模板与签名；requestId 用于幂等重放。
          </DialogDescription>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-4">
          <Field>
            <FieldLabel htmlFor="sms-send-template">模板</FieldLabel>
            <Select
              value={effectiveTemplateId}
              onValueChange={(value) => value && setTemplateId(value)}
              items={approved.map((template) => ({
                label: `${template.name}（${CATEGORY_LABEL[template.category] ?? template.category}）`,
                value: template.id,
              }))}
            >
              <SelectTrigger id="sms-send-template" className="w-full">
                <SelectValue placeholder="选择已审核模板" />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {approved.map((template) => (
                    <SelectItem
                      key={template.id}
                      value={template.id}
                      label={`${template.name}（${CATEGORY_LABEL[template.category] ?? template.category}）`}
                    >
                      {`${template.name}（${CATEGORY_LABEL[template.category] ?? template.category}）`}
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
            {approved.length === 0 ? (
              <p className="text-xs text-muted-foreground">该分组还没有已审核通过的模板。</p>
            ) : null}
          </Field>
          <Field>
            <FieldLabel htmlFor="sms-send-to">接收号码</FieldLabel>
            <Input
              id="sms-send-to"
              value={to}
              placeholder="13800138000 或 +14155550100"
              onChange={(e) => setTo(e.target.value)}
            />
          </Field>
          {selected && selected.variables.length > 0 ? (
            <div className="flex flex-col gap-3">
              {selected.variables.map((variable) => (
                <Field key={variable.key}>
                  <FieldLabel htmlFor={`sms-send-param-${variable.key}`}>
                    {variable.key}
                  </FieldLabel>
                  <Input
                    id={`sms-send-param-${variable.key}`}
                    value={paramValues[variable.key] ?? ""}
                    maxLength={variable.maxLength || 35}
                    onChange={(event) =>
                      setParamValues((current) => ({
                        ...current,
                        [variable.key]: event.target.value,
                      }))
                    }
                  />
                </Field>
              ))}
            </div>
          ) : null}
          <Field>
            <FieldLabel htmlFor="sms-send-request-id">幂等请求 id（可选）</FieldLabel>
            <Input
              id="sms-send-request-id"
              value={requestId}
              onChange={(e) => setRequestId(e.target.value)}
            />
          </Field>
          {error ? <FieldError>{error}</FieldError> : null}
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={pending || !effectiveTemplateId || !to.trim()}>
              {pending ? <Spinner /> : <SendIcon data-icon="inline-start" />}
              发送短信
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// group detail panels
// ---------------------------------------------------------------------------

function RamAccountCell({ channel }: { channel: SmsChannel }) {
  const disabled = channel.ramAccountStatus === "disabled";
  return (
    <div className="flex flex-col gap-0.5">
      <div className="flex flex-wrap items-center gap-1.5">
        <span className="font-medium">{channel.ramAccountName || "—"}</span>
        {disabled ? <StatusBadge tone="danger" label="账户已停用" /> : null}
        {!channel.secretsConfigured ? <StatusBadge tone="warning" label="未配置密钥" /> : null}
      </div>
      <span className="font-mono text-xs text-muted-foreground">
        {channel.accessKeyIdMask || "••••••••"}
      </span>
    </div>
  );
}

function ChannelPanel({ group }: { group: SmsGroup }) {
  const isMobile = useIsMobile(1024);
  const channels = useSmsChannels(group.id);
  const create = useCreateSmsChannel();
  const update = useUpdateSmsChannel();
  const test = useTestSmsChannel();
  const remove = useDeleteSmsChannel();
  const [open, setOpen] = useState(false);
  const [editTarget, setEditTarget] = useState<SmsChannel | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [editError, setEditError] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<SmsChannel | null>(null);
  const items = channels.data?.items ?? [];

  const actionsFor = (channel: SmsChannel) => (
    <div className="flex flex-wrap justify-end gap-1.5">
      <Button
        size="sm"
        variant="outline"
        disabled={test.isPending}
        onClick={() =>
          test.mutate(channel.id, {
            onSuccess: (result) =>
              toast.success(`通道连通（${result.provider}，${result.latencyMs}ms）`),
            onError: (err) => toast.error(errorMessage(err)),
          })
        }
      >
        测试
      </Button>
      <Button
        size="sm"
        variant="outline"
        onClick={() => {
          setEditError(null);
          setEditTarget(channel);
        }}
      >
        <PencilIcon data-icon="inline-start" />
        编辑
      </Button>
      <Button size="sm" variant="outline" onClick={() => setDeleteTarget(channel)}>
        <Trash2Icon data-icon="inline-start" />
        删除
      </Button>
    </div>
  );

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">
          上游适配器实例（首个为阿里云 Dysmsapi）。通道绑定已登记的阿里云 RAM 账户；密钥只写不读，响应只回掩码。
        </p>
        {group.canManage ? (
          <Button
            size="sm"
            onClick={() => {
              setError(null);
              setOpen(true);
            }}
          >
            <PlusIcon data-icon="inline-start" />
            新建通道
          </Button>
        ) : null}
      </div>
      {channels.isPending ? (
        <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
          <Spinner /> 加载通道…
        </div>
      ) : channels.isError ? (
        <ErrorState
          title="通道暂时无法加载"
          message={errorMessage(channels.error)}
          onRetry={() => void channels.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<ServerIcon />}
          title="还没有上游通道"
          description="先在「阿里云 RAM 管理」登记账户，再创建通道并绑定该账户，才可以发送短信。"
          action={
            group.canManage ? (
              <Button
                size="sm"
                onClick={() => {
                  setError(null);
                  setOpen(true);
                }}
              >
                <PlusIcon data-icon="inline-start" />
                新建通道
              </Button>
            ) : undefined
          }
        />
      ) : isMobile ? (
        <MobileCardList>
          {items.map((channel) => {
            const meta = CHANNEL_STATUS[channel.status] ?? { tone: "neutral" as const, label: channel.status };
            return (
              <Item key={channel.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <ItemTitle className="min-w-0 truncate">{channel.name}</ItemTitle>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                  </div>
                  <ItemDescription>
                    {channel.provider} · {channel.region} · 优先级 {channel.priority}
                  </ItemDescription>
                  <p className="font-mono text-xs text-muted-foreground break-all">
                    {channel.endpoint || "默认 Endpoint"}
                  </p>
                  <div className="flex flex-col gap-0.5">
                    <div className="flex flex-wrap items-center gap-1.5">
                      <span className="text-xs font-medium">{channel.ramAccountName || "未绑定"}</span>
                      {channel.ramAccountStatus === "disabled" ? (
                        <StatusBadge tone="danger" label="账户已停用" />
                      ) : null}
                      {!channel.secretsConfigured ? (
                        <StatusBadge tone="warning" label="未配置密钥" />
                      ) : null}
                    </div>
                    <p className="font-mono text-xs text-muted-foreground">
                      {channel.accessKeyIdMask || "••••••••"}
                    </p>
                  </div>
                </ItemContent>
                {group.canManage ? (
                  <ItemActions>{actionsFor(channel)}</ItemActions>
                ) : null}
              </Item>
            );
          })}
        </MobileCardList>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>名称</TableHead>
              <TableHead>上游</TableHead>
              <TableHead>区域 / Endpoint</TableHead>
              <TableHead>账单账户</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>优先级</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((channel) => {
              const meta = CHANNEL_STATUS[channel.status] ?? { tone: "neutral" as const, label: channel.status };
              return (
                <TableRow key={channel.id}>
                  <TableCell className="font-medium">{channel.name}</TableCell>
                  <TableCell>{channel.provider}</TableCell>
                  <TableCell className="max-w-xs">
                    <div className="flex flex-col gap-0.5">
                      <span className="font-mono text-xs">{channel.region}</span>
                      <span className="break-all font-mono text-xs text-muted-foreground">
                        {channel.endpoint || "默认 Endpoint"}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell>
                    <RamAccountCell channel={channel} />
                  </TableCell>
                  <TableCell>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                  </TableCell>
                  <TableCell className="tabular-nums">{channel.priority}</TableCell>
                  <TableCell className="text-right">
                    {group.canManage ? (
                      actionsFor(channel)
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
      <ChannelCreateDialog
        open={open}
        onOpenChange={setOpen}
        groupId={group.id}
        pending={create.isPending}
        error={error}
        onSubmit={(input) => {
          setError(null);
          create.mutate(
            {
              groupId: group.id,
              input: {
                name: input.name,
                provider: input.provider,
                region: input.region,
                endpoint: input.endpoint,
                ramAccountId: input.ramAccountId,
                config: input.defaultSignName
                  ? { defaultSignName: input.defaultSignName }
                  : undefined,
                status: input.status,
                priority: input.priority,
              },
            },
            {
              onSuccess: () => {
                setOpen(false);
                toast.success(`已创建通道 ${input.name}`);
              },
              onError: (err) => setError(errorMessage(err)),
            },
          );
        }}
      />
      <ChannelEditDialog
        open={editTarget !== null}
        channel={editTarget}
        onOpenChange={(next) => {
          if (!next) setEditTarget(null);
        }}
        pending={update.isPending}
        error={editError}
        onSubmit={(input) => {
          if (!editTarget) return;
          setEditError(null);
          update.mutate(
            {
              id: editTarget.id,
              input: {
                name: input.name,
                // 留空保持原值：仅在填写时提交 region/endpoint。
                region: input.region ? input.region : undefined,
                endpoint: input.endpoint ? input.endpoint : undefined,
                // Only send ramAccountId when the binding actually changed: the
                // API requires an active account for rebinding, but editing
                // other fields of a channel bound to a disabled account must work.
                ramAccountId:
                  input.ramAccountId !== editTarget.ramAccountId
                    ? input.ramAccountId
                    : undefined,
                config: input.defaultSignName
                  ? { defaultSignName: input.defaultSignName }
                  : undefined,
                status: input.status,
                priority: input.priority,
              },
            },
            {
              onSuccess: () => {
                setEditTarget(null);
                toast.success(`已更新通道 ${input.name}`);
              },
              onError: (err) => setEditError(errorMessage(err)),
            },
          );
        }}
      />
      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
        title="删除上游通道"
        description={
          <>
            将删除通道「{deleteTarget?.name ?? ""}」。已发送记录保留，但后续发送不再使用该通道。
          </>
        }
        confirmLabel="删除通道"
        pending={remove.isPending}
        onConfirm={() => {
          if (!deleteTarget) return;
          remove.mutate(deleteTarget.id, {
            onSuccess: () => {
              toast.success(`已删除通道 ${deleteTarget.name}`);
              setDeleteTarget(null);
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
    </div>
  );
}

function SignaturePanel({ group }: { group: SmsGroup }) {
  const isMobile = useIsMobile(1024);
  const signatures = useSmsSignatures(group.id);
  const create = useCreateSmsSignature();
  const update = useUpdateSmsSignature();
  const remove = useDeleteSmsSignature();
  const [name, setName] = useState("");
  const [notes, setNotes] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<SmsSignature | null>(null);
  const items = signatures.data?.items ?? [];
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!name.trim()) return;
    setError(null);
    create.mutate(
      { groupId: group.id, input: { name: name.trim(), notes: notes.trim() } },
      {
        onSuccess: () => {
          setName("");
          setNotes("");
          toast.success("已登记签名");
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };
  return (
    <div className="flex flex-col gap-4">
      {group.canWrite ? (
        <form onSubmit={submit} className="flex flex-col gap-2 sm:flex-row sm:items-end">
          <Field className="flex-1">
            <FieldLabel htmlFor="sms-signature-name">签名名称（2–25 字）</FieldLabel>
            <Input
              id="sms-signature-name"
              value={name}
              onChange={(event) => setName(event.target.value)}
              placeholder="如 Hive"
            />
          </Field>
          <Field className="flex-1">
            <FieldLabel htmlFor="sms-signature-notes">备注（可选）</FieldLabel>
            <Input
              id="sms-signature-notes"
              value={notes}
              onChange={(event) => setNotes(event.target.value)}
            />
          </Field>
          <Button type="submit" disabled={create.isPending || !name.trim()}>
            {create.isPending ? <Spinner /> : <PlusIcon data-icon="inline-start" />}
            登记签名
          </Button>
        </form>
      ) : null}
      {error ? <FieldError>{error}</FieldError> : null}
      {signatures.isPending ? (
        <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
          <Spinner /> 加载签名…
        </div>
      ) : signatures.isError ? (
        <ErrorState
          title="签名暂时无法加载"
          message={errorMessage(signatures.error)}
          onRetry={() => void signatures.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<ShieldIcon />}
          title="还没有登记签名"
          description="签名在厂商控制台申请并通过审核后，在此登记并把状态标记为「已通过」。"
        />
      ) : isMobile ? (
        <MobileCardList>
          {items.map((signature) => {
            const meta =
              SIGNATURE_STATUS[signature.status] ?? { tone: "neutral" as const, label: signature.status };
            return (
              <Item key={signature.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <ItemTitle className="min-w-0 truncate">{signature.name}</ItemTitle>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                  </div>
                  <ItemDescription>
                    {signature.provider} · {signature.notes || "无备注"}
                  </ItemDescription>
                </ItemContent>
                {group.canWrite ? (
                  <ItemActions>
                  <div className="flex flex-wrap justify-end gap-1.5">
                    {signature.status !== "approved" ? (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={update.isPending}
                        onClick={() =>
                          update.mutate(
                            { id: signature.id, input: { status: "approved" } },
                            {
                              onSuccess: () => toast.success("签名已标记为通过"),
                              onError: (err) => toast.error(errorMessage(err)),
                            },
                          )
                        }
                      >
                        标记通过
                      </Button>
                    ) : null}
                    <Button size="sm" variant="outline" onClick={() => setDeleteTarget(signature)}>
                      <Trash2Icon data-icon="inline-start" />
                      删除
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
              <TableHead>名称</TableHead>
              <TableHead>上游</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>备注</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((signature) => {
              const meta =
                SIGNATURE_STATUS[signature.status] ?? {
                  tone: "neutral" as const,
                  label: signature.status,
                };
              return (
                <TableRow key={signature.id}>
                  <TableCell className="font-medium">{signature.name}</TableCell>
                  <TableCell>{signature.provider}</TableCell>
                  <TableCell>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                  </TableCell>
                  <TableCell className="text-muted-foreground">{signature.notes || "—"}</TableCell>
                  <TableCell className="text-right">
                    {group.canWrite ? (
                      <div className="flex flex-wrap justify-end gap-1.5">
                        {signature.status !== "approved" ? (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={update.isPending}
                            onClick={() =>
                              update.mutate(
                                { id: signature.id, input: { status: "approved" } },
                                {
                                  onSuccess: () => toast.success("签名已标记为通过"),
                                  onError: (err) => toast.error(errorMessage(err)),
                                },
                              )
                            }
                          >
                            标记通过
                          </Button>
                        ) : null}
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => setDeleteTarget(signature)}
                        >
                          <Trash2Icon data-icon="inline-start" />
                          删除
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
      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
        title="删除短信签名"
        description={<>将删除签名「{deleteTarget?.name ?? ""}」的登记。</>}
        confirmLabel="删除签名"
        pending={remove.isPending}
        onConfirm={() => {
          if (!deleteTarget) return;
          remove.mutate(deleteTarget.id, {
            onSuccess: () => {
              toast.success(`已删除签名 ${deleteTarget.name}`);
              setDeleteTarget(null);
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
    </div>
  );
}

function TemplatePanel({
  group,
  templates,
  loading,
  loadError,
  onRetry,
}: {
  group: SmsGroup;
  templates: SmsTemplate[];
  loading: boolean;
  loadError: unknown;
  onRetry: () => void;
}) {
  const isMobile = useIsMobile(1024);
  const create = useCreateSmsTemplate();
  const approve = useApproveSmsTemplate();
  const remove = useDeleteSmsTemplate();
  const [name, setName] = useState("");
  const [category, setCategory] = useState("otp");
  const [content, setContent] = useState("");
  const [description, setDescription] = useState("");
  const [templateCode, setTemplateCode] = useState("");
  const [error, setError] = useState<string | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<SmsTemplate | null>(null);

  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!name.trim() || !content.trim()) return;
    setError(null);
    create.mutate(
      {
        groupId: group.id,
        input: {
          name: name.trim(),
          category,
          content: content.trim(),
          description: description.trim() || undefined,
          providerRefs: templateCode.trim()
            ? { aliyun: { templateCode: templateCode.trim() } }
            : undefined,
        },
      },
      {
        onSuccess: (result) => {
          toast.success(`已创建模板 ${result.template.name}（v${result.template.version}，待审核）`);
          setName("");
          setContent("");
          setDescription("");
          setTemplateCode("");
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };

  return (
    <div className="flex flex-col gap-4">
      {group.canWrite ? (
        <Card>
          <CardHeader>
            <CardTitle>新建模板</CardTitle>
            <CardDescription>
              标准方言使用 {"{{变量}}"}；变量不重复、不相邻、非全变量；OTP 必须含验证码类关键词，营销必须
              以「拒收请回复R」结尾。
            </CardDescription>
          </CardHeader>
          <CardContent>
            <form onSubmit={submit} className="flex flex-col gap-3">
              <div className="grid gap-3 sm:grid-cols-3">
                <Field>
                  <FieldLabel htmlFor="sms-template-name">名称</FieldLabel>
                  <Input
                    id="sms-template-name"
                    value={name}
                    onChange={(e) => setName(e.target.value)}
                  />
                </Field>
                <Field>
                  <FieldLabel htmlFor="sms-template-category">分类</FieldLabel>
                  <Select
                    value={category}
                    onValueChange={(value) => value && setCategory(value)}
                    items={[
                      { label: "验证码", value: "otp" },
                      { label: "通知", value: "notification" },
                      { label: "营销", value: "marketing" },
                    ]}
                  >
                    <SelectTrigger id="sms-template-category" className="w-full">
                      <SelectValue />
                    </SelectTrigger>
                    <SelectContent>
                      <SelectGroup>
                        <SelectItem value="otp">验证码</SelectItem>
                        <SelectItem value="notification">通知</SelectItem>
                        <SelectItem value="marketing">营销</SelectItem>
                      </SelectGroup>
                    </SelectContent>
                  </Select>
                </Field>
                <Field>
                  <FieldLabel htmlFor="sms-template-code">阿里云模板 code（可选）</FieldLabel>
                  <Input
                    id="sms-template-code"
                    value={templateCode}
                    placeholder="SMS_123456"
                    onChange={(e) => setTemplateCode(e.target.value)}
                  />
                </Field>
              </div>
              <Field>
                <FieldLabel htmlFor="sms-template-content">模板内容</FieldLabel>
                <Textarea
                  id="sms-template-content"
                  value={content}
                  rows={3}
                  placeholder="【Hive】您的验证码是{{code}}，5分钟内有效。"
                  onChange={(e) => setContent(e.target.value)}
                />
              </Field>
              <Field>
                <FieldLabel htmlFor="sms-template-desc">描述（可选）</FieldLabel>
                <Input
                  id="sms-template-desc"
                  value={description}
                  onChange={(e) => setDescription(e.target.value)}
                />
              </Field>
              {error ? <FieldError>{error}</FieldError> : null}
              <div className="flex justify-end">
                <Button type="submit" disabled={create.isPending || !name.trim() || !content.trim()}>
                  {create.isPending ? <Spinner /> : <PlusIcon data-icon="inline-start" />}
                  创建模板
                </Button>
              </div>
            </form>
          </CardContent>
        </Card>
      ) : null}

      {loading ? (
        isMobile ? (
          <MobileCardSkeleton rows={3} />
        ) : (
          <Table>
            <TableBody>
              <TableSkeletonRows rows={3} columns={5} />
            </TableBody>
          </Table>
        )
      ) : loadError ? (
        <ErrorState
          title="模板暂时无法加载"
          message={errorMessage(loadError)}
          onRetry={onRetry}
        />
      ) : templates.length === 0 ? (
        <EmptyState
          icon={<FileTextIcon />}
          title="还没有短信模板"
          description="模板在 Hive 中按标准方言编写，审核通过并配置上游模板 code 后即可发送。"
        />
      ) : isMobile ? (
        <MobileCardList>
          {templates.map((template) => {
            const meta =
              TEMPLATE_STATUS[template.status] ?? { tone: "neutral" as const, label: template.status };
            return (
              <Item key={template.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <ItemTitle className="min-w-0 truncate">{template.name}</ItemTitle>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                    <span className="text-xs text-muted-foreground">
                      {CATEGORY_LABEL[template.category] ?? template.category} · v{template.version}
                    </span>
                  </div>
                  <p className="font-mono text-xs text-muted-foreground break-words">
                    {template.content}
                  </p>
                </ItemContent>
                {group.canWrite ? (
                  <ItemActions>
                  <div className="flex flex-wrap justify-end gap-1.5">
                    {template.status !== "approved" ? (
                      <Button
                        size="sm"
                        variant="outline"
                        disabled={approve.isPending}
                        onClick={() => {
                          const code =
                            template.providerRefs.aliyun?.templateCode ??
                            window.prompt("请输入上游模板 code（如 SMS_123456）") ??
                            "";
                          if (!code.trim()) return;
                          approve.mutate(
                            { id: template.id, templateCode: code.trim() },
                            {
                              onSuccess: () => toast.success("模板已审核通过"),
                              onError: (err) => toast.error(errorMessage(err)),
                            },
                          );
                        }}
                      >
                        审核通过
                      </Button>
                    ) : null}
                    <Button size="sm" variant="outline" onClick={() => setDeleteTarget(template)}>
                      <Trash2Icon data-icon="inline-start" />
                      删除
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
              <TableHead>名称</TableHead>
              <TableHead>分类</TableHead>
              <TableHead>状态</TableHead>
              <TableHead>版本</TableHead>
              <TableHead>内容</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {templates.map((template) => {
              const meta =
                TEMPLATE_STATUS[template.status] ?? { tone: "neutral" as const, label: template.status };
              return (
                <TableRow key={template.id}>
                  <TableCell className="font-medium">{template.name}</TableCell>
                  <TableCell>{CATEGORY_LABEL[template.category] ?? template.category}</TableCell>
                  <TableCell>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                  </TableCell>
                  <TableCell className="tabular-nums">v{template.version}</TableCell>
                  <TableCell className="max-w-md truncate font-mono text-xs">
                    {template.content}
                  </TableCell>
                  <TableCell className="text-right">
                    {group.canWrite ? (
                      <div className="flex flex-wrap justify-end gap-1.5">
                        {template.status !== "approved" ? (
                          <Button
                            size="sm"
                            variant="outline"
                            disabled={approve.isPending}
                            onClick={() => {
                              const code =
                                template.providerRefs.aliyun?.templateCode ??
                                window.prompt("请输入上游模板 code（如 SMS_123456）") ??
                                "";
                              if (!code.trim()) return;
                              approve.mutate(
                                { id: template.id, templateCode: code.trim() },
                                {
                                  onSuccess: () => toast.success("模板已审核通过"),
                                  onError: (err) => toast.error(errorMessage(err)),
                                },
                              );
                            }}
                          >
                            审核通过
                          </Button>
                        ) : null}
                        <Button
                          size="sm"
                          variant="outline"
                          onClick={() => setDeleteTarget(template)}
                        >
                          <Trash2Icon data-icon="inline-start" />
                          删除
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
      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteTarget(null);
        }}
        title="删除短信模板"
        description={<>将删除模板「{deleteTarget?.name ?? ""}」。已发送记录保留。</>}
        confirmLabel="删除模板"
        pending={remove.isPending}
        onConfirm={() => {
          if (!deleteTarget) return;
          remove.mutate(deleteTarget.id, {
            onSuccess: () => {
              toast.success(`已删除模板 ${deleteTarget.name}`);
              setDeleteTarget(null);
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
    </div>
  );
}

function MemberPanel({ group }: { group: SmsGroup }) {
  const isMobile = useIsMobile(1024);
  const members = useSmsMembers(group.id);
  const setMember = useSetSmsMember();
  const remove = useRemoveSmsMember();
  const [accountId, setAccountId] = useState("");
  const [role, setRole] = useState("viewer");
  const [error, setError] = useState<string | null>(null);
  const items = members.data?.items ?? [];
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!accountId.trim()) return;
    setError(null);
    setMember.mutate(
      { groupId: group.id, accountId: accountId.trim(), role },
      {
        onSuccess: () => {
          setAccountId("");
          toast.success("已更新分组成员");
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };
  return (
    <div className="flex flex-col gap-4">
      {group.canManage ? (
        <form onSubmit={submit} className="flex flex-col gap-2 sm:flex-row sm:items-end">
          <Field className="flex-1">
            <FieldLabel htmlFor="sms-member-account">账号 id</FieldLabel>
            <Input
              id="sms-member-account"
              value={accountId}
              placeholder="账号 uuid"
              onChange={(event) => setAccountId(event.target.value)}
            />
          </Field>
          <Field className="w-40">
            <FieldLabel htmlFor="sms-member-role">角色</FieldLabel>
            <Select
              value={role}
              onValueChange={(value) => value && setRole(value)}
              items={[
                { label: "只读", value: "viewer" },
                { label: "可发送", value: "operator" },
                { label: "管理员", value: "manager" },
              ]}
            >
              <SelectTrigger id="sms-member-role" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  <SelectItem value="viewer">只读</SelectItem>
                  <SelectItem value="operator">可发送</SelectItem>
                  <SelectItem value="manager">管理员</SelectItem>
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          <Button type="submit" disabled={setMember.isPending || !accountId.trim()}>
            {setMember.isPending ? <Spinner /> : <UsersIcon data-icon="inline-start" />}
            添加成员
          </Button>
        </form>
      ) : null}
      {error ? <FieldError>{error}</FieldError> : null}
      {members.isPending ? (
        <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
          <Spinner /> 加载成员…
        </div>
      ) : members.isError ? (
        <ErrorState
          title="成员暂时无法加载"
          message={errorMessage(members.error)}
          onRetry={() => void members.refetch()}
        />
      ) : items.length === 0 ? (
        <EmptyState
          icon={<UsersIcon />}
          title="还没有分组成员"
          description="按分组授予不同账号只读 / 可发送 / 管理员角色；admin 与 sms:admin 能力持有者直通全部组。"
        />
      ) : isMobile ? (
        <MobileCardList>
          {items.map((member) => (
            <Item key={member.accountId} variant="outline" role="listitem">
              <ItemContent className="min-w-0">
                <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                  <ItemTitle className="min-w-0 truncate">{member.username}</ItemTitle>
                  <Badge variant="outline">{ROLE_LABEL[member.role] ?? member.role}</Badge>
                </div>
                <p className="font-mono text-xs text-muted-foreground break-words">{member.accountId}</p>
              </ItemContent>
              <ItemActions>
                {group.canManage ? (
                  <Button
                    size="sm"
                    variant="outline"
                    disabled={remove.isPending}
                    onClick={() =>
                      remove.mutate(
                        { groupId: group.id, accountId: member.accountId },
                        {
                          onSuccess: () => toast.success("已移除成员"),
                          onError: (err) => toast.error(errorMessage(err)),
                        },
                      )
                    }
                  >
                    移除
                  </Button>
                ) : (
                  <span className="text-xs text-muted-foreground">—</span>
                )}
              </ItemActions>
            </Item>
          ))}
        </MobileCardList>
      ) : (
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>账号</TableHead>
              <TableHead>用户名</TableHead>
              <TableHead>角色</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {items.map((member) => (
              <TableRow key={member.accountId}>
                <TableCell className="font-mono text-xs">{member.accountId}</TableCell>
                <TableCell>{member.username}</TableCell>
                <TableCell>
                  <Badge variant="outline">{ROLE_LABEL[member.role] ?? member.role}</Badge>
                </TableCell>
                <TableCell className="text-right">
                  {group.canManage ? (
                    <Button
                      size="sm"
                      variant="outline"
                      disabled={remove.isPending}
                      onClick={() =>
                        remove.mutate(
                          { groupId: group.id, accountId: member.accountId },
                          {
                            onSuccess: () => toast.success("已移除成员"),
                            onError: (err) => toast.error(errorMessage(err)),
                          },
                        )
                      }
                    >
                      移除
                    </Button>
                  ) : (
                    <span className="text-xs text-muted-foreground">—</span>
                  )}
                </TableCell>
              </TableRow>
            ))}
          </TableBody>
        </Table>
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// page
// ---------------------------------------------------------------------------

export function SmsPage() {
  const isMobile = useIsMobile(1024);
  const { can, isLoading: capabilitiesLoading } = useCapabilities();
  const canRead = can("sms:read");
  const canAdminGroups = can("sms:admin");
  const groupsQuery = useSmsGroups(!capabilitiesLoading && canRead);
  const createGroup = useCreateSmsGroup();
  const deleteGroup = useDeleteSmsGroup();
  const groups = groupsQuery.data?.items ?? [];

  const [selectedGroupId, setSelectedGroupId] = useState<string | null>(null);
  const selectedGroup =
    groups.find((group) => group.id === selectedGroupId) ?? groups[0] ?? null;
  const groupId = selectedGroup?.id ?? null;

  const templatesQuery = useSmsTemplates(groupId && canRead ? groupId : null);
  const templates = templatesQuery.data?.items ?? [];

  const messagesQuery = useSmsMessages(
    { groupId: groupId ?? undefined, page: 1, pageSize: 20 },
    Boolean(groupId),
  );
  const usageQuery = useSmsUsage({ groupId: groupId ?? undefined }, Boolean(groupId));
  const send = useSmsSend();
  const syncMessage = useSyncSmsMessage();

  const [createGroupOpen, setCreateGroupOpen] = useState(false);
  const [sendOpen, setSendOpen] = useState(false);
  const [sendError, setSendError] = useState<string | null>(null);
  const [deleteGroupTarget, setDeleteGroupTarget] = useState<SmsGroup | null>(null);
  const [selectedMessageId, setSelectedMessageId] = useState<string | null>(null);
  const messageDetail = useSmsMessage(selectedMessageId);
  const selectedMessage =
    messageDetail.data?.message ??
    messagesQuery.data?.items.find((message) => message.id === selectedMessageId) ??
    null;

  if (capabilitiesLoading) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
        {isMobile ? (
          <MobileCardSkeleton rows={4} />
        ) : (
          <Table>
            <TableBody>
              <TableSkeletonRows rows={4} columns={5} />
            </TableBody>
          </Table>
        )}
      </div>
    );
  }

  if (!canRead) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={PAGE_TITLE} description={PAGE_DESC} />
        <CapabilityDenied
          need="sms:read"
          title="无法查看短信服务"
          description="查看短信服务需要「查看短信」能力，或被加入某个短信分组；请联系管理员授权。"
        />
      </div>
    );
  }

  const forbidden = isForbidden(groupsQuery.error);

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title={PAGE_TITLE}
        description={PAGE_DESC}
        actions={
          <Button
            variant="outline"
            onClick={() => {
              void groupsQuery.refetch();
              if (groupId) void templatesQuery.refetch();
            }}
          >
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
        }
      />

      {groupsQuery.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={3} />
        ) : (
          <Table>
            <TableBody>
              <TableSkeletonRows rows={3} columns={5} />
            </TableBody>
          </Table>
        )
      ) : forbidden ? (
        <EmptyState
          icon={<MessageSquareIcon />}
          title="当前账号没有短信服务权限"
          description="短信分组按成员角色与 sms:* 能力授权；请联系管理员把你加入相应分组。"
        />
      ) : groupsQuery.isError ? (
        <ErrorState
          title="短信分组暂时无法加载"
          message={errorMessage(groupsQuery.error)}
          onRetry={() => void groupsQuery.refetch()}
        />
      ) : groups.length === 0 ? (
        <EmptyState
          icon={<MessageSquareIcon />}
          title="还没有短信分组（频道）"
          description="分组是短信授权与发送的边界：一个分组拥有自己的上游通道、签名与模板。"
          action={
            canAdminGroups ? (
              <Button onClick={() => setCreateGroupOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                新建短信分组
              </Button>
            ) : undefined
          }
        />
      ) : (
        <>
          <Card>
            <CardHeader className="flex flex-row items-start justify-between gap-3">
              <div>
                <CardTitle>短信分组</CardTitle>
                <CardDescription>
                  选择分组查看其通道、签名、模板、成员、发送记录与用量。
                </CardDescription>
              </div>
              {canAdminGroups ? (
                <Button size="sm" onClick={() => setCreateGroupOpen(true)}>
                  <PlusIcon data-icon="inline-start" />
                  新建分组
                </Button>
              ) : null}
            </CardHeader>
            <CardContent className="flex flex-col gap-3">
              <div className="flex flex-wrap gap-2">
                {groups.map((group) => {
                  const meta =
                    GROUP_STATUS_LABEL[group.status] ?? {
                      tone: "neutral" as const,
                      label: group.status,
                    };
                  const active = group.id === groupId;
                  return (
                    <Button
                      key={group.id}
                      size="sm"
                      variant={active ? "default" : "outline"}
                      onClick={() => setSelectedGroupId(group.id)}
                    >
                      {group.name}
                      <Badge variant="secondary" className="ml-1">
                        {meta.label}
                      </Badge>
                    </Button>
                  );
                })}
              </div>
              {selectedGroup ? (
                <>
                  <Separator />
                  <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-sm text-muted-foreground">
                    <span className="font-mono text-xs">{selectedGroup.slug}</span>
                    <span>通道 {selectedGroup.channelCount}</span>
                    <span>签名 {selectedGroup.signatureCount}</span>
                    <span>模板 {selectedGroup.templateCount}</span>
                    <span>成员 {selectedGroup.memberCount}</span>
                    <span>
                      我的角色：{ROLE_LABEL[selectedGroup.myRole] ?? "非成员（全局能力）"}
                    </span>
                  </div>
                </>
              ) : null}
            </CardContent>
          </Card>

          {selectedGroup ? (
            <Tabs defaultValue="templates">
              <TabsList className="h-auto max-w-full flex-wrap justify-start gap-1 data-[variant=default]:h-auto">
                <TabsTrigger value="templates">
                  <FileTextIcon data-icon="inline-start" />
                  模板
                </TabsTrigger>
                <TabsTrigger value="channels">
                  <ServerIcon data-icon="inline-start" />
                  通道
                </TabsTrigger>
                <TabsTrigger value="signatures">
                  <ShieldIcon data-icon="inline-start" />
                  签名
                </TabsTrigger>
                <TabsTrigger value="members">
                  <UsersIcon data-icon="inline-start" />
                  成员
                </TabsTrigger>
                <TabsTrigger value="messages">
                  <ActivityIcon data-icon="inline-start" />
                  记录
                </TabsTrigger>
                <TabsTrigger value="usage">
                  <RadioTowerIcon data-icon="inline-start" />
                  用量
                </TabsTrigger>
              </TabsList>

              <TabsContent value="templates" className="pt-3" key={`templates-${selectedGroup.id}`}>
                {selectedGroup.canSend ? (
                  <div className="mb-3 flex justify-end">
                    <Button
                      size="sm"
                      onClick={() => {
                        setSendError(null);
                        setSendOpen(true);
                      }}
                    >
                      <SendIcon data-icon="inline-start" />
                      发送短信
                    </Button>
                  </div>
                ) : null}
                <TemplatePanel
                  group={selectedGroup}
                  templates={templates}
                  loading={templatesQuery.isPending}
                  loadError={templatesQuery.error}
                  onRetry={() => void templatesQuery.refetch()}
                />
              </TabsContent>

              <TabsContent value="channels" className="pt-3" key={`channels-${selectedGroup.id}`}>
                <ChannelPanel group={selectedGroup} />
              </TabsContent>

              <TabsContent value="signatures" className="pt-3" key={`signatures-${selectedGroup.id}`}>
                <SignaturePanel group={selectedGroup} />
              </TabsContent>

              <TabsContent value="members" className="pt-3" key={`members-${selectedGroup.id}`}>
                <MemberPanel group={selectedGroup} />
              </TabsContent>

              <TabsContent value="messages" className="pt-3">
                <div className="flex flex-col gap-3">
                  {messagesQuery.isPending ? (
                    <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
                      <Spinner /> 加载发送记录…
                    </div>
                  ) : messagesQuery.isError ? (
                    <ErrorState
                      title="发送记录暂时无法加载"
                      message={errorMessage(messagesQuery.error)}
                      onRetry={() => void messagesQuery.refetch()}
                    />
                  ) : (messagesQuery.data?.items ?? []).length === 0 ? (
                    <EmptyState
                      icon={<ActivityIcon />}
                      title="还没有发送记录"
                      description="通过已审核模板发送后，记录会出现在这里（号码与正文只显示掩码）。"
                    />
                  ) : (
                    <>
                      {isMobile ? (
                        <MobileCardList>
                          {(messagesQuery.data?.items ?? []).map((message) => {
                            const meta =
                              MESSAGE_STATUS[message.status] ?? { tone: "neutral" as const, label: message.status };
                            return (
                              <Item key={message.id} variant="outline" role="listitem">
                                <ItemContent className="min-w-0">
                                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                                    <ItemTitle className="min-w-0 truncate font-mono">
                                      {message.toMasked}
                                    </ItemTitle>
                                    <StatusBadge tone={meta.tone} label={meta.label} />
                                  </div>
                                  <p className="font-mono text-xs text-muted-foreground break-words">
                                    {message.bodyMasked || "—"}
                                  </p>
                                  <p className="text-xs text-muted-foreground">
                                    {message.provider} · {formatDateTime(message.createdAt)}
                                    {message.errorCode ? ` · ${message.errorCode}` : ""}
                                  </p>
                                </ItemContent>
                                <ItemActions>
                  <div className="flex flex-wrap justify-end gap-1.5">
                                  <Button
                                    size="sm"
                                    variant="outline"
                                    onClick={() => setSelectedMessageId(message.id)}
                                  >
                                    详情
                                  </Button>
                                  {selectedGroup?.canSend ? (
                                    <Button
                                      size="sm"
                                      variant="outline"
                                      disabled={syncMessage.isPending}
                                      onClick={() =>
                                        syncMessage.mutate(message.id, {
                                          onSuccess: (result) =>
                                            toast.success(
                                              result.changed
                                                ? `状态已同步：${result.message.status}`
                                                : "状态无变化",
                                            ),
                                          onError: (err) => toast.error(errorMessage(err)),
                                        })
                                      }
                                    >
                                      同步状态
                                    </Button>
                                  ) : null}
                                </div>
                  </ItemActions>
                              </Item>
                            );
                          })}
                        </MobileCardList>
                      ) : (
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>接收号码</TableHead>
                              <TableHead>状态</TableHead>
                              <TableHead>上游</TableHead>
                              <TableHead>错误</TableHead>
                              <TableHead>时间</TableHead>
                              <TableHead className="text-right">操作</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {(messagesQuery.data?.items ?? []).map((message) => (
                              <MessageRow
                                key={message.id}
                                message={message}
                                canSync={selectedGroup?.canSend ?? false}
                                onSelect={() => setSelectedMessageId(message.id)}
                                onSync={() =>
                                  syncMessage.mutate(message.id, {
                                    onSuccess: (result) =>
                                      toast.success(
                                        result.changed
                                          ? `状态已同步：${result.message.status}`
                                          : "状态无变化",
                                      ),
                                    onError: (err) => toast.error(errorMessage(err)),
                                  })
                                }
                                syncing={syncMessage.isPending}
                              />
                            ))}
                          </TableBody>
                        </Table>
                      )}
                      {selectedMessage ? (
                        <Card>
                          <CardHeader>
                            <CardTitle>发送详情</CardTitle>
                            <CardDescription className="font-mono text-xs">
                              {selectedMessage.id}
                            </CardDescription>
                          </CardHeader>
                          <CardContent className="flex flex-col gap-2 text-sm">
                            <div className="grid gap-2 sm:grid-cols-2">
                              <DetailRow label="接收号码" value={selectedMessage.toMasked} />
                              <DetailRow label="状态" value={selectedMessage.status} />
                              <DetailRow
                                label="正文预览"
                                value={selectedMessage.bodyMasked || "—"}
                              />
                              <DetailRow
                                label="上游消息 id"
                                value={selectedMessage.providerMessageId ?? "—"}
                              />
                              <DetailRow
                                label="错误"
                                value={
                                  selectedMessage.errorCode
                                    ? `${selectedMessage.errorCode}${selectedMessage.errorMessage ? `：${selectedMessage.errorMessage}` : ""}`
                                    : "—"
                                }
                              />
                              <DetailRow
                                label="创建时间"
                                value={formatDateTime(selectedMessage.createdAt)}
                              />
                            </div>
                            {selectedMessage.attempts && selectedMessage.attempts.length > 0 ? (
                              <p className="text-xs text-muted-foreground">
                                尝试次数：{selectedMessage.attempts.length}
                              </p>
                            ) : null}
                          </CardContent>
                        </Card>
                      ) : null}
                    </>
                  )}
                </div>
              </TabsContent>

              <TabsContent value="usage" className="pt-3">
                <div className="flex flex-col gap-3">
                  {usageQuery.isPending ? (
                    <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
                      <Spinner /> 加载用量…
                    </div>
                  ) : usageQuery.isError ? (
                    <ErrorState
                      title="用量暂时无法加载"
                      message={errorMessage(usageQuery.error)}
                      onRetry={() => void usageQuery.refetch()}
                    />
                  ) : (usageQuery.data?.items ?? []).length === 0 ? (
                    <EmptyState
                      icon={<ActivityIcon />}
                      title="还没有用量记录"
                      description="该分组发送短信后，这里会按上游与结果统计条数、分段与结果，不含价格字段。"
                      action={
                        selectedGroup?.canSend ? (
                          <Button size="sm" onClick={() => setSendOpen(true)}>
                            <SendIcon data-icon="inline-start" />
                            发送短信
                          </Button>
                        ) : undefined
                      }
                    />
                  ) : (
                    <>
                      <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
                        <StatTile label="发送条数" value={usageQuery.data?.summary.total ?? 0} />
                        <StatTile label="已送达" value={usageQuery.data?.summary.delivered ?? 0} />
                        <StatTile label="失败" value={usageQuery.data?.summary.failed ?? 0} />
                        <StatTile label="分段数" value={usageQuery.data?.summary.segments ?? 0} />
                      </div>
                      <p className="text-xs text-muted-foreground">
                        只做客观计量（条数、分段与结果），不含价格字段。
                      </p>
                      {(usageQuery.data?.items ?? []).length > 0 ? (
                        <Table>
                          <TableHeader>
                            <TableRow>
                              <TableHead>上游</TableHead>
                              <TableHead>结果</TableHead>
                              <TableHead>条数</TableHead>
                              <TableHead>分段</TableHead>
                            </TableRow>
                          </TableHeader>
                          <TableBody>
                            {(usageQuery.data?.items ?? []).map((item, index) => (
                              <TableRow key={`${item.provider}-${item.outcome}-${index}`}>
                                <TableCell>{item.provider}</TableCell>
                                <TableCell>{OUTCOME_LABEL[item.outcome] ?? item.outcome}</TableCell>
                                <TableCell className="tabular-nums">{item.count}</TableCell>
                                <TableCell className="tabular-nums">{item.segments}</TableCell>
                              </TableRow>
                            ))}
                          </TableBody>
                        </Table>
                      ) : null}
                    </>
                  )}
                </div>
              </TabsContent>
            </Tabs>
          ) : null}

          {selectedGroup && canAdminGroups ? (
            <div className="flex justify-end">
              <Button
                size="sm"
                variant="outline"
                onClick={() => setDeleteGroupTarget(selectedGroup)}
              >
                <Trash2Icon data-icon="inline-start" />
                删除当前分组
              </Button>
            </div>
          ) : null}
        </>
      )}

      <GroupCreateDialog
        open={createGroupOpen}
        onOpenChange={setCreateGroupOpen}
        pending={createGroup.isPending}
        error={
          createGroup.isError ? errorMessage(createGroup.error) : null
        }
        onSubmit={(input) =>
          createGroup.mutate(input, {
            onSuccess: (result) => {
              setCreateGroupOpen(false);
              setSelectedGroupId(result.group.id);
              toast.success(`已创建分组 ${result.group.name}`);
            },
          })
        }
      />

      {selectedGroup ? (
        <SendDialog
          open={sendOpen}
          onOpenChange={setSendOpen}
          group={selectedGroup}
          templates={templates}
          pending={send.isPending}
          error={sendError}
          onSubmit={(input) => {
            setSendError(null);
            send.mutate(
              {
                groupId: selectedGroup.id,
                templateId: input.templateId,
                to: input.to,
                params: input.params,
                requestId: input.requestId || undefined,
              },
              {
                onSuccess: (result) => {
                  setSendOpen(false);
                  toast.success(
                    result.duplicate
                      ? "幂等重放：返回既有发送记录"
                      : `已提交发送（${result.message.status}）`,
                  );
                },
                onError: (err) => setSendError(errorMessage(err)),
              },
            );
          }}
        />
      ) : null}

      <ConfirmDestructive
        open={deleteGroupTarget !== null}
        onOpenChange={(next) => {
          if (!next) setDeleteGroupTarget(null);
        }}
        title="删除短信分组"
        description={
          <>
            将删除分组「{deleteGroupTarget?.name ?? ""}」及其通道、签名、模板、发送记录与成员，不可恢复。
          </>
        }
        confirmLabel="删除分组"
        confirmWord={deleteGroupTarget?.slug}
        confirmWordHint="键入分组标识以确认"
        pending={deleteGroup.isPending}
        onConfirm={() => {
          if (!deleteGroupTarget) return;
          deleteGroup.mutate(deleteGroupTarget.id, {
            onSuccess: () => {
              toast.success(`已删除分组 ${deleteGroupTarget.name}`);
              setDeleteGroupTarget(null);
              setSelectedGroupId(null);
            },
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />
    </div>
  );
}

function MessageRow({
  message,
  canSync,
  onSelect,
  onSync,
  syncing,
}: {
  message: SmsMessage;
  canSync: boolean;
  onSelect: () => void;
  onSync: () => void;
  syncing: boolean;
}) {
  const meta =
    MESSAGE_STATUS[message.status] ?? { tone: "neutral" as const, label: message.status };
  return (
    <TableRow>
      <TableCell className="font-mono text-xs">{message.toMasked}</TableCell>
      <TableCell>
        <StatusBadge tone={meta.tone} label={meta.label} />
      </TableCell>
      <TableCell>{message.provider}</TableCell>
      <TableCell className="text-xs text-muted-foreground">{message.errorCode ?? "—"}</TableCell>
      <TableCell className="text-xs text-muted-foreground">
        {formatDateTime(message.createdAt)}
      </TableCell>
      <TableCell className="text-right">
        <div className="flex flex-wrap justify-end gap-1.5">
          <Button size="sm" variant="outline" onClick={onSelect}>
            详情
          </Button>
          {canSync ? (
            <Button size="sm" variant="outline" disabled={syncing} onClick={onSync}>
              同步状态
            </Button>
          ) : null}
        </div>
      </TableCell>
    </TableRow>
  );
}

function DetailRow({ label, value }: { label: string; value: string }) {
  return (
    <div className="flex flex-col gap-0.5">
      <span className="text-xs text-muted-foreground">{label}</span>
      <span className="break-words">{value}</span>
    </div>
  );
}

function StatTile({ label, value }: { label: string; value: number }) {
  return (
    <Card>
      <CardContent className="flex flex-col gap-1 pt-4">
        <span className="text-xs text-muted-foreground">{label}</span>
        <span className="text-2xl font-semibold tabular-nums">{value}</span>
      </CardContent>
    </Card>
  );
}
