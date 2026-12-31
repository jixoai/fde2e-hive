// FDE2E Hive web —— 注册表单（shadcn 官方 block signup-03 结构）
//
// 统一注册不区分 realm：字段 username/password/confirmPassword（邀请模式追加 inviteCode）。
// 对外注册落 external 客户（不承诺工作邮箱）；internal 员工仅由管理员代开或内部邀请创建。
import { useMemo, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { Link, useLocation, useNavigate } from "react-router";
import { CheckIcon } from "lucide-react";
import { z } from "zod";

import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardHeader,
  CardTitle,
} from "@/components/ui/card";
import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import {
  Field,
  FieldDescription,
  FieldError,
  FieldGroup,
  FieldLabel,
} from "@/components/ui/field";
import { Input } from "@/components/ui/input";
import { PasswordInput } from "@/components/blocks/password-input";
import { Spinner } from "@/components/ui/spinner";
import { ApiError, type RegistrationPolicy } from "@/lib/api";
import { absoluteHiveRedirect, resolveRedirectTo } from "@/lib/entry";
import { errorMessage } from "@/lib/errors";
import { useRegisterInviteRegistration, useRegisterOpen, useUsernameAvailability } from "@/lib/hooks";
import { cn } from "@/lib/utils";

const FALLBACK_PATTERN = /^[a-z0-9]{3,30}$/;
const PASSWORD_MIN = 10;
const PASSWORD_MAX = 128;

export function buildRegisterSchema(policy: RegistrationPolicy | undefined, inviteRegistrationMode: boolean) {
  const min = policy?.usernameMinLength ?? 3;
  const max = policy?.usernameMaxLength ?? 30;
  const pattern = (() => {
    try {
      return policy ? new RegExp(policy.usernamePattern) : FALLBACK_PATTERN;
    } catch {
      return FALLBACK_PATTERN;
    }
  })();
  return z
    .object({
      inviteCode: z.string(),
      username: z
        .string()
        .min(1, "请输入用户名")
        .regex(pattern, `用户名须为 ${min}-${max} 位小写字母或数字`),
      displayName: z.string().max(64, "显示名最长 64 位"),
      password: z
        .string()
        .min(PASSWORD_MIN, `密码至少 ${PASSWORD_MIN} 位`)
        .max(PASSWORD_MAX, `密码最长 ${PASSWORD_MAX} 位`),
      confirmPassword: z.string(),
    })
    .superRefine((values, ctx) => {
      if (inviteRegistrationMode && values.inviteCode.trim().length === 0) {
        ctx.addIssue({ code: "custom", path: ["inviteCode"], message: "请输入邀请码" });
      }
      if (values.password !== values.confirmPassword) {
        ctx.addIssue({ code: "custom", path: ["confirmPassword"], message: "两次输入的密码不一致" });
      }
    });
}

export type RegisterFormValues = z.infer<ReturnType<typeof buildRegisterSchema>>;

export function RegisterForm({
  mode,
  policy,
  className,
  ...props
}: {
  mode: "open" | "invite";
  policy: RegistrationPolicy | undefined;
} & React.ComponentProps<"div">) {
  const inviteRegistrationMode = mode === "invite";
  const navigate = useNavigate();
  const location = useLocation();
  const registerOpen = useRegisterOpen();
  const registerInviteRegistration = useRegisterInviteRegistration();
  const [serverError, setServerError] = useState<string | null>(null);
  const [serverNotice, setServerNotice] = useState<string | null>(null);
  const form = useForm<RegisterFormValues>({
    resolver: zodResolver(buildRegisterSchema(policy, inviteRegistrationMode)),
    defaultValues: { inviteCode: "", username: "", displayName: "", password: "", confirmPassword: "" },
    mode: "onBlur",
  });
  const busy = registerOpen.isPending || registerInviteRegistration.isPending;
  const usernameValue = form.watch("username");
  const pattern = useMemo(() => {
    try {
      return policy ? new RegExp(policy.usernamePattern) : FALLBACK_PATTERN;
    } catch {
      return FALLBACK_PATTERN;
    }
  }, [policy]);
  const availability = useUsernameAvailability(usernameValue ?? "", pattern);
  const usernameError = form.formState.errors.username;
  const inviteCodeError = form.formState.errors.inviteCode;

  const onSubmit = form.handleSubmit(async (values) => {
    setServerError(null);
    setServerNotice(null);
    try {
      const payload = {
        username: values.username,
        displayName: values.displayName.trim() || undefined,
        password: values.password,
      };
      const result = inviteRegistrationMode
        ? await registerInviteRegistration.mutateAsync({
            ...payload,
            inviteCode: values.inviteCode.trim(),
          })
        : await registerOpen.mutateAsync(payload);
      const redirectRaw = resolveRedirectTo(location.search);
      const redirectTarget = redirectRaw === null ? null : absoluteHiveRedirect(redirectRaw);
      if (result.mustChangePassword) {
        navigate(
          redirectTarget !== null
            ? `/change-password?redirectTo=${encodeURIComponent(redirectTarget)}`
            : "/change-password",
          { replace: true },
        );
        return;
      }
      if (redirectTarget !== null) {
        navigate(`/authorize?redirectTo=${encodeURIComponent(redirectTarget)}`, { replace: true });
        return;
      }
      navigate("/", { replace: true });
    } catch (error) {
      if (error instanceof ApiError) {
        if (error.code === "E_USERNAME_TAKEN") {
          form.setError("username", { message: error.message });
          return;
        }
        if (error.code === "E_USERNAME_INVALID") {
          form.setError("username", { message: error.message });
          return;
        }
        if (error.code === "E_INVITE_INVALID") {
          form.setError("inviteCode", { message: error.message });
          return;
        }
        if (error.code === "E_REGISTRATION_CLOSED") {
          setServerNotice(error.message);
          return;
        }
      }
      setServerError(errorMessage(error));
    }
  });

  return (
    <div className={cn("flex flex-col gap-6", className)} {...props}>
      <Card>
        <CardHeader>
          <CardTitle className="text-2xl font-semibold">
            {inviteRegistrationMode ? "使用邀请码注册" : "创建账号"}
          </CardTitle>
        </CardHeader>
        <CardContent>
          <form onSubmit={onSubmit} noValidate>
            <FieldGroup>
              {serverError && (
                <Alert variant="destructive">
                  <AlertTitle>注册失败</AlertTitle>
                  <AlertDescription>{serverError}</AlertDescription>
                </Alert>
              )}
              {serverNotice && !serverError && (
                <Alert>
                  <AlertTitle>暂不可注册</AlertTitle>
                  <AlertDescription>{serverNotice}</AlertDescription>
                </Alert>
              )}
              {inviteRegistrationMode && (
                <Field data-invalid={inviteCodeError ? true : undefined}>
                  <FieldLabel htmlFor="invite-code">邀请码</FieldLabel>
                  <Input
                    id="invite-code"
                    type="text"
                    placeholder="输入邀请码"
                    autoComplete="off"
                    required
                    aria-invalid={inviteCodeError ? true : undefined}
                    {...form.register("inviteCode")}
                  />
                  <FieldError errors={inviteCodeError ? [inviteCodeError] : undefined} />
                </Field>
              )}
              <Field data-invalid={usernameError ? true : undefined}>
                <FieldLabel htmlFor="username">用户名</FieldLabel>
                <Input
                  id="username"
                  type="text"
                  placeholder="例如 zhangsan"
                  autoComplete="username"
                  className="bg-background"
                  required
                  aria-invalid={usernameError ? true : undefined}
                  {...form.register("username")}
                />
                {availability.state === "unavailable" && availability.reason !== "format" ? (
                  <FieldError>
                    {availability.reason === "reserved"
                      ? "该用户名被系统保留，请更换"
                      : "该用户名已被占用，请更换"}
                  </FieldError>
                ) : (
                  formatHint(availability)
                )}
                <FieldError errors={usernameError ? [usernameError] : undefined} />
              </Field>
              <Field data-invalid={form.formState.errors.displayName ? true : undefined}>
                <FieldLabel htmlFor="display-name">显示名</FieldLabel>
                <Input
                  id="display-name"
                  type="text"
                  placeholder="可选，默认为用户名"
                  className="bg-background"
                  aria-invalid={form.formState.errors.displayName ? true : undefined}
                  {...form.register("displayName")}
                />
                <FieldError
                  errors={
                    form.formState.errors.displayName ? [form.formState.errors.displayName] : undefined
                  }
                />
              </Field>
              <Field data-invalid={form.formState.errors.password ? true : undefined}>
                <FieldLabel htmlFor="password">密码</FieldLabel>
                <PasswordInput
                  id="password"
                  placeholder="10–128 位"
                  className="bg-background"
                  autoComplete="new-password"
                  required
                  aria-invalid={form.formState.errors.password ? true : undefined}
                  {...form.register("password")}
                />
                <FieldError
                  errors={form.formState.errors.password ? [form.formState.errors.password] : undefined}
                />
              </Field>
              <Field data-invalid={form.formState.errors.confirmPassword ? true : undefined}>
                <FieldLabel htmlFor="confirm-password">确认密码</FieldLabel>
                <PasswordInput
                  id="confirm-password"
                  placeholder="再次输入密码"
                  className="bg-background"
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
                <Button type="submit" disabled={busy}>
                  {busy && <Spinner data-icon="inline-start" />}
                  {inviteRegistrationMode ? "兑换邀请并注册" : "创建账号"}
                </Button>
                <p className="text-center text-sm text-muted-foreground">
                  已有账号？
                  <Link
                    to="/login"
                    className="text-foreground underline underline-offset-4 hover:text-primary"
                  >
                    登录
                  </Link>
                </p>
              </Field>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
    </div>
  );
}

/** 预检状态提示（FieldDescription 形态，置于输入框下方） */
function formatHint(availability: ReturnType<typeof useUsernameAvailability>): React.ReactNode {
  if (availability.state === "checking") {
    return (
      <FieldDescription>
        <Spinner className="inline size-3" /> 正在检查可用性…
      </FieldDescription>
    );
  }
  if (availability.state === "available") {
    return (
      <FieldDescription className="text-foreground">
        <CheckIcon className="inline size-4" /> 用户名可用
      </FieldDescription>
    );
  }
  return null;
}
