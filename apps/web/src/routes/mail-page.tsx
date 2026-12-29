// FDE2E Hive web —— Webmail 入口（/mail）
//
// 与 Hive 壳层同源：`AppShell` 提供全局侧栏/顶栏；本页在内容区铺满三栏（Direction A）。
// 能力门只认 `mail.basic`，缺能力时给「缺什么 + 如何获取」的可读状态；邮箱设置仍保留
// 在 `/mail/settings`（旧自助页）。
//
// `/mail?mailbox=<id>` 是管理员代读 AI 员工邮箱的作用域：不经过 `mail.basic` 能力门，
// 由服务端校验管理员身份与 `mail:admin`；非管理员会收到可读的 403。
import { useEffect } from "react";
import { Link, useSearchParams } from "react-router";

import { WebmailWorkspace } from "@/components/webmail/webmail-workspace";
import { WebmailSkeleton } from "@/components/webmail/webmail-states";
import { Button } from "@/components/ui/button";
import { CapabilityDenied, CapabilityGate } from "@/lib/capability-gate";
import { setWebmailMailboxScope } from "@/lib/webmail-api";

export function MailPage() {
  const [params] = useSearchParams();
  const mailboxId = params.get("mailbox")?.trim() ?? "";

  // Must run during render, before the workspace's query effects fire: the
  // module-level scope is what every Webmail request (including SSE) reads.
  // Setting the same value repeatedly is harmless.
  setWebmailMailboxScope(mailboxId || null);

  // Leaving /mail must not leak the scope into a later visit of the page.
  useEffect(() => () => setWebmailMailboxScope(null), []);

  if (mailboxId) {
    return <WebmailWorkspace impersonating />;
  }

  return (
    <CapabilityGate
      need="mail.basic"
      pendingFallback={<WebmailSkeleton />}
      fallback={
        <div className="flex h-full items-center justify-center p-6">
          <CapabilityDenied
            need="mail.basic"
            title="邮箱尚未开通"
            description="当前账号还没有「工作邮箱」能力；管理员开通后会自动出现，通常只需几秒。开通前 FDE2E 其它功能不受影响。"
            action={
              <Button variant="outline" render={<Link to="/account" />} nativeButton={false}>
                查看我的账户
              </Button>
            }
            className="w-full max-w-xl"
          />
        </div>
      }
    >
      <WebmailWorkspace />
    </CapabilityGate>
  );
}
