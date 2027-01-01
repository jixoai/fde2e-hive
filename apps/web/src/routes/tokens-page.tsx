// FDE2E Hive web —— API 令牌（design §2.3 /tokens、§3.1 吊销键入确认、§6 对齐 Cloudflare 条）
//
// 形态：PageHeader + Toolbar（搜索 / 状态筛选 / 刷新）+ 官方 Table（行操作收敛为单一 `⋯`）。
// 创建（change feat-hive-tokens-steps）：共享 `Steps`（variant="dialog" Dialog 内嵌形态）动态步数——
// 只读作用域只有 1 步「填写令牌信息」并直接创建（只读令牌不打断流程）；含任一写作用域时 2 步
// 「填写令牌信息 → 确认写权限范围」。固定 DialogTitle「创建访问令牌」+ sr-only 描述；页脚承接
// 取消/创建令牌/下一步/上一步/仍要创建，`PermissionPicker` 以 hideSave 隐藏内置动作行。
// 创建成功后一次性明文对话框（复制 + 妥善保存警示 + `verify` 自测：用明文令牌直调 `/api/auth/me`，
// 仅凭令牌、不带 cookie）；吊销：ConfirmDestructive（键入令牌名）——不可逆，使用中请求立即 401。
//
// 数据契约：`GET /api/tokens` 一次返回本人全量令牌（后端无分页/all 参数），因此搜索与状态
// 筛选在**完整数据集**上做（真实筛选，不是假筛选）；作用域 `all` 是导航维度，令牌按账号隔离，
// 页面显式说明（不伪造全站令牌）。
import { useCallback, useMemo, useRef, useState } from "react";
import { Link } from "react-router";
import {
  ArrowLeftIcon,
  ArrowRightIcon,
  BookOpenIcon,
  CheckIcon,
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
import { CopyButton, copyToClipboard } from "@/components/blocks/copy-button";
import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ListPageLayout } from "@/components/blocks/list-page-layout";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { OneTimeSecretDialog } from "@/components/blocks/one-time-secret-dialog";
import { PageHeader } from "@/components/blocks/page-header";
import { PermissionPicker } from "@/components/blocks/permission-picker";
import { RowActions } from "@/components/blocks/row-actions";
import { Steps, type StepItem } from "@/components/blocks/steps";
import { StatusBadge } from "@/components/blocks/status-badge";
import { TableSkeletonRows, TableStateRow } from "@/components/blocks/table-states";
import { Toolbar } from "@/components/blocks/toolbar";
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
import { DropdownMenuItem, DropdownMenuSeparator } from "@/components/ui/dropdown-menu";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupInput } from "@/components/ui/input-group";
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
import {
  DEFAULT_TOKEN_SCOPES,
  TOKEN_SCOPE_GROUP_NAMES,
  TOKEN_SCOPE_ITEMS,
  TOKEN_SCOPE_PRESETS,
  selectedWriteScopes,
  toTokenScopesPayload,
} from "@/lib/token-scopes";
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
import { formatDateTime } from "@/lib/format";
import { useCreateToken, useRevokeToken, useTokens } from "@/lib/hooks";
import { useListQueryState } from "@/lib/list-params";
import { useScope } from "@/lib/scope";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

const STATUS_VALUES = ["active", "expired"] as const;

const STICKY_ACTIONS_HEAD = "sticky right-0 border-l bg-surface-header";
const STICKY_ACTIONS_CELL = "sticky right-0 border-l bg-surface-card group-hover:bg-row-hover";

/*
 * 1024（lg）下时间次列隐藏：7 列全显时表格宽 896px > 686px 容器，粘性操作列会压住
 * 「最近使用」表头（只剩半个字）与状态列。契约要求「主标识 → 状态 → 操作」在 1024
 * 首屏可见，次列（创建时间 / 最近使用）在 <xl 收起；1280 起恢复全列。
 */
const SECONDARY_COLUMN = "max-xl:hidden";

/*
 * 作用域选择整体交给共享 `PermissionPicker`；9 项白名单、人话标签、资源组与预设的
 * 适配单源在 `lib/token-scopes.ts`（纯函数，可独立单测）。本页不再维护第二份 scope 清单。
 */
const DEFAULT_EXPIRES_DAYS = 30;
const MAX_EXPIRES_DAYS = 90;

/** 创建访问令牌 Steps 步骤 id（稳定；不新增手写「第 N 步 / N/2」文案）。 */
const STEP_FILL = "fill";
const STEP_CONFIRM = "confirm";
const READONLY_TOKEN_STEPS: readonly StepItem[] = [{ id: STEP_FILL, title: "填写令牌信息" }];
const WRITE_TOKEN_STEPS: readonly StepItem[] = [
  { id: STEP_FILL, title: "填写令牌信息" },
  { id: STEP_CONFIRM, title: "确认写权限范围" },
];

/** 窄屏（<md）与指针粗触控的 44px 触控目标（与 Steps/官方控件同口径）。 */
const TOUCH = "max-md:h-11 pointer-coarse:h-11";

const TOKEN_USAGE_SNIPPET = `# 以令牌身份调用 Hive API（不需要登录会话）
curl -H "Authorization: Bearer <令牌明文>" \\
  https://<你的 Hive 域名>/api/auth/me`;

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

/**
 * 作用域徽章（桌面表格与 390 卡片共用）：一级视图只显示人话，原始标识只进 `title`
 * （移动端无 hover，但一级人话本身已自解释；技术标识另在创建向导「技术标识」折叠可查）。
 * 未收录的标识不伪装：原文 +「未知作用域」提示。
 *
 * 桌面表格传 `limit`：最多 2 个徽章 + `+N` 折叠且**单行不换行**——1024 下 3 个长徽章会
 * 把行高从 53px 撑到 57/61px（视觉契约 §3.2 / X3）。被折叠项的人话与原始标识进 `+N`
 * 的 `title`，信息不丢。
 */
function ScopeBadges({
  scopes,
  emptyText = "—",
  className,
  limit,
}: {
  scopes: ReadonlyArray<string>;
  emptyText?: string;
  className?: string;
  limit?: number;
}) {
  if (scopes.length === 0) {
    return <span className="text-muted-foreground">{emptyText}</span>;
  }
  const visible = typeof limit === "number" ? scopes.slice(0, limit) : scopes;
  const hidden = typeof limit === "number" ? scopes.slice(limit) : [];
  const hiddenTitle = hidden
    .map((value) => {
      const info = capabilityLabelInfo(value);
      return info.known ? `${info.label}（${value}）` : `未知作用域 ${value}`;
    })
    .join("、");
  return (
    <div
      className={cn(
        "flex items-center gap-1",
        typeof limit === "number" ? "flex-nowrap" : "flex-wrap",
        className,
      )}
    >
      {visible.map((value) => {
        const info = capabilityLabelInfo(value);
        return (
          <Badge
            key={value}
            variant="outline"
            className={cn(
              "font-normal",
              typeof limit === "number" && "max-w-36",
              !info.known && "border-dashed",
            )}
            title={info.known ? `${info.label} · 技术标识 ${value}` : `未知作用域 ${value}`}
          >
            <span className="min-w-0 truncate">
              {info.label}
              {info.known ? null : (
                <span className="text-xs text-muted-foreground">（未知作用域）</span>
              )}
            </span>
          </Badge>
        );
      })}
      {hidden.length > 0 ? (
        <Badge
          variant="outline"
          className="shrink-0 font-normal tabular-nums"
          title={`另有 ${hidden.length} 项作用域：${hiddenTitle}`}
        >
          +{hidden.length}
        </Badge>
      ) : null}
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
            <DropdownMenuItem
              onClick={() => {
                /* 菜单项保持 menuitem 语义（不嵌按钮）；复制回执走共享入口。 */
                void copyToClipboard(token.start ?? "");
              }}
            >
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
    <>
      <ListPageLayout
        header={<PageHeader title="API 令牌" />}
        toolbar={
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
            <div className="ml-auto flex flex-wrap items-center gap-2">
              <Button variant="outline" onClick={() => void query.refetch()} disabled={query.isFetching}>
                {query.isFetching ? (
                  <Spinner data-icon="inline-start" />
                ) : (
                  <RefreshCcwIcon data-icon="inline-start" />
                )}
                刷新
              </Button>
              <Button onClick={() => setCreateOpen(true)}>
                <PlusIcon data-icon="inline-start" />
                创建令牌
              </Button>
            </div>
          </Toolbar>
        }
        isEmpty={items.length === 0}
      >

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
              <Button render={<Link to="/" />} nativeButton={false}>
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
                              {token.expiresAt ? `到期 ${formatDateTime(token.expiresAt)}` : "不过期"}
                            </span>
                          </div>
                          <ScopeBadges scopes={token.scopes} emptyText="无作用域" />
                          <p className="text-xs text-muted-foreground">
                            创建 {formatDateTime(token.createdAt)} ·{" "}
                            {token.lastRequest
                              ? `最近使用 ${formatDateTime(token.lastRequest)}`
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
              {/* 全列（7 列）时给足 896px 最小宽度；1024 只显示 5 列，不再强撑整表宽度，
                  避免 686px 容器里出现横滚、粘性操作列压住状态列（契约 §3.2 / X1）。 */}
              <Table className="xl:min-w-4xl">
                <TableCaption className="sr-only">API 令牌列表</TableCaption>
                <TableHeader className="bg-muted">
                  <TableRow>
                    <TableHead scope="col">名称</TableHead>
                    <TableHead scope="col">前缀</TableHead>
                    <TableHead scope="col">作用域</TableHead>
                    <TableHead scope="col" className={SECONDARY_COLUMN}>
                      创建时间
                    </TableHead>
                    <TableHead scope="col" className={SECONDARY_COLUMN}>
                      最近使用
                    </TableHead>
                    <TableHead scope="col">到期</TableHead>
                    <TableHead scope="col" className={STICKY_ACTIONS_HEAD}>
                      <span className="block text-right">操作</span>
                    </TableHead>
                  </TableRow>
                </TableHeader>
                <TableBody>
                  {query.isPending && items.length === 0 ? (
                    <TableSkeletonRows
                      columns={7}
                      /* 列宽收敛在 5 列容器内（1024 容器 686）：默认 w-40 会让骨架表撑到
                         704px 出现横向抖动；隐藏列 3/4 同步收起。 */
                      widths={["w-24", "w-20", "w-32", "w-20", "w-20", "w-24", "w-8"]}
                      columnClassName={(index) =>
                        index === 3 || index === 4 ? SECONDARY_COLUMN : undefined
                      }
                      /* 内容行是「状态徽章 20 + 时间 16」两行（36），骨架同样 h-9，避免加载→内容跳高。 */
                      skeletonClassName="h-9"
                    />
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
                            <ScopeBadges scopes={token.scopes} limit={2} />
                          </TableCell>
                          <TableCell className={cn("text-muted-foreground", SECONDARY_COLUMN)}>
                            {formatDateTime(token.createdAt)}
                          </TableCell>
                          <TableCell className={cn("text-muted-foreground", SECONDARY_COLUMN)}>
                            {token.lastRequest ? formatDateTime(token.lastRequest) : "从未使用"}
                          </TableCell>
                          <TableCell>
                            {/* 状态徽章 20 + 时间行 16 = 36；不叠 gap，配合单元格 p-2 与
                                1px 行线恰为契约行高 53px（加 gap 会被撑到 57px）。 */}
                            <div className="flex flex-col items-start">
                              <StatusBadge
                                tone={toneFor("token", status).tone}
                                label={statusLabel[status]}
                              />
                              <span className="text-xs text-muted-foreground">
                                {token.expiresAt ? formatDateTime(token.expiresAt) : "不过期"}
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
                    <CopyButton
                      value={TOKEN_USAGE_SNIPPET}
                      label="复制调用示例"
                      variant="outline"
                      size="sm"
                      showLabel
                    />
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

      </ListPageLayout>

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
    </>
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
  const [scopes, setScopes] = useState<string[]>(() => [...DEFAULT_TOKEN_SCOPES]);
  const [expiresInDays, setExpiresInDays] = useState(String(DEFAULT_EXPIRES_DAYS));
  const [nameError, setNameError] = useState<string | null>(null);
  const [expiresError, setExpiresError] = useState<string | null>(null);
  const [serverError, setServerError] = useState<string | null>(null);
  /** 写权限令牌两步：fill（填写）→ confirm（确认写权限范围）；只读令牌只有 fill 一步。 */
  const [step, setStep] = useState<"fill" | "confirm">("fill");
  const [pendingInput, setPendingInput] = useState<{ name: string; days: number } | null>(null);
  const nameRef = useRef<HTMLInputElement>(null);

  const writeScopes = useMemo(() => selectedWriteScopes(scopes), [scopes]);
  const hasWrite = writeScopes.length > 0;
  /* 步数由当前作用域动态推导：只读 1 步直创（不打断流程），含写权限 2 步需确认。 */
  const steps = hasWrite ? WRITE_TOKEN_STEPS : READONLY_TOKEN_STEPS;
  const activeStep = step === "confirm" && hasWrite ? STEP_CONFIRM : STEP_FILL;

  const reset = () => {
    setName("");
    setScopes([...DEFAULT_TOKEN_SCOPES]);
    setExpiresInDays(String(DEFAULT_EXPIRES_DAYS));
    setNameError(null);
    setExpiresError(null);
    setServerError(null);
    setStep(STEP_FILL);
    setPendingInput(null);
  };

  /** 页脚「取消」：先重置草稿再关闭（撤销按钮与右上角 X / Esc 走同一重置口径）。 */
  const close = () => {
    reset();
    onOpenChange(false);
  };

  const doCreate = (input: { name: string; days: number }, nextScopes: readonly string[]) => {
    setServerError(null);
    const payload: CreateTokenInput = {
      name: input.name,
      scopes: toTokenScopesPayload(nextScopes),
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
        setStep(STEP_FILL);
      },
    });
  };

  /** 填写步页脚主操作：先校验名称/有效期；含写权限进入确认步，只读直接创建。 */
  const submitFill = () => {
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

    if (!Number.isInteger(days) || days < 1 || days > MAX_EXPIRES_DAYS) {
      setExpiresError(`过期天数须为 1–${MAX_EXPIRES_DAYS} 的整数`);
      valid = false;
    } else {
      setExpiresError(null);
    }

    if (!valid) {
      nameRef.current?.focus();
      return;
    }

    setServerError(null);
    /* 写权限令牌＝可修改/删除资源：先进入确认步，用户确认后才创建。 */
    if (selectedWriteScopes(scopes).length > 0) {
      setPendingInput({ name: trimmed, days });
      setStep(STEP_CONFIRM);
      return;
    }
    doCreate({ name: trimmed, days }, scopes);
  };

  const backToFill = () => {
    setServerError(null);
    setStep(STEP_FILL);
  };

  /* Steps 只对已完成步触发回跳（fill 在 confirm 时已完成）；提交在途时步骤条不可回跳
   *（onStepChange=undefined，已完成步触发器降级为标签，与 /capabilities、/oidc-clients 同口径）。 */
  const jumpToStep = (id: string) => {
    if (create.isPending) return;
    if (id === STEP_FILL && activeStep === STEP_CONFIRM) backToFill();
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent
        /* Dialog 壳：固定标题头 + Steps（纵向步骤条/独立滚动内容区）+ DialogFooter 页脚。
           填写步 md+ 定高吃满视口可用高度，给右侧作用域列表留出 ≥260px 滚动视口（api-tokens 规格）；
           确认步内容短，按内容自然高度收缩（只受 max-h 约束）；窄屏 max-h + Steps 内容区单一滚动。 */
        className={cn(
          "flex max-h-[calc(100dvh-2rem)] w-[min(860px,calc(100vw-2rem))] max-w-none flex-col gap-0 overflow-hidden p-0 sm:max-w-none",
          activeStep === STEP_FILL && "md:h-[min(868px,calc(100dvh-2rem))]",
        )}
      >
        <DialogHeader className="shrink-0 gap-1 px-4 pt-4 pr-12 max-md:pr-16">
          <DialogTitle>创建访问令牌</DialogTitle>
          <DialogDescription className="sr-only">
            填写令牌名称、有效期与作用域；含写权限时再确认写权限范围。
          </DialogDescription>
        </DialogHeader>
        <Steps
          steps={steps}
          current={activeStep}
          /* 提交在途时步骤条不可回跳（已完成步触发器降级为非按钮标签）。 */
          onStepChange={create.isPending ? undefined : jumpToStep}
          ariaLabel="创建访问令牌步骤"
          variant="dialog"
          footer={
            <DialogFooter className="mx-0 mb-0 shrink-0 flex-row items-center justify-between gap-2 rounded-b-none p-0 px-4 py-3 sm:justify-between">
              {activeStep === STEP_CONFIRM ? (
                <>
                  {/* 步间按钮使用不同 key：切步时按钮重新挂载（不把「下一步」的焦点/外观
                      过渡带到 destructive「仍要创建」上），焦点由 Steps 交给当前步标签。 */}
                  <Button
                    key="confirm-back"
                    variant="ghost"
                    onClick={backToFill}
                    disabled={create.isPending}
                    className={TOUCH}
                  >
                    <ArrowLeftIcon data-icon="inline-start" />
                    上一步
                  </Button>
                  <Button
                    key="confirm-submit"
                    variant="destructive"
                    onClick={() => {
                      if (pendingInput) doCreate(pendingInput, scopes);
                    }}
                    disabled={create.isPending}
                    className={TOUCH}
                  >
                    {create.isPending ? (
                      <Spinner data-icon="inline-start" />
                    ) : (
                      <TriangleAlertIcon data-icon="inline-start" />
                    )}
                    仍要创建
                  </Button>
                </>
              ) : (
                <>
                  <Button
                    key="fill-cancel"
                    variant="ghost"
                    onClick={close}
                    disabled={create.isPending}
                    className={TOUCH}
                  >
                    取消
                  </Button>
                  {hasWrite ? (
                    <Button
                      key="fill-next"
                      onClick={submitFill}
                      disabled={create.isPending}
                      className={TOUCH}
                    >
                      下一步：确认写权限
                      <ArrowRightIcon data-icon="inline-end" />
                    </Button>
                  ) : (
                    <Button
                      key="fill-create"
                      onClick={submitFill}
                      disabled={create.isPending}
                      className={TOUCH}
                    >
                      {create.isPending ? (
                        <Spinner data-icon="inline-start" />
                      ) : (
                        <CheckIcon data-icon="inline-start" />
                      )}
                      创建令牌
                    </Button>
                  )}
                </>
              )}
            </DialogFooter>
          }
        >
          {activeStep === STEP_CONFIRM ? (
            <div className="flex flex-col gap-3">
              <Alert variant="destructive">
                <TriangleAlertIcon />
                <AlertTitle>写权限会改变你的资源</AlertTitle>
                <AlertDescription>
                  任何持有该令牌的脚本都能修改或删除你的邮箱数据、外发邮件、隧道或令牌（
                  {writeScopes.map(scopeLabel).join("、")}
                  ）；外发邮件无法撤回。请只放进受控环境，泄漏后立即吊销。
                </AlertDescription>
              </Alert>
              <div className="rounded-lg border bg-muted/40 p-3 text-sm">
                <p className="text-muted-foreground">
                  令牌「{pendingInput?.name ?? "未命名"}」将授予 {scopes.length} 项作用域（
                  {writeScopes.length} 项写权限），
                  {pendingInput?.days ?? DEFAULT_EXPIRES_DAYS} 天后过期。
                </p>
              </div>
            </div>
          ) : (
            /* 两栏：左侧主体信息，右侧作用域选择器——md+ 选择器吃满剩余高度（列表内部滚动）；
               窄屏回落为上下堆叠，由 Steps 内容区承担唯一滚动。 */
            <div className="flex flex-col gap-3 md:min-h-0 md:flex-1 md:flex-row md:gap-4">
              {/* 窄屏把表单压成一行两列（名称/天数），说明文字转读屏专用、提示段落收起：
                 390 下完整说明会让选择器落到第二屏，作用域列表首屏不可见。md+ 恢复完整左栏。 */}
              <div className="flex shrink-0 flex-col gap-3 max-md:gap-2.5 md:w-56">
                {serverError ? (
                  <Alert variant="destructive">
                    <AlertTitle>创建失败</AlertTitle>
                    <AlertDescription>{serverError}</AlertDescription>
                  </Alert>
                ) : null}

                <div className="grid gap-2.5 max-md:grid-cols-2 md:gap-3">
                  <Field data-invalid={nameError ? true : undefined}>
                    <FieldLabel htmlFor="token-name">名称</FieldLabel>
                    <Input
                      id="token-name"
                      ref={nameRef}
                      placeholder="例如：CI 部署"
                      maxLength={64}
                      value={name}
                      aria-invalid={nameError ? true : undefined}
                      onChange={(event) => setName(event.target.value)}
                    />
                    {nameError ? (
                      <FieldError>{nameError}</FieldError>
                    ) : (
                      <FieldDescription className="max-md:sr-only">
                        吊销时需键入此名称。
                      </FieldDescription>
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
                      <FieldDescription className="max-md:sr-only">
                        1–{MAX_EXPIRES_DAYS} 天，到期后自动失效。
                      </FieldDescription>
                    )}
                  </Field>
                </div>

                <p className="rounded-md border border-border bg-muted/40 p-2 text-xs leading-snug text-muted-foreground max-md:hidden">
                  写权限令牌在创建前会再确认一次；泄漏后立即吊销，使用中的请求会即刻返回 401。
                </p>
              </div>

              <PermissionPicker
                variant="dialog"
                items={TOKEN_SCOPE_ITEMS}
                value={scopes}
                onChange={(next) => setScopes(next)}
                baseline={DEFAULT_TOKEN_SCOPES}
                presets={TOKEN_SCOPE_PRESETS}
                groupNames={TOKEN_SCOPE_GROUP_NAMES}
                title="选择作用域"
                description="写权限不自动包含读权限，需要查看时请一并勾选。"
                /* 主操作唯一归属 Steps 页脚：隐藏选择器内置取消/保存动作行与危险授予门。 */
                hideSave
                /* <md 不参与 flex 分配：卡片按内容自然长高，整段由 Steps 内容区滚动（单一滚动容器）；
                   md+ 吃满右栏剩余高度，列表在自己的 ScrollArea 内滚动。 */
                className="min-h-0 max-md:flex-none md:flex-1"
              />
            </div>
          )}
        </Steps>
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
    <OneTimeSecretDialog
      open={result !== null}
      onOpenChange={close}
      title="令牌已创建"
      description={
        <>这是「{result?.apiKey.name ?? "令牌"}」的明文凭据；请复制到脚本或 CI 的安全存储中。</>
      }
      fields={
        result ? [{ label: "令牌明文", value: result.token, copyLabel: "复制令牌" }] : []
      }
      note="关闭后无法再次查看，请复制并通过安全渠道妥善保存；遗失后只能吊销并重新创建。"
      confirmLabel="我已妥善保存"
    >
      {result ? (
        <>
          <p className="text-sm text-muted-foreground">
            前缀 <span className="font-mono">{result.apiKey.start ?? "—"}…</span>；过期时间{" "}
            {result.apiKey.expiresAt ? formatDateTime(result.apiKey.expiresAt) : "不过期"}。
          </p>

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
        </>
      ) : null}
    </OneTimeSecretDialog>
  );
}
