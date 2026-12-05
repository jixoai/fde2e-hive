// FDE2E Hive web —— 账号邮箱身份（管理面，change feat-hive-email-identity 任务 3.3）
//
// 位置：账户详情 Sheet 内的独立区块（账户列表「查看详情」→ 详情抽屉 → 邮箱身份）。
// 现有账户页已有详情入口，故不新开页面、不改列表布局；详情从 Dialog 改为右侧 Sheet，
// 以容纳身份列表 + 行内动作 + 新增表单（否则窄对话框会把三组操作挤成一列）。
//
// 契约（后端 main 7981eb0）：
//   GET    /api/admin/accounts/{id}/emails           → { items, primaryEmail }
//   POST   /api/admin/accounts/{id}/emails           → 同上（创建即返回全量）
//   PATCH  /api/admin/accounts/{id}/emails/{emailId} → 同上（active / isPrimary）
//
// 语义（与后端逐条对齐，不在前端另立口径）：
// - 「删除」在服务端是**软停用**：行保留为登录身份历史，可再次启用；地址仍绑定本账号。
// - 停用最后一个 active 身份会被后端拒绝（409）——本组件把该冲突翻成页内人话提示。
// - 停用主邮箱时后端会把最早的其它 active 身份提升为主邮箱，结果随变更一起返回，
//   所以成功提示直接引用返回里的新主邮箱，不做本地推断。
// - 只有 active 身份能设为主邮箱；停用行不提供该动作（与后端 409「停用状态的邮箱不能
//   设为主邮箱」一致）。
//
// 五态（spec console-ux）：加载骨架 / 空态 / 错误重试 / 权限不足（403 不渲染新增表单）/
// 成功（列表 + 行内动作 + 一次性新增）。错误文案一律走 lib/errors 的人话机制。
import { useState } from "react";
import {
  AtSignIcon,
  LockIcon,
  PlusIcon,
  PowerIcon,
  PowerOffIcon,
  ShieldCheckIcon,
  StarIcon,
} from "lucide-react";
import { toast } from "sonner";
import { z } from "zod";

import { EmptyState } from "@/components/blocks/empty-state";
import { ErrorState } from "@/components/blocks/error-state";
import { ConfirmDestructive } from "@/components/blocks/confirm-destructive";
import { RowActions } from "@/components/blocks/row-actions";
import { StatusBadge } from "@/components/blocks/status-badge";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import {
  DropdownMenuItem,
  DropdownMenuSeparator,
} from "@/components/ui/dropdown-menu";
import { Field, FieldDescription, FieldError, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import {
  Item,
  ItemActions,
  ItemContent,
  ItemGroup,
  ItemTitle,
} from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import {
  ApiError,
  type AdminAccountEmail,
  type EmailIdentity,
} from "@/lib/api";
import { errorInfo, errorMessage, humanizeErrorMessage } from "@/lib/errors";
import {
  useAdminAccountEmails,
  useAdminAddAccountEmail,
  useAdminUpdateAccountEmail,
} from "@/lib/hooks";
import { toneFor } from "@/lib/status";
import { cn } from "@/lib/utils";

/** 身份来源中文口径（服务端枚举不上一级视图）。 */
const SOURCE_LABELS: Record<EmailIdentity["source"], string> = {
  mailbox: "工作邮箱",
  username: "用户名派生",
  manual: "管理员添加",
  registration: "注册邮箱",
};

/** 与后端 normalizeEmail 同口径：trim/lower、3–254 字符、域名含点号。 */
const accountEmailSchema = z
  .string()
  .trim()
  .min(3, "邮箱地址不合法")
  .max(254, "邮箱地址不合法")
  .refine((value) => /^[^\s@]+@[^\s@]+\.[^\s@]+$/.test(value), "请输入完整邮箱地址（例如 name@example.com）")
  .transform((value) => value.toLowerCase());

/** 输入类错误（400/409/422）就地落在字段上；其余走区块级提示。 */
function isFieldError(error: unknown): boolean {
  return error instanceof ApiError && [400, 409, 422].includes(error.status);
}

function isForbidden(error: unknown): boolean {
  return error instanceof ApiError && error.status === 403;
}

export function AccountEmailIdentitySection({ accountId }: { accountId: string }) {
  const query = useAdminAccountEmails(accountId);
  const add = useAdminAddAccountEmail();
  const update = useAdminUpdateAccountEmail();

  const [email, setEmail] = useState("");
  const [fieldError, setFieldError] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);
  const [disableTarget, setDisableTarget] = useState<AdminAccountEmail | null>(null);

  const items = query.data?.items ?? [];
  const data = query.data;
  const activeCount = items.filter((item) => item.active).length;

  const submitEmail = () => {
    const parsed = accountEmailSchema.safeParse(email);
    if (!parsed.success) {
      setFieldError(parsed.error.issues[0]?.message ?? "邮箱地址不合法");
      return;
    }
    setFieldError(null);
    setActionError(null);
    add.mutate(
      { accountId, email: parsed.data },
      {
        onSuccess: () => {
          setEmail("");
          toast.success(`已添加邮箱 ${parsed.data}`);
        },
        onError: (error) => {
          const message = humanizeErrorMessage(error, "添加失败，请稍后重试");
          if (isFieldError(error)) {
            setFieldError(message);
            return;
          }
          setActionError(message);
        },
      },
    );
  };

  const enableEmail = (target: AdminAccountEmail) => {
    setActionError(null);
    update.mutate(
      { accountId, emailId: target.id, patch: { active: true } },
      {
        onSuccess: () => toast.success(`已启用 ${target.address}`),
        onError: (error) =>
          setActionError(humanizeErrorMessage(error, "启用失败，请稍后重试")),
      },
    );
  };

  const promoteEmail = (target: AdminAccountEmail) => {
    setActionError(null);
    update.mutate(
      { accountId, emailId: target.id, patch: { isPrimary: true } },
      {
        onSuccess: () => toast.success(`已将 ${target.address} 设为主邮箱`),
        onError: (error) =>
          setActionError(humanizeErrorMessage(error, "设置主邮箱失败，请稍后重试")),
      },
    );
  };

  const disableEmail = (target: AdminAccountEmail) => {
    setActionError(null);
    update.mutate(
      { accountId, emailId: target.id, patch: { active: false } },
      {
        onSuccess: (result) => {
          setDisableTarget(null);
          /* 停用主邮箱会顺带提升另一个身份：用服务端返回值说话，不做本地推断。 */
          const promoted = target.isPrimary
            ? result.items.find((item) => item.isPrimary)
            : null;
          toast.success(
            promoted
              ? `已停用 ${target.address}；主邮箱已切换为 ${promoted.address}`
              : `已停用 ${target.address}`,
          );
        },
        onError: (error) => {
          setDisableTarget(null);
          const message = humanizeErrorMessage(error, "停用失败，请稍后重试");
          /* 只有「停用后账号将没有任何可用邮箱」这一种冲突需要解释后果；
             其它 409（并发改状态等）仍只是一句人话提示，不硬套这段理由。 */
          const lastActiveConflict = activeCount <= 1;
          setActionError(
            error instanceof ApiError && error.status === 409 && lastActiveConflict
              ? `${message}；账号需要至少一个可用邮箱，请先添加或启用其它邮箱。`
              : message,
          );
        },
      },
    );
  };

  const forbidden = isForbidden(query.error);
  const errorTitle = isForbidden(query.error)
    ? errorInfo(query.error).title
    : "邮箱身份暂时无法加载";

  return (
    <section className="flex flex-col gap-3" aria-labelledby="account-emails-heading">
      <div className="flex flex-col gap-1">
        <h3 id="account-emails-heading" className="text-sm font-medium">
          邮箱身份
        </h3>
        <p className="text-xs text-muted-foreground">
          可用于登录与找回密码的邮箱；停用只关闭登录能力，地址仍保留在本账号的身份历史中。
        </p>
      </div>

      {query.isError ? (
        forbidden ? (
          <EmptyState
            icon={<LockIcon />}
            title={errorTitle}
            description="邮箱身份管理仅对管理员开放；请联系管理员，或改用管理员账号登录后再试。"
          />
        ) : (
          <ErrorState
            title={errorTitle}
            message={errorMessage(query.error)}
            code={query.error instanceof ApiError ? query.error.code : null}
            onRetry={() => void query.refetch()}
          />
        )
      ) : (
        <>
          {actionError ? (
            <Alert variant="destructive">
              <AlertTitle>操作未完成</AlertTitle>
              <AlertDescription>{actionError}</AlertDescription>
            </Alert>
          ) : null}

          {query.isPending ? (
            <div className="flex flex-col gap-2" role="status" aria-label="邮箱身份加载中">
              <Skeleton className="h-14 w-full" />
              <Skeleton className="h-14 w-full" />
            </div>
          ) : items.length === 0 ? (
            <EmptyState
              icon={<AtSignIcon />}
              title="还没有邮箱身份"
              description="该账号目前没有任何可用于登录的邮箱；在下方添加一个即可启用邮箱登录与找回密码。"
            />
          ) : (
            <>
              {data?.primaryEmail === null ? (
                <p className="text-xs text-muted-foreground">
                  当前账号还没有主邮箱；把一个可用邮箱设为主邮箱后，账户通知将统一发往该地址。
                </p>
              ) : null}
              <ItemGroup>
                {items.map((item) => {
                  const status = toneFor("email-identity", item.status);
                  return (
                    <Item key={item.id} role="listitem" variant="outline">
                      <ItemContent>
                        {/* 停用只弱化地址文本（仍可见、可读），不整体降透明度：
                            否则「启用」动作与状态徽章一起变淡，可读性与对比度都会被拖低。 */}
                        <ItemTitle
                          className={cn("font-mono", !item.active && "text-muted-foreground")}
                        >
                          {item.address}
                        </ItemTitle>
                        <div className="flex flex-wrap items-center gap-1.5">
                          <StatusBadge
                            tone={status.tone}
                            label={status.label}
                            description={status.description}
                          />
                          {item.active && item.isPrimary ? (
                            <StatusBadge
                              tone="info"
                              label="主邮箱"
                              description="账户通知与系统信默认发往该地址；每个账号最多一个主邮箱。"
                              icon={<StarIcon data-icon="inline-start" />}
                            />
                          ) : null}
                          <Badge
                            variant="outline"
                            className={cn("gap-1", !item.verified && "text-muted-foreground")}
                          >
                            {item.verified ? <ShieldCheckIcon className="size-3" /> : null}
                            {item.verified ? "已验证" : "未验证"}
                          </Badge>
                          <span className="text-xs text-muted-foreground">
                            {SOURCE_LABELS[item.source] ?? "未知来源"}
                          </span>
                        </div>
                      </ItemContent>
                      <ItemActions>
                        <RowActions label={`邮箱 ${item.address} 的更多操作`}>
                          {item.active && !item.isPrimary ? (
                            <DropdownMenuItem onClick={() => promoteEmail(item)}>
                              <StarIcon />
                              设为主邮箱
                            </DropdownMenuItem>
                          ) : null}
                          {item.active ? (
                            <>
                              {item.isPrimary ? <DropdownMenuSeparator /> : null}
                              <DropdownMenuItem
                                variant="destructive"
                                onClick={() => setDisableTarget(item)}
                              >
                                <PowerOffIcon />
                                停用邮箱身份
                              </DropdownMenuItem>
                            </>
                          ) : (
                            <DropdownMenuItem onClick={() => enableEmail(item)}>
                              <PowerIcon />
                              启用邮箱身份
                            </DropdownMenuItem>
                          )}
                        </RowActions>
                      </ItemActions>
                    </Item>
                  );
                })}
              </ItemGroup>
            </>
          )}

          <Separator />

          <form
            className="flex flex-col gap-2"
            /* 关掉浏览器原生校验：邮箱规则以后端为准（域名须含点号），
               原生气泡的文案随浏览器语言变化，会绕过本页的人话错误口径。 */
            noValidate
            onSubmit={(event) => {
              event.preventDefault();
              submitEmail();
            }}
          >
            <Field data-invalid={fieldError ? true : undefined}>
              <FieldLabel htmlFor="account-email-address">添加邮箱身份</FieldLabel>
              <div className="flex items-start gap-2">
                <Input
                  id="account-email-address"
                  type="email"
                  inputMode="email"
                  autoComplete="off"
                  spellCheck={false}
                  placeholder="name@example.com"
                  value={email}
                  aria-invalid={fieldError ? true : undefined}
                  onChange={(event) => {
                    setEmail(event.target.value);
                    if (fieldError) setFieldError(null);
                  }}
                />
                <Button type="submit" disabled={add.isPending}>
                  {add.isPending ? (
                    <Spinner data-icon="inline-start" />
                  ) : (
                    <PlusIcon data-icon="inline-start" />
                  )}
                  添加
                </Button>
              </div>
              <FieldError>{fieldError}</FieldError>
              <FieldDescription>
                添加后即可用于登录与找回密码；账号没有可用邮箱时，新地址会自动成为主邮箱。
              </FieldDescription>
            </Field>
          </form>
        </>
      )}

      {/* 停用＝软停用（可再次启用），故用含影响面的确认对话框、不施加键入摩擦。 */}
      <ConfirmDestructive
        open={disableTarget !== null}
        onOpenChange={(open) => {
          if (!open) setDisableTarget(null);
        }}
        title="停用邮箱身份？"
        description={
          <>
            「{disableTarget?.address}」将不能再用于登录与找回密码；记录会保留为登录身份历史，
            之后仍可重新启用。
            {disableTarget?.isPrimary
              ? "它是当前主邮箱，停用后系统会把最早的其它可用邮箱提升为主邮箱。"
              : ""}
          </>
        }
        confirmLabel="停用邮箱"
        pending={update.isPending}
        onConfirm={() => {
          if (!disableTarget) return;
          disableEmail(disableTarget);
        }}
      />
    </section>
  );
}
