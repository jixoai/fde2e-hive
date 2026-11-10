// FDE2E Hive web —— 建设中占位页（`/audit`）
//
// 审计读面依赖新后端 `GET /api/audit`（tasks.md G3.1），尚未合入本分支；canonical 路由与
// 壳层导航已在 G1 落地，页面给「建设中」空态（官方 Empty）——不留白，也不渲染假数据。
import { ScrollTextIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";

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
