// FDE2E Hive web —— accounts 用户端「登录与安全」/account/security（消费级扁平导航）
//
// 改密码（ChangePasswordForm 自带卡片）+ 通行密钥管理卡（PasskeyManager）。
// 工作邮箱卡片：仅当账号确有工作邮箱（workMailbox 有值）且具备 mail.basic 能力时渲染；否则整块不渲染。
// 访问令牌入口（仅 tokens:read 能力可见；无能力整块隐藏，不渲染权限不足空态）。
import { Link } from "react-router";
import { KeyRoundIcon, MailIcon } from "lucide-react";

import { ChangePasswordForm } from "@/components/blocks/change-password-form";
import { PageHeader } from "@/components/blocks/page-header";
import { PasskeyManager } from "@/components/blocks/passkey-manager";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useCapabilities } from "@/lib/capability-gate";
import { useMe } from "@/lib/hooks";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

export function AccountSecurityPage() {
  const me = useMe();
  const { can } = useCapabilities();
  const workMailbox = me.data?.account.workMailbox ?? null;
  const showWorkMailbox = Boolean(workMailbox) && can("mail.basic");

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="登录与安全" />

      <ChangePasswordForm forced={false} />

      <PasskeyManager />

      {showWorkMailbox ? (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">工作邮箱</CardTitle>
            <CardDescription className="font-mono">{workMailbox}</CardDescription>
          </CardHeader>
          <CardContent>
            <Button
              variant="outline"
              className={TOUCH_BUTTON}
              render={<Link to="/mail/settings" />}
              nativeButton={false}
            >
              <MailIcon data-icon="inline-start" />
              查看工作邮箱设置
            </Button>
          </CardContent>
        </Card>
      ) : null}

      {can("tokens:read") ? (
        <Card>
          <CardHeader>
            <CardTitle className="text-base">访问令牌</CardTitle>
          </CardHeader>
          <CardContent>
            <Button
              variant="outline"
              className={TOUCH_BUTTON}
              render={<Link to="/tokens" />}
              nativeButton={false}
            >
              <KeyRoundIcon data-icon="inline-start" />
              管理访问令牌
            </Button>
          </CardContent>
        </Card>
      ) : null}
    </div>
  );
}
