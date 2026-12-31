// FDE2E Hive web —— 交易 `/pay` 应用容器（feat-hive-pay W2）
//
// 承接 `/pay/*` 通配路由，把子屏分给页面组件（router 只注册 `/pay/*`）。
// 信息架构：总览 / 应用 / 商品 / 渠道 / 订单 / 对账中心 / 通知投递 / 交易系统。
// 权限口径：入口门＝`pay:read` 或分配派生的 `pay.app:*`（`PayEntryGate`）；
// 页面内动作再按全局能力（pay:operate/secrets/reconcile/admin）与应用分配角色（myRole）
// 二者满足其一控制；服务端仍二次校验。
// 实时通道：本容器挂载 SSE（`/api/pay/events/stream`），连通时关闭页面轮询兜底；
// 断线/不支持时退回 15s 轮询。
import type * as React from "react";
import { Navigate, Route, Routes } from "react-router";

import { AppDetailPage } from "@/routes/pay/app-detail-page";
import { AppsPage } from "@/routes/pay/apps-page";
import { ChannelDetailPage } from "@/routes/pay/channel-detail-page";
import { ChannelsPage } from "@/routes/pay/channels-page";
import { NotificationsPage } from "@/routes/pay/notifications-page";
import { OrderDetailPage } from "@/routes/pay/order-detail-page";
import { OrdersPage } from "@/routes/pay/orders-page";
import { OverviewPage } from "@/routes/pay/overview-page";
import { PayNav } from "@/routes/pay/pay-nav";
import { ProductsPage } from "@/routes/pay/products-page";
import { PayEntryGate } from "@/routes/pay/pay-shared";
import {
  PayRealtimeContext,
  payRealtimeFallbackInterval,
  usePayEventStream,
} from "@/routes/pay/pay-hooks";
import { ReconciliationPage } from "@/routes/pay/reconciliation-page";
import { SystemPage } from "@/routes/pay/system-page";

function PayRealtime({ children }: { children: React.ReactNode }) {
  const status = usePayEventStream(true);
  return (
    <PayRealtimeContext.Provider value={payRealtimeFallbackInterval(status)}>
      {children}
    </PayRealtimeContext.Provider>
  );
}

export function PayApp() {
  return (
    <PayEntryGate>
      <PayRealtime>
        <PayNav />
        <Routes>
          <Route index element={<OverviewPage />} />
          <Route path="apps" element={<AppsPage />} />
          <Route path="apps/:id" element={<AppDetailPage />} />
          <Route path="products" element={<ProductsPage />} />
          <Route path="channels" element={<ChannelsPage />} />
          <Route path="channels/:id" element={<ChannelDetailPage />} />
          <Route path="orders" element={<OrdersPage />} />
          <Route path="orders/:id" element={<OrderDetailPage />} />
          <Route path="reconciliation" element={<ReconciliationPage />} />
          <Route path="notifications" element={<NotificationsPage />} />
          <Route path="system" element={<SystemPage />} />
          {/* 未知子路径不落白屏：回到总览。 */}
          <Route path="*" element={<Navigate to="/pay" replace />} />
        </Routes>
      </PayRealtime>
    </PayEntryGate>
  );
}
