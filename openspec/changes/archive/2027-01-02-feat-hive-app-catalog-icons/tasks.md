# Tasks: feat-hive-app-catalog-icons

## S. 规格

- [x] S1 事实盘点：origin/main `1874e4ae` 的 `/apps` 12 张应用卡 0 图标（`app-icon`/`img` 计数 0）；`AppIcon` 已在 accounts 首页/我的应用/应用中心/OIDC 同意页使用；`APPLICATIONS` 12 个 key（0042 + 0047）逐个核对 `ICON_LIBRARY_KEYS`（chat/tokenapi/dive/skills 有母图）与 `APP_GLYPHS`（其余 8 key 均已有字形）
- [x] S2 `openspec/changes/feat-hive-app-catalog-icons/{proposal.md,tasks.md,specs/console-ux/spec.md}`（ADDED：管理端应用目录卡片应用图标）；`openspec validate feat-hive-app-catalog-icons --type change --strict --json` valid 0 issues

## C. 页面实现

- [x] C1 `apps/web/src/routes/admin/apps-catalog-page.tsx`：卡片头部 `AppIcon appKey={app.key}`（标题前、与状态徽章同行；标题 `min-w-0 flex-1 break-words`、外层 `min-w-0 flex-1` 可收缩、390 不溢出）；`CardTitle` 文本、分类/可见范围、描述、能力计数、管理按钮保留；不手写图标、不新增依赖、不改后端/API 类型
- [x] C2 `apps/web/src/lib/app-icon.ts` 核对：12 key 无需补映射（`ICON_LIBRARY_KEYS`/`APP_GLYPHS` 已覆盖；不发明新图标库 key）→ 文件无改动

## T. 测试与门禁

- [x] T1 `apps/web/src/routes/admin/apps-catalog-page.test.tsx`：`CATALOG_APPS` 12 条 fixture；断言 12 张卡都有 `[data-slot="app-icon"]` 且计数与卡片一致、位于标题前、`aria-hidden`；已收录 key 渲染 `<img>`（4 个，src=centerOrigin/icons/key/64.png）、未收录 key 渲染 `<svg>`（8 个）无 `img`
- [x] T2 负向验证：删去 `AppIcon` 组件后新增 2 条断言变红（2 failed | 9 passed），恢复后 11 passed
- [x] T3 门禁：`pnpm --filter @fde2e-hive/web test` 134 文件 / 1569 测试全绿；`tsc --noEmit` 0 错；改动 2 文件 `vp lint --deny-warnings` 0 warnings / 0 errors；`pnpm audit:contrast` 40/40 PASS；`git diff --check` 0；openspec strict valid

## E. 证据与交付

- [x] E1 `tools/screenshot-app-catalog-icons.mjs`（before=origin/main `1874e4ae` / after=本分支；`/apps` 12 张卡 mock fixture × 1440/390 × dark/light；采样每卡 `appIconCount`/`img`/`svg` 字形、无横向溢出、pageErrors；before 0 图标 / after 12 图标）→ 主仓 `.agents/reports/hive/hive-app-catalog-icons/{before,after}/` PNG
- [x] E2 `gen-app-catalog-icons.mjs` 读 manifest 真实采样（head/base/setBinding/cleanWorktree + PNG mtime 对表）+ 实跑全量 vitest/门禁生成 `steps.json` → `apps-catalog/scripts/e2e-report-gen.mjs` → `report.html`（PASS 0 FAIL、UNCOVERED=0、绑定最终 head）
- [x] E3 显式路径 `git add` 提交并推送 `origin feat/hive-app-catalog-icons`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）；before/after dev server 按 pid 回收
- [ ] 主代理独立复核 → PR → CI 绿 → squash merge main → `openspec archive feat-hive-app-catalog-icons`
