# Design: feat-hive-oidc-clients-steps

## Context

`Steps` 组件在 `feat-hive-capabilities-steps`（页面级 `default`）与 `feat-hive-tunnels-steps`
（Sheet 内嵌 `sheet`）中已成型。`/oidc-clients`（`apps/web/src/routes/admin/oidc-clients-page.tsx`）
的「注册 OIDC 应用」对话框仍是手写 2 步：`step: 1 | 2`、`DialogTitle` 拼「注册 OIDC 应用 · {step}/2」、
`DialogDescription` 写「第一步：…… / 第二步：……」、手写「上一步 / 下一步 / 取消」按钮。没有
`nav`/`ol`/`aria-current="step"` 步骤语义、没有已完成步回跳、也没有内容区 `aria-labelledby`。

Dialog 与 Sheet 同为 Base UI portal 面板，但 DialogContent 官方默认是 `grid gap-4 p-4`（带内距、
无固定高度），与 SheetContent 的 `flex flex-col` 不同；需要把 DialogContent 覆写为
`flex max-h-[calc(100dvh-2rem)] flex-col gap-0 overflow-hidden p-0`，头部/页脚自带内距，中间由
`Steps` 承接独立滚动内容区。

## Goals / Non-Goals

**Goals:**
- 注册向导复用共享 `Steps`，去掉手写步数文案与手写步进按钮；标题改固定「注册 OIDC 应用」。
- `Steps` 增加可选 `variant="dialog"`（Dialog 内嵌形态）；`default` / `sheet` 输出逐类不变
  （`/capabilities`、`/tunnels` 不回归）。
- 保留全部字段校验、secret 一次性展示、错误/提交中/成功态、焦点与可访问性；窄屏 44px、无横向溢出。

**Non-Goals:**
- 不引入第三方 stepper 依赖；不改 `Steps` 既有 prop 语义与 `default`/`sheet` 形态。
- 不改列表、详情对话框、停用/启用/轮换、ConfirmDestructive、OneTimeSecretDialog、后端 API/CLI。
- 不改字段集合与提交 payload 结构（`realm_scope` 等既有规格缺口另登记，不在本 change 引入）。

## Decisions

1. **`Steps` 新增 `variant?: "default" | "sheet" | "dialog"`（默认 `"default"`）**。
   - 理由：`sheet` 形态的语义命名面向 Sheet，且内容区 `pb-6` 是为 `SheetFooter p-4` 预留；Dialog
     头部/页脚内距不同，需要独立的 `data-variant="dialog"` 与内容区 `pb-4` 让 `data-variant` 可被
     测试/报告断言为 dialog。两者共享同一 `embedded`（`variant !== "default"`）布局分支，
     不复制状态/焦点/语义逻辑。
   - 备选：直接复用 `variant="sheet"`——布局可用但 `data-variant="sheet"` 出现在 Dialog 上语义误导、
     内容底部间距与 Dialog 页脚不匹配；备选：调用方 `className` 覆盖——`Steps` 内部类与外部覆盖
     易冲突（tailwind-merge 顺序不可控），违背「单一实现」。
   - `variant="default"` 与 `variant="sheet"` 输出逐类不变；`steps.test.tsx` 既有断言保留并新增
     `dialog` 形态用例。

2. **Dialog 壳层**：`DialogContent` 覆写为 `flex max-h-[calc(100dvh-2rem)] flex-col gap-0 overflow-hidden p-0 sm:max-w-lg`
   （与既有编辑对话框同宽 `sm:max-w-lg`；twMerge 覆盖官方 `grid/gap-4/p-4`，保留 `bg-popover/rounded-xl/ring`）。
   `DialogHeader` 加 `shrink-0 gap-1 px-4 pt-4 pr-12 max-md:pr-16`（右侧给官方 44px 关闭按钮留位）；
   `DialogTitle` 固定「注册 OIDC 应用」；`DialogDescription` 改 `sr-only`（保留 `aria-describedby`
   且不增加可见说明文案：删除测试）。`Steps` 的 `footer` 内放 `flex flex-row items-center justify-between gap-2 border-t px-4 py-3`
   承载取消/上一步与下一步/注册应用按钮。

3. **步骤状态机仍由 `OIDCClientsPage` 持有**：保留 `step: 1 | 2`、`form`、`formError`；步骤 id
   `identity`（填写应用标识）/ `callback`（配置回调与权限），受控 `current` 由 `step` 推导。
   新增 `jumpToStep(id)` 仅允许回跳已完成步（`identity` 从 step 2 回跳），回跳清空 `formError`；
   提交在途 `onStepChange={undefined}`（已完成步触发器降级为标签，与 `/capabilities`、`/tunnels` 同口径）。
   - 理由：不改校验/提交语义，最小风险；草稿为受控 state 天然保留。

4. **校验与提交语义保持**：`nextStep`（client_id 正则 `/^[a-z0-9][a-z0-9._-]{1,63}$/` + 展示名非空）与
   `submitCreate`（回调地址至少一条、`splitLines`、public 强制 `requirePkce=true`）文案与 payload 不变；
   失败驻留当前步并显示就地 `Alert`「无法注册」。成功后 `setCreateOpen(false)` + 一次性 secret
   `OneTimeSecretDialog`（或 Toast）。

5. **焦点与可访问性**：`Steps` 既有逻辑在 `current` 切换且焦点落到 body 时把焦点交给当前步标签
   （页脚「下一步」按钮卸载不丢焦点）；积木区域 `role=region` 由当前步标题 `aria-labelledby` 命名；
   步骤触发器为原生 Button（已完成步可键盘激活）。不新增焦点锁、不新增 z-index。

6. **窄屏触控**：页脚按钮加 `max-md:h-11 pointer-coarse:h-11`（与 `/capabilities`、`/tunnels` 同口径）；
   步骤触发器/标签由 `Steps` 既有 `max-md:min-h-11 pointer-coarse:min-h-11` 覆盖；
   390 实测由 manifest 采样 `footerButtonMinHeight`/`stepButtonMinHeight` 与 `overflowOk/dialogOverflowOk` 断言。

## Risks / Trade-offs

- [DialogContent 覆写官方 `grid/p-4` 被 lint `no-official-geometry-override` 命中] →
  该规则只扫官方组件（DialogContent 不在白名单）且现有对话框多处如此覆写；改动后以 `vp lint --deny-warnings` 验证 0 新增诊断。
- [`Steps` 在 auto-height Dialog 中 `flex-1` 导致内容被压缩/页脚不可见] → 已用 headless Chrome 验证
  `flex min-h-0 flex-1 flex-col` + 内容 `overflow-y-auto` 在短内容/长内容下高度均正确；截图与几何采样复核。
- [默认/Sheet 回归] → `steps.test.tsx` 既有断言保留 + 全量 vitest 通过；`/capabilities`、`/tunnels` 测试不变。
- [回跳清空错误但保留草稿] → 回跳清空 `formError`，草稿由 `form` 持有；单测覆盖。

## Migration Plan

- 单批交付：`Steps` 增加 `dialog` 形态 → OIDC 注册向导迁移 → 测试 → 截图 before/after + 报告。
- 回滚：回退本次提交即可恢复手写向导；无数据/接口迁移。

## Open Questions

无。
