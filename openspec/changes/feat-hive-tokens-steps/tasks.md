# Tasks: feat-hive-tokens-steps

> 本 change 由 Hive 前端实现子代理自主闭环（worktree `hive-tokens-steps`）；独立复核 / 合并 / 部署由主代理承接。

## 0. 规格与基线

- [x] 0.1 proposal / design / specs 增量与验收口径对齐（`api-tokens` ADDED 创建令牌对话框 Steps 步骤语义 / 校验提交与一次性明文 /
  取消错误态与窄屏桌面布局；`console-ux` ADDED Steps 对话框可变步数流程复用 + PermissionPicker dialog `hideSave`；每个 Requirement ≥1 Scenario）
- [x] 0.2 受影响文件盘点（before/after 审计清单，UNCOVERED=0）：
  `apps/web/src/routes/tokens-page.tsx`、`apps/web/src/routes/tokens-page.test.tsx`、
  `apps/web/src/components/blocks/permission-picker.tsx`、`apps/web/src/components/blocks/permission-picker.test.tsx`、
  `tools/screenshot-tokens-steps.mjs`、`openspec/changes/feat-hive-tokens-steps/**`。
- [x] 0.3 无 HTTP API 变更（沿用 `GET/POST /api/tokens`、`DELETE /api/tokens/:id`、`GET /api/auth/me`），无需 CLI 同步。
- [x] 0.4 基线：rebase origin/main `adf9a6ed`；web 测试基线实测 125 文件 / 1431 测试（brief 记 126/1442，与实测不符，报告如实记录）。

## 1. 实现批次（单批交付，可独立回滚）

- [x] 1.1 `PermissionPicker` dialog 形态支持 `hideSave`：隐藏动作行（取消/保存）与危险授予门，保留统计/chips/提示；page 形态与默认 dialog 不变；
  `permission-picker.test.tsx` 增 dialog `hideSave` 用例 → `pnpm --filter @fde2e-hive/web test -- src/components/blocks/permission-picker.test.tsx` 全绿。
- [x] 1.2 `CreateTokenDialog` 迁 `Steps variant="dialog"`：固定标题「创建访问令牌」+ sr-only 描述；动态步数（只读 1 步直创、含写权限 2 步
  `fill` → `confirm`）；页脚「取消 / 创建令牌 或 下一步：确认写权限」/「上一步 / 仍要创建」（`TOUCH` 44px）；已完成步回跳保留草稿、
  在途禁回跳与页脚禁用；校验/错误/一次性明文/取消重开重置保持；桌面两栏 + 列表视口 ≥260px 与 390 单滚动保持。
- [x] 1.3 `tokens-page.test.tsx` 更新/新增用例（Steps 语义、只读短路、写权限确认步、前进/后退/回跳与草稿焦点、校验拦截、
  payload 精确、一次性明文与 verify、在途禁用/禁回跳、失败退回、取消/重开重置、390 窄屏 44px、桌面两栏）；全量
  `pnpm --filter @fde2e-hive/web test`、`typecheck`、改动文件 `vp lint --deny-warnings`、`pnpm audit:contrast`、
  `openspec validate feat-hive-tokens-steps --strict` 全绿。
- [x] 1.4 交付证据：`tools/screenshot-tokens-steps.mjs`（`SHOT_SET=before/after`，mock API 确定性 fixture；before 采集自 e33d0943 工作树，`e33d0943..adf9a6ed` 的 apps/web 完全一致）→ `.agents/reports/hive/hive-tokens-steps/`（before 20 张 + after 37 张 = 57 张，1440/390 × dark/light + after 375；before/after 截图；
  只读填写步、写权限填写步、确认步、校验态、提交在途、一次性明文；采样 1440 两栏/列表视口 ≥260、390 无溢出/44px）→ `gen-steps.mjs`
  实跑全量 vitest 生成 `steps.json` → `e2e-report-gen.mjs` 生成 `report.html`（UNCOVERED=0、绑定最终 head）。
- [x] 1.5 显式路径 `git add` 提交并推送 `origin feat/tokens-steps`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）；dev server 按 pid 回收并验证端口释放。

## 审查门禁（交付前必须全勾；由主代理独立子代理执行，实现方不兼任）

- [ ] **A 安全红队**（独立子代理）：创建令牌无新增输入/注入面；未绕过名称/有效期校验或写权限确认；一次性明文只在创建响应出现一次、关闭后不可再取；verify 仅 Bearer 不带 cookie。
  - 证据：主代理复核报告
- [ ] **B 功能与链路红队**（独立子代理）：只读单步直创、写权限两步确认、回跳草稿、payload 精确、失败退回、取消重开重置可复现；五态与既有列表/吊销不回归；`/capabilities`、`/tunnels`、`/oidc-clients`、`/permission-templates`、`/invite-registrations` 不回归。
  - 证据：主代理复核报告
- [ ] **C 视觉与设备红队**（独立子代理）：1440×900 / 390×844 亮暗截图；Steps Dialog 步骤条/独立滚动/无横向溢出/亮暗可读/44px；1440 两栏且选择器列表视口 ≥260px；before/after 审计。
  - 证据：主仓 `.agents/reports/hive/hive-tokens-steps/report.html` + 主代理复核报告
- [ ] **P0/P1 清零**；P2 已进 backlog 并标注去向
- [ ] 缺陷分级表已回填（P0/P1/P2 数量、修复提交、豁免理由）

## 验收

- [x] 相关单测 / 脚本输出已贴报告（命令 + 退出码 + 关键行）
- [x] E2E HTML 图文报告（脚本生成，禁手写；每步截图；before/after 绑定 head）
- [ ] 交付链接非 localhost / 127.0.0.1（主代理合并/部署后）
- [x] 规格变更已回写 change（api-tokens / console-ux 增改均落 specs delta）

## Workflow follow-up（主代理）

- [ ] 主代理独立三轴复核 → P0/P1 清零 → PR → CI 绿 → squash merge main → `openspec archive feat-hive-tokens-steps` → 主仓子模块指针更新。
