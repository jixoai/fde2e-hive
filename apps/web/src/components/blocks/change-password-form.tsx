// FDE2E Hive web —— 改密表单（官方 Field 族组合，design §0「强改密＝Field 族组合」）
//
// 组合层（官方底座件拼装）：Card（signup-03 同款卡片骨架）+ Field/FieldGroup/FieldLabel/
//   FieldError/FieldDescription + Alert + Button + Spinner；无手写仿制组件。
// 契约：POST /api/auth/password { oldPassword, newPassword }；成功后 mustChangePassword 清除、
//   他端会话全吊销（design §3.4），本页展示成功态并跳转账户中心。
import { useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { useNavigate } from "react-router";
import { CircleCheckIcon } from "lucide-react";
import { z } from "zod";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage } from "@/lib/errors";
import { useChangePassword } from "@/lib/hooks";
import { cn } from "@/lib/utils";

const PASSWORD_MIN = 10;
const PASSWORD_MAX = 128;

const schema = z
  .object({
    oldPassword: z.string().min(1, "请输入当前密码").max(256, "密码过长"),
    newPassword: z
      .string()
      .min(PASSWORD_MIN, `新密码至少 ${PASSWORD_MIN} 位`)
      .max(PASSWORD_MAX, `新密码最长 ${PASSWORD_MAX} 位`),
    confirmPassword: z.string(),
  })
  .superRefine((values, ctx) => {
    if (values.newPassword !== values.confirmPassword) {
      ctx.addIssue({ code: "custom", path: ["confirmPassword"], message: "两次输入的新密码不一致" });
    }
    if (values.newPassword === values.oldPassword) {
      ctx.addIssue({ code: "custom", path: ["newPassword"], message: "新密码不能与当前密码相同" });
    }
  });

type ChangePasswordValues = z.infer<typeof schema>;

export function ChangePasswordForm({
  forced,
  className,
  ...props
}: {
  /** 强制改密场景（内部账号首登）：展示警示横幅与“完成”语义 */
  forced: boolean;
} & React.ComponentProps<"div">) {
  const navigate = useNavigate();
  const changePassword = useChangePassword();
  const [serverError, setServerError] = useState<string | null>(null);
  const [succeeded, setSucceeded] = useState(false);
  const form = useForm<ChangePasswordValues>({
    resolver: zodResolver(schema),
    defaultValues: { oldPassword: "", newPassword: "", confirmPassword: "" },
    mode: "onBlur",
  });

  const onSubmit = form.handleSubmit(async (values) => {
    setServerError(null);
    try {
      await changePassword.mutateAsync({
        oldPassword: values.oldPassword,
        newPassword: values.newPassword,
      });
      setSucceeded(true);
    } catch (error) {
      setServerError(errorMessage(error));
    }
  });

  if (succeeded) {
    return (
      <div className={cn("flex flex-col gap-6", className)} {...props}>
        <Card>
          <CardHeader className="text-center">
            <CardTitle className="text-xl">密码已更新</CardTitle>
            <CardDescription>其他设备上的会话已全部退出登录</CardDescription>
          </CardHeader>
          <CardContent>
            <FieldGroup>
              <Field>
                <Button
                  type="button"
                  onClick={() => {
                    navigate("/", { replace: true });
                  }}
                >
                  <CircleCheckIcon data-icon="inline-start" />
                  进入账户中心
                </Button>
              </Field>
            </FieldGroup>
          </CardContent>
        </Card>
      </div>
    );
  }

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card>
        <CardHeader className="text-center">
          <CardTitle className="text-xl">
            {forced ? "首次登录：请修改初始密码" : "修改密码"}
          </CardTitle>
          <CardDescription>
            {forced
              ? "为保障账号安全，修改初始密码后才能使用其他功能"
              : "修改后其他设备上的会话将全部失效"}
          </CardDescription>
        </CardHeader>
        <CardContent>
          <form onSubmit={onSubmit} noValidate>
            <FieldGroup>
              {forced && (
                <Alert>
                  <AlertTitle>需要先完成此步骤</AlertTitle>
                  <AlertDescription>
                    当前为管理员发放的初始密码，请在有效期内设置你的新密码。
                  </AlertDescription>
                </Alert>
              )}
              {serverError && (
                <Alert variant="destructive">
                  <AlertTitle>修改失败</AlertTitle>
                  <AlertDescription>{serverError}</AlertDescription>
                </Alert>
              )}
              <Field data-invalid={form.formState.errors.oldPassword ? true : undefined}>
                <FieldLabel htmlFor="old-password">当前密码</FieldLabel>
                <Input
                  id="old-password"
                  type="password"
                  autoComplete="current-password"
                  required
                  aria-invalid={form.formState.errors.oldPassword ? true : undefined}
                  {...form.register("oldPassword")}
                />
                <FieldError
                  errors={
                    form.formState.errors.oldPassword ? [form.formState.errors.oldPassword] : undefined
                  }
                />
              </Field>
              <Field data-invalid={form.formState.errors.newPassword ? true : undefined}>
                <FieldLabel htmlFor="new-password">新密码</FieldLabel>
                <Input
                  id="new-password"
                  type="password"
                  autoComplete="new-password"
                  required
                  aria-invalid={form.formState.errors.newPassword ? true : undefined}
                  {...form.register("newPassword")}
                />
                <FieldDescription>10-128 位，无需特殊符号</FieldDescription>
                <FieldError
                  errors={
                    form.formState.errors.newPassword ? [form.formState.errors.newPassword] : undefined
                  }
                />
              </Field>
              <Field data-invalid={form.formState.errors.confirmPassword ? true : undefined}>
                <FieldLabel htmlFor="confirm-new-password">确认新密码</FieldLabel>
                <Input
                  id="confirm-new-password"
                  type="password"
                  autoComplete="new-password"
                  required
                  aria-invalid={form.formState.errors.confirmPassword ? true : undefined}
                  {...form.register("confirmPassword")}
                />
                <FieldError
                  errors={
                    form.formState.errors.confirmPassword
                      ? [form.formState.errors.confirmPassword]
                      : undefined
                  }
                />
              </Field>
              <Field>
                <Button type="submit" disabled={changePassword.isPending}>
                  {changePassword.isPending && <Spinner data-icon="inline-start" />}
                  {forced ? "设置新密码并继续" : "确认修改"}
                </Button>
              </Field>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}
