# Tasks: hive-console-redesign（控制台产品化实现分解）

> 每项给「验收命令 / 证据」。实现分支沿用 `feat/console-redesign`；一切视觉改动
> **before/after 成对截图**（1280 / 390 × 亮 / 暗 四张一组）。硬门：根
> `pnpm lint --deny-warnings` 全程 0 违规。

## G0 — 材质收编与令牌（阻塞一切视觉；串行）

- [x] G0.1 落 `apps/web/vendor/`：`solid-glass.css` 字节快照（源＝
      `fde2e-bu-v1/apps/extension/src/ui/vendor/solid-glass.css`）＋ `LICENSE.solid-glass` ＋
      `PROVENANCE.solid-glass.md`（改本仓路径口径）。
      **证据**：`shasum -a 256 apps/web/vendor/solid-glass.css` ==
      `c3c9e4e739f2b3f991d2412c07970f53df4a54f9d416ec3e8e1c0d5261e84bc3`；`diff` 与 BU 源为空。
- [x] G0.2 改 `apps/web/src/index.css` 导入链为
      `tailwindcss → tw-animate-css → shadcn/tailwind.css → ./vendor/solid-glass.css → ./glass.css`；
      删除 shadcn init 的 `:root/.dark` 色彩变量。
      **证据**：`pnpm --filter @fde2e-hive/web build` 通过；页面出现烟灰玻璃材质（截图）。
- [x] G0.3 新建 `apps/web/src/glass.css` 适配层：CJK 字体栈、品牌 teal 阶、语义族
      （danger/success/warning）、层叠阶 `--layer-*`、`--row-hover`、长列表不加 backdrop-filter
      的性能收窄。
      **证据**：`grep -c "backdrop-filter" apps/web/src/glass.css` 仅浮层/栏；亮暗对比度自查表。
- [x] G0.4 `ThemeProvider` `defaultTheme="dark"`；`index.html` 补 `favicon.svg` + `theme-color`。
      **证据**：E2E `console-errors.json` 中 `favicon.ico 404` 消失；暗色首屏截图。
- [x] G0.5 令牌自检：全站无硬编码色/无裸 arbitrary/无 `!important`/无双层 Card。
      **验收命令**：`pnpm lint --deny-warnings`（根）。

## G1 — 全局壳层（串行，依赖 G0）

- [x] G1.1 统一壳：把 `AdminLayout`（sidebar-07 收编）提升为全站壳，`AuthedShell` 退场；
      侧栏分组＝平台 / 账户 / （admin）管理。
      **证据**：`/`、`/domains`、`/tunnels`、`/webrtc` 与 `/users` 同壳（截图两两对照）。
- [x] G1.2 顶栏：作用域切换器（我的资产 / 全站[admin]）、通知（Popover + Badge）、主题切换、
      账户菜单；窄屏侧栏落 `Sheet`。
      **证据**：390 截图（抽屉开合）；admin 与非 admin 顶栏差异截图。
- [x] G1.3 路由重构：扁平 canonical 路由 + 旧 `/admin/*` 308 重定向；`useLocation` 驱动的
      Breadcrumb 全站化。
      **验收命令**：`pnpm --filter @fde2e-hive/web test`（含 `guards.test.tsx` 更新）；
      `curl -I /admin/accounts` 见 308 → `/users`。
- [x] G1.4 命令面板（⌘K，`Command` 官方件）——跳页 + 全局动作。
      **证据**：键盘开合截图；`Esc` 关闭且焦点归还。
- [x] G1.5 通用组件：`PageHeader`、`Toolbar`、`EmptyState`（引导式）、`ErrorState`、
      `ConfirmDestructive`（type-to-confirm，§3.1）。
      **证据**：组件清单 + 各状态截图；无手写仿制官方件（lint 过）。

## G2 — 页面重做（可并行分组，依赖 G1）

- [ ] G2.1 总览 `/`（身份条 + 指标卡 + 配额用量 + 最近活动 + 快捷动作）。
- [ ] G2.2 域名 `/domains` + 通道 `/tunnels`（工具条 + 表格 + 行操作下拉 + type-to-confirm 危险操作
      + 一次性配置对话框）。
- [ ] G2.3 WebRTC `/webrtc`（凭证卡 + 倒计时 + 配额 + 说明；过期/配额/封禁分型）。
- [ ] G2.4 管理组：账户 `/users`、邀请码 `/invites`、能力 `/capabilities`、注册策略 `/settings`。
- [ ] G2.5 账户与安全：我的账户 `/account`（去开发者口吻）、子账号 `/subaccounts`。
- [ ] G2.6 新面：API 令牌 `/tokens`、审计日志 `/audit`（依赖 G3 后端面）。
      **每项证据**：1280/390 × 亮/暗 四图 before/after + 五态矩阵（加载/空/错误/权限/成功）截图。
- [ ] G2.7 文案归一：术语表落地（清「占位/后续版本/英文枚举/裸 slug」）。
      **验收命令**：`grep -rnE "占位|后续版本|将在后续" apps/web/src` 为空。

## G3 — 新后端面（与 G2 并行；实现另行派发，安全评审独立）

- [ ] G3.1 `GET /api/audit`（读面：作用域自适应、筛选、游标分页、敏感字段不外泄）。
- [ ] G3.2 `GET/POST/DELETE /api/tokens`（生命周期：创建返一次性明文、列表只回显前缀、吊销即 401）。
      **验收命令**：各自 spec 的 Scenario 断言（单元 + 集成）；`pnpm --filter @fde2e-hive/api test`。
      **证据**：审计/令牌端点契约测试 + curl 演示（明文只出现一次）。

## G4 — 移动断点与可达性（依赖 G2）

- [x] G4.1 390 断点系统化：卡片列表（账户/用户类）/横滚+粘性列（宽表）/主操作下移。
      **证据**：390 全页截图组 + 无横溢（`document.scrollWidth <= innerWidth`）。
      → 2026-11-10：`/users` `/invites` `/tokens` 390 切官方 Item 卡片（useIsMobile 单分支），
      子账号卡片统一 `ItemGroup/Item` 容器；域名/通道保留表格并删减次要列到「域名 + 操作」；
      实测 32 组 after 组合每页 overflow=0（报告 `.agents/reports/hive/console-g4/`）。
- [x] G4.2 键盘与 a11y：skip link、focus 归还、`aria-label` 全覆盖、对比度 AA、
      `prefers-reduced-motion`。
      **验收命令**：`pnpm --filter @fde2e-hive/web test`（新增 a11y 断言）；对比度自查表。
      → 2026-11-10：axe 4.10.2 全站 32 组合 WCAG A/AA 0 违规（region 仅浮层 portal advisory）；
      skip link 落点 `<main id=main tabindex=-1>`，`?`/⌘K 快捷键与输入态豁免、菜单 Esc 焦点归还、
      Toast aria-live 断言入测试；对比度修正见 `glass.css`（destructive/warning 亮色深档）。

## G5 — 归零、审计与部署（收口）

- [ ] G5.1 lint 归零：`pnpm lint --deny-warnings`（根）0 违规，且**无** disable 绕行。
      **证据**：命令输出贴入报告。
- [ ] G5.2 全站 before/after 审计：逐页四图对照 + 问题清单闭环（本 change §proposal 五条根因）。
- [ ] G5.3 视觉评审（记分卡）：Product coherence / Journey continuity / IA integrity /
      Interaction clarity / State visibility / Visual quality 各 ≥7，VERDICT=SHIP。
- [ ] G5.4 E2E 复跑 + 报告：`.agents/reports/hive/**` 更新（含修复后的 console-errors.json）。
- [ ] G5.5 部署与回归：`pnpm -r typecheck && pnpm test`；冒烟（登录/总览/域名/通道/令牌/审计）。
