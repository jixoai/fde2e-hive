// FDE2E Hive web —— Hive Magpie 服务管理 /apps/magpie（管理员）
//
// 四个分区：Magpie 实例（baseUrl + Web Key）、用户分组（默认额度与并发批量下发）、
// 用户专属 Key 绑定（分组/余额调整）、批量分发余额（充值＝修改 cost 上限）。
// Web Key 只写不读：始终只展示掩码；审计由服务端记录。
import { useMemo, useState } from "react";
import {
  CoinsIcon,
  KeyRoundIcon,
  PlusIcon,
  RefreshCwIcon,
  ServerIcon,
  UsersIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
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
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import { Switch } from "@/components/ui/switch";
import {
  Table,
  TableBody,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Tabs, TabsContent, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { MagpieBinding, MagpieGroup, MagpieService } from "@/lib/api";
import { errorInfo, errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  useCreateMagpieService,
  useDeleteMagpieService,
  useGrantMagpieBalances,
  useMagpieAccounts,
  useMagpieBindings,
  useMagpieGroups,
  useMagpieServices,
  useTestMagpieService,
  useUpdateMagpieBinding,
  useUpdateMagpieGroup,
  useUpdateMagpieService,
} from "@/routes/apps/magpie/magpie-hooks";

const PAGE_TITLE = "Hive Magpie";
const PAGE_DESC =
  "管理 Magpie 实例与 Magpie Web Key、用户分组（并发与默认余额额度）、用户专属 gateway key 绑定与余额分发（充值即改 total cost 上限）。";

function centsToDollars(cents: number): string {
  return (cents / 100).toFixed(2);
}

function parseDollarInput(raw: string): number | null {
  const trimmed = raw.trim();
  if (!/^\d+(\.\d{1,2})?$/.test(trimmed)) return null;
  return Math.round(Number(trimmed) * 100);
}

function isLoopbackHttp(baseUrl: string): boolean {
  try {
    const url = new URL(baseUrl);
    if (url.protocol !== "http:") return false;
    return url.hostname === "localhost" || url.hostname === "127.0.0.1";
  } catch {
    return false;
  }
}

function validateBaseUrl(raw: string): string | null {
  const value = raw.trim();
  if (!value) return "服务地址不能为空";
  if (value.length > 512) return "服务地址过长";
  let url: URL;
  try {
    url = new URL(value);
  } catch {
    return "服务地址必须是合法的 URL";
  }
  if (url.protocol === "https:") return null;
  if (isLoopbackHttp(value)) return null;
  return "服务地址必须使用 https（仅本机回环允许 http）";
}

// ---------------------------------------------------------------------------
// Services panel
// ---------------------------------------------------------------------------

type ServiceForm = {
  slug: string;
  name: string;
  baseUrl: string;
  webKey: string;
  enabled: boolean;
  isDefault: boolean;
};

const EMPTY_SERVICE_FORM: ServiceForm = {
  slug: "",
  name: "",
  baseUrl: "https://fde2e.aiweb.xin",
  webKey: "",
  enabled: true,
  isDefault: false,
};

function ServiceDialog({
  open,
  service,
  firstService,
  onOpenChange,
}: {
  open: boolean;
  service: MagpieService | null;
  firstService: boolean;
  onOpenChange: (open: boolean) => void;
}) {
  const editing = service !== null;
  const create = useCreateMagpieService();
  const update = useUpdateMagpieService();
  const [form, setForm] = useState<ServiceForm>(EMPTY_SERVICE_FORM);
  const [formError, setFormError] = useState<string | null>(null);

  // Re-seed the form when the dialog opens or the target changes.
  const [seedKey, setSeedKey] = useState("");
  const nextSeed = `${open ? "open" : "closed"}:${service?.id ?? "new"}`;
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    setForm(
      service
        ? {
            slug: service.slug,
            name: service.name,
            baseUrl: service.baseUrl,
            webKey: "",
            enabled: service.enabled,
            isDefault: service.isDefault,
          }
        : { ...EMPTY_SERVICE_FORM, isDefault: firstService },
    );
    setFormError(null);
  }

  const baseUrlError = form.baseUrl.trim() ? validateBaseUrl(form.baseUrl) : "服务地址不能为空";
  const slugError =
    !editing && !/^[a-z0-9][a-z0-9_-]{1,31}$/.test(form.slug.trim())
      ? "服务标识只能使用小写字母、数字、_ 与 -（2–32 位）"
      : null;
  const nameError = form.name.trim() ? null : "服务名称不能为空";
  const keyError = !editing && !form.webKey.trim() ? "新服务需要填写 Magpie Web Key" : null;
  const invalid = Boolean(baseUrlError || slugError || nameError || keyError);
  const pending = create.isPending || update.isPending;

  const submit = () => {
    if (invalid || pending) return;
    setFormError(null);
    if (editing && service) {
      const patch: Record<string, unknown> = { name: form.name.trim() };
      if (form.baseUrl.trim() !== service.baseUrl) patch.baseUrl = form.baseUrl.trim();
      if (form.webKey.trim()) patch.webKey = form.webKey.trim();
      if (form.enabled !== service.enabled) patch.enabled = form.enabled;
      if (form.isDefault !== service.isDefault) patch.isDefault = form.isDefault;
      update.mutate(
        { id: service.id, patch },
        {
          onSuccess: () => {
            toast.success(`已更新 ${form.name.trim()}`);
            onOpenChange(false);
          },
          onError: (error) => setFormError(errorMessage(error)),
        },
      );
    } else {
      create.mutate(
        {
          slug: form.slug.trim(),
          name: form.name.trim(),
          baseUrl: form.baseUrl.trim(),
          webKey: form.webKey.trim(),
          enabled: form.enabled,
          isDefault: form.isDefault,
        },
        {
          onSuccess: () => {
            toast.success(`已新增 ${form.name.trim()}`);
            onOpenChange(false);
          },
          onError: (error) => setFormError(errorMessage(error)),
        },
      );
    }
  };

  return (
    <Dialog open={open} onOpenChange={onOpenChange}>
      <DialogContent className="grid-cols-1 w-[calc(100vw-2rem)] sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>{editing ? "编辑 Magpie 实例" : "新增 Magpie 实例"}</DialogTitle>
          <DialogDescription>
            Web Key 只写入不回显；服务端加密保存并只返回掩码。修改已绑定用户 Key 的实例地址会被拒绝。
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
            <Field data-invalid={slugError ? true : undefined}>
              <FieldLabel htmlFor="magpie-service-slug">服务标识</FieldLabel>
              <Input
                id="magpie-service-slug"
                value={form.slug}
                disabled={editing}
                placeholder="fde2e"
                autoComplete="off"
                aria-invalid={slugError ? true : undefined}
                onChange={(event) => setForm((f) => ({ ...f, slug: event.target.value }))}
              />
              {slugError ? (
                <FieldError>{slugError}</FieldError>
              ) : (
                <FieldDescription>小写字母/数字/_/-，2–32 位；创建后不可修改。</FieldDescription>
              )}
            </Field>
            <Field data-invalid={nameError ? true : undefined}>
              <FieldLabel htmlFor="magpie-service-name">名称</FieldLabel>
              <Input
                id="magpie-service-name"
                value={form.name}
                placeholder="FDE2E 默认"
                aria-invalid={nameError ? true : undefined}
                onChange={(event) => setForm((f) => ({ ...f, name: event.target.value }))}
              />
              <FieldError>{nameError}</FieldError>
            </Field>
          </div>
          <Field data-invalid={baseUrlError ? true : undefined}>
            <FieldLabel htmlFor="magpie-service-base-url">服务地址（baseUrl）</FieldLabel>
            <Input
              id="magpie-service-base-url"
              value={form.baseUrl}
              placeholder="https://fde2e.aiweb.xin"
              autoComplete="off"
              aria-invalid={baseUrlError ? true : undefined}
              onChange={(event) => setForm((f) => ({ ...f, baseUrl: event.target.value }))}
            />
            {baseUrlError ? (
              <FieldError>{baseUrlError}</FieldError>
            ) : (
              <FieldDescription>Magpie Web / 网关同源地址；https（仅 localhost / 127.0.0.1 允许 http）。</FieldDescription>
            )}
          </Field>
          <Field data-invalid={keyError ? true : undefined}>
            <FieldLabel htmlFor="magpie-service-web-key">Magpie Web Key</FieldLabel>
            <Input
              id="magpie-service-web-key"
              type="password"
              value={form.webKey}
              autoComplete="new-password"
              placeholder={
                editing
                  ? service?.webKeyConfigured
                    ? `已配置 ${service.webKeyMask}（留空保持不变）`
                    : "填写 Magpie Web Key"
                  : "填写 Magpie Web Key"
              }
              aria-invalid={keyError ? true : undefined}
              onChange={(event) => setForm((f) => ({ ...f, webKey: event.target.value }))}
            />
            {keyError ? (
              <FieldError>{keyError}</FieldError>
            ) : (
              <FieldDescription>服务端加密保存，接口只回显掩码，页面与审计不含明文。</FieldDescription>
            )}
          </Field>
          <div className="flex flex-wrap items-center gap-4">
            <Field orientation="horizontal">
              <Switch
                id="magpie-service-enabled"
                checked={form.enabled}
                onCheckedChange={(checked) => setForm((f) => ({ ...f, enabled: checked }))}
                aria-label="启用服务"
              />
              <FieldLabel htmlFor="magpie-service-enabled">启用</FieldLabel>
            </Field>
            <Field orientation="horizontal">
              <Switch
                id="magpie-service-default"
                checked={form.isDefault}
                onCheckedChange={(checked) => setForm((f) => ({ ...f, isDefault: checked }))}
                aria-label="设为默认服务"
              />
              <FieldLabel htmlFor="magpie-service-default">设为默认服务（chat 首次绑定使用）</FieldLabel>
            </Field>
          </div>
          <DialogFooter>
            <Button type="button" variant="outline" onClick={() => onOpenChange(false)}>
              取消
            </Button>
            <Button type="submit" disabled={invalid || pending}>
              {pending && <Spinner data-icon="inline-start" />}
              {editing ? "保存修改" : "创建服务"}
            </Button>
          </DialogFooter>
        </form>
      </DialogContent>
    </Dialog>
  );
}

function ServicesPanel() {
  const services = useMagpieServices();
  const test = useTestMagpieService();
  const [dialogOpen, setDialogOpen] = useState(false);
  const [editing, setEditing] = useState<MagpieService | null>(null);
  const [deleteTarget, setDeleteTarget] = useState<MagpieService | null>(null);
  const remove = useDeleteMagpieService();
  const [testingId, setTestingId] = useState<string | null>(null);
  const [testResult, setTestResult] = useState<{ name: string; keyCount: number; latencyMs: number } | null>(null);

  const items = services.data?.items ?? [];
  const openCreate = () => {
    setEditing(null);
    setDialogOpen(true);
  };

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-sm text-muted-foreground">
          Magpie 实例决定其他 AI 服务的基础网关；chat 首次使用时绑定到默认实例并创建用户专属 key。
        </p>
        <Button onClick={openCreate}>
          <PlusIcon data-icon="inline-start" />
          新增实例
        </Button>
      </div>

      {testResult ? (
        <Alert>
          <AlertTitle>
            连接成功：{testResult.name} 有 {testResult.keyCount} 个网关 Key（{testResult.latencyMs} ms）
          </AlertTitle>
          <AlertDescription>已通过保存的 Web Key 登录 Magpie Web API 并列出网关 Key。</AlertDescription>
        </Alert>
      ) : null}

      {services.isError ? (
        <ErrorState
          title="Magpie 服务列表暂时无法加载"
          message={errorInfo(services.error).message}
          hint={errorInfo(services.error).hint}
          code={errorInfo(services.error).code}
          onRetry={() => void services.refetch()}
        />
      ) : (
        <Card>
          <CardHeader>
            <CardTitle>Magpie 实例</CardTitle>
            <CardDescription>baseUrl + 加密存储的 Magpie Web Key；只显示掩码。</CardDescription>
          </CardHeader>
          <CardContent>
            <Table>
              <TableHeader>
                <TableRow>
                  <TableHead>实例</TableHead>
                  <TableHead>地址</TableHead>
                  <TableHead>Web Key</TableHead>
                  <TableHead>状态</TableHead>
                  <TableHead className="w-20 text-right">用户 Key</TableHead>
                  <TableHead className="w-72 text-right">操作</TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {services.isPending ? (
                  <TableSkeletonRows rows={2} columns={6} />
                ) : items.length === 0 ? (
                  <TableStateRow columns={6}>
                    <EmptyState
                      icon={<ServerIcon />}
                      title="还没有 Magpie 实例"
                      description="新增 fde2e.aiweb.xin（默认）实例后，用户首次使用 chat 即可自动获得专属 key。"
                      action={<Button onClick={openCreate}>新增实例</Button>}
                    />
                  </TableStateRow>
                ) : (
                  items.map((item) => (
                    <TableRow key={item.id}>
                      <TableCell>
                        <div className="flex flex-col gap-0.5">
                          <span className="font-medium">{item.name}</span>
                          <span className="font-mono text-xs text-muted-foreground">{item.slug}</span>
                        </div>
                      </TableCell>
                      <TableCell className="break-all font-mono text-xs">{item.baseUrl}</TableCell>
                      <TableCell>
                        {item.webKeyConfigured ? (
                          <span className="font-mono text-xs">{item.webKeyMask}</span>
                        ) : (
                          <Badge variant="secondary">未配置</Badge>
                        )}
                      </TableCell>
                      <TableCell>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <StatusBadge
                            tone={item.enabled ? "success" : "neutral"}
                            label={item.enabled ? "已启用" : "已停用"}
                          />
                          {item.isDefault ? <Badge variant="outline">默认</Badge> : null}
                        </div>
                      </TableCell>
                      <TableCell className="text-right tabular-nums">{item.userKeyCount}</TableCell>
                      <TableCell>
                        <div className="flex flex-wrap items-center justify-end gap-1.5">
                          <Button
                            variant="outline"
                            size="sm"
                            disabled={test.isPending || testingId === item.id}
                            onClick={() => {
                              setTestingId(item.id);
                              test.mutate(item.id, {
                                onSuccess: (result) => {
                                  setTestResult({
                                    name: item.name,
                                    keyCount: result.keyCount,
                                    latencyMs: result.latencyMs,
                                  });
                                  toast.success(
                                    `连接成功：${result.keyCount} 个网关 Key（${result.latencyMs} ms）`,
                                  );
                                },
                                onError: (error) => toast.error(errorMessage(error)),
                                onSettled: () => setTestingId(null),
                              });
                            }}
                          >
                            {testingId === item.id ? (
                              <Spinner data-icon="inline-start" />
                            ) : (
                              <RefreshCwIcon data-icon="inline-start" />
                            )}
                            测试连接
                          </Button>
                          <Button
                            variant="outline"
                            size="sm"
                            onClick={() => {
                              setEditing(item);
                              setDialogOpen(true);
                            }}
                          >
                            编辑
                          </Button>
                          <Button
                            variant="destructive"
                            size="sm"
                            onClick={() => setDeleteTarget(item)}
                          >
                            删除
                          </Button>
                        </div>
                      </TableCell>
                    </TableRow>
                  ))
                )}
              </TableBody>
            </Table>
          </CardContent>
        </Card>
      )}

      <ServiceDialog
        open={dialogOpen}
        service={editing}
        firstService={items.length === 0}
        onOpenChange={setDialogOpen}
      />
      <ConfirmDestructive
        open={deleteTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDeleteTarget(null);
        }}
        title="删除 Magpie 实例？"
        description={
          deleteTarget
            ? `将删除 ${deleteTarget.name}（${deleteTarget.baseUrl}）。已有用户 Key 绑定时服务端会拒绝删除。`
            : ""
        }
        confirmLabel="删除实例"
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

// ---------------------------------------------------------------------------
// Groups panel
// ---------------------------------------------------------------------------

function GroupsPanel() {
  const groups = useMagpieGroups();
  const update = useUpdateMagpieGroup();
  const items = groups.data?.items ?? [];
  const [editing, setEditing] = useState<MagpieGroup | null>(null);
  const [name, setName] = useState("");
  const [balance, setBalance] = useState("");
  const [concurrency, setConcurrency] = useState("");
  const [dialogOpen, setDialogOpen] = useState(false);
  const [applyResult, setApplyResult] = useState<{
    key: string;
    total: number;
    succeeded: number;
    failed: Array<{ username: string; error: string }>;
  } | null>(null);

  const openEdit = (group: MagpieGroup) => {
    setEditing(group);
    setName(group.name);
    setBalance(centsToDollars(group.defaultBalanceCents));
    setConcurrency(String(group.concurrency));
    setDialogOpen(true);
  };

  const balanceCents = parseDollarInput(balance);
  const concurrencyValue = Number.parseInt(concurrency, 10);
  const balanceError = balanceCents === null ? "请输入合法金额（最多两位小数）" : null;
  const concurrencyError =
    !Number.isFinite(concurrencyValue) || concurrencyValue < 1 || concurrencyValue > 1000
      ? "并发必须在 1 到 1000 之间"
      : null;
  const nameError = name.trim() ? null : "分组名称不能为空";
  const invalid = Boolean(balanceError || concurrencyError || nameError);

  const submit = () => {
    if (!editing || invalid || update.isPending) return;
    update.mutate(
      {
        key: editing.key,
        patch: {
          name: name.trim(),
          defaultBalanceCents: balanceCents ?? undefined,
          concurrency: concurrencyValue,
        },
      },
      {
        onSuccess: (result) => {
          if (result.apply) {
            const apply = result.apply;
            setApplyResult({
              key: editing.key,
              total: apply.total,
              succeeded: apply.succeeded,
              failed: apply.failed.map((item) => ({ username: item.username, error: item.error })),
            });
            if (apply.failed.length === 0) {
              toast.success(`并发 ${concurrencyValue} 已下发到 ${apply.succeeded} 个用户 Key`);
            } else {
              toast.warning(
                `并发已批量下发：成功 ${apply.succeeded}/${apply.total}，失败 ${apply.failed.length} 个`,
              );
            }
          } else {
            toast.success(`已保存分组 ${name.trim()}`);
          }
          setDialogOpen(false);
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  if (groups.isError) {
    return (
      <ErrorState
        title="Magpie 分组暂时无法加载"
        message={errorInfo(groups.error).message}
        hint={errorInfo(groups.error).hint}
        code={errorInfo(groups.error).code}
        onRetry={() => void groups.refetch()}
      />
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>用户分组</CardTitle>
        <CardDescription>
          默认余额额度（USD）是新绑定用户的初始 cost 上限；修改并发会经 Magpie API 批量更新该分组所有用户 key 的 maxConcurrency。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {applyResult ? (
          <Alert>
            <AlertTitle>
              并发批量下发（{applyResult.key}）：成功 {applyResult.succeeded}/{applyResult.total}
            </AlertTitle>
            <AlertDescription>
              {applyResult.failed.length > 0 ? (
                <ul className="flex flex-col gap-1 text-xs">
                  {applyResult.failed.map((item) => (
                    <li key={item.username}>{item.username}：{item.error}</li>
                  ))}
                </ul>
              ) : (
                <span className="text-xs">组内所有用户 Key 的 maxConcurrency 已更新。</span>
              )}
            </AlertDescription>
          </Alert>
        ) : null}
        <Table>
          <TableHeader>
            <TableRow>
              <TableHead>分组</TableHead>
              <TableHead className="text-right">默认余额额度（USD）</TableHead>
              <TableHead className="text-right">并发</TableHead>
              <TableHead className="text-right">成员</TableHead>
              <TableHead className="w-28 text-right">操作</TableHead>
            </TableRow>
          </TableHeader>
          <TableBody>
            {groups.isPending ? (
              <TableSkeletonRows rows={3} columns={5} />
            ) : items.length === 0 ? (
              <TableStateRow columns={5}>
                <EmptyState icon={<UsersIcon />} title="还没有分组" description="分组默认由数据库迁移内置（普通组 / VIP 组 / SVIP 组）。" />
              </TableStateRow>
            ) : (
              items.map((group) => (
                <TableRow key={group.key}>
                  <TableCell>
                    <div className="flex flex-col gap-0.5">
                      <span className="font-medium">{group.name}</span>
                      <span className="font-mono text-xs text-muted-foreground">{group.key}</span>
                    </div>
                  </TableCell>
                  <TableCell className="text-right tabular-nums">
                    ${centsToDollars(group.defaultBalanceCents)}
                  </TableCell>
                  <TableCell className="text-right tabular-nums">{group.concurrency}</TableCell>
                  <TableCell className="text-right tabular-nums">{group.memberCount}</TableCell>
                  <TableCell className="text-right">
                    <Button variant="outline" size="sm" onClick={() => openEdit(group)}>
                      编辑
                    </Button>
                  </TableCell>
                </TableRow>
              ))
            )}
          </TableBody>
        </Table>
      </CardContent>
      <Dialog open={dialogOpen} onOpenChange={setDialogOpen}>
        <DialogContent className="grid-cols-1 w-[calc(100vw-2rem)] sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>编辑分组 {editing?.name}</DialogTitle>
            <DialogDescription>
              修改并发会对该分组内所有用户 key 逐个调用 Magpie concurrency-key；部分失败会逐条列出。
            </DialogDescription>
          </DialogHeader>
          <div className="flex flex-col gap-3">
            <Field data-invalid={nameError ? true : undefined}>
              <FieldLabel htmlFor="magpie-group-name">分组名称</FieldLabel>
              <Input
                id="magpie-group-name"
                value={name}
                onChange={(event) => setName(event.target.value)}
                aria-invalid={nameError ? true : undefined}
              />
              <FieldError>{nameError}</FieldError>
            </Field>
            <Field data-invalid={balanceError ? true : undefined}>
              <FieldLabel htmlFor="magpie-group-balance">默认余额额度（USD）</FieldLabel>
              <Input
                id="magpie-group-balance"
                value={balance}
                inputMode="decimal"
                onChange={(event) => setBalance(event.target.value)}
                aria-invalid={balanceError ? true : undefined}
              />
              {balanceError ? (
                <FieldError>{balanceError}</FieldError>
              ) : (
                <FieldDescription>
                  新绑定用户的初始 cost 上限；$0 映射为最小正数上限（0.0001），保持禁用消费。
                </FieldDescription>
              )}
            </Field>
            <Field data-invalid={concurrencyError ? true : undefined}>
              <FieldLabel htmlFor="magpie-group-concurrency">并发上限</FieldLabel>
              <Input
                id="magpie-group-concurrency"
                value={concurrency}
                inputMode="numeric"
                aria-invalid={concurrencyError ? true : undefined}
                onChange={(event) => setConcurrency(event.target.value)}
              />
              {concurrencyError ? (
                <FieldError>{concurrencyError}</FieldError>
              ) : (
                <FieldDescription>保存后立即批量下发到组内所有用户 Key（1–1000）。</FieldDescription>
              )}
            </Field>
          </div>
          <DialogFooter>
            <Button variant="outline" onClick={() => setDialogOpen(false)}>
              取消
            </Button>
            <Button disabled={invalid || update.isPending} onClick={submit}>
              {update.isPending && <Spinner data-icon="inline-start" />}
              保存并下发
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>
    </Card>
  );
}

// ---------------------------------------------------------------------------
// Bindings panel
// ---------------------------------------------------------------------------

function BindingEditDialog({
  binding,
  groups,
  onClose,
}: {
  binding: MagpieBinding | null;
  groups: MagpieGroup[];
  onClose: () => void;
}) {
  const update = useUpdateMagpieBinding();
  const [groupKey, setGroupKey] = useState(binding?.groupKey ?? "normal");
  const [balance, setBalance] = useState(
    binding ? centsToDollars(binding.balanceCents) : "0.00",
  );
  const [seedKey, setSeedKey] = useState("");
  const nextSeed = binding?.accountId ?? "";
  if (seedKey !== nextSeed) {
    setSeedKey(nextSeed);
    if (binding) {
      setGroupKey(binding.groupKey);
      setBalance(centsToDollars(binding.balanceCents));
    }
  }
  const balanceCents = parseDollarInput(balance);
  const balanceError = balanceCents === null ? "请输入合法金额（最多两位小数）" : null;

  const submit = () => {
    if (!binding || balanceCents === null || update.isPending) return;
    update.mutate(
      { accountId: binding.accountId, patch: { groupKey, balanceCents } },
      {
        onSuccess: () => {
          toast.success(`已更新 ${binding.username} 的 Magpie Key`);
          onClose();
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <Dialog open={binding !== null} onOpenChange={(open) => (!open ? onClose() : undefined)}>
      <DialogContent className="grid-cols-1 w-[calc(100vw - 2rem)] sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>调整 {binding?.username} 的 Magpie Key</DialogTitle>
          <DialogDescription>
            修改分组会同步下发并发；余额修改调用 Magpie limit-key 更新该 key 的 total cost 上限。
          </DialogDescription>
        </DialogHeader>
        <div className="flex flex-col gap-3">
          <Field>
            <FieldLabel htmlFor="magpie-binding-group">分组</FieldLabel>
            <Select
              value={groupKey}
              onValueChange={(value) => setGroupKey(value ?? groupKey)}
              items={groups.map((group) => ({ label: group.name, value: group.key }))}
            >
              <SelectTrigger id="magpie-binding-group" className="w-full">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {groups.map((group) => (
                    <SelectItem key={group.key} value={group.key}>
                      {group.name}（并发 {group.concurrency}）
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
          <Field data-invalid={balanceError ? true : undefined}>
            <FieldLabel htmlFor="magpie-binding-balance">余额上限（USD）</FieldLabel>
            <Input
              id="magpie-binding-balance"
              value={balance}
              inputMode="decimal"
              aria-invalid={balanceError ? true : undefined}
              onChange={(event) => setBalance(event.target.value)}
            />
            {balanceError ? (
              <FieldError>{balanceError}</FieldError>
            ) : (
              <FieldDescription>即 Magpie total cost 上限（上限≠当前余额）；充值就是修改这个上限。</FieldDescription>
            )}
          </Field>
        </div>
        <DialogFooter>
          <Button variant="outline" onClick={onClose}>
            取消
          </Button>
          <Button disabled={Boolean(balanceError) || update.isPending} onClick={submit}>
            {update.isPending && <Spinner data-icon="inline-start" />}
            保存并下发
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

function BindingsPanel() {
  const groups = useMagpieGroups();
  const [query, setQuery] = useState("");
  const [groupFilter, setGroupFilter] = useState("all");
  const bindings = useMagpieBindings({
    q: query.trim() || undefined,
    groupKey: groupFilter === "all" ? undefined : groupFilter,
  });
  const [editing, setEditing] = useState<MagpieBinding | null>(null);
  const groupItems = groups.data?.items ?? [];
  const items = bindings.data?.items ?? [];

  if (bindings.isError) {
    return (
      <ErrorState
        title="用户 Key 绑定暂时无法加载"
        message={errorInfo(bindings.error).message}
        hint={errorInfo(bindings.error).hint}
        code={errorInfo(bindings.error).code}
        onRetry={() => void bindings.refetch()}
      />
    );
  }

  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
        <Input
          value={query}
          placeholder="搜索用户名、展示名或 Key 名称"
          aria-label="搜索绑定"
          className="sm:max-w-sm"
          onChange={(event) => setQuery(event.target.value)}
        />
        <Select
          value={groupFilter}
          onValueChange={(value) => setGroupFilter(value ?? "all")}
          items={[
            { label: "全部分组", value: "all" },
            ...groupItems.map((group) => ({ label: group.name, value: group.key })),
          ]}
        >
          <SelectTrigger aria-label="按分组过滤" className="sm:w-44">
            <SelectValue />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="all">全部分组</SelectItem>
              {groupItems.map((group) => (
                <SelectItem key={group.key} value={group.key}>
                  {group.name}
                </SelectItem>
              ))}
            </SelectGroup>
          </SelectContent>
        </Select>
      </div>

      <Card>
        <CardHeader>
          <CardTitle>用户专属 Key 绑定</CardTitle>
          <CardDescription>
            每个用户仅在自己的登录会话中拿到本人专属 key；此列表只展示掩码与状态。「余额上限」是下发的 total cost 上限，「已用」「余额」来自 Magpie 用量缓存（定时同步，未同步显示 —）。
          </CardDescription>
        </CardHeader>
        <CardContent>
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>用户</TableHead>
                <TableHead>分组</TableHead>
                <TableHead>Key 掩码</TableHead>
                <TableHead className="text-right">余额上限</TableHead>
                <TableHead className="text-right">已用</TableHead>
                <TableHead className="text-right">余额</TableHead>
                <TableHead>并发</TableHead>
                <TableHead>配额可见</TableHead>
                <TableHead>更新时间</TableHead>
                <TableHead className="w-24 text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {bindings.isPending ? (
                <TableSkeletonRows rows={4} columns={10} />
              ) : items.length === 0 ? (
                <TableStateRow columns={10}>
                  <EmptyState
                    icon={<KeyRoundIcon />}
                    title="还没有用户绑定 Magpie Key"
                    description="用户登录 chat.fde2e.com 并首次使用 AI 时，系统会自动为其创建专属 key 并绑定到默认实例。"
                  />
                </TableStateRow>
              ) : (
                items.map((item) => (
                  <TableRow key={item.accountId}>
                    <TableCell>
                      <div className="flex flex-col gap-0.5">
                        <span className="font-medium">{item.username}</span>
                        <span className="text-xs text-muted-foreground">{item.displayName}</span>
                      </div>
                    </TableCell>
                    <TableCell>
                      <Badge variant="outline">{item.groupName}</Badge>
                    </TableCell>
                    <TableCell className="font-mono text-xs">{item.magpieKeyMasked}</TableCell>
                    <TableCell className="text-right tabular-nums">
                      ${centsToDollars(item.balanceCents)}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {item.usageSyncedAt && typeof item.usedCents === "number"
                        ? `$${centsToDollars(item.usedCents)}`
                        : "—"}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">
                      {item.usageSyncedAt && typeof item.remainingCents === "number"
                        ? `$${centsToDollars(item.remainingCents)}`
                        : "—"}
                    </TableCell>
                    <TableCell className="text-right tabular-nums">{item.concurrency}</TableCell>
                    <TableCell>
                      {item.quotasEnabled === true ? (
                        <StatusBadge tone="success" label="可看额度" />
                      ) : item.quotasEnabled === false ? (
                        <StatusBadge tone="neutral" label="不可看额度" />
                      ) : (
                        <span className="text-xs text-muted-foreground">—</span>
                      )}
                    </TableCell>
                    <TableCell className="text-xs text-muted-foreground">
                      <div className="flex flex-col gap-0.5">
                        <span>{formatDateTime(item.updatedAt)}</span>
                        {item.usageSyncedAt ? (
                          <span className="text-[11px]">同步于 {formatDateTime(item.usageSyncedAt)}</span>
                        ) : null}
                      </div>
                    </TableCell>
                    <TableCell className="text-right">
                      <Button variant="outline" size="sm" onClick={() => setEditing(item)}>
                        调整
                      </Button>
                    </TableCell>
                  </TableRow>
                ))
              )}
            </TableBody>
          </Table>
        </CardContent>
      </Card>
      <BindingEditDialog
        binding={editing}
        groups={groupItems}
        onClose={() => setEditing(null)}
      />
    </div>
  );
}

// ---------------------------------------------------------------------------
// Grant panel
// ---------------------------------------------------------------------------

function GrantPanel() {
  const groups = useMagpieGroups();
  const accounts = useMagpieAccounts();
  const grant = useGrantMagpieBalances();
  const [targetMode, setTargetMode] = useState<"group" | "accounts">("group");
  const [groupKey, setGroupKey] = useState("normal");
  const [selectedAccounts, setSelectedAccounts] = useState<Set<string>>(new Set());
  const [amount, setAmount] = useState("");
  const [mode, setMode] = useState<"add" | "set">("add");
  const [search, setSearch] = useState("");
  const [confirmOpen, setConfirmOpen] = useState(false);
  const [result, setResult] = useState<{
    succeeded: number;
    total: number;
    failed: Array<{ username: string; accountId: string; error: string }>;
  } | null>(null);

  const groupItems = groups.data?.items ?? [];
  const accountItems = accounts.data?.items ?? [];
  const filteredAccounts = useMemo(() => {
    const needle = search.trim().toLowerCase();
    if (!needle) return accountItems;
    return accountItems.filter((item) =>
      `${item.username} ${item.displayName}`.toLowerCase().includes(needle),
    );
  }, [accountItems, search]);

  const amountCents = parseDollarInput(amount);
  const amountError =
    amountCents === null
      ? "请输入合法金额（最多两位小数）"
      : mode === "add" && amountCents === 0
        ? "累加模式下金额必须大于 0"
        : null;
  const targetsSelected = targetMode === "group" ? groupKey !== "" : selectedAccounts.size > 0;
  const canSubmit = Boolean(!amountError && targetsSelected);
  const targetLabel =
    targetMode === "group"
      ? `分组 ${groupItems.find((item) => item.key === groupKey)?.name ?? groupKey}`
      : `${selectedAccounts.size} 个账号`;

  const submit = () => {
    if (!canSubmit || amountCents === null) return;
    grant.mutate(
      {
        ...(targetMode === "group"
          ? { groupKey }
          : { accountIds: Array.from(selectedAccounts) }),
        amountCents,
        mode,
      },
      {
        onSuccess: (data) => {
          setConfirmOpen(false);
          setResult({ succeeded: data.succeeded, total: data.total, failed: data.failed });
          if (data.failed.length === 0) {
            toast.success(`余额已分发：${data.succeeded}/${data.total}`);
          } else {
            toast.warning(`部分分发失败：成功 ${data.succeeded}/${data.total}`);
          }
        },
        onError: (error) => {
          setConfirmOpen(false);
          toast.error(errorMessage(error));
        },
      },
    );
  };

  if (groups.isError) {
    return (
      <ErrorState
        title="分发面板暂时无法加载"
        message={errorInfo(groups.error).message}
        hint={errorInfo(groups.error).hint}
        code={errorInfo(groups.error).code}
        onRetry={() => void groups.refetch()}
      />
    );
  }

  return (
    <Card>
      <CardHeader>
        <CardTitle>批量分发余额</CardTitle>
        <CardDescription>
          选择分组或一批账号后为每个用户调整 Magpie total cost 上限（充值＝改 cost 上限）；逐用户成功/失败明确回报。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-4">
        <div className="flex flex-wrap items-center gap-2">
          <Select
            value={targetMode}
            onValueChange={(value) => setTargetMode(value === "accounts" ? "accounts" : "group")}
            items={[
              { label: "按分组分发", value: "group" },
              { label: "按账号分发", value: "accounts" },
            ]}
          >
            <SelectTrigger aria-label="分发目标类型" className="w-40">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="group">按分组分发</SelectItem>
                <SelectItem value="accounts">按账号分发</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
          <Select
            value={mode}
            onValueChange={(value) => setMode(value === "set" ? "set" : "add")}
            items={[
              { label: "累加余额上限（add）", value: "add" },
              { label: "设为指定额度（set）", value: "set" },
            ]}
          >
            <SelectTrigger aria-label="分发模式" className="w-52">
              <SelectValue />
            </SelectTrigger>
            <SelectContent>
              <SelectGroup>
                <SelectItem value="add">累加余额上限（add）</SelectItem>
                <SelectItem value="set">设为指定额度（set）</SelectItem>
              </SelectGroup>
            </SelectContent>
          </Select>
        </div>

        {targetMode === "group" ? (
          <Field>
            <FieldLabel htmlFor="magpie-grant-group">目标分组</FieldLabel>
            <Select
              value={groupKey}
              onValueChange={(value) => setGroupKey(value ?? groupKey)}
              items={groupItems.map((group) => ({
                label: `${group.name}（${group.memberCount} 人，并发 ${group.concurrency}）`,
                value: group.key,
              }))}
            >
              <SelectTrigger id="magpie-grant-group" className="w-full sm:w-80">
                <SelectValue />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {groupItems.map((group) => (
                    <SelectItem key={group.key} value={group.key}>
                      {group.name}（{group.memberCount} 人，并发 {group.concurrency}）
                    </SelectItem>
                  ))}
                </SelectGroup>
              </SelectContent>
            </Select>
          </Field>
        ) : (
          <div className="flex flex-col gap-2">
            <Input
              value={search}
              placeholder="搜索用户名或展示名"
              aria-label="搜索账号"
              className="sm:max-w-sm"
              onChange={(event) => setSearch(event.target.value)}
            />
            <div className="max-h-72 overflow-auto rounded-lg border">
              <Table>
                <TableHeader>
                  <TableRow>
                    <TableHead className="w-10" />
                    <TableHead>账号</TableHead>
                    <TableHead>状态</TableHead>
                    <TableHead className="text-right">当前余额上限</TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {accounts.isPending ? (
                    <TableSkeletonRows rows={4} columns={4} />
                  ) : filteredAccounts.length === 0 ? (
                    <TableStateRow columns={4}>
                      <span className="text-sm text-muted-foreground">没有匹配的账号</span>
                    </TableStateRow>
                  ) : (
                    filteredAccounts.map((account) => {
                      const checked = selectedAccounts.has(account.id);
                      return (
                        <TableRow key={account.id}>
                          <TableCell>
                            <Checkbox
                              aria-label={`选择 ${account.username}`}
                              checked={checked}
                              onCheckedChange={(value) => {
                                setSelectedAccounts((prev) => {
                                  const next = new Set(prev);
                                  if (value === true) next.add(account.id);
                                  else next.delete(account.id);
                                  return next;
                                });
                              }}
                            />
                          </TableCell>
                          <TableCell>
                            <div className="flex flex-col gap-0.5">
                              <span className="font-medium">{account.username}</span>
                              <span className="text-xs text-muted-foreground">
                                {account.displayName}
                              </span>
                            </div>
                          </TableCell>
                          <TableCell>
                            {account.bound ? (
                              <div className="flex flex-wrap items-center gap-1.5">
                                <StatusBadge tone="success" label="已绑定" />
                                {account.groupKey ? (
                                  <Badge variant="outline">{account.groupKey}</Badge>
                                ) : null}
                              </div>
                            ) : (
                              <StatusBadge tone="neutral" label="未绑定" />
                            )}
                          </TableCell>
                          <TableCell className="text-right tabular-nums">
                            {account.bound
                              ? `$${centsToDollars(account.balanceCents ?? 0)}`
                              : "—"}
                          </TableCell>
                        </TableRow>
                      );
                    })
                  )}
                </TableBody>
              </Table>
            </div>
          </div>
        )}

        <Field data-invalid={amountError ? true : undefined}>
          <FieldLabel htmlFor="magpie-grant-amount">
            {mode === "add" ? "累加余额（USD）" : "目标余额（USD）"}
          </FieldLabel>
          <Input
            id="magpie-grant-amount"
            value={amount}
            placeholder="例如 10.00"
            inputMode="decimal"
            aria-invalid={amountError ? true : undefined}
            className="sm:max-w-xs"
            onChange={(event) => setAmount(event.target.value)}
          />
          {amountError ? (
            <FieldError>{amountError}</FieldError>
          ) : (
            <FieldDescription>
              {mode === "add"
                ? "在现有余额上限基础上累加；每位用户逐条调用 Magpie limit-key。"
                : "把余额上限设为该额度；$0 会映射为最小正数上限保持禁用消费。"}
            </FieldDescription>
          )}
        </Field>

        <div className="flex flex-wrap items-center gap-2">
          <Button disabled={!canSubmit || grant.isPending} onClick={() => setConfirmOpen(true)}>
            {grant.isPending && <Spinner data-icon="inline-start" />}
            <CoinsIcon data-icon="inline-start" />
            分发余额到{targetLabel}
          </Button>
        </div>

        {result ? (
          <Alert>
            <AlertTitle>
              分发完成：成功 {result.succeeded}/{result.total}
            </AlertTitle>
            <AlertDescription>
              {result.failed.length > 0 ? (
                <ul className="flex flex-col gap-1 text-xs">
                  {result.failed.map((item) => (
                    <li key={item.accountId}>
                      {item.username || item.accountId}：{item.error}
                    </li>
                  ))}
                </ul>
              ) : (
                <span className="text-xs">所有目标均已更新成功。</span>
              )}
            </AlertDescription>
          </Alert>
        ) : null}

        <ConfirmDestructive
          open={confirmOpen}
          onOpenChange={setConfirmOpen}
          title="确认批量分发余额？"
          description={
            amountCents === null
              ? ""
              : `将向${targetLabel}${mode === "add" ? "累加" : "设置"} $${centsToDollars(amountCents)} 的余额上限（Magpie total cost）。`
          }
          confirmLabel="确认分发"
          pending={grant.isPending}
          onConfirm={submit}
        />
      </CardContent>
    </Card>
  );
}

export function MagpieManagePage() {
  const [tab, setTab] = useState<"services" | "groups" | "bindings" | "grant">("services");
  const services = useMagpieServices();
  const servicesError = services.isError ? errorInfo(services.error) : null;

  return (
    <div className="flex flex-col gap-4" data-app="magpie">
      <PageHeader
        title={PAGE_TITLE}
        description={PAGE_DESC}
        actions={<Badge variant="outline">仅管理员可见</Badge>}
      />
      {servicesError ? (
        <Alert variant="destructive">
          <AlertTitle>Magpie 管理接口不可用</AlertTitle>
          <AlertDescription>{servicesError.message}</AlertDescription>
        </Alert>
      ) : null}
      <Tabs
        value={tab}
        onValueChange={(value) =>
          setTab(
            value === "groups" || value === "bindings" || value === "grant"
              ? value
              : "services",
          )
        }
      >
        <TabsList variant="line" aria-label="Magpie 管理视图" className="max-w-full">
          <TabsTrigger value="services">实例与 Web Key</TabsTrigger>
          <TabsTrigger value="groups">分组与并发</TabsTrigger>
          <TabsTrigger value="bindings">用户 Key</TabsTrigger>
          <TabsTrigger value="grant">分发余额</TabsTrigger>
        </TabsList>
        <TabsContent value="services" className="mt-1">
          <ServicesPanel />
        </TabsContent>
        <TabsContent value="groups" className="mt-1">
          <GroupsPanel />
        </TabsContent>
        <TabsContent value="bindings" className="mt-1">
          <BindingsPanel />
        </TabsContent>
        <TabsContent value="grant" className="mt-1">
          <GrantPanel />
        </TabsContent>
      </Tabs>
    </div>
  );
}
