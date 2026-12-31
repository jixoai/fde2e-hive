// FDE2E Hive web —— /switch-account 页（accounts 壳内；Google 式切换已挂载账户）
//
// 五态：加载骨架 / 错误可重试 / 空（无挂载账户 → 去登录）/ 列表 / 切换中。
// 选账户 → POST /api/auth/switch → 有合法 redirectTo 时回 /authorize?redirectTo=…，否则回首页。
// 「使用其他账号登录」→ /login（保留合法 redirectTo）。
import { useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { ArrowLeftIcon, TriangleAlertIcon, UserRoundIcon } from "lucide-react";

import { AccountSwitcher } from "@/routes/account-switcher";
import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent } from "@/components/ui/card";
import { Skeleton } from "@/components/ui/skeleton";
import type { AuthAccountSummary } from "@/lib/api";
import { absoluteHiveRedirect, resolveRedirectTo } from "@/lib/entry";
import { errorMessage } from "@/lib/errors";
import { useMe, useMyAccounts, useSwitchAccount } from "@/lib/hooks";

export function SwitchAccountPage() {
  const navigate = useNavigate();
  const location = useLocation();
  const accounts = useMyAccounts();
  const me = useMe();
  const switchAccount = useSwitchAccount();
  const [busyAccountId, setBusyAccountId] = useState<string | null>(null);
  const [actionError, setActionError] = useState<string | null>(null);

  const redirectRaw = resolveRedirectTo(location.search);
  const redirectTo = redirectRaw === null ? null : absoluteHiveRedirect(redirectRaw);

  const onSelect = (account: AuthAccountSummary) => {
    if (switchAccount.isPending) return;
    setActionError(null);
    setBusyAccountId(account.accountId);
    void switchAccount
      .mutateAsync(account.accountId)
      .then(() => {
        setBusyAccountId(null);
        if (redirectTo !== null) {
          navigate(`/authorize?redirectTo=${encodeURIComponent(redirectTo)}`, { replace: true });
        } else {
          navigate("/", { replace: true });
        }
      })
      .catch((error: unknown) => {
        setBusyAccountId(null);
        setActionError(errorMessage(error));
      });
  };

  const onAddAccount = () => {
    /* /switch-account 位于 RequireAuth 内（必已登录）：进入 /login 必须带
       state.addAccount，否则 RedirectIfAuthenticated 会把登录表单弹回
       /authorize（有 redirectTo）或 /（无 redirectTo），「登录账号」成为死路。 */
    const state = { addAccount: true };
    if (redirectTo !== null) {
      navigate(`/login?redirectTo=${encodeURIComponent(redirectTo)}`, { state });
    } else {
      navigate("/login", { state });
    }
  };

  const activeAccountId = me.data?.account.id ?? null;

  return (
    <div className="mx-auto flex w-full max-w-md flex-col gap-4">
      <PageHeader
        title="切换账号"
        actions={
          <Button
            variant="ghost"
            size="sm"
            className="max-md:h-11 pointer-coarse:h-11"
            render={<Link to="/" />}
            nativeButton={false}
          >
            <ArrowLeftIcon data-icon="inline-start" />
            返回首页
          </Button>
        }
      />

      {accounts.isPending ? (
        <Card>
          <CardContent className="flex flex-col gap-2" role="status" aria-label="加载中">
            <Skeleton className="h-11 w-full rounded-lg" />
            <Skeleton className="h-11 w-full rounded-lg" />
            <Skeleton className="mt-1 h-8 w-full rounded-lg" />
          </CardContent>
        </Card>
      ) : accounts.isError ? (
        <Alert variant="destructive">
          <TriangleAlertIcon />
          <AlertTitle>账号列表加载失败</AlertTitle>
          <AlertDescription>
            {errorMessage(accounts.error)}
            <Button
              variant="outline"
              size="sm"
              className="ms-2 max-md:h-11 pointer-coarse:h-11"
              onClick={() => void accounts.refetch()}
            >
              重试
            </Button>
          </AlertDescription>
        </Alert>
      ) : accounts.data.items.length === 0 ? (
        <EmptyState
          icon={<UserRoundIcon />}
          title="还没有已挂载的账号"
          description="登录一个 FDE2E 账号即可在此切换。"
          action={
            <Button
              className="max-md:h-11 pointer-coarse:h-11"
              onClick={onAddAccount}
            >
              登录账号
            </Button>
          }
        />
      ) : (
        <>
          {actionError !== null ? (
            <Alert variant="destructive">
              <TriangleAlertIcon />
              <AlertTitle>切换失败</AlertTitle>
              <AlertDescription>{actionError}</AlertDescription>
            </Alert>
          ) : null}
          <Card>
            <CardContent>
              <AccountSwitcher
                accounts={accounts.data.items}
                activeAccountId={activeAccountId}
                busyAccountId={busyAccountId}
                disabled={switchAccount.isPending}
                onSelect={onSelect}
                onAddAccount={onAddAccount}
              />
            </CardContent>
          </Card>
        </>
      )}
    </div>
  );
}
