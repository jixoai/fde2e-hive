# Tasks

- [x] 1.1 新组件 `Steps`（`apps/web/src/components/blocks/steps.tsx`）：官方底座件组合（Badge 步骤标记/Button 回跳触发器/Separator 连接线 + lucide 单色），`steps`/`current`/`onStepChange`/`children`/`footer`，根 `ol`+`aria-current="step"`+`data-status`（done/current/upcoming），完成步可点击回跳，窄屏纵向布局标记，不锁焦点、不新增 z-index；配套 `steps.test.tsx`（当前步/完成步/点击回跳/键盘/纵向/footer）。
- [x] 1.2 `PermissionPicker` 可选 `hideSave`（page 形态隐藏内置「保存变更」按钮与危险授予确认门、保留「重置」并在摘要显示「待确认」；dialog 形态与 `/tokens`、`/invite-registrations` 零回归）；`permission-picker.test.tsx` 补 `hideSave` 分支。
- [x] 1.3 `/capabilities` 重构为 3 步工作流：步骤 1 选择账户（搜索/单选/`?accountId=` 深链自动进入下一步）→ 步骤 2 配置能力（主体摘要 + 能力目录 + 变更摘要）→ 步骤 3 确认并保存（只读变更清单 + 直接能力明细 + 单项回收 + 破坏性移除二次确认 + 保存/重试）；加载/错误/空/成功五态与既有错误语义（能力清单加载失败隐藏保存入口）保留；保存 payload 与 `buildGrantPayload` 不变。
- [x] 1.4 `capabilities-page.test.tsx` 重写覆盖步骤流（未选空态 / 深链直达 / ?step=confirm 与 ?step=select / 下一步与上一步 / 搜索无结果 / 回收单品与回收后立即保存不写回过期项 / 保存 payload / 保存失败→改选→重试走同一确认门 / 失败跨账户不串 / 重置清确认门 / 破坏性移除取消与确认 / 加载失败隐藏保存 / 切账户重置）；`tsc --noEmit`、vitest 全量、`vp lint`（改动文件 0 诊断）。
- [x] 1.5 设计文档：`design/accounts-domains/admin-console/README.md` 能力分配条目更新为 3 步流程；截图矩阵（`tools/screenshot-capabilities-steps.mjs`，before/after 成对，落 `.agents/reports/hive/hive-capabilities-steps/`）+ E2E HTML 报告（脚本生成，27 步 / UNCOVERED=0）。
- [ ] 1.6 `openspec validate feat-hive-capabilities-steps --strict`；独立子代理复核（A 功能/B 交互与 a11y/C 视觉）→ P0/P1 清零 → PR → CI 绿 → squash merge main → 归档 → 部署生产（`deploy/hive/deploy-go.sh`）→ 线上验证 (`https://hive.fde2e.com/capabilities`) → fde2e 指针更新 → 交付 Owner 公网链接。
- [ ] 2.1 第二阶段（部署后）：全站页面审查（哪些页面值得 Steps/向导化重构）+ Shift-Left 方案，交付 Owner（不在本 change 实现）。
