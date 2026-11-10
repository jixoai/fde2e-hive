// FDE2E Hive web —— 管理组 · 邀请码（design §2.3 /invites、§3.1/§3.2；spec console-ux）
//
// 组合层：PageHeader + Toolbar + 官方 Table/Dialog/ConfirmDestructive/Badge/Field 族。
// 契约：GET/POST /api/admin/invites、POST /api/admin/invites/:id/revoke；状态四态
//   active/revoked/expired/exhausted 由服务端计算随行返回。
// 行操作收敛为单一「⋯ 更多操作」菜单（design §3.2），吊销＝可逆确认（无需键入，§3.1）。
import { useCallback, useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import {
  ChevronDownIcon,
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  Columns3Icon,
  CopyIcon,
  MoreHorizontalIcon,
  PlusIcon,
  TicketIcon,
} from "lucide-react";
import { toast } from "sonner";
import {
  columnVisibilityFeature,
  createColumnHelper,
  FlexRender,
  tableFeatures,
  useTable,
  type ColumnVisibilityState,
} from "@tanstack/react-table";
import { z } from "zod";

import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { ErrorState } from "@/components/blocks/error-state";
import { MobileCardList, MobileCardSkeleton } from "@/components/blocks/mobile-card-list";
import { PageHeader } from "@/components/blocks/page-header";
import { Toolbar } from "@/components/blocks/toolbar";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  Dialog,
  DialogContent,
  DialogDescription,
  DialogFooter,
  DialogHeader,
  DialogTitle,
} from "@/components/ui/dialog";
import {
  DropdownMenu,
  DropdownMenuCheckboxItem,
  DropdownMenuContent,
  DropdownMenuGroup,
  DropdownMenuItem,
  DropdownMenuTrigger,
} from "@/components/ui/dropdown-menu";
import { Empty, EmptyContent, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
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
import { Label } from "@/components/ui/label";
import {
  Select,
  SelectContent,
  SelectGroup,
  SelectItem,
  SelectTrigger,
  SelectValue,
} from "@/components/ui/select";
import { Skeleton } from "@/components/ui/skeleton";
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
import { ApiError } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import {
  useAdminCreateInvite,
  useAdminInvites,
  useAdminRevokeInvite,
  type Invite,
} from "@/lib/hooks";
import type { InviteStatus } from "@/lib/api";

const features = tableFeatures({ columnVisibilityFeature });

const CAPABILITY_PATTERN = /^[a-z][a-z0-9]*(?:[._-][a-z0-9]+)*$/;

const inviteSchema = z.object({
  note: z.string().max(200, "备注最长 200 字"),
  maxUses: z.number().int("使用次数须为整数").min(1, "至少 1 次").max(100, "最多 100 次"),
  expiresAt: z.string(),
  grants: z.string(),
});

type InviteFormValues = z.infer<typeof inviteSchema>;

const STATUS_META: Record<InviteStatus, string> = {
  active: "有效",
  exhausted: "已用尽",
  expired: "已过期",
  revoked: "已吊销",
};

/** 列显隐菜单的中文标签（不暴露 TanStack 内部列 id）。 */
const COLUMN_LABELS: Record<string, string> = {
  code: "邀请码",
  status: "状态",
  usage: "使用",
  expiresAt: "过期时间",
  note: "备注",
  grants: "预置能力",
};

/**
 * 390 视口表格策略（与账户页逐字一致）：受控横向滚动 + 「操作」列常驻右侧。
 * 官方 Table 自身容器（overflow-x-auto）承担横滚；此处仅给行操作列加 sticky 与不透明底
 * （group-hover 用 --row-hover 不透明令牌），并以表级 min-w 稳定空/加载/列表三态列宽。
 */
const STICKY_ACTIONS_HEAD =
  "sticky right-0 border-l bg-muted max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-muted";
const STICKY_ACTIONS_CELL =
  "sticky right-0 border-l bg-background group-hover:bg-row-hover max-lg:group-hover:before:to-row-hover max-lg:before:pointer-events-none max-lg:before:absolute max-lg:before:inset-y-0 max-lg:before:-left-4 max-lg:before:w-4 max-lg:before:bg-linear-to-r max-lg:before:from-transparent max-lg:before:to-background";

function StatusBadge({ status }: { status: InviteStatus }) {
  return (
    <Badge variant={status === "active" ? "secondary" : "outline"}>{STATUS_META[status]}</Badge>
  );
}

async function copyText(text: string) {
  try {
    await navigator.clipboard.writeText(text);
    toast.success("已复制到剪贴板");
  } catch {
    toast.error("复制失败，请手动选择并复制");
  }
}

export function AdminInvitesPage() {
  const isMobile = useIsMobile();
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [columnVisibility, setColumnVisibility] = useState<ColumnVisibilityState>({});
  const [createOpen, setCreateOpen] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<Invite | null>(null);

  useEffect(() => {
    setPage(1);
  }, [pageSize]);

  const query = useAdminInvites({ page, pageSize });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));
  const revoke = useAdminRevokeInvite();

  /* 行操作＝**一个** `⋯` 菜单（design §3.2）；表格与 390 卡片共用同一份动作。 */
  const renderRowActions = useCallback(
    (invite: Invite, size: "icon-sm" | "icon-lg" = "icon-sm") => (
      <DropdownMenu>
        <DropdownMenuTrigger
          render={
            <Button
              variant="ghost"
              size={size}
              aria-label={`邀请码 ${invite.code} 的更多操作`}
            />
          }
        >
          <MoreHorizontalIcon />
        </DropdownMenuTrigger>
        <DropdownMenuContent align="end" className="w-40">
          <DropdownMenuGroup>
            <DropdownMenuItem
              variant="destructive"
              disabled={invite.status === "revoked"}
              onClick={() => setRevokeTarget(invite)}
            >
              <TicketIcon />
              吊销邀请码
            </DropdownMenuItem>
          </DropdownMenuGroup>
        </DropdownMenuContent>
      </DropdownMenu>
    ),
    [],
  );

  const columns = useMemo(() => {
    const columnHelper = createColumnHelper<typeof features, Invite>();
    return columnHelper.columns([
      columnHelper.accessor("code", {
        header: "邀请码",
        enableHiding: false,
        cell: ({ row }) => (
          <div className="flex items-center gap-1">
            <span className="font-mono text-sm">{row.original.code}</span>
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label={`复制邀请码 ${row.original.code}`}
              onClick={() => void copyText(row.original.code)}
            >
              <CopyIcon />
            </Button>
          </div>
        ),
      }),
      columnHelper.display({
        id: "status",
        header: "状态",
        cell: ({ row }) => <StatusBadge status={row.original.status} />,
      }),
      columnHelper.display({
        id: "usage",
        header: "使用",
        cell: ({ row }) => (
          <span className="tabular-nums text-muted-foreground">
            {row.original.usedCount} / {row.original.maxUses}
          </span>
        ),
      }),
      columnHelper.accessor("expiresAt", {
        header: "过期时间",
        cell: ({ row }) =>
          row.original.expiresAt ? (
            <span className="text-muted-foreground">
              {format(new Date(row.original.expiresAt), "yyyy-MM-dd HH:mm")}
            </span>
          ) : (
            <span className="text-muted-foreground">不过期</span>
          ),
      }),
      columnHelper.accessor("note", {
        header: "备注",
        cell: ({ row }) => (
          <span className="text-muted-foreground">{row.original.note || "-"}</span>
        ),
      }),
      columnHelper.display({
        id: "grants",
        header: "预置能力",
        cell: ({ row }) =>
          row.original.grants.length === 0 ? (
            <span className="text-muted-foreground">-</span>
          ) : (
            <div className="flex flex-wrap gap-1">
              {row.original.grants.map((grant) => (
                <Badge key={grant} variant="outline" className="font-mono">
                  {grant}
                </Badge>
              ))}
            </div>
          ),
      }),
      columnHelper.display({
        id: "actions",
        header: () => <div className="text-right">操作</div>,
        enableHiding: false,
        cell: ({ row }) => <div className="flex justify-end">{renderRowActions(row.original)}</div>,
      }),
    ]);
  }, [renderRowActions]);

  const table = useTable({
    features,
    data: items,
    columns,
    state: { columnVisibility },
    getRowId: (row) => row.id,
    onColumnVisibilityChange: setColumnVisibility,
  });

  const rows = table.getRowModel().rows;

  /* 空态（表格整行与 390 卡片分支共用同一文案与动作）。 */
  const emptyView = (
    <Empty className="border-0 max-md:items-start max-md:text-left">
      <EmptyHeader className="max-md:max-w-2xs max-md:items-start max-md:text-left">
        <EmptyTitle>还没有邀请码</EmptyTitle>
        <EmptyDescription>创建邀请码后复制发给他人在注册页使用。</EmptyDescription>
      </EmptyHeader>
      <EmptyContent className="max-md:items-start">
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <PlusIcon data-icon="inline-start" />
          创建邀请码
        </Button>
      </EmptyContent>
    </Empty>
  );

  return (
    <>
      <PageHeader
        title="邀请码"
        description="签发邀请码以控制谁能注册，并可为其预置初始能力。"
        actions={
          <Button onClick={() => setCreateOpen(true)}>
            <PlusIcon data-icon="inline-start" />
            创建邀请码
          </Button>
        }
      />

      <Toolbar>
        <span className="text-sm text-muted-foreground">
          {query.isError ? "列表暂不可用" : `共 ${total} 个邀请码`}
        </span>
        {/* 列显隐只作用于表格；390 卡片固定展示主字段，故窄屏隐藏该控件。 */}
        <div className="hidden md:block">
          <DropdownMenu>
            <DropdownMenuTrigger render={<Button variant="outline" size="sm" />}>
              <Columns3Icon data-icon="inline-start" />
              列
              <ChevronDownIcon data-icon="inline-end" />
            </DropdownMenuTrigger>
            <DropdownMenuContent align="end" className="w-36">
              <DropdownMenuGroup>
                {table
                  .getAllColumns()
                  .filter((column) => column.getCanHide())
                  .map((column) => (
                    <DropdownMenuCheckboxItem
                      key={column.id}
                      checked={column.getIsVisible()}
                      onCheckedChange={(value) => column.toggleVisibility(!!value)}
                    >
                      {COLUMN_LABELS[column.id] ?? column.id}
                    </DropdownMenuCheckboxItem>
                  ))}
              </DropdownMenuGroup>
            </DropdownMenuContent>
          </DropdownMenu>
        </div>
      </Toolbar>

      {query.isError ? (
        <ErrorState
          title="邀请码列表暂时无法加载"
          message={errorMessage(query.error)}
          onRetry={() => void query.refetch()}
        />
      ) : (
        <>
          {isMobile ? (
            /* 390 断点：卡片列表（官方 Item 行；复制与行操作均可达）。 */
            query.isPending && items.length === 0 ? (
              <MobileCardSkeleton />
            ) : rows.length === 0 ? (
              emptyView
            ) : (
              <MobileCardList>
                {rows.map((row) => {
                  const invite = row.original;
                  return (
                    <Item role="listitem" key={row.id} variant="outline">
                      <ItemContent>
                        <ItemTitle className="font-mono">{invite.code}</ItemTitle>
                        <ItemDescription>{invite.note || "无备注"}</ItemDescription>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <StatusBadge status={invite.status} />
                          <span className="text-xs tabular-nums text-muted-foreground">
                            使用 {invite.usedCount} / {invite.maxUses}
                          </span>
                          <span className="text-xs text-muted-foreground">
                            {invite.expiresAt
                              ? `过期 ${format(new Date(invite.expiresAt), "yyyy-MM-dd HH:mm")}`
                              : "不过期"}
                          </span>
                          {invite.grants.map((grant) => (
                            <Badge key={grant} variant="outline" className="font-mono">
                              {grant}
                            </Badge>
                          ))}
                        </div>
                      </ItemContent>
                      <ItemActions>
                        <Button
                          variant="ghost"
                          size="icon-lg"
                          aria-label={`复制邀请码 ${invite.code}`}
                          onClick={() => void copyText(invite.code)}
                        >
                          <CopyIcon />
                        </Button>
                        {renderRowActions(invite, "icon-lg")}
                      </ItemActions>
                    </Item>
                  );
                })}
              </MobileCardList>
            )
          ) : (
            <div className="overflow-hidden rounded-lg border">
              <Table className="min-w-2xl">
                <TableCaption className="sr-only">邀请码列表</TableCaption>
                <TableHeader className="bg-muted">
                  {table.getHeaderGroups().map((headerGroup) => (
                    <TableRow key={headerGroup.id}>
                      {headerGroup.headers.map((header) => (
                        <TableHead
                          key={header.id}
                          scope="col"
                          colSpan={header.colSpan}
                          className={
                            header.column.id === "actions" ? STICKY_ACTIONS_HEAD : undefined
                          }
                        >
                          {header.isPlaceholder ? null : <FlexRender header={header} />}
                        </TableHead>
                      ))}
                    </TableRow>
                  ))}
                </TableHeader>
                <TableBody>
                  {query.isPending && items.length === 0 ? (
                    Array.from({ length: 4 }).map((_, index) => (
                      <TableRow key={`skeleton-${index}`}>
                        <TableCell colSpan={columns.length}>
                          <Skeleton className="h-6 w-full" />
                        </TableCell>
                      </TableRow>
                    ))
                  ) : rows.length === 0 ? (
                    <TableRow>
                      <TableCell colSpan={columns.length} className="whitespace-normal">
                        {emptyView}
                      </TableCell>
                    </TableRow>
                  ) : (
                    rows.map((row) => (
                      <TableRow key={row.id} className="group">
                        {row.getVisibleCells().map((cell) => (
                          <TableCell
                            key={cell.id}
                            className={
                              cell.column.id === "actions" ? STICKY_ACTIONS_CELL : undefined
                            }
                          >
                            <FlexRender cell={cell} />
                          </TableCell>
                        ))}
                      </TableRow>
                    ))
                  )}
                </TableBody>
              </Table>
            </div>
          )}

          <div className="flex items-center justify-between px-1">
            <div className="hidden flex-1 text-sm text-muted-foreground lg:flex" aria-live="polite">
              {query.isFetching && items.length > 0 ? (
                <span className="inline-flex items-center gap-1">
                  <Spinner className="size-3" /> 刷新中
                </span>
              ) : (
                `第 ${total === 0 ? 0 : (page - 1) * pageSize + 1}-${Math.min(page * pageSize, total)} 条，共 ${total} 条`
              )}
            </div>
            <div className="flex w-full items-center gap-8 lg:w-fit">
              <div className="hidden items-center gap-2 lg:flex">
                <Label htmlFor="invites-rows-per-page" className="text-sm font-medium">
                  每页
                </Label>
                <Select
                  value={`${pageSize}`}
                  onValueChange={(value) => setPageSize(Number(value))}
                  items={[10, 20, 50].map((size) => ({ label: `${size}`, value: `${size}` }))}
                >
                  <SelectTrigger size="sm" className="w-20" id="invites-rows-per-page">
                    <SelectValue placeholder={pageSize} />
                  </SelectTrigger>
                  <SelectContent side="top">
                    <SelectGroup>
                      {[10, 20, 50].map((size) => (
                        <SelectItem key={size} value={`${size}`}>
                          {size}
                        </SelectItem>
                      ))}
                    </SelectGroup>
                  </SelectContent>
                </Select>
              </div>
              <div
                className="flex w-fit items-center justify-center text-sm font-medium"
                aria-live="polite"
              >
                第 {page} / {pageCount} 页
              </div>
              <div className="ml-auto flex items-center gap-2 lg:ml-0">
                <Button
                  variant="outline"
                  size="icon"
                  className="hidden lg:flex"
                  onClick={() => setPage(1)}
                  disabled={page <= 1}
                >
                  <span className="sr-only">首页</span>
                  <ChevronsLeftIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon"
                  onClick={() => setPage((current) => Math.max(1, current - 1))}
                  disabled={page <= 1}
                >
                  <span className="sr-only">上一页</span>
                  <ChevronLeftIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon"
                  onClick={() => setPage((current) => Math.min(pageCount, current + 1))}
                  disabled={page >= pageCount}
                >
                  <span className="sr-only">下一页</span>
                  <ChevronRightIcon />
                </Button>
                <Button
                  variant="outline"
                  size="icon"
                  className="hidden lg:flex"
                  onClick={() => setPage(pageCount)}
                  disabled={page >= pageCount}
                >
                  <span className="sr-only">末页</span>
                  <ChevronsRightIcon />
                </Button>
              </div>
            </div>
          </div>
        </>
      )}

      <CreateInviteDialog
        open={createOpen}
        onOpenChange={setCreateOpen}
        onCreated={() => void query.refetch()}
      />
      <ConfirmDestructive
        open={revokeTarget !== null}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
        title="吊销邀请码？"
        description={
          <>
            邀请码「{revokeTarget?.code}」将立即失效，已核销的注册不受影响。吊销后无法恢复。
          </>
        }
        confirmLabel="吊销邀请码"
        pending={revoke.isPending}
        onConfirm={() => {
          if (!revokeTarget) return;
          revoke.mutate(revokeTarget.id, {
            onSuccess: () => {
              toast.success("邀请码已吊销");
              setRevokeTarget(null);
            },
            onError: (error) => toast.error(errorMessage(error)),
          });
        }}
      />
    </>
  );
}

function CreateInviteDialog({
  open,
  onOpenChange,
  onCreated,
}: {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  onCreated: () => void;
}) {
  const createInvite = useAdminCreateInvite();
  const [values, setValues] = useState<InviteFormValues>({
    note: "",
    maxUses: 1,
    expiresAt: "",
    grants: "",
  });
  const [errors, setErrors] = useState<Partial<Record<keyof InviteFormValues, string>>>({});
  const [serverError, setServerError] = useState<string | null>(null);
  const [created, setCreated] = useState<Invite | null>(null);

  const reset = () => {
    setValues({ note: "", maxUses: 1, expiresAt: "", grants: "" });
    setErrors({});
    setServerError(null);
    setCreated(null);
  };

  const submit = () => {
    const parsed = inviteSchema.safeParse(values);
    if (!parsed.success) {
      const next: Partial<Record<keyof InviteFormValues, string>> = {};
      for (const issue of parsed.error.issues) {
        const key = issue.path[0] as keyof InviteFormValues;
        next[key] = issue.message;
      }
      setErrors(next);
      return;
    }
    const grants = parsed.data.grants
      .split(",")
      .map((grant) => grant.trim())
      .filter((grant) => grant.length > 0);
    const invalidGrant = grants.find((grant) => !CAPABILITY_PATTERN.test(grant));
    if (invalidGrant) {
      setErrors({ grants: `能力名不合法：${invalidGrant}（小写字母开头，可含 . _ -）` });
      return;
    }
    setErrors({});
    setServerError(null);
    createInvite.mutate(
      {
        note: parsed.data.note.trim() || undefined,
        maxUses: parsed.data.maxUses,
        expiresAt: parsed.data.expiresAt ? new Date(parsed.data.expiresAt).toISOString() : undefined,
        grants: grants.length > 0 ? grants : undefined,
      },
      {
        onSuccess: (result) => {
          setCreated(result.invite);
          onCreated();
        },
        onError: (error) => {
          if (error instanceof ApiError && error.code === "E_VALIDATION") {
            setServerError(error.message);
            return;
          }
          setServerError(errorMessage(error));
        },
      },
    );
  };

  return (
    <Dialog
      open={open}
      onOpenChange={(next) => {
        if (!next) reset();
        onOpenChange(next);
      }}
    >
      <DialogContent className="sm:max-w-md">
        {created ? (
          <>
            <DialogHeader>
              <DialogTitle>邀请码已创建</DialogTitle>
              <DialogDescription>
                复制后通过安全渠道发给他人在注册页使用；也可随时在列表中再次复制。
              </DialogDescription>
            </DialogHeader>
            <Field>
              <FieldLabel htmlFor="created-invite-code">邀请码</FieldLabel>
              <InputGroup>
                <InputGroupInput
                  id="created-invite-code"
                  readOnly
                  value={created.code}
                  className="font-mono"
                />
                <InputGroupAddon align="inline-end">
                  <InputGroupButton
                    aria-label="复制邀请码"
                    onClick={() => void copyText(created.code)}
                  >
                    <CopyIcon />
                    复制
                  </InputGroupButton>
                </InputGroupAddon>
              </InputGroup>
            </Field>
            <Alert>
              <TicketIcon />
              <AlertTitle>请安全送达</AlertTitle>
              <AlertDescription>该邀请码可在「邀请码」列表随时查看与复制。</AlertDescription>
            </Alert>
            <DialogFooter>
              <Button
                onClick={() => {
                  reset();
                  onOpenChange(false);
                }}
              >
                完成
              </Button>
            </DialogFooter>
          </>
        ) : (
          <>
            <DialogHeader>
              <DialogTitle>创建邀请码</DialogTitle>
              <DialogDescription>
                默认单次使用；核销后预置能力将自动写入对方账户。
              </DialogDescription>
            </DialogHeader>
            {serverError && (
              <Alert variant="destructive">
                <AlertTitle>创建失败</AlertTitle>
                <AlertDescription>{serverError}</AlertDescription>
              </Alert>
            )}
            <FieldGroup>
              <Field data-invalid={errors.maxUses ? true : undefined}>
                <FieldLabel htmlFor="invite-max-uses">可用次数</FieldLabel>
                <Input
                  id="invite-max-uses"
                  type="number"
                  min={1}
                  max={100}
                  value={values.maxUses}
                  aria-invalid={errors.maxUses ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({
                      ...current,
                      maxUses: Number(event.target.value || 1),
                    }))
                  }
                />
                <FieldError>{errors.maxUses}</FieldError>
              </Field>
              <Field data-invalid={errors.expiresAt ? true : undefined}>
                <FieldLabel htmlFor="invite-expires-at">过期时间（可选）</FieldLabel>
                <Input
                  id="invite-expires-at"
                  type="datetime-local"
                  lang="zh-CN"
                  value={values.expiresAt}
                  aria-invalid={errors.expiresAt ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({ ...current, expiresAt: event.target.value }))
                  }
                />
                <FieldDescription>留空表示不过期</FieldDescription>
                <FieldError>{errors.expiresAt}</FieldError>
              </Field>
              <Field data-invalid={errors.grants ? true : undefined}>
                <FieldLabel htmlFor="invite-grants">预置能力（可选）</FieldLabel>
                <Input
                  id="invite-grants"
                  placeholder="例如 chat.basic, files.read"
                  value={values.grants}
                  className="font-mono"
                  aria-invalid={errors.grants ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({ ...current, grants: event.target.value }))
                  }
                />
                <FieldDescription>逗号分隔；核销时自动写入对方账户</FieldDescription>
                <FieldError>{errors.grants}</FieldError>
              </Field>
              <Field data-invalid={errors.note ? true : undefined}>
                <FieldLabel htmlFor="invite-note">备注（可选）</FieldLabel>
                <Textarea
                  id="invite-note"
                  placeholder="例如：发给市场部张三"
                  value={values.note}
                  aria-invalid={errors.note ? true : undefined}
                  onChange={(event) =>
                    setValues((current) => ({ ...current, note: event.target.value }))
                  }
                />
                <FieldError>{errors.note}</FieldError>
              </Field>
            </FieldGroup>
            <DialogFooter>
              <Button variant="outline" onClick={() => onOpenChange(false)}>
                取消
              </Button>
              <Button onClick={submit} disabled={createInvite.isPending}>
                {createInvite.isPending && <Spinner data-icon="inline-start" />}
                创建邀请码
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}
