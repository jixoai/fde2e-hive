// FDE2E Hive web —— 管理端「应用目录」/apps（hive-account-domains app-catalog）
//
// 契约：GET /api/admin/apps、PATCH /api/admin/apps/{key}（状态切换）、
//   GET/POST/DELETE /api/admin/apps/{key}/beta-subjects、GET/POST/DELETE
//   /api/admin/apps/{key}/authorizations。发布状态枚举与分类枚举一律中文映射。
// 五态：加载骨架 / 空态 / 可重试错误 / 权限不足由路由 AdminOnly 兜底 / 成功 Toast。
import { useState } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { LayoutGridIcon, PlusIcon, PowerIcon, RefreshCcwIcon, UsersIcon } from "lucide-react";
import { toast } from "sonner";

import { AppIcon } from "@/components/blocks/app-icon";
import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardFooter, CardHeader, CardTitle } from "@/components/ui/card";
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
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import {
  ApiError,
  api,
  type AdminApp,
  type AppAuthorization,
  type AppBetaSubject,
  type AppBetaSubjectType,
  type AppCategory,
  type AppState,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import type { StatusTone } from "@/lib/status";
import {
  adminAccountOptionsKey,
  adminOrgOptionsKey,
  loadAdminAccountOptions,
  loadAdminOrgOptions,
} from "@/routes/admin/admin-subject-options";

const STATE_LABEL: Record<AppState, string> = {
  internal_only: "内部可用",
  beta: "尝鲜名单",
  public_on: "公开",
  public_off: "停止服务",
};

const STATE_TONE: Record<AppState, StatusTone> = {
  internal_only: "neutral",
  beta: "info",
  public_on: "success",
  public_off: "danger",
};

const STATE_DESCRIPTION: Record<AppState, string> = {
  internal_only: "内部员工在具备能力时可用；外部客户看不到入口。",
  beta: "内部员工可用；外部只有名单内的账号或组织可以访问。",
  public_on: "内部员工可用；外部客户按应用授权与能力使用。",
  public_off: "外部客户看不到入口且不能新开通，既有外部凭证按应用规则失效；内部仍可管理与使用。",
};

const STATE_OPTIONS: AppState[] = ["internal_only", "beta", "public_on", "public_off"];

const CATEGORY_LABEL: Record<AppCategory, string> = {
  product: "产品应用",
  integration: "集成服务",
  module: "业务模块",
  access: "接入应用",
};

const SUBJECT_TYPE_LABEL: Record<AppBetaSubjectType, string> = {
  account: "账号",
  org: "组织",
};

const REALM_LABEL: Record<string, string> = {
  internal: "内部",
  external: "外部",
};

function categoryLabel(category: string): string {
  return CATEGORY_LABEL[category as AppCategory] ?? "未分类";
}

function stateLabel(state: AppState): string {
  return STATE_LABEL[state] ?? "未知状态";
}

function realmsLabel(realms: string[] | undefined): string {
  if (!realms || realms.length === 0) return "—";
  if (realms.length >= 2) return "内部与外部";
  return REALM_LABEL[realms[0]] ?? "—";
}

/** 409（重复开通）给出可读原因；其他错误沿用统一错误分型。 */
function readableError(error: unknown): string {
  if (error instanceof ApiError && error.status === 409) {
    return error.message || "该主体已开通此应用";
  }
  return errorMessage(error);
}

function betaSubjectLabel(subject: AppBetaSubject): string {
  if (subject.subjectType === "org") return subject.orgName || subject.subjectId;
  return subject.displayName || subject.username || subject.subjectId;
}

export function AdminAppsPage() {
  const query = useQuery({
    queryKey: ["admin", "apps"],
    queryFn: () => api.adminApps(),
    retry: false,
  });
  const [manageApp, setManageApp] = useState<AdminApp | null>(null);
  const [category, setCategory] = useState<AppCategory | "all">("all");
  const allItems = query.data?.items ?? [];
  const items =
    category === "all" ? allItems : allItems.filter((app) => app.category === category);
  const categories: Array<AppCategory | "all"> = ["all", "product", "integration", "module", "access"];

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="应用目录"
        actions={
          <Button
            variant="outline"
            className="max-md:h-11 pointer-coarse:h-11"
            onClick={() => void query.refetch()}
            disabled={query.isFetching}
          >
            <RefreshCcwIcon data-icon="inline-start" />
            刷新
          </Button>
        }
      />
      {query.isPending ? (
        <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3" aria-busy="true">
          <Skeleton className="h-32 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
          <Skeleton className="h-32 w-full rounded-xl" />
        </div>
      ) : query.isError ? (
        <ErrorState
          title="应用目录暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      ) : allItems.length === 0 ? (
        <EmptyState
          icon={<LayoutGridIcon />}
          title="还没有应用"
          description="应用登记后会出现在这里。"
          action={
            <Button
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={() => void query.refetch()}
            >
              重新检查
            </Button>
          }
        />
      ) : (
        <>
          <Tabs
            value={category}
            onValueChange={(value) => setCategory(value as AppCategory | "all")}
          >
            <TabsList
              aria-label="应用分类"
              className="h-auto max-w-full flex-wrap justify-start"
            >
              {categories.map((key) => (
                <TabsTrigger
                  key={key}
                  value={key}
                  className="max-md:min-h-11 pointer-coarse:min-h-11"
                >
                  {key === "all" ? "全部" : categoryLabel(key)}
                </TabsTrigger>
              ))}
            </TabsList>
          </Tabs>
          {items.length === 0 ? (
            <EmptyState
              icon={<LayoutGridIcon />}
              title="该分类下还没有应用"
              description="可切换到其他分类查看。"
              action={
                <Button
                  variant="outline"
                  className="max-md:h-11 pointer-coarse:h-11"
                  onClick={() => setCategory("all")}
                >
                  查看全部
                </Button>
              }
            />
          ) : (
            <div className="grid gap-3 sm:grid-cols-2 xl:grid-cols-3">
              {items.map((app) => (
                <Card key={app.key} size="sm" data-glass="flat">
                  <CardHeader>
                    <div className="flex items-start gap-3">
                      <AppIcon appKey={app.key} />
                      <div className="flex min-w-0 flex-1 flex-col gap-1">
                        <div className="flex items-start justify-between gap-2">
                          <CardTitle className="min-w-0 flex-1 break-words">{app.name}</CardTitle>
                          <StatusBadge
                            tone={STATE_TONE[app.state]}
                            label={stateLabel(app.state)}
                            description={STATE_DESCRIPTION[app.state]}
                          />
                        </div>
                        <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
                          <span>{categoryLabel(app.category)}</span>
                          <span>可见范围：{realmsLabel(app.visibleRealms)}</span>
                        </div>
                      </div>
                    </div>
                  </CardHeader>
                  <CardContent className="flex flex-col gap-2">
                    {app.description ? (
                      <p className="text-sm text-muted-foreground">{app.description}</p>
                    ) : null}
                    <p className="text-sm text-muted-foreground">
                      能力 {app.allowedCapabilities?.length ?? 0} 项，名单 {app.betaSubjectCount ?? 0}，授权{" "}
                      {app.authorizationCount ?? 0}
                    </p>
                  </CardContent>
                  <CardFooter>
                    <Button
                      variant="outline"
                      className="max-md:h-11 pointer-coarse:h-11"
                      onClick={() => setManageApp(app)}
                    >
                      <PowerIcon data-icon="inline-start" />
                      管理应用
                    </Button>
                  </CardFooter>
                </Card>
              ))}
            </div>
          )}
        </>
      )}

      {manageApp ? (
        <AppManageDialog
          app={manageApp}
          onClose={() => setManageApp(null)}
          onUpdated={(next) => setManageApp(next)}
        />
      ) : null}
    </div>
  );
}

function AppManageDialog({
  app,
  onClose,
  onUpdated,
}: {
  app: AdminApp;
  onClose: () => void;
  onUpdated: (app: AdminApp) => void;
}) {
  const queryClient = useQueryClient();
  const [targetState, setTargetState] = useState<AppState>(app.state);
  const [stopConfirmed, setStopConfirmed] = useState(false);
  const [stateError, setStateError] = useState<string | null>(null);
  const [betaType, setBetaType] = useState<AppBetaSubjectType>("account");
  const [betaSubjectId, setBetaSubjectId] = useState("");
  const [betaError, setBetaError] = useState<string | null>(null);
  const [grantType, setGrantType] = useState<AppBetaSubjectType>("account");
  const [grantSubjectId, setGrantSubjectId] = useState("");
  const [grantError, setGrantError] = useState<string | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<AppAuthorization | null>(null);

  const accountsQuery = useQuery({
    queryKey: adminAccountOptionsKey,
    queryFn: loadAdminAccountOptions,
    retry: false,
  });
  const orgsQuery = useQuery({
    queryKey: adminOrgOptionsKey,
    queryFn: loadAdminOrgOptions,
    retry: false,
  });
  const accounts = accountsQuery.data ?? [];
  const orgs = orgsQuery.data ?? [];

  const betaQuery = useQuery({
    queryKey: ["admin", "apps", app.key, "beta-subjects"],
    queryFn: () => api.adminAppBetaSubjects(app.key),
    retry: false,
  });
  const authQuery = useQuery({
    queryKey: ["admin", "apps", app.key, "authorizations"],
    queryFn: () => api.adminAppAuthorizations(app.key),
    retry: false,
  });

  const refreshApp = () => {
    void queryClient.invalidateQueries({ queryKey: ["admin", "apps"] });
  };

  const setState = useMutation({
    mutationFn: (next: AppState) => api.adminSetAppState(app.key, next),
    onSuccess: (result, next) => {
      toast.success(`已将「${app.name}」切换为${stateLabel(next)}`);
      setStateError(null);
      setStopConfirmed(false);
      refreshApp();
      if (result?.app) onUpdated(result.app);
      else onUpdated({ ...app, state: next });
    },
    onError: (error) => setStateError(errorMessage(error)),
  });

  const addBeta = useMutation({
    mutationFn: (input: { subjectType: AppBetaSubjectType; subjectId: string }) =>
      api.adminAppBetaSubjectAdd(app.key, input),
    onSuccess: () => {
      toast.success("已加入尝鲜名单");
      setBetaSubjectId("");
      setBetaError(null);
      void queryClient.invalidateQueries({ queryKey: ["admin", "apps", app.key, "beta-subjects"] });
      refreshApp();
    },
    onError: (error) => setBetaError(readableError(error)),
  });

  const removeBeta = useMutation({
    mutationFn: (subject: AppBetaSubject) =>
      api.adminAppBetaSubjectRemove(app.key, subject.subjectType, subject.subjectId),
    onSuccess: () => {
      toast.success("已从尝鲜名单移除");
      setBetaError(null);
      void queryClient.invalidateQueries({ queryKey: ["admin", "apps", app.key, "beta-subjects"] });
      refreshApp();
    },
    onError: (error) => setBetaError(errorMessage(error)),
  });

  const grant = useMutation({
    mutationFn: (input: { accountId?: string; orgId?: string }) =>
      api.adminAppAuthorizationGrant(app.key, input),
    onSuccess: () => {
      toast.success("已开通应用");
      setGrantSubjectId("");
      setGrantError(null);
      void queryClient.invalidateQueries({
        queryKey: ["admin", "apps", app.key, "authorizations"],
      });
      refreshApp();
    },
    onError: (error) => setGrantError(readableError(error)),
  });

  const revoke = useMutation({
    mutationFn: (authorization: AppAuthorization) =>
      api.adminAppAuthorizationRevoke(
        app.key,
        authorization.subjectType === "org"
          ? { orgId: authorization.orgId ?? "" }
          : { accountId: authorization.accountId ?? "" },
      ),
    onSuccess: () => {
      toast.success("已回收应用授权");
      setRevokeTarget(null);
      void queryClient.invalidateQueries({
        queryKey: ["admin", "apps", app.key, "authorizations"],
      });
      refreshApp();
    },
    onError: (error) => {
      setRevokeTarget(null);
      toast.error(errorMessage(error));
    },
  });

  const subjectOptions =
    betaType === "account"
      ? accounts.map((account) => ({ value: account.id, label: account.label }))
      : orgs.map((org) => ({ value: org.id, label: org.label }));
  const grantOptions =
    grantType === "account"
      ? accounts.map((account) => ({ value: account.id, label: account.label }))
      : orgs.map((org) => ({ value: org.id, label: org.label }));

  const subjectLabelOf = (authorization: AppAuthorization): string => {
    if (authorization.subjectType === "org") {
      return orgs.find((org) => org.id === authorization.orgId)?.label ?? authorization.orgId ?? "—";
    }
    return (
      accounts.find((account) => account.id === authorization.accountId)?.label ??
      authorization.accountId ??
      "—"
    );
  };

  const stopping = targetState === "public_off";
  const stateChanged = targetState !== app.state;
  const stateSubmitDisabled =
    !stateChanged || setState.isPending || (stopping && !stopConfirmed);

  const submitState = () => {
    if (!stateChanged) return;
    if (stopping && !stopConfirmed) {
      setStateError("请先勾选确认停止服务的影响");
      return;
    }
    setStateError(null);
    setState.mutate(targetState);
  };

  const submitBeta = () => {
    if (!betaSubjectId) {
      setBetaError("请选择要加入名单的账号或组织");
      return;
    }
    setBetaError(null);
    addBeta.mutate({ subjectType: betaType, subjectId: betaSubjectId });
  };

  const submitGrant = () => {
    if (!grantSubjectId) {
      setGrantError("请选择要开通应用的账号或组织");
      return;
    }
    setGrantError(null);
    grant.mutate(grantType === "account" ? { accountId: grantSubjectId } : { orgId: grantSubjectId });
  };

  const betaItems = betaQuery.data?.items ?? [];
  const authItems = authQuery.data?.items ?? [];

  return (
    <>
      <Dialog
        open
        onOpenChange={(open) => {
          if (!open && (setState.isPending || revoke.isPending)) return;
          if (!open) onClose();
        }}
      >
        {/* oxlint-disable-next-line agent-ui/no-raw-arbitrary-value -- 保留迁移前 max-h-[90vh] 高度上限（原与 w-[calc(100vw-2rem)] 同串被 computed-arbitrary 豁免；split 已内置宽度上限，不再带该串） */}
        <DialogContent layout="split" className="sm:max-w-2xl max-h-[90vh]">
          <DialogHeader>
            <DialogTitle>管理应用「{app.name}」</DialogTitle>
            <DialogDescription>
              当前状态：{stateLabel(app.state)}。切换立即生效。
            </DialogDescription>
          </DialogHeader>

          <DialogBody className="flex flex-col gap-4">
          <FieldGroup>
            <Field>
              <FieldLabel>发布状态</FieldLabel>
              <RadioGroup
                value={targetState}
                onValueChange={(value) => {
                  setTargetState(value as AppState);
                  setStopConfirmed(false);
                  setStateError(null);
                }}
                aria-label="目标发布状态"
              >
                {STATE_OPTIONS.map((state) => (
                  <div
                    key={state}
                    className="flex items-start gap-2 rounded-lg border p-3 text-sm"
                  >
                    <RadioGroupItem id={`app-state-${app.key}-${state}`} value={state} className="mt-0.5" />
                    <FieldLabel
                      htmlFor={`app-state-${app.key}-${state}`}
                      className="flex flex-col items-start gap-1 font-normal"
                    >
                      <span className="font-medium">
                        {stateLabel(state)}
                        {state === app.state ? "（当前）" : ""}
                      </span>
                      <span className="text-sm text-muted-foreground">{STATE_DESCRIPTION[state]}</span>
                    </FieldLabel>
                  </div>
                ))}
              </RadioGroup>
            </Field>

            {stopping ? (
              <Alert variant="destructive">
                <AlertTitle>停止服务影响</AlertTitle>
                <AlertDescription>
                  <ul className="list-disc pl-4">
                    <li>外部客户立即看不到入口，且不能新开通。</li>
                    <li>既有外部会话与设备凭据按应用规则失效。</li>
                    <li>内部员工仍可管理与使用，数据与状态保留。</li>
                  </ul>
                  <div className="mt-2 flex items-start gap-2">
                    <Checkbox
                      id={`app-stop-confirm-${app.key}`}
                      checked={stopConfirmed}
                      onCheckedChange={(checked) => setStopConfirmed(checked === true)}
                    />
                    <Label htmlFor={`app-stop-confirm-${app.key}`} className="font-normal">
                      我了解停止服务的影响，确认对全部外部客户立即生效
                    </Label>
                  </div>
                </AlertDescription>
              </Alert>
            ) : null}

            {stateError ? <FieldError>{stateError}</FieldError> : null}

            <div className="flex flex-wrap gap-2">
              <Button
                variant={stopping ? "destructive" : "default"}
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={submitState}
                disabled={stateSubmitDisabled}
              >
                <PowerIcon data-icon="inline-start" />
                {stopping ? "停止服务" : "切换状态"}
              </Button>
            </div>
          </FieldGroup>

          <div className="flex flex-col gap-3">
            <h3 className="text-sm font-semibold">尝鲜名单</h3>
            {betaQuery.isPending ? (
              <Skeleton className="h-16 w-full rounded-lg" />
            ) : betaQuery.isError ? (
              <Alert variant="destructive">
                <AlertTitle>尝鲜名单暂时无法加载</AlertTitle>
                <AlertDescription>{errorMessage(betaQuery.error)}</AlertDescription>
              </Alert>
            ) : betaItems.length === 0 ? (
              <p className="text-sm text-muted-foreground">名单为空，外部客户暂时都不能访问。</p>
            ) : (
              <ItemGroup>
                {betaItems.map((subject) => (
                  <Item
                    key={`${subject.subjectType}:${subject.subjectId}`}
                    variant="outline"
                    size="sm"
                    role="listitem"
                  >
                    <ItemContent className="min-w-0">
                      <ItemTitle>{betaSubjectLabel(subject)}</ItemTitle>
                      <ItemDescription>
                        {SUBJECT_TYPE_LABEL[subject.subjectType]}
                      </ItemDescription>
                    </ItemContent>
                    <ItemActions>
                      <Button
                        variant="outline"
                        size="sm"
                        className="max-md:h-11 pointer-coarse:h-11"
                        disabled={removeBeta.isPending}
                        onClick={() => removeBeta.mutate(subject)}
                      >
                        移除
                      </Button>
                    </ItemActions>
                  </Item>
                ))}
              </ItemGroup>
            )}
            <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
              <Field className="sm:w-32">
                <FieldLabel htmlFor={`app-beta-type-${app.key}`}>主体类型</FieldLabel>
                <Select
                  value={betaType}
                  onValueChange={(value) => {
                    setBetaType((value ?? "account") as AppBetaSubjectType);
                    setBetaSubjectId("");
                  }}
                  items={[
                    { value: "account", label: "账号" },
                    { value: "org", label: "组织" },
                  ]}
                >
                  <SelectTrigger
                    id={`app-beta-type-${app.key}`}
                    aria-label="名单主体类型"
                    className="w-full max-md:h-11 pointer-coarse:h-11"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="account">账号</SelectItem>
                      <SelectItem value="org">组织</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Field className="min-w-0 flex-1">
                <FieldLabel htmlFor={`app-beta-subject-${app.key}`}>
                  {betaType === "org" ? "选择组织" : "选择账号"}
                </FieldLabel>
                <Select
                  value={betaSubjectId}
                  onValueChange={(value) => setBetaSubjectId(value ?? "")}
                  items={subjectOptions}
                >
                  <SelectTrigger
                    id={`app-beta-subject-${app.key}`}
                    aria-label="名单对象"
                    className="w-full max-md:h-11 pointer-coarse:h-11"
                  >
                    <SelectValue placeholder={betaType === "org" ? "选择组织" : "选择账号"} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {subjectOptions.map((option) => (
                        <SelectItem key={option.value} value={option.value}>
                          {option.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Button
                variant="outline"
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={submitBeta}
                disabled={addBeta.isPending}
              >
                <PlusIcon data-icon="inline-start" />
                加入名单
              </Button>
            </div>
            {betaError ? <FieldError>{betaError}</FieldError> : null}
          </div>

          <div className="flex flex-col gap-3">
            <h3 className="text-sm font-semibold">应用授权</h3>
            {authQuery.isPending ? (
              <Skeleton className="h-16 w-full rounded-lg" />
            ) : authQuery.isError ? (
              <Alert variant="destructive">
                <AlertTitle>应用授权暂时无法加载</AlertTitle>
                <AlertDescription>{errorMessage(authQuery.error)}</AlertDescription>
              </Alert>
            ) : authItems.length === 0 ? (
              <p className="text-sm text-muted-foreground">还没有账号或组织开通此应用。</p>
            ) : (
              <ItemGroup>
                {authItems.map((authorization) => (
                  <Item key={authorization.id} variant="outline" size="sm" role="listitem">
                    <ItemContent className="min-w-0">
                      <ItemTitle>{subjectLabelOf(authorization)}</ItemTitle>
                      <ItemDescription>{SUBJECT_TYPE_LABEL[authorization.subjectType]}</ItemDescription>
                    </ItemContent>
                    <ItemActions>
                      <Button
                        variant="outline"
                        size="sm"
                        className="max-md:h-11 pointer-coarse:h-11"
                        onClick={() => setRevokeTarget(authorization)}
                      >
                        回收授权
                      </Button>
                    </ItemActions>
                  </Item>
                ))}
              </ItemGroup>
            )}
            <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
              <Field className="sm:w-32">
                <FieldLabel htmlFor={`app-grant-type-${app.key}`}>主体类型</FieldLabel>
                <Select
                  value={grantType}
                  onValueChange={(value) => {
                    setGrantType((value ?? "account") as AppBetaSubjectType);
                    setGrantSubjectId("");
                  }}
                  items={[
                    { value: "account", label: "账号" },
                    { value: "org", label: "组织" },
                  ]}
                >
                  <SelectTrigger
                    id={`app-grant-type-${app.key}`}
                    aria-label="授权主体类型"
                    className="w-full max-md:h-11 pointer-coarse:h-11"
                  >
                    <SelectValue />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      <SelectItem value="account">账号</SelectItem>
                      <SelectItem value="org">组织</SelectItem>
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Field className="min-w-0 flex-1">
                <FieldLabel htmlFor={`app-grant-subject-${app.key}`}>
                  {grantType === "org" ? "选择组织" : "选择账号"}
                </FieldLabel>
                <Select
                  value={grantSubjectId}
                  onValueChange={(value) => setGrantSubjectId(value ?? "")}
                  items={grantOptions}
                >
                  <SelectTrigger
                    id={`app-grant-subject-${app.key}`}
                    aria-label="授权对象"
                    className="w-full max-md:h-11 pointer-coarse:h-11"
                  >
                    <SelectValue placeholder={grantType === "org" ? "选择组织" : "选择账号"} />
                  </SelectTrigger>
                  <SelectContent>
                    <SelectGroup>
                      {grantOptions.map((option) => (
                        <SelectItem key={option.value} value={option.value}>
                          {option.label}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </Field>
              <Button
                variant="outline"
                className="max-md:h-11 pointer-coarse:h-11"
                onClick={submitGrant}
                disabled={grant.isPending}
              >
                <UsersIcon data-icon="inline-start" />
                开通应用
              </Button>
            </div>
            {grantError ? <FieldError>{grantError}</FieldError> : null}
          </div>
          </DialogBody>

          <DialogFooter>
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={onClose}
              disabled={setState.isPending || revoke.isPending}
            >
              关闭
            </Button>
          </DialogFooter>
        </DialogContent>
      </Dialog>

      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="回收应用授权？"
        description={
          <>
            将回收「{revokeTarget ? subjectLabelOf(revokeTarget) : ""}」对「{app.name}」的授权；模板与组织基线保留。
          </>
        }
        confirmLabel="回收授权"
        pending={revoke.isPending}
        cancelClassName="max-md:h-11 pointer-coarse:h-11"
        confirmClassName="max-md:h-11 pointer-coarse:h-11"
        onConfirm={() => {
          if (!revokeTarget) return;
          revoke.mutate(revokeTarget);
        }}
      />
    </>
  );
}

/** 供测试/其他页面复用的枚举中文映射单源。 */
export { CATEGORY_LABEL, STATE_LABEL };
