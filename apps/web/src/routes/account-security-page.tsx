// FDE2E Hive web —— accounts 用户端「登录与安全」/account/security（消费级扁平导航）
//
// 改密码（ChangePasswordForm 自带卡片）+ 通行密钥管理卡（PasskeyManager）。
// 工作邮箱入口（仅 mail.basic 能力可见）；访问令牌入口（仅 tokens:read 能力可见）。
import { Link } from "react-router";
import { KeyRoundIcon, MailIcon } from "lucide-react";

import { ChangePasswordForm } from "@/components/blocks/change-password-form";
import { PageHeader } from "@/components/blocks/page-header";
import { PasskeyManager } from "@/components/blocks/passkey-manager";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardHeader, CardTitle } from "@/components/ui/card";
import { CapabilityGate } from "@/lib/capability-gate";

export function AccountSecurityPage() {
  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="登录与安全" />

      <ChangePasswordForm forced={false} />

      <PasskeyManager />

      <CapabilityGate need="mail.basic">
        <Card>
          <CardHeader>
            <CardTitle className="text-base">工作邮箱</CardTitle>
          </CardHeader>
          <CardContent>
            <Button variant="outline" render={<Link to="/mail/settings" />} nativeButton={false}>
              <MailIcon data-icon="inline-start" />
              查看工作邮箱设置
            </Button>
          </CardContent>
        </Card>
      </CapabilityGate>

      <CapabilityGate need="tokens:read">
        <Card>
          <CardHeader>
            <CardTitle className="text-base">访问令牌</CardTitle>
          </CardHeader>
          <CardContent>
            <Button variant="outline" render={<Link to="/tokens" />} nativeButton={false}>
              <KeyRoundIcon data-icon="inline-start" />
              管理访问令牌
            </Button>
          </CardContent>
        </Card>
      </CapabilityGate>
    </div>
  );
}
