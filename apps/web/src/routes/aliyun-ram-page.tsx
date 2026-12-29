// FDE2E Hive web —— 阿里云 RAM 账户管理 /aliyun-ram（仅管理员，由路由 AdminOnly 兜底）
//
// 集中保存阿里云 RAM 凭据（AccessKeyId/AccessKeySecret 服务端 AES-256-GCM 密文落库），
// 供短信通道绑定。密钥只写不读：列表只显示掩码，编辑时留空即保持不变。
// 五态：加载骨架 / 引导式空态 / 错误重试 / 成功 / 无权限（AdminOnly 兜底）。
import { useState } from "react";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  KeyRoundIcon,
  PencilIcon,
  PlusIcon,
  RefreshCwIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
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

const PAGE_TITLE = "阿里云 RAM 管理";
const PAGE_DESC =
  "集中登记阿里云 RAM 账户凭据，供短信通道绑定；AccessKey 加密保存且只回掩码，编辑时留空即保持不变。";

const RAM_STATUS: Record<string, { tone: "success" | "warning" | "danger" | "neutral" | "info"; label: string }> = {
  active: { tone: "success", label: "启用" },
  disabled: { tone: "neutral", label: "已停用" },
};

function statusMeta(status: string) {
  return RAM_STATUS[status] ?? { tone: "neutral" as const, label: status };
}

function checkSummary(item: AliyunRamAccount): string {
  if (!item.lastCheckedAt) return "未检测";
  const result = item.lastCheckOk === true ? "成功" : item.lastCheckOk === false ? "失败" : "结果未知";
  return `${formatDateTime(item.lastCheckedAt)} · ${result}`;
}

function CheckResult({ item }: { item: AliyunRamAccount }) {
  if (!item.lastCheckedAt) {
    return <span className="text-xs text-muted-foreground">未检测</span>;
  }
  return (
    <div className="flex flex-wrap items-center gap-1.5">
      <span className="text-xs text-muted-foreground">{formatDateTime(item.lastCheckedAt)}</span>
      {item.lastCheckOk === true ? (
        <StatusBadge tone="success" label="成功" />
      ) : item.lastCheckOk === false ? (
        <StatusBadge tone="danger" label="失败" />
      ) : (
        <StatusBadge tone="neutral" label="结果未知" />
      )}
    </div>
  );
}

// ---------------------------------------------------------------------------
// create / edit dialog
// ---------------------------------------------------------------------------

type RamForm = {
  name: string;
  description: string;
  accessKeyId: string;
  accessKeySecret: string;
  region: string;
  endpoint: string;
  status: "active" | "disabled";
};

const EMPTY_RAM_FORM: RamForm = {
  name: "",
  description: "",
  accessKeyId: "",
  accessKeySecret: "",
  region: "cn-hangzhou",
  endpoint: "",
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

  // Re-seed the form when the dialog opens or the target changes.
  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${open ? "open" : "closed"}:${account?.id ?? "new"}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    setForm(
      account
        ? {
            name: account.name,
            description: account.description,
            accessKeyId: "",
            accessKeySecret: "",
            region: account.region,
            endpoint: account.endpoint,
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
  const regionError = form.region.trim() ? null : "区域不能为空";
  const keyError = editing
    ? pairMismatch
      ? "AccessKeyId 与 AccessKeySecret 必须同时提供"
      : null
    : !hasAccessKeyId || !hasAccessKeySecret
      ? "新账户需要填写 AccessKeyId 与 AccessKeySecret"
      : null;
  const invalid = Boolean(nameError || regionError || keyError);
  const pending = create.isPending || update.isPending;

  const submit = () => {
    if (invalid || pending) return;
    setFormError(null);
    const name = form.name.trim();
    const description = form.description.trim();
    const region = form.region.trim();
    const endpoint = form.endpoint.trim();
    if (editing && account) {
      const patch: AliyunRamAccountUpdateInput = {
        name,
        description,
        region,
        status: form.status,
      };
      if (endpoint) patch.endpoint = endpoint;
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
      region,
      status: form.status,
    };
    if (endpoint) input.endpoint = endpoint;
    create.mutate(input, {
      onSuccess: () => {
        toast.success(`已新增 ${name}`);
        onOpenChange(false);
      },
      onError: (error) => setFormError(errorMessage(error)),
    });
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 w-[calc(100vw-2rem)] sm:max-w-xl overflow-y-auto">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑 RAM 账户" : "新增 RAM 账户"}</DialogTitle>
          <DialogDescription>
            AccessKeyId 与 AccessKeySecret 只写入不回显；服务端加密保存并只返回掩码。短信通道按账户绑定后，区域与 Endpoint 随账户走。
          </DialogDescription>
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
          <div className="grid gap-3 sm:grid-cols-2">
            <Field data-invalid={keyError ? true : undefined}>
              <FieldLabel htmlFor="aliyun-ram-access-key-id">AccessKeyId</FieldLabel>
              <Input
                id="aliyun-ram-access-key-id"
                value={form.accessKeyId}
                autoComplete="off"
                placeholder={editing ? "留空保持不变（替换须成对填写）" : "LTAI…"}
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
              {keyError ? (
                <FieldError>{keyError}</FieldError>
              ) : (
                <FieldDescription>服务端加密保存，接口只回掩码，页面与审计不含明文。</FieldDescription>
              )}
            </Field>
          </div>
          <div className="grid gap-3 sm:grid-cols-2">
            <Field data-invalid={regionError ? true : undefined}>
              <FieldLabel htmlFor="aliyun-ram-region">区域</FieldLabel>
              <Input
                id="aliyun-ram-region"
                value={form.region}
                placeholder="cn-hangzhou"
                autoComplete="off"
                aria-invalid={regionError ? true : undefined}
                onChange={(event) => setForm((f) => ({ ...f, region: event.target.value }))}
              />
              {regionError ? <FieldError>{regionError}</FieldError> : null}
            </Field>
            <Field>
              <FieldLabel htmlFor="aliyun-ram-endpoint">Endpoint（可选）</FieldLabel>
              <Input
                id="aliyun-ram-endpoint"
                value={form.endpoint}
                placeholder="缺省 https://dysmsapi.aliyuncs.com/（仅回环允许 http）"
                autoComplete="off"
                onChange={(event) => setForm((f) => ({ ...f, endpoint: event.target.value }))}
              />
              {editing ? (
                <FieldDescription>留空保持原有 Endpoint 不变。</FieldDescription>
              ) : (
                <FieldDescription>短信上游地址；留空使用阿里云默认地址。</FieldDescription>
              )}
            </Field>
          </div>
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
// page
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
      <Button variant="outline" size="sm" onClick={() => onEdit(item)}>
        <PencilIcon data-icon="inline-start" />
        编辑
      </Button>
      <Button variant="destructive" size="sm" onClick={() => onDelete(item)}>
        <Trash2Icon data-icon="inline-start" />
        删除
      </Button>
    </div>
  );
}

export function AliyunRamPage() {
  const isMobile = useIsMobile(1024);
  const accounts = useAliyunRamAccounts();
  const test = useTestAliyunRamAccount();
  const remove = useDeleteAliyunRamAccount();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<AliyunRamAccount | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<AliyunRamAccount | null>(null);
  const [testingId, setTestingId] = useState<string | null>(null);
  const items = accounts.data?.items ?? [];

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
        toast.success(`连接成功（${result.provider}，${result.latencyMs} ms）`);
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

  return (
    <div className="flex flex-col gap-4" data-app="aliyun-ram">
      <PageHeader
        title={PAGE_TITLE}
        description={PAGE_DESC}
        actions={<Badge variant="outline">仅管理员可见</Badge>}
      />

      {accounts.isError ? (
        <ErrorState
          title="阿里云 RAM 账户列表暂时无法加载"
          message={errorInfo(accounts.error).message}
          hint={errorInfo(accounts.error).hint}
          code={errorInfo(accounts.error).code}
          onRetry={() => void accounts.refetch()}
        />
      ) : (
        <Card>
          <CardHeader className="flex flex-row items-start justify-between gap-3">
            <div>
              <CardTitle>RAM 账户</CardTitle>
              <CardDescription>
                短信通道绑定已登记的 RAM 账户后即可发送；AccessKey 只写不读，列表只显示掩码。
              </CardDescription>
            </div>
            <Button size="sm" onClick={openCreate}>
              <PlusIcon data-icon="inline-start" />
              新增账户
            </Button>
          </CardHeader>
          <CardContent>
            {accounts.isPending ? (
              isMobile ? (
                <MobileCardSkeleton rows={3} />
              ) : (
                <Table>
                  <TableBody>
                    <TableSkeletonRows rows={3} columns={8} />
                  </TableBody>
                </Table>
              )
            ) : items.length === 0 ? (
              <EmptyState
                icon={<KeyRoundIcon />}
                title="还没有登记阿里云 RAM 账户"
                description="登记一个 RAM 账户（AccessKeyId / AccessKeySecret）后，短信通道即可绑定它发送短信。"
                action={
                  <Button onClick={openCreate}>
                    <PlusIcon data-icon="inline-start" />
                    新增账户
                  </Button>
                }
              />
            ) : isMobile ? (
              <MobileCardList>
                {items.map((item) => {
                  const meta = statusMeta(item.status);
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
                        <p className="font-mono text-xs text-muted-foreground break-all">
                          {item.region} · {item.endpoint || "默认 Endpoint"}
                        </p>
                        <p className="font-mono text-xs text-muted-foreground">
                          {item.secretsConfigured
                            ? item.accessKeyIdMask || "••••••••"
                            : "未配置 AccessKey"}
                        </p>
                        <p className="text-xs text-muted-foreground">
                          绑定通道 {item.channelCount} · 最近检测 {checkSummary(item)}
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
                    <TableHead>区域</TableHead>
                    <TableHead>Endpoint</TableHead>
                    <TableHead>AccessKeyId</TableHead>
                    <TableHead>状态</TableHead>
                    <TableHead className="text-right">绑定通道</TableHead>
                    <TableHead>最近检测</TableHead>
                    <TableHead className="text-right">操作</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {items.map((item) => {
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
                        <TableCell className="font-mono text-xs">{item.region}</TableCell>
                        <TableCell className="break-all font-mono text-xs">
                          {item.endpoint || "默认"}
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
                        <TableCell className="text-right tabular-nums">
                          {item.channelCount}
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
            ? `将删除「${deleteTarget.name}」（${deleteTarget.accessKeyIdMask || "无凭据"}）。仍有短信通道绑定时服务端会拒绝删除。`
            : ""
        }
        confirmLabel="删除账户"
        pending={remove.isPending}
        onConfirm={() => {
          if (!deleteTarget) return;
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
