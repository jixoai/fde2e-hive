# Tasks: feat-hive-permission-templates-steps

> 本 change 由 Hive 前端实现子代理自主闭环（worktree `hive-permission-templates-steps`）；独立复核 / 合并 / 部署由主代理承接。

## 0. 规格与基线

- [x] 0.1 proposal / specs 增量与验收口径对齐（`permission-templates` ADDED 套用流程 Steps 三元语义；`console-ux` ADDED 套用流程 Steps 对话框底座；每个 Requirement ≥1 Scenario）
- [x] 0.2 受影响文件盘点（before/after 审计清单，UNCOVERED=0）：
  `apps/web/src/components/blocks/template-apply-dialog.tsx`、`apps/web/src/components/blocks/template-apply-dialog.test.tsx`、
  `apps/web/src/routes/admin/permission-templates-page.tsx`、`apps/web/src/routes/admin/permission-templates-page.test.tsx`、
  `apps/web/src/routes/admin/org-detail-page.test.tsx`、`apps/web/src/routes/admin/account-domains-pages.test.tsx`、
  `tools/screenshot-permission-templates-steps.mjs`、`openspec/changes/feat-hive-permission-templates-steps/**`。
- [x] 0.3 无 HTTP API 变更（沿用 apply/batch-apply/customers/{id}/template/orgs/{id}/grants/apply-template），无需 CLI 同步；`steps.tsx` 组件本体不变。

## 1. 实现批次（单批交付，可独立回滚）

- [x] 1.1 共用底座 `template-apply-dialog.tsx`：`TemplateApplyStepsDialog`（Steps variant="dialog" 壳）、`TemplateApplyDiffList`/`TemplateApplyResultList`、`TemplateApplyPreviewHeading`、`TemplateApplyErrorAlert`/`TemplateApplyStaleAlert`、`TemplateApplyBackButton`/`TemplateApplyNextButton`、步骤常量与 `completedTemplateApplyStep`；`TemplateApplyDialog` 保持 props 并改为 select → preview → confirm 三步。
- [x] 1.2 `permission-templates-page.tsx` 的套用模板/批量套用两个对话框迁到 Steps：step 状态机由对话框持有、已完成步回跳、在途禁回跳/禁关闭/控件禁用、409 回退预览步、取消重开重置；标题固定 + `DialogDescription` sr-only；保留 dryRun/confirmed/previewHash payload 与错误/空/加载态。
- [x] 1.3 测试：新增 `template-apply-dialog.test.tsx`（10+ 用例）；更新 `permission-templates-page.test.tsx`（Steps 三步/回跳/未选目标禁用/409 回退/在途/重开重置/批量套用/390 触控）；更新 `account-domains-pages.test.tsx`、`org-detail-page.test.tsx`（三步流程 + 组织套用模板用例）；全量 `pnpm --filter @fde2e-hive/web test`、`typecheck`、改动文件 `vp lint --deny-warnings`、`pnpm audit:contrast`、`openspec validate feat-hive-permission-templates-steps --strict` 全绿。
- [x] 1.4 交付证据：`tools/screenshot-permission-templates-steps.mjs`（`SHOT_SET=before/after`，mock API，确定性 fixture；before 采集自 origin/main `3f3e2293`）→ 主仓 `.agents/reports/hive/hive-permission-templates-steps/`（before/after 1440/390/375 × dark/light 各步与预览/确认态）→ `gen-steps.mjs` 读 manifest 真实采样并实跑全量 vitest 生成 `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` 生成 `report.html`（UNCOVERED=0、证据绑定最终 head）。
- [ ] 1.5 显式路径 `git add` 提交并推送 `origin feat/permission-templates-steps`（commit trailer `🤖jixoai/fde2e-hive@tide73⌨️`）。

## 审查门禁（交付前必须全勾；由主代理独立子代理执行，实现方不兼任）

- [ ] **A 安全红队**（独立子代理）：套用流程无新增输入/注入面；确认写入必经预览步与 previewHash 校验；未绕过步骤校验/未在途重复提交；admin 门不变。
  - 证据：主代理复核报告
- [ ] **B 功能与链路红队**（独立子代理）：三处入口前进/回退/回跳、校验拦截、dryRun/confirmed payload（replace/append、目标选择、previewHash）、409 回退重新预览；五态不被破坏；`/capabilities`、`/tunnels`、`/oidc-clients` Steps 不回归。
  - 证据：主代理复核报告
- [ ] **C 视觉与设备红队**（独立子代理）：1440×1000 / 390×844（+375 窄屏）亮暗截图；Steps dialog 步骤条纵向紧凑、内容独立滚动、对话框与页面无横向溢出、亮暗可读、before/after 审计。
  - 证据：主仓 `.agents/reports/hive/hive-permission-templates-steps/report.html` + 主代理复核报告
- [ ] **P0/P1 清零**；P2 已进 backlog 并标注去向
- [ ] 缺陷分级表已回填（P0/P1/P2 数量、修复提交、豁免理由）

## 验收

- [x] 相关单测 / 脚本 dry-run 输出已贴报告（命令 + 退出码 + 关键行）
- [x] E2E HTML 图文报告（脚本生成，禁手写；每步截图；before/after 绑定 head）
- [ ] 交付链接非 localhost / 127.0.0.1（主代理合并/部署后）
- [x] 规格变更已回写 change（permission-templates / console-ux 增删改均落 specs delta）

## Workflow follow-up（主代理）

- [ ] 主代理独立三轴复核 → P0/P1 清零 → PR → CI 绿 → squash merge main → `openspec archive feat-hive-permission-templates-steps` → 主仓子模块指针更新。
