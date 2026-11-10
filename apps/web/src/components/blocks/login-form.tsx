// FDE2E Hive web —— 登录表单（收编 shadcn 官方 block login-03 的 LoginForm）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/login-03.json（components/login-form.tsx）
// 机械适配：import 路径改本仓别名（@/components/ui/*）。
// 业务接线（允许的组合层）：RHF + zod resolver；字段按 Hive 契约改为 username/password；
//   官方 Alert 呈现统一失败文案（design §5「错误不泄露账号存在性」）与限流提示；
//   成功后按 mustChangePassword 跳转（design §3.4）。官方 Card 骨架逐字保留。
//   口径补充：用户名说明（域名前缀关系）与「忘记密码 → 联系管理员重置」人话指引。
import { useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { useLocation, useNavigate } from "react-router";
import { z } from "zod";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Field, FieldDescription, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage } from "@/lib/errors";
import { useLogin } from "@/lib/hooks";
import { cn } from "@/lib/utils";

const schema = z.object({
  username: z.string().min(1, "请输入用户名").max(64, "用户名过长"),
  password: z.string().min(1, "请输入密码").max(256, "密码过长"),
});

type LoginFormValues = z.infer<typeof schema>;

export function LoginForm({ className, ...props }: React.ComponentProps<"div">) {
  const navigate = useNavigate();
  const location = useLocation();
  const login = useLogin();
  const [serverError, setServerError] = useState<string | null>(null);
  const form = useForm<LoginFormValues>({
    resolver: zodResolver(schema),
    defaultValues: { username: "", password: "" },
    mode: "onBlur",
  });

  const onSubmit = form.handleSubmit(async (values) => {
    setServerError(null);
    try {
      const result = await login.mutateAsync(values);
      if (result.mustChangePassword) {
        navigate("/change-password", { replace: true });
        return;
      }
      const from = (location.state as { from?: string } | null)?.from;
      navigate(from && from !== "/login" ? from : "/", { replace: true });
    } catch (error) {
      setServerError(errorMessage(error));
    }
  });

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card>
        <CardHeader className="text-center">
          <CardTitle className="text-xl">欢迎回来</CardTitle>
          <CardDescription>使用 Hive 用户名登录</CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={onSubmit} noValidate>
            <FieldGroup>
              {serverError && (
                <Alert variant="destructive">
                  <AlertTitle>登录失败</AlertTitle>
                  <AlertDescription>{serverError}</AlertDescription>
                </Alert>
              )}
              <Field data-invalid={form.formState.errors.username ? true : undefined}>
                <FieldLabel htmlFor="username">用户名</FieldLabel>
                <Input
                  id="username"
                  type="text"
                  placeholder="例如 zhangsan"
                  autoComplete="username"
                  required
                  aria-describedby="username-hint"
                  aria-invalid={form.formState.errors.username ? true : undefined}
                  {...form.register("username")}
                />
                <FieldDescription id="username-hint">
                  用户名不是邮箱；它同时是域名的一部分（形如 app-你的用户名.site.fde2e.com）。
                </FieldDescription>
                <FieldError
                  errors={form.formState.errors.username ? [form.formState.errors.username] : undefined}
                />
              </Field>
              <Field data-invalid={form.formState.errors.password ? true : undefined}>
                <FieldLabel htmlFor="password">密码</FieldLabel>
                <Input
                  id="password"
                  type="password"
                  autoComplete="current-password"
                  required
                  aria-describedby="password-hint"
                  aria-invalid={form.formState.errors.password ? true : undefined}
                  {...form.register("password")}
                />
                <FieldDescription id="password-hint">
                  忘记密码？请联系管理员重置初始密码，重置后首次登录需要立即修改。
                </FieldDescription>
                <FieldError
                  errors={form.formState.errors.password ? [form.formState.errors.password] : undefined}
                />
              </Field>
              <Field>
                <Button type="submit" disabled={login.isPending}>
                  {login.isPending && <Spinner data-icon="inline-start" />}
                  登录
                </Button>
              </Field>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
