// FDE2E Hive web —— 找回密码（change feat-hive-password-reset-ui）
//
// 两步：邮箱 → 验证码 + 新密码。发送阶段服务端始终 202，页面使用反枚举文案；
// 成功后旧会话/令牌由服务端吊销，前端回登录页。
import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { ArrowLeftIcon } from "lucide-react";
import { toast } from "sonner";

import { BrandMark } from "@/components/blocks/brand-mark";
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
import { usePasswordEmailStart, usePasswordEmailVerify } from "@/lib/hooks";

type Errors = {
  email?: string;
  code?: string;
  password?: string;
  confirm?: string;
};

const PASSWORD_MIN = 10;

export function ForgotPasswordPage() {
  const navigate = useNavigate();
  const start = usePasswordEmailStart();
  const verify = usePasswordEmailVerify();

  const [step, setStep] = useState<"request" | "verify">("request");
  const [email, setEmail] = useState("");
  const [code, setCode] = useState("");
  const [password, setPassword] = useState("");
  const [confirm, setConfirm] = useState("");
  const [showPassword, setShowPassword] = useState(false);
  const [errors, setErrors] = useState<Errors>({});
  const [formError, setFormError] = useState<string | null>(null);

  const requestCode = async () => {
    setFormError(null);
    const value = email.trim();
    if (!value || !value.includes("@")) {
      setErrors({ email: "请输入已绑定的邮箱地址" });
      return;
    }
    setErrors({});
    try {
      await start.mutateAsync(value);
      setEmail(value);
      setStep("verify");
      toast.success("如果该邮箱已绑定账号，验证码已发送");
    } catch (error) {
      setFormError(errorMessage(error));
    }
  };

  const resetPassword = async () => {
    setFormError(null);
    const next: Errors = {};
    if (!/^\d{6}$/.test(code.trim())) next.code = "请输入 6 位数字验证码";
    if (password.length < PASSWORD_MIN || password.length > 128) {
      next.password = `密码需为 ${PASSWORD_MIN}–128 位`;
    }
    if (confirm !== password) next.confirm = "两次输入的密码不一致";
    setErrors(next);
    if (Object.keys(next).length > 0) return;
    try {
      await verify.mutateAsync({ email, code: code.trim(), newPassword: password });
      toast.success("密码已重置，请使用新密码登录");
      navigate("/login", { replace: true });
    } catch (error) {
      setFormError(errorMessage(error));
    }
  };

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <div className="flex items-center justify-center gap-2 font-medium">
          <BrandMark />
          <span>FDE2E Hive</span>
        </div>

        <Card>
          <CardHeader className="text-center">
            <CardTitle className="text-xl">找回密码</CardTitle>
            <CardDescription>
              {step === "request"
                ? "输入账号已绑定的邮箱，我们会发送 6 位验证码。"
                : `验证码已发送至 ${email}，请输入验证码并设置新密码。`}
            </CardDescription>
          </CardHeader>
          <CardContent>
            <FieldGroup>
              {formError ? (
                <Alert variant="destructive">
                  <AlertTitle>操作失败</AlertTitle>
                  <AlertDescription>{formError}</AlertDescription>
                </Alert>
              ) : null}

              <Field data-invalid={errors.email ? true : undefined}>
                <FieldLabel htmlFor="reset-email">邮箱</FieldLabel>
                <Input
                  id="reset-email"
                  type="email"
                  autoComplete="email"
                  placeholder="name@example.com"
                  value={email}
                  readOnly={step === "verify"}
                  aria-invalid={errors.email ? true : undefined}
                  onChange={(event) => setEmail(event.target.value)}
                />
                <FieldDescription>
                  验证码只发送到已绑定且 active 的邮箱；未绑定也会返回同样的提示。
                </FieldDescription>
                <FieldError errors={errors.email ? [{ message: errors.email }] : undefined} />
              </Field>

              {step === "verify" ? (
                <>
                  <Field data-invalid={errors.code ? true : undefined}>
                    <FieldLabel htmlFor="reset-code">验证码</FieldLabel>
                    <Input
                      id="reset-code"
                      inputMode="numeric"
                      autoComplete="one-time-code"
                      maxLength={6}
                      placeholder="6 位数字"
                      value={code}
                      aria-invalid={errors.code ? true : undefined}
                      onChange={(event) => setCode(event.target.value.replace(/\D/g, ""))}
                    />
                    <FieldError errors={errors.code ? [{ message: errors.code }] : undefined} />
                  </Field>
                  <Field data-invalid={errors.password ? true : undefined}>
                    <FieldLabel htmlFor="reset-password">新密码</FieldLabel>
                    <Input
                      id="reset-password"
                      type={showPassword ? "text" : "password"}
                      autoComplete="new-password"
                      value={password}
                      aria-invalid={errors.password ? true : undefined}
                      onChange={(event) => setPassword(event.target.value)}
                    />
                    <FieldDescription>
                      {PASSWORD_MIN}–128 位；建议使用密码管理器生成。
                    </FieldDescription>
                    <FieldError
                      errors={errors.password ? [{ message: errors.password }] : undefined}
                    />
                  </Field>
                  <Field data-invalid={errors.confirm ? true : undefined}>
                    <FieldLabel htmlFor="reset-confirm">确认新密码</FieldLabel>
                    <Input
                      id="reset-confirm"
                      type={showPassword ? "text" : "password"}
                      autoComplete="new-password"
                      value={confirm}
                      aria-invalid={errors.confirm ? true : undefined}
                      onChange={(event) => setConfirm(event.target.value)}
                    />
                    <FieldError
                      errors={errors.confirm ? [{ message: errors.confirm }] : undefined}
                    />
                  </Field>
                  <Button
                    type="button"
                    variant="ghost"
                    size="sm"
                    onClick={() => setShowPassword((value) => !value)}
                  >
                    {showPassword ? "隐藏密码" : "显示密码"}
                  </Button>
                </>
              ) : null}

              <Field>
                <Button
                  type="button"
                  onClick={step === "request" ? () => void requestCode() : () => void resetPassword()}
                  disabled={start.isPending || verify.isPending}
                >
                  {start.isPending || verify.isPending ? <Spinner data-icon="inline-start" /> : null}
                  {step === "request" ? "发送验证码" : "重置密码"}
                </Button>
              </Field>

              {step === "verify" ? (
                <div className="flex flex-col items-center gap-2 text-sm text-muted-foreground">
                  <Button
                    type="button"
                    variant="link"
                    size="sm"
                    disabled={start.isPending}
                    onClick={() => void requestCode()}
                  >
                    重新发送验证码
                  </Button>
                  <button
                    type="button"
                    className="underline underline-offset-4 hover:text-foreground"
                    onClick={() => {
                      setStep("request");
                      setCode("");
                      setErrors({});
                      setFormError(null);
                    }}
                  >
                    修改邮箱
                  </button>
                </div>
              ) : null}
            </FieldGroup>
          </CardContent>
        </Card>

        <Button variant="ghost" size="sm" render={<Link to="/login" />} nativeButton={false}>
          <ArrowLeftIcon data-icon="inline-start" />
          返回登录
        </Button>
      </div>
    </div>
  );
}
