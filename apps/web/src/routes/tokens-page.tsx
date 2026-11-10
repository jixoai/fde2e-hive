// FDE2E Hive web —— API 令牌（design §2.3 /tokens、§3.1 吊销键入确认、§6 对齐 Cloudflare 条）
//
// 形态：PageHeader + Toolbar（搜索 / 状态筛选 / 刷新）+ 官方 Table（行操作收敛为单一 `⋯`）。
// 创建：Dialog（名称 + 作用域多选 + 过期天数 ≤90）→ 一次性明文对话框（复制 + 妥善保存警示
// + `verify` 自测：用明文令牌直调 `/api/auth/me`，仅凭令牌、不带 cookie）。
// 吊销：ConfirmDestructive（键入令牌名）——不可逆，使用中请求立即 401。
//
// 数据契约：`GET /api/tokens` 一次返回本人全量令牌（后端无分页/all 参数），因此搜索与状态
// 筛选在**完整数据集**上做（真实筛选，不是假筛选）；作用域 `all` 是导航维度，令牌按账号隔离，
// 页面显式说明（不伪造全站令牌）。
import { useCallback, useEffect, useMemo, useRef, useState } from "react";
import { format } from "date-fns";
import {
  CopyIcon,
  KeyRoundIcon,
  PlusIcon,
  RefreshCcwIcon,
  SearchIcon,
  ShieldAlertIcon,
  ShieldCheckIcon,
  Trash2Icon,
  TriangleAlertIcon,
} from "lucide-react";
import { toast } from "sonner";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { RowActions } from "@/components/blocks/row-actions";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Checkbox } from "@/components/ui/checkbox";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import { DropdownMenuItem, DropdownMenuSeparator } from "@/components/ui/dropdown-menu";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  InputGroup,
  InputGroupAddon,
  InputGroupButton,
  InputGroupInput,
} from "@/components/ui/input-group";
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
import { Spinner } from "@/components/ui/spinner";
import {
  Table,
  TableBody,
  TableCaption,
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { useIsMobile } from "@/hooks/use-mobile";
import {
  api,
  ApiError,
  type ApiToken,
  type CreateTokenInput,
  type CreateTokenResponse,
} from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { useCreateToken, useRevokeToken, useTokens } from "@/lib/hooks";
import { useListQueryState } from "@/lib/list-params";
import { useScope } from "@/lib/scope";

const STATUS_VALUES = ["active", "expired"] as const;

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-muted";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-background group-hover:bg-row-hover";

/** scope 白名单（与后端 auth/tokenScopes.ts 一一对应；展示中文说明 + 技术标识）。 */
const SCOPE_OPTIONS: ReadonlyArray<{ value: string; label: string }> = [
  { value: "account:read", label: "读取账户信息" },
  { value: "domains:read", label: "读取域名" },
  { value: "domains:write", label: "管理域名" },
  { value: "tunnels:read", label: "读取通道" },
  { value: "tunnels:write", label: "管理通道" },
  { value: "turn:read", label: "领取 TURN 凭证" },
  { value: "tokens:read", label: "读取 API 令牌" },
  { value: "tokens:write", label: "管理 API 令牌" },
];

const DEFAULT_SCOPES = SCOPE_OPTIONS.map((option) => option.value);
const DEFAULT_EXPIRES_DAYS = 30;
const MAX_EXPIRES_DAYS = 90;

const statusLabel = {
  active: "生效中",
  expired: "已过期",
} as const;

type TokenStatus = keyof typeof statusLabel;

function tokenStatus(token: ApiToken, now: number): TokenStatus {
  if (token.expiresAt !== null) {
    const expires = new Date(token.expiresAt).getTime();
    if (Number.isFinite(expires) && expires <= now) return "expired";
  }
  return "active";
}

function formatTime(value: string): string {
  return format(new Date(value), "yyyy-MM-dd HH:mm");
}

async function copyText(text: string, label: string): Promise<void> {
  try {
    await navigator.clipboard.writeText(text);
    toast.success(label);
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

function StatusBadge({ status }: { status: TokenStatus }) {
  return status === "active" ? (
    <Badge variant="secondary">{statusLabel.active}</Badge>
  ) : (
    <Badge variant="outline" className="text-muted-foreground">
      {statusLabel.expired}
    </Badge>
  );
}

export function TokensPage() {
  const { scope } = useScope();
  const isMobile = useIsMobile();
  const list = useListQueryState({ basePath: "/tokens", statusValues: STATUS_VALUES, searchable: true });
  const query = useTokens();
  const [createOpen, setCreateOpen] = useState(false);
  const [created, setCreated] = useState<CreateTokenResponse | null>(null);
  const [revokeTarget, setRevokeTarget] = useState<ApiToken | null>(null);
  const revoke = useRevokeToken();

  const now = Date.now();
  const items = query.data?.items ?? [];
  const filtered = useMemo(() => {
    const needle = list.search.trim().toLowerCase();
    return items.filter((token) => {
      const status = tokenStatus(token, now);
      if (list.status !== "all" && status !== list.status) return false;
      if (!needle) return true;
      const haystack = `${token.name ?? ""} ${token.start ?? ""}`.toLowerCase();
      return haystack.includes(needle);
    });
  }, [items, list.search, list.status, now]);

  const isFiltered = list.search.trim().length > 0 || list.status !== "all";
  const forbidden = query.error instanceof ApiError && query.error.status === 403;

  /* 行操作＝**一个** `⋯` 菜单（design §3.2）；表格与 390 卡片共用同一份动作。 */
  const renderRowActions = useCallback(
    (token: ApiToken, size: "icon-sm" | "icon-lg" = "icon-sm") => (
      <RowActions label={`令牌 ${token.name ?? token.id} 的更多操作`} size={size}>
        {token.start ? (
          <>
            <DropdownMenuItem onClick={() => void copyText(token.start ?? "", "已复制令牌前缀")}>
              <CopyIcon />
              复制前缀
            </DropdownMenuItem>
            <DropdownMenuSeparator />
          </>
        ) : null}
        <DropdownMenuItem variant="destructive" onClick={() => setRevokeTarget(token)}>
          <Trash2Icon />
          吊销令牌
        </DropdownMenuItem>
      </RowActions>
    ),
    [],
  );

  /* 空态（表格整行与 390 卡片分支共用同一文案与动作）。 */
  const emptyView = (
    <EmptyState
      className="border-0"
      icon={<KeyRoundIcon />}
      title={isFiltered ? "没有匹配的令牌" : "还没有 API 令牌"}
      description={
        isFiltered
          ? "换个关键词，或清除筛选后重试。"
          : "令牌用于脚本/CI 免登录调用 Hive API；创建后明文仅显示一次。"
      }
      action={
        isFiltered ? (
          <Button
            variant="outline"
            onClick={() => {
              list.setSearchInput("");
              list.setStatus("all");
            }}
          >
            清除筛选
          </Button>
        ) : (
          <Button onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            创建令牌
          </Button>
        )
      }
    />
  );

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="API 令牌"
        description="用于脚本与 CI 免登录调用 Hive API；明文只在创建时显示一次，之后只能看到前缀。"
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            创建令牌
          </Button>
        }
      />

      <Toolbar>
        <InputGroup className="max-w-xs">
          <InputGroupAddon>
            <SearchIcon />
          </InputGroupAddon>
          <InputGroupInput
            placeholder="搜索名称或前缀"
            aria-label="搜索 API 令牌"
            value={list.searchInput}
            onChange={(event) => list.setSearchInput(event.target.value)}
          />
        </InputGroup>
        <Select
          value={list.status}
          onValueChange={(value) => list.setStatus(value as TokenStatus | "all")}
          items={[
            { label: "全部状态", value: "all" },
            { label: statusLabel.active, value: "active" },
            { label: statusLabel.expired, value: "expired" },
          ]}
        >
          <SelectTrigger className="w-36" aria-label="筛选令牌状态">
            <SelectValue placeholder="全部状态" />
          </SelectTrigger>
          <SelectContent>
            <SelectGroup>
              <SelectItem value="all">全部状态</SelectItem>
              <SelectItem value="active">{statusLabel.active}</SelectItem>
              <SelectItem value="expired">{statusLabel.expired}</SelectItem>
            </SelectGroup>
          </SelectContent>
        </Select>
        <Button
          variant="outline"
          className="ml-auto"
          onClick={() => void query.refetch()}
          disabled={query.isFetching}
        >
          {query.isFetching ? (
            <Spinner data-icon="inline-start" />
          ) : (
            <RefreshCcwIcon data-icon="inline-start" />
          )}
          刷新
        </Button>
      </Toolbar>

      {scope === "all" ? (
        <p className="text-xs text-muted-foreground">
          全站作用域下令牌列表仍只包含你的令牌——令牌按账号隔离，不存在跨账号令牌视图。
        </p>
      ) : null}

      {forbidden ? (
        <EmptyState
          icon={<ShieldAlertIcon />}
          title="需要相应权限"
          description="当前账号没有访问 API 令牌的权限，请联系管理员确认能力分配。"
          action={
            <Button render={<a href="/" />} nativeButton={false}>
              返回总览
            </Button>
          }
        />
      ) : query.isError ? (
        <ErrorState
          title="API 令牌暂时无法加载"
          message={errorMessage(query.error)}
          code={query.error instanceof ApiError ? query.error.code : null}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <>
          {isMobile ? (
            /* 390 断点：卡片列表（官方 Item 行；作用域/到期/最近使用一次看全）。 */
            query.isPending && items.length === 0 ? (
              <MobileCardSkeleton />
            ) : filtered.length === 0 ? (
              emptyView
            ) : (
              <MobileCardList>
                {filtered.map((token) => {
                  const status = tokenStatus(token, now);
                  return (
                    <Item role="listitem" key={token.id} variant="outline">
                      <ItemContent>
                        <ItemTitle>{token.name ?? "未命名令牌"}</ItemTitle>
                        <ItemDescription>
                          {token.start ? `${token.start}…` : "无前缀"}
                        </ItemDescription>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <StatusBadge status={status} />
                          <span className="text-xs text-muted-foreground">
                            {token.expiresAt ? `到期 ${formatTime(token.expiresAt)}` : "不过期"}
                          </span>
                        </div>
                        <div className="flex flex-wrap gap-1">
                          {token.scopes.length === 0 ? (
                            <span className="text-xs text-muted-foreground">无作用域</span>
                          ) : (
                            token.scopes.map((scopeValue) => (
                              <Badge key={scopeValue} variant="outline" className="font-mono">
                                {scopeValue}
                              </Badge>
                            ))
                          )}
                        </div>
                        <p className="text-xs text-muted-foreground">
                          创建 {formatTime(token.createdAt)} ·{" "}
                          {token.lastRequest
                            ? `最近使用 ${formatTime(token.lastRequest)}`
                            : "从未使用"}
                        </p>
                      </ItemContent>
                      <ItemActions>{renderRowActions(token, "icon-lg")}</ItemActions>
                    </Item>
                  );
                })}
              </MobileCardList>
            )
          ) : (
          <div className="overflow-hidden rounded-lg border">
            <Table className="min-w-4xl">
              <TableCaption className="sr-only">API 令牌列表</TableCaption>
              <TableHeader className="bg-muted">
                <TableRow>
                  <TableHead scope="col">名称</TableHead>
                  <TableHead scope="col">前缀</TableHead>
                  <TableHead scope="col">作用域</TableHead>
                  <TableHead scope="col">创建时间</TableHead>
                  <TableHead scope="col">最近使用</TableHead>
                  <TableHead scope="col">到期</TableHead>
                  <TableHead scope="col" className={STICKY_ACTIONS_HEAD}>
                    <span className="block text-right">操作</span>
                  </TableHead>
                </TableRow>
              </TableHeader>
              <TableBody>
                {query.isPending && items.length === 0 ? (
                  <TableSkeletonRows columns={7} />
                ) : filtered.length === 0 ? (
                  <TableStateRow columns={7}>
                    <EmptyState
                      className="border-0"
                      icon={<KeyRoundIcon />}
                      title={isFiltered ? "没有匹配的令牌" : "还没有 API 令牌"}
                      description={
                        isFiltered
                          ? "换个关键词，或清除筛选后重试。"
                          : "令牌用于脚本/CI 免登录调用 Hive API；创建后明文仅显示一次。"
                      }
                      action={
                        isFiltered ? (
                          <Button
                            variant="outline"
                            onClick={() => {
                              list.setSearchInput("");
                              list.setStatus("all");
                            }}
                          >
                            清除筛选
                          </Button>
                        ) : (
                          <Button onClick={() => setCreateOpen(true)}>
                            <PlusIcon data-icon="inline-start" />
                            创建令牌
                          </Button>
                        )
                      }
                    />
                  </TableStateRow>
                ) : (
                  filtered.map((token) => {
                    const status = tokenStatus(token, now);
                    return (
                      <TableRow key={token.id} className="group">
                        <TableCell className="font-medium">
                          {token.name ?? "未命名令牌"}
                        </TableCell>
                        <TableCell className="font-mono text-sm text-muted-foreground">
                          {token.start ? `${token.start}…` : "—"}
                        </TableCell>
                        <TableCell>
                          <div className="flex max-w-56 flex-wrap gap-1">
                            {token.scopes.length === 0 ? (
                              <span className="text-muted-foreground">—</span>
                            ) : (
                              token.scopes.map((scopeValue) => (
                                <Badge
                                  key={scopeValue}
                                  variant="outline"
                                  className="font-mono"
                                  title={
                                    SCOPE_OPTIONS.find((option) => option.value === scopeValue)
                                      ?.label ?? scopeValue
                                  }
                                >
                                  {scopeValue}
                                </Badge>
                              ))
                            )}
                          </div>
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {formatTime(token.createdAt)}
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {token.lastRequest ? formatTime(token.lastRequest) : "从未使用"}
                        </TableCell>
                        <TableCell>
                          <div className="flex flex-col items-start gap-1">
                            <StatusBadge status={status} />
                            <span className="text-xs text-muted-foreground">
                              {token.expiresAt ? formatTime(token.expiresAt) : "不过期"}
                            </span>
                          </div>
                        </TableCell>
                        <TableCell className={STICKY_ACTIONS_CELL}>
                          <div className="flex justify-end">{renderRowActions(token)}</div>
                        </TableCell>
                      </TableRow>
                    );
                  })
                )}
              </TableBody>
            </Table>
          </div>
          )}
          <p className="px-1 text-sm text-muted-foreground" aria-live="polite">
            {isFiltered
              ? `筛选结果 ${filtered.length} 枚，共 ${items.length} 枚令牌`
              : `共 ${items.length} 枚令牌`}
          </p>
        </>
      )}

      <CreateTokenDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={(result) => {
          setCreateOpen(false);
          setCreated(result);
        }}
      />
      <CreatedTokenDialog result={created} onOpenChange={(open) => !open && setCreated(null)} />
      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="吊销令牌？"
        description={
          <>
            使用「{revokeTarget?.name ?? "该令牌"}」的请求将立即返回 401，脚本与 CI 会中断。
            <span className="font-medium text-foreground">此操作不可撤销</span>
            ，需要时请重新创建令牌。
          </>
        }
        confirmLabel="吊销令牌"
        confirmWord={revokeTarget?.name ?? revokeTarget?.id}
        confirmWordHint="键入该令牌的名称（区分大小写）；吊销后不可撤销。"
        pending={revoke.isPending}
        onConfirm={() => {
          const target = revokeTarget;
          if (!target) return;
          revoke.mutate(target.id, {
            onSuccess: () => {
              toast.success(`已吊销 ${target.name ?? "令牌"}`);
              setRevokeTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </div>
  );
}

function CreateTokenDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: (result: CreateTokenResponse) => void;
}) {
  const create = useCreateToken();
  const [name, setName] = useState("");
  const [scopes, setScopes] = useState<string[]>(DEFAULT_SCOPES);
  const [expiresInDays, setExpiresInDays] = useState(String(DEFAULT_EXPIRES_DAYS));
  const [nameError, setNameError] = useState<string | null>(null);
  const [scopesError, setScopesError] = useState<string | null>(null);
  const [expiresError, setExpiresError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);

  const reset = () => {
    setName("");
    setScopes(DEFAULT_SCOPES);
    setExpiresInDays(String(DEFAULT_EXPIRES_DAYS));
    setNameError(null);
    setScopesError(null);
    setExpiresError(null);
    setServerError(null);
  };

  const toggleScope = (scopeValue: string, checked: boolean) => {
    setScopes((current) =>
      checked ? [...current, scopeValue] : current.filter((value) => value !== scopeValue),
    );
  };

  const submit = () => {
    const trimmed = name.trim();
    const days = Number.parseInt(expiresInDays.trim(), 10);
    let valid = true;

    if (!trimmed) {
      setNameError("请输入令牌名称");
      valid = false;
    } else if (trimmed.length > 64) {
      setNameError("名称最多 64 个字符");
      valid = false;
    } else {
      setNameError(null);
    }

    if (scopes.length === 0) {
      setScopesError("至少选择一个作用域");
      valid = false;
    } else {
      setScopesError(null);
    }

    if (!Number.isInteger(days) || days < 1 || days > MAX_EXPIRES_DAYS) {
      setExpiresError(`过期天数须为 1–${MAX_EXPIRES_DAYS} 的整数`);
      valid = false;
    } else {
      setExpiresError(null);
    }

    if (!valid) return;

    setServerError(null);
    const input: CreateTokenInput = {
      name: trimmed,
      scopes,
      expiresInDays: days,
    };
    create.mutate(input, {
      onSuccess: (result) => {
        toast.success(`已创建令牌 ${result.apiKey.name ?? trimmed}`);
        reset();
        onCreated(result);
      },
      onError: (error) => setServerError(errorMessage(error)),
    });
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="sm:max-w-lg">
        <DialogHeader>
          <DialogTitle>创建 API 令牌</DialogTitle>
          <DialogDescription>
            令牌以你的账户身份调用 Hive API；创建后明文只显示一次，请立即妥善保存。
          </DialogDescription>
        </DialogHeader>

        <div className="flex flex-col gap-4">
          {serverError ? (
            <Alert variant="destructive">
              <AlertTitle>创建失败</AlertTitle>
              <AlertDescription>{serverError}</AlertDescription>
            </Alert>
          ) : null}

          <Field data-invalid={nameError ? true : undefined}>
            <FieldLabel htmlFor="token-name">名称</FieldLabel>
            <Input
              id="token-name"
              placeholder="例如：CI 部署"
              maxLength={64}
              value={name}
              aria-invalid={nameError ? true : undefined}
              onChange={(event) => setName(event.target.value)}
            />
            {nameError ? (
              <FieldError>{nameError}</FieldError>
            ) : (
              <FieldDescription>用于识别令牌用途；吊销时需键入此名称。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={scopesError ? true : undefined}>
            <FieldLabel>作用域</FieldLabel>
            <div className="flex flex-col gap-2" role="group" aria-label="作用域">
              {SCOPE_OPTIONS.map((option) => (
                <label
                  key={option.value}
                  className="flex items-center gap-2 rounded-md border px-3 py-2 text-sm"
                >
                  <Checkbox
                    aria-label={option.label}
                    checked={scopes.includes(option.value)}
                    onCheckedChange={(checked) => toggleScope(option.value, checked === true)}
                  />
                  <span>{option.label}</span>
                  <span className="ml-auto font-mono text-xs text-muted-foreground">
                    {option.value}
                  </span>
                </label>
              ))}
            </div>
            {scopesError ? (
              <FieldError>{scopesError}</FieldError>
            ) : (
              <FieldDescription>默认授予全部作用域；按最小权限原则可只勾选所需项。</FieldDescription>
            )}
          </Field>

          <Field data-invalid={expiresError ? true : undefined}>
            <FieldLabel htmlFor="token-expires">过期天数</FieldLabel>
            <Input
              id="token-expires"
              type="number"
              min={1}
              max={MAX_EXPIRES_DAYS}
              inputMode="numeric"
              className="font-mono"
              value={expiresInDays}
              aria-invalid={expiresError ? true : undefined}
              onChange={(event) => setExpiresInDays(event.target.value)}
            />
            {expiresError ? (
              <FieldError>{expiresError}</FieldError>
            ) : (
              <FieldDescription>
                默认 {DEFAULT_EXPIRES_DAYS} 天，上限 {MAX_EXPIRES_DAYS} 天；到期后令牌自动失效。
              </FieldDescription>
            )}
          </Field>
        </div>

        <DialogFooter>
          <Button variant="outline" onClick={() => onOpenChange(false)}>
            取消
          </Button>
          <Button onClick={submit} disabled={create.isPending}>
            {create.isPending ? <Spinner data-icon="inline-start" /> : null}
            创建令牌
          </Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}

type VerifyState =
  | { state: "idle" }
  | { state: "checking" }
  | { state: "ok"; username: string; capabilityCount: number }
  | { state: "failed"; message: string };

function CreatedTokenDialog({
  result,
  onOpenChange,
}: {
  result: CreateTokenResponse | null;
  onOpenChange: (open: boolean) => void;
}) {
  const [verify, setVerify] = useState<VerifyState>({ state: "idle" });
  const tokenInputRef = useRef<HTMLInputElement>(null);

  /* 明文输入被对话框自动聚焦后浏览器会滚到尾部——归位到开头，保证「前缀先可见」。 */
  useEffect(() => {
    if (!result) return;
    const input = tokenInputRef.current;
    if (!input) return;
    input.setSelectionRange(0, 0);
    const frame = window.requestAnimationFrame(() => {
      input.scrollLeft = 0;
    });
    const timer = window.setTimeout(() => {
      input.scrollLeft = 0;
    }, 80);
    return () => {
      window.cancelAnimationFrame(frame);
      window.clearTimeout(timer);
    };
  }, [result]);

  const close = (open: boolean) => {
    if (!open) setVerify({ state: "idle" });
    onOpenChange(open);
  };

  const runVerify = async () => {
    if (!result) return;
    setVerify({ state: "checking" });
    try {
      const me = await api.verifyToken(result.token);
      setVerify({
        state: "ok",
        username: me.account.username ?? me.account.displayName,
        capabilityCount: me.capabilities.length,
      });
    } catch (error) {
      setVerify({ state: "failed", message: errorMessage(error) });
    }
  };

  return (
    <Dialog open={result !== null} onOpenChange={close}>
      <DialogContent className="sm:max-w-xl">
        <DialogHeader>
          <DialogTitle>令牌已创建</DialogTitle>
          <DialogDescription>
            这是「{result?.apiKey.name ?? "令牌"}」的明文凭据；请复制到脚本或 CI 的安全存储中。
          </DialogDescription>
        </DialogHeader>
        {result ? (
          <div className="flex flex-col gap-4">
            <Alert>
              <TriangleAlertIcon />
              <AlertTitle>仅显示一次</AlertTitle>
              <AlertDescription>
                关闭后无法再次查看，请复制并通过安全渠道妥善保存；遗失后只能吊销并重新创建。
              </AlertDescription>
            </Alert>
            <Field>
              <FieldLabel htmlFor="token-plaintext">令牌明文</FieldLabel>
              <InputGroup>
                <InputGroupInput
                  id="token-plaintext"
                  ref={tokenInputRef}
                  readOnly
                  className="font-mono"
                  value={result.token}
                  aria-label="令牌明文"
                  onFocus={(event) => {
                    event.currentTarget.setSelectionRange(0, 0);
                    event.currentTarget.scrollLeft = 0;
                  }}
                />
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    aria-label="复制令牌"
                    onClick={() => void copyText(result.token, "已复制令牌")}
                  >
                    <CopyIcon />
                    复制
                  </InputGroupButton>
                </InputGroupAddon>
              </InputGroup>
              <FieldDescription>
                前缀 <span className="font-mono">{result.apiKey.start ?? "—"}…</span>；过期时间{" "}
                {result.apiKey.expiresAt ? formatTime(result.apiKey.expiresAt) : "不过期"}。
              </FieldDescription>
            </Field>

            <div className="flex flex-col gap-2 rounded-lg border bg-muted/40 p-3">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <span className="text-sm font-medium">校验令牌</span>
                <Button
                  variant="outline"
                  size="sm"
                  onClick={() => void runVerify()}
                  disabled={verify.state === "checking"}
                >
                  {verify.state === "checking" ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <ShieldCheckIcon data-icon="inline-start" />
                  )}
                  校验令牌
                </Button>
              </div>
              <div aria-live="polite">
                {verify.state === "idle" ? (
                  <p className="text-sm text-muted-foreground">
                    用此令牌调用 <span className="font-mono">/api/auth/me</span>
                    （不携带浏览器登录态），验证它能独立访问 Hive API。
                  </p>
                ) : verify.state === "checking" ? (
                  <p className="text-sm text-muted-foreground">正在校验…</p>
                ) : verify.state === "ok" ? (
                  <Alert>
                    <ShieldCheckIcon />
                    <AlertTitle>校验通过</AlertTitle>
                    <AlertDescription>
                      令牌有效：已以账户「{verify.username}」成功读取身份，携带{" "}
                      {verify.capabilityCount} 项能力。
                    </AlertDescription>
                  </Alert>
                ) : (
                  <Alert variant="destructive">
                    <ShieldAlertIcon />
                    <AlertTitle>校验失败</AlertTitle>
                    <AlertDescription>{verify.message}</AlertDescription>
                  </Alert>
                )}
              </div>
            </div>
          </div>
        ) : null}
        <DialogFooter>
          <Button onClick={() => close(false)}>我已妥善保存</Button>
        </DialogFooter>
      </DialogContent>
    </Dialog>
  );
}
