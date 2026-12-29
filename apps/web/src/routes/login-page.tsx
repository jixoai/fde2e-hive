// FDE2E Hive web —— /login 页（accounts 统一登录中心；不区分 realm）
//
// 品牌＝FDE2E（登录 FDE2E）；同一表单对 internal/external 一致。注册入口只按公开注册策略呈现。
// 布局按修订设计：顶栏品牌 + 居中登录卡（无营销介绍段落）。
import { Link } from "react-router";

import { BrandMark } from "@/components/blocks/brand-mark";
import { LoginForm } from "@/components/blocks/login-form";
import { useRegistrationPolicy } from "@/lib/hooks";

export function LoginPage() {
  const policy = useRegistrationPolicy();
  const showRegisterLink = !policy.isSuccess || policy.data.mode !== "closed";
  const inviteOnly = policy.isSuccess && policy.data.mode === "invite";

  return (
    <div className="flex min-h-svh flex-col bg-muted">
      <header className="flex h-16 shrink-0 items-center px-4 lg:px-6">
        <Link to="/" className="flex items-center gap-2 font-medium">
          <BrandMark />
          <span>FDE2E</span>
        </Link>
      </header>
      <main className="flex flex-1 flex-col items-center justify-center gap-6 p-6 md:p-10">
        <div className="flex w-full max-w-sm flex-col gap-6">
          <LoginForm />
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
