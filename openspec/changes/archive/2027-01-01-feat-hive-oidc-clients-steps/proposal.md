# Proposal: feat-hive-oidc-clients-steps

## Why

`/capabilities` 与 `/tunnels` 已用共享 `Steps` 组件完成步骤工作流改造（PR #65、`feat-hive-capabilities-steps`；
PR #66、`feat-hive-tunnels-steps`）。Owner 已同意首批改造批次第 2 项：`/oidc-clients`（`/oauth-clients` canonical）
的「注册 OIDC 应用」对话框仍是**手写 2 步向导**：

- 自己维护 `step: 1 | 2` 状态与「上一步 / 下一步」手写按钮；
- `DialogTitle` 里拼「注册 OIDC 应用 · {step}/2」，`DialogDescription` 写「第一步：标识应用…… / 第二步：配置回调地址与权限……」说明句；
- 没有 `nav`/`ol`/`aria-current="step"` 步骤语义、没有已完成步骤回跳、没有内容区 `aria-labelledby`，也不满足「注册应用」对话框与其它向导形态一致的视觉语言。

本 change 把注册向导迁到共享 `Steps`（Dialog 内嵌形态），去掉手写步骤切换、手写「· N/2」文案与说明句，
保留全部字段校验、secret 一次性展示、焦点与可访问性、五态（加载/错误/提交中）与窄屏 44px 触控。

## What Changes

1. **`Steps` 组件增加 Dialog 内嵌适配（不破坏既有 API）**（`apps/web/src/components/blocks/steps.tsx`）：
   - 在既有 `variant="default" | "sheet"` 之上新增可选 `variant="dialog"`（或复用 `sheet` 的紧凑骨架 + 独立内边距可控）。
   - `dialog` 形态：步骤条纵向紧凑（与 `sheet` 同骨架），根布局 `flex min-h-0 flex-1 flex-col gap-0`，
     内容区 `min-h-0 flex-1 overflow-y-auto px-4 pt-2 pb-4` 自带内距（DialogContent 由调用方设 `p-0` 并承接头部/页脚内距），
     页脚容器 `shrink-0`。默认形态与 `sheet` 形态逐类不变（`/capabilities`、`/tunnels` 不回归）。
   - 可选 `contentClassName` / `navClassName` 若需要统一内外边距——优先用 `variant="dialog"` 统一处理，不自造第二套布局机制。
   - `steps.test.tsx` 补默认/sheet 回归 + dialog 形态语义用例（`data-variant="dialog"`、独立滚动、页脚可回跳/焦点转移/aria 不变）。

2. **`/oidc-clients` 注册向导迁到 `Steps`（Dialog 内嵌）**（`apps/web/src/routes/admin/oidc-clients-page.tsx`）：
   - 2 步改为 `Steps` 的 `steps`（`identity`=应用标识 / `callback`=回调与权限）+ 受控 `current`（`step: 1 | 2` 保留或换成 string id）。
   - `DialogTitle` 改固定「注册 OIDC 应用」，去掉「· {step}/2」；`DialogDescription` 删除说明句（界面文案删除测试），
     如有需要改 `sr-only` 保留 aria-describedby 语义且不增可见说明。
   - 手写「上一步 / 下一步 / 注册应用 / 取消」按钮移入 `Steps.footer`；已完成步骤可经 `Steps` 回跳修改且不丢草稿；提交在途步骤条不可回跳（`onStepChange=undefined`）且按钮禁用。
   - 步骤 1（应用标识）：client_id、展示名、类型；本地校验 client_id 正则与展示名非空，失败驻留步骤 1 就地 `Alert` 无法注册。
   - 步骤 2（回调与权限）：回调地址（至少一条）、登出回调、后台登出通知、scopes（openid 固定）、强制 PKCE（public 始终开启）；
     本地校验回调地址非空，失败驻留步骤 2 就地 `Alert`；提交 `POST /api/admin/oauth/clients` 的 payload 与既有保持一致。
   - 保留 secret 一次性展示（`OneTimeSecretDialog`）、成功 Toast、错误 `Alert`、`Spinner` 提交中态、关闭即重置表单；
     窄屏（<md）页脚按钮 44px 触控类 `max-md:h-11 pointer-coarse:h-11`，Dialog 内容区独立滚动、无横向溢出。
   - 不改列表、详情对话框、停用/启用/轮换、confirm destructive、OneTimeSecretDialog、后端 API/CLI。

3. **测试**：`oidc-clients-page.test.tsx` 补 Steps 向导用例（步骤语义 `ol/li` + `aria-current=step` + 无「· 1/2」文案、
   前进/后退/已完成步回跳且草稿保留与焦点归还、步骤 1 校验拦截（非法 client_id / 空展示名）、步骤 2 校验拦截（空回调地址）、
   提交 payload（public 强制 PKCE / confidential 带 secret 一次性展示）、提交在途禁用与不可回跳、窄屏 44px 触控与内容滚动）；
   既有用例全部回归。`steps.test.tsx` 补 dialog 形态与默认/sheet 回归。

4. **规格**：`openspec/specs/oidc-admin-ui`（MODIFIED「管理员 OIDC 应用列表与注册」保留全部既有 Scenario + 新增步骤语义/校验/回跳 Scenario）、
   `openspec/specs/console-ux`（ADDED `Steps` 组件 Dialog 内嵌形态 Requirement）。

5. **证据**：`tools/screenshot-oidc-clients-steps.mjs`（before/after 同 fixture 截图矩阵）+ 主仓
   `.agents/reports/hive/hive-oidc-clients-steps/`（before/after + manifest + gen-steps + report.html，UNCOVERED=0）。

## Capabilities

### New Capabilities

（无）

### Modified Capabilities

- `oidc-admin-ui`：注册向导从手写 2 步改为 `Steps` 步骤工作流（Dialog 内嵌形态）；保留既有字段、校验、一次性 secret 与可访问性。
- `console-ux`：`Steps` 组件新增可选 `variant="dialog"` 内嵌形态（不改变默认页面形态与 `sheet` 形态）。

## Impact

- Web：`apps/web/src/components/blocks/steps.tsx`、`apps/web/src/components/blocks/steps.test.tsx`、
  `apps/web/src/routes/admin/oidc-clients-page.tsx`、`apps/web/src/routes/admin/oidc-clients-page.test.tsx`。
- 工具/证据：`tools/screenshot-oidc-clients-steps.mjs`（新）、主仓 `.agents/reports/hive/hive-oidc-clients-steps/**`。
- 规格：`openspec/changes/feat-hive-oidc-clients-steps/specs/{oidc-admin-ui,console-ux}/spec.md`。
- 后端/接口：无变更（沿用 `GET/POST/PATCH /api/admin/oauth/clients*`）。

## Non-Goals

- 不改 OIDC 列表/详情/停用/启用/轮换/confirm/OneTimeSecretDialog 既有行为与文案。
- 不改任何校验规则、提交字段、secret 生成与一次性展示语义、后端 API/CLI。
- 不引入第三方 stepper 依赖；不改 `Steps` 既有 `default`/`sheet` 形态输出与 `/capabilities`、`/tunnels` 行为。
- 不改页面既有 `realm_scope` 缺口（既有页面未渲染 realm_scope 字段；本 change 不新增字段，仅做步骤工作流迁移，缺口另行登记）。
- 不部署生产、不上传 alpha、不合并 main（主代理负责复核/合并/部署）。
