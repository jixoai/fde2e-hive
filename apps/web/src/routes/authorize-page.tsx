// FDE2E Hive web —— /authorize 授权确认页（accounts 域，FDE2E 应用＝hive 的刚性授权）
//
// 流程：带 redirectTo=<hive URL> 的登录入口（/login、/register、/forgot-password、带 redirectTo 的
// 已登录访问）一律导航到本页；用户核对「当前授权账户」与权限项，显式点击「允许」后才调
// POST /api/auth/sso/consent {redirectTo} 签发一次性 sso_code 并整页回跳 hive（附 ?sso_code=）。
// 「取消」→ POST /api/auth/sso/consent/deny（写拒绝审计）→ 回 hive 登录页 ?auth=denied 提示。
// 本页不出现任何自动调用 consent 的 effect：只有用户点击「允许」才签发。
import { useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { CheckIcon, ShieldCheckIcon, TriangleAlertIcon } from "lucide-react";

import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Avatar, AvatarFallback } from "@/components/ui/avatar";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import {
  Item,
  ItemContent,
  ItemGroup,
  ItemMedia,
  ItemTitle,
} from "@/components/ui/item";
import { Spinner } from "@/components/ui/spinner";
import { ApiError } from "@/lib/api";
import { absoluteHiveRedirect, appendSsoCode, hiveOrigin, resolveRedirectTo } from "@/lib/entry";
import { errorMessage } from "@/lib/errors";
import { assignExternal } from "@/lib/external-nav";
import { useMe, useSsoConsent, useSsoConsentDeny } from "@/lib/hooks";
import { FullPageLoading } from "@/routes/guards";

const PERMISSIONS = ["查看你的名字与用户名", "以这个账号登录 Hive 管理端"] as const;

function initialOf(name: string): string {
  return (name || "?").slice(0, 1).toUpperCase();
}

function BrandHeader() {
  return (
    <Link to="/" className="flex items-center gap-2 self-center font-medium">
      <AccountBrandMark />
      FDE2E
    </Link>
  );
}

function InvalidRequest({ message }: { message: string }) {
  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-md flex-col gap-6">
        <BrandHeader />
        <Card>
          <CardHeader>
            <CardTitle>授权请求无效</CardTitle>
          </CardHeader>
          <CardContent className="flex flex-col gap-4">
            <Alert variant="destructive">
              <TriangleAlertIcon />
              <AlertTitle>请重新发起登录</AlertTitle>
              <AlertDescription>{message}</AlertDescription>
            </Alert>
            <Button
              variant="outline"
              className="max-md:h-11 pointer-coarse:h-11"
              render={<Link to="/" />}
              nativeButton={false}
            >
              返回首页
            </Button>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}

function classifyConsentError(error: unknown): string {
  if (error instanceof ApiError && error.status === 403) {
    return "当前账号不能进入 Hive 管理端";
  }
  if (error instanceof ApiError && error.status === 400) {
    return "授权链接无效或已过期，请重新登录";
  }
  return errorMessage(error);
}

export function AuthorizePage() {
  const location = useLocation();
  const navigate = useNavigate();
  const me = useMe();
  const consent = useSsoConsent();
  const deny = useSsoConsentDeny();
  const [actionError, setActionError] = useState<string | null>(null);
  const [busy, setBusy] = useState<"allow" | "cancel" | null>(null);

  const redirectRaw = resolveRedirectTo(location.search);
  const redirectTo = redirectRaw === null ? null : absoluteHiveRedirect(redirectRaw);

  if (redirectTo === null) {
    return <InvalidRequest message="授权链接无效，请从 Hive 管理端重新发起登录。" />;
  }
  if (me.isPending || (me.isFetching && !me.data)) {
    return <FullPageLoading />;
  }
  if (me.isError || !me.data) {
    return <InvalidRequest message={me.isError ? errorMessage(me.error) : "登录状态已失效，请重新登录。"} />;
  }

  const account = me.data.account;
  const displayName = account.displayName || account.username || "";
  const switchQuery = `/switch-account?redirectTo=${encodeURIComponent(redirectTo)}`;
  const loginQuery = `/login?redirectTo=${encodeURIComponent(redirectTo)}`;
  /* 已登录的授权确认页要允许进入 /login 以挂载新账户：带 state.addAccount，
     否则 RedirectIfAuthenticated 会把 /login 直接弹回 /authorize（死循环）。 */
  const addAccountState = { addAccount: true };

  const onAllow = () => {
    if (busy !== null) return;
    setActionError(null);
    setBusy("allow");
    void consent
      .mutateAsync(redirectTo)
      .then((result) => {
        assignExternal(appendSsoCode(redirectTo, result.ssoCode));
      })
      .catch((error: unknown) => {
        setBusy(null);
        setActionError(classifyConsentError(error));
      });
  };

  const onCancel = () => {
    if (busy !== null) return;
    setActionError(null);
    setBusy("cancel");
    void deny
      .mutateAsync(redirectTo)
      .catch(() => undefined)
      .then(() => {
        assignExternal(`${hiveOrigin()}/login?auth=denied`);
      });
  };

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-md flex-col gap-6">
        <BrandHeader />
        <Card>
          <CardHeader>
            <CardTitle className="text-xl">授权 Hive 使用你的 FDE2E 账号</CardTitle>
            <CardDescription>当前授权账户</CardDescription>
          </CardHeader>
          <CardContent className="flex flex-col gap-5">
            <Item variant="outline">
              <ItemMedia>
                <Avatar size="lg">
                  <AvatarFallback className="font-medium">{initialOf(displayName)}</AvatarFallback>
                </Avatar>
              </ItemMedia>
              <ItemContent>
                <ItemTitle>{displayName}</ItemTitle>
                <span className="truncate text-xs text-muted-foreground">{account.username}</span>
              </ItemContent>
            </Item>

            <div className="flex flex-col gap-2">
              <p className="text-sm font-medium">将允许 Hive</p>
              <ItemGroup>
                {PERMISSIONS.map((permission) => (
                  <Item key={permission} variant="muted" size="sm">
                    <ItemMedia variant="icon">
                      <CheckIcon />
                    </ItemMedia>
                    <ItemContent>
                      <ItemTitle>{permission}</ItemTitle>
                    </ItemContent>
                  </Item>
                ))}
              </ItemGroup>
            </div>

            <div className="flex flex-wrap gap-2">
              <Button
                variant="outline"
                className="max-md:h-11 pointer-coarse:h-11"
                disabled={busy !== null}
                onClick={() => navigate(switchQuery)}
              >
                <ShieldCheckIcon data-icon="inline-start" />
                切换账号
              </Button>
              <Button
                variant="ghost"
                className="max-md:h-11 pointer-coarse:h-11"
                disabled={busy !== null}
                onClick={() => navigate(loginQuery, { state: addAccountState })}
              >
                使用其他账号登录
              </Button>
            </div>

            {actionError !== null ? (
              <Alert variant="destructive">
                <TriangleAlertIcon />
                <AlertTitle>授权失败</AlertTitle>
                <AlertDescription>{actionError}</AlertDescription>
              </Alert>
            ) : null}

            <div className="flex flex-col gap-2 sm:flex-row sm:justify-end">
              <Button
                variant="outline"
                className="max-md:h-11 pointer-coarse:h-11"
                disabled={busy !== null}
                onClick={onCancel}
              >
                {busy === "cancel" ? <Spinner data-icon="inline-start" /> : null}
                取消
              </Button>
              <Button
                className="max-md:h-11 pointer-coarse:h-11"
                disabled={busy !== null}
                onClick={onAllow}
              >
                {busy === "allow" ? <Spinner data-icon="inline-start" /> : null}
                允许
              </Button>
            </div>
          </CardContent>
        </Card>
      </div>
    </div>
  );
}
