// FDE2E Hive web —— /register 页（收编 shadcn 官方 block signup-03 的 page 壳）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/signup-03.json（page.tsx）
// 机械适配：IconPlaceholder → lucide 单色（ShapesIcon）；import 路径改本仓别名。
// 业务接线：按 GET /api/auth/registration-policy 渲染三态——open=注册表单 /
//   invite=邀请码＋表单 / closed=关闭态说明；加载＝Skeleton、错误＝Alert+重试（全状态齐备）。
import { Link } from "react-router";
import { ShapesIcon } from "lucide-react";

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
          <div className="flex size-6 items-center justify-center rounded-md bg-primary text-primary-foreground">
            <ShapesIcon className="size-4" />
          </div>
          FDE2E Hive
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
            <Skeleton className="mx-auto h-4 w-48" />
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
          <AlertTitle>无法获取注册策略</AlertTitle>
          <AlertDescription>网络异常或服务不可用，请稍后重试。</AlertDescription>
        </Alert>
        <Button variant="outline" onClick={() => void policy.refetch()}>
          重试
        </Button>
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
                <EmptyTitle>注册已关闭</EmptyTitle>
                <EmptyDescription>
                  当前平台暂不开放注册；如你已有账号，请直接登录，或联系管理员。
                </EmptyDescription>
              </EmptyHeader>
              <EmptyContent>
                <Button variant="outline" render={<Link to="/login" />}>
                  前往登录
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
