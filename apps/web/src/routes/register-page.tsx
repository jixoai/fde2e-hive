// FDE2E Hive web —— /register 页（accounts 统一登录中心；不区分 realm）
//
// 按 GET /api/auth/registration-policy 渲染三态——open=注册表单 / invite=邀请注册 /
// closed=关闭态说明；加载＝Skeleton、错误＝Alert+重试。
import { Link } from "react-router";

import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { RegisterForm } from "@/components/blocks/register-form";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader } from "@/components/ui/card";
import {
  Empty,
  EmptyContent,
  EmptyDescription,
  EmptyHeader,
  EmptyTitle,
} from "@/components/ui/empty";
import { Skeleton } from "@/components/ui/skeleton";
import { useRegistrationPolicy } from "@/lib/hooks";

function PageShell({ children }: { children: React.ReactNode }) {
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <Link to="/" className="flex items-center gap-2 self-center font-medium">
          <AccountBrandMark />
          FDE2E
        </Link>
        {children}
      </div>
    </div>
  );
}

export function RegisterPage() {
  const policy = useRegistrationPolicy();

  if (policy.isPending) {
    return (
      <PageShell>
        <Card>
          <CardHeader className="text-center">
            <Skeleton className="mx-auto h-6 w-32" />
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <Skeleton className="h-8 w-full" />
            <Skeleton className="h-8 w-full" />
            <Skeleton className="h-8 w-full" />
            <Skeleton className="h-8 w-24" />
          </CardContent>
        </Card>
      </PageShell>
    );
  }

  if (policy.isError) {
    return (
      <PageShell>
        <Alert variant="destructive">
          <AlertTitle>注册策略加载失败</AlertTitle>
          <AlertDescription>
            网络异常或服务不可用，请稍后重试。
            <Button variant="outline" size="sm" className="ml-2" onClick={() => void policy.refetch()}>
              重试
            </Button>
          </AlertDescription>
        </Alert>
      </PageShell>
    );
  }

  if (policy.data.mode === "closed") {
    return (
      <PageShell>
        <Card>
          <CardContent>
            <Empty>
              <EmptyHeader>
                <EmptyTitle>注册未开放</EmptyTitle>
                <EmptyDescription>请联系管理员开通账号，或使用有效的邀请码。</EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button variant="outline" render={<Link to="/login" />} nativeButton={false}>
                  返回登录
                </Button>
              </EmptyContent>
            </Empty>
          </CardContent>
        </Card>
      </PageShell>
    );
  }

  if (policy.data.mode === "invite") {
    return (
      <PageShell>
        <RegisterForm mode="invite" policy={policy.data} />
      </PageShell>
    );
  }

  return (
    <PageShell>
      <RegisterForm mode="open" policy={policy.data} />
    </PageShell>
  );
}
