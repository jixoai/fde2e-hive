// FDE2E Hive web —— 管理组 · OIDC 应用（change feat-hive-oidc-admin-ui；注册向导 Steps 化见 feat-hive-oidc-clients-steps）
//
// 列表 + 注册向导 + 详情抽屉 + 一次性 secret。数据走 admin-oauth-client-* API；
// secret 只在创建/轮换响应出现一次，关闭即清空，不写日志。
//
// 注册向导（change feat-hive-oidc-clients-steps）：复用共享 `Steps`（variant="dialog" Dialog 内嵌形态：
// 纵向紧凑步骤条 + 内容区独立滚动 + 页脚走 DialogFooter）；不再手写「注册 OIDC 应用 · {step}/2」
// 与第一步/第二步说明文案。步骤状态机仍由本页持有（step 1/2 + 既有校验/提交逻辑不变）。
import { useEffect, useMemo, useRef, useState } from "react";
import { useUrlPagination } from "@/lib/list-params";
import { formatDistanceToNow } from "date-fns";
import { zhCN } from "date-fns/locale";
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CheckIcon,
  FingerprintIcon,
  MoreHorizontalIcon,
  PlusIcon,
  SearchIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { CopyButton } from "@/components/blocks/copy-button";
import { PaginationFooter } from "@/components/blocks/data-pagination";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { StatusBadge } from "@/components/blocks/status-badge";
import { PageHeader } from "@/components/blocks/page-header";
import { Steps, type StepItem } from "@/components/blocks/steps";
import { TableSkeletonRows } from "@/components/blocks/table-states";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogBody,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuContent,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import { Field, FieldDescription, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import { Item, ItemActions, ItemContent, ItemDescription, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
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
import { Textarea } from "@/components/ui/textarea";
import {
  useAdminCreateOIDCClient,
  useAdminDisableOIDCClient,
  useAdminOIDCClients,
  useAdminRotateOIDCClientSecret,
  useAdminUpdateOIDCClient,
} from "@/lib/hooks";
import { useIsMobile } from "@/hooks/use-mobile";
import { errorMessage } from "@/lib/errors";
import type { OIDCClient, OIDCClientKind } from "@/lib/api";

const SCOPES = ["openid", "profile", "email", "offline_access"] as const;

/** 注册向导两步（Steps 组件 id 稳定；不新增手写「第 N 步 / N/2」文案）。 */
const STEP_IDENTITY = "identity";
const STEP_CALLBACK = "callback";
const CREATE_STEPS: readonly StepItem[] = [
  { id: STEP_IDENTITY, title: "填写应用标识" },
  { id: STEP_CALLBACK, title: "配置回调与权限" },
];

/** 窄屏（<md）与指针粗触控的 44px 触控目标（与 Steps/官方控件同口径）。 */
const TOUCH = "max-md:h-11 pointer-coarse:h-11";

type CreateForm = {
  clientId: string;
  name: string;
  kind: OIDCClientKind;
  redirects: string;
  postLogout: string;
  backchannel: string;
  scopes: string[];
  requirePkce: boolean;
};

const EMPTY_FORM: CreateForm = {
  clientId: "",
  name: "",
  kind: "public",
  redirects: "",
  postLogout: "",
  backchannel: "",
  scopes: ["openid", "profile", "email"],
  requirePkce: true,
};

function formatTime(value: string): string {
  const date = new Date(value);
  if (Number.isNaN(date.getTime())) return value;
  return formatDistanceToNow(date, { addSuffix: true, locale: zhCN });
}

function splitLines(value: string): string[] {
  return value
    .split(/\r?\n/)
    .map((line) => line.trim())
    .filter(Boolean);
}

export function OIDCClientsPage() {
  const isMobile = useIsMobile();
  const clients = useAdminOIDCClients();
  const create = useAdminCreateOIDCClient();
  const disable = useAdminDisableOIDCClient();
  const update = useAdminUpdateOIDCClient();
  const rotate = useAdminRotateOIDCClientSecret();

  /* 分页以 URL 为单一真相（page/pageSize；默认值不写 URL）：PaginationFooter 真实链接可分享/直开。 */
  const { page, pageSize, setPage, setPageSize, resetPage, hrefFor } = useUrlPagination({
    basePath: "/oauth-clients",
  });
  const [search, setSearch] = useState("");
  const [kindFilter, setKindFilter] = useState("all");
  const [statusFilter, setStatusFilter] = useState("all");
  const [createOpen, setCreateOpen] = useState(false);
  const [step, setStep] = useState<1 | 2>(1);
  const [form, setForm] = useState<CreateForm>(EMPTY_FORM);
  const [formError, setFormError] = useState<string | null>(null);
  const [secret, setSecret] = useState<{ client: OIDCClient; value: string } | null>(null);
  const [selected, setSelected] = useState<OIDCClient | null>(null);
  const [confirm, setConfirm] = useState<"disable" | "rotate" | null>(null);

  const items = useMemo(() => {
    const all = clients.data?.items ?? [];
    const needle = search.trim().toLowerCase();
    return all.filter((client) => {
      if (needle && !`${client.name} ${client.clientId}`.toLowerCase().includes(needle))
        return false;
      if (kindFilter !== "all" && client.kind !== kindFilter) return false;
      if (statusFilter === "active" && client.disabled) return false;
      if (statusFilter === "disabled" && !client.disabled) return false;
      return true;
    });
  }, [clients.data, search, kindFilter, statusFilter]);

  const pageCount = Math.max(1, Math.ceil(items.length / pageSize));
  const currentPage = Math.min(page, pageCount);
  const pagedItems = items.slice((currentPage - 1) * pageSize, currentPage * pageSize);
  /* 客户端筛选/搜索变化回第 1 页（清 URL page）；首次挂载不重置以保留直开 ?page=N。 */
  const initialFilters = useRef({ search, kindFilter, statusFilter });
  useEffect(() => {
    const last = initialFilters.current;
    if (last.search === search && last.kindFilter === kindFilter && last.statusFilter === statusFilter) {
      return;
    }
    initialFilters.current = { search, kindFilter, statusFilter };
    resetPage();
  }, [search, kindFilter, statusFilter, resetPage]);

  const openCreate = () => {
    setForm(EMPTY_FORM);
    setFormError(null);
    setStep(1);
    setCreateOpen(true);
  };

  const nextStep = () => {
    setFormError(null);
    if (!/^[a-z0-9][a-z0-9._-]{1,63}$/.test(form.clientId.trim())) {
      setFormError("client_id 只能使用小写字母、数字、点、下划线或短横线（2–64 位）。");
      return;
    }
    if (!form.name.trim()) {
      setFormError("请填写展示名。");
      return;
    }
    setStep(2);
  };

  const backToIdentity = () => {
    setFormError(null);
    setStep(1);
  };

  /* Steps 只对已完成步触发回跳（identity 在 step 2 时已完成）；提交在途时步骤条不可回跳
   *（onStepChange=undefined，已完成步触发器降级为标签，与 /capabilities、/tunnels 同口径）。 */
  const jumpToStep = (id: string) => {
    if (create.isPending) return;
    if (id === STEP_IDENTITY && step === 2) {
      setFormError(null);
      setStep(1);
    }
  };

  const submitCreate = async () => {
    setFormError(null);
    const redirectUris = splitLines(form.redirects);
    if (redirectUris.length === 0) {
      setFormError("至少填写一条回调地址。");
      return;
    }
    try {
      const result = await create.mutateAsync({
        clientId: form.clientId.trim(),
        name: form.name.trim(),
        kind: form.kind,
        redirectUris,
        postLogoutRedirectUris: splitLines(form.postLogout),
        backchannelLogoutUri: form.backchannel.trim() || undefined,
        scopes: form.scopes,
        requirePkce: form.kind === "public" ? true : form.requirePkce,
      });
      setCreateOpen(false);
      if (result.secret) {
        setSecret({ client: result.client, value: result.secret });
      } else {
        toast.success(`已注册 ${result.client.name}`);
      }
    } catch (error) {
      setFormError(errorMessage(error));
    }
  };

  const runConfirm = async () => {
    if (!selected || !confirm) return;
    try {
      if (confirm === "disable") {
        await disable.mutateAsync(selected.clientId);
        toast.success(`已停用 ${selected.name}`);
      } else {
        const result = await rotate.mutateAsync(selected.clientId);
        if (result.secret) setSecret({ client: result.client, value: result.secret });
        toast.success(`已轮换 ${selected.name} 的 secret`);
      }
      setConfirm(null);
    } catch (error) {
      toast.error(errorMessage(error));
    }
  };

  const enableClient = async (client: OIDCClient) => {
    try {
      const result = await update.mutateAsync({
        clientId: client.clientId,
        body: { disabled: false },
      });
      setSelected((current) =>
        current?.clientId === result.client.clientId ? result.client : current,
      );
      toast.success(`已启用 ${result.client.name}`);
    } catch (error) {
      toast.error(errorMessage(error));
    }
  };

  return (
    <>
    <ListPageLayout
      header={
        <PageHeader
          title="OIDC 应用"
          actions={
            <Button onClick={openCreate}>
              <PlusIcon data-icon="inline-start" />
              注册应用
            </Button>
          }
        />
      }
      toolbar={
        <div className="flex flex-col gap-2 sm:flex-row sm:items-center">
          <InputGroup className="sm:max-w-sm">
            <InputGroupAddon>
              <SearchIcon />
            </InputGroupAddon>
            <InputGroupInput
              aria-label="搜索应用"
              placeholder="搜索名称或 client_id"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
          </InputGroup>
          <Select
            value={kindFilter}
            items={[
              { label: "全部类型", value: "all" },
              { label: "public", value: "public" },
              { label: "confidential", value: "confidential" },
            ]}
            onValueChange={(value) => value !== null && setKindFilter(value)}
          >
            <SelectTrigger className="sm:w-36" aria-label="类型筛选">
              <SelectValue placeholder="全部类型" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部类型</SelectItem>
              <SelectItem value="public">public</SelectItem>
              <SelectItem value="confidential">confidential</SelectItem>
            </SelectContent>
          </Select>
          <Select
            value={statusFilter}
            items={[
              { label: "全部状态", value: "all" },
              { label: "启用", value: "active" },
              { label: "已停用", value: "disabled" },
            ]}
            onValueChange={(value) => value !== null && setStatusFilter(value)}
          >
            <SelectTrigger className="sm:w-36" aria-label="状态筛选">
              <SelectValue placeholder="全部状态" />
            </SelectTrigger>
            <SelectContent>
              <SelectItem value="all">全部状态</SelectItem>
              <SelectItem value="active">启用</SelectItem>
              <SelectItem value="disabled">已停用</SelectItem>
            </SelectContent>
          </Select>
        </div>
      }
      isEmpty={(clients.data?.items.length ?? 0) === 0}
    >
      <p className="text-xs text-muted-foreground">
        共 {clients.data?.total ?? 0} 个应用；secret 只在创建/轮换响应出现一次。
      </p>
      {clients.isPending ? (
        isMobile ? (
          <MobileCardSkeleton rows={4} />
        ) : (
          <div className="rounded-lg border">
            <Table>
              <TableBody>
                <TableSkeletonRows rows={4} columns={5} />
              </TableBody>
            </Table>
          </div>
        )
      ) : clients.isError ? (
        <ErrorState
          message={errorMessage(clients.error)}
          hint="检查网络或稍后重试。"
          onRetry={() => void clients.refetch()}
        />
      ) : (clients.data?.items.length ?? 0) === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyTitle>还没有 OIDC 应用</EmptyTitle>
            <EmptyDescription>注册第一个应用，让第三方用 FDE2E 账号登录。</EmptyDescription>
          </EmptyHeader>
          <EmptyContent>
            <Button variant="outline" onClick={openCreate}>
              注册应用
            </Button>
          </EmptyContent>
        </Empty>
      ) : items.length === 0 ? (
        <Empty>
          <EmptyHeader>
            <EmptyTitle>没有匹配的应用</EmptyTitle>
            <EmptyDescription>调整搜索或筛选条件。</EmptyDescription>
          </EmptyHeader>
        </Empty>
      ) : isMobile ? (
        <MobileCardList>
          {pagedItems.map((client) => (
            <Item key={client.clientId} variant="outline">
              <ItemContent className="min-w-0">
                <ItemTitle>
                  {client.name}
                  <StatusBadge
                    tone={client.disabled ? "neutral" : "success"}
                    label={client.disabled ? "已停用" : "启用"}
                  />
                </ItemTitle>
                <ItemDescription>
                  <span className="font-mono">{client.clientId}</span> · {client.kind}
                </ItemDescription>
                <ItemDescription className="break-all">
                  {client.redirectUris[0] ?? "—"}
                </ItemDescription>
              </ItemContent>
              <ItemActions>
                <Button variant="outline" size="sm" onClick={() => setSelected(client)}>
                  详情
                </Button>
              </ItemActions>
            </Item>
          ))}
        </MobileCardList>
      ) : (
        <div className="rounded-lg border">
          <Table>
            <TableHeader>
              <TableRow>
                <TableHead>应用</TableHead>
                <TableHead>类型</TableHead>
                <TableHead>回调地址</TableHead>
                <TableHead>scopes</TableHead>
                <TableHead>状态</TableHead>
                <TableHead className="text-right">操作</TableHead>
              </TableRow>
            </TableHeader>
            <TableBody>
              {pagedItems.map((client) => (
                <TableRow key={client.clientId}>
                  <TableCell>
                    <div className="flex flex-col gap-0.5">
                      <span className="font-medium">{client.name}</span>
                      <span className="font-mono text-xs text-muted-foreground">
                        {client.clientId}
                      </span>
                    </div>
                  </TableCell>
                  <TableCell>
                    <Badge variant="outline">{client.kind}</Badge>
                  </TableCell>
                  <TableCell className="max-w-64 truncate text-xs text-muted-foreground">
                    {client.redirectUris[0] ?? "—"}
                    {client.redirectUris.length > 1 ? ` +${client.redirectUris.length - 1}` : ""}
                  </TableCell>
                  <TableCell className="max-w-56 truncate text-xs">
                    {client.scopes.join(" ")}
                  </TableCell>
                  <TableCell>
                    <StatusBadge
                      tone={client.disabled ? "neutral" : "success"}
                      label={client.disabled ? "已停用" : "启用"}
                    />
                  </TableCell>
                  <TableCell className="text-right">
                    <DropdownMenu>
                      <DropdownMenuTrigger
                        render={
                          <Button
                            variant="ghost"
                            size="icon-sm"
                            aria-label={`${client.name} 的更多操作`}
                          />
                        }
                      >
                        <MoreHorizontalIcon />
                      </DropdownMenuTrigger>
                      <DropdownMenuContent align="end">
                        <DropdownMenuItem onClick={() => setSelected(client)}>
                          查看详情
                        </DropdownMenuItem>
                        {client.disabled ? (
                          <DropdownMenuItem onClick={() => void enableClient(client)}>
                            启用应用
                          </DropdownMenuItem>
                        ) : (
                          <DropdownMenuItem
                            onClick={() => {
                              setSelected(client);
                              setConfirm("disable");
                            }}
                          >
                            停用应用
                          </DropdownMenuItem>
                        )}
                        <DropdownMenuItem
                          disabled={client.kind !== "confidential"}
                          onClick={() => {
                            setSelected(client);
                            setConfirm("rotate");
                          }}
                        >
                          轮换 secret
                        </DropdownMenuItem>
                      </DropdownMenuContent>
                    </DropdownMenu>
                  </TableCell>
                </TableRow>
              ))}
            </TableBody>
          </Table>
        </div>
      )}

      {/* 注册向导（Steps Dialog 内嵌形态；三段标准布局：固定 header / 步骤区 / 固定 footer） */}
      <Dialog open={createOpen} onOpenChange={setCreateOpen}>
        <DialogContent layout="split" className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle>注册 OIDC 应用</DialogTitle>
            <DialogDescription className="sr-only">
              两步：填写应用标识、配置回调与权限。
            </DialogDescription>
          </DialogHeader>
          <DialogBody scrollable={false} padded={false} className="pt-2">
            <Steps
              steps={CREATE_STEPS}
              current={step === 1 ? STEP_IDENTITY : STEP_CALLBACK}
              /* 提交在途时步骤条不可回跳（已完成步触发器降级为非按钮标签）。 */
              onStepChange={create.isPending ? undefined : jumpToStep}
              ariaLabel="注册 OIDC 应用步骤"
              variant="dialog"
              footer={
                <DialogFooter className="flex-row items-center justify-between sm:justify-between">
                  <Button
                    variant="ghost"
                    onClick={() => {
                      if (step === 1) setCreateOpen(false);
                      else backToIdentity();
                    }}
                    disabled={create.isPending}
                    className={TOUCH}
                  >
                    {step === 1 ? (
                      "取消"
                    ) : (
                      <>
                        <ArrowLeftIcon data-icon="inline-start" />
                        上一步
                      </>
                    )}
                  </Button>
                  {step === 1 ? (
                    <Button onClick={nextStep} className={TOUCH}>
                      下一步
                      <ArrowRightIcon data-icon="inline-end" />
                    </Button>
                  ) : (
                    <Button
                      onClick={() => void submitCreate()}
                      disabled={create.isPending}
                      className={TOUCH}
                    >
                      {create.isPending ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <CheckIcon data-icon="inline-start" />
                      )}
                      注册应用
                    </Button>
                  )}
                </DialogFooter>
              }
            >
              {step === 1 ? (
                <>
                  <div className="grid gap-4 sm:grid-cols-2">
                    <Field>
                      <FieldLabel htmlFor="oidc-client-id">client_id</FieldLabel>
                      <Input
                        id="oidc-client-id"
                        value={form.clientId}
                        placeholder="echo-web"
                        onChange={(event) => setForm({ ...form, clientId: event.target.value })}
                      />
                      <FieldDescription>小写字母、数字、点、下划线或短横线。</FieldDescription>
                    </Field>
                    <Field>
                      <FieldLabel htmlFor="oidc-client-name">展示名</FieldLabel>
                      <Input
                        id="oidc-client-name"
                        value={form.name}
                        placeholder="Echo Web"
                        onChange={(event) => setForm({ ...form, name: event.target.value })}
                      />
                    </Field>
                  </div>
                  <Field>
                    <FieldLabel>类型</FieldLabel>
                    <Select
                      value={form.kind}
                      onValueChange={(value) => setForm({ ...form, kind: value as OIDCClientKind })}
                    >
                      <SelectTrigger aria-label="应用类型">
                        <SelectValue />
                      </SelectTrigger>
                      <SelectContent>
                        <SelectItem value="public">public（PKCE，无 secret）</SelectItem>
                        <SelectItem value="confidential">confidential（需要 secret）</SelectItem>
                      </SelectContent>
                    </Select>
                  </Field>
                </>
              ) : (
                <>
                  <Field>
                    <FieldLabel htmlFor="oidc-redirects">回调地址</FieldLabel>
                    <Textarea
                      id="oidc-redirects"
                      rows={3}
                      value={form.redirects}
                      placeholder="https://echo.example.com/v1/auth/oidc/hive/callback"
                      onChange={(event) => setForm({ ...form, redirects: event.target.value })}
                    />
                    <FieldDescription>每行一条，精确匹配；生产必须 HTTPS。</FieldDescription>
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="oidc-post-logout">登出回调（可选）</FieldLabel>
                    <Textarea
                      id="oidc-post-logout"
                      rows={2}
                      value={form.postLogout}
                      onChange={(event) => setForm({ ...form, postLogout: event.target.value })}
                    />
                  </Field>
                  <Field>
                    <FieldLabel htmlFor="oidc-backchannel">后台登出通知（可选）</FieldLabel>
                    <Input
                      id="oidc-backchannel"
                      value={form.backchannel}
                      placeholder="https://echo.example.com/v1/auth/oidc/hive/backchannel-logout"
                      onChange={(event) => setForm({ ...form, backchannel: event.target.value })}
                    />
                    <FieldDescription>
                      仅 HTTPS。账号登出、停用或改密时，Hive 向该地址 POST 签名 logout_token。
                    </FieldDescription>
                  </Field>
                  <Field>
                    <FieldLabel>scopes</FieldLabel>
                    <div className="flex flex-wrap gap-4">
                      {SCOPES.map((scope) => (
                        <label key={scope} className="flex items-center gap-2 text-sm">
                          <Checkbox
                            checked={form.scopes.includes(scope)}
                            disabled={scope === "openid"}
                            onCheckedChange={(checked) =>
                              setForm({
                                ...form,
                                scopes: checked
                                  ? [...form.scopes, scope]
                                  : form.scopes.filter((value) => value !== scope),
                              })
                            }
                          />
                          {scope}
                        </label>
                      ))}
                    </div>
                  </Field>
                  <label className="flex items-center justify-between gap-4 rounded-lg border p-3 text-sm">
                    <span>
                      强制 PKCE
                      <span className="block text-xs text-muted-foreground">
                        public 应用始终开启。
                      </span>
                    </span>
                    <Switch
                      checked={form.kind === "public" ? true : form.requirePkce}
                      disabled={form.kind === "public"}
                      onCheckedChange={(checked) => setForm({ ...form, requirePkce: checked })}
                    />
                  </label>
                </>
              )}
              {formError ? (
                <Alert variant="destructive">
                  <AlertTitle>无法注册</AlertTitle>
                  <AlertDescription>{formError}</AlertDescription>
                </Alert>
              ) : null}
            </Steps>
          </DialogBody>
        </DialogContent>
      </Dialog>

      {/* 详情（三段标准布局：header 固定 / 内容滚动 / 操作固定底部） */}
      <Dialog open={selected !== null} onOpenChange={(open) => !open && setSelected(null)}>
        <DialogContent layout="split" className="sm:max-w-lg">
          <DialogHeader>
            <DialogTitle className="flex items-center gap-2">
              <FingerprintIcon className="size-5" />
              {selected?.name}
            </DialogTitle>
            <DialogDescription className="font-mono">{selected?.clientId}</DialogDescription>
          </DialogHeader>
          {selected ? (
            <DialogBody className="flex flex-col gap-3 text-sm">
              <div className="grid grid-cols-[7rem_1fr] gap-2">
                <span className="text-muted-foreground">类型</span>
                <span>{selected.kind}</span>
                <span className="text-muted-foreground">状态</span>
                <span>{selected.disabled ? "已停用" : "启用"}</span>
                <span className="text-muted-foreground">回调地址</span>
                <span className="break-all font-mono text-xs">
                  {selected.redirectUris.join("\n") || "—"}
                </span>
                <span className="text-muted-foreground">后台登出</span>
                <span className="break-all font-mono text-xs">
                  {selected.backchannelLogoutUri || "—"}
                </span>
                <span className="text-muted-foreground">scopes</span>
                <span>{selected.scopes.join(" ")}</span>
                <span className="text-muted-foreground">创建者</span>
                <span>{selected.createdBy || "—"}</span>
                <span className="text-muted-foreground">创建</span>
                <span>{formatTime(selected.createdAt)}</span>
              </div>
              <div className="rounded-lg border bg-muted/30 p-3">
                <div className="flex items-center justify-between gap-2">
                  <span className="text-xs text-muted-foreground">CLI</span>
                  <CopyButton value={`hive oauth clients get ${selected.clientId}`} />
                </div>
                <code className="mt-1 block break-all font-mono text-xs">
                  hive oauth clients get {selected.clientId}
                </code>
              </div>
              <div className="flex flex-wrap gap-2">
                {selected.disabled ? (
                  <Button
                    size="sm"
                    disabled={update.isPending}
                    onClick={() => void enableClient(selected)}
                  >
                    启用应用
                  </Button>
                ) : (
                  <Button variant="destructive" size="sm" onClick={() => setConfirm("disable")}>
                    停用应用
                  </Button>
                )}
                <Button
                  variant="outline"
                  size="sm"
                  disabled={selected.kind !== "confidential"}
                  onClick={() => setConfirm("rotate")}
                >
                  轮换 secret
                </Button>
              </div>
            </DialogBody>
          ) : null}
          <DialogFooter>
            <Button variant="outline" className={TOUCH} onClick={() => setSelected(null)}>
              关闭
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDestructive
        open={confirm !== null}
        onOpenChange={(open) => !open && setConfirm(null)}
        title={confirm === "rotate" ? "轮换 client secret" : "停用应用"}
        description={
          confirm === "rotate"
            ? "旧 secret 会立即失效；新 secret 只显示一次。正在使用旧 secret 的服务会中断。"
            : "停用后新的 authorize/token 请求会被拒绝；已有令牌到期前仍有效。"
        }
        confirmLabel={confirm === "rotate" ? "轮换 secret" : "停用应用"}
        pending={disable.isPending || rotate.isPending}
        onConfirm={() => void runConfirm()}
      />

      <OneTimeSecretDialog
        open={secret !== null}
        onOpenChange={(open) => !open && setSecret(null)}
        title="应用 secret 已生成"
        description={secret ? `${secret.client.name} · ${secret.client.clientId}` : undefined}
        fields={
          secret ? [{ label: "client secret", value: secret.value, copyLabel: "复制 secret" }] : []
        }
        note="关闭后无法再次查看；只能通过轮换 secret 重新生成。请通过安全渠道交给应用。"
      />
    </ListPageLayout>
    {!clients.isError ? (
      <PaginationFooter
        page={currentPage}
        pageSize={pageSize}
        total={items.length}
        hrefFor={hrefFor}
        onPageChange={setPage}
        onPageSizeChange={setPageSize}
      />
    ) : null}
    </>
  );
}
