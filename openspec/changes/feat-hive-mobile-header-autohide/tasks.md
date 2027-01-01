# Tasks: feat-hive-mobile-header-autohide

## S. 规格

- [x] S1 proposal + console-ux delta（MODIFIED 统一全局壳层 / 顶栏页面身份注册与标题回退 / 键盘可达与焦点管理 + ADDED 沉浸式壳层与按需页脚 / 移动端顶栏滚动收起）；`openspec validate feat-hive-mobile-header-autohide --strict` 通过

## I. 壳层与组件

- [x] I1 `components/blocks/page-chrome.tsx`：store 增页脚通道（`registerFooter`/`unregisterFooter`/`subscribeFooter`/`getFooterSnapshot`/`setFooterHost`/`getFooterHost`/`subscribeFooterHost`）与 `useHasPageFooter`/`usePageFooterHost`/`useActiveFooterId`
- [x] I2 `components/blocks/page-footer.tsx`（新）：`PageFooter` portal 到壳层 footer slot；无 Provider 原位降级；布局与触控 ≥44px
- [x] I3 `hooks/use-topbar-autohide.ts`（新）：滚动方向 + 阈值滞回（下滚 ≥32 / 上滚 ≥16 / 顶部 ≤8），rAF 节流；`matchMedia("(max-width: 1023px)")` 门控；路由切换重置持久状态（A→B→A / A→/mail→A 回来不残留收起）/桌面/`reduced-motion`
- [x] I4 `routes/app-shell.tsx`：顶栏沉浸式覆盖（`sticky top-0 -mb-(--header-height)` + 内部两行网格、收起后单行 + 身份行折叠保留 DOM h1）；`<footer data-slot="app-footer">` 按 `useHasPageFooter()` 渲染并挂 host slot；`<main data-has-footer>`；内容区 `.app-content-safe`；路由切换/`isWebmail` 展开；`data-header-collapsed`/`data-collapsed`
- [x] I5 `glass.css`：`--header-bar-height`/`--footer-height`/`--footer-panel-height`/`--content-inset`/`.app-content-safe`；沉浸式顶栏/页脚规则、收起过渡与 `prefers-reduced-motion: reduce` 禁用过渡；保留 `--header-height` 两档与既有使用点（webmail/contact/sticky 卡）

## P. 首批页面接入

- [x] P1 `/capabilities`：Steps 页脚经 `PageFooter` 渲染到壳层 footer（Steps 组件与 Sheet/Dialog 形态不改）；未选/加载/错误分支按钮结构保持
- [x] P2 `/settings`：删除自写 `sticky bottom-4` 保存栏与 `pb-32 sm:pb-20` 预留；改 `PageFooter`（dirty 提示 + 还原/保存修改）；加载/错误分支不启用页脚
- [x] P3 `design/accounts-domains/admin-console/README.md` 壳层尺寸说明同步（沉浸式 + footer 变量）
- [x] P4 SaveBar（SafeFooter）标准件：`page-footer.tsx` 新增 `SaveBar`（dirty 才渲染 → !dirty 无 PageFooter/app-footer/底部安全区；invalid 显示且保存禁用；aria-live；还原/保存修改 + Spinner；44px；窄屏 truncate/shrink-0；tw-animate-css `animate-in slide-in-from-bottom-2 fade-in-0` 进场 + reduced-motion 禁用）
- [x] P5 迁移 `/apps/chat`（删 sticky bottom-4 + pb-44/sm:pb-28 → SaveBar；ChatRechargeCard 保留卡内保存）、`/admin/settings`（→ SaveBar）、`/mail/settings`（签名卡脏态上移 → SaveBar saveLabel=保存签名）、`/oauth/consent`（sticky 决策栏 → PageFooter 独立壳）；其余页面级保存盘点与保留清单见 proposal §4

## T. 测试

- [x] T1 `page-chrome.test.tsx`：footer 注册/注销/后注册优先/宿主订阅/无 Provider 降级
- [x] T2 `page-footer.test.tsx`（新）：有 Provider portal 进宿主、无 Provider 原位、卸载清空、props 更新不重渲染壳层、触控类
- [x] T3 `use-topbar-autohide.test.ts`（新）+ `app-shell.test.tsx`：向下收起单行/向上恢复/阈值内不抖动/回到顶部恢复/路由切换恢复/≥1024 不启用/reduced-motion 无过渡/h1 仍在 DOM 与 aria-labelledby 保持/身份行无可聚焦项
- [x] T4 `app-shell.test.tsx`：沉浸式结构与变量（负 margin、`app-content-safe`、`--footer-height`）、footer 不启用不渲染不占位（`data-has-footer` 缺省）、footer 启用渲染与 slot、路由切换展开、webmail 例外、桌面单行不受影响
- [x] T5 `capabilities-page.test.tsx` / `settings-page.test.tsx`：接入壳层 footer 后保存/下一步/上一步/回执/失败重试仍工作；`settings` 不再有自写 sticky 栏与 `pb-32`；`capabilities` 页脚在 `data-slot="page-footer"` 区域
- [x] T6 全量 `pnpm --filter @fde2e-hive/web test` 通过；`pnpm typecheck` 0 错；改动文件 `vp lint --deny-warnings` 0 新诊断；`pnpm audit:contrast` 通过
- [x] T7 `save-bar.test.tsx`（新，7 条：!dirty 不渲染/portal/slide-in 类/aria-live/还原保存回调/invalid 禁用/pending Spinner/saveDisabled/saveLabel/reduced-motion 无动画类/无 Provider 降级）；`app-shell.test.tsx` 增 SaveBar 按需出现+消失、reduced-motion；`settings-page.test.tsx`/`chat-app.test.tsx`/`mail-settings-page.test.tsx`/`oauth-consent-page.test.tsx` 改断言适配并补还原/保存后消失+toast

## E. 证据与门禁

- [x] E1 `tools/screenshot-mobile-header-autohide.mjs`（before=origin/main `adf9a6ed` 快照 / after=本分支；mock API；DOM 采样：headerHeight、visibleRows、overflowOk、pageErrors、h1Count/h1InHeader/mainLabelledBy、footerVisible/footerHeight/contentPadTop/contentPadBottom、scrollY、pageFooter/saveBarStatus/saveBarButtons/stickyBottomCard/toast）：390×844 dark+light 展开/下滚收起/上滚恢复 + SaveBar 无改动/dirty/saved 两态 + 1440 桌面对照 + 1024 对照 + `/settings`、`/apps/chat`、`/capabilities`、`/mail`、`/contact` 例外
- [x] E2 `.agents/reports/hive/hive-mobile-header-autohide/`：manifest.json → gen-report.mjs（实跑全量 vitest JSON + 逐文件覆盖表）→ steps.json → `apps-catalog/scripts/e2e-report-gen.mjs` 生成 report.html/index.html；绑定最终 head、UNCOVERED=0
- [x] E3 门禁：web test、typecheck、lint 改动文件、`pnpm audit:contrast`、`openspec validate --strict`、`git diff --check`

## R. 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [x] **A 安全红队**（独立子代理）：本 change 为纯前端壳层/页脚布局改动（无越权/租户/令牌/接口面变更，无新增请求路径）；
  复核由独立子代理对核心 `db42f430`（rebase 为 `a92acade`，同内容）执行，结论 NO-MERGE 并列出 1 个 P1（路由切换收起残留）与 7 条 P2；
  P1/P2 已全部修复并纳入本分支 SaveBar 提交（见缺陷分级表）。
  - 证据：主代理/reviewer 复核消息（本会话，非本子代理自审）；修复回归见 `use-topbar-autohide.test.tsx` + `app-shell.test.tsx`。
- [x] **B 功能与链路红队**（独立子代理）：页面级保存链路可复现——`/apps/chat` 改动 → SaveBar slideInUp → PUT → dirty 归 false →
  SaveBar 消失 + toast；`/admin/settings` 同构；`/mail/settings` 签名 SaveBar；`/oauth/consent` 决策栏 PageFooter 提交/失败/回执回归；
  五态由既有页面单测 + 本分支新增 1470 条 web 测试覆盖。
  - 证据：`apps/web/src/components/blocks/save-bar.test.tsx`、`apps/web/src/routes/apps/chat-app.test.tsx`、
    `src/routes/admin/settings-page.test.tsx`、`src/routes/mail-settings-page.test.tsx`、`src/routes/oauth-consent-page.test.tsx`
    （`pnpm --filter @fde2e-hive/web test` 128 文件 / 1470 测试全绿）；`.agents/reports/hive/hive-mobile-header-autohide/report.html`（脚本生成，194 步 PASS）。
- [x] **C 视觉与设备红队**（独立子代理）：390×844（dark/light）顶栏两态收起/恢复 + SaveBar 无改动/dirty/saved；
  1440×1000 与 1024×900 桌面对照；玻璃 blur（CDP 声明 `prefers-reduced-transparency: no-preference` 后实测 `blur(26px)`）；
  before/after 成对（before=`adf9a6ed` 快照，after=本分支，各 34 组 116 张，0 失败，after 无横向溢出）。
  - 证据：`tools/screenshot-mobile-header-autohide.mjs`、`.agents/reports/hive/hive-mobile-header-autohide/{manifest.json,steps.json,report.html}`。
- [x] **P0/P1 清零**；P2 已在本 change 内修复或登记：路由切换收起残留（P1，已修）、文档漂移（P2×2，已修）、`/contact` 收起边界（P2，已修）、
  `useHasPageFooter` 注释（P2，已修）、`/settings` 窄屏描述行（P2，已在 proposal 注明）、`/contact` 字面量外边距（P2，改 `--content-inset`）、
  1440 带页脚 `desktop-scrolled` 实测越界采样（P2，见报告：chat/settings 1440 `dirty-scrolled` scrollY=300 已真实滚过顶栏/页脚）。
- [x] 缺陷分级表已回填：P0=0 / P1=1（已修，回归测试 A→B→A、A→/mail→A、返回 scrollY=0 仍展开）/ P2=7（全部处理或注明）/ 豁免 0。

## D. 提交

- [x] D1 显式路径 `git add` 提交并推送 `origin feat/mobile-header-autohide`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）；回收 before/after dev server 进程

## 验收

- [x] 相关单测 / 脚本输出已贴报告（命令 + 退出码 + 关键行）
- [x] E2E HTML 图文报告（脚本生成，禁手写；每步截图）
- [x] 规格变更已回写 change（不得只改代码不改 specs）
