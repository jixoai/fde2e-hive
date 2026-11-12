// FDE2E Hive web —— 技能库 /apps/skills 路由壳（应用组，hive-app-integrations）
//
// **占位容器**：本文件只负责路由壳与能力可见性，业务页面（技能库目录 / 技能详情 / 治理收件箱 /
// 使用记录 / 网络与同步）由后续页面代理在本文件内实现，**导出名 `SkillsApp` 与文件路径保持不变**
// （`router.tsx` 以 `apps/skills/*` 通配承接子路由，子路由分工在容器内部用 `<Routes>` /
// `useLocation` 完成，不改 router 路径）。
//
// 权限口径：导航对 admin 直通（`nav-items.ts`），页面**只认能力** `skills:read`——
// 与 BFF `requireCapability` 一致（服务端不因 admin 角色免检，直连 URL 也必须给权限态，
// 不能只靠导航隐藏）。
import { PackageIcon } from "lucide-react";

import { EmptyState } from "@/components/blocks/empty-state";
import { PageHeader } from "@/components/blocks/page-header";
import { CapabilityGate } from "@/lib/capability-gate";

export function SkillsApp() {
  return (
    <div className="flex flex-col gap-4" data-app="skills">
      <PageHeader
        eyebrow="应用"
        title="技能库"
        description="浏览、检索与治理团队的技能资产：目录、详情与治理收件箱。"
      />
      <CapabilityGate need="skills:read">
        <EmptyState
          icon={<PackageIcon />}
          title="技能库正在接入"
          description="页面正在迁移为 Hive 原生视图；接入完成后可在此浏览技能目录与治理记录。"
        />
      </CapabilityGate>
    </div>
  );
}
