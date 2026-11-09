// FDE2E Hive web —— /change-password 页（强制改密门的前端对偶）
// 未登录 → /login；mustChangePassword=true → 强制模式；已登录未强制 → 普通改密亦可。
import { ShapesIcon } from "lucide-react";
import { Link } from "react-router";

import { ChangePasswordForm } from "@/components/blocks/change-password-form";
import { useMe } from "@/lib/hooks";

export function ChangePasswordPage() {
  const me = useMe();
  const forced = me.data?.mustChangePassword === true;

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <Link to="/" className="flex items-center gap-2 self-center font-medium">
          <div className="flex size-6 items-center justify-center rounded-md bg-primary text-primary-foreground">
            <ShapesIcon className="size-4" />
          </div>
          FDE2E Hive
        </Link>
        <ChangePasswordForm forced={forced} />
        {!forced && (
          <p className="px-6 text-center text-sm text-muted-foreground">
            想返回？<Link to="/">回到账户中心</Link>
          </p>
        )}
      </div>
    </div>
  );
}
