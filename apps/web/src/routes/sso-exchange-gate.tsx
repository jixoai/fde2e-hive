// FDE2E Hive web —— hive 域 sso_code 换取会话门（change hive-account-domains §1/§3）
//
// hive 页面带 `?sso_code=<code>` 时先调 `POST /api/auth/sso/exchange {code}` 换取
// host-only 管理会话，成功立即清除 URL 中的 sso_code；失败给出可读错误与重新登录入口。
import { useEffect, useRef, useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { TriangleAlertIcon } from "lucide-react";

import { BrandMark } from "@/components/blocks/brand-mark";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage } from "@/lib/errors";
import { accountsLoginUrl, currentAbsoluteUrl, readSsoCode, stripQueryParams } from "@/lib/entry";
import { replaceExternal } from "@/lib/external-nav";
import { useSsoExchange } from "@/lib/hooks";

export function SsoExchangeGate({ children }: { children: React.ReactNode }) {
  const location = useLocation();
  const navigate = useNavigate();
  const exchange = useSsoExchange();
  const code = readSsoCode(location.search);
  const attempted = useRef<string | null>(null);
  const [error, setError] = useState<string | null>(null);
  const [exchanging, setExchanging] = useState(() => code !== null);
  const [failedCode, setFailedCode] = useState<string | null>(null);

  useEffect(() => {
    if (!code) return;
    if (attempted.current === code) return;
    attempted.current = code;
    setExchanging(true);
    setError(null);
    void exchange
      .mutateAsync(code)
      .then(() => {
        setExchanging(false);
        const stripped = stripQueryParams(
          `${location.pathname}${location.search}${location.hash}`,
          ["sso_code"],
        );
        navigate(stripped || "/", { replace: true });
      })
      .catch((err: unknown) => {
        setExchanging(false);
        setFailedCode(code);
        setError(errorMessage(err));
      });
  }, [code]);

  if (!code) return <>{children}</>;
  if (failedCode === code && error !== null) {
    const retry = () => {
      attempted.current = null;
      setFailedCode(null);
      setError(null);
      setExchanging(true);
      void exchange
        .mutateAsync(code)
        .then(() => {
          setExchanging(false);
          navigate(stripQueryParams(`${location.pathname}${location.search}`, ["sso_code"]) || "/", {
            replace: true,
          });
        })
        .catch((err: unknown) => {
          setExchanging(false);
          setFailedCode(code);
          setError(errorMessage(err));
        });
    };
    return (
      <div className="flex min-h-svh items-center justify-center bg-muted p-6">
        <div className="flex w-full max-w-sm flex-col gap-6">
          <div className="flex items-center justify-center gap-2 font-medium">
            <BrandMark />
            <span>FDE2E</span>
          </div>
          <Card>
            <CardHeader>
              <CardTitle className="text-xl">无法进入 Hive 管理端</CardTitle>
            </CardHeader>
            <CardContent className="flex flex-col gap-4">
              <Alert variant="destructive">
                <TriangleAlertIcon />
                <AlertTitle>登录凭证已失效</AlertTitle>
                <AlertDescription>{error}</AlertDescription>
              </Alert>
              <div className="flex flex-col gap-2 sm:flex-row">
                <Button variant="outline" onClick={retry}>
                  重试
                </Button>
                <Button
                  onClick={() => replaceExternal(accountsLoginUrl(currentAbsoluteUrl(location)))}
                >
                  重新登录
                </Button>
              </div>
              <Button variant="link" size="sm" render={<Link to="/" />} nativeButton={false}>
                返回 Hive 首页
              </Button>
            </CardContent>
          </Card>
        </div>
      </div>
    );
  }
  if (exchanging) {
    return (
      <div className="flex min-h-svh flex-col items-center justify-center gap-3 bg-muted p-6 text-sm text-muted-foreground">
        <Spinner />
        <span role="status">正在进入 Hive 管理端</span>
      </div>
    );
  }
  return <>{children}</>;
}
