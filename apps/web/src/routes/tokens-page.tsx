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
  BookOpenIcon,
  ChevronDownIcon,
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
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { Checkbox } from "@/components/ui/checkbox";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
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
import { capabilityLabel, capabilityLabelInfo } from "@/lib/capability-labels";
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
import { Textarea } from "@/components/ui/textarea";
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
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

const STATUS_VALUES = ["active", "expired"] as const;

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-surface-header";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-surface-card group-hover:bg-row-hover";

type ScopeGroup = "read" | "write";

type ScopeOption = {
  value: string;
  label: string;
  description: string;
  group: ScopeGroup;
};

/**
 * scope 白名单（与后端 auth/tokenScopes.ts 一一对应）：人话标签 + 一句用途。
 * 标签文本单源在 `lib/capability-labels.ts`（与「我的账户」能力清单共用），避免两页漂移。
 * 读/写分组是**权限风险**的分界线——写权限可修改或删除资源，必须显式揭示。
 */
const SCOPE_OPTION_META = [
  { value: "account:read", description: "读取账户资料与身份", group: "read" },
  { value: "audit:read", description: "查看自己的操作记录", group: "read" },
  { value: "domains:read", description: "查看域名列表与状态", group: "read" },
  { value: "tunnels:read", description: "查看通道列表与连接配置", group: "read" },
  { value: "turn:read", description: "申请临时 TURN 凭证（计入日额度）", group: "read" },
  { value: "tokens:read", description: "查看令牌列表与元数据", group: "read" },
  { value: "domains:write", description: "申请或释放域名", group: "write" },
  { value: "tunnels:write", description: "创建或吊销通道", group: "write" },
  { value: "tokens:write", description: "创建或吊销令牌", group: "write" },
] as const satisfies ReadonlyArray<{ value: string; description: string; group: ScopeGroup }>;

const SCOPE_OPTIONS: ReadonlyArray<ScopeOption> = SCOPE_OPTION_META.map((option) => ({
  ...option,
  label: capabilityLabel(option.value),
}));

const READ_SCOPES = SCOPE_OPTIONS.filter((option) => option.group === "read").map(
  (option) => option.value,
);
const WRITE_SCOPES = SCOPE_OPTIONS.filter((option) => option.group === "write").map(
  (option) => option.value,
);
const ALL_SCOPES = SCOPE_OPTIONS.map((option) => option.value);

/** 常用预设（按工作类型取最小集；「CI 只读」是默认，绝不含写权限）。 */
const SCOPE_PRESETS: ReadonlyArray<{
  id: string;
  label: string;
  description: string;
  scopes: ReadonlyArray<string>;
}> = [
  { id: "ci-read", label: "CI 只读", description: "只读全部资源，不含任何写权限", scopes: READ_SCOPES },
  {
    id: "deploy",
    label: "部署",
    description: "读写域名与通道，不碰令牌",
    scopes: ["account:read", "domains:read", "domains:write", "tunnels:read", "tunnels:write"],
  },
  { id: "full", label: "全权", description: "包含全部管理类写权限", scopes: ALL_SCOPES },
];

/** 安全默认＝只读最小集（写权限需用户显式勾选，且提交前二次确认）。 */
const DEFAULT_SCOPES = READ_SCOPES;
const DEFAULT_EXPIRES_DAYS = 30;
const MAX_EXPIRES_DAYS = 90;

const SCOPE_GROUP_META: Record<ScopeGroup, { label: string; description: string }> = {
  read: { label: "读取类", description: "只能查看，不改变任何资源" },
  write: { label: "管理类", description: "可修改或删除资源，请谨慎授予" },
};

const TOKEN_USAGE_SNIPPET = `# 以令牌身份调用 Hive API（不需要登录会话）
curl -H "Authorization: Bearer <令牌明文>" \\
  https://<你的 Hive 域名>/api/auth/me`;

function sameScopeSet(candidate: ReadonlyArray<string>, selected: ReadonlySet<string>): boolean {
  return candidate.length === selected.size && candidate.every((value) => selected.has(value));
}

function scopeLabel(value: string): string {
  return capabilityLabel(value);
}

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

/**
 * 作用域徽章（桌面表格与 390 卡片共用）：一级视图只显示人话，原始标识只进 `title`
 * （移动端无 hover，但一级人话本身已自解释；技术标识另在创建向导「技术标识」折叠可查）。
 * 未收录的标识不伪装：原文 +「未知作用域」提示。
 */
function ScopeBadges({
  scopes,
  emptyText = "—",
  className,
}: {
  scopes: ReadonlyArray<string>;
  emptyText?: string;
  className?: string;
}) {
  if (scopes.length === 0) {
    return <span className="text-muted-foreground">{emptyText}</span>;
  }
  return (
    <div className={cn("flex flex-wrap gap-1", className)}>
      {scopes.map((value) => {
        const info = capabilityLabelInfo(value);
        return (
          <Badge
            key={value}
            variant="outline"
            className={cn("font-normal", !info.known && "border-dashed")}
            title={info.known ? `${info.label} · 技术标识 ${value}` : `未知作用域 ${value}`}
          >
            {info.label}
            {info.known ? null : (
              <span className="text-xs text-muted-foreground">（未知作用域）</span>
            )}
          </Badge>
        );
      })}
    </div>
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
      const haystack =
        `${token.name ?? ""} ${token.start ?? ""} ${token.scopes.join(" ")} ${token.scopes
          .map(scopeLabel)
          .join(" ")}`.toLowerCase();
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
          : "创建一枚令牌，按脚本需要授予最小作用域，然后放进 CI 的密钥存储。"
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
        description="用于脚本与 CI 免登录调用 Hive API；令牌按账号隔离，可随时吊销。"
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
            placeholder="搜索名称、前缀或作用域"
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
                          <StatusBadge
                            tone={toneFor("token", status).tone}
                            label={statusLabel[status]}
                          />
                          <span className="text-xs text-muted-foreground">
                            {token.expiresAt ? `到期 ${formatTime(token.expiresAt)}` : "不过期"}
                          </span>
                        </div>
                        <ScopeBadges scopes={token.scopes} emptyText="无作用域" />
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
                  <TableStateRow columns={7}>{emptyView}</TableStateRow>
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
                          <ScopeBadges scopes={token.scopes} className="max-w-56" />
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {formatTime(token.createdAt)}
                        </TableCell>
                        <TableCell className="text-muted-foreground">
                          {token.lastRequest ? formatTime(token.lastRequest) : "从未使用"}
                        </TableCell>
                        <TableCell>
                          <div className="flex flex-col items-start gap-1">
                            <StatusBadge
                              tone={toneFor("token", status).tone}
                              label={statusLabel[status]}
                            />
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

          <Card>
            <CardHeader>
              <CardTitle className="flex items-center gap-2">
                <BookOpenIcon aria-hidden="true" />
                使用说明与安全边界
              </CardTitle>
              <CardDescription>
                令牌让脚本以你的身份访问 Hive API；按用途单独创建，权限只给到够用为止。
              </CardDescription>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <div className="flex flex-col gap-2">
                <div className="flex flex-wrap items-center justify-between gap-2">
                  <span className="text-sm font-medium">在脚本或 CI 中携带令牌</span>
                  <Button
                    variant="outline"
                    size="sm"
                    onClick={() => void copyText(TOKEN_USAGE_SNIPPET, "已复制调用示例")}
                  >
                    <CopyIcon data-icon="inline-start" />
                    复制
                  </Button>
                </div>
                <Textarea readOnly rows={5} value={TOKEN_USAGE_SNIPPET} aria-label="令牌调用示例" />
              </div>
              <div className="flex flex-col gap-1.5 text-sm text-muted-foreground">
                <p>令牌只能调用作用域覆盖的接口：读取类可查看，管理类可修改。</p>
                <p>每套脚本或 CI 单独创建一枚；泄漏后立即吊销，吊销即刻返回 401。</p>
                <p>把令牌放进 CI Secret 或环境变量，不要写进仓库或日志。</p>
                <p>到期后自动失效；需要继续使用时重新创建并替换旧令牌。</p>
              </div>
            </CardContent>
          </Card>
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
  /** 含写权限时切换到同弹层内的二次确认步（只读令牌不打断流程）。 */
  const [stage, setStage] = useState<"form" | "confirm">("form");
  const [pendingInput, setPendingInput] = useState<{ name: string; days: number } | null>(null);

  const selectedSet = useMemo(() => new Set(scopes), [scopes]);
  const selectedWrite = scopes.filter((value) => WRITE_SCOPES.includes(value));

  const reset = () => {
    setName("");
    setScopes(DEFAULT_SCOPES);
    setExpiresInDays(String(DEFAULT_EXPIRES_DAYS));
    setNameError(null);
    setScopesError(null);
    setExpiresError(null);
    setServerError(null);
    setStage("form");
    setPendingInput(null);
  };

  const toggleScope = (scopeValue: string, checked: boolean) => {
    setScopes((current) =>
      checked ? [...current, scopeValue] : current.filter((value) => value !== scopeValue),
    );
  };

  const applyPreset = (preset: ReadonlyArray<string>) => {
    setScopes([...preset]);
    setScopesError(null);
  };

  const doCreate = (input: { name: string; days: number }) => {
    setServerError(null);
    const payload: CreateTokenInput = {
      name: input.name,
      scopes,
      expiresInDays: input.days,
    };
    create.mutate(payload, {
      onSuccess: (result) => {
        toast.success(`已创建令牌 ${result.apiKey.name ?? input.name}`);
        reset();
        onCreated(result);
      },
      onError: (error) => {
        setServerError(errorMessage(error));
        setStage("form");
      },
    });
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

    /* 写权限令牌＝可修改/删除资源：先给变更摘要，用户确认后才创建。 */
    if (selectedWrite.length > 0) {
      setPendingInput({ name: trimmed, days });
      setStage("confirm");
      return;
    }
    doCreate({ name: trimmed, days });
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
        {stage === "confirm" ? (
          <>
            <DialogHeader>
              <DialogTitle>创建含写权限的令牌？</DialogTitle>
              <DialogDescription>
                令牌「{pendingInput?.name}」将获得 {selectedWrite.length} 项管理类权限。
              </DialogDescription>
            </DialogHeader>
            <div className="flex flex-col gap-3">
              <Alert variant="destructive">
                <TriangleAlertIcon />
                <AlertTitle>写权限会改变你的资源</AlertTitle>
                <AlertDescription>
                  任何持有该令牌的脚本都能修改或删除你的域名、通道或令牌（
                  {selectedWrite.map(scopeLabel).join("、")}
                  ）；请只放进受控环境，泄漏后立即吊销。
                </AlertDescription>
              </Alert>
              <div className="rounded-lg border bg-muted/40 p-3 text-sm">
                <p className="text-muted-foreground">
                  将授予 {scopes.length} 项作用域（{selectedWrite.length} 项写权限），
                  {pendingInput?.days ?? DEFAULT_EXPIRES_DAYS} 天后过期。
                </p>
              </div>
            </div>
            <DialogFooter>
              <Button
                variant="outline"
                onClick={() => setStage("form")}
                disabled={create.isPending}
              >
                返回修改
              </Button>
              <Button
                variant="destructive"
                onClick={() => {
                  if (pendingInput) doCreate(pendingInput);
                }}
                disabled={create.isPending}
              >
                {create.isPending ? <Spinner data-icon="inline-start" /> : null}
                仍要创建
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
          <DialogHeader>
            <DialogTitle>创建 API 令牌</DialogTitle>
            <DialogDescription>
              令牌以你的账户身份调用 Hive API；默认只授予读取类权限，按需再追加。
            </DialogDescription>
          </DialogHeader>

          {/* 滚动区独立于标题/页脚，并以顶部/底部渐隐遮罩包边：任意滚动位置都不出现硬切。 */}
          <div className="relative">
            <div className="flex max-h-96 flex-col gap-4 overflow-y-auto px-1 py-3 sm:max-h-128">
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
                <div className="flex flex-wrap gap-2" role="group" aria-label="作用域预设">
                  {SCOPE_PRESETS.map((preset) => {
                    const active = sameScopeSet(preset.scopes, selectedSet);
                    return (
                      <Button
                        key={preset.id}
                        type="button"
                        size="sm"
                        variant={active ? "default" : "outline"}
                        aria-pressed={active}
                        title={preset.description}
                        onClick={() => applyPreset(preset.scopes)}
                      >
                        {preset.label}
                      </Button>
                    );
                  })}
                </div>

                {(["read", "write"] as const).map((group) => (
                  <div key={group} className="flex flex-col gap-2">
                    <div className="flex flex-wrap items-baseline justify-between gap-2">
                      <span className="text-xs font-medium text-muted-foreground">
                        {SCOPE_GROUP_META[group].label}
                        <span className="ml-1 font-normal">
                          （{SCOPE_OPTIONS.filter((option) => option.group === group).length} 项）
                        </span>
                      </span>
                      <span className="text-xs text-muted-foreground">
                        {SCOPE_GROUP_META[group].description}
                      </span>
                    </div>
                    <div className="flex flex-col gap-2" role="group" aria-label={SCOPE_GROUP_META[group].label}>
                      {SCOPE_OPTIONS.filter((option) => option.group === group).map((option) => {
                        const checked = scopes.includes(option.value);
                        const isWrite = option.group === "write";
                        return (
                          <label
                            key={option.value}
                            className={cn(
                              "flex items-start gap-2 rounded-md border px-3 py-2 text-sm transition-colors",
                              isWrite && checked
                                ? "border-destructive/60 bg-destructive/5"
                                : "border-border",
                            )}
                          >
                            <Checkbox
                              className="mt-0.5"
                              aria-label={option.label}
                              checked={checked}
                              onCheckedChange={(next) => toggleScope(option.value, next === true)}
                            />
                            <span className="flex min-w-0 flex-col gap-0.5">
                              <span className="flex flex-wrap items-center gap-1.5">
                                <span className="font-medium">{option.label}</span>
                                {isWrite ? (
                                  <Badge
                                    variant={checked ? "destructive" : "outline"}
                                    className={
                                      checked ? undefined : "border-destructive/40 text-destructive"
                                    }
                                  >
                                    写权限
                                  </Badge>
                                ) : null}
                              </span>
                              <span className="text-xs text-muted-foreground">
                                {option.description}
                              </span>
                            </span>
                          </label>
                        );
                      })}
                    </div>
                  </div>
                ))}

                <p className="text-xs text-muted-foreground">
                  将授予 {scopes.length} / {ALL_SCOPES.length} 项作用域
                  {selectedWrite.length > 0
                    ? `，其中 ${selectedWrite.length} 项可修改或删除资源`
                    : "（不含写权限）"}
                  。
                </p>

                <Collapsible>
                  <CollapsibleTrigger className="inline-flex items-center gap-1 text-xs text-muted-foreground underline-offset-4 hover:text-foreground hover:underline">
                    查看技术标识（供脚本对照）
                    <ChevronDownIcon aria-hidden="true" className="size-3.5" />
                  </CollapsibleTrigger>
                  <CollapsibleContent>
                    <dl className="mt-2 grid grid-cols-1 gap-1 rounded-md border bg-muted/40 p-3 text-xs sm:grid-cols-2">
                      {SCOPE_OPTIONS.map((option) => (
                        <div key={option.value} className="flex items-baseline justify-between gap-2">
                          <dt className="text-muted-foreground">{option.label}</dt>
                          <dd className="font-mono text-foreground">{option.value}</dd>
                        </div>
                      ))}
                    </dl>
                  </CollapsibleContent>
                </Collapsible>

                {scopesError ? (
                  <FieldError>{scopesError}</FieldError>
                ) : (
                  <FieldDescription>
                    默认只勾选读取类；勾选管理类会让令牌获得写权限，创建前会再次确认。
                  </FieldDescription>
                )}
              </Field>

              {selectedWrite.length > 0 ? (
                <Alert variant="destructive">
                  <TriangleAlertIcon />
                  <AlertTitle>已选择 {selectedWrite.length} 项管理类权限</AlertTitle>
                  <AlertDescription>
                    持有此令牌的脚本可以修改或删除你的资源（
                    {selectedWrite.map(scopeLabel).join("、")}）。仅在确需时授予。
                  </AlertDescription>
                </Alert>
              ) : null}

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
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-x-0 top-0 h-3 bg-linear-to-b from-popover to-transparent"
            />
            <div
              aria-hidden="true"
              className="pointer-events-none absolute inset-x-0 bottom-0 h-3 bg-linear-to-t from-popover to-transparent"
            />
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
          </>
        )}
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
