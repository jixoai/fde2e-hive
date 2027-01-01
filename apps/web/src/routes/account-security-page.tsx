// FDE2E Hive web —— accounts 用户端「登录与安全」/account/security（消费级扁平导航）
//
// 两栏（≥1024px 并排等宽；<1024px 单列且通行密钥列在前，DOM 顺序即视觉顺序）：
//   通行密钥列＝PasskeyManager + 访问令牌卡（仅 internal 且 tokens:read，入口为 hive 管理端 /tokens 外链）；
//   密码列＝密码状态卡（PasswordStatusCard）+ 工作邮箱卡（仅确有工作邮箱且 mail.basic，
//          入口为 hive 管理端 /mail 外链）。
// accounts 域已不再保留 /tokens、/mail 等控制台路由，卡片入口一律指向 hive 管理端。
// 无工作邮箱时不渲染工作邮箱卡片；无 tokens:read 或非 internal 时整块隐藏访问令牌（不渲染权限不足空态）。
import { KeyRoundIcon, MailIcon } from "lucide-react";

import { PageHeader } from "@/components/blocks/page-header";
import { PasskeyManager } from "@/components/blocks/passkey-manager";
import { PasswordStatusCard } from "@/components/blocks/password-status-card";
import { Button } from "@/components/ui/button";
import { Card, CardContent, CardDescription, CardHeader, CardTitle } from "@/components/ui/card";
import { useCapabilities } from "@/lib/capability-gate";
import { hiveOrigin } from "@/lib/entry";
import { withUrlTokenQuery } from "@/lib/url-token";
import { useMe } from "@/lib/hooks";
import { canAccessHive } from "@/lib/scope";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

export function AccountSecurityPage() {
  const me = useMe();
  const { can } = useCapabilities();
  const workMailbox = me.data?.account.workMailbox ?? null;
  const showWorkMailbox = Boolean(workMailbox) && can("mail.basic");
  /* 访问令牌卡入口指向 hive 管理端 `/tokens`：只有能进入 hive 的 internal 账号才显示（external 即使有遗留能力也不显示）。 */
  const showTokens = can("tokens:read") && canAccessHive(me.data?.account);

  return (
    <div className="flex flex-col gap-4">
      <PageHeader title="登录与安全" />

      <div className="grid gap-4 lg:grid-cols-2 lg:items-start">
        <div id="passkey" className="flex min-w-0 scroll-mt-20 flex-col gap-4">
          <PasskeyManager />

          {showTokens ? (
            <Card>
              <CardHeader>
                <CardTitle className="text-base">访问令牌</CardTitle>
              </CardHeader>
              <CardContent>
                <Button
                  variant="outline"
                  className={TOUCH_BUTTON}
                  render={<a href={withUrlTokenQuery(`${hiveOrigin()}/tokens`)} />}
                  nativeButton={false}
                >
                  <KeyRoundIcon data-icon="inline-start" />
                  管理访问令牌
                </Button>
              </CardContent>
            </Card>
          ) : null}
        </div>

        <div className="flex min-w-0 flex-col gap-4">
          <div id="password" className="scroll-mt-20">
            <PasswordStatusCard />
          </div>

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
                  render={<a href={withUrlTokenQuery(`${hiveOrigin()}/mail`)} />}
                  nativeButton={false}
                >
                  <MailIcon data-icon="inline-start" />
                  查看工作邮箱设置
                </Button>
              </CardContent>
            </Card>
          ) : null}
        </div>
      </div>
    </div>
  );
}
