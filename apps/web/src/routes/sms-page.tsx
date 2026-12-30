// FDE2E Hive web —— 短信服务 `/sms`（频道运营台：频道切换器 + KPI + 6 Tab 面板）
//
// 权限门：进入需 sms:read 或任一短信分组成员（/api/auth/me 派生）。写动作按分组能力
// （canSend/canWrite/canManage）与全局 sms:* 能力显示；服务端仍二次校验。
// 五态：加载骨架 / 引导式空态 / 错误可重试 / 权限不足 / 成功 toast；<1024 卡片化。
import { useEffect, useLayoutEffect, useMemo, useState, type FormEvent, type ReactNode } from "react";
import { Link } from "react-router";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  ActivityIcon,
  ChevronRightIcon,
  ExternalLinkIcon,
  FileTextIcon,
  KeyRoundIcon,
  MessageSquareIcon,
  PencilIcon,
  PlusIcon,
  RadioTowerIcon,
  RefreshCcwIcon,
  SearchIcon,
  SendIcon,
  ServerIcon,
  ShieldIcon,
  TriangleAlertIcon,
  Trash2Icon,
  UsersIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { DataPagination } from "@/components/blocks/data-pagination";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { StatusBadge } from "@/components/blocks/status-badge";
import {
  ChartStatCard,
  UsageSeriesChart,
  UsageSeriesTable,
  buildUsageSeriesWindow,
  usageSeriesWindowFromEndpoints,
  utcDayStartMs,
} from "@/components/blocks/stat-card-chart";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Alert, AlertDescription } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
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
import {
  Sheet,
  SheetClose,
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
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { Textarea } from "@/components/ui/textarea";
import { ApiError } from "@/lib/api";
import { CapabilityDenied, useCapabilities } from "@/lib/capability-gate";
import { hiveOrigin } from "@/lib/entry";
import { useEntry } from "@/lib/entry-context";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useDebouncedValue, useMe } from "@/lib/hooks";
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
  useSmsRamAccounts,
  useSmsSend,
  useSmsSignatures,
  useSmsTemplates,
  useSmsUsage,
  useSyncSmsMessage,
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
  SmsUsageSummary,
} from "@/lib/sms-api";
import { cn } from "@/lib/utils";

const PAGE_TITLE = "短信服务";
const KPI_WINDOW_DAYS = 7;
const KPI_DAY_MS = 24 * 60 * 60 * 1000;
/** 用量 tab 的按天窗口上限：与 usageSeriesWindowFromEndpoints 的 maxDays 同值。 */
const USAGE_WINDOW_DAYS = 366;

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

const TEMPLATE_STATUS: Record<
  string,
  { tone: "success" | "warning" | "danger" | "info" | "neutral"; label: string }
> = {
  draft: { tone: "warning", label: "待审核" },
  submitted: { tone: "info", label: "审核中" },
  approved: { tone: "success", label: "已通过" },
  rejected: { tone: "danger", label: "已拒绝" },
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

type MessageStatusFilter = "all" | "delivered" | "failed";

const MESSAGE_STATUS_FILTERS: Array<{ value: MessageStatusFilter; label: string }> = [
  { value: "all", label: "全部" },
  { value: "delivered", label: "已送达" },
  { value: "failed", label: "失败" },
];

function visibleMessages(items: SmsMessage[], needle: string): SmsMessage[] {
  if (!needle) return items;
  return items.filter((message) =>
    [message.toMasked, message.requestId ?? "", message.providerRequestId ?? ""].some((value) =>
      value.toLowerCase().includes(needle),
    ),
  );
}

/** 待审核 = draft + submitted（模板与签名同口径）。 */
function isPendingReview(status: string): boolean {
  return status === "draft" || status === "submitted";
}

function isForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

type RoleContext = { isAdmin: boolean; canAdmin: boolean };

function roleLabel(role: string, ctx: RoleContext): string {
  if (role && ROLE_LABEL[role]) return ROLE_LABEL[role];
  if (ctx.isAdmin || ctx.canAdmin) return "管理员（全局能力）";
  return "非成员（全局能力）";
}

// ---------------------------------------------------------------------------
// dialogs: group / template / signature / member / approve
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
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>新建短信分组</DialogTitle>
        </DialogHeader>
        <form onSubmit={submit} className="flex flex-col gap-4">
          <FieldGroup className="gap-4">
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
          </FieldGroup>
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

function TemplateCreateDialog({
  open,
  onOpenChange,
  group,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  group: SmsGroup;
}) {
  const create = useCreateSmsTemplate();
  const [name, setName] = useState("");
  const [category, setCategory] = useState("otp");
  const [content, setContent] = useState("");
  const [description, setDescription] = useState("");
  const [templateCode, setTemplateCode] = useState("");
  const [touched, setTouched] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useLayoutEffect(() => {
    if (!open) return;
    setName("");
    setCategory("otp");
    setContent("");
    setDescription("");
    setTemplateCode("");
    setTouched(false);
    setError(null);
  }, [open]);
  const nameError = name.trim() ? null : "名称不能为空";
  const contentError = content.trim() ? null : "模板内容不能为空";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (nameError || contentError) return;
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
          onOpenChange(false);
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 w-[calc(100vw-2rem)] sm:max-w-lg overflow-y-auto">
        <DialogHeader>
          <DialogTitle>新建模板</DialogTitle>
          <DialogDescription>{group.name}</DialogDescription>
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <FieldGroup className="gap-4">
            <div className="grid gap-4 sm:grid-cols-2">
              <Field data-invalid={touched && nameError ? true : undefined}>
                <FieldLabel htmlFor="sms-template-name">名称</FieldLabel>
                <Input
                  id="sms-template-name"
                  value={name}
                  aria-invalid={touched && nameError ? true : undefined}
                  onChange={(e) => setName(e.target.value)}
                />
                {touched && nameError ? <FieldError>{nameError}</FieldError> : null}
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
            </div>
            <Field>
              <FieldLabel htmlFor="sms-template-code">阿里云模板 code（可选）</FieldLabel>
              <Input
                id="sms-template-code"
                value={templateCode}
                placeholder="SMS_123456"
                autoComplete="off"
                onChange={(e) => setTemplateCode(e.target.value)}
              />
            </Field>
            <Field data-invalid={touched && contentError ? true : undefined}>
              <FieldLabel htmlFor="sms-template-content">模板内容</FieldLabel>
              <Textarea
                id="sms-template-content"
                value={content}
                rows={3}
                placeholder="【Hive】您的验证码是{{code}}，5分钟内有效。"
                aria-invalid={touched && contentError ? true : undefined}
                onChange={(e) => setContent(e.target.value)}
              />
              {touched && contentError ? <FieldError>{contentError}</FieldError> : null}
            </Field>
            <Field>
              <FieldLabel htmlFor="sms-template-desc">描述（可选）</FieldLabel>
              <Input
                id="sms-template-desc"
                value={description}
                onChange={(e) => setDescription(e.target.value)}
              />
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? <Spinner /> : <PlusIcon data-icon="inline-start" />}
              创建模板
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ApproveTemplateDialog({
  template,
  group,
  onOpenChange,
}: {
  template: SmsTemplate | null;
  group: SmsGroup;
  onOpenChange: (open: boolean) => void;
}) {
  const approve = useApproveSmsTemplate();
  const [code, setCode] = useState("");
  const [touched, setTouched] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${template?.id ?? "none"}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    setCode(template?.providerRefs.aliyun?.templateCode ?? "");
    setTouched(false);
    setError(null);
  }
  const codeError = code.trim() ? null : "填写阿里云模板 code";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (!template || codeError) return;
    setError(null);
    approve.mutate(
      { id: template.id, templateCode: code.trim() },
      {
        onSuccess: () => {
          toast.success("模板已审核通过");
          onOpenChange(false);
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };
  return (
    <Dialog open={template !== null} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>审核通过模板</DialogTitle>
          <DialogDescription>
            {template?.name ?? ""} · {group.name}
          </DialogDescription>
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <Field data-invalid={touched && codeError ? true : undefined}>
            <FieldLabel htmlFor="sms-approve-code">阿里云模板 code</FieldLabel>
            <Input
              id="sms-approve-code"
              value={code}
              placeholder="SMS_123456"
              autoComplete="off"
              aria-invalid={touched && codeError ? true : undefined}
              onChange={(e) => setCode(e.target.value)}
            />
            {touched && codeError ? <FieldError>{codeError}</FieldError> : null}
          </Field>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={approve.isPending}>
              {approve.isPending ? <Spinner /> : null}
              审核通过
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function SignatureCreateDialog({
  open,
  onOpenChange,
  group,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  group: SmsGroup;
}) {
  const create = useCreateSmsSignature();
  const [name, setName] = useState("");
  const [notes, setNotes] = useState("");
  const [touched, setTouched] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useLayoutEffect(() => {
    if (!open) return;
    setName("");
    setNotes("");
    setTouched(false);
    setError(null);
  }, [open]);
  const nameError = name.trim() ? null : "签名名称不能为空";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (nameError) return;
    setError(null);
    create.mutate(
      { groupId: group.id, input: { name: name.trim(), notes: notes.trim() } },
      {
        onSuccess: () => {
          toast.success("已登记签名");
          onOpenChange(false);
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>登记签名</DialogTitle>
          <DialogDescription>{group.name}</DialogDescription>
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <FieldGroup className="gap-4">
            <Field data-invalid={touched && nameError ? true : undefined}>
              <FieldLabel htmlFor="sms-signature-name">签名名称（2–25 字）</FieldLabel>
              <Input
                id="sms-signature-name"
                value={name}
                aria-invalid={touched && nameError ? true : undefined}
                placeholder="如 Hive"
                onChange={(event) => setName(event.target.value)}
              />
              {touched && nameError ? <FieldError>{nameError}</FieldError> : null}
            </Field>
            <Field>
              <FieldLabel htmlFor="sms-signature-notes">备注（可选）</FieldLabel>
              <Input
                id="sms-signature-notes"
                value={notes}
                onChange={(event) => setNotes(event.target.value)}
              />
            </Field>
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={create.isPending}>
              {create.isPending ? <Spinner /> : <PlusIcon data-icon="inline-start" />}
              登记签名
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function MemberCreateDialog({
  open,
  onOpenChange,
  group,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  group: SmsGroup;
}) {
  const setMember = useSetSmsMember();
  const [accountId, setAccountId] = useState("");
  const [role, setRole] = useState("viewer");
  const [touched, setTouched] = useState(false);
  const [error, setError] = useState<string | null>(null);
  useLayoutEffect(() => {
    if (!open) return;
    setAccountId("");
    setRole("viewer");
    setTouched(false);
    setError(null);
  }, [open]);
  const accountError = accountId.trim() ? null : "账号 id 不能为空";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    setTouched(true);
    if (accountError) return;
    setError(null);
    setMember.mutate(
      { groupId: group.id, accountId: accountId.trim(), role },
      {
        onSuccess: () => {
          toast.success("已更新分组成员");
          onOpenChange(false);
        },
        onError: (err) => setError(errorMessage(err)),
      },
    );
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>添加成员</DialogTitle>
          <DialogDescription>{group.name}</DialogDescription>
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <form onSubmit={submit} className="flex flex-col gap-4" noValidate>
          <FieldGroup className="gap-4">
            <Field data-invalid={touched && accountError ? true : undefined}>
              <FieldLabel htmlFor="sms-member-account">账号 id</FieldLabel>
              <Input
                id="sms-member-account"
                value={accountId}
                placeholder="账号 uuid"
                aria-invalid={touched && accountError ? true : undefined}
                onChange={(event) => setAccountId(event.target.value)}
              />
              {touched && accountError ? <FieldError>{accountError}</FieldError> : null}
            </Field>
            <Field>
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
          </FieldGroup>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={setMember.isPending}>
              {setMember.isPending ? <Spinner /> : <UsersIcon data-icon="inline-start" />}
              添加成员
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

// ---------------------------------------------------------------------------
// channel dialogs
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
              <RamFieldLink>前往阿里云 RAM 管理</RamFieldLink>
            </>
          ) : null}
        </FieldDescription>
      ) : null}
      {!loading && activeCount > 0 && isAdmin ? (
        <FieldDescription>
          <RamFieldLink>管理 RAM 账户</RamFieldLink>
        </FieldDescription>
      ) : null}
    </Field>
  );
}

function ChannelAdvancedFields({
  open,
  onOpenChange,
  region,
  endpoint,
  onRegionChange,
  onEndpointChange,
  idPrefix,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  region: string;
  endpoint: string;
  onRegionChange: (value: string) => void;
  onEndpointChange: (value: string) => void;
  idPrefix: "sms-channel" | "sms-channel-edit";
}) {
  return (
    <Collapsible open={open} onOpenChange={onOpenChange}>
      <CollapsibleTrigger
        render={
          <Button type="button" variant="ghost" size="sm" className="group w-full justify-between" />
        }
      >
        <span className="flex items-center gap-1">
          <ChevronRightIcon
            data-icon="inline-start"
            className="transition-transform group-data-[panel-open]:rotate-90"
          />
          区域与 Endpoint
        </span>
        <span className="font-mono text-xs font-normal text-muted-foreground">
          {region || "cn-hangzhou"} · {endpoint || "默认 Endpoint"}
        </span>
      </CollapsibleTrigger>
      <CollapsibleContent className="pt-3">
        <div className="grid gap-4 sm:grid-cols-2">
          <Field>
            <FieldLabel htmlFor={`${idPrefix}-region`}>区域</FieldLabel>
            <Input
              id={`${idPrefix}-region`}
              value={region}
              placeholder="cn-hangzhou"
              autoComplete="off"
              onChange={(e) => onRegionChange(e.target.value)}
            />
          </Field>
          <Field>
            <FieldLabel htmlFor={`${idPrefix}-endpoint`}>Endpoint（可选）</FieldLabel>
            <Input
              id={`${idPrefix}-endpoint`}
              value={endpoint}
              placeholder={idPrefix === "sms-channel-edit" ? "留空保持原值" : "https://dysmsapi.aliyuncs.com/"}
              autoComplete="off"
              onChange={(e) => onEndpointChange(e.target.value)}
            />
          </Field>
        </div>
      </CollapsibleContent>
    </Collapsible>
  );
}

function ChannelCreateDialog({
  open,
  onOpenChange,
  groupName,
  onSubmit,
  pending,
  error,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  groupName: string;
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
  const [advancedOpen, setAdvancedOpen] = useState(false);
  useLayoutEffect(() => {
    if (!open) return;
    setName("");
    setRegion("cn-hangzhou");
    setEndpoint("");
    setRamAccountId("");
    setDefaultSign("");
    setStatus("draft");
    setPriority("100");
    setAdvancedOpen(false);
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
          <DialogDescription>{groupName}</DialogDescription>
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <form onSubmit={submit} className="flex flex-col gap-4">
          <FieldGroup className="gap-4">
            <Field>
              <FieldLabel htmlFor="sms-channel-name">通道名称</FieldLabel>
              <Input id="sms-channel-name" value={name} onChange={(e) => setName(e.target.value)} />
            </Field>
            <RamAccountSelectField
              id="sms-channel-ram-account"
              value={ramAccountId}
              onValueChange={setRamAccountId}
              accounts={accounts}
              loading={ramAccounts.isPending}
              isAdmin={isAdmin}
            />
            <ChannelAdvancedFields
              open={advancedOpen}
              onOpenChange={setAdvancedOpen}
              region={region}
              endpoint={endpoint}
              onRegionChange={setRegion}
              onEndpointChange={setEndpoint}
              idPrefix="sms-channel"
            />
            <div className="grid gap-4 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="sms-channel-sign">默认签名（可选）</FieldLabel>
                <Input
                  id="sms-channel-sign"
                  value={defaultSign}
                  onChange={(e) => setDefaultSign(e.target.value)}
                />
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
          </FieldGroup>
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
  const [advancedOpen, setAdvancedOpen] = useState(false);
  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${open ? "open" : "closed"}:${channel?.id ?? ""}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    setAdvancedOpen(false);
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
          {channel ? (
            <DialogDescription>
              {channel.name} · 优先级 {channel.priority}
            </DialogDescription>
          ) : null}
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <form onSubmit={submit} className="flex flex-col gap-4">
          <FieldGroup className="gap-4">
            <Field>
              <FieldLabel htmlFor="sms-channel-edit-name">通道名称</FieldLabel>
              <Input
                id="sms-channel-edit-name"
                value={name}
                onChange={(e) => setName(e.target.value)}
              />
            </Field>
            <RamAccountSelectField
              id="sms-channel-edit-ram-account"
              value={ramAccountId}
              onValueChange={setRamAccountId}
              accounts={accounts}
              loading={ramAccounts.isPending}
              isAdmin={isAdmin}
            />
            <ChannelAdvancedFields
              open={advancedOpen}
              onOpenChange={setAdvancedOpen}
              region={region}
              endpoint={endpoint}
              onRegionChange={setRegion}
              onEndpointChange={setEndpoint}
              idPrefix="sms-channel-edit"
            />
            <div className="grid gap-4 sm:grid-cols-2">
              <Field>
                <FieldLabel htmlFor="sms-channel-edit-sign">默认签名（可选）</FieldLabel>
                <Input
                  id="sms-channel-edit-sign"
                  value={defaultSign}
                  onChange={(e) => setDefaultSign(e.target.value)}
                />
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
          </FieldGroup>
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
  const [advancedOpen, setAdvancedOpen] = useState(false);
  useLayoutEffect(() => {
    if (!open) return;
    setTemplateId("");
    setTo("");
    setRequestId("");
    setParamValues({});
    setAdvancedOpen(false);
  }, [open, group.id]);
  const approved = useMemo(
    () => templates.filter((template) => template.status === "approved"),
    [templates],
  );
  const effectiveTemplateId = templateId || approved[0]?.id || "";
  const selected = approved.find((template) => template.id === effectiveTemplateId) ?? null;
  // 切换模板时只保留新模板仍定义的参数值（旧模板独有变量会被服务端拒绝）。
  useEffect(() => {
    if (!selected) return;
    const allowed = new Set(selected.variables.map((variable) => variable.key));
    setParamValues((current) => {
      const next: Record<string, string> = {};
      let changed = false;
      for (const [key, value] of Object.entries(current)) {
        if (allowed.has(key)) next[key] = value;
        else changed = true;
      }
      return changed ? next : current;
    });
  }, [selected]);
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (!selected) return;
    const allowed = new Set(selected.variables.map((variable) => variable.key));
    const params: Record<string, string> = {};
    for (const [key, value] of Object.entries(paramValues)) {
      if (allowed.has(key)) params[key] = value;
    }
    onSubmit({
      templateId: effectiveTemplateId,
      to: to.trim(),
      params,
      requestId: requestId.trim(),
    });
  };
  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 overflow-y-auto">
        <DialogHeader>
          <DialogTitle>发送短信</DialogTitle>
          <DialogDescription>{group.name} · 仅可使用已审核模板</DialogDescription>
        </DialogHeader>
        {error ? (
          <Alert variant="destructive">
            <AlertDescription>{error}</AlertDescription>
          </Alert>
        ) : null}
        <form onSubmit={submit} className="flex flex-col gap-4">
          <FieldGroup className="gap-4">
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
            <Collapsible open={advancedOpen} onOpenChange={setAdvancedOpen}>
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
                  高级
                </span>
                <span className="text-xs font-normal text-muted-foreground">幂等请求 id</span>
              </CollapsibleTrigger>
              <CollapsibleContent className="pt-3">
                <Field>
                  <FieldLabel htmlFor="sms-send-request-id">幂等请求 id（可选）</FieldLabel>
                  <Input
                    id="sms-send-request-id"
                    value={requestId}
                    onChange={(e) => setRequestId(e.target.value)}
                  />
                </Field>
              </CollapsibleContent>
            </Collapsible>
          </FieldGroup>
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
// admin → RAM link (hive 入口内用站内路由；accounts 入口指向 hive origin，避免死链)
// ---------------------------------------------------------------------------

function RamGuideLink() {
  const entry = useEntry();
  if (entry === "hive") {
    return (
      <Button variant="outline" render={<Link to="/aliyun-ram" />} nativeButton={false}>
        前往阿里云 RAM
      </Button>
    );
  }
  return (
    <Button
      variant="outline"
      render={<a href={`${hiveOrigin()}/aliyun-ram`} />}
      nativeButton={false}
    >
      前往阿里云 RAM
    </Button>
  );
}

/** 表单字段内的 RAM 链接：hive 入口站内路由；accounts 入口指向 hive origin（避免账号域死链）。 */
function RamFieldLink({ children }: { children: ReactNode }) {
  const entry = useEntry();
  const className = "underline underline-offset-4";
  if (entry === "hive") {
    return (
      <Link to="/aliyun-ram" className={className}>
        {children}
      </Link>
    );
  }
  return (
    <a href={`${hiveOrigin()}/aliyun-ram`} className={className}>
      {children}
    </a>
  );
}

function RamLink({ isAdmin }: { isAdmin: boolean }) {
  const entry = useEntry();
  if (!isAdmin) return null;
  const className = "inline-flex items-center gap-1 text-xs font-medium underline underline-offset-4";
  if (entry === "hive") {
    return (
      <Link to="/aliyun-ram" className={className}>
        查看 RAM 账户
        <ExternalLinkIcon className="size-3" aria-hidden="true" />
      </Link>
    );
  }
  return (
    <a href={`${hiveOrigin()}/aliyun-ram`} className={className}>
      查看 RAM 账户
      <ExternalLinkIcon className="size-3" aria-hidden="true" />
    </a>
  );
}

// ---------------------------------------------------------------------------
// channel panel
// ---------------------------------------------------------------------------

function ChannelCard({
  channel,
  canManage,
  isAdmin,
  actionsFor,
}: {
  channel: SmsChannel;
  canManage: boolean;
  isAdmin: boolean;
  actionsFor: (channel: SmsChannel) => ReactNode;
}) {
  const meta = CHANNEL_STATUS[channel.status] ?? { tone: "neutral" as const, label: channel.status };
  const accountDisabled = channel.ramAccountStatus !== "active";
  return (
    <Card>
      <CardHeader className="flex flex-row flex-wrap items-start justify-between gap-3">
        <div className="flex min-w-0 flex-wrap items-center gap-2">
          <CardTitle>{channel.name}</CardTitle>
          <StatusBadge tone={meta.tone} label={meta.label} />
          <Badge variant="outline">
            {channel.provider === "aliyun" ? "阿里云 Dysmsapi" : channel.provider}
          </Badge>
          <span className="text-xs text-muted-foreground">优先级 {channel.priority}</span>
        </div>
        {canManage ? <div className="flex flex-wrap justify-end gap-1.5">{actionsFor(channel)}</div> : null}
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="flex flex-wrap items-center gap-2 rounded-lg border bg-muted/40 px-3 py-2">
          <KeyRoundIcon className="size-4 text-muted-foreground" aria-hidden="true" />
          <span className="text-sm font-medium">{channel.ramAccountName || "—"}</span>
          <span className="font-mono text-xs text-muted-foreground">
            {channel.accessKeyIdMask || "••••••••"}
          </span>
          {accountDisabled ? (
            <StatusBadge tone="danger" label="账户已停用" />
          ) : (
            <StatusBadge tone="neutral" label="RAM 账户启用" />
          )}
          {!channel.secretsConfigured ? <StatusBadge tone="warning" label="未配置密钥" /> : null}
          <span className="grow" />
          {isAdmin ? <RamLink isAdmin={isAdmin} /> : null}
        </div>
        {accountDisabled ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertDescription>绑定的 RAM 账户已停用，启用账户后才能发送。</AlertDescription>
          </Alert>
        ) : null}
        <dl className="grid grid-cols-2 gap-x-4 gap-y-3 sm:grid-cols-4">
          <div className="flex min-w-0 flex-col gap-0.5">
            <dt className="text-xs text-muted-foreground">区域</dt>
            <dd className="font-mono text-xs">{channel.region || "—"}</dd>
          </div>
          <div className="flex min-w-0 flex-col gap-0.5">
            <dt className="text-xs text-muted-foreground">Endpoint</dt>
            <dd className="break-all font-mono text-xs">
              {channel.endpoint || "默认 Endpoint"}
            </dd>
          </div>
          <div className="flex min-w-0 flex-col gap-0.5">
            <dt className="text-xs text-muted-foreground">默认签名</dt>
            <dd className="text-xs">{channel.config?.defaultSignName || "—"}</dd>
          </div>
          <div className="flex min-w-0 flex-col gap-0.5">
            <dt className="text-xs text-muted-foreground">优先级</dt>
            <dd className="text-xs tabular-nums">{channel.priority}</dd>
          </div>
        </dl>
      </CardContent>
    </Card>
  );
}

function ChannelPanel({ group, isAdmin }: { group: SmsGroup; isAdmin: boolean }) {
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
        aria-label={`测试 ${channel.name}`}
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
        aria-label={`编辑 ${channel.name}`}
        onClick={() => {
          setEditError(null);
          setEditTarget(channel);
        }}
      >
        <PencilIcon data-icon="inline-start" />
        编辑
      </Button>
      <Button
        size="sm"
        variant="destructive"
        aria-label={`删除 ${channel.name}`}
        onClick={() => setDeleteTarget(channel)}
      >
        <Trash2Icon data-icon="inline-start" />
        删除
      </Button>
    </div>
  );

  return (
    <div className="flex flex-col gap-3">
      {!channels.isPending && !channels.isError && items.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{items.length} 个通道</span>
          <span className="grow" />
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
      ) : null}
      {channels.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={2} />
        ) : (
          <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载通道…
          </div>
        )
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
      ) : (
        <div className="flex flex-col gap-3">
          {items.map((channel) => (
            <ChannelCard
              key={channel.id}
              channel={channel}
              canManage={group.canManage}
              isAdmin={isAdmin}
              actionsFor={actionsFor}
            />
          ))}
        </div>
      )}
      <ChannelCreateDialog
        open={open}
        onOpenChange={setOpen}
        groupName={group.name}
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

// ---------------------------------------------------------------------------
// signature panel
// ---------------------------------------------------------------------------

function SignaturePanel({ group }: { group: SmsGroup }) {
  const isMobile = useIsMobile(1024);
  const signatures = useSmsSignatures(group.id);
  const update = useUpdateSmsSignature();
  const remove = useDeleteSmsSignature();
  const [createOpen, setCreateOpen] = useState(false);
  const [deleteTarget, setDeleteTarget] = useState<SmsSignature | null>(null);
  const items = signatures.data?.items ?? [];
  return (
    <div className="flex flex-col gap-3">
      {!signatures.isPending && !signatures.isError && items.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{items.length} 个签名</span>
          <span className="grow" />
          {group.canWrite ? (
            <Button size="sm" onClick={() => setCreateOpen(true)}>
              <PlusIcon data-icon="inline-start" />
              登记签名
            </Button>
          ) : null}
        </div>
      ) : null}
      {signatures.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={2} />
        ) : (
          <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载签名…
          </div>
        )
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
          action={
            group.canWrite ? (
              <Button size="sm" onClick={() => setCreateOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                登记签名
              </Button>
            ) : undefined
          }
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
                          aria-label={`标记通过 ${signature.name}`}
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
                        aria-label={`删除 ${signature.name}`}
                        onClick={() => setDeleteTarget(signature)}
                      >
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
                            aria-label={`标记通过 ${signature.name}`}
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
                          aria-label={`删除 ${signature.name}`}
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
      <SignatureCreateDialog open={createOpen} onOpenChange={setCreateOpen} group={group} />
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

// ---------------------------------------------------------------------------
// template panel
// ---------------------------------------------------------------------------

type TemplateFilter = "all" | "approved" | "pending";

function templateSubtitle(template: SmsTemplate): string {
  const code = template.providerRefs.aliyun?.templateCode;
  return `v${template.version}${code ? ` · ${code}` : ""}`;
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
  const remove = useDeleteSmsTemplate();
  const [createOpen, setCreateOpen] = useState(false);
  const [approveTarget, setApproveTarget] = useState<SmsTemplate | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<SmsTemplate | null>(null);
  const [query, setQuery] = useState("");
  const [filter, setFilter] = useState<TemplateFilter>("all");

  const needle = query.trim().toLowerCase();
  const visible = templates.filter((template) => {
    if (filter === "approved" && template.status !== "approved") return false;
    if (filter === "pending" && !isPendingReview(template.status)) return false;
    if (!needle) return true;
    return [template.name, template.content, template.providerRefs.aliyun?.templateCode ?? ""].some(
      (value) => value.toLowerCase().includes(needle),
    );
  });

  const filterButton = (value: TemplateFilter, label: string) => (
    <Button
      key={value}
      size="sm"
      variant={filter === value ? "secondary" : "outline"}
      aria-pressed={filter === value}
      onClick={() => setFilter(value)}
    >
      {label}
    </Button>
  );

  return (
    <div className="flex flex-col gap-3">
      {!loading && !loadError && templates.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          <div className="w-full sm:max-w-xs">
            <InputGroup>
              <InputGroupAddon>
                <SearchIcon />
              </InputGroupAddon>
              <InputGroupInput
                aria-label="搜索模板"
                placeholder="搜索模板"
                value={query}
                onChange={(event) => setQuery(event.target.value)}
              />
            </InputGroup>
          </div>
          <div className="flex flex-wrap items-center gap-1">
            {filterButton("all", "全部")}
            {filterButton("approved", "已通过")}
            {filterButton("pending", "待审核")}
          </div>
          <span className="grow" />
          {group.canWrite ? (
            <Button size="sm" onClick={() => setCreateOpen(true)}>
              <PlusIcon data-icon="inline-start" />
              新建模板
            </Button>
          ) : null}
        </div>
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
          title="还没有模板"
          action={
            group.canWrite ? (
              <Button size="sm" onClick={() => setCreateOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                新建模板
              </Button>
            ) : undefined
          }
        />
      ) : visible.length === 0 ? (
        <EmptyState
          icon={<FileTextIcon />}
          title="没有匹配的模板"
          action={
            <Button
              size="sm"
              variant="outline"
              onClick={() => {
                setQuery("");
                setFilter("all");
              }}
            >
              清除筛选
            </Button>
          }
        />
      ) : isMobile ? (
        <MobileCardList>
          {visible.map((template) => {
            const meta =
              TEMPLATE_STATUS[template.status] ?? { tone: "neutral" as const, label: template.status };
            return (
              <Item key={template.id} variant="outline" role="listitem">
                <ItemContent className="min-w-0">
                  <div className="flex min-w-0 flex-wrap items-center gap-1.5">
                    <ItemTitle className="min-w-0 truncate">{template.name}</ItemTitle>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                  </div>
                  <ItemDescription>
                    {CATEGORY_LABEL[template.category] ?? template.category} · {templateSubtitle(template)}
                  </ItemDescription>
                  <p className="font-mono text-xs break-words text-muted-foreground">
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
                          aria-label={`审核通过 ${template.name}`}
                          onClick={() => setApproveTarget(template)}
                        >
                          审核通过
                        </Button>
                      ) : null}
                      <Button
                        size="sm"
                        variant="outline"
                        aria-label={`删除 ${template.name}`}
                        onClick={() => setDeleteTarget(template)}
                      >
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
              <TableHead>内容</TableHead>
              <TableHead>状态</TableHead>
              <TableHead className="text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {visible.map((template) => {
              const meta =
                TEMPLATE_STATUS[template.status] ?? { tone: "neutral" as const, label: template.status };
              return (
                <TableRow key={template.id}>
                  <TableCell>
                    <div className="flex flex-col gap-0.5">
                      <span className="font-medium">{template.name}</span>
                      <span className="font-mono text-xs text-muted-foreground">
                        {templateSubtitle(template)}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge variant="outline">
                      {CATEGORY_LABEL[template.category] ?? template.category}
                    </Badge>
                  </TableCell>
                  <TableCell className="max-w-md truncate font-mono text-xs">
                    {template.content}
                  </TableCell>
                  <TableCell>
                    <StatusBadge tone={meta.tone} label={meta.label} />
                  </TableCell>
                  <TableCell className="text-right">
                    {group.canWrite ? (
                      <div className="flex flex-wrap justify-end gap-1.5">
                        {template.status !== "approved" ? (
                          <Button
                            size="sm"
                            variant="outline"
                            aria-label={`审核通过 ${template.name}`}
                            onClick={() => setApproveTarget(template)}
                          >
                            审核通过
                          </Button>
                        ) : null}
                        <Button
                          size="sm"
                          variant="outline"
                          aria-label={`删除 ${template.name}`}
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

      <TemplateCreateDialog open={createOpen} onOpenChange={setCreateOpen} group={group} />
      <ApproveTemplateDialog
        template={approveTarget}
        group={group}
        onOpenChange={(next) => {
          if (!next) setApproveTarget(null);
        }}
      />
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

// ---------------------------------------------------------------------------
// member panel
// ---------------------------------------------------------------------------

function MemberPanel({ group }: { group: SmsGroup }) {
  const isMobile = useIsMobile(1024);
  const members = useSmsMembers(group.id);
  const remove = useRemoveSmsMember();
  const [createOpen, setCreateOpen] = useState(false);
  const items = members.data?.items ?? [];
  return (
    <div className="flex flex-col gap-3">
      {!members.isPending && !members.isError && items.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          <span className="text-xs text-muted-foreground">{items.length} 位成员</span>
          <span className="grow" />
          {group.canManage ? (
            <Button size="sm" onClick={() => setCreateOpen(true)}>
              <PlusIcon data-icon="inline-start" />
              添加成员
            </Button>
          ) : null}
        </div>
      ) : null}
      {members.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={2} />
        ) : (
          <div role="status" className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载成员…
          </div>
        )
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
          action={
            group.canManage ? (
              <Button size="sm" onClick={() => setCreateOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                添加成员
              </Button>
            ) : undefined
          }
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
                <p className="font-mono text-xs break-words text-muted-foreground">
                  {member.accountId}
                </p>
              </ItemContent>
              <ItemActions>
                {group.canManage ? (
                  <Button
                    size="sm"
                    variant="outline"
                    aria-label={`移除 ${member.username}`}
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
                      aria-label={`移除 ${member.username}`}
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
      <MemberCreateDialog open={createOpen} onOpenChange={setCreateOpen} group={group} />
    </div>
  );
}

// ---------------------------------------------------------------------------
// message detail sheet
// ---------------------------------------------------------------------------

function MessageDetailSheet({
  messageId,
  message,
  canSync,
  syncing,
  onOpenChange,
  onSync,
}: {
  messageId: string | null;
  message: SmsMessage | null;
  canSync: boolean;
  syncing: boolean;
  onOpenChange: (open: boolean) => void;
  onSync: () => void;
}) {
  const meta = message
    ? (MESSAGE_STATUS[message.status] ?? { tone: "neutral" as const, label: message.status })
    : null;
  return (
    <Sheet open={messageId !== null} onOpenChange={onOpenChange}>
      <SheetContent side="right" className="w-full sm:max-w-lg">
        <SheetHeader>
          <SheetTitle>发送详情</SheetTitle>
          <SheetDescription className="sr-only">发送记录详情</SheetDescription>
        </SheetHeader>
        {message ? (
          <div className="flex min-h-0 flex-1 flex-col gap-4 overflow-y-auto px-4 pb-4">
            <div className="flex flex-wrap items-center gap-2">
              <span className="font-mono text-sm font-medium">{message.toMasked}</span>
              {meta ? <StatusBadge tone={meta.tone} label={meta.label} /> : null}
            </div>
            <dl className="grid gap-3 sm:grid-cols-2">
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">上游</dt>
                <dd className="text-sm">{message.provider}</dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">时间</dt>
                <dd className="text-sm">{formatDateTime(message.createdAt)}</dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">上游消息 id</dt>
                <dd className="font-mono text-xs break-all">{message.providerMessageId ?? "—"}</dd>
              </div>
              <div className="flex flex-col gap-0.5">
                <dt className="text-xs text-muted-foreground">幂等请求 id</dt>
                <dd className="font-mono text-xs break-all">{message.requestId ?? "—"}</dd>
              </div>
            </dl>
            <div className="flex flex-col gap-0.5 rounded-lg border bg-muted/40 p-3">
              <span className="text-xs text-muted-foreground">正文预览</span>
              <span className="font-mono text-xs break-words">{message.bodyMasked || "—"}</span>
            </div>
            <div className="flex flex-col gap-0.5 rounded-lg border bg-muted/40 p-3">
              <span className="text-xs text-muted-foreground">错误</span>
              <span className="font-mono text-xs break-all">
                {message.errorCode
                  ? `${message.errorCode}${message.errorMessage ? `：${message.errorMessage}` : ""}`
                  : "—"}
              </span>
            </div>
            <div className="flex flex-col gap-0.5 rounded-lg border bg-muted/40 p-3">
              <span className="text-xs text-muted-foreground">记录 ID</span>
              <span className="font-mono text-xs break-all">{message.id}</span>
            </div>
            {message.attempts && message.attempts.length > 0 ? (
              <p className="text-xs text-muted-foreground">
                尝试次数：{message.attempts.length}
              </p>
            ) : null}
          </div>
        ) : null}
        <SheetFooter className="flex-row justify-end">
          <SheetClose render={<Button variant="outline" />}>关闭</SheetClose>
          {message && canSync ? (
            <Button variant="outline" disabled={syncing} onClick={onSync}>
              <RefreshCcwIcon data-icon="inline-start" />
              同步状态
            </Button>
          ) : null}
        </SheetFooter>
      </SheetContent>
    </Sheet>
  );
}

// ---------------------------------------------------------------------------
// page header meta & KPI
// ---------------------------------------------------------------------------

/** 当前快照事实行（启用通道 / 待审核）：无历史时序，不做统计卡片。 */
function ChannelFacts({
  activeChannels,
  channelCount,
  channelsState,
  pending,
  pendingState,
  templatesPending,
  signaturesPending,
}: {
  activeChannels: number | null;
  channelCount: number;
  channelsState: "pending" | "error" | "ready";
  pending: number | null;
  pendingState: "pending" | "error" | "ready";
  templatesPending: number | null;
  signaturesPending: number | null;
}) {
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
      <span className="flex items-center gap-1.5">
        <span>启用通道</span>
        {channelsState === "pending" ? (
          <span>加载中…</span>
        ) : channelsState === "error" ? (
          <span>加载失败</span>
        ) : (
          <span className="font-medium text-foreground tabular-nums">
            {activeChannels} / {channelCount}
          </span>
        )}
        {channelsState === "ready" ? (
          <span>
            {activeChannels === channelCount && channelCount > 0
              ? "全部可用"
              : `${channelCount - (activeChannels ?? 0)} 个停用`}
          </span>
        ) : null}
      </span>
      <span className="flex items-center gap-1.5">
        <span>待审核</span>
        {pending !== null ? (
          <>
            <span
              className={cn(
                "font-medium tabular-nums",
                pending > 0 ? "text-warning" : "text-foreground",
              )}
            >
              {pending}
            </span>
            <span>模板 {templatesPending} · 签名 {signaturesPending}</span>
          </>
        ) : pendingState === "pending" ? (
          <span>加载中…</span>
        ) : (
          <span>加载失败</span>
        )}
      </span>
    </div>
  );
}

function StatCardSkeleton() {
  return (
    <Card size="sm" className="h-40 animate-pulse" aria-hidden="true">
      <CardContent className="flex flex-col gap-3 pt-4">
        <span className="text-sm text-muted-foreground">加载中…</span>
        <span className="text-2xl font-semibold tabular-nums text-muted-foreground">—</span>
        <span className="text-xs text-muted-foreground">—</span>
      </CardContent>
    </Card>
  );
}

/** 窗口内送达率（分母=发送条数；无发送时为 —）。 */
function deliveryRateText(summary: SmsUsageSummary | undefined): string {
  if (!summary || summary.total <= 0) return "—";
  return `${((summary.delivered / summary.total) * 100).toFixed(1)}%`;
}

// ---------------------------------------------------------------------------
// page
// ---------------------------------------------------------------------------

export function SmsPage() {
  const isMobile = useIsMobile(1024);
  const { can, isLoading: capabilitiesLoading } = useCapabilities();
  const isAdmin = isAdminAccount(useMe().data?.account.role);
  const canRead = can("sms:read");
  const canAdminGroups = can("sms:admin");
  const roleCtx: RoleContext = { isAdmin, canAdmin: canAdminGroups };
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
  const channelsQuery = useSmsChannels(groupId && canRead ? groupId : null);
  const channels = channelsQuery.data?.items ?? [];
  const signaturesQuery = useSmsSignatures(groupId && canRead ? groupId : null);
  const signatures = signaturesQuery.data?.items ?? [];

  const templatesPending =
    templatesQuery.isSuccess
      ? templates.filter((template) => isPendingReview(template.status)).length
      : null;
  const signaturesPending =
    signaturesQuery.isSuccess
      ? signatures.filter((signature) => isPendingReview(signature.status)).length
      : null;
  const pendingKpi =
    templatesPending !== null && signaturesPending !== null
      ? templatesPending + signaturesPending
      : null;

  const [messagesPage, setMessagesPage] = useState(1);
  const [messagesPageSize, setMessagesPageSize] = useState(20);
  const [messagesStatus, setMessagesStatus] = useState<MessageStatusFilter>("all");
  const [messagesQueryText, setMessagesQueryText] = useState("");
  const debouncedMessagesQuery = useDebouncedValue(messagesQueryText.trim().toLowerCase(), 300);
  const messagesQuery = useSmsMessages(
    {
      groupId: groupId ?? undefined,
      status: messagesStatus === "all" ? undefined : messagesStatus,
      page: messagesPage,
      pageSize: messagesPageSize,
    },
    Boolean(groupId),
  );
  // 统计窗口与图表窗口必须同一边界（UTC 日）：同一个挂载时刻 now 同时派生
  // KPI 的 7 日窗口（from/end）与用量 tab 的 366 日窗口（from/to），避免跨 UTC
  // 午夜后 refetch 时请求窗口与图表窗口脱节导致汇总合计 ≠ 柱子合计。
  const usageWindows = useMemo(() => {
    const now = new Date();
    return {
      kpiFrom: new Date(
        utcDayStartMs(now) - (KPI_WINDOW_DAYS - 1) * KPI_DAY_MS,
      ).toISOString(),
      kpiEnd: now,
      usageFrom: new Date(
        utcDayStartMs(now) - (USAGE_WINDOW_DAYS - 1) * KPI_DAY_MS,
      ).toISOString(),
      usageTo: now,
    };
  }, []);
  const kpiWindow = { from: usageWindows.kpiFrom, end: usageWindows.kpiEnd };
  const usageQuery = useSmsUsage(
    {
      groupId: groupId ?? undefined,
      from: usageWindows.usageFrom,
      to: usageWindows.usageTo.toISOString(),
      bucket: "day",
    },
    Boolean(groupId),
  );
  // to = 挂载时刻（不含边界）：后端 summary/series 同受此上界约束，跨 UTC 午夜后
  // refetch 也不会把次日事件算进 summary 却落出 7 日窗口之外。
  const kpiUsageQuery = useSmsUsage(
    {
      groupId: groupId ?? undefined,
      from: kpiWindow.from,
      to: kpiWindow.end.toISOString(),
      bucket: "day",
    },
    Boolean(groupId),
  );
  const kpiSeries = useMemo(
    () => buildUsageSeriesWindow(kpiUsageQuery.data?.series, KPI_WINDOW_DAYS, kpiWindow.end),
    [kpiUsageQuery.data?.series, kpiWindow.end],
  );
  const send = useSmsSend();
  const syncMessage = useSyncSmsMessage();

  useEffect(() => {
    setMessagesPage(1);
  }, [groupId, messagesStatus, messagesPageSize]);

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

  const groupsForbidden = isForbidden(groupsQuery.error);
  const headerMeta = capabilitiesLoading || groupsQuery.isPending
    ? "加载中…"
    : groupsQuery.isError
      ? groupsForbidden
        ? "无权限"
        : "加载失败"
      : selectedGroup
        ? `${groups.length} 个频道 · ${selectedGroup.slug} · 我的角色 ${roleLabel(selectedGroup.myRole, roleCtx)}`
        : `${groups.length} 个频道`;

  if (capabilitiesLoading) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={PAGE_TITLE} description={headerMeta} />
        <div role="status" aria-label="加载中">
          <div className="flex flex-col gap-4">
            <StatCardSkeleton />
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
        </div>
      </div>
    );
  }

  if (!canRead) {
    return (
      <div className="flex flex-col gap-4">
        <PageHeader title={PAGE_TITLE} />
        <CapabilityDenied
          need="sms:read"
          title="无法查看短信服务"
          description="查看短信服务需要「查看短信」能力，或被加入某个短信分组；请联系管理员授权。"
          action={<RamGuideLink />}
        />
      </div>
    );
  }

  const forbidden = isForbidden(groupsQuery.error);
  const showHeaderActions =
    groups.length > 0 && (canAdminGroups || Boolean(selectedGroup?.canSend));

  return (
    <div className="flex flex-col gap-4" data-app="sms">
      <PageHeader
        title={PAGE_TITLE}
        description={headerMeta}
        actions={
          showHeaderActions ? (
            <>
              {canAdminGroups ? (
                <Button variant="outline" onClick={() => setCreateGroupOpen(true)}>
                  <PlusIcon data-icon="inline-start" />
                  新建分组
                </Button>
              ) : null}
              {selectedGroup?.canSend ? (
                <Button
                  onClick={() => {
                    setSendError(null);
                    setSendOpen(true);
                  }}
                >
                  <SendIcon data-icon="inline-start" />
                  发送短信
                </Button>
              ) : null}
            </>
          ) : undefined
        }
      />

      {groupsQuery.isPending ? (
        <div role="status" aria-label="加载中" className="flex flex-col gap-4">
          <StatCardSkeleton />
          {isMobile ? (
            <MobileCardSkeleton rows={3} />
          ) : (
            <Table>
              <TableBody>
                <TableSkeletonRows rows={3} columns={5} />
              </TableBody>
            </Table>
          )}
        </div>
      ) : forbidden ? (
        <EmptyState
          icon={<MessageSquareIcon />}
          title="无法查看短信服务"
          description="短信分组按成员角色与 sms:* 能力授权；请联系管理员把你加入相应分组。"
          action={<RamGuideLink />}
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
          title="还没有短信分组"
          description="分组拥有独立的通道、签名与模板，是发送与授权的边界。"
          action={
            canAdminGroups ? (
              <Button onClick={() => setCreateGroupOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                新建分组
              </Button>
            ) : undefined
          }
        />
      ) : (
        <Tabs
          className="gap-4"
          value={groupId ?? undefined}
          onValueChange={(value) => {
            if (typeof value === "string") setSelectedGroupId(value);
          }}
        >
          <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
            <div className="flex flex-wrap items-center gap-3">
              <span className="text-xs text-muted-foreground">频道</span>
              <TabsList
                aria-label="短信频道"
                className="h-auto max-w-full flex-wrap justify-start gap-1 data-[variant=default]:h-auto"
              >
                {groups.map((group) => {
                  const meta = GROUP_STATUS_LABEL[group.status] ?? {
                    tone: "neutral" as const,
                    label: group.status,
                  };
                  return (
                    <TabsTrigger key={group.id} value={group.id}>
                      {group.name}
                      <span className="text-xs font-normal text-muted-foreground">
                        · {roleLabel(group.myRole, roleCtx)}
                      </span>
                      {group.status === "disabled" ? (
                        <StatusBadge tone={meta.tone} label={meta.label} />
                      ) : null}
                    </TabsTrigger>
                  );
                })}
              </TabsList>
            </div>
            {selectedGroup ? (
              <ChannelFacts
                activeChannels={
                  channelsQuery.isSuccess
                    ? channels.filter((channel) => channel.status === "active").length
                    : null
                }
                channelCount={channels.length}
                channelsState={
                  channelsQuery.isPending
                    ? "pending"
                    : channelsQuery.isError
                      ? "error"
                      : "ready"
                }
                pending={pendingKpi}
                pendingState={
                  templatesQuery.isPending || signaturesQuery.isPending
                    ? "pending"
                    : templatesQuery.isError || signaturesQuery.isError
                      ? "error"
                      : "ready"
                }
                templatesPending={templatesPending}
                signaturesPending={signaturesPending}
              />
            ) : null}
          </div>

          {selectedGroup ? (
            <>
              <div className="grid grid-cols-1 gap-3 sm:grid-cols-[minmax(0,22rem)_minmax(0,1fr)]">
                {kpiUsageQuery.isPending ? (
                  <StatCardSkeleton />
                ) : kpiUsageQuery.isError ? (
                  <div role="status" className="text-xs text-muted-foreground">
                    近 7 天发送暂时无法加载
                  </div>
                ) : (
                  <ChartStatCard
                    label="近 7 天发送"
                    value={kpiUsageQuery.data.summary.total}
                    sub={
                      <span className="flex flex-wrap items-center gap-x-2 gap-y-1">
                        <span className="flex items-center gap-1">
                          已送达率
                          <span className="font-medium text-foreground tabular-nums">
                            {deliveryRateText(kpiUsageQuery.data.summary)}
                          </span>
                        </span>
                        <span>已送达 {kpiUsageQuery.data.summary.delivered}</span>
                        <span>
                          失败{" "}
                          {kpiUsageQuery.data.summary.failed +
                            kpiUsageQuery.data.summary.deliveryFailed}
                        </span>
                        <span>分段 {kpiUsageQuery.data.summary.segments}</span>
                      </span>
                    }
                    points={kpiSeries}
                    detailSummary={
                      <span>
                        共 {kpiUsageQuery.data.summary.total} 条 · 已送达{" "}
                        {kpiUsageQuery.data.summary.delivered} · 失败{" "}
                        {kpiUsageQuery.data.summary.failed +
                          kpiUsageQuery.data.summary.deliveryFailed}{" "}
                        · 分段 {kpiUsageQuery.data.summary.segments}
                      </span>
                    }
                  />
                )}
              </div>

              <Tabs defaultValue="templates">
                <TabsList className="h-auto max-w-full flex-wrap justify-start gap-1 data-[variant=default]:h-auto">
                  <TabsTrigger value="templates">
                    <FileTextIcon data-icon="inline-start" />
                    模板
                    {templatesQuery.isSuccess ? (
                      <span aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
                        {templates.length}
                      </span>
                    ) : null}
                  </TabsTrigger>
                  <TabsTrigger value="channels">
                    <ServerIcon data-icon="inline-start" />
                    通道
                    <span aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
                      {selectedGroup.channelCount}
                    </span>
                  </TabsTrigger>
                  <TabsTrigger value="signatures">
                    <ShieldIcon data-icon="inline-start" />
                    签名
                    <span aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
                      {selectedGroup.signatureCount}
                    </span>
                  </TabsTrigger>
                  <TabsTrigger value="members">
                    <UsersIcon data-icon="inline-start" />
                    成员
                    <span aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
                      {selectedGroup.memberCount}
                    </span>
                  </TabsTrigger>
                  <TabsTrigger value="messages">
                    <ActivityIcon data-icon="inline-start" />
                    记录
                    {messagesQuery.isSuccess ? (
                      <span aria-hidden="true" className="text-xs text-muted-foreground tabular-nums">
                        {messagesQuery.data.total}
                      </span>
                    ) : null}
                  </TabsTrigger>
                  <TabsTrigger value="usage">
                    <RadioTowerIcon data-icon="inline-start" />
                    用量
                  </TabsTrigger>
                </TabsList>

                <TabsContent value="templates" className="pt-3" key={`templates-${selectedGroup.id}`}>
                  <TemplatePanel
                    group={selectedGroup}
                    templates={templates}
                    loading={templatesQuery.isPending}
                    loadError={templatesQuery.error}
                    onRetry={() => void templatesQuery.refetch()}
                  />
                </TabsContent>

                <TabsContent value="channels" className="pt-3" key={`channels-${selectedGroup.id}`}>
                  <ChannelPanel group={selectedGroup} isAdmin={isAdmin} />
                </TabsContent>

                <TabsContent value="signatures" className="pt-3" key={`signatures-${selectedGroup.id}`}>
                  <SignaturePanel group={selectedGroup} />
                </TabsContent>

                <TabsContent value="members" className="pt-3" key={`members-${selectedGroup.id}`}>
                  <MemberPanel group={selectedGroup} />
                </TabsContent>

                <TabsContent value="messages" className="pt-3">
                  <div className="flex flex-col gap-3">
                    <div className="flex flex-wrap items-center gap-2">
                      <div className="w-full sm:max-w-xs">
                        <InputGroup>
                          <InputGroupAddon>
                            <SearchIcon />
                          </InputGroupAddon>
                          <InputGroupInput
                            aria-label="搜索发送记录"
                            placeholder="搜索接收号码"
                            value={messagesQueryText}
                            onChange={(event) => setMessagesQueryText(event.target.value)}
                          />
                        </InputGroup>
                      </div>
                      <div className="flex flex-wrap items-center gap-1">
                        {MESSAGE_STATUS_FILTERS.map((filter) => (
                          <Button
                            key={filter.value}
                            size="sm"
                            variant={messagesStatus === filter.value ? "secondary" : "outline"}
                            aria-pressed={messagesStatus === filter.value}
                            onClick={() => setMessagesStatus(filter.value)}
                          >
                            {filter.label}
                          </Button>
                        ))}
                      </div>
                      <span className="grow" />
                      <Button
                        size="sm"
                        variant="outline"
                        onClick={() => void messagesQuery.refetch()}
                      >
                        <RefreshCcwIcon data-icon="inline-start" />
                        刷新
                      </Button>
                    </div>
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
                        title={
                          messagesStatus === "all" ? "还没有发送记录" : "没有符合条件的发送记录"
                        }
                        description={
                          messagesStatus === "all"
                            ? "该频道还没有通过已审核模板发送过短信。"
                            : "换一个状态筛选试试。"
                        }
                        action={
                          messagesStatus === "all" ? undefined : (
                            <Button
                              size="sm"
                              variant="outline"
                              onClick={() => setMessagesStatus("all")}
                            >
                              清除筛选
                            </Button>
                          )
                        }
                      />
                    ) : (
                      <>
                        {visibleMessages(
                          messagesQuery.data?.items ?? [],
                          debouncedMessagesQuery,
                        ).length === 0 ? (
                          <EmptyState
                            icon={<ActivityIcon />}
                            title="没有匹配的发送记录"
                            action={
                              <Button
                                size="sm"
                                variant="outline"
                                onClick={() => setMessagesQueryText("")}
                              >
                                清除搜索
                              </Button>
                            }
                          />
                        ) : isMobile ? (
                          <MobileCardList>
                            {visibleMessages(
                              messagesQuery.data?.items ?? [],
                              debouncedMessagesQuery,
                            ).map((message) => {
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
                                    <p className="font-mono text-xs break-words text-muted-foreground">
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
                                        aria-label={`详情 ${message.toMasked}`}
                                        onClick={() => setSelectedMessageId(message.id)}
                                      >
                                        详情
                                      </Button>
                                      {selectedGroup?.canSend ? (
                                        <Button
                                          size="sm"
                                          variant="outline"
                                          aria-label={`同步状态 ${message.toMasked}`}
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
                              {visibleMessages(
                                messagesQuery.data?.items ?? [],
                                debouncedMessagesQuery,
                              ).map((message) => (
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
                        <DataPagination
                          page={messagesPage}
                          pageSize={messagesPageSize}
                          total={messagesQuery.data?.total ?? 0}
                          hrefFor={(page, pageSize) =>
                            `/sms?page=${page}&pageSize=${pageSize}`
                          }
                          onPageChange={setMessagesPage}
                          onPageSizeChange={setMessagesPageSize}
                        />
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
                        <div className="flex flex-wrap items-center gap-x-4 gap-y-1 text-xs text-muted-foreground">
                          <span>
                            发送条数{" "}
                            <span className="font-medium text-foreground tabular-nums">
                              {usageQuery.data.summary.total}
                            </span>
                          </span>
                          <span>
                            已送达{" "}
                            <span className="font-medium text-success tabular-nums">
                              {usageQuery.data.summary.delivered}
                            </span>
                          </span>
                          <span>
                            失败{" "}
                            <span className="font-medium text-danger tabular-nums">
                              {usageQuery.data.summary.failed + usageQuery.data.summary.deliveryFailed}
                            </span>
                          </span>
                          <span>
                            分段{" "}
                            <span className="font-medium text-foreground tabular-nums">
                              {usageQuery.data.summary.segments}
                            </span>
                          </span>
                        </div>
                        {usageQuery.data.series !== undefined ? (
                          <Card size="sm">
                            <CardHeader>
                              <CardTitle>按天用量</CardTitle>
                            </CardHeader>
                            <CardContent className="flex flex-col gap-3">
                              <UsageSeriesChart
                                points={usageSeriesWindowFromEndpoints(usageQuery.data.series)}
                                ariaLabel="按天用量图表"
                              />
                              <UsageSeriesTable
                                points={usageSeriesWindowFromEndpoints(usageQuery.data.series)}
                              />
                            </CardContent>
                          </Card>
                        ) : null}
                        <DeliveryMeter summary={usageQuery.data?.summary} />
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
            </>
          ) : null}
        </Tabs>
      )}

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

      <GroupCreateDialog
        open={createGroupOpen}
        onOpenChange={setCreateGroupOpen}
        pending={createGroup.isPending}
        error={createGroup.isError ? errorMessage(createGroup.error) : null}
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

      <MessageDetailSheet
        messageId={selectedMessageId}
        message={selectedMessage}
        canSync={selectedGroup?.canSend ?? false}
        syncing={syncMessage.isPending}
        onOpenChange={(open) => {
          if (!open) setSelectedMessageId(null);
        }}
        onSync={() => {
          if (!selectedMessage) return;
          syncMessage.mutate(selectedMessage.id, {
            onSuccess: (result) =>
              toast.success(
                result.changed ? `状态已同步：${result.message.status}` : "状态无变化",
              ),
            onError: (err) => toast.error(errorMessage(err)),
          });
        }}
      />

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
          <Button
            size="sm"
            variant="outline"
            aria-label={`详情 ${message.toMasked}`}
            onClick={onSelect}
          >
            详情
          </Button>
          {canSync ? (
            <Button
              size="sm"
              variant="outline"
              aria-label={`同步状态 ${message.toMasked}`}
              disabled={syncing}
              onClick={onSync}
            >
              同步状态
            </Button>
          ) : null}
        </div>
      </TableCell>
    </TableRow>
  );
}

function DeliveryMeter({
  summary,
}: {
  summary: SmsUsageSummary | undefined;
}) {
  if (!summary) return null;
  const ok = summary.delivered;
  const bad = summary.failed + summary.deliveryFailed;
  const base = ok + bad;
  const okPct = base > 0 ? (ok / base) * 100 : 0;
  const badPct = base > 0 ? (bad / base) * 100 : 0;
  return (
    <div className="flex flex-col gap-2 rounded-lg border bg-muted/30 p-3">
      <span className="text-sm font-medium">送达构成</span>
      <div className="flex h-2 overflow-hidden rounded-full bg-muted" aria-hidden="true">
        <span className="bg-success" style={{ width: `${okPct}%` }} />
        <span className="bg-danger" style={{ width: `${badPct}%` }} />
      </div>
      <div className="flex flex-wrap items-center gap-4 text-xs text-muted-foreground">
        <span>已送达 {ok}</span>
        <span>失败 {bad}</span>
        <span className="grow" />
        <span>分段 {summary.segments}</span>
      </div>
    </div>
  );
}
