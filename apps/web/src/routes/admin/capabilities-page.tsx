// FDE2E Hive web —— 管理组 · 能力分配（design §2.3 /capabilities、§5；spec console-ux）
//
// 组合层：PageHeader + 官方 Card/Item/Checkbox/Select/Field 族 + TanStack Query 接线。
// 契约：GET/POST /api/admin/accounts/:id/capabilities、PUT（整套替换）、
//   DELETE .../capabilities/:capability；支持从账户列表行操作带 ?accountId= 直达。
// 纪律：能力清单加载失败时禁用「整套保存」（空集合 PUT 会回收全部直接能力，design §2.3）。
import { useEffect, useMemo, useRef, useState } from "react";
import { format } from "date-fns";
import { SaveIcon, SearchIcon, SparklesIcon, Trash2Icon, TriangleAlertIcon } from "lucide-react";
import { Link, useSearchParams } from "react-router";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { ErrorState } from "@/components/blocks/error-state";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
  FieldLegend,
  FieldSet,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupInput,
} from "@/components/ui/input-group";
import { Item, ItemActions, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { RadioGroup, RadioGroupItem } from "@/components/ui/radio-group";
import { Spinner } from "@/components/ui/spinner";
import type { AdminAccount, Capability } from "@/lib/api";
import { capabilityLabelInfo } from "@/lib/capability-labels";
import { errorMessage } from "@/lib/errors";
import {
  useAdminAccounts,
  useAdminCapabilities,
  useAdminGrantCapability,
  useAdminPutCapabilities,
  useAdminRevokeCapability,
  useDebouncedValue,
} from "@/lib/hooks";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

const CAPABILITY_PATTERN = /^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$/;

const SOURCE_LABEL: Record<string, string> = {
  invite: "邀请码",
  plan: "套餐",
  manual: "手动分配",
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
        description="为账户授予、回收功能能力；能力决定账户可使用的功能范围。"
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
                <SearchIcon />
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
              <Spinner /> 加载账户…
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
                  在上方搜索并点选账户后，这里会显示能力清单、当前生效能力与保存入口。整套保存以「勾选集」为准：未勾选的直接能力会被回收，保存前会给出变更摘要。
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          </CardContent>
        </Card>
      ) : (
        <>
          <CapabilityListCard accountId={accountId} onRevoke={setRevokeTarget} />
          <EffectiveCapabilitiesCard accountId={accountId} />
          <BulkCapabilitiesCard
            accountId={accountId}
            accountLabel={selectedLabel ?? accountId}
            key={`bulk-${accountId}`}
          />
          <GrantCapabilityCard accountId={accountId} key={`grant-${accountId}`} />
        </>
      )}

      {/* 回收能力：可逆（重授即可）→ 一句话确认，无需键入（design §3.1）。 */}
      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="回收能力？"
        description={<>将从该账户移除「{revokeTarget?.capability}」，立即生效；可重新授予。</>}
        confirmLabel="回收能力"
        pending={revoke.isPending}
        onConfirm={() => {
          if (!revokeTarget || !accountId) return;
          revoke.mutate(
            { accountId, capability: revokeTarget.capability },
            {
              onSuccess: () => {
                toast.success(`已回收 ${revokeTarget.capability}`);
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

/** 直接能力清单（逐项回收入口）。 */
function CapabilityListCard({
  accountId,
  onRevoke,
}: {
  accountId: string;
  onRevoke: (capability: Capability) => void;
}) {
  const query = useAdminCapabilities(accountId);
  const items = query.data?.items ?? [];
  return (
    <Card>
      <CardHeader>
        <CardTitle>能力清单</CardTitle>
        <CardDescription>直接授予该账户的能力（含已过期项）；来源与有效期随行展示。</CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {query.isPending ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
            <Spinner /> 加载能力清单…
          </div>
        ) : query.isError ? (
          <ErrorState
            title="能力清单暂时无法加载"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : items.length === 0 ? (
          <p className="text-sm text-muted-foreground">
            该账户暂无直接能力；可在下方「整套保存」中勾选，或添加自定义能力。
          </p>
        ) : (
          <ItemGroup>
            {items.map((capability) => {
              const status = capabilityStatusMeta(capability.expiresAt);
              const info = capabilityLabelInfo(capability.capability);
              return (
                <Item
                  role="listitem"
                  key={capability.capability}
                  variant="outline"
                  size="sm"
                  title={
                    info.known
                      ? `${info.label} · 技术标识 ${capability.capability}`
                      : `未知能力 ${capability.capability}`
                  }
                >
                  <ItemContent>
                    <ItemTitle className={cn(!info.known && "font-mono break-all")}>
                      {info.label}
                      {info.known ? null : (
                        <Badge variant="outline" className="text-muted-foreground">
                          未知能力
                        </Badge>
                      )}
                    </ItemTitle>
                    <ItemDescription>
                      来源：{sourceLabel(capability.source)}
                      {capability.expiresAt
                        ? ` · 有效至 ${format(new Date(capability.expiresAt), "yyyy-MM-dd HH:mm")}`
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
                      aria-label={`回收 ${capability.capability}`}
                      onClick={() => onRevoke(capability)}
                    >
                      <Trash2Icon />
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

function EffectiveCapabilitiesCard({ accountId }: { accountId: string }) {
  const query = useAdminCapabilities(accountId);
  const effective = query.data?.effective ?? [];
  return (
    <Card>
      <CardHeader>
        <CardTitle>当前生效能力</CardTitle>
        <CardDescription>子账号会继承其父账号的能力；同名能力以该账户自身设置为准。</CardDescription>
      </CardHeader>
      <CardContent>
        {query.isPending ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
            <Spinner /> 加载生效能力…
          </div>
        ) : query.isError ? (
          <ErrorState
            title="生效能力暂时无法加载"
            message={errorMessage(query.error)}
            onRetry={() => void query.refetch()}
          />
        ) : effective.length === 0 ? (
          <p className="text-sm text-muted-foreground">该账户当前没有生效能力。</p>
        ) : (
          <div className="flex flex-wrap gap-1.5">
            {effective.map((capability) => {
              const inherited = capability.inheritedFromParent === true;
              const meta = toneFor("capability", inherited ? "inherited" : "granted");
              const info = capabilityLabelInfo(capability.capability);
              return (
                <StatusBadge
                  key={capability.capability}
                  tone={meta.tone}
                  description={
                    info.known
                      ? `${meta.description} · 技术标识 ${capability.capability}`
                      : `未知能力 ${capability.capability}`
                  }
                  className={cn("gap-1", !info.known && "font-mono")}
                  label={
                    <>
                      {info.label}
                      {info.known ? null : <span className="font-sans">未知能力</span>}
                      {inherited ? <span className="font-sans">继承</span> : null}
                    </>
                  }
                />
              );
            })}
          </div>
        )}
      </CardContent>
    </Card>
  );
}

/**
 * 整套保存（PUT 语义）：勾选集合＝直接能力全集；未勾选会被回收。
 * 已勾选的既有能力保留原有效期（避免整套保存意外清掉到期时间）。
 */
function BulkCapabilitiesCard({
  accountId,
  accountLabel,
}: {
  accountId: string;
  accountLabel: string;
}) {
  const query = useAdminCapabilities(accountId);
  const put = useAdminPutCapabilities();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [custom, setCustom] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [confirmOpen, setConfirmOpen] = useState(false);

  const ownItems = useMemo(() => query.data?.items ?? [], [query.data]);
  const effectiveItems = useMemo(() => query.data?.effective ?? [], [query.data]);

  useEffect(() => {
    setSelected(new Set(ownItems.map((item) => item.capability)));
  }, [accountId, ownItems]);

  const names = useMemo(
    () => [...new Set([...ownItems, ...effectiveItems].map((item) => item.capability))].sort(),
    [ownItems, effectiveItems],
  );

  /* 变更摘要（保存前确认与页内提示共用）：勾选集 vs 当前直接能力。 */
  const ownNames = useMemo(() => new Set(ownItems.map((item) => item.capability)), [ownItems]);
  const added = useMemo(
    () => [...selected].filter((capability) => !ownNames.has(capability)).sort(),
    [selected, ownNames],
  );
  const removed = useMemo(
    () => [...ownNames].filter((capability) => !selected.has(capability)).sort(),
    [selected, ownNames],
  );
  const changed = added.length + removed.length > 0;

  const toggle = (capability: string, checked: boolean) => {
    setSelected((previous) => {
      const next = new Set(previous);
      if (checked) next.add(capability);
      else next.delete(capability);
      return next;
    });
  };

  const addCustom = () => {
    const normalized = custom.trim();
    if (!CAPABILITY_PATTERN.test(normalized)) {
      setFieldError("能力名不合法（小写字母开头，可含 . _ -）");
      return;
    }
    setFieldError(null);
    setSelected((previous) => new Set(previous).add(normalized));
    setCustom("");
  };

  /* 打开确认而非直接保存：整套保存带回收语义，必须先展示变更摘要。 */
  const requestSave = () => {
    if (!query.data || !changed) return;
    setConfirmOpen(true);
  };

  const commitSave = () => {
    // 能力清单未加载成功时禁止整套保存：空集合 PUT 会回收全部直接能力（危险操作）
    if (!query.data) return;
    const expiryByCapability = new Map(
      ownItems
        .filter((item) => item.expiresAt)
        .map((item) => [item.capability, item.expiresAt as string]),
    );
    const grants = [...selected].sort().map((capability) => ({
      capability,
      expiresAt: expiryByCapability.get(capability),
    }));
    put.mutate(
      { accountId, grants },
      {
        onSuccess: () => {
          setConfirmOpen(false);
          toast.success(`已保存 ${grants.length} 项能力`);
        },
        onError: (error) => {
          setConfirmOpen(false);
          toast.error(errorMessage(error));
        },
      },
    );
  };

  return (
    <>
      <Card>
        <CardHeader>
          <CardTitle>整套保存</CardTitle>
          <CardDescription>
            勾选＝该账户的直接能力全集；未勾选的能力会被回收，已勾选项保留原有效期。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {query.isPending ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground" role="status">
            <Spinner /> 加载能力…
          </div>
        ) : query.isError ? (
          <ErrorState
            title="能力清单暂时无法加载"
            message="为避免误清空能力，整套保存已禁用。"
            onRetry={() => void query.refetch()}
          />
        ) : names.length === 0 ? (
          <p className="text-sm text-muted-foreground">暂无能力，可在下方添加自定义能力。</p>
        ) : (
          <div className="grid gap-2 sm:grid-cols-2">
            {names.map((capability) => {
              const inherited = effectiveItems.some(
                (item) => item.capability === capability && item.inheritedFromParent,
              );
              const inheritedMeta = toneFor("capability", "inherited");
              return (
                <label
                  key={capability}
                  className="flex items-center gap-2 rounded-md border px-3 py-2 text-sm"
                >
                  <Checkbox
                    checked={selected.has(capability)}
                    onCheckedChange={(checked) => toggle(capability, checked === true)}
                  />
                  <span className="font-mono">{capability}</span>
                  {inherited && (
                    <StatusBadge
                      className="ml-auto"
                      tone={inheritedMeta.tone}
                      label={inheritedMeta.label}
                      description={inheritedMeta.description}
                    />
                  )}
                </label>
              );
            })}
          </div>
        )}

        <div className="flex flex-col gap-2 sm:flex-row sm:items-end">
          <Field data-invalid={fieldError ? true : undefined} className="flex-1">
            <FieldLabel htmlFor="bulk-capability">添加自定义能力</FieldLabel>
            <Input
              id="bulk-capability"
              className="font-mono"
              placeholder="例如 chat.basic"
              value={custom}
              aria-invalid={fieldError ? true : undefined}
              onChange={(event) => setCustom(event.target.value)}
            />
            <FieldError>{fieldError}</FieldError>
          </Field>
          <Button variant="outline" onClick={addCustom}>
            加入清单
          </Button>
        </div>

        {removed.length > 0 ? (
          <Alert variant="destructive">
            <TriangleAlertIcon />
            <AlertTitle>将回收 {removed.length} 项直接能力</AlertTitle>
            <AlertDescription>
              {removed.join("、")}——未勾选即回收，保存前会再次确认；继承能力不受影响。
            </AlertDescription>
          </Alert>
        ) : null}

        <div className="flex flex-wrap items-center gap-2">
          <Button
            onClick={requestSave}
            disabled={!query.data || put.isPending || !changed}
          >
            {put.isPending ? <Spinner data-icon="inline-start" /> : <SaveIcon data-icon="inline-start" />}
            保存（{selected.size} 项）
          </Button>
          <span className="text-xs text-muted-foreground">
            {!query.data
              ? "能力清单未加载，保存已禁用。"
              : !changed
                ? "勾选与当前直接能力一致，暂无变更。"
                : `将新增 ${added.length} 项、回收 ${removed.length} 项；保存前会确认。`}
          </span>
        </div>
      </CardContent>
      </Card>

      <ConfirmDestructive
        open={confirmOpen}
        onOpenChange={setConfirmOpen}
        title="保存能力变更？"
        description={
          <>
            <span className="block">
              账户「{accountLabel}」的直接能力将变为 {selected.size} 项。
            </span>
            <span className="block">
              新增 {added.length} 项
              {added.length > 0 ? `：${added.join("、")}` : "。"}
            </span>
            <span className="block">
              回收 {removed.length} 项
              {removed.length > 0 ? `：${removed.join("、")}` : "。"}
            </span>
            <span className="block font-medium text-foreground">
              未勾选的直接能力会立即回收；继承能力不受影响，回收后可重新授予恢复。
            </span>
          </>
        }
        confirmLabel={removed.length > 0 ? `回收 ${removed.length} 项并保存` : "保存变更"}
        pending={put.isPending}
        onConfirm={commitSave}
      />
    </>
  );
}

function GrantCapabilityCard({ accountId }: { accountId: string }) {
  const grant = useAdminGrantCapability();
  const [capability, setCapability] = useState("");
  const [expiresAt, setExpiresAt] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);

  const onGrant = () => {
    const normalized = capability.trim();
    if (!CAPABILITY_PATTERN.test(normalized)) {
      setFieldError("能力名不合法（小写字母开头，可含 . _ -）");
      return;
    }
    setFieldError(null);
    grant.mutate(
      {
        accountId,
        capability: normalized,
        expiresAt: expiresAt ? new Date(expiresAt).toISOString() : undefined,
      },
      {
        onSuccess: () => {
          toast.success(`已授予 ${normalized}`);
          setCapability("");
          setExpiresAt("");
        },
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle>授予能力</CardTitle>
        <CardDescription>已存在的同名能力将被覆盖更新。</CardDescription>
      </CardHeader>
      <CardContent>
        <FieldGroup className="grid gap-4 sm:grid-cols-2">
          <Field data-invalid={fieldError ? true : undefined}>
            <FieldLabel htmlFor="grant-capability">能力名</FieldLabel>
            <Input
              id="grant-capability"
              className="font-mono"
              placeholder="例如 chat.basic"
              value={capability}
              aria-invalid={fieldError ? true : undefined}
              onChange={(event) => setCapability(event.target.value)}
            />
            <FieldError>{fieldError}</FieldError>
          </Field>
          <Field>
            <FieldLabel htmlFor="grant-expires">有效期（可选）</FieldLabel>
            <Input
              id="grant-expires"
              type="datetime-local"
              lang="zh-CN"
              value={expiresAt}
              onChange={(event) => setExpiresAt(event.target.value)}
            />
            <FieldDescription>留空表示永久有效</FieldDescription>
          </Field>
        </FieldGroup>
        <div className="mt-4 flex items-center gap-2">
          <Button onClick={onGrant} disabled={grant.isPending || !capability.trim()}>
            {grant.isPending ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <SparklesIcon data-icon="inline-start" />
            )}
            授予能力
          </Button>
          <Button variant="link" className="ml-auto" render={<Link to="/users" />} nativeButton={false}>
            去账户管理
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}
