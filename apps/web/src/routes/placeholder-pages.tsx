// FDE2E Hive web —— 建设中占位页（`/tokens`、`/audit`）
//
// 这两面依赖**新后端读面**（tasks.md G3：`GET /api/tokens`、`GET /api/audit`），
// G1 先落 canonical 路由与壳层导航，页面给「建设中」空态（官方 Empty）——不留白，
// 也不渲染假数据。读面就绪后由 G2.6 替换为真实列表。
import { KeyRoundIcon, ScrollTextIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";

export function TokensPage() {
  return (
    <>
      <PageHeader
        title="API 令牌"
        description="用于脚本与 CI 免登录调用 Hive API。"
      />
      <EmptyState
        icon={<KeyRoundIcon />}
        title="API 令牌建设中"
        description="令牌的创建、吊销与作用域管理正在开发中，完成后在此管理。"
      />
    </>
  );
}

export function AuditPage() {
  return (
    <>
      <PageHeader
        title="审计日志"
        description="账户、域名、通道等关键操作会记录在这里。"
      />
      <EmptyState
        icon={<ScrollTextIcon />}
        title="审计日志建设中"
        description="审计事件的查询与筛选正在开发中；事件本身已在后台记录。"
      />
    </>
  );
}
