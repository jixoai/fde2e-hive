// FDE2E Hive web —— 注册表单（收编 shadcn 官方 block signup-03 的 SignupForm）
//
// 官方出处：https://ui.shadcn.com/r/styles/base-nova/signup-03.json（components/signup-form.tsx）
// 机械适配：import 路径改本仓别名（@/components/ui/*）；无 IconPlaceholder 引用。
// 业务接线（允许的组合层）：RHF + z resolver + 官方 Field 族；
//   字段按 Hive 契约改为 username/displayName/password（schema §用户名规则）；
//   邀请注册模式追加 inviteCode 字段（design §3.2「邀请注册：邀请码＋表单」）；
//   使用官方 Alert 呈现统一失败文案。官方 class/结构/状态语义逐字保留。
import { useMemo, useState } from "react";
import { zodResolver } from "@hookform/resolvers/zod";
import { useForm } from "react-hook-form";
import { Link, useNavigate } from "react-router";
import { CheckIcon } from "lucide-react";
import { z } from "zod";

import { Button } from "@/components/ui/button";
import {
  Card,
  CardContent,
  CardDescription,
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
import { Spinner } from "@/components/ui/spinner";
import { ApiError, type RegistrationPolicy } from "@/lib/api";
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
      navigate(result.mustChangePassword ? "/change-password" : "/", { replace: true });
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
        <CardHeader className="text-center">
          <CardTitle className="text-xl">创建你的账号</CardTitle>
          <CardDescription>
            {inviteRegistrationMode
              ? "填写邀请码，完成邀请注册"
              : "用户名将作为你在 FDE2E Hive 的身份标识"}
          </CardDescription>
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
                    placeholder="粘贴管理员发给你的邀请码"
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
                  formatHint(availability) ??
                  (usernameError ? null : (
                    <FieldDescription>
                      {policy
                        ? `${policy.usernameMinLength}-${policy.usernameMaxLength} 位小写字母或数字；将用于你的服务域名与登录用户名`
                        : "3-30 位小写字母或数字；将用于你的服务域名与登录用户名"}
                    </FieldDescription>
                  ))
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
                <FieldDescription>
                  普通用户账号仅支持用户名登录，不含邮箱功能；如需邮箱登录请联系管理员开通企业账号。
                </FieldDescription>
                <FieldError
                  errors={
                    form.formState.errors.displayName ? [form.formState.errors.displayName] : undefined
                  }
                />
              </Field>
              <Field data-invalid={form.formState.errors.password ? true : undefined}>
                <FieldLabel htmlFor="password">密码</FieldLabel>
                <Input
                  id="password"
                  type="password"
                  className="bg-background"
                  required
                  aria-invalid={form.formState.errors.password ? true : undefined}
                  {...form.register("password")}
                />
                <FieldDescription>
                  至少 {PASSWORD_MIN} 位（10-128 位，无需特殊符号）
                </FieldDescription>
                <FieldError
                  errors={form.formState.errors.password ? [form.formState.errors.password] : undefined}
                />
              </Field>
              <Field data-invalid={form.formState.errors.confirmPassword ? true : undefined}>
                <FieldLabel htmlFor="confirm-password">确认密码</FieldLabel>
                <Input
                  id="confirm-password"
                  type="password"
                  className="bg-background"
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
                  {inviteRegistrationMode ? "完成邀请注册" : "创建账号"}
                </Button>
                <FieldDescription className="text-center">
                  已有账号？<Link to="/login">直接登录</Link>
                </FieldDescription>
              </Field>
            </FieldGroup>
          </form>
        </CardContent>
      </Card>
      <FieldDescription className="px-6 text-center">
        注册即表示同意平台服务条款；
        <span className="whitespace-nowrap">用户名创建后不可修改</span>。
      </FieldDescription>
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
