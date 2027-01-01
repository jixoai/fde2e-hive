# Tasks: feat-hive-oidc-clients-steps

> 本 change 由 Hive 前端实现子代理自主闭环（worktree `hive-oidc-clients-steps`）；独立复核 / 合并 / 部署由主代理承接。

## 0. 规格与基线

- [x] 0.1 proposal / specs 增量与验收口径对齐（`oidc-admin-ui` MODIFIED 列表与注册 + ADDED 步骤语义/校验与窄屏；`console-ux` ADDED Steps Dialog 内嵌形态；每个 Requirement ≥1 Scenario）
- [x] 0.2 受影响文件盘点（before/after 审计清单，UNCOVERED=0）：
  `apps/web/src/components/blocks/steps.tsx`、`apps/web/src/components/blocks/steps.test.tsx`、
  `apps/web/src/routes/admin/oidc-clients-page.tsx`、`apps/web/src/routes/admin/oidc-clients-page.test.tsx`、
  `tools/screenshot-oidc-clients-steps.mjs`、`openspec/changes/feat-hive-oidc-clients-steps/**`。
- [x] 0.3 无 HTTP API 变更（沿用 `/api/admin/oauth/clients*`），无需 CLI 同步。

## 1. 实现批次（单批交付，可独立回滚）

- [x] 1.1 `Steps` 增加可选 `variant="dialog"`（默认 `default`、`sheet` 保持既有 API/外观零变化）：dialog 形态共享 embedded 布局分支，`data-variant="dialog"`、步骤条纵向紧凑、内容区 `min-h-0 flex-1 overflow-y-auto px-4 pt-2 pb-4`、页脚仅 `shrink-0`；`steps.test.tsx` 补 dialog 形态语义（回跳/焦点/aria/滚动/布局）断言 → `pnpm --filter @fde2e-hive/web test -- src/components/blocks/steps.test.tsx` 全绿。
- [x] 1.2 `OIDCClientsPage` 注册向导迁到 `Steps`：标题改「注册 OIDC 应用」、去掉「· {step}/2」与第一步/第二步说明句（`DialogDescription` 改 sr-only）；手写步进按钮移入 `Steps.footer`（取消/上一步 + 下一步/注册应用，窄屏 44px）；保留全部字段校验/提交 payload/secret 一次性展示/错误与提交中态/焦点归还；已完成步回跳保留草稿并清错误；提交在途禁回跳与禁用页脚 → 目视 + 单测断言。
- [x] 1.3 `oidc-clients-page.test.tsx` 补 Steps 向导用例（步骤语义/无手写步数文案 / 前进后退与回跳草稿保留与焦点 / 步骤 1 校验拦截 / 步骤 2 校验拦截 / 提交 payload 含 confidential 分支与 secret 一次性 / 提交在途禁用禁回跳 / 390 窄屏 44px 与内容滚动）；全量 `pnpm --filter @fde2e-hive/web test`、`typecheck`、改动文件 `vp lint --deny-warnings`、`pnpm audit:contrast`、`openspec validate feat-hive-oidc-clients-steps --strict` 全绿。
- [x] 1.4 交付证据：`tools/screenshot-oidc-clients-steps.mjs`（`SHOT_SET=before/after`，mock API，确定性 fixture；before 采集自 origin/main `e1cbd33e`）→ 主仓 `.agents/reports/hive/hive-oidc-clients-steps/`（before 20 张 / after 23 张 = 43 张，1440/390/375 × dark/light；步骤 1/2、校验拦截（步骤 1/2）、完整填写、提交在途、一次性 secret、未改动 OneTimeSecretDialog 对照；after 全部几何断言 overflowOk=true、dialogOverflowOk=true、pageErrors=[]，窄屏触控 ≥44px 实测）→ `gen-steps.mjs` 读 manifest 真实采样并实跑 vitest 生成 `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` 生成 `report.html`（43/43 PASS、UNCOVERED=0、证据绑定最终 head）。
- [x] 1.5 显式路径 `git add` 提交并推送 `origin feat/oidc-clients-steps`（commit trailer `🤖jixoai/fde2e-hive@tide73⌨️`）。

## 审查门禁（交付前必须全勾；由主代理独立子代理执行，实现方不兼任）

- [ ] **A 安全红队**（独立子代理）：注册向导无新增输入/注入面；确认未绕过步骤 1/2 校验、未在提交前跳过校验、未泄露 secret 到列表/详情；攻击脚本全被拒。
  - 证据：主代理复核报告
- [ ] **B 功能与链路红队**（独立子代理）：向导两步前进/回退/回跳、校验拦截、提交 payload（public / confidential / PKCE / 回调与登出字段）与成功回执可复现；五态（加载/空/错/权限不足/成功）不被破坏；`/capabilities` 与 `/tunnels` Steps 不回归。
  - 证据：主代理复核报告
- [ ] **C 视觉与设备红队**（独立子代理）：1440×900 / 390×844（+375 窄屏）亮暗截图；Dialog 步骤条纵向紧凑、内容独立滚动、页面与对话框无横向溢出、亮暗可读、before/after 审计。
  - 证据：主仓 `.agents/reports/hive/hive-oidc-clients-steps/report.html` + 主代理复核报告
- [ ] **P0/P1 清零**；P2 已进 backlog 并标注去向
- [ ] 缺陷分级表已回填（P0/P1/P2 数量、修复提交、豁免理由）

## 验收

- [x] 相关单测 / 脚本 dry-run 输出已贴报告（命令 + 退出码 + 关键行）
- [x] E2E HTML 图文报告（脚本生成，禁手写；每步截图；before/after 绑定 head）
- [ ] 交付链接非 localhost / 127.0.0.1（主代理合并/部署后）
- [x] 规格变更已回写 change（oidc-admin-ui / console-ux 增删改均落 specs delta）

## Workflow follow-up（主代理）

- [ ] 主代理独立三轴复核 → P0/P1 清零 → PR → CI 绿 → squash merge main → `openspec archive feat-hive-oidc-clients-steps` → 主仓子模块指针更新。
