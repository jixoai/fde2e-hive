// FDE2E Hive web —— 管理台 · 功能分配（按账户 grant/revoke；T5.4）
//
// 组合层：官方 Card/Item/Select/Alert/Field 族 + TanStack Query 接线。
// 契约：GET/POST /api/admin/accounts/:id/capabilities、DELETE .../:capability；
//   支持从账户列表行操作带 ?accountId= 直达（accounts 页「管理能力」）。
import { useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import { SaveIcon, SparklesIcon, Trash2Icon } from "lucide-react";
import { Link, useSearchParams } from "react-router";
import { toast } from "sonner";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Empty, EmptyDescription, EmptyHeader, EmptyMedia, EmptyTitle } from "@/components/ui/empty";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Spinner } from "@/components/ui/spinner";
import type { Capability } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useAdminAccounts,
  useAdminCapabilities,
  useAdminGrantCapability,
  useAdminPutCapabilities,
  useAdminRevokeCapability,
  useDebouncedValue,
} from "@/lib/hooks";

const CAPABILITY_PATTERN = /^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$/;

export function AdminCapabilitiesPage() {
  const [searchParams, setSearchParams] = useSearchParams();
  const accountId = searchParams.get("accountId");
  const [search, setSearch] = useState("");
  const debouncedSearch = useDebouncedValue(search, 400);

  const accountsQuery = useAdminAccounts({ page: 1, pageSize: 20, search: debouncedSearch });
  const accounts = useMemo(() => accountsQuery.data?.items ?? [], [accountsQuery.data]);
  const selected = accounts.find((account) => account.id === accountId);

  const capabilitiesQuery = useAdminCapabilities(accountId);
  const [revokeTarget, setRevokeTarget] = useState<Capability | null>(null);

  return (
    <div className="flex flex-col gap-4">
      <div>
        <h1 className="cn-font-heading text-lg font-semibold">功能分配</h1>
        <p className="text-sm text-muted-foreground">
          为账户授予或回收功能能力；价格与套餐永不出现在这里（客观计量，计价在合同侧）。
        </p>
      </div>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">选择账户</CardTitle>
          <CardDescription>可按用户名 / 显示名 / 邮箱搜索。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {accountsQuery.isError && (
            <Alert variant="destructive">
              <AlertTitle>账户加载失败</AlertTitle>
              <AlertDescription>{errorMessage(accountsQuery.error)}</AlertDescription>
            </Alert>
          )}
          <div className="flex flex-col gap-3 sm:flex-row sm:items-center">
            <Input
              className="sm:max-w-xs"
              placeholder="搜索账户"
              value={search}
              onChange={(event) => setSearch(event.target.value)}
            />
            <Select
              value={accountId ?? ""}
              onValueChange={(value) => setSearchParams({ accountId: String(value) }, { replace: true })}
              items={accounts.map((account) => ({
                label: `${account.username}（${account.displayName}）`,
                value: account.id,
              }))}
            >
              <SelectTrigger className="w-full sm:w-72" aria-label="选择账户">
                <SelectValue placeholder={accountId ? "已选账户" : "选择账户"} />
              </SelectTrigger>
              <SelectContent>
                <SelectGroup>
                  {accounts.length === 0 ? (
                    <div className="px-2 py-1.5 text-sm text-muted-foreground">无匹配账户</div>
                  ) : (
                    accounts.map((account) => (
                      <SelectItem key={account.id} value={account.id}>
                        {account.username}（{account.displayName}）
                      </SelectItem>
                    ))
                  )}
                </SelectGroup>
              </SelectContent>
            </Select>
          </div>
          {accountId && (
            <p className="text-sm text-muted-foreground">
              正在管理：
              <span className="font-medium text-foreground">
                {selected ? `${selected.username}（${selected.displayName}）` : accountId}
              </span>
            </p>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">能力清单</CardTitle>
          <CardDescription>含已过期项；来源与有效期随行展示。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {!accountId ? (
            <Empty className="border border-dashed">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <SparklesIcon />
                </EmptyMedia>
                <EmptyTitle>先选择一个账户</EmptyTitle>
                <EmptyDescription>在上方搜索并选择账户后，这里显示其能力清单。</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : capabilitiesQuery.isPending ? (
            <div className="flex items-center gap-2 text-sm text-muted-foreground">
              <Spinner /> 加载能力清单…
            </div>
          ) : capabilitiesQuery.isError ? (
            <Alert variant="destructive">
              <AlertTitle>能力清单加载失败</AlertTitle>
              <AlertDescription>
                {errorMessage(capabilitiesQuery.error)}
                <Button
                  variant="outline"
                  size="sm"
                  className="ml-2"
                  onClick={() => void capabilitiesQuery.refetch()}
                >
                  重试
                </Button>
              </AlertDescription>
            </Alert>
          ) : (capabilitiesQuery.data?.items.length ?? 0) === 0 ? (
            <Empty className="border border-dashed">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <SparklesIcon />
                </EmptyMedia>
                <EmptyTitle>该账户暂无能力</EmptyTitle>
                <EmptyDescription>使用下方表单授予第一项能力。</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <ItemGroup>
              {capabilitiesQuery.data?.items.map((capability) => (
                <Item key={capability.capability} variant="outline" size="sm">
                  <ItemContent>
                    <ItemTitle className="font-mono">{capability.capability}</ItemTitle>
                    <ItemDescription>
                      来源：
                      {capability.source === "invite"
                        ? "邀请码"
                        : capability.source === "plan"
                          ? "套餐"
                          : "手动分配"}
                      {capability.expiresAt
                        ? ` · 有效至 ${format(new Date(capability.expiresAt), "yyyy-MM-dd HH:mm")}`
                        : " · 永久有效"}
                    </ItemDescription>
                  </ItemContent>
                  <Badge variant="outline">
                    {capability.expiresAt &&
                    new Date(capability.expiresAt).getTime() < Date.now()
                      ? "已过期"
                      : "生效中"}
                  </Badge>
                  <Button
                    variant="ghost"
                    size="icon-sm"
                    aria-label={`回收 ${capability.capability}`}
                    onClick={() => setRevokeTarget(capability)}
                  >
                    <Trash2Icon />
                  </Button>
                </Item>
              ))}
            </ItemGroup>
          )}
        </CardContent>
      </Card>

      <EffectiveCapabilitiesCard accountId={accountId} />

      <BulkCapabilitiesCard accountId={accountId} key={accountId ?? "none"} />

      <GrantCapabilityCard accountId={accountId} key={accountId ?? "none"} />

      <RevokeCapabilityDialog
        accountId={accountId}
        target={revokeTarget}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
      />
    </div>
  );
}

function EffectiveCapabilitiesCard({ accountId }: { accountId: string | null }) {
  const query = useAdminCapabilities(accountId);
  const effective = query.data?.effective ?? [];
  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">有效能力（can(x)）</CardTitle>
        <CardDescription>
          子账号的有效能力＝父账号生效能力 ∪ 自身能力（同名以自身为准）；前端统一用
          <span className="mx-1 font-mono text-xs">can(cap)</span>
          判断，不区分账号类型。
        </CardDescription>
      </CardHeader>
      <CardContent>
        {!accountId ? (
          <p className="text-sm text-muted-foreground">先选择账户。</p>
        ) : query.isPending ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载有效能力…
          </div>
        ) : query.isError ? (
          <Alert variant="destructive">
            <AlertTitle>有效能力加载失败</AlertTitle>
            <AlertDescription>
              {errorMessage(query.error)}
              <Button variant="outline" size="sm" className="ml-2" onClick={() => void query.refetch()}>
                重试
              </Button>
            </AlertDescription>
          </Alert>
        ) : effective.length === 0 ? (
          <p className="text-sm text-muted-foreground">该账户当前没有生效能力。</p>
        ) : (
          <div className="flex flex-wrap gap-1.5">
            {effective.map((capability) => (
              <Badge key={capability.capability} variant="outline" className="gap-1 font-mono">
                {capability.capability}
                {capability.inheritedFromParent && (
                  <span className="font-sans text-[10px] text-muted-foreground">继承</span>
                )}
              </Badge>
            ))}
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
function BulkCapabilitiesCard({ accountId }: { accountId: string | null }) {
  const query = useAdminCapabilities(accountId);
  const put = useAdminPutCapabilities();
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [custom, setCustom] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);

  const ownItems = useMemo(() => query.data?.items ?? [], [query.data]);
  const effectiveItems = useMemo(() => query.data?.effective ?? [], [query.data]);

  useEffect(() => {
    setSelected(new Set(ownItems.map((item) => item.capability)));
  }, [accountId, ownItems]);

  const names = useMemo(
    () =>
      [...new Set([...ownItems, ...effectiveItems].map((item) => item.capability))].sort(),
    [ownItems, effectiveItems],
  );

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

  const save = () => {
    // 能力清单未加载成功时禁止整套保存：空集合 PUT 会回收全部直接能力（危险操作）
    if (!accountId || !query.data) return;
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
        onSuccess: () => toast.success(`已保存 ${grants.length} 项能力`),
        onError: (error) => toast.error(errorMessage(error)),
      },
    );
  };

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">整套保存</CardTitle>
        <CardDescription>
          勾选＝该账户的直接能力全集；未勾选的能力会被回收，已勾选项保留原有效期。
          继承自父账号的能力无需勾选也会继续生效。
        </CardDescription>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {!accountId ? (
          <p className="text-sm text-muted-foreground">先选择账户。</p>
        ) : query.isPending ? (
          <div className="flex items-center gap-2 text-sm text-muted-foreground">
            <Spinner /> 加载能力…
          </div>
        ) : query.isError ? (
          <Alert variant="destructive">
            <AlertTitle>能力清单加载失败</AlertTitle>
            <AlertDescription>
              为避免误清空能力，整套保存已禁用。
              <Button variant="outline" size="sm" className="ml-2" onClick={() => void query.refetch()}>
                重试
              </Button>
            </AlertDescription>
          </Alert>
        ) : names.length === 0 ? (
          <p className="text-sm text-muted-foreground">暂无能力，可在下方添加自定义能力。</p>
        ) : (
          <div className="grid gap-2 sm:grid-cols-2">
            {names.map((capability) => {
              const inherited = effectiveItems.some(
                (item) => item.capability === capability && item.inheritedFromParent,
              );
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
                    <Badge variant="outline" className="ml-auto text-[10px] text-muted-foreground">
                      继承
                    </Badge>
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

        <div className="flex items-center gap-2">
          <Button onClick={save} disabled={!accountId || !query.data || put.isPending}>
            {put.isPending && <Spinner />}
            <SaveIcon data-icon="inline-start" />
            保存（{selected.size} 项）
          </Button>
          <span className="text-xs text-muted-foreground">
            保存后未勾选的直接能力立即回收，继承能力不受影响。
          </span>
        </div>
      </CardContent>
    </Card>
  );
}

function GrantCapabilityCard({ accountId }: { accountId: string | null }) {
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
    if (!accountId) return;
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
        <CardTitle className="text-base">授予能力</CardTitle>
        <CardDescription>已存在的同名能力将被覆盖更新（来源＝手动分配）。</CardDescription>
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
          <Button onClick={onGrant} disabled={!accountId || grant.isPending}>
            {grant.isPending ? (
              <Spinner data-icon="inline-start" />
            ) : (
              <SparklesIcon data-icon="inline-start" />
            )}
            授予
          </Button>
          {!accountId && (
            <span className="text-sm text-muted-foreground">请先选择账户</span>
          )}
          <Button variant="link" className="ml-auto" render={<Link to="/admin/accounts" />} nativeButton={false}>
            去账户管理
          </Button>
        </div>
      </CardContent>
    </Card>
  );
}

function RevokeCapabilityDialog({
  accountId,
  target,
  onOpenChange,
}: {
  accountId: string | null;
  target: Capability | null;
  onOpenChange: (open: boolean) => void;
}) {
  const revoke = useAdminRevokeCapability();
  return (
    <AlertDialog open={target !== null} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogTitle>回收能力？</AlertDialogTitle>
          <AlertDialogDescription>
            将从该账户移除「{target?.capability}」，立即生效。
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>取消</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={revoke.isPending}
            onClick={() => {
              if (!target || !accountId) return;
              revoke.mutate(
                { accountId, capability: target.capability },
                {
                  onSuccess: () => {
                    toast.success("已回收");
                    onOpenChange(false);
                  },
                  onError: (error) => toast.error(errorMessage(error)),
                },
              );
            }}
          >
            {revoke.isPending && <Spinner data-icon="inline-start" />}
            确认回收
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
