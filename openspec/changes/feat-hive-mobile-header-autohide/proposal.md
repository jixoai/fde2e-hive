# Proposal: feat-hive-mobile-header-autohide

## Why

Owner 2027-01-01 两条指令（同一任务链）：

1. 「移动端这里得加一项功能：滚动的时候自动隐藏头部，否则目前这头部是双层的」→ 澄清：「注意，自动隐藏 header 不需要隐藏一整个，而是将双层的 header 隐藏只留一行就好」。
   现状（origin/main `feat-hive-topbar-page-header` 上线后；本分支现基于 `adf9a6ed`）：`<header data-slot="app-topbar">` 在
   `<1024px` 两行（工具行 + 页面身份行），`--header-height` 108px 常驻，移动端滚动时占掉约 13% 视口高度。
2. 「有了 topbar 之后，得引入对应的 footer 的概念，很多页面都可以用得上，比如 下一步、保存 这类功能按钮。
   footer 是按需启用的。不论是 header 还是 footer，我都希望在结构上，他们是沉浸式的，就是说，滚动区域可以滚到
   他们下方。也就是说，主体内容区域使用 padding 来和 header、footer 来确保安全区域。这样 header 和 footer
   都可以启用类似 iOS 的沉浸式的 backdrop-blur 的效果。」

现状问题：
- 移动端顶栏两行常驻，滚动时不能收成单行；
- 壳层没有统一的页面级 footer：`/capabilities` 的 Steps 页脚与 `/settings` 的吸底保存栏各写各的
  （`/settings` 还自己写 `pb-32 sm:pb-20` 预留底部留白、`sticky bottom-4` 悬浮）；
- 顶栏在结构上是 `<main>` 内的 `sticky` 流内元素：内容从顶栏**下方**开始（不穿透），`glass-panel` 的
  backdrop-blur 实际只模糊纯色页面底（看不到内容穿透效果）；也没有页脚与底部安全区单源。

## 设计结论

### 1. 沉浸式壳层（header + footer 覆盖在内容之上，内容用 padding 让出安全区）

- **顶部**：`<header data-slot="app-topbar">` 改为 `sticky top-0` + **负 margin-bottom 等于顶栏高度**
  （`margin-bottom: calc(-1 * var(--header-height))`），内容区顶部 `padding-top: calc(var(--header-height) + var(--content-inset))`。
  滚动内容从顶栏**下方穿过**（`glass-panel` 的半透明 `--panel` + backdrop-blur 真正生效）。
  顶栏本身高度随移动端收起在「单行 56px ↔ 两行 108px」之间变化，但**占位始终等于展开态 `--header-height`**，
  因此收起/展开不改变文档流高度，不引起内容跳动/滚动反馈（滚动事件不会自触发）。
- **底部（按需）**：页面挂 `PageFooter` 时，壳层在 `<main>` 末尾渲染 `<footer data-slot="app-footer">`：
  `sticky bottom-0` + **负 margin-top 等于页脚高度**（`calc(-1 * var(--footer-height))`），内容区
  `padding-bottom: calc(var(--footer-height) + var(--content-inset))`。不启用页脚时 footer 不渲染、
  `--footer-height: 0px`、内容区底部不留额外 padding。
- **CSS 变量单源（`glass.css`）**：
  - `--header-height`（既有：≥1024 56px、<1024 108px）＝顶栏**占位高度**；`--header-bar-height`（56px，两档一致）＝收起后单行工具行高度；
  - `--footer-height`（默认 `0px`；`<main data-has-footer="true">` 时＝`--footer-panel-height`）；
    `--footer-panel-height`（≥1024 56px、<1024 68px，容纳 44px 触控按钮 + 内距）；
  - `--content-inset`（<1024 16px、≥1024 24px）＝内容安全区在顶栏/页脚之外保留的常规内距；
  - 内容安全区工具类 `.app-content-safe`（`padding-top: calc(var(--header-height) + var(--content-inset)); padding-bottom: calc(var(--footer-height) + var(--content-inset))`）供壳层常规内容区使用；
    既有 `--header-height` 使用点（webmail/contact 全高工作区、sticky 卡片 `top-[calc(var(--header-height)+1rem)]`、
    `scroll-mt-20`）语义不变（全高工作区在窗口滚动场景仍按展开态扣高度，不启用 footer）。

### 2. 移动端顶栏滚动收起为单行（仅 `<1024px` 两行顶栏）

- 状态：`collapsed: boolean`。仅「窄屏（`matchMedia("(max-width: 1023px)")` 匹配，且监听 change）」允许收起；
  `≥1024` 恒为展开（状态重置为展开），桌面单行顶栏不受影响。
- 判定（滚动方向 + 阈值滞回，被动 listener + `requestAnimationFrame` 节流）：
  - `scrollY <= 8`（回到顶部）→ 强制展开并清零累计位移；
  - 向下累计位移 ≥ 32px → 收起；向上累计位移 ≥ 16px → 展开；
  - 方向反转即清零另一方向累计值（阈值内抖动不触发切换）。滚动监听被动 + `requestAnimationFrame` 节流；
    顶栏框 `[data-slot="topbar-frame"]` 的 `margin-bottom: calc(-1 * var(--header-height))` 恒定抵消展开态
    占位，因此收起/展开不改变文档流高度、不触发滚动自反馈循环。
- 表现：收起时顶栏 `height` 过渡到 `--header-bar-height`（56px，与桌面工具行 56px 一致），
  内部网格保持第一行工具行完整可用，第二行身份行折叠为 0 高（`grid-template-rows: minmax(0,1fr) 0`、
  `overflow:hidden`、身份节点 `opacity:0; pointer-events:none`）；`h1#page-title` 仍在 DOM 内（视觉收起但不移除），
  `<main aria-labelledby="page-title">` 与全站唯一 h1 语义保持；身份行内无可聚焦元素（h1/面包屑/meta/徽章均为静态文本，非交互）。
- `prefers-reduced-motion: reduce`：禁用高度/透明度过渡（状态切换即时生效），功能可用性不变。
- 路由切换（`pathname` 变化）→ 展开且**清掉旧路由持久收起状态**（A → B → A 回到原路由时即使 `scrollY=0`
  也保持展开；`routeKey` 变化即 `commit({routeKey, collapsed:false})`）；`/mail` 与 `/contact` 全高工作区
  （含 `/contact` 权限不足分支）与 `≥1024` 不启用（`enabled` 由 false→true 时旧状态一律视为展开）。
- 过渡期间不改变流内占位（见上），不触发滚动自反馈死循环。

### 3. 按需 Footer（与 topbar 对称，壳层统一渲染）

- `page-chrome.tsx` 外置 store 增页脚通道：`registerFooter(id)` / `unregisterFooter(id)` /
  `useHasPageFooter()`（壳层只订阅稳定布尔）/ `setFooterHost(el)` / `usePageFooterHost()`（portal 宿主）。
- 新增 `components/blocks/page-footer.tsx`：`<PageFooter>` 页脚渲染用 `createPortal` 把内容渲染进壳层
  `<footer>` 内的 slot（`data-slot="page-footer-slot"`），**不重渲染壳层**（`PageFooter` 的 props/状态变化只
  重渲染 portal 子树）；无 Provider（独立挂载/单测）时降级为原位渲染 `<div data-slot="page-footer">`，不报错。
  布局：`flex items-center justify-between gap-3`，移动端主操作触控 ≥44px；语义用 `<footer>` 原生 landmark
  （`contentinfo` 仅在非嵌套 `main` 的 `<footer>` 上成立——本仓 footer 位于 `<main>` 内，为 landmark 内的普通容器语义，
  不冒充页面 banner/contentinfo）。
- 首批接入 2 页：
  - **`/capabilities`（能力分配 Steps）**：把 Steps 的 `footer` 插槽抽成变量 `stepsFooter`，通过 `PageFooter`
    渲染到壳层 footer（桌面与移动端都在底部操作条）；`Steps` 组件本身不改（页面级默认形态仍支持 `footer` prop，
    `variant=sheet/dialog` 的 Sheet/Dialog 内嵌页脚不变）；空/错/加载分支仍按原按钮结构渲染进壳层 footer 或内容区。
  - **`/settings`（注册策略）**：删除自写的 `sticky bottom-4` 保存栏与 `pb-32 sm:pb-20` 预留留白，改为
    `PageFooter`（左侧 dirty 提示 + 右侧「还原/保存修改」），内容区底部安全区由 `.app-content-safe` 单源预留。
- 既有 `sticky bottom-4` 卡片页面（chat-app、oauth-consent）**未启用 footer**：底部安全区只留 `--content-inset`，
  其 `bottom-4`（16px）偏移与 `--content-inset` 不冲突，保持原样；接入 footer 时再按 `--footer-height` 让位。

### 4. SaveBar（Owner 口中「SafeFooter」）—— 页面级保存栏统一标准件，按需出现 + slideInUp

Owner 2027-01-01 追加：「/apps/chat 底部悬浮的『所有修改已保存』，我们把它叫 SaveBar……很多页面都有，统一改成沉浸式 Footer」+
「没有可保存的时候，可以直接隐藏；有可保存内容的时候，slideInUp 进场」。

- 标准件 `SaveBar`（`components/blocks/page-footer.tsx`，基于 `PageFooter`）：
  - **按需出现**：仅 `dirty` 时渲染（`dirty && invalid` 仍显示但保存禁用 + 修正提示）；`!dirty` 时
    整个 `PageFooter` 不渲染 → 壳层 `data-has-footer`/`app-footer` 不渲染、`--footer-height` 归零、
    无底部安全区；不再显示「所有修改已保存」文案（保存成功反馈由各页现有 toast 承担，已核
    `/apps/chat`「Chat 应用配置已保存」、`/admin/settings`「注册策略已保存」、`/mail/settings`
    「签名已保存」均已存在）。
  - **进场动画**：`PageFooter` 默认带 tw-animate-css 类 `animate-in fade-in-0 slide-in-from-bottom-2 duration-200`
    （仅进场；退场直接卸载）；`prefers-reduced-motion: reduce`（`usePrefersReducedMotion` 媒体订阅 +
    `data-motion="reduced"` + glass.css 媒体查询）禁用动画类与过渡，功能/高度结果不变。
    动画只作用于页脚面板的 `transform/opacity`，**不改文档流高度**（`--footer-height` 在页脚挂载时即同步
    为 `--footer-panel-height`，内容 padding 不跳变；页脚以负 margin-top 覆盖，不遮挡内容）。
  - **形态**：左侧状态文案（`data-slot="save-bar-status"`，`aria-live="polite"`，默认「有未保存的修改」/
    invalid「有未保存的修改，请先修正错误」，可自定义 `label`/`invalidLabel`）+ 可选描述行（`sm+` 显示；
    窄屏（<sm）隐藏描述行、状态文案 truncate 单行 + 按钮右对齐，避免 390 下换行挤出视口；`/settings`
    的「保存后立即对新注册生效；离开前请先保存。」描述即按此在窄屏隐藏）；
    右侧「还原」（outline）与「保存修改」（含 Spinner/SaveIcon，`invalid || pending || saveDisabled` 禁用）；
    窄屏状态文案 `truncate` 一行、按钮 `shrink-0` 右对齐不换行不溢出；两按钮 `max-md:h-11 pointer-coarse:h-11`
    触控 ≥44px。复用 `PageFooter` 的 portal/宿主/无 Provider 原位降级机制，不重复第二套样式。
- **迁移清单（全量盘点）**：
  - `/apps/chat`（`routes/apps/chat-app.tsx`）：删除自写 `sticky bottom-4` 悬浮卡与 `pb-44 sm:pb-28` 预留，
    改 `SaveBar`（保存成功已有 toast）；`ChatRechargeCard`（`chat-recharge-card.tsx`）是卡内独立小表单
    （自包含脏态与保存按钮，不混入主表单脏态/离开确认），**保留 CardHeader 内按钮与 `CardFooter` 状态文案**
    （测试 `chat-recharge-status` 保留），不迁入页面级 SaveBar（若迁会与主表单争同一页脚，且其语义是卡片级）。
  - `/admin/settings`（`routes/admin/settings-page.tsx`）：已用 `PageFooter`，改标准 `SaveBar`（等价实现收敛）。
  - `/mail/settings`（`routes/mail-settings-page.tsx`）：签名卡改为页面级脏态，页面主保存动作进 `SaveBar`
    （`saveLabel="保存签名"`）；签名卡内按钮移除；联系人与标签卡的添加/删除/重命名是即时提交的局部动作，保留卡内。
  - `/oauth/consent`（`routes/oauth-consent-page.tsx`，不挂 AppShell 的独立页）：允许/拒绝决策栏从
    `sticky bottom-4` 卡片改 `PageFooter` 沉浸式页脚（页内自带 `PageChromeProvider` + `ConsentFooterShell`
    渲染 `app-footer` + portal 宿主；保留拒绝在前/允许在后 DOM 顺序、提交中 Spinner/禁用、失败 Alert、
    `role=status` 回执、整页跳转行为与 44px 触控）。
  - **保留（未迁入页面级 SaveBar）**：`/pay/app-detail` 三处保存（基本信息卡编辑态「保存配置/取消」、
    渠道绑定卡「保存绑定」、账号分配卡「保存分配」）与 `EpayCard`「写入凭据/清除已存配置」——各自是
    独立 Card 的局部表单/一次性凭据写入，非页面级统一保存；`/pay/channel-detail` 两处（「保存设置」查账节奏卡、
    「保存配置」只写渠道配置）同为卡内表单；`/apps/magpie` 的 `ServiceDialog`/分组/绑定编辑均为 Dialog 内；
    `PermissionPicker` 的内置「保存变更」现在只用于 dialog 形态（tokens 页等，tokens-page 由 tokens-steps lane 拥有）；
    其余 `保存修改/保存配置` 出现在 DialogFooter（domains/aliyun-ram/sms/products/permission-templates/tunnel-detail-sheet 等）
    或 Card 内局部表单（org-detail 席位/角色、orgs 名称、mailboxes/mail-settings 密码 Dialog）。
  - 既有 `sticky bottom-4` 卡片页面至此归零（除上述未迁的卡内局部表单无 sticky）；`pb-32`/`pb-20`/`pb-44`/`pb-28`
    底部预留均移除（安全区由 `.app-content-safe` 单源）。

### 5. 不做（Non-Goals）

- 不改路由表/导航/权限/接口契约；不加第三方依赖。
- 不重写 `Steps` 组件既有页脚 API（Sheet/Dialog 内嵌形态回归由既有单测守护）。
- 不把 Card 内局部表单与 Dialog 提交按钮迁入 SaveBar（清单见 §4 保留项）；`/apps/chat` 的 `ChatRechargeCard`
  保持卡内保存；`routes/tokens-page.tsx` 与 `components/ui/dialog.tsx` 由其它 lane 拥有，本 change 不动。
- 不改变 `≥1024` 单行顶栏的既有视觉与滚动行为（仅结构变为沉浸式覆盖 + 安全区，视觉位置不变）。
- 不改 webmail/contact 全高工作区的内部滚动结构与高度公式（仍扣 `--header-height`）。

## What Changes

1. `apps/web/src/components/blocks/page-chrome.tsx`：store 增 footer 注册/订阅/宿主通道与 `useHasPageFooter` / `usePageFooterHost` / `useActiveFooterId`。
2. `apps/web/src/components/blocks/page-footer.tsx`（新增）：`PageFooter`（portal 到壳层 footer slot；无 Provider 原位降级）。
3. `apps/web/src/routes/app-shell.tsx`：
   - `AppShellInner`：`useHasPageFooter()` 决定渲染 `<footer data-slot="app-footer">` 与 `<main data-has-footer>`；
     顶栏结构 `sticky top-0 -mb-(--header-height)` + 内部网格两行（<lg）/ 一行（lg）；内容区改 `.app-content-safe`；
     挂载 footer host slot；移动端收起状态与 `data-header-collapsed` / `data-collapsed`；路由切换/`≥1024`/`isWebmail` 展开；
   - 新增 hook `useTopbarAutoHide`（或同文件内独立模块 `apps/web/src/hooks/use-topbar-autohide.ts`，便于单测）。
4. `apps/web/src/glass.css`：新增 `--header-bar-height`、`--footer-height`、`--footer-panel-height`、`--content-inset`、`.app-content-safe`、顶栏/页脚沉浸式与收起过渡/`prefers-reduced-motion` 规则；保留既有 `--header-height` 两档。
5. `apps/web/src/routes/admin/capabilities-page.tsx`：Steps 页脚改经 `PageFooter` 进壳层 footer；Steps 默认形态不变。
6. `apps/web/src/routes/admin/settings-page.tsx`：删除自写 `sticky bottom-4` 保存栏与 `pb-32 sm:pb-20`，改 `PageFooter`；加载/错误分支不启用页脚（或按各自形态保持不渲染 footer）。
7. 测试：
   - `page-chrome.test.tsx` 扩充 footer 注册/注销/后注册者优先/宿主订阅；
   - 新增 `page-footer.test.tsx`：有 Provider 时 portal 进宿主、无 Provider 原位降级、卸载清理、props 更新不触发壳层；
   - `app-shell.test.tsx` 扩充：移动端自动收起（向下收起单行/向上恢复/阈值内不抖动/回到顶部恢复/路由切换恢复/≥1024 不启用/reduced-motion 无过渡类/h1 仍在 DOM 与 aria-labelledby 保持）、沉浸式结构与变量（`-mb-(--header-height)`、`app-content-safe`、`data-has-footer`、footer 不启用不渲染不占位）、footer 渲染与 aria、`/settings` 与 `/capabilities` 接入；
   - `capabilities-page.test.tsx` / `settings-page.test.tsx`：适配页脚进壳层（单测用 `PageChromeProvider + ChromeFooterHost` 探针或直接断言原位降级仍可点），断言保存/下一步/上一步仍工作且按钮在 footer 区。
8. `design/accounts-domains/admin-console/README.md`：更新壳层尺寸说明（沉浸式覆盖 + 安全区 + footer 变量）。
9. 证据：`tools/screenshot-mobile-header-autohide.mjs`（before/after，mock API）+ `.agents/reports/hive/hive-mobile-header-autohide/`（manifest → gen 脚本 → report.html/index.html）。

## Impact

- 新增：`apps/web/src/components/blocks/page-footer.tsx`、`apps/web/src/hooks/use-topbar-autohide.ts`、`tools/screenshot-mobile-header-autohide.mjs`。
- 修改：`page-chrome.tsx`、`app-shell.tsx`、`glass.css`、`admin/capabilities-page.tsx`、`admin/settings-page.tsx`、相关测试、`design/accounts-domains/admin-console/README.md`。
- 规格：`openspec/changes/feat-hive-mobile-header-autohide/specs/console-ux/spec.md`（MODIFIED 统一全局壳层 / 顶栏页面身份注册与标题回退 / 键盘可达与焦点管理 + ADDED 沉浸式壳层与按需页脚 / 移动端顶栏滚动收起）。
- 后端/数据/接口：无变更。
- 证据：`.agents/reports/hive/hive-mobile-header-autohide/`（before=origin/main `adf9a6ed` / after=本分支；390×844 dark+light 展开/下滚收起/上滚恢复 + SaveBar 无改动/dirty/saved 两态 + 1440 桌面对照 + 1024 对照 + `/settings`、`/apps/chat`、`/capabilities`、`/mail`、`/contact` 等）。

## Non-Goals

- 不改 `Steps` 组件 API/内嵌形态与其它页面页脚；不改后端契约与权限模型。
- 不引入新依赖、不手写仿制官方组件、不改 vendor。
- 不把页脚做成全站常驻（按需启用：无 `PageFooter` 的页面不渲染、不占位）。
