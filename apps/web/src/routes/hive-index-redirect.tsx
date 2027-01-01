// FDE2E Hive web —— hive 管理端首页 `/` 重定向（按能力落到第一个可见导航条目）
//
// admin 与旧行为一致落 `/users`（员工列表）；非 admin 的 internal 员工落到「应用」组中第一个
// 能力门通过的自助条目（如 `tunnels:read` → `/tunnels`）；无任何可见条目时不渲染空白页，
// 给可读的权限不足态并提供回 FDE2E 账号的入口。
import { Navigate } from "react-router";
import { ShieldAlertIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { visibleNavGroups } from "@/components/blocks/nav-items";
import { Button } from "@/components/ui/button";
import { useCapabilities } from "@/lib/capability-gate";
import { accountsOrigin } from "@/lib/entry";
import { useAgentQuickAccessNav, useMe } from "@/lib/hooks";
import { withUrlTokenQuery } from "@/lib/url-token";
import { isAdminAccount } from "@/lib/scope";

const TOUCH_BUTTON = "max-md:h-11 pointer-coarse:h-11";

export function HiveIndexRedirect() {
  const me = useMe();
  const { can, isLoading } = useCapabilities();
  const internal = me.data?.account.realm === "internal";
  const isAdmin = isAdminAccount(me.data?.account.role);
  /* 有挂靠的 internal 账号把「AI 员工直达」作为第一个可见条目（无任何能力时不再落空态）。
     admin 永远直接落 /users，不等待挂靠查询（挂靠查询卡住时 `/` 不能空白）。 */
  const quickAccess = useAgentQuickAccessNav({ enabled: internal && !isAdmin });
  /* 壳层 RequireAuth 已保证 me.data 存在；加载期保守返回 null（不闪权限不足）。 */
  if (isLoading && !me.data) return null;
  if (isAdmin) return <Navigate to="/users" replace />;
  /* 非 admin 的挂靠查询未出结果前不渲染空态（避免先闪「没有可用的 Hive 应用」再跳走）；
     静默版失败已收敛为空列表，等价「无挂靠」。 */
  if (internal && quickAccess.isPending) return null;

  const groups = visibleNavGroups({
    isAdmin,
    entry: "hive",
    internal,
    hasAgentAttachments: (quickAccess.data?.items.length ?? 0) > 0,
    can,
  });
  /* 「AI 员工挂靠」是任何 internal 账号都可用的工具页，不作为首页默认落地目标（否则无应用能力的账号会失去空态引导）。 */
  const groupsWithoutUtility = groups.map((group) => ({
    ...group,
    items: group.items.filter((item) => item.url !== "/agent-attachments"),
  }));
  const first = groupsWithoutUtility.find((group) => group.items.length > 0)?.items[0];
  if (first) {
    return <Navigate to={first.url} replace />;
  }

  return (
    <EmptyState
      icon={<ShieldAlertIcon />}
      title="当前账号没有可用的 Hive 应用"
      description="你的账号暂未开通任何 Hive 应用的自助权限；如需使用隧道、WebRTC、域名管理等，请联系管理员为你开通能力。"
      action={
        <Button
          variant="outline"
          className={TOUCH_BUTTON}
          render={<a href={withUrlTokenQuery(`${accountsOrigin()}/`)} />}
          nativeButton={false}
        >
          返回 FDE2E 账号
        </Button>
      }
    />
  );
}
