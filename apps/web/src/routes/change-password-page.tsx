// FDE2E Hive web —— /change-password 页（强制改密门的前端对偶；accounts 域承载）
// 未登录 → /login（hive 域跳 accounts）；mustChangePassword=true → 强制模式；已登录未强制 → 普通改密。
import { Link } from "react-router";

import { AccountBrandMark } from "@/components/blocks/account-brand-mark";
import { ChangePasswordForm } from "@/components/blocks/change-password-form";
import { useMe } from "@/lib/hooks";

export function ChangePasswordPage() {
  const me = useMe();
  const forced = me.data?.mustChangePassword === true;

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <Link to="/" className="flex items-center gap-2 self-center font-medium">
          <AccountBrandMark />
          FDE2E
        </Link>
        <ChangePasswordForm forced={forced} />
        {!forced && (
          <Link
            to="/account"
            className="self-center text-sm text-muted-foreground underline underline-offset-4 hover:text-foreground"
          >
            返回我的账号
          </Link>
        )}
      </div>
    </div>
  );
}
