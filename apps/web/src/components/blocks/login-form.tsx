// FDE2E Hive web —— 登录表单（shadcn 官方 block login-03 结构）
//
// 统一登录不区分 realm（design §1）：internal 与 external 同一套表单与文案（用户名/密码 +
// 通行密钥 + 忘记密码），不出现主体类型/身份选择器，不提交 loginType。
// 成功后：mustChangePassword → /change-password；带 redirectTo（hive 跳转）→ 签发 sso_code
// 并回跳 hive；否则按 from/next/默认首页归位。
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
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Field, FieldError, FieldGroup, FieldLabel } from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { Spinner } from "@/components/ui/spinner";
import { ApiError } from "@/lib/api";
import { absoluteHiveRedirect, appendSsoCode, resolveRedirectTo } from "@/lib/entry";
import { errorMessage } from "@/lib/errors";
import { assignExternal } from "@/lib/external-nav";
import { useLogin, useSsoIssue } from "@/lib/hooks";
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
  const ssoIssue = useSsoIssue();
  const [serverError, setServerError] = useState<string | null>(null);
  const [redirectToRaw] = useState(() => resolveRedirectTo(location.search));
  /* 相对 hive 路径（如 /users）必须绝对化为 hive origin 后再签发 sso_code 并整页回跳；
     否则 appendSsoCode 返回的相对地址会在 accounts 域原地解析，sso_code 永不兑换。 */
  const redirectTo = redirectToRaw === null ? null : absoluteHiveRedirect(redirectToRaw);
  const form = useForm<LoginFormValues>({
    resolver: zodResolver(schema),
    defaultValues: { identifier: "", password: "" },
    mode: "onBlur",
  });

  // Return URL support (change feat-hive-oidc-provider): /login?next=<path>
  const finishLogin = async (mustChangePassword: boolean) => {
    if (mustChangePassword) {
      const query = redirectTo !== null ? `?redirectTo=${encodeURIComponent(redirectTo)}` : "";
      navigate(`/change-password${query}`, { replace: true });
      return;
    }
    if (redirectTo !== null) {
      try {
        const issued = await ssoIssue.mutateAsync(redirectTo);
        assignExternal(appendSsoCode(redirectTo, issued.ssoCode));
        return;
      } catch (error) {
        if (error instanceof ApiError && error.status === 403) {
          setServerError("当前账号不能进入 Hive 管理端");
          return;
        }
        if (error instanceof ApiError && error.status === 400) {
          setServerError("登录链接无效或已过期，请重新登录");
          return;
        }
        setServerError(errorMessage(error));
        return;
      }
    }
    const from = (location.state as { from?: string } | null)?.from;
    const next = safeNextPath(new URLSearchParams(location.search).get("next"));
    const target = from && from !== "/login" ? from : next;
    navigate(target !== null && target !== "/login" ? target : "/", { replace: true });
  };

  const onSubmit = form.handleSubmit(async (values) => {
    setServerError(null);
    try {
      const result = await login.mutateAsync(values);
      await finishLogin(result.mustChangePassword);
    } catch (error) {
      setServerError(errorMessage(error));
    }
  });

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card>
        <CardHeader>
          <CardTitle className="text-2xl font-semibold">登录 FDE2E</CardTitle>
          {redirectTo !== null ? (
            <p className="text-sm text-muted-foreground">登录后返回 hive.fde2e.com</p>
          ) : null}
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
              <Field data-invalid={form.formState.errors.identifier ? true : undefined}>
                <FieldLabel htmlFor="identifier">用户名</FieldLabel>
                <Input
                  id="identifier"
                  type="text"
                  placeholder="输入用户名"
                  autoComplete="username"
                  required
                  aria-invalid={form.formState.errors.identifier ? true : undefined}
                  {...form.register("identifier")}
                />
                <FieldError
                  errors={form.formState.errors.identifier ? [form.formState.errors.identifier] : undefined}
                />
              </Field>
              <Field data-invalid={form.formState.errors.password ? true : undefined}>
                <div className="flex items-center justify-between gap-2">
                  <FieldLabel htmlFor="password">密码</FieldLabel>
                  <Link
                    to="/forgot-password"
                    className="text-sm font-medium text-foreground underline underline-offset-4 hover:text-primary"
                  >
                    忘记密码？
                  </Link>
                </div>
                <Input
                  id="password"
                  type="password"
                  placeholder="输入密码"
                  autoComplete="current-password"
                  required
                  aria-invalid={form.formState.errors.password ? true : undefined}
                  {...form.register("password")}
                />
                <FieldError
                  errors={form.formState.errors.password ? [form.formState.errors.password] : undefined}
                />
              </Field>
              <Field>
                <Button type="submit" disabled={login.isPending || ssoIssue.isPending}>
                  {login.isPending || ssoIssue.isPending ? <Spinner data-icon="inline-start" /> : null}
                  登录
                </Button>
              </Field>
            </FieldGroup>
          </form>
          <div className="my-4 flex items-center gap-3 text-xs text-muted-foreground">
            <span className="h-px flex-1 bg-border" aria-hidden="true" />
            <span>或</span>
            <span className="h-px flex-1 bg-border" aria-hidden="true" />
          </div>
          <PasskeyLoginButton
            onSuccess={(mustChangePassword) => {
              setServerError(null);
              void finishLogin(mustChangePassword);
            }}
            onError={() => {
              setServerError(null);
            }}
          />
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
