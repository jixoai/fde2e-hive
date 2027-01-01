# Tasks: feat-hive-mobile-header-autohide

## S. 规格

- [x] S1 proposal + console-ux delta（MODIFIED 统一全局壳层 / 键盘可达与焦点管理 / Steps 组件 Sheet 内嵌形态 + ADDED 沉浸式壳层覆盖与安全区 / 按需页脚注册与渲染 / 移动端顶栏滚动收起 / 移动端顶栏收起判定与恢复 / SaveBar 按需保存页脚与 slideInUp / 页脚操作区与首批接入）；`openspec validate feat-hive-mobile-header-autohide --strict` 通过

## I. 壳层与组件

- [x] I1 `components/blocks/page-chrome.tsx`：store 增页脚通道（`registerFooter`/`unregisterFooter`/`subscribeFooter`/`getFooterSnapshot`/`setFooterHost`/`getFooterHost`/`subscribeFooterHost`）与 `useHasPageFooter`/`usePageFooterHost`/`useActiveFooterId`；`useHasPageFooter` 只发布稳定布尔（订阅活动页脚 id 收敛为 boolean，活动切换不重渲染壳层）
- [x] I2 `components/blocks/page-footer.tsx`（新）：`PageFooter` portal 到壳层 footer slot；无 Provider 原位降级；tw-animate-css 进场 + reduced-motion 门控；布局与触控 ≥44px
- [x] I3 `hooks/use-topbar-autohide.ts`（新）：滚动方向 + 阈值滞回（下滚 ≥32 / 上滚 ≥16 / 顶部 ≤8），rAF 节流；`matchMedia("(max-width: 1023px)")` 门控；路由切换重置持久状态（A→B→A / A→/mail→A 回来不残留收起）/桌面/`reduced-motion`；`/contact`（含权限不足分支）与 `/mail` 同传 `enabled:false`
- [x] I4 `hooks/use-prefers-reduced-motion.ts`（新）：`prefers-reduced-motion` 订阅（老 Safari `addListener` 回退）
- [x] I5 `routes/app-shell.tsx`：顶栏沉浸式覆盖（`sticky top-0 -mb-(--header-height)` + 内部两行网格、收起后单行 + 身份行折叠保留 DOM h1）；`<footer data-slot="app-footer">` 按 `useHasPageFooter()` 渲染并挂 host slot；`<main data-has-footer>`；内容区 `.app-content-safe`；路由切换/`isWebmail`/`isContact` 展开；`data-header-collapsed`/`data-collapsed`/`data-motion`；顶栏 identity/工具行采样节点
- [x] I6 `glass.css`：`--header-bar-height`/`--footer-height`/`--footer-panel-height`/`--content-inset`/`--header-live`/`.app-content-safe`；沉浸式顶栏/页脚规则、收起过渡与 `prefers-reduced-motion: reduce` 禁用过渡；壳层页脚负 margin 仅作用于 `[data-slot="sidebar-inset"] > [data-slot="app-footer"]`（独立授权页不套）；保留 `--header-height` 两档与既有使用点（webmail/contact/sticky 卡）

## P. 页面接入与 SaveBar

- [x] P1 `/capabilities`：Steps 页脚经 `PageFooter` 渲染到壳层 footer（Steps 组件与 Sheet/Dialog 形态不改）；未选/加载/错误分支按钮结构保持
- [x] P2 `/admin/settings`：删除自写 `sticky bottom-4` 保存栏与 `pb-32 sm:pb-20` 预留；改 `SaveBar`（dirty 才出现；toast「注册策略已保存」）；加载/错误分支不启用页脚
- [x] P3 `design/accounts-domains/admin-console/README.md` 壳层尺寸说明同步（沉浸式 + footer 变量）
- [x] P4 SaveBar（SafeFooter）标准件：`page-footer.tsx` 新增 `SaveBar`（dirty 才渲染 → !dirty 无 PageFooter/app-footer/底部安全区；invalid 显示且保存禁用；aria-live；还原/保存修改 + Spinner；44px；窄屏 truncate/shrink-0；tw-animate-css `animate-in slide-in-from-bottom-2 fade-in-0` 进场 + reduced-motion 禁用）
- [x] P5 迁移 `/apps/chat`（删 sticky bottom-4 + pb-44/sm:pb-28 → SaveBar；ChatRechargeCard 保留卡内保存）、`/mail/settings`（签名卡脏态上移 → SaveBar saveLabel=保存签名；webmail 会话探测按能力/邮箱 active 门控，无权限/空态不发请求）、`/oauth/consent`（sticky 决策栏 → PageFooter 独立壳：flex 列 min-h-svh + main flex-1 + app-footer shrink-0 sticky bottom-0 按实际内容撑高，390 两按钮 + 安全脚注不遮挡/无多余滚动）；其余页面级保存盘点与保留清单见 proposal §4
- [x] P6 终审复核（`810c681a` NO-MERGE）修复：oauth-consent 390 页脚高度（旧固定 68px 占位/魔法 pb/负 margin → 实际 168px 内容高 + in-flow sticky + 玻璃负 margin 只作用壳层）＋ fail-able 单测/截图；mail-settings 顶层无条件 `useWebmailSession()` → `useWebmailSession(enabled)` 仅在 mail.basic + active 邮箱启用＋两条不请求断言；proposal/spec/gen-report 文案与实际迁移对齐；截图矩阵补 375×667 / 768×1024 四档视口 + 独立授权页；tasks 数字/R 门/C 门诚实化

## T. 测试

- [x] T1 `page-chrome.test.tsx`：footer 注册/注销/后注册优先/宿主订阅/无 Provider 降级
- [x] T2 `page-footer.test.tsx`（新）：有 Provider portal 进宿主、无 Provider 原位、卸载清空、props 更新不重渲染壳层、触控类、slide-in/reduced-motion
- [x] T3 `use-topbar-autohide.test.tsx`（新）+ `app-shell.test.tsx`：向下收起单行/向上恢复/阈值内不抖动/回到顶部恢复/路由切换恢复 A→B→A 与 A→/mail→A/≥1024 不启用/reduced-motion 无过渡/h1 仍在 DOM 与 aria-labelledby 保持/身份行无可聚焦项
- [x] T4 `app-shell.test.tsx`：沉浸式结构与变量（负 margin、`app-content-safe`、`--footer-height`）、footer 不启用不渲染不占位（`data-has-footer` 缺省）、footer 启用渲染与 slot、路由切换展开、webmail/contact 例外、桌面单行不受影响
- [x] T5 `capabilities-page.test.tsx` / `settings-page.test.tsx`：接入壳层 footer 后保存/下一步/上一步/回执/失败重试仍工作；`settings` 不再有自写 sticky 栏与 `pb-32`；`capabilities` 页脚在 `data-slot="page-footer"` 区域
- [x] T6 全量 `pnpm --filter @fde2e-hive/web test` 通过（132 文件 / 1532 测试，rebase 到 origin/main 1f3f81d9 后）；`pnpm typecheck` 0 错；改动文件 `vp lint --deny-warnings` 0 新诊断；`pnpm audit:contrast` 40/40 通过
- [x] T7 `save-bar.test.tsx`（新，7 条：!dirty 不渲染/portal/slide-in 类/aria-live/还原保存回调/invalid 禁用/pending Spinner/saveDisabled/saveLabel/reduced-motion 无动画类/无 Provider 降级）；`app-shell.test.tsx` 增 SaveBar 按需出现+消失、reduced-motion；`settings-page.test.tsx`/`chat-app.test.tsx`/`mail-settings-page.test.tsx`/`oauth-consent-page.test.tsx` 改断言适配并补还原/保存后消失+toast
- [x] T8 终审复核新增/改写（均验证 fail-able：还原旧实现后复跑对应用例失败）：`oauth-consent-page.test.tsx` 15 条（新增 390 页脚实际高度/flex 列/in-flow sticky/无魔法 padding/无负 margin/按钮 44px 满宽）；`mail-settings-page.test.tsx` 8 条（空态、权限不足两条断言不请求 `/api/mail/webmail/*`，仍保留签名 SaveBar 保存/还原/消失）

## E. 证据与门禁

- [x] E1 `tools/screenshot-mobile-header-autohide.mjs`（before=origin/main `1f3f81d9` 快照 / after=本分支；mock API；DOM 采样：headerHeight、visibleRows、overflowOk、pageErrors、h1Count/h1InHeader/mainLabelledBy、footerVisible/footerHeight/footerTop/footerBottom/contentPadTop/contentPadBottom/mainBottom/mainPadBottom/footerButtonRects/footerNegMarginTop、scrollY/contentTop、pageFooter/saveBarStatus/saveBarButtons/stickyBottomCard/toast）：四档视口 375×667 / 390×844 dark+light / 768×1024 dark+light / 1440×900 dark+light（另 1024×900 断点）展开/下滚收起/上滚恢复 + SaveBar 无改动/dirty/dirty-collapsed/saved + 桌面下滚（可滚页面 scrollY>0、contentTop<0；不足一屏如实 y=0）+ `/settings`、`/apps/chat`、`/capabilities`、`/mail`、`/contact`、`/oauth/authorize/consent`（独立页 375/390/768/1440）
- [x] E2 `.agents/reports/hive/hive-mobile-header-autohide/`：manifest.json → gen-report.mjs（实跑全量 vitest JSON + 逐文件覆盖表 + 独立授权页实际高度断言）→ steps.json → `apps-catalog/scripts/e2e-report-gen.mjs` 生成 report.html/index.html；before/after 各 47 组 160 张（768×1024 剔除不可滚的 settings，SaveBar 由同视口可滚的 chat 覆盖）、0 失败；265 步（PASS 265 / FAIL 0）、UNCOVERED=0；绑定最终 head（base origin/main 1f3f81d9）；报告绑定最终 head
- [x] E3 门禁：web test、typecheck、lint 改动文件、`pnpm audit:contrast`、`openspec validate --strict`、`git diff --check`

## R. 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [x] **A 安全红队**（本轮如实口径）：本 change 为纯前端壳层/页脚/SaveBar 布局改动，无后端/权限/租户/令牌/接口契约变更，未新增请求路径（唯一请求相关改动是 `useWebmailSession(enabled)` 收紧无权限/空态探测）。独立代码复核子代理两轮结论：`db42f430`（rebase 为 `a92acade`）NO-MERGE，1 个 P1（路由切换收起残留）+ 7 条 P2；`810c681a` NO-MERGE，P0/P1=0 + 待修 P2（oauth-consent 390 页脚高度、mail-settings 无条件 session、proposal/gen-report 陈旧、tasks 数字/R 门过称、C 门四档视口缺口）；本提交逐项修复并 rebase 到 origin/main `1f3f81d9`（保留 #69 令牌徽章新文案与 mail-settings 令牌登录提示；768×1024 settings 不可滚的期望修正为同视口可滚 chat）。**未另跑攻击脚本**（本 change 无攻击面/接口面变更）。
  - 证据：reviewer 复核消息（本会话，非自审）；回归见 `use-topbar-autohide.test.tsx` + `app-shell.test.tsx` + `oauth-consent-page.test.tsx` + `mail-settings-page.test.tsx`。
- [x] **B 功能与链路**（本轮如实口径）：不是独立浏览器功能链路红队。独立复核子代理对代码/文档/报告证据做只读审计（结论见上）；实现侧以真实 Chrome + mock API 截图矩阵（SaveBar 无改动→dirty→保存/还原→消失 + toast；oauth 决策页结构；独立页 footer 实测高度）＋单测覆盖功能链路；全量 web vitest 132 文件 / 1532 测试全绿。证据：`save-bar.test.tsx`、`chat-app.test.tsx`、`settings-page.test.tsx`、`mail-settings-page.test.tsx`、`oauth-consent-page.test.tsx`、`report.html`（脚本生成，265 步 PASS）。
- [x] **C 视觉与设备**（本轮如实口径）：实现侧截图矩阵覆盖四档视口 375×667 / 390×844 / 768×1024 / 1440×900（另 1024×900 断点对照），before/after 各 47 组 160 张、0 失败；含独立授权页 390 实测 footerHeight=168px（非 68px 面板占位）、footerTop=mainBottom、footerBottom=vh、docHeight=vh（无多余滚动）、按钮 44px 满宽；玻璃 blur 在 CDP `prefers-reduced-transparency: no-preference` 下实测生效。独立复核子代理对证据抽检并指出 oauth 390 缺口（本轮已补）。未做真机 iOS Safari 实机走查。
  - 证据：`tools/screenshot-mobile-header-autohide.mjs`、`.agents/reports/hive/hive-mobile-header-autohide/{manifest.json,steps.json,report.html}`。
- [x] **P0/P1 清零**；P2 已在本 change 内修复或登记：P0=0；P1=1（路由切换收起残留，已修，回归 A→B→A、A→/mail→A、返回 scrollY=0 仍展开）；P2=12（首轮 7：文档漂移×2、`/contact` 收起边界、`useHasPageFooter` 注释、`/settings` 窄屏描述行、`/contact` 字面量外边距、1440 证据采样；终审 4：oauth-consent 390 页脚高度、mail-settings 无条件 session、proposal/gen-report 陈旧文案、tasks 数字/R 门过称；C 门四档视口缺口计入终审同批门禁修复；rebase 到 1f3f81d9 后新增 1：768×1024 的 settings 不可滚导致旧期望误报，已从 768 矩阵剔除并改由同视口可滚的 chat 覆盖 SaveBar），全部已修/已补证；豁免 0。
  - 另修正上一版失实表述：1440×900 的 settings/capabilities 内容不足一屏，`desktop-scrolled` 如实记 scrollY=0（不声称穿透）；真实桌面穿透由 1440 chat `dirty-scrolled`（docHeight>900、scrollY=300、contentTop=-300）与 1024 chat/capabilities 覆盖。
- [x] 缺陷分级表已回填：P0=0 / P1=1（已修）/ P2=12（全部处理或注明）/ 豁免 0。

## D. 提交

- [x] D1 初版显式路径 `git add` 提交并推送 `origin feat/mobile-header-autohide`（trailer `🤖jixoai/fde2e-hive@tide73⌨️`）：栈底 `db42f430` → SaveBar `810c681a`
- [x] D2 终审复核修复提交（本 HEAD）：显式路径 `git add` + trailer；`git fetch origin main && git rebase origin/main` 后 `--force-with-lease` 推送；clean worktree 上重跑 `gen-report.mjs` 绑定新 head（steps.json/report.html/index.html 同步）；回收 before/after 四个 dev server 进程（按 pid）与临时快照

## 验收

- [x] 相关单测 / 脚本输出已贴报告（命令 + 退出码 + 关键行）
- [x] E2E HTML 图文报告（脚本生成，禁手写；每步截图）
- [x] 规格变更已回写 change（不得只改代码不改 specs）
