// FDE2E Hive web —— /（账户中心最小页）
// me 信息 / 有效能力清单（含继承标记）/ 域名与子账号入口 / 登出。
import { format } from "date-fns";
import { Link, useNavigate } from "react-router";
import {
  CableIcon,
  GlobeIcon,
  KeyRoundIcon,
  LayoutDashboardIcon,
  LogOutIcon,
  RadioTowerIcon,
  UsersIcon,
} from "lucide-react";

import { RecentActivity } from "@/components/blocks/recent-activity";
import { Badge } from "@/components/ui/badge";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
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
import { useLogout, useMe } from "@/lib/hooks";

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
        <span className="text-muted-foreground">{label}</span>
        <span className="text-right font-medium">{value}</span>
      </div>
    </>
  );
}

/** 角色值中文化（服务端枚举 → 界面文案；未知枚举原样保留） */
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
  return roles.map((entry) => ROLE_LABELS[entry] ?? entry).join("、");
}

export function AccountPage() {
  const me = useMe();
  const logout = useLogout();
  const navigate = useNavigate();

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
  const isAdmin = String(account.role ?? "")
    .split(",")
    .map((role) => role.trim())
    .includes("admin");
  const ttlHint =
    account.initialPasswordExpiresAt && account.mustChangePassword
      ? new Date(account.initialPasswordExpiresAt)
      : null;

  return (
    <div className="flex flex-col gap-4">
      <div className="flex flex-wrap items-center justify-between gap-3">
        <div>
          <h1 className="cn-font-heading text-xl font-semibold tracking-tight">账户中心</h1>
          <p className="text-sm text-muted-foreground">
            管理你的 Hive 身份、能力与登录状态。
          </p>
        </div>
        <div className="flex items-center gap-2">
          {isAdmin && (
            <Button variant="outline" render={<Link to="/admin" />} nativeButton={false}>
              <LayoutDashboardIcon data-icon="inline-start" />
              管理台
            </Button>
          )}
          <Button variant="outline" render={<Link to="/domains" />} nativeButton={false}>
            <GlobeIcon data-icon="inline-start" />
            我的域名
          </Button>
          <Button variant="outline" render={<Link to="/tunnels" />}>
            <CableIcon data-icon="inline-start" />
            通道管理
          </Button>
          <Button variant="outline" render={<Link to="/webrtc" />} nativeButton={false}>
            <RadioTowerIcon data-icon="inline-start" />
            我的 WebRTC
          </Button>
          {account.kind !== "sub" && (
            <Button variant="outline" render={<Link to="/subaccounts" />} nativeButton={false}>
              <UsersIcon data-icon="inline-start" />
              子账号
            </Button>
          )}
          <Button variant="outline" render={<Link to="/change-password" />} nativeButton={false}>
            <KeyRoundIcon data-icon="inline-start" />
            修改密码
          </Button>
          <Button
            variant="destructive"
            disabled={logout.isPending}
            onClick={() => {
              void logout
                .mutateAsync()
                .then(() => navigate("/login", { replace: true }))
                .catch(() => navigate("/login", { replace: true }));
            }}
          >
            <LogOutIcon data-icon="inline-start" />
            退出登录
          </Button>
        </div>
      </div>

      {ttlHint && (
        <Card className="border-destructive/40">
          <CardHeader>
            <CardTitle className="text-sm">初始密码待修改</CardTitle>
            <CardDescription>
              初始密码将于 {format(ttlHint, "yyyy-MM-dd HH:mm")} 过期，请尽快修改。
            </CardDescription>
          </CardHeader>
        </Card>
      )}

      <Card>
        <CardHeader>
          <CardTitle className="text-base">账户信息</CardTitle>
          <CardDescription>用户名创建后不可修改（域名体系同源）。</CardDescription>
        </CardHeader>
        <CardContent className="flex flex-col">
          <InfoRow first label="用户名" value={account.username ?? "-"} />
          <InfoRow label="显示名" value={account.displayName} />
          <InfoRow
            label="邮箱"
            value={
              <span className="text-muted-foreground">
                {account.email}
                <Badge variant="outline" className="ml-2">
                  占位
                </Badge>
              </span>
            }
          />
          <InfoRow label="账号类型" value={account.kind === "sub" ? "子账号" : "个人账号"} />
          {account.kind === "sub" && (
            <InfoRow
              label="父账号"
              value={<span className="font-mono text-xs">{account.parentAccountId ?? "-"}</span>}
            />
          )}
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
          <InfoRow label="角色" value={roleLabel(account.role)} />
          <InfoRow label="创建时间" value={format(new Date(account.createdAt), "yyyy-MM-dd HH:mm")} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">功能能力</CardTitle>
          <CardDescription>由管理员或邀请码分配；来源随行展示。</CardDescription>
        </CardHeader>
        <CardContent>
          {capabilities.length === 0 ? (
            <Empty className="border border-dashed">
              <EmptyHeader>
                <EmptyMedia variant="icon">
                  <KeyRoundIcon />
                </EmptyMedia>
                <EmptyTitle>暂无功能分配</EmptyTitle>
                <EmptyDescription>当管理员为你分配能力后，会显示在这里。</EmptyDescription>
              </EmptyHeader>
            </Empty>
          ) : (
            <ItemGroup>
              {capabilities.map((capability) => (
                <Item key={capability.capability} variant="outline" size="sm">
                  <ItemContent>
                    <ItemTitle className="font-mono">{capability.capability}</ItemTitle>
                    <ItemDescription>
                      {capability.expiresAt
                        ? `有效期至 ${format(new Date(capability.expiresAt), "yyyy-MM-dd HH:mm")}`
                        : "永久有效"}
                    </ItemDescription>
                  </ItemContent>
                  <Badge variant={capability.inheritedFromParent ? "outline" : "secondary"}>
                    {capability.inheritedFromParent
                      ? "继承自主账号"
                      : capability.source === "invite"
                        ? "邀请码"
                        : capability.source === "plan"
                          ? "套餐"
                          : "手动分配"}
                  </Badge>
                </Item>
              ))}
            </ItemGroup>
          )}
        </CardContent>
      </Card>

      <RecentActivity />

      {account.kind !== "sub" && (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">子账号</CardTitle>
            <CardDescription>
              子账号拥有独立用户名与登录凭证，能力默认继承主账号；每个主账号可开通数量由部署配置上限决定。
            </CardDescription>
          </CardHeader>
          <CardContent>
            <Button variant="outline" render={<Link to="/subaccounts" />} nativeButton={false}>
              <UsersIcon data-icon="inline-start" />
              管理子账号
            </Button>
          </CardContent>
        </Card>
      )}
    </div>
  );
}
