// FDE2E Hive web —— 错误监控 /apps/bugsink（应用组，hive-app-integrations B4/B5）
//
// 容器职责：承接 `apps/bugsink/*` 通配路由，把四屏分给页面组件（router 不细分路径）；
// 导出名 `BugsinkApp` 与文件路径保持不变。
//
// 子路由：
// - `/apps/bugsink`                     项目列表
// - `/apps/bugsink/issues`              问题列表（?project=&status=&q=&sort=）
// - `/apps/bugsink/issues/:friendlyId`  issue 详情
// - `/apps/bugsink/setup`               接入向导（DSN，仅 bugtracker:manage）
//
// 权限口径：每个页面自己挂 `CapabilityGate`（读＝bugtracker:read；写＝bugtracker:triage；
// DSN＝bugtracker:manage）——直连 URL 也有权限态，不依赖导航隐藏（服务端同样二次校验）。
import { Navigate, Route, Routes } from "react-router";

import { BugsinkIssueDetailPage } from "@/routes/apps/bugsink/issue-detail-page";
import { BugsinkIssuesPage } from "@/routes/apps/bugsink/issues-page";
import { BugsinkProjectsPage } from "@/routes/apps/bugsink/projects-page";
import { BugsinkSetupPage } from "@/routes/apps/bugsink/setup-page";

export function BugsinkApp() {
  return (
    <Routes>
      <Route index element={<BugsinkProjectsPage />} />
      <Route path="issues" element={<BugsinkIssuesPage />} />
      <Route path="issues/:friendlyId" element={<BugsinkIssueDetailPage />} />
      <Route path="setup" element={<BugsinkSetupPage />} />
      {/* 未知子路径不落白屏：回到项目列表。 */}
      <Route path="*" element={<Navigate to="/apps/bugsink" replace />} />
    </Routes>
  );
}
