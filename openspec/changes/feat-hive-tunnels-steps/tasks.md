# Tasks: feat-hive-tunnels-steps

> 本 change 由 Hive 前端实现子代理自主闭环（worktree `hive-tunnels-steps`）；独立复核 / 合并 / 部署由主代理承接。

## 0. 规格与基线

- [x] 0.1 proposal / specs 增量与验收口径对齐（`tunnel-ui` MODIFIED 创建向导；`console-ux` ADDED Steps Sheet 内嵌形态；每个 Requirement ≥1 Scenario）
- [x] 0.2 受影响文件盘点（before/after 审计清单，UNCOVERED=0）：
  `apps/web/src/components/blocks/steps.tsx`、`apps/web/src/components/blocks/steps.test.tsx`、
  `apps/web/src/routes/tunnels/tunnel-create-sheet.tsx`、`apps/web/src/routes/tunnels-page.test.tsx`、
  `tools/screenshot-tunnels-steps.mjs`、`openspec/changes/feat-hive-tunnels-steps/**`。
- [x] 0.3 无 HTTP API 变更（沿用 `/api/tunnels*`），无需 CLI 同步。

## 1. 实现批次（单批交付，可独立回滚）

- [x] 1.1 `Steps` 增加可选 `variant?: "default" | "sheet"`（默认 `default` 保持既有 API/外观零变化）：sheet 形态纵向紧凑步骤条、`data-variant`、内容区 `min-h-0 flex-1 overflow-y-auto`、页脚由调用方承接；`steps.test.tsx` 补默认形态回归 + sheet 形态语义（回跳/焦点/aria）断言 → `pnpm --filter @fde2e-hive/web test -- src/components/blocks/steps.test.tsx` 全绿。
- [x] 1.2 `TunnelCreateSheet` 迁到 `Steps`：移除手写 `Progress` 与「第 N 步 / 共 3 步 · 标题」文案，模式徽章移到 `SheetHeader`，`SheetDescription` 改 `sr-only`（满足 aria-describedby 且不增说明文案）；保留 `wizardStepIssues`/`buildCreateInput`/额度禁用/模式与目标分支/加载错误态；已完成步回跳清问题并保留草稿；提交在途禁回跳；页脚按钮 44px 触控类 → 目视 + `tunnels-page.test.tsx` 断言。
- [x] 1.3 `tunnels-page.test.tsx` 补创建向导 Steps 用例（步骤语义/无 Progress 与手写文案 / 前进后退与回跳草稿保留与焦点 / 校验拦截 / 提交 payload 代理固定与弹性隧道既有回归 / 窄屏 44px 与内容滚动）；全量 `pnpm --filter @fde2e-hive/web test`、`typecheck`、改动文件 `vp lint`、`pnpm audit:contrast`、`openspec validate feat-hive-tunnels-steps --strict` 全绿。
- [x] 1.4 交付证据：`tools/screenshot-tunnels-steps.mjs`（`SHOT_SET=before/after`，mock API，确定性 fixture；before 采集自 origin/main `41522687`）→ 主仓 `.agents/reports/hive/hive-tunnels-steps/`（before 19 张 / after 21 张，1440/390×dark/light + 375 dark；步骤 1/2/3、校验拦截、隧道分支、额度拦截；几何断言无横向溢出 + pageerror=0 + 窄屏触控 ≥44px 实测）→ `gen-steps.mjs` 读 manifest 真实采样并实跑 vitest 生成 `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` 生成 `report.html`（证据绑定最终 head，UNCOVERED=0）。
- [x] 1.5 显式路径 `git add` 提交并推送 `origin feat/tunnels-steps`（commit trailer `🤖jixoai/fde2e-hive@tide73⌨️`）。

## 审查门禁（交付前必须全勾；由主代理独立子代理执行，实现方不兼任）

- [ ] **A 安全红队**（独立子代理）：创建向导无新增输入/注入面；确认未绕过 `tunnel-quota-blocked` 禁用、未在提交前跳过校验、未泄露凭据到列表；攻击脚本全被拒。
  - 证据：主代理复核报告
- [ ] **B 功能与链路红队**（独立子代理）：向导三步骤前进/回退/回跳、校验拦截、提交 payload（proxy fixed/elastic、tunnel）与创建成功回执可复现；五态（加载/空/错/权限不足/成功）不被破坏；`/capabilities` Steps 不回归。
  - 证据：主代理复核报告
- [ ] **C 视觉与设备红队**（独立子代理）：375×667 / 390×844 / 768×1024 / 1440×900 四档截图；Sheet 内步骤条纵向紧凑、内容独立滚动、页面与 Sheet 无横向溢出、亮暗可读、before/after 审计。
  - 证据：主仓 `.agents/reports/hive/hive-tunnels-steps/report.html` + 主代理复核报告
- [ ] **P0/P1 清零**；P2 已进 backlog 并标注去向
- [ ] 缺陷分级表已回填（P0/P1/P2 数量、修复提交、豁免理由）

## 验收

- [x] 相关单测 / 脚本 dry-run 输出已贴报告（命令 + 退出码 + 关键行）
- [x] E2E HTML 图文报告（脚本生成，禁手写；每步截图；before/after 绑定 head）
- [ ] 交付链接非 localhost / 127.0.0.1（主代理合并/部署后）
- [x] 规格变更已回写 change（console-ux / tunnel-ui 增删改均落 specs delta）

## Workflow follow-up（主代理）

- [ ] 主代理独立三轴复核 → P0/P1 清零 → PR → CI 绿 → squash merge main → `openspec archive feat-hive-tunnels-steps` → 主仓子模块指针更新。
