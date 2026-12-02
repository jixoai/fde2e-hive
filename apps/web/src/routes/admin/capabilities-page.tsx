// FDE2E Hive web —— 管理组 · 能力分配（design §2.3 /capabilities、§5；spec console-ux）
//
// 组合层：PageHeader + 官方 Card/Item/Field 族 + TanStack Query 接线；
// 分配面 = 共享 `PermissionPicker`（variant="page"），不再手写能力 slug。
// 契约：GET/POST /api/admin/accounts/:id/capabilities、PUT（整套替换）、
//   DELETE .../capabilities/:capability；支持从账户列表行操作带 ?accountId= 直达。
// 纪律：能力清单加载失败时**不渲染选择器**（空集合 PUT 会回收全部直接能力，design §2.3）。
import { useEffect, useMemo, useRef, useState, type RefObject } from "react";
import { CalendarClockIcon, SearchIcon, SparklesIcon, Trash2Icon } from "lucide-react";
import { useSearchParams } from "react-router";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { PermissionPicker } from "@/components/blocks/permission-picker";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemDescription,
  ItemGroup,
  ItemTitle,
} from "@/components/ui/item";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import type { AdminAccount, Capability } from "@/lib/api";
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
  useAdminAccounts,
  useAdminCapabilities,
  useAdminPutCapabilities,
  useAdminRevokeCapability,
  useDebouncedValue,
} from "@/lib/hooks";
import { roleLabel } from "@/lib/labels";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

const SOURCE_LABEL: Record<string, string> = {
  invite: "邀请注册",
  plan: "套餐",
  manual: "手动分配",
  parent: "父账号继承",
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

export function AdminCapabilitiesPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const accountId = searchParams.get("accountId");
  const [search, setSearch] = useState("");
  const debouncedSearch = useDebouncedValue(search, 400);

  const accountsQuery = useAdminAccounts({ page: 1, pageSize: 50, search: debouncedSearch });
  const accounts = useMemo(() => accountsQuery.data?.items ?? [], [accountsQuery.data]);
  const found = accounts.find((account) => account.id === accountId) ?? null;
  /* 搜索会过滤列表：选中的账户被过滤掉时保留上次解析出的身份，避免「正在管理」丢失名称。 */
  const selectedRef = useRef<AdminAccount | null>(null);
  if (found) selectedRef.current = found;
  const selected = found ?? selectedRef.current;
  const selectedLabel = selected
    ? `${selected.username ?? selected.id}（${selected.displayName}）`
    : accountId
      ? "已选账户"
      : null;

  const selectAccount = (id: string) => {
    setSearchParams({ accountId: id }, { replace: true });
  };

  const [revokeTarget, setRevokeTarget] = useState<Capability | null>(null);
  const revoke = useAdminRevokeCapability();

  return (
    <>
      <PageHeader
        title="能力分配"
        description="为账户授予、回收功能能力；继承项由父账号决定。整套保存以勾选集为准，破坏性变更需二次确认。"
      />

      <Card>
        <CardHeader>
          <CardTitle>选择账户</CardTitle>
          <CardDescription>搜索后点选一个账户；选中即开始管理，页面下方显示其能力。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {accountsQuery.isError && (
            <Alert variant="destructive">
              <AlertTitle>账户暂时无法加载</AlertTitle>
              <AlertDescription>
                {errorMessage(accountsQuery.error)}
                <Button
                  variant="outline"
                  size="sm"
                  className="ml-2"
                  onClick={() => void accountsQuery.refetch()}
                >
                  重试
                </Button>
              </AlertDescription>
            </Alert>
          )}
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
            <InputGroup className="sm:max-w-xs">
              <InputGroupAddon>
                <SearchIcon aria-hidden />
              </InputGroupAddon>
              <InputGroupInput
                placeholder="搜索用户名 / 显示名 / 邮箱"
                aria-label="搜索账户"
                value={search}
                onChange={(event) => setSearch(event.target.value)}
              />
            </InputGroup>
            {accountId ? (
              <div className="flex flex-wrap items-center gap-2 text-sm text-muted-foreground">
                <span>正在管理：</span>
                <span className="font-medium text-foreground">{selectedLabel}</span>
                <Button
                  variant="ghost"
                  size="sm"
                  onClick={() => setSearchParams({}, { replace: true })}
                >
                  取消选择
                </Button>
              </div>
            ) : (
              <span className="text-sm text-muted-foreground">尚未选择账户</span>
            )}
          </div>

          {accountsQuery.isPending ? (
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
                onValueChange={selectAccount}
                className="max-h-64 gap-1 overflow-y-auto rounded-md border p-1"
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

      {!accountId ? (
        /* 未选账户：全页只保留**一处**空态，说明「选谁 → 做什么 → 保存后果」。 */
        <Card>
          <CardContent>
            <Empty className="border border-dashed">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <SparklesIcon />
                </EmptyMedia>
                <EmptyTitle>先选择一个账户</EmptyTitle>
                <EmptyDescription>
                  在上方搜索并点选账户后，这里会显示能力目录、继承关系与保存入口。整套保存以「勾选集」为准：未勾选的直接能力会被回收，保存前会给出变更摘要。
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          </CardContent>
        </Card>
      ) : (
        <CapabilityWorkspace
          key={accountId}
          accountId={accountId}
          account={selected}
          onRevoke={setRevokeTarget}
        />
      )}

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
        pending={revoke.isPending}
        onConfirm={() => {
          if (!revokeTarget || !accountId) return;
          const name = capabilityHumanName(revokeTarget.capability);
          revoke.mutate(
            { accountId, capability: revokeTarget.capability },
            {
              onSuccess: () => {
                toast.success(`已回收「${name}」`);
                setRevokeTarget(null);
              },
              onError: (error) => toast.error(errorMessage(error)),
            },
          );
        }}
      />
    </>
  );
}

/** 能力分配工作区：加载 / 失败 / 就绪三态（未选账户的空态由页面承担）。 */
function CapabilityWorkspace({
  accountId,
  account,
  onRevoke,
}: {
  accountId: string;
  account: AdminAccount | null;
  onRevoke: (capability: Capability) => void;
}) {
  const query = useAdminCapabilities(accountId);
  const model = useMemo(
    () => (query.data ? buildCapabilityPickerModel(query.data) : null),
    [query.data],
  );

  if (query.isPending) return <CapabilitiesSkeleton />;

  if (query.isError || !model) {
    return (
      <Card size="sm">
        <CardContent>
          <ErrorState
            title="能力清单暂时无法加载"
            message={query.isError ? errorMessage(query.error) : "服务端返回了空响应。"}
            hint="为避免误清空能力，保存入口已隐藏；可重试后再分配。"
            onRetry={() => void query.refetch()}
          />
        </CardContent>
      </Card>
    );
  }

  return (
    <CapabilityEditor
      key={accountId}
      accountId={accountId}
      account={account}
      model={model}
      directItems={query.data?.items ?? []}
      onRevoke={onRevoke}
    />
  );
}

/** 加载骨架：与选择器 page 形态同构（左主体 / 中目录 / 右摘要），避免布局跳动。 */
function CapabilitiesSkeleton() {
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

/**
 * 选择器接线：`value` 只含可调整项（直接授予且未过期），继承项由 items 的 state 表达；
 * 保存时继承项天然不提交，既有项保留原有效期（见 `buildGrantPayload`）。
 */
function CapabilityEditor({
  accountId,
  account,
  model,
  directItems,
  onRevoke,
}: {
  accountId: string;
  account: AdminAccount | null;
  model: CapabilityPickerModel;
  directItems: readonly Capability[];
  onRevoke: (capability: Capability) => void;
}) {
  const put = useAdminPutCapabilities();
  const [selected, setSelected] = useState<string[]>(() => [...model.value]);
  const [pendingDestructive, setPendingDestructive] = useState<{
    next: string[];
    removals: ReturnType<typeof findDangerRemovals>;
  } | null>(null);
  const headingRef = useRef<HTMLHeadingElement>(null);

  /* 切换主体后把焦点放到主体标题（读屏先听到「在为谁分配」，键盘用户不被留在旧位置）。 */
  useEffect(() => {
    headingRef.current?.focus({ preventScroll: true });
  }, [accountId]);

  const commit = (next: readonly string[]) => {
    const grants = buildGrantPayload(next, directItems);
    put.mutate(
      { accountId, grants },
      {
        onSuccess: () => toast.success(`已保存 ${grants.length} 项能力`),
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  /* 危险项被移除才升级为二次确认；只是保留既有危险项不打扰。返回 false 阻止立即保存。 */
  const handleConfirmDestructive = () => {
    const removals = findDangerRemovals(model.items, model.baseline, selected);
    if (removals.length === 0) return true;
    setPendingDestructive({ next: [...selected], removals });
    return false;
  };

  const removalNames = pendingDestructive?.removals.map((item) => item.name).join("、") ?? "";

  return (
    <div className="flex flex-col gap-3">
      <PermissionPicker
        key={accountId}
        idPrefix={`capability-picker-${accountId}`}
        variant="page"
        items={model.items}
        value={selected}
        onChange={setSelected}
        baseline={model.baseline}
        savedCount={model.baseline.length}
        groupNames={PICKER_GROUP_NAMES}
        title="能力目录"
        description="勾选＝该账户的直接能力全集：未勾选的直接能力会被回收。继承项由父账号决定，不可在此调整。"
        header={
          <SubjectPanel
            account={account}
            accountId={accountId}
            model={model}
            headingRef={headingRef}
          />
        }
        summaryMeta={
          <span className="flex items-start gap-1">
            <CalendarClockIcon className="mt-px shrink-0" aria-hidden />
            <span>
              有效期随能力保留：新授予为永久有效，已有能力保留原到期时间；已过期项请在下方「直接能力明细」中回收。
            </span>
          </span>
        }
        /* 右栏加宽到 320px（默认 22rem=292px 会把「已选 3 / 22」「危险 · 破坏性 0」挤成两行，
           视觉契约 X4）；数字加 nowrap，单位不拆行。 */
        summaryClassName="xl:w-80"
        onSave={commit}
        onConfirmDestructive={handleConfirmDestructive}
        saving={put.isPending}
      />

      {put.isError ? (
        <ErrorState
          title="保存失败"
          message={errorMessage(put.error)}
          hint="勾选与变更未丢失，可直接重试；若持续失败请联系管理员。"
          onRetry={() => commit(selected)}
          retryLabel="重试保存"
        />
      ) : null}

      <DirectCapabilityCard items={directItems} inheritedCount={model.inheritedCount} onRevoke={onRevoke} />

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
        pending={put.isPending}
        onConfirm={() => {
          if (!pendingDestructive) return;
          const next = pendingDestructive.next;
          setPendingDestructive(null);
          commit(next);
        }}
      />
    </div>
  );
}

/** 主体信息面板（选择器 page 形态左栏）：身份 / 类型 / 继承 / 语义提示。 */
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
          {isSub ? "子账号" : "个人账号"}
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
            <dt className="shrink-0 text-muted-foreground">父账号</dt>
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
        继承项由父账号决定，不可在此移除；释放、吊销类能力保存后立即生效且不可撤销。
      </p>
    </Card>
  );
}

/**
 * 直接能力明细（审计面）：来源、有效期与单项回收入口。
 * 分配与整套保存都在上方选择器里，这里只回答「现在直接给了什么、什么时候到期」。
 */
function DirectCapabilityCard({
  items,
  inheritedCount,
  onRevoke,
}: {
  items: readonly Capability[];
  inheritedCount: number;
  onRevoke: (capability: Capability) => void;
}) {
  return (
    <Card>
      <CardHeader>
        <CardTitle>直接能力明细</CardTitle>
        <CardDescription>
          直接授予该账户的能力（含已过期项）；来源与有效期随行展示，回收后立即生效、可重新授予。
          {inheritedCount > 0 ? `另有 ${inheritedCount} 项继承能力，由父账号决定。` : null}
        </CardDescription>
      </CardHeader>
      <CardContent>
        {items.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            该账户暂无直接授予的能力；在上方目录勾选后点「保存变更」即可授予。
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
                      onClick={() => onRevoke(capability)}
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
