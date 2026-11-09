// FDE2E Hive web —— /login 页（收编 shadcn 官方 block login-03 的 page 壳）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/login-03.json（page.tsx）
// 机械适配：IconPlaceholder → 本仓品牌标识单源 BrandMark（lucide ShapesIcon 单色）；import 路径改本仓别名。
// 业务接线：登录表单（统一失败文案/限流提示/强改密跳转）＋按注册策略显隐注册入口。
import { Link } from "react-router";

import { BrandMark } from "@/components/blocks/brand-mark";
import { LoginForm } from "@/components/blocks/login-form";
import { useRegistrationPolicy } from "@/lib/hooks";

export function LoginPage() {
  const policy = useRegistrationPolicy();
  const showRegisterLink = !policy.isSuccess || policy.data.mode !== "closed";

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6 md:p-10">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <Link to="/" className="flex items-center gap-2 self-center font-medium">
          <BrandMark />
          FDE2E Hive
        </Link>
        <LoginForm />
        {!showRegisterLink && (
          <p className="px-6 text-center text-sm text-muted-foreground">
            当前平台未开放注册，如需账号请联系管理员。
          </p>
        )}
      </div>
    </div>
  );
}
