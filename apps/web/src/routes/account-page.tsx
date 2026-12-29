// FDE2E Hive web —— accounts 用户端「账号信息」/account（消费级扁平导航）
//
// 名字 / 用户名 / 可选联系方式；不展示 realm/actor_kind/role 等内部枚举。
// 退出登录在顶栏账户菜单（与登录与安全页）。数据源 GET /api/auth/me。
import { Link } from "react-router";
import { KeyRoundIcon, ShieldCheckIcon } from "lucide-react";

import { PageHeader } from "@/components/blocks/page-header";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import { formatDateTime } from "@/lib/format";
import { useMe } from "@/lib/hooks";

function InfoRow({ label, value }: { label: string; value: React.ReactNode }) {
  return (
    <div className="flex items-center justify-between gap-4 py-1 text-sm">
      <span className="shrink-0 text-muted-foreground">{label}</span>
      <span className="min-w-0 text-right font-medium break-words">{value}</span>
    </div>
  );
}

export function AccountPage() {
  const me = useMe();

  if (me.isPending) {
    return (
      <div className="flex flex-col gap-4">
        <Skeleton className="h-7 w-32" />
        <Skeleton className="h-48 w-full" />
      </div>
    );
  }
  if (me.isError || !me.data) {
    return (
      <Card>
        <CardHeader>
          <CardTitle>加载失败</CardTitle>
        </CardHeader>
        <CardContent>
          <Button variant="outline" onClick={() => void me.refetch()}>
            重试
          </Button>
        </CardContent>
      </Card>
    );
  }

  const { account, primaryEmail } = me.data;

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="账号信息" />
      <Card>
        <CardHeader>
          <CardTitle className="text-base">基本信息</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-col">
          <InfoRow label="名字" value={account.displayName || "—"} />
          <InfoRow
            label="用户名"
            value={<span className="font-mono">{account.username ?? "—"}</span>}
          />
          {primaryEmail ? (
            <InfoRow
              label="邮箱"
              value={<span className="font-mono">{primaryEmail}</span>}
            />
          ) : null}
          <InfoRow label="加入时间" value={formatDateTime(account.createdAt)} />
        </CardContent>
      </Card>

      <Card>
        <CardHeader>
          <CardTitle className="text-base">登录与安全</CardTitle>
        </CardHeader>
        <CardContent className="flex flex-wrap gap-2">
          <Button variant="outline" render={<Link to="/account/security" />} nativeButton={false}>
            <ShieldCheckIcon data-icon="inline-start" />
            登录与安全
          </Button>
          <Button variant="outline" render={<Link to="/change-password" />} nativeButton={false}>
            <KeyRoundIcon data-icon="inline-start" />
            修改密码
          </Button>
        </CardContent>
      </Card>
    </div>
  );
}
