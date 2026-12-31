// FDE2E Hive web —— /login 页（accounts 统一登录中心；不区分 realm）
//
// 品牌＝FDE2E（登录 FDE2E）；同一表单对 internal/external 一致。注册入口只按公开注册策略呈现。
// 布局按修订设计：顶栏品牌 + 居中登录卡（无营销介绍段落）。
// 已挂载账户（GET /api/auth/accounts 有有效条目）时先展示账户选择（Google 式），
// 「使用其他账号登录」/「添加账号」切到登录表单；无挂载账户直接登录表单。
// 带 redirectTo（来自 hive）时选定账户后去 /authorize 授权确认页（不自动签发 sso_code）。
import { useState } from "react";
import { Link, useLocation, useNavigate } from "react-router";
import { ArrowLeftIcon } from "lucide-react";

import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { LoginForm } from "@/components/blocks/login-form";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Spinner } from "@/components/ui/spinner";
import type { AuthAccountSummary } from "@/lib/api";
import { absoluteHiveRedirect, resolveRedirectTo } from "@/lib/entry";
import { errorMessage } from "@/lib/errors";
import { useMyAccounts, useRegistrationPolicy, useSwitchAccount } from "@/lib/hooks";
import { AccountSwitcher } from "@/routes/account-switcher";

export function LoginPage() {
  const navigate = useNavigate();
  const location = useLocation();
  const policy = useRegistrationPolicy();
  const accounts = useMyAccounts();
  const switchAccount = useSwitchAccount();
  const [showForm, setShowForm] = useState(
    () => (location.state as { addAccount?: boolean } | null)?.addAccount === true,
  );
  const [dismissed, setDismissed] = useState(false);

  const [busyAccountId, setBusyAccountId] = useState<string | null>(null);
  const [switchError, setSwitchError] = useState<string | null>(null);

  const showRegisterLink = !policy.isSuccess || policy.data.mode !== "closed";
  const inviteOnly = policy.isSuccess && policy.data.mode === "invite";

  const redirectRaw = resolveRedirectTo(location.search);
  const redirectTo = redirectRaw === null ? null : absoluteHiveRedirect(redirectRaw);
  const items: AuthAccountSummary[] = accounts.isSuccess ? accounts.data.items : [];
  const hasAccounts = items.length > 0;
  const activeAccountId = items.find((account) => account.active)?.accountId ?? null;

  const onSelect = (account: AuthAccountSummary) => {
    if (switchAccount.isPending) return;
    setSwitchError(null);
    setBusyAccountId(account.accountId);
    void switchAccount
      .mutateAsync(account.accountId)
      .then(() => {
        setBusyAccountId(null);
        if (redirectTo !== null) {
          navigate(`/authorize?redirectTo=${encodeURIComponent(redirectTo)}`, { replace: true });
          return;
        }
        const from = (location.state as { from?: string } | null)?.from;
        navigate(from && from !== "/login" ? from : "/", { replace: true });
      })
      .catch((error: unknown) => {
        setBusyAccountId(null);
        setSwitchError(errorMessage(error));
      });
  };

  return (
    <div className="flex min-h-svh flex-col bg-muted">
      <header className="flex h-16 shrink-0 items-center px-4 lg:px-6">
        <Link to="/" className="flex items-center gap-2 font-medium">
          <AccountBrandMark />
          <span>FDE2E</span>
        </Link>
      </header>
      <main className="flex flex-1 flex-col items-center justify-center gap-6 p-6 md:p-10">
        <div className="flex w-full max-w-sm flex-col gap-6">
          {accounts.isPending ? (
            <Card>
              <CardHeader>
                <CardTitle className="text-2xl font-semibold">登录 FDE2E</CardTitle>
              </CardHeader>
              <CardContent className="flex items-center justify-center py-6 text-muted-foreground">
                <Spinner />
              </CardContent>
            </Card>
          ) : hasAccounts && !showForm && !dismissed ? (
            <Card>
              <CardHeader>
                <CardTitle className="text-2xl font-semibold">选择账号</CardTitle>
              </CardHeader>
              <CardContent className="flex flex-col gap-3">
                {switchError !== null ? (
                  <p role="alert" className="text-sm text-destructive">
                    {switchError}
                  </p>
                ) : null}
                <AccountSwitcher
                  accounts={items}
                  activeAccountId={activeAccountId}
                  busyAccountId={busyAccountId}
                  disabled={switchAccount.isPending}
                  onSelect={onSelect}
                  onAddAccount={() => {
                    setShowForm(true);
                    setDismissed(true);
                  }}
                />
              </CardContent>
            </Card>
          ) : (
            <>
              {showForm && hasAccounts ? (
                <Button
                  variant="ghost"
                  size="sm"
                  className="self-start max-md:h-11 pointer-coarse:h-11"
                  onClick={() => {
                    setShowForm(false);
                    setDismissed(false);
                  }}
                >
                  <ArrowLeftIcon data-icon="inline-start" />
                  返回账号选择
                </Button>
              ) : null}
              <LoginForm />
            </>
          )}
          {showRegisterLink ? (
            <p className="px-6 text-center text-sm text-muted-foreground">
              {inviteOnly ? "当前仅支持邀请注册。" : "还没有账号？"}{" "}
              <Link
                to="/register"
                className="text-foreground underline underline-offset-4 hover:text-primary"
              >
                {inviteOnly ? "使用邀请码注册" : "创建账号"}
              </Link>
            </p>
          ) : (
            <p className="px-6 text-center text-sm text-muted-foreground">
              当前未开放注册，请联系管理员开通账号。
            </p>
          )}
        </div>
      </main>
    </div>
  );
}
