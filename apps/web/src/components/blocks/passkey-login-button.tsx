// FDE2E Hive web —— 登录页 Passkey 按钮（独立组件，避免大改 login-form）
//
// 流程：检测浏览器能力 → begin（服务端下发一次性 ceremony）→
//   navigator.credentials.get → finish（服务端校验后置会话 Cookie）→ onSuccess。
// 取消 / 错误给可读提示；不支持时禁用并展示明确原因。
import { useState } from "react";
import { KeyRoundIcon } from "lucide-react";

import { Alert, AlertDescription, AlertTitle } from "@/components/ui/alert";
import { Button } from "@/components/ui/button";
import { Spinner } from "@/components/ui/spinner";
import { errorMessage } from "@/lib/errors";
import { useWebAuthnLoginBegin, useWebAuthnLoginFinish } from "@/lib/hooks";
import {
  PasskeyUserCancelledError,
  detectPasskeySupport,
  getAssertionCredential,
} from "@/lib/webauthn-browser";

export type PasskeyLoginButtonProps = {
  /** 登录成功后的回调：沿用密码登录的 finishLogin(mustChangePassword)。 */
  onSuccess: (mustChangePassword: boolean) => void;
  /** 失败/取消时的可读提示回调（login-form 的 setServerError）。 */
  onError: (message: string) => void;
  /** 可选：与 begin 一致的登录标识（用户名或邮箱）。缺省走 discoverable。 */
  identifier?: string;
};

export function PasskeyLoginButton({ onSuccess, onError, identifier }: PasskeyLoginButtonProps) {
  const support = detectPasskeySupport();
  const begin = useWebAuthnLoginBegin();
  const finish = useWebAuthnLoginFinish();
  const [busy, setBusy] = useState(false);
  const [localError, setLocalError] = useState<string | null>(null);

  const reportError = (message: string) => {
    setLocalError(message);
    onError(message);
  };

  const handleClick = async () => {
    if (!support.supported) {
      reportError(support.reason);
      return;
    }
    setBusy(true);
    setLocalError(null);
    onError("");
    try {
      const ceremony = await begin.mutateAsync(identifier);
      const credential = await getAssertionCredential(
        ceremony.options as Parameters<typeof getAssertionCredential>[0],
      );
      const result = await finish.mutateAsync({
        ceremonyId: ceremony.ceremonyId,
        credential,
        ...(identifier ? { identifier } : {}),
      });
      onSuccess(result.mustChangePassword);
    } catch (error) {
      if (error instanceof PasskeyUserCancelledError) {
        reportError("已取消通行密钥登录，可重试或改用密码登录");
      } else {
        reportError(errorMessage(error));
      }
    } finally {
      setBusy(false);
    }
  };

  return (
    <div className="flex flex-col gap-2">
      <Button
        type="button"
        variant="outline"
        onClick={() => void handleClick()}
        disabled={!support.supported || busy}
        {...(support.supported ? {} : { "aria-describedby": "passkey-login-hint" })}
      >
        {busy ? <Spinner data-icon="inline-start" /> : <KeyRoundIcon data-icon="inline-start" />}
        使用通行密钥（Passkey）登录
      </Button>
      {!support.supported ? (
        <p id="passkey-login-hint" className="text-center text-xs text-balance text-muted-foreground">
          {support.reason}
        </p>
      ) : null}
      {localError && (
        <Alert variant="destructive">
          <AlertTitle>通行密钥登录失败</AlertTitle>
          <AlertDescription>{localError}</AlertDescription>
        </Alert>
      )}
    </div>
  );
}
