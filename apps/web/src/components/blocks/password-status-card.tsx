// FDE2E Hive web —— 登录与安全页「密码」状态卡（上次更新于 + 修改密码就地展开表单）
//
// 状态：非编辑态显示「上次更新于 <日期>」+「修改密码」按钮；点击就地展开当前密码/新密码/
// 确认新密码表单（更新密码/取消）；成功后就地显示「密码已更新」。校验规则与
// ChangePasswordForm 同源（10–128 位、两次一致、不得与当前密码相同）。
// 强制改密场景仍走独立 /change-password 页（ChangePasswordForm forced 不变）。
import { useEffect, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { CircleCheckIcon, LockIcon } from "lucide-react";
import { z } from "zod";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import {
  Field,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage } from "@/lib/errors";
import { formatDateTime } from "@/lib/format";
import { useChangePassword, useMe } from "@/lib/hooks";

const PASSWORD_MIN = 10;
const PASSWORD_MAX = 128;
const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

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

export function PasswordStatusCard() {
  const me = useMe();
  const changePassword = useChangePassword();
  const [editing, setEditing] = useState(false);
  const [succeeded, setSucceeded] = useState(false);
  const [serverError, setServerError] = useState<string | null>(null);
  const passwordUpdatedAt = me.data?.account.passwordUpdatedAt ?? null;
  /* 改密成功触发 auth 失效与 me 移除重取，期间 me.data 短暂为空：保留最近一次已知
     时间戳，避免「上次更新于」闪现「—」；新 me 返回后立即覆盖（若为 null 则如实清空）。 */
  const hasMe = me.data !== undefined;
  const [shownUpdatedAt, setShownUpdatedAt] = useState<string | null>(passwordUpdatedAt);
  useEffect(() => {
    if (passwordUpdatedAt) setShownUpdatedAt(passwordUpdatedAt);
    else if (hasMe) setShownUpdatedAt(null);
  }, [passwordUpdatedAt, hasMe]);
  const form = useForm<ChangePasswordValues>({
    resolver: zodResolver(schema),
    defaultValues: { oldPassword: "", newPassword: "", confirmPassword: "" },
    mode: "onBlur",
  });

  const openForm = () => {
    setEditing(true);
    setSucceeded(false);
    setServerError(null);
    form.reset({ oldPassword: "", newPassword: "", confirmPassword: "" });
  };

  const closeForm = () => {
    setEditing(false);
    setServerError(null);
    form.reset({ oldPassword: "", newPassword: "", confirmPassword: "" });
  };

  const onSubmit = form.handleSubmit(async (values) => {
    setServerError(null);
    try {
      await changePassword.mutateAsync({
        oldPassword: values.oldPassword,
        newPassword: values.newPassword,
      });
      setEditing(false);
      setSucceeded(true);
      form.reset({ oldPassword: "", newPassword: "", confirmPassword: "" });
    } catch (error) {
      setServerError(errorMessage(error));
    }
  });

  return (
    <Card>
      <CardHeader>
        <CardTitle className="text-base">密码</CardTitle>
      </CardHeader>
      <CardContent className="flex flex-col gap-3">
        {succeeded && !editing ? (
          <p role="status" className="flex items-center gap-1.5 text-sm text-success">
            <CircleCheckIcon className="size-4" aria-hidden="true" />
            密码已更新
          </p>
        ) : null}

        {editing ? (
          <form onSubmit={onSubmit} noValidate>
            <FieldGroup>
              {serverError && (
                <Alert variant="destructive">
                  <AlertTitle>修改失败</AlertTitle>
                  <AlertDescription>{serverError}</AlertDescription>
                </Alert>
              )}
              <Field data-invalid={form.formState.errors.oldPassword ? true : undefined}>
                <FieldLabel htmlFor="security-old-password">当前密码</FieldLabel>
                <Input
                  id="security-old-password"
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
                <FieldLabel htmlFor="security-new-password">新密码</FieldLabel>
                <Input
                  id="security-new-password"
                  type="password"
                  autoComplete="new-password"
                  required
                  aria-invalid={form.formState.errors.newPassword ? true : undefined}
                  {...form.register("newPassword")}
                />
                <FieldError
                  errors={
                    form.formState.errors.newPassword ? [form.formState.errors.newPassword] : undefined
                  }
                />
              </Field>
              <Field data-invalid={form.formState.errors.confirmPassword ? true : undefined}>
                <FieldLabel htmlFor="security-confirm-new-password">确认新密码</FieldLabel>
                <Input
                  id="security-confirm-new-password"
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
                <div className="flex flex-wrap items-center gap-2">
                  <Button
                    type="submit"
                    variant="outline"
                    className={TOUCH_BUTTON}
                    disabled={changePassword.isPending}
                  >
                    {changePassword.isPending && <Spinner data-icon="inline-start" />}
                    更新密码
                  </Button>
                  <Button
                    type="button"
                    variant="ghost"
                    className={TOUCH_BUTTON}
                    onClick={closeForm}
                    disabled={changePassword.isPending}
                  >
                    取消
                  </Button>
                </div>
              </Field>
            </FieldGroup>
          </form>
        ) : (
          <>
            <p className="text-sm text-muted-foreground">
              上次更新于 {formatDateTime(shownUpdatedAt ?? passwordUpdatedAt)}
            </p>
            <div>
              <Button
                variant="outline"
                size="sm"
                className={TOUCH_BUTTON}
                onClick={openForm}
              >
                <LockIcon data-icon="inline-start" />
                修改密码
              </Button>
            </div>
          </>
        )}
      </CardContent>
    </Card>
  );
}
