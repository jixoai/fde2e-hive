// FDE2E Hive web —— 找回密码（accounts 统一登录中心；不区分 realm）
//
// 两步：工作邮箱 → 验证码 + 新密码；发送阶段服务端始终 202（反枚举文案）。
// 没有工作邮箱（外部客户/组织成员）走管理员重置引导（design §3.1 / password-reset spec）。
import { useState } from "react";
import { Link, useNavigate } from "react-router";
import { ArrowLeftIcon } from "lucide-react";
import { toast } from "sonner";

import { BrandMark } from "@/components/blocks/brand-mark";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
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

  const [step, setStep] = useState<"request" | "verify" | "admin">("request");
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

  const reset = () => {
    setStep("request");
    setCode("");
    setErrors({});
    setFormError(null);
  };

  return (
    <div className="flex min-h-svh flex-col items-center justify-center gap-6 bg-muted p-6">
      <div className="flex w-full max-w-sm flex-col gap-6">
        <Link to="/" className="flex items-center gap-2 self-center font-medium">
          <BrandMark />
          <span>FDE2E</span>
        </Link>

        <Card>
          <CardHeader>
            <CardTitle className="text-2xl font-semibold">找回密码</CardTitle>
          </CardHeader>
          <CardContent>
            {step === "admin" ? (
              <div className="flex flex-col gap-4">
                <Alert>
                  <AlertTitle>没有工作邮箱时联系管理员重置</AlertTitle>
                  <AlertDescription>管理员重置后会告知你新的初始密码。</AlertDescription>
                </Alert>
                <ol className="flex list-decimal flex-col gap-2 pl-5 text-sm text-muted-foreground">
                  <li>联系组织所有者或管理员，说明需要重置密码。</li>
                  <li>管理员设置新的初始密码。</li>
                  <li>用新密码登录后按提示设置自己的密码。</li>
                </ol>
                <Button onClick={() => navigate("/login", { replace: true })}>返回登录</Button>
                <Button variant="link" size="sm" className="self-center" onClick={reset}>
                  使用工作邮箱找回
                </Button>
              </div>
            ) : (
              <FieldGroup>
                {formError ? (
                  <Alert variant="destructive">
                    <AlertTitle>操作失败</AlertTitle>
                    <AlertDescription>{formError}</AlertDescription>
                  </Alert>
                ) : null}

                <Field data-invalid={errors.email ? true : undefined}>
                  <FieldLabel htmlFor="reset-email">工作邮箱</FieldLabel>
                  <Input
                    id="reset-email"
                    type="email"
                    autoComplete="email"
                    placeholder="name@fde2e.com"
                    value={email}
                    readOnly={step === "verify"}
                    aria-invalid={errors.email ? true : undefined}
                    onChange={(event) => setEmail(event.target.value)}
                  />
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
                        placeholder="10–128 位新密码"
                        value={password}
                        aria-invalid={errors.password ? true : undefined}
                        onChange={(event) => setPassword(event.target.value)}
                      />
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
                        placeholder="再次输入新密码"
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
                      className="self-start"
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
                    <Button type="button" variant="link" size="sm" onClick={reset}>
                      修改邮箱
                    </Button>
                  </div>
                ) : (
                  <Button
                    type="button"
                    variant="link"
                    size="sm"
                    className="self-center"
                    onClick={() => setStep("admin")}
                  >
                    没有工作邮箱？联系管理员重置
                  </Button>
                )}
              </FieldGroup>
            )}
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
