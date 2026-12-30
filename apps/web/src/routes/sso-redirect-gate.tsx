// FDE2E Hive web —— accounts 域「已登录但仍带 redirectTo=」的 SSO 自动跳转门
//
// accounts 域已登录（且非 mustChangePassword）访问 `/?redirectTo=<hive>` 或
// `/login?redirectTo=<hive>` 时：签发一次性 sso_code 并整页跳转到 hive 目标
// （目标附 `sso_code`，由 hive 侧 SsoExchangeGate 换取 host-only 管理会话）。
// 非 internal admin 签发被拒（403）→「当前账号不能进入 Hive 管理端」；
// 400（redirectTo 校验失败/链接非法）→ 参数/链接无效的人话错误；不跳转。
import { useEffect, useRef, useState } from "react";
import { Link } from "react-router";
import { TriangleAlertIcon } from "lucide-react";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { ApiError } from "@/lib/api";
import { absoluteHiveRedirect, appendSsoCode } from "@/lib/entry";
import { errorMessage } from "@/lib/errors";
import { assignExternal } from "@/lib/external-nav";
import { useSsoIssue } from "@/lib/hooks";

type FailureKind = "forbidden" | "invalid" | "other";

function classifyFailure(error: unknown): FailureKind {
  if (error instanceof ApiError && error.status === 403) return "forbidden";
  if (error instanceof ApiError && error.status === 400) return "invalid";
  return "other";
}

/** 失败态：标题/说明按可读原因区分（403 权限、400 链接参数无效、其余通用）。 */
function failureCopy(kind: FailureKind, error: unknown): { title: string; heading: string; description: string } {
  if (kind === "forbidden") {
    return {
      title: "当前账号不能进入 Hive 管理端",
      heading: "没有管理端权限",
      description: "仅 FDE2E 内部管理员账号可以进入 Hive 管理端。",
    };
  }
  if (kind === "invalid") {
    return {
      title: "登录链接无效",
      heading: "回跳地址不合法",
      description: "请从 Hive 管理端重新发起登录，或返回首页继续使用 FDE2E 账号。",
    };
  }
  return {
    title: "无法进入 Hive 管理端",
    heading: "签发登录凭证失败",
    description: errorMessage(error),
  };
}

export function SsoRedirectGate({ target }: { target: string }) {
  const issue = useSsoIssue();
  const attempted = useRef<string | null>(null);
  const [error, setError] = useState<unknown>(null);
  const absoluteTarget = absoluteHiveRedirect(target);

  useEffect(() => {
    if (attempted.current === absoluteTarget) return;
    attempted.current = absoluteTarget;
    setError(null);
    void issue
      .mutateAsync(absoluteTarget)
      .then((issued) => {
        assignExternal(appendSsoCode(absoluteTarget, issued.ssoCode));
      })
      .catch((err: unknown) => {
        setError(err);
      });
  }, [absoluteTarget]);

  if (error !== null) {
    const copy = failureCopy(classifyFailure(error), error);
    return (
      <div className="flex min-h-svh items-center justify-center bg-muted p-6">
        <div className="flex w-full max-w-sm flex-col gap-4">
          <Card>
            <CardHeader>
              <CardTitle className="text-xl">{copy.title}</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <Alert>
                <TriangleAlertIcon />
                <AlertTitle>{copy.heading}</AlertTitle>
                <AlertDescription>{copy.description}</AlertDescription>
              </Alert>
              <Button render={<Link to="/" />} nativeButton={false}>
                返回首页
              </Button>
            </CardContent>
          </Card>
        </div>
      </div>
    );
  }

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-3 bg-muted p-6 text-sm text-muted-foreground">
      <Spinner />
      <span role="status">正在前往 Hive 管理端</span>
    </div>
  );
}
