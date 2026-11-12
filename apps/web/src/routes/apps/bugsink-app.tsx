// FDE2E Hive web —— 错误监控 /apps/bugsink 路由壳（应用组，hive-app-integrations）
//
// **占位容器**：本文件只负责路由壳与能力可见性，业务页面（项目列表 / issue 列表 / issue 详情 /
// 接入向导）由后续页面代理在本文件内实现，**导出名 `BugsinkApp` 与文件路径保持不变**
// （`router.tsx` 以 `apps/bugsink/*` 通配承接子路由，子路由分工在容器内部用 `<Routes>` /
// `useLocation` 完成，不改 router 路径）。
//
// 权限口径：导航对 admin 直通（`nav-items.ts`），页面**只认能力** `bugtracker:read`——
// 与 BFF `requireCapability` 一致（服务端不因 admin 角色免检，直连 URL 也必须给权限态，
// 不能只靠导航隐藏）。
import { BugIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { CapabilityGate } from "@/lib/capability-gate";

export function BugsinkApp() {
  return (
    <div className="flex flex-col gap-4" data-app="bugsink">
      <PageHeader
        eyebrow="应用"
        title="错误监控"
        description="汇总各接入点的运行时异常：按项目分诊、处置问题、追溯堆栈。"
      />
      <CapabilityGate need="bugtracker:read">
        <EmptyState
          icon={<BugIcon />}
          title="错误监控正在接入"
          description="页面正在迁移为 Hive 原生视图；接入完成后可在此按项目浏览与处置异常。"
        />
      </CapabilityGate>
    </div>
  );
}
