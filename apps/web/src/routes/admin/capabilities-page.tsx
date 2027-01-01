// FDE2E Hive web —— 管理组 · 能力分配（design §2.3 /capabilities、§5；spec console-ux / employee-management）
//
// 3 步 Steps 工作流（change feat-hive-capabilities-steps）：
//   1 选择账户 → 2 配置能力（主体 + 目录 + 变更摘要）→ 3 确认并保存（只读变更清单 + 直接能力明细 + 单项回收）。
// 组合层：PageHeader + Steps + 官方 Card/Item/Field 族 + TanStack Query 接线；分配面 = 共享
// `PermissionPicker`（variant="page"，hideSave——保存动作在步骤 3 页脚）。
// 契约：GET/POST /api/admin/accounts/:id/capabilities、PUT（整套替换）、
//   DELETE .../capabilities/:capability；支持从账户列表行操作带 ?accountId= 直达（自动进入步骤 2）。
// 纪律：能力清单加载失败时**不渲染选择器/保存入口**（空集合 PUT 会回收全部直接能力，design §2.3）。
import { useEffect, useMemo, useRef, useState, type RefObject } from "react";
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  CheckIcon,
  SaveIcon,
  SearchIcon,
  Trash2Icon,
} from "lucide-react";
import { useQueryClient } from "@tanstack/react-query";
import { useSearchParams } from "react-router";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { ErrorState } from "@/components/blocks/error-state";
import { PageFooter } from "@/components/blocks/page-footer";
import { PageHeader } from "@/components/blocks/page-header";
import { PermissionPicker } from "@/components/blocks/permission-picker";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Steps, type StepItem } from "@/components/blocks/steps";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Field, FieldLabel, FieldLegend, FieldSet } from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemTitle,
} from "@/components/ui/item";
import { Label } from "@/components/ui/label";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import type { AdminAccount, Capability, CapabilityAdminResponse } from "@/lib/api";
import { capabilityBySlug } from "@/lib/capability-catalog";
import {
  buildCapabilityPickerModel,
  buildGrantPayload,
  capabilityHumanName,
  findDangerRemovals,
  PICKER_GROUP_NAMES,
  type CapabilityPickerModel,
} from "@/lib/capability-permission-map";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import {
  queryKeys,
  useAdminAccountDetail,
  useAdminAccounts,
  useAdminCapabilities,
  useAdminPutCapabilities,
  useAdminRevokeCapability,
  useDebouncedValue,
} from "@/lib/hooks";
import {
  diffSlugs,
  pendingDangerAdditions,
  type PermissionItem,
} from "@/lib/permission-picker-model";
import { roleLabel } from "@/lib/labels";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

const STEP_SELECT = "select";
const STEP_CONFIGURE = "configure";
const STEP_CONFIRM = "confirm";
type StepId = typeof STEP_SELECT | typeof STEP_CONFIGURE | typeof STEP_CONFIRM;
type WorkspaceStep = Exclude<StepId, typeof STEP_SELECT>;

const STEPS: readonly StepItem[] = [
  { id: STEP_SELECT, title: "选择账户" },
  { id: STEP_CONFIGURE, title: "配置能力" },
  { id: STEP_CONFIRM, title: "确认并保存" },
];

function resolveStep(accountId: string | null, raw: string | null): StepId {
  if (!accountId) return STEP_SELECT;
  if (raw === STEP_CONFIRM || raw === STEP_SELECT) return raw;
  return STEP_CONFIGURE;
}

const SOURCE_LABEL: Record<string, string> = {
  invite: "邀请注册",
  plan: "套餐",
  manual: "手动分配",
  parent: "组织继承",
  org: "组织继承",
};

function sourceLabel(source: string): string {
  return SOURCE_LABEL[source] ?? "手动分配";
}

/** 能力有效期 → 语义状态（已过期 warning / 已授予 success）。 */
function capabilityStatusMeta(expiresAt: string | null) {
  const expired = expiresAt !== null && new Date(expiresAt).getTime() < Date.now();
  return toneFor("capability", expired ? "expired" : "granted");
}

/** 账户禁用的语义徽章（account 映射单源，不在页面自写颜色）。 */
function bannedBadge() {
  const meta = toneFor("account", "banned");
  return <StatusBadge tone={meta.tone} label={meta.label} description={meta.description} />;
}

function initials(name: string): string {
  const trimmed = name.trim();
  if (!trimmed) return "—";
  return trimmed.slice(0, 2).toUpperCase();
}

const TOUCH = "max-md:h-11 pointer-coarse:h-11";

export function AdminCapabilitiesPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const accountId = searchParams.get("accountId");
  const step = resolveStep(accountId, searchParams.get("step"));
  const [search, setSearch] = useState("");
  const debouncedSearch = useDebouncedValue(search, 400);

  const accountsQuery = useAdminAccounts({ page: 1, pageSize: 50, search: debouncedSearch });
  const accounts = useMemo(() => accountsQuery.data?.items ?? [], [accountsQuery.data]);
  const found = accounts.find((account) => account.id === accountId) ?? null;
  /* 搜索会过滤列表，或深链账户不在第一页：先按 id 保留上次解析出的身份；
     仍没有时按 id 取账户详情（不拿旧账户身份张冠李戴）。 */
  const selectedRef = useRef<{ id: string; account: AdminAccount } | null>(null);
  if (found && accountId) selectedRef.current = { id: accountId, account: found };
  /* 仅在账户列表已返回且仍未命中时按 id 取详情（列表加载中不要多发请求）。 */
  const detailQuery = useAdminAccountDetail(
    accountId && !found && !accountsQuery.isPending && selectedRef.current?.id !== accountId
      ? accountId
      : null,
  );
  const selected =
    found ??
    detailQuery.data?.account ??
    (selectedRef.current?.id === accountId ? selectedRef.current.account : null);

  const showSelect = step === STEP_SELECT || !accountId;
  const currentStep: StepId = showSelect ? STEP_SELECT : step;

  /* 步骤 2/3 共享的能力清单（未选账户不请求）。 */
  const capsQuery = useAdminCapabilities(showSelect ? null : accountId);
  const model = useMemo(
    () => (capsQuery.data ? buildCapabilityPickerModel(capsQuery.data) : null),
    [capsQuery.data],
  );

  /* 跨步骤保留未保存选择：按账户 id 存草稿（Map）——切到别的账户回落到该账户已保存 baseline
   * （不把 A 的勾选带到 B），来回切换账户也不丢各自未保存改动。 */
  const [drafts, setDrafts] = useState<Record<string, string[]>>({});
  const selectedValue =
    accountId !== null && Object.hasOwn(drafts, accountId)
      ? drafts[accountId]
      : model
        ? [...model.value]
        : [];

  const queryClient = useQueryClient();
  const put = useAdminPutCapabilities();
  const revoke = useAdminRevokeCapability();
  const [pendingDestructive, setPendingDestructive] = useState<{
    next: string[];
    removals: ReturnType<typeof findDangerRemovals>;
  } | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<Capability | null>(null);
  /* 回执/确认门/告警都绑定账户 id：切换账户后旧账户的「已保存 N 项」与勾选态不串到新账户。 */
  const [confirmDanger, setConfirmDanger] = useState<{ accountId: string; checked: boolean } | null>(null);
  const [gateWarning, setGateWarning] = useState<{ accountId: string; shown: boolean } | null>(null);
  const [savedNotice, setSavedNotice] = useState<{ accountId: string; count: number } | null>(null);
  const confirmDangerChecked = confirmDanger?.accountId === accountId && confirmDanger.checked;
  const gateWarningShown = gateWarning?.accountId === accountId && gateWarning.shown;
  const noticeForAccount = savedNotice?.accountId === accountId ? savedNotice.count : null;

  /* PUT 的失败/进行中状态按账户 id 归属：切账户后旧账户的「保存失败」不串到新账户。 */
  const putAccountId = put.variables?.accountId;
  const putPending = put.isPending && putAccountId === accountId;
  const putError = put.isError && putAccountId === accountId ? put.error : null;
  const revokePending = revoke.isPending && revoke.variables?.accountId === accountId;

  const updateSelected = (next: string[]) => {
    if (!accountId) return;
    /* 当前账户保存/回收在途时不允许改选（浏览器后退可绕过 UI 禁用直接回到步骤 2）：
       改选会 put.reset() detach 在途 PUT，丢掉 per-call onSuccess 回执。 */
    if (putPending || revokePending) return;
    const targetAccountId = accountId;
    setDrafts((previous) => ({ ...previous, [targetAccountId]: next }));
    setSavedNotice(null);
    setGateWarning(null);
    /* 选择变了，破坏性授予的确认勾选需要按新集合重新确认（与 PermissionPicker 原口径一致）。 */
    setConfirmDanger(null);
    /* 旧的保存失败提示随选择变化失效：重试前必须按新选择重新过确认门。
       别的账户若有在途 PUT 不 reset（不 detach 它的成功回调；回执本身按账户 id 归属）。 */
    if (!put.isPending) put.reset();
  };

  /* 切换账户：清掉确认门/二次确认/回收弹层与旧账户的保存错误。
     在途 PUT 时不清（浏览器后退可把 accountId 摘掉；reset 会 detach 在途 mutation 丢回执）。 */
  const putPendingRef = useRef(put.isPending);
  putPendingRef.current = put.isPending;
  useEffect(() => {
    setPendingDestructive(null);
    setRevokeTarget(null);
    if (!putPendingRef.current) put.reset();
    // put.reset 身份稳定（useMutation）；只在切账户时清理。
  }, [accountId]);

  const goStep = (raw: string) => {
    const next: StepId =
      raw === STEP_SELECT || raw === STEP_CONFIRM || raw === STEP_CONFIGURE
        ? raw
        : STEP_CONFIGURE;
    /* 保存/回收在途时不允许步骤回跳：回跳伴随选择变化会 detach 在途 mutation，丢掉成功回调。 */
    if (saving) return;
    if (next !== STEP_SELECT && !accountId) return;
    const params = new URLSearchParams();
    if (accountId) params.set("accountId", accountId);
    if (accountId && next !== STEP_CONFIGURE) params.set("step", next);
    /* 步骤切换写历史：浏览器后退回到上一步，刷新保留当前步骤。 */
    setSearchParams(params);
  };

  const selectAccount = (id: string) => {
    /* 选账户即进入步骤 2（省略 step 参数 = 默认 configure）；写历史以便后退回步骤 1。 */
    setSearchParams({ accountId: id });
  };

  /* 异步回调里判断「回调所属账户是否仍是当前账户」（render 时读 accountId 会拿到旧闭包）。 */
  const currentAccountIdRef = useRef<string | null>(accountId);
  currentAccountIdRef.current = accountId;

  const commit = (next: readonly string[]) => {
    if (!accountId || !capsQuery.data) return;
    const targetAccountId = accountId;
    const grants = buildGrantPayload(next, capsQuery.data.items);
    setSavedNotice(null);
    put.mutate(
      { accountId: targetAccountId, grants },
      {
        onSuccess: () => {
          /* 以本次可调整选择计数（与选择器「已保存 · 共 N」同口径；过期保留项不在计数内）。
             回执只在目标账户仍是当前账户时落到界面状态；跨账户在途完成不得覆盖当前账户草稿。 */
          if (currentAccountIdRef.current === targetAccountId) {
            setDrafts((previous) => ({ ...previous, [targetAccountId]: [...next] }));
            setSavedNotice({ accountId: targetAccountId, count: next.length });
          }
          toast.success(`已保存 ${next.length} 项能力`);
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  const diff = useMemo(
    () => (model ? diffSlugs(model.baseline, selectedValue) : { added: [], removed: [] }),
    [model, selectedValue],
  );
  const pendingDangerItems = useMemo(
    () => (model ? pendingDangerAdditions(model.items, model.baseline, selectedValue) : []),
    [model, selectedValue],
  );
  const removals = useMemo(
    () => (model ? findDangerRemovals(model.items, model.baseline, selectedValue) : []),
    [model, selectedValue],
  );
  const isDirty = diff.added.length > 0 || diff.removed.length > 0;
  const gateSatisfied = pendingDangerItems.length === 0 || confirmDangerChecked;
  const saving = putPending || revokePending;
  /* 保存键只在「无改动 / 保存中」禁用；确认门未满足时保持可点，点击就地给出未确认提示
     （避免死代码的不可达告警，同时让「重试保存」走同一闸门）。 */
  const canSave = !saving && isDirty;

  const handleSave = () => {
    if (saving || !isDirty) return;
    if (!gateSatisfied) {
      if (accountId) setGateWarning({ accountId, shown: true });
      return;
    }
    if (removals.length > 0) {
      setPendingDestructive({ next: [...selectedValue], removals });
      return;
    }
    commit(selectedValue);
  };

  const nameOf = (slug: string) =>
    model?.items.find((item) => item.slug === slug)?.name ?? capabilityHumanName(slug);

  const workspaceReady = !showSelect && !capsQuery.isPending && !capsQuery.isError && model;

  let footer: React.ReactNode;
  if (showSelect) {
    footer = (
      <Button
        onClick={() => goStep(STEP_CONFIGURE)}
        disabled={!accountId}
        className={cn(TOUCH, "ml-auto")}
      >
        下一步：配置能力
        <ArrowRightIcon data-icon="inline-end" aria-hidden />
      </Button>
    );
  } else if (!workspaceReady) {
    footer = (
      <Button variant="ghost" onClick={() => goStep(STEP_SELECT)} className={TOUCH}>
        <ArrowLeftIcon data-icon="inline-start" aria-hidden />
        上一步：选择账户
      </Button>
    );
  } else if (currentStep === STEP_CONFIGURE) {
    footer = (
      <>
        <Button
          variant="ghost"
          onClick={() => goStep(STEP_SELECT)}
          disabled={saving}
          className={TOUCH}
        >
          <ArrowLeftIcon data-icon="inline-start" aria-hidden />
          上一步
        </Button>
        <Button onClick={() => goStep(STEP_CONFIRM)} disabled={saving} className={cn(TOUCH, "ml-auto")}>
          下一步：确认并保存
          <ArrowRightIcon data-icon="inline-end" aria-hidden />
        </Button>
      </>
    );
  } else {
    footer = (
      <>
        <Button
          variant="ghost"
          onClick={() => goStep(STEP_CONFIGURE)}
          disabled={saving}
          className={TOUCH}
        >
          <ArrowLeftIcon data-icon="inline-start" aria-hidden />
          上一步：返回配置
        </Button>
        <Button
          onClick={handleSave}
          disabled={!canSave}
          aria-describedby={pendingDangerItems.length > 0 ? "capability-confirm-gate" : undefined}
          className={cn(TOUCH, "ml-auto")}
        >
          {saving ? (
            <Spinner data-icon="inline-start" aria-hidden />
          ) : (
            <SaveIcon data-icon="inline-start" aria-hidden />
          )}
          保存变更
        </Button>
      </>
    );
  }

  const displayName = selected?.displayName ?? "已选账户";
  const username = selected?.username ?? accountId ?? "";
  const headingRef = useRef<HTMLHeadingElement>(null);
  /* 切换主体后把焦点放到主体标题（读屏先听到「在为谁分配」，键盘用户不被留在旧位置）；
     每个账户只在进入步骤 2 且清单就绪后聚焦一次（保存后 refetch 不抢焦点）。 */
  const focusedAccountRef = useRef<string | null>(null);
  useEffect(() => {
    if (currentStep !== STEP_CONFIGURE || !model || !accountId) return;
    if (focusedAccountRef.current === accountId) return;
    focusedAccountRef.current = accountId;
    headingRef.current?.focus({ preventScroll: true });
  }, [accountId, currentStep, model]);

  const removalNames = pendingDestructive?.removals.map((item) => item.name).join("、") ?? "";

  return (
    <>
      <PageHeader title="能力分配" />

      <Steps
        steps={STEPS}
        current={currentStep}
        /* 保存/回收在途时步骤条不可回跳（触发器降级为非按钮标签，页脚按钮同步禁用）。 */
        onStepChange={saving ? undefined : goStep}
        ariaLabel="能力分配步骤"
      >
        {showSelect ? (
          <SelectAccountCard
            accounts={accounts}
            accountId={accountId}
            selectedLabel={
              selected
                ? `${selected.username ?? selected.id}（${selected.displayName}）`
                : accountId
                  ? "已选账户"
                  : null
            }
            search={search}
            onSearchChange={setSearch}
            pending={accountsQuery.isPending}
            error={accountsQuery.isError ? accountsQuery.error : null}
            onRetry={() => void accountsQuery.refetch()}
            onSelect={selectAccount}
            onClear={() => setSearchParams({}, { replace: true })}
          />
        ) : capsQuery.isPending ? (
          <CapabilitiesSkeleton step={currentStep === STEP_CONFIRM ? STEP_CONFIRM : STEP_CONFIGURE} />
        ) : capsQuery.isError || !model || !capsQuery.data ? (
          <Card size="sm">
            <CardContent>
              <ErrorState
                title="能力清单暂时无法加载"
                message={
                  capsQuery.isError ? errorMessage(capsQuery.error) : "服务端返回了空响应。"
                }
                hint="为避免误清空能力，保存入口已隐藏；可重试后再分配。"
                onRetry={() => void capsQuery.refetch()}
              />
            </CardContent>
          </Card>
        ) : currentStep === STEP_CONFIGURE ? (
          <PermissionPicker
            key={accountId}
            idPrefix={`capability-picker-${accountId}`}
            variant="page"
            items={model.items}
            value={selectedValue}
            onChange={updateSelected}
            baseline={model.baseline}
            savedCount={model.baseline.length}
            groupNames={PICKER_GROUP_NAMES}
            title="能力目录"
            header={
              <SubjectPanel
                account={selected}
                accountId={accountId}
                model={model}
                headingRef={headingRef}
              />
            }
            /* 右栏加宽到 320px（默认 22rem=292px 会把「已选 3 / 22」「危险 · 破坏性 0」挤成两行，
               视觉契约 X4）；数字加 nowrap，单位不拆行。 */
            summaryClassName="xl:w-80"
            hideSave
            readOnly={saving}
          />
        ) : (
          <div className="flex flex-col gap-3">
            <ChangeSummaryCard
              displayName={displayName}
              username={username}
              added={diff.added}
              removed={diff.removed}
              nameOf={nameOf}
              pendingDangerItems={pendingDangerItems}
              confirmDanger={confirmDangerChecked}
              gateWarning={gateWarningShown}
              onConfirmDangerChange={(checked) => {
                if (!accountId) return;
                setConfirmDanger({ accountId, checked });
                setGateWarning(null);
              }}
              saving={saving}
              savedNotice={noticeForAccount}
              isDirty={isDirty}
            />

            {putError ? (
              <ErrorState
                title="保存失败"
                message={errorMessage(putError)}
                hint="勾选与变更未丢失，可直接重试；若持续失败请联系管理员。"
                onRetry={handleSave}
                retryLabel="重试保存"
              />
            ) : null}

            <DirectCapabilityCard
              items={capsQuery.data.items}
              inheritedCount={model.inheritedCount}
              onRevoke={setRevokeTarget}
              disabled={saving}
            />
          </div>
        )}
      </Steps>

      {/* 步骤主操作（上一步/下一步/保存变更）进壳层页脚（sticky bottom-0 覆盖式操作条）；
          单测无 PageChromeProvider 时 PageFooter 原位降级，按钮仍可点。 */}
      <PageFooter>
        <div className="flex w-full min-w-0 items-center gap-2">{footer}</div>
      </PageFooter>

      {/* 回收能力：可逆（重授即可）→ 一句话确认，无需键入（design §3.1）。 */}
      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="回收能力？"
        description={
          revokeTarget ? (
            <>
              将从该账户移除「{capabilityHumanName(revokeTarget.capability)}」，立即生效；可重新授予。
            </>
          ) : null
        }
        confirmLabel="回收能力"
        pending={revokePending}
        onConfirm={() => {
          if (!revokeTarget || !accountId) return;
          const slug = revokeTarget.capability;
          const name = capabilityHumanName(slug);
          revoke.mutate(
            { accountId, capability: slug },
            {
              onSuccess: () => {
                /* 回收后立即从缓存与待保存选择里剔除：refetch 完成前保存也不会把已回收的
                   过期项经 buildGrantPayload「保留」重新写回去。缓存/状态按回收账户更新，
                   回执只在仍是当前账户时清/关弹层。 */
                const targetAccountId = accountId;
                queryClient.setQueryData<CapabilityAdminResponse>(
                  queryKeys.adminCapabilities(targetAccountId),
                  (previous) =>
                    previous
                      ? {
                          ...previous,
                          /* 只剔除直接授予条目；effective 里的父级继承同 slug 保留（否则窗口期内
                             继承能力会被误显示为可勾选）。 */
                          items: previous.items.filter((item) => item.capability !== slug),
                        }
                      : previous,
                );
                /* 草稿按账户键控：回收成功必须剔除目标账户草稿里的该 slug，
                   否则切回该账户会把它当「新增」重新授予。与当前账户无关。 */
                setDrafts((previous) =>
                  Object.hasOwn(previous, targetAccountId)
                    ? {
                        ...previous,
                        [targetAccountId]: previous[targetAccountId].filter((item) => item !== slug),
                      }
                    : previous,
                );
                if (currentAccountIdRef.current === targetAccountId) {
                  setSavedNotice(null);
                  setRevokeTarget(null);
                }
                toast.success(`已回收「${name}」`);
              },
              onError: (error) => toast.error(errorMessage(error)),
            },
          );
        }}
      />

      <ConfirmDestructive
        open={pendingDestructive !== null}
        onOpenChange={(open) => {
          if (!open) setPendingDestructive(null);
        }}
        title="保存会回收破坏性能力"
        description={
          <>
            <span className="block">
              本次保存将移除 {pendingDestructive?.removals.length ?? 0} 项破坏性能力：
              {removalNames}。
            </span>
            <span className="block font-medium text-foreground">
              移除后立即生效且不可逆（需重新授予才能恢复）；继承能力不受影响。
            </span>
          </>
        }
        confirmLabel={`回收 ${pendingDestructive?.removals.length ?? 0} 项并保存`}
        pending={putPending}
        onConfirm={() => {
          if (!pendingDestructive) return;
          const next = pendingDestructive.next;
          setPendingDestructive(null);
          commit(next);
        }}
      />
    </>
  );
}

/** 步骤 1：账户搜索 + 单选列表（选中即进入步骤 2）。 */
function SelectAccountCard({
  accounts,
  accountId,
  selectedLabel,
  search,
  onSearchChange,
  pending,
  error,
  onRetry,
  onSelect,
  onClear,
}: {
  accounts: readonly AdminAccount[];
  accountId: string | null;
  selectedLabel: string | null;
  search: string;
  onSearchChange: (value: string) => void;
  pending: boolean;
  error: unknown;
  onRetry: () => void;
  onSelect: (id: string) => void;
  onClear: () => void;
}) {
  return (
    <Card size="sm">
      <CardContent className="flex flex-col gap-3">
        {error ? (
          <Alert variant="destructive">
            <AlertTitle>账户暂时无法加载</AlertTitle>
            <AlertDescription>
              {errorMessage(error)}
              <Button variant="outline" size="sm" className="ml-2" onClick={onRetry}>
                重试
              </Button>
            </AlertDescription>
          </Alert>
        ) : null}
        <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
          <InputGroup className="sm:max-w-xs">
            <InputGroupAddon>
              <SearchIcon aria-hidden />
            </InputGroupAddon>
            <InputGroupInput
              placeholder="搜索用户名 / 显示名 / 邮箱"
              aria-label="搜索账户"
              value={search}
              onChange={(event) => onSearchChange(event.target.value)}
            />
          </InputGroup>
          {accountId ? (
            <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
              <span>已选账户：</span>
              <span className="font-medium text-foreground">{selectedLabel}</span>
              <Button variant="ghost" size="sm" onClick={onClear}>
                取消选择
              </Button>
            </div>
          ) : null}
        </div>

        {pending ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
            <Spinner aria-hidden /> 加载账户…
          </div>
        ) : accounts.length === 0 ? (
          <p className="text-sm text-muted-foreground">没有匹配的账户，换个关键词试试。</p>
        ) : (
          <FieldSet>
            <FieldLegend variant="label" className="sr-only">
              账户列表
            </FieldLegend>
            <RadioGroup
              value={accountId ?? ""}
              onValueChange={onSelect}
              className="max-h-96 gap-1 overflow-y-auto rounded-md border p-1"
            >
              {accounts.map((account) => (
                <Field
                  key={account.id}
                  orientation="horizontal"
                  className={cn(
                    "items-center gap-3 rounded-md px-2 py-1.5 transition-colors hover:bg-muted/40",
                    account.id === accountId && "bg-muted/60",
                  )}
                >
                  <RadioGroupItem id={`account-${account.id}`} value={account.id} />
                  <FieldLabel
                    htmlFor={`account-${account.id}`}
                    className="flex min-w-0 flex-1 flex-wrap items-center gap-x-2 gap-y-0.5 font-normal"
                  >
                    <span className="font-medium">{account.displayName}</span>
                    <span className="font-mono text-xs text-muted-foreground">
                      {account.username ?? account.id}
                    </span>
                    <span className="text-xs text-muted-foreground">
                      能力 {(account.capabilities ?? []).length} 项
                    </span>
                    {account.banned ? bannedBadge() : null}
                  </FieldLabel>
                </Field>
              ))}
            </RadioGroup>
          </FieldSet>
        )}
      </CardContent>
    </Card>
  );
}

/** 加载骨架：步骤 2 与选择器 page 形态同构（左主体 / 中目录 / 右摘要）；步骤 3 为确认卡 + 明细。 */
function CapabilitiesSkeleton({ step }: { step: WorkspaceStep }) {
  if (step === STEP_CONFIRM) {
    return (
      <div role="status" aria-busy="true" aria-live="polite" className="flex flex-col gap-3">
        <span className="sr-only">正在加载能力清单…</span>
        <Card size="sm" className="min-w-0 gap-3 px-3 py-3">
          <Skeleton className="h-4 w-24" />
          <div className="grid grid-cols-2 gap-1.5">
            <Skeleton className="h-12 w-full" />
            <Skeleton className="h-12 w-full" />
          </div>
          <Skeleton className="h-3 w-full" />
        </Card>
        <Card size="sm" className="min-w-0 gap-3 px-3 py-3">
          <Skeleton className="h-4 w-28" />
          <div className="grid gap-1.5">
            {Array.from({ length: 3 }, (_, index) => (
              <Skeleton key={index} className="h-10 w-full" />
            ))}
          </div>
        </Card>
      </div>
    );
  }
  return (
    <div
      role="status"
      aria-busy="true"
      aria-live="polite"
      className="flex flex-col gap-3 xl:flex-row xl:items-start"
    >
      <span className="sr-only">正在加载能力清单…</span>
      <Card size="sm" className="min-w-0 gap-3 px-3 py-3 xl:w-58 xl:shrink-0">
        <div className="flex items-center gap-2">
          <Skeleton className="size-9 rounded-full" />
          <div className="grid flex-1 gap-1.5">
            <Skeleton className="h-3.5 w-24" />
            <Skeleton className="h-3 w-16" />
          </div>
        </div>
        <Skeleton className="h-4 w-28" />
        <Skeleton className="h-3 w-full" />
        <Skeleton className="h-3 w-4/5" />
      </Card>
      <Card size="sm" className="min-w-0 flex-1 gap-3 px-3 py-3">
        <Skeleton className="h-4 w-32" />
        <Skeleton className="h-8 w-full" />
        <div className="grid grid-cols-2 gap-1.5">
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
          <Skeleton className="h-10 w-full" />
        </div>
        <div className="grid gap-1.5">
          {Array.from({ length: 6 }, (_, index) => (
            <Skeleton key={index} className="h-8 w-full" />
          ))}
        </div>
      </Card>
      <Card size="sm" className="min-w-0 gap-3 px-3 py-3 xl:w-73 xl:shrink-0">
        <Skeleton className="h-4 w-24" />
        <div className="grid grid-cols-2 gap-1.5">
          <Skeleton className="h-12 w-full" />
          <Skeleton className="h-12 w-full" />
        </div>
        <Skeleton className="h-3 w-full" />
        <Skeleton className="h-8 w-full" />
      </Card>
    </div>
  );
}

/** 步骤 3：只读变更清单（新增/回收逐项）+ 破坏性能力授予确认门 + 保存回执。 */
function ChangeSummaryCard({
  displayName,
  username,
  added,
  removed,
  nameOf,
  pendingDangerItems,
  confirmDanger,
  gateWarning,
  onConfirmDangerChange,
  saving,
  savedNotice,
  isDirty,
}: {
  displayName: string;
  username: string;
  added: readonly string[];
  removed: readonly string[];
  nameOf: (slug: string) => string;
  pendingDangerItems: readonly PermissionItem[];
  confirmDanger: boolean;
  gateWarning: boolean;
  onConfirmDangerChange: (checked: boolean) => void;
  saving: boolean;
  savedNotice: number | null;
  isDirty: boolean;
}) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardTitle>变更摘要</CardTitle>
        <CardDescription>
          {displayName} · {username}
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        <div className="grid grid-cols-2 gap-1.5">
          <div className="flex flex-col gap-px rounded-md border border-border bg-muted/40 px-2 py-1.5">
            <span className="text-xs text-muted-foreground">新增</span>
            <strong className="font-mono text-lg leading-none tabular-nums text-primary">
              {added.length}
            </strong>
          </div>
          <div className="flex flex-col gap-px rounded-md border border-border bg-muted/40 px-2 py-1.5">
            <span className="text-xs text-muted-foreground">回收</span>
            <strong className="font-mono text-lg leading-none tabular-nums text-warning">
              {removed.length}
            </strong>
          </div>
        </div>

        <div className="grid grid-cols-1 gap-px" data-slot="capability-confirm-diff">
          {added.length > 0 || removed.length > 0 ? (
            <>
              {added.map((slug) => (
                <div key={`add-${slug}`} className="flex items-baseline gap-1 text-xs">
                  <span className="w-2 shrink-0 font-mono text-primary">+</span>
                  <span className="min-w-0 flex-1 truncate text-muted-foreground">
                    {nameOf(slug)}
                  </span>
                  <span className="max-w-28 shrink-0 truncate font-mono text-xs text-muted-foreground">
                    {slug}
                  </span>
                </div>
              ))}
              {removed.map((slug) => (
                <div key={`remove-${slug}`} className="flex items-baseline gap-1 text-xs">
                  <span className="w-2 shrink-0 font-mono text-warning">−</span>
                  <span className="min-w-0 flex-1 truncate text-muted-foreground">
                    {nameOf(slug)}
                  </span>
                  <span className="max-w-28 shrink-0 truncate font-mono text-xs text-muted-foreground">
                    {slug}
                  </span>
                </div>
              ))}
            </>
          ) : (
            <p className="text-xs text-muted-foreground">与已保存版本一致</p>
          )}
        </div>

        {pendingDangerItems.length > 0 ? (
          <>
            <Alert variant="destructive">
              <AlertTitle>{pendingDangerItems.length} 项破坏性能力待授予</AlertTitle>
              <AlertDescription>
                {pendingDangerItems.map((item) => item.name).join("、")}
                ；保存后立即生效且不可撤销。
              </AlertDescription>
            </Alert>
            <Label className="flex items-start gap-2 text-xs leading-snug font-normal text-muted-foreground">
              <Checkbox
                id="capability-confirm-danger"
                checked={confirmDanger}
                disabled={saving}
                onCheckedChange={(checked) => onConfirmDangerChange(checked === true)}
                aria-describedby="capability-confirm-gate"
                className="mt-0.5"
              />
              <span>我确认这些能力可释放或吊销资源</span>
            </Label>
          </>
        ) : null}

        {gateWarning ? (
          <p role="alert" className="text-xs leading-snug text-danger">
            保存前请勾选「我确认这些能力可释放或吊销资源」。
          </p>
        ) : null}
        <span id="capability-confirm-gate" className="sr-only">
          包含破坏性能力时，必须先勾选「我确认这些能力可释放或吊销资源」才能保存。
        </span>

        {savedNotice !== null && !isDirty ? (
          <p
            role="status"
            className="flex items-center gap-1 text-xs leading-snug text-success-soft-foreground"
          >
            <CheckIcon className="size-3.5 shrink-0" aria-hidden />
            已保存 {savedNotice} 项能力
          </p>
        ) : null}
      </CardContent>
    </Card>
  );
}

/** 主体信息面板（步骤 2 选择器 page 形态左栏）：身份 / 类型 / 继承 / 语义提示。 */
function SubjectPanel({
  account,
  accountId,
  model,
  headingRef,
}: {
  account: AdminAccount | null;
  accountId: string;
  model: CapabilityPickerModel;
  headingRef: RefObject<HTMLHeadingElement | null>;
}) {
  const displayName = account?.displayName ?? "已选账户";
  const username = account?.username ?? accountId;
  const isSub = Boolean(model.parentAccountId) || account?.kind === "sub";

  return (
    <Card size="sm" className="gap-3 px-3 py-3">
      <div className="flex items-start gap-2">
        <Avatar>
          <AvatarFallback>{initials(displayName)}</AvatarFallback>
        </Avatar>
        <div className="flex min-w-0 flex-col gap-0.5">
          <h2
            ref={headingRef}
            tabIndex={-1}
            className="truncate cn-font-heading text-sm font-semibold text-foreground outline-none"
          >
            {displayName}
          </h2>
          <p className="truncate font-mono text-xs text-muted-foreground" title={username}>
            {username}
          </p>
        </div>
      </div>

      <div className="flex flex-wrap items-center gap-1">
        <Badge variant="outline" className="font-normal">
          {account?.actorKind === "agent" ? "AI 员工" : isSub ? "组织成员" : "员工"}
        </Badge>
        {account?.role ? (
          <Badge variant="outline" className="max-w-full truncate font-normal">
            {roleLabel(account.role)}
          </Badge>
        ) : null}
        {account?.banned ? bannedBadge() : null}
      </div>

      <Separator />

      <dl className="grid gap-1.5 text-xs">
        <div className="flex items-baseline justify-between gap-2">
          <dt className="text-muted-foreground">直接能力</dt>
          <dd className="font-mono whitespace-nowrap tabular-nums text-foreground">
            {model.directCount} 项
          </dd>
        </div>
        <div className="flex items-baseline justify-between gap-2">
          <dt className="text-muted-foreground">继承能力</dt>
          <dd className="font-mono whitespace-nowrap tabular-nums text-foreground">
            {model.inheritedCount} 项
          </dd>
        </div>
        {model.expiredCount > 0 ? (
          <div className="flex items-baseline justify-between gap-2">
            <dt className="text-muted-foreground">已过期</dt>
            <dd className="font-mono whitespace-nowrap tabular-nums text-warning">
              {model.expiredCount} 项
            </dd>
          </div>
        ) : null}
        {model.parentAccountId ? (
          <div className="flex items-baseline justify-between gap-2">
            <dt className="shrink-0 text-muted-foreground">所属组织</dt>
            <dd
              className="min-w-0 truncate font-mono text-foreground"
              title={model.parentAccountId}
            >
              {model.parentAccountId}
            </dd>
          </div>
        ) : null}
      </dl>

      <p className="text-xs leading-snug text-muted-foreground">
        继承项由所属组织决定，不可在此移除；释放、吊销类能力保存后立即生效且不可撤销。
      </p>
    </Card>
  );
}

/**
 * 直接能力明细（步骤 3 审计面）：来源、有效期与单项回收入口。
 * 分配与整套保存都在步骤 2/3；这里只回答「现在直接给了什么、什么时候到期」。
 */
function DirectCapabilityCard({
  items,
  inheritedCount,
  onRevoke,
  disabled = false,
}: {
  items: readonly Capability[];
  inheritedCount: number;
  onRevoke: (capability: Capability) => void;
  disabled?: boolean;
}) {
  return (
    <Card size="sm">
      <CardHeader>
        <CardTitle>直接能力明细</CardTitle>
        <CardDescription>
          直接授予该员工的能力（含已过期项）。
          {inheritedCount > 0 ? `另有 ${inheritedCount} 项继承能力，由所属组织决定。` : null}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {items.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            该账户暂无直接授予的能力；可在「配置能力」步骤勾选后保存。
          </p>
        ) : (
          <ItemGroup>
            {items.map((capability) => {
              const status = capabilityStatusMeta(capability.expiresAt);
              const name = capabilityHumanName(capability.capability);
              const isCatalogItem = capabilityBySlug(capability.capability) !== undefined;
              return (
                <Item
                  role="listitem"
                  key={capability.capability}
                  variant="outline"
                  size="sm"
                  title={`技术标识 ${capability.capability}`}
                >
                  <ItemContent>
                    <ItemTitle className={cn(!isCatalogItem && "font-mono break-all")}>
                      {name}
                      {isCatalogItem ? null : (
                        <Badge variant="outline" className="text-muted-foreground">
                          目录外能力
                        </Badge>
                      )}
                    </ItemTitle>
                    <ItemDescription>
                      来源：{sourceLabel(capability.source)}
                      {capability.expiresAt
                        ? ` · 有效至 ${formatDateTime(capability.expiresAt)}`
                        : " · 永久有效"}
                    </ItemDescription>
                  </ItemContent>
                  <StatusBadge
                    tone={status.tone}
                    label={status.label}
                    description={status.description}
                  />
                  <ItemActions>
                    <Button
                      variant="ghost"
                      size="icon-sm"
                      aria-label={`回收 ${name}`}
                      disabled={disabled}
                      onClick={() => onRevoke(capability)}
                      className="max-md:size-11 pointer-coarse:size-11"
                    >
                      <Trash2Icon aria-hidden />
                    </Button>
                  </ItemActions>
                </Item>
              );
            })}
          </ItemGroup>
        )}
      </CardContent>
    </Card>
  );
}
