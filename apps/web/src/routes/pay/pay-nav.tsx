// FDE2E Hive web —— 交易模块子导航（fix-hive-pay-nav）
//
// 常驻在 PayApp 容器顶部，覆盖八个一级页签（总览/应用/商品/渠道/订单/对账中心/通知投递/交易系统）；
// 链接走 NavLink 深链，详情页（apps/:id、channels/:id、orders/:id）保持所属页签激活。
// 对账中心仅对 pay:reconcile 或 pay:admin 显示（与页面能力口径一致），无能力时直接访问仍由页面兜底。
// 右侧「使用帮助」按钮打开帮助 Modal（feat-pay-help-dialog）：绑定渠道与创建应用后对接的提示词优先教程。
import { useState } from "react";
import { NavLink, useLocation } from "react-router";
import { CircleHelpIcon } from "lucide-react";

import { Button } from "@/components/ui/button";
import { Tabs, TabsList, TabsTrigger } from "@/components/ui/tabs";
import { useCapabilities } from "@/lib/capability-gate";
import { PayHelpDialog } from "@/routes/pay/pay-help-dialog";
import { PAY_TOUCH_BUTTON } from "@/routes/pay/pay-shared";

type PayTab = {
  key: string;
  label: string;
  to: string;
  /** 归属前缀（详情页沿用所属页签激活）。 */
  match: string;
};

const PAY_TABS: PayTab[] = [
  { key: "overview", label: "总览", to: "/pay", match: "/pay" },
  { key: "apps", label: "应用", to: "/pay/apps", match: "/pay/apps" },
  { key: "products", label: "商品", to: "/pay/products", match: "/pay/products" },
  { key: "channels", label: "渠道", to: "/pay/channels", match: "/pay/channels" },
  { key: "orders", label: "订单", to: "/pay/orders", match: "/pay/orders" },
  { key: "reconciliation", label: "对账中心", to: "/pay/reconciliation", match: "/pay/reconciliation" },
  { key: "notifications", label: "通知投递", to: "/pay/notifications", match: "/pay/notifications" },
  { key: "system", label: "交易系统", to: "/pay/system", match: "/pay/system" },
];

function activeTabFor(pathname: string): string {
  // 最长前缀优先：/pay/apps/:id 归 apps，其余详情页同理；/pay 本身归 overview。
  let best: PayTab | null = null;
  for (const tab of PAY_TABS) {
    if (tab.key === "overview") continue;
    if (pathname === tab.match || pathname.startsWith(`${tab.match}/`)) {
      if (!best || tab.match.length > best.match.length) best = tab;
    }
  }
  return best?.key ?? "overview";
}

/** 判断当前账号是否可看对账页签：与服务端口径一致——对账要求 pay:reconcile 且同持 pay:operate（或 pay:admin）。 */
function canSeeReconciliation(can: (need: string) => boolean): boolean {
  return can("pay:admin") || (can("pay:reconcile") && can("pay:operate"));
}

export function PayNav() {
  const { pathname } = useLocation();
  const { can } = useCapabilities();
  const active = activeTabFor(pathname);
  const tabs = PAY_TABS.filter((tab) => {
    if (tab.key === "reconciliation") return canSeeReconciliation(can);
    return true;
  });

  const [helpOpen, setHelpOpen] = useState(false);

  return (
    <div className="flex flex-wrap items-center gap-2">
      <Tabs value={active} className="min-w-0 flex-1">
        <TabsList variant="line" aria-label="交易模块视图" className="w-full max-w-full justify-start overflow-x-auto">
          {tabs.map((tab) => (
            <TabsTrigger
              key={tab.key}
              value={tab.key}
              className="max-md:h-11 pointer-coarse:h-11"
              nativeButton={false}
              render={<NavLink to={tab.to} end={tab.key === "overview"} />}
            >
              {tab.label}
            </TabsTrigger>
          ))}
        </TabsList>
      </Tabs>
      <Button
        variant="ghost"
        size="sm"
        className={`shrink-0 ${PAY_TOUCH_BUTTON}`}
        data-testid="pay-help-open"
        onClick={() => setHelpOpen(true)}
      >
        <CircleHelpIcon data-icon="inline-start" />
        使用帮助
      </Button>
      <PayHelpDialog open={helpOpen} onOpenChange={setHelpOpen} />
    </div>
  );
}
