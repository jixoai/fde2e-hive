// FDE2E Hive web —— 登录表单（收编 shadcn 官方 block login-03 的 LoginForm）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/login-03.json（components/login-form.tsx）
// 机械适配：import 路径改本仓别名（@/components/ui/*）。
// 业务接线（change phase2-hive-auth）：双模式登录——
//   - 默认 Tab「用户登录」：普通用户（kind=user，无邮箱功能），用户名+密码，loginType=user；
//     不显示邮箱验证码入口与忘记密码链接。
//   - 可切「企业账号登录」：企业账号（kind=personal|sub，账号管理面），loginType=enterprise，
//     保留邮箱验证码登录与忘记密码入口。
//   RHF + zod resolver；官方 Alert 呈现统一失败文案（design §5「错误不泄露账号存在性」）与
//   限流提示；成功后按 mustChangePassword 跳转（design §3.4）。官方 Card 骨架逐字保留。
//   邮箱验证码登录：验证码模式复用同一卡片，发送后始终提示「若邮箱已绑定」以防枚举。
import { useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { Link, useLocation, useNavigate } from "react-router";
import { z } from "zod";

import { PasskeyLoginButton } from "@/components/blocks/passkey-login-button";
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
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import type { LoginType } from "@/lib/api";
import { errorMessage } from "@/lib/errors";
import { useEmailCodeStart, useEmailCodeVerify, useLogin } from "@/lib/hooks";
import { cn } from "@/lib/utils";

const schema = z.object({
  identifier: z.string().min(1, "请输入用户名或邮箱").max(254, "用户名或邮箱过长"),
  password: z.string().min(1, "请输入密码").max(256, "密码过长"),
});

type LoginFormValues = z.infer<typeof schema>;

export function LoginForm({ className, ...props }: React.ComponentProps<"div">) {
  const navigate = useNavigate();
  const location = useLocation();
  const login = useLogin();
  const emailStart = useEmailCodeStart();
  const emailVerify = useEmailCodeVerify();
  const [loginType, setLoginType] = useState<LoginType>("user");
  const [mode, setMode] = useState<"password" | "email">("password");
  const [serverError, setServerError] = useState<string | null>(null);
  const [email, setEmail] = useState("");
  const [code, setCode] = useState("");
  const [codeSent, setCodeSent] = useState(false);
  const form = useForm<LoginFormValues>({
    resolver: zodResolver(schema),
    defaultValues: { identifier: "", password: "" },
    mode: "onBlur",
  });

  // Return URL support (change feat-hive-oidc-provider): /login?next=<path>
  // continues an interrupted OAuth authorize. Only same-origin absolute paths
  // are honoured (no "//host", no scheme), mirroring the server's rule; the
  // router `state.from` used by RequireAuth takes precedence when both exist.
  const finishLogin = (mustChangePassword: boolean) => {
    if (mustChangePassword) {
      navigate("/change-password", { replace: true });
      return;
    }
    const from = (location.state as { from?: string } | null)?.from;
    const next = safeNextPath(new URLSearchParams(location.search).get("next"));
    const target = from && from !== "/login" ? from : next;
    navigate(target !== null && target !== "/login" ? target : "/", { replace: true });
  };

  const onSubmit = form.handleSubmit(async (values) => {
    setServerError(null);
    try {
      const result = await login.mutateAsync({ ...values, loginType });
      finishLogin(result.mustChangePassword);
    } catch (error) {
      setServerError(errorMessage(error));
    }
  });

  const sendCode = async () => {
    setServerError(null);
    try {
      await emailStart.mutateAsync(email.trim());
      setCodeSent(true);
    } catch (error) {
      setServerError(errorMessage(error));
    }
  };

  const verifyCode = async () => {
    setServerError(null);
    try {
      const result = await emailVerify.mutateAsync({ email: email.trim(), code: code.trim() });
      finishLogin(result.mustChangePassword);
    } catch (error) {
      setServerError(errorMessage(error));
    }
  };

  const switchMode = (next: "password" | "email") => {
    setMode(next);
    setServerError(null);
    setCodeSent(false);
    setCode("");
  };

  const switchLoginType = (next: LoginType) => {
    setLoginType(next);
    setMode("password");
    setServerError(null);
    setCodeSent(false);
    setCode("");
  };

  const isUserMode = loginType === "user";
  const showEmailPasswordForm = !isUserMode && mode === "email";
  const description = isUserMode
    ? "使用用户名和密码登录"
    : mode === "password"
      ? "使用用户名或邮箱登录"
      : "使用邮箱验证码登录";

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card>
        <CardHeader className="text-center">
          <CardTitle className="text-xl">欢迎回来</CardTitle>
          <CardDescription>{description}</CardDescription>
        </CardHeader>
        <CardContent>
          <Tabs
            value={loginType}
            onValueChange={(value) => switchLoginType(value as LoginType)}
            className="mb-4"
          >
            <TabsList aria-label="登录方式" className="w-full">
              <TabsTrigger value="user">用户登录</TabsTrigger>
              <TabsTrigger value="enterprise">企业账号登录</TabsTrigger>
            </TabsList>
          </Tabs>
          {!showEmailPasswordForm ? (
            <form onSubmit={onSubmit} noValidate>
              <FieldGroup>
                {serverError && (
                  <Alert variant="destructive">
                    <AlertTitle>登录失败</AlertTitle>
                    <AlertDescription>{serverError}</AlertDescription>
                  </Alert>
                )}
                <Field data-invalid={form.formState.errors.identifier ? true : undefined}>
                  <FieldLabel htmlFor="identifier">{isUserMode ? "用户名" : "用户名或邮箱"}</FieldLabel>
                  <Input
                    id="identifier"
                    type="text"
                    placeholder={isUserMode ? "例如 zhangsan" : "用户名或邮箱"}
                    autoComplete="username"
                    required
                    aria-describedby="identifier-hint"
                    aria-invalid={form.formState.errors.identifier ? true : undefined}
                    {...form.register("identifier")}
                  />
                  <FieldDescription id="identifier-hint">
                    {isUserMode
                      ? "使用注册时的用户名登录（普通用户不支持邮箱登录）。"
                      : "支持用户名或已绑定邮箱（大小写不敏感）。"}
                  </FieldDescription>
                  <FieldError
                    errors={form.formState.errors.identifier ? [form.formState.errors.identifier] : undefined}
                  />
                </Field>
                <Field data-invalid={form.formState.errors.password ? true : undefined}>
                  <FieldLabel htmlFor="password">密码</FieldLabel>
                  <Input
                    id="password"
                    type="password"
                    autoComplete="current-password"
                    required
                    aria-describedby={isUserMode ? undefined : "password-hint"}
                    aria-invalid={form.formState.errors.password ? true : undefined}
                    {...form.register("password")}
                  />
                  {!isUserMode && (
                    <FieldDescription id="password-hint">
                      忘记密码？{" "}
                      <Link
                        to="/forgot-password"
                        className="text-foreground underline underline-offset-4 hover:text-primary"
                      >
                        使用邮箱验证码找回
                      </Link>
                    </FieldDescription>
                  )}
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
          ) : (
            <FieldGroup>
              {serverError && (
                <Alert variant="destructive">
                  <AlertTitle>登录失败</AlertTitle>
                  <AlertDescription>{serverError}</AlertDescription>
                </Alert>
              )}
              <Field>
                <FieldLabel htmlFor="login-email">邮箱</FieldLabel>
                <Input
                  id="login-email"
                  type="email"
                  autoComplete="email"
                  placeholder="例如 zhangsan@fde2e.com"
                  value={email}
                  onChange={(event) => setEmail(event.target.value)}
                />
                <FieldDescription>
                  验证码会发送到该邮箱；无论邮箱是否绑定账号，请求都会得到相同提示。
                </FieldDescription>
              </Field>
              <Field>
                <Button
                  type="button"
                  variant="outline"
                  onClick={() => void sendCode()}
                  disabled={emailStart.isPending || email.trim().length < 3}
                >
                  {emailStart.isPending && <Spinner data-icon="inline-start" />}
                  发送验证码
                </Button>
                {codeSent && (
                  <FieldDescription>如果该邮箱已绑定账号，验证码已发送（10 分钟内有效）。</FieldDescription>
                )}
              </Field>
              {codeSent && (
                <>
                  <Field>
                    <FieldLabel htmlFor="login-code">6 位验证码</FieldLabel>
                    <Input
                      id="login-code"
                      type="text"
                      inputMode="numeric"
                      autoComplete="one-time-code"
                      maxLength={6}
                      value={code}
                      onChange={(event) => setCode(event.target.value.replace(/\D/g, ""))}
                    />
                  </Field>
                  <Field>
                    <Button
                      type="button"
                      onClick={() => void verifyCode()}
                      disabled={emailVerify.isPending || code.length !== 6}
                    >
                      {emailVerify.isPending && <Spinner data-icon="inline-start" />}
                      登录
                    </Button>
                  </Field>
                </>
              )}
            </FieldGroup>
          )}
          {!isUserMode && (
            <div className="mt-4 text-center">
              <Button
                type="button"
                variant="ghost"
                size="sm"
                onClick={() => switchMode(mode === "password" ? "email" : "password")}
              >
                {mode === "password" ? "使用邮箱验证码登录" : "使用密码登录"}
              </Button>
            </div>
          )}
          <div className="mt-4 border-t pt-4">
            <PasskeyLoginButton
              onSuccess={finishLogin}
              onError={() => {
                // Passkey failures render inside the button's own alert; keep
                // the card-level serverError clear so the message never shows twice.
                setServerError(null);
              }}
            />
          </div>
        </CardContent>
      </Card>
    </div>
  );
}

/** safeNextPath mirrors the server rule for /login?next=: only a same-origin
 *  absolute path is accepted; anything else (scheme, protocol-relative "//",
 *  control characters) is dropped so a phishing link cannot bounce the user. */
export function safeNextPath(raw: string | null): string | null {
  const value = (raw ?? "").trim();
  if (value === "" || !value.startsWith("/") || value.startsWith("//")) return null;
  if (/[\r\n]/.test(value) || value.length > 1024) return null;
  return value;
}
