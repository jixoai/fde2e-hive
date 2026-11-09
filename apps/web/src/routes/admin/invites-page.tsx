// FDE2E Hive web —— 管理台 · 邀请码（创建/列表/吊销；design §3.2/T5.3）
//
// 组合层：官方 Card/Table/Dialog/AlertDialog/Badge/Field 族 + TanStack Table 9 渲染服务端分页。
// 契约：POST/GET /api/admin/invites、POST /api/admin/invites/:id/revoke；状态四态
//   active/revoked/expired/exhausted 由服务端计算随行返回。
import { useEffect, useMemo, useState } from "react";
import { format } from "date-fns";
import {
  ChevronLeftIcon,
  ChevronRightIcon,
  ChevronsLeftIcon,
  ChevronsRightIcon,
  CopyIcon,
  PlusIcon,
  TicketIcon,
  Trash2Icon,
} from "lucide-react";
import { toast } from "sonner";
import {
  columnVisibilityFeature,
  createColumnHelper,
  FlexRender,
  tableFeatures,
  useTable,
} from "@tanstack/react-table";
import { z } from "zod";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  AlertDialog,
  AlertDialogAction,
  AlertDialogCancel,
  AlertDialogMedia,
  AlertDialogContent,
  AlertDialogDescription,
  AlertDialogFooter,
  AlertDialogHeader,
  AlertDialogTitle,
} from "@/components/ui/alert-dialog";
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
import { Empty, EmptyDescription, EmptyHeader, EmptyTitle } from "@/components/ui/empty";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { InputGroup, InputGroupAddon, InputGroupButton, InputGroupInput } from "@/components/ui/input-group";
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
  TableCell,
  TableHead,
  TableHeader,
  TableRow,
} from "@/components/ui/table";
import { Textarea } from "@/components/ui/textarea";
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

/**
 * 390 视口表格策略（与 accounts 页逐字一致）：受控横向滚动 + 「操作」列常驻右侧。
 * 官方 Table 自身容器（overflow-x-auto）承担横滚；此处仅给行操作列加 sticky 与不透明底
 * （group-hover 用 --row-hover 不透明令牌，避免中间宽度下被覆盖列透出），并以表级 min-w
 * 稳定空/加载/列表三态列宽；页面级不横溢。
 * 可横滚视口（<lg 的平板/手机窗宽，此时 min-w-2xl 溢出）在 sticky 列左缘加一段指向列底色的渐隐，
 * 让被覆盖列的残字/徽章尾缘读成「还有内容」，而不是硬切的裁切痕迹。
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
  const [page, setPage] = useState(1);
  const [pageSize, setPageSize] = useState(20);
  const [createOpen, setCreateOpen] = useState(false);
  const [revokeTarget, setRevokeTarget] = useState<Invite | null>(null);

  useEffect(() => {
    setPage(1);
  }, [pageSize]);

  const query = useAdminInvites({ page, pageSize });
  const items = useMemo(() => query.data?.items ?? [], [query.data]);
  const total = query.data?.total ?? 0;
  const pageCount = Math.max(1, Math.ceil(total / pageSize));

  const columns = useMemo(() => {
    const columnHelper = createColumnHelper<typeof features, Invite>();
    return columnHelper.columns([
      columnHelper.accessor("code", {
        header: "邀请码",
        cell: ({ row }) => (
          <div className="flex items-center gap-1">
            <span className="font-mono text-sm">{row.original.code}</span>
            <Button
              variant="ghost"
              size="icon-xs"
              aria-label="复制邀请码"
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
          <span className="text-muted-foreground">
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
        cell: ({ row }) => (
          <div className="flex justify-end">
            <Button
              variant="ghost"
              size="icon-sm"
              aria-label="吊销邀请码"
              disabled={row.original.status === "revoked"}
              onClick={() => setRevokeTarget(row.original)}
            >
              <Trash2Icon />
            </Button>
          </div>
        ),
      }),
    ]);
  }, []);

  const table = useTable({
    features,
    data: items,
    columns,
    getRowId: (row) => row.id,
  });

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <div>
          <h1 className="cn-font-heading text-lg font-semibold">邀请码</h1>
          <p className="text-sm text-muted-foreground">
            {query.isError ? "列表暂不可用" : `共 ${total} 个邀请码`}
          </p>
        </div>
        <Button size="sm" onClick={() => setCreateOpen(true)}>
          <PlusIcon data-icon="inline-start" />
          创建邀请码
        </Button>
      </div>

      {query.isError && (
        <Alert variant="destructive">
          <AlertTitle>邀请码列表加载失败</AlertTitle>
          <AlertDescription>
            {errorMessage(query.error)}
            <Button variant="outline" size="sm" className="ml-2" onClick={() => void query.refetch()}>
              重试
            </Button>
          </AlertDescription>
        </Alert>
      )}

      {!query.isError && (
        <>
          <p className="text-xs text-muted-foreground md:hidden">
            左右滑动查看全部列（「操作」固定在右侧）
          </p>

          <div className="overflow-hidden rounded-lg border">
            <Table className="min-w-2xl">
              <TableHeader className="bg-muted">
                {table.getHeaderGroups().map((headerGroup) => (
                  <TableRow key={headerGroup.id}>
                    {headerGroup.headers.map((header) => (
                      <TableHead
                        key={header.id}
                        colSpan={header.colSpan}
                        className={header.column.id === "actions" ? STICKY_ACTIONS_HEAD : undefined}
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
                ) : table.getRowModel().rows.length === 0 ? (
                  <TableRow>
                    <TableCell colSpan={columns.length} className="whitespace-normal">
                      <Empty className="border-0 max-md:items-start max-md:text-left">
                        <EmptyHeader className="max-md:max-w-2xs max-md:items-start max-md:text-left">
                          <EmptyTitle>暂无邀请码</EmptyTitle>
                          <EmptyDescription>
                            点击右上角「创建邀请码」生成第一个邀请码（默认单次使用）。
                          </EmptyDescription>
                        </EmptyHeader>
                      </Empty>
                    </TableCell>
                  </TableRow>
                ) : (
                  table.getRowModel().rows.map((row) => (
                    <TableRow key={row.id} className="group">
                      {row.getVisibleCells().map((cell) => (
                        <TableCell
                          key={cell.id}
                          className={cell.column.id === "actions" ? STICKY_ACTIONS_CELL : undefined}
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

          <div className="flex items-center justify-between px-1">
            <div className="hidden flex-1 text-sm text-muted-foreground lg:flex">
              {query.isFetching && items.length > 0 ? (
                <span className="inline-flex items-center gap-1">
                  <Spinner className="size-3" /> 刷新中
                </span>
              ) : (
                `共 ${total} 条`
              )}
            </div>
            <div className="flex w-full items-center gap-8 lg:w-fit">
              <div className="hidden items-center gap-2 lg:flex">
                <span className="text-sm font-medium">每页</span>
                <Select
                  value={`${pageSize}`}
                  onValueChange={(value) => setPageSize(Number(value))}
                  items={[10, 20, 50].map((size) => ({ label: `${size}`, value: `${size}` }))}
                >
                  <SelectTrigger size="sm" className="w-20">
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
              <div className="flex w-fit items-center justify-center text-sm font-medium">
                第 {page} / {pageCount} 页
              </div>
              <div className="ml-auto flex items-center gap-2 lg:ml-0">
                <Button
                  variant="outline"
                  className="hidden lg:flex"
                  size="icon"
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
                  className="hidden lg:flex"
                  size="icon"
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
      <RevokeInviteDialog
        target={revokeTarget}
        onOpenChange={(open) => {
          if (!open) setRevokeTarget(null);
        }}
      />
    </div>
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
                请复制并发送给对方；对方在注册页选择「邀请注册」时使用。
              </DialogDescription>
            </DialogHeader>
            <Field>
              <FieldLabel htmlFor="created-invite-code" className="sr-only">
                邀请码
              </FieldLabel>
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
                创建
              </Button>
            </DialogFooter>
          </>
        )}
      </DialogContent>
    </Dialog>
  );
}

function RevokeInviteDialog({
  target,
  onOpenChange,
}: {
  target: Invite | null;
  onOpenChange: (open: boolean) => void;
}) {
  const revoke = useAdminRevokeInvite();
  return (
    <AlertDialog open={target !== null} onOpenChange={onOpenChange}>
      <AlertDialogContent>
        <AlertDialogHeader>
          <AlertDialogMedia>
            <TicketIcon />
          </AlertDialogMedia>
          <AlertDialogTitle>吊销邀请码？</AlertDialogTitle>
          <AlertDialogDescription>
            邀请码「{target?.code}」将立即失效，已核销的部分不受影响。
          </AlertDialogDescription>
        </AlertDialogHeader>
        <AlertDialogFooter>
          <AlertDialogCancel>取消</AlertDialogCancel>
          <AlertDialogAction
            variant="destructive"
            disabled={revoke.isPending}
            onClick={() => {
              if (!target) return;
              revoke.mutate(target.id, {
                onSuccess: () => {
                  toast.success("邀请码已吊销");
                  onOpenChange(false);
                },
                onError: (error) => toast.error(errorMessage(error)),
              });
            }}
          >
            {revoke.isPending && <Spinner data-icon="inline-start" />}
            确认吊销
          </AlertDialogAction>
        </AlertDialogFooter>
      </AlertDialogContent>
    </AlertDialog>
  );
}
