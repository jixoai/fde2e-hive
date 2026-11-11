// FDE2E Hive web —— 我的账户（design §5.12 / spec console-ux）
//
// 归属地语义：这里是「我的身份 / 我的权限 / 我的凭证」，不是导航快捷入口。
// 结构：身份卡（含子账号入口）→ 权限与能力（管理员隐含能力＋显式能力）→ 安全设置
//   （改密 / 登出，登出需确认）→ 技术信息折叠（账户 ID、系统邮箱、原始角色）→ 最近活动。
// 导航 100% 由侧栏承担；本页不再复制侧栏入口。破坏性动作一律不与导航同排。
import { useState } from "react";
import { format } from "date-fns";
import { Link, useNavigate } from "react-router";
import {
  ChevronDownIcon,
  KeyRoundIcon,
  LogOutIcon,
  ShieldCheckIcon,
  UsersIcon,
} from "lucide-react";

import { RecentActivity } from "@/components/blocks/recent-activity";
import { PageHeader } from "@/components/blocks/page-header";
import { StatusBadge } from "@/components/blocks/status-badge";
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
import {
  Card,
  CardAction,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Collapsible, CollapsibleContent, CollapsibleTrigger } from "@/components/ui/collapsible";
import {
  Empty,
  EmptyDescription,
  EmptyHeader,
  EmptyMedia,
  EmptyTitle,
} from "@/components/ui/empty";
import { Item, ItemContent, ItemDescription, ItemGroup, ItemTitle } from "@/components/ui/item";
import { Separator } from "@/components/ui/separator";
import { Skeleton } from "@/components/ui/skeleton";
import { Spinner } from "@/components/ui/spinner";
import { capabilityLabelInfo } from "@/lib/capability-labels";
import { useLogout, useMe } from "@/lib/hooks";
import { toneFor } from "@/lib/status";

function InfoRow({
  label,
  value,
  first = false,
}: {
  label: string;
  value: React.ReactNode;
  first?: boolean;
}) {
  return (
    <>
      {!first && <Separator />}
      <div className="flex items-center justify-between gap-4 py-2 text-sm">
        <span className="shrink-0 text-muted-foreground">{label}</span>
        <span className="min-w-0 text-right font-medium break-words">{value}</span>
      </div>
    </>
  );
}

/** 角色值中文化（服务端枚举 → 界面文案）。未知角色归为「自定义角色」，不直出原始枚举。 */
const ROLE_LABELS: Record<string, string> = {
  admin: "管理员",
  user: "普通用户",
};

function roleLabel(role: string | null | undefined): string {
  const roles = String(role ?? "")
    .split(",")
    .map((entry) => entry.trim())
    .filter(Boolean);
  if (roles.length === 0) return ROLE_LABELS.user;
  const labels = roles.map((entry) => ROLE_LABELS[entry]);
  if (labels.some((label) => label === undefined)) return "自定义角色";
  return labels.join("、");
}

/** 管理员角色实际覆盖的控制台管理面（与 middleware.adminGuard 的 admin 面一致）。 */
const ADMIN_ROLE_AREAS = ["账户管理", "邀请码", "能力分配", "注册策略"];

/** 能力来源文案（服务端 source 枚举 → 人话）。 */
const CAPABILITY_SOURCE_LABELS: Record<string, string> = {
  invite: "邀请码",
  plan: "套餐",
  manual: "手动分配",
};

/** 能力有效期文案：永久 / 有效期至 X / 已过期（时间解析失败不直出 Invalid Date）。 */
function capabilityExpiryLabel(
  expiresAt: string | null,
  now: number,
): { text: string; expired: boolean } {
  if (!expiresAt) return { text: "永久有效", expired: false };
  const ts = new Date(expiresAt).getTime();
  if (!Number.isFinite(ts)) return { text: "有效期未知", expired: false };
  if (ts <= now) return { text: `已过期（${format(ts, "yyyy-MM-dd HH:mm")}）`, expired: true };
  return { text: `有效期至 ${format(ts, "yyyy-MM-dd HH:mm")}`, expired: false };
}

export function AccountPage() {
  const me = useMe();
  const logout = useLogout();
  const navigate = useNavigate();
  const [logoutOpen, setLogoutOpen] = useState(false);
  const [techOpen, setTechOpen] = useState(false);

  if (me.isPending) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-7 w-32" />
        <Skeleton className="h-48 w-full" />
        <Skeleton className="h-32 w-full" />
      </div>
    );
  }
  if (me.isError || !me.data) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>加载失败</CardTitle>
          <CardDescription>账户信息暂时不可用，请稍后重试。</CardDescription>
        </CardHeader>
        <CardContent>
          <Button variant="outline" onClick={() => void me.refetch()}>
            重试
          </Button>
        </CardContent>
      </Card>
    );
  }

  const { account, capabilities } = me.data;
  const now = Date.now();
  const isAdmin = String(account.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");
  const ttlHint =
    account.initialPasswordExpiresAt && account.mustChangePassword
      ? new Date(account.initialPasswordExpiresAt)
      : null;

  const signOut = () => {
    void logout
      .mutateAsync()
      .then(() => navigate("/login", { replace: true }))
      .catch(() => navigate("/login", { replace: true }));
  };

  return (
    <div className="flex flex-col gap-4">
      <PageHeader
        title="我的账户"
        description="查看你的 Hive 身份、角色权限与登录安全设置。"
      />

      {ttlHint && (
        <Card className="border-destructive/40">
          <CardHeader>
            <CardTitle className="text-sm">初始密码待修改</CardTitle>
            <CardDescription>
              初始密码将于 {format(ttlHint, "yyyy-MM-dd HH:mm")} 过期，请尽快修改。
            </CardDescription>
            <CardAction>
              <Button
                variant="outline"
                size="sm"
                render={<Link to="/change-password" />}
                nativeButton={false}
              >
                修改密码
              </Button>
            </CardAction>
          </CardHeader>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">身份信息</CardTitle>
          <CardDescription>用户名创建后不可修改（与域名体系同源）。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col">
          <InfoRow first label="用户名" value={<span className="font-mono">{account.username ?? "-"}</span>} />
          <InfoRow label="显示名" value={account.displayName} />
          <InfoRow
            label="角色"
            value={
              isAdmin ? (
                <StatusBadge
                  tone="info"
                  label="管理员"
                  description="管理员角色，可进入管理面。"
                />
              ) : (
                <StatusBadge tone="neutral" label={roleLabel(account.role)} />
              )
            }
          />
          <InfoRow label="账号类型" value={account.kind === "sub" ? "子账号" : "个人账号"} />
          <InfoRow
            label="注册方式"
            value={
              account.createdVia === "invite"
                ? "邀请注册"
                : account.createdVia === "internal"
                  ? "管理员代开"
                  : "开放注册"
            }
          />
          <InfoRow label="创建时间" value={format(new Date(account.createdAt), "yyyy-MM-dd HH:mm")} />
          {account.kind !== "sub" && (
            <InfoRow
              label="子账号"
              value={
                <Button
                  variant="outline"
                  size="sm"
                  render={<Link to="/subaccounts" />}
                  nativeButton={false}
                >
                  <UsersIcon data-icon="inline-start" />
                  管理子账号
                </Button>
              }
            />
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">权限与能力</CardTitle>
          <CardDescription>
            角色决定可进入的管理面，功能能力决定可用的产品功能，二者相互独立。
          </CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col gap-3">
          {isAdmin && (
            <div className="flex flex-col gap-2 rounded-lg border bg-muted/40 p-3">
              <div className="flex flex-wrap items-center gap-2">
                <ShieldCheckIcon className="size-4 text-muted-foreground" aria-hidden />
                <span className="text-sm font-medium">管理员角色</span>
                <StatusBadge
                  tone="info"
                  label="隐含管理权限"
                  description="管理员角色自带管理面权限，无需逐项分配。"
                />
              </div>
              <p className="text-xs text-muted-foreground">
                来自账户角色 admin，无需逐项分配；以下为角色本身覆盖的管理面。
              </p>
              <div className="flex flex-wrap gap-1.5">
                {ADMIN_ROLE_AREAS.map((area) => (
                  <Badge key={area} variant="outline">
                    {area}
                  </Badge>
                ))}
              </div>
            </div>
          )}

          {capabilities.length === 0 ? (
            <Empty className="border border-dashed">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <KeyRoundIcon />
                </EmptyMedia>
                <EmptyTitle>{isAdmin ? "暂无额外功能分配" : "暂无功能分配"}</EmptyTitle>
                <EmptyDescription>
                  {isAdmin
                    ? "如某个产品功能提示缺少能力，请由平台在「能力分配」中授予。"
                    : "联系管理员在「能力分配」中授予后，即可使用对应功能。"}
                </EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <ItemGroup>
              {capabilities.map((capability) => {
                const info = capabilityLabelInfo(capability.capability);
                const expiry = capabilityExpiryLabel(capability.expiresAt, now);
                const inherited = capability.inheritedFromParent === true;
                /* 只换视觉语气、不改 F2 的「来源」文案：过期 warning / 继承 info / 生效 success。 */
                const sourceMeta = toneFor(
                  "capability",
                  expiry.expired ? "expired" : inherited ? "inherited" : "granted",
                );
                return (
                  <Item
                    key={capability.capability}
                    role="listitem"
                    variant="outline"
                    size="sm"
                    title={
                      info.known
                        ? `${info.label} · 技术标识 ${capability.capability}`
                        : `未知能力 ${capability.capability}`
                    }
                  >
                    <ItemContent>
                      <ItemTitle className={info.known ? undefined : "font-mono break-all"}>
                        {info.label}
                        {info.known ? null : (
                          <Badge variant="outline" className="text-muted-foreground">
                            未知能力
                          </Badge>
                        )}
                      </ItemTitle>
                      <ItemDescription className={expiry.expired ? "text-warning" : undefined}>
                        {expiry.text}
                      </ItemDescription>
                    </ItemContent>
                    <StatusBadge
                      tone={sourceMeta.tone}
                      description={sourceMeta.description}
                      label={
                        inherited
                          ? "继承自主账号"
                          : (CAPABILITY_SOURCE_LABELS[capability.source] ?? "手动分配")
                      }
                    />
                  </Item>
                );
              })}
            </ItemGroup>
          )}
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">安全设置</CardTitle>
          <CardDescription>修改登录密码，或结束当前设备上的登录会话。</CardDescription>
        </CardHeader>
        <CardContent>
          <div className="flex flex-wrap items-center gap-2">
            <Button
              variant="outline"
              render={<Link to="/change-password" />}
              nativeButton={false}
            >
              <KeyRoundIcon data-icon="inline-start" />
              修改密码
            </Button>
            <Button variant="destructive" onClick={() => setLogoutOpen(true)}>
              <LogOutIcon data-icon="inline-start" />
              退出登录
            </Button>
          </div>
        </CardContent>
      </Card>

      <Collapsible open={techOpen} onOpenChange={setTechOpen}>
        <Card>
          <CardHeader>
            <CardTitle className="text-base">技术信息</CardTitle>
            <CardDescription>系统生成的标识与邮箱；排查问题时使用。</CardDescription>
            <CardAction>
              <CollapsibleTrigger
                render={<Button variant="ghost" size="sm" />}
                aria-label="展开或收起技术信息"
              >
                {techOpen ? "收起" : "展开"}
                <ChevronDownIcon data-icon="inline-end" />
              </CollapsibleTrigger>
            </CardAction>
          </CardHeader>
          <CollapsibleContent>
            <CardContent>
              <dl className="grid gap-x-4 gap-y-2 rounded-lg border bg-muted/40 p-3 text-sm sm:grid-cols-[8rem_minmax(0,1fr)]">
                <dt className="text-muted-foreground">账户 ID</dt>
                <dd className="font-mono break-all">{account.id}</dd>
                <dt className="text-muted-foreground">系统邮箱</dt>
                <dd className="font-mono break-all">{account.email}</dd>
                <dt className="text-muted-foreground">角色标识</dt>
                <dd className="font-mono break-all">{account.role || "user"}</dd>
                {account.kind === "sub" && account.parentAccountId ? (
                  <>
                    <dt className="text-muted-foreground">父账号 ID</dt>
                    <dd className="font-mono break-all">{account.parentAccountId}</dd>
                  </>
                ) : null}
              </dl>
            </CardContent>
          </CollapsibleContent>
        </Card>
      </Collapsible>

      <RecentActivity />

      <AlertDialog
        open={logoutOpen}
        onOpenChange={(open) => {
          if (!open && logout.isPending) return;
          setLogoutOpen(open);
        }}
      >
        <AlertDialogContent>
          <AlertDialogHeader>
            <AlertDialogTitle>退出登录？</AlertDialogTitle>
            <AlertDialogDescription>
              将结束当前设备上的登录会话，下次访问需要重新输入用户名与密码。
            </AlertDialogDescription>
          </AlertDialogHeader>
          <AlertDialogFooter>
            <AlertDialogCancel>取消</AlertDialogCancel>
            <AlertDialogAction variant="destructive" disabled={logout.isPending} onClick={signOut}>
              {logout.isPending && <Spinner data-icon="inline-start" />}
              退出登录
            </AlertDialogAction>
          </AlertDialogFooter>
        </AlertDialogContent>
      </AlertDialog>
    </div>
  );
}
