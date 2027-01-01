# Design: feat-hive-tokens-steps

## Context

`/tokens` 的创建访问令牌对话框（`apps/web/src/routes/tokens-page.tsx::CreateTokenDialog`）当前用
`stage: "form" | "confirm"` 在同一 `Dialog` 内手写两态：

- 表单态：`DialogTitle`「创建 API 令牌」+ 可见说明句；宽 860px、高 `min(760px,88vh)` 两栏（左表单 224px +
  右 `PermissionPicker`），底部主操作由 `PermissionPicker` 自带动作条（取消 / 创建令牌）提供；
- 确认态：整块替换为 `DialogTitle`「创建含写权限的令牌？」+「令牌「{name}」将获得 N 项管理类权限。」+ 危险 `Alert` +
  摘要 + `DialogFooter`（返回修改 / 仍要创建），宽度切到 `sm:max-w-lg`。

两态都没有 `Steps` 的 `nav`/`ol`/`li`/`aria-current="step"`/内容区 `aria-labelledby`，也没有已完成步回跳；确认态标题/布局与
其它 Steps 对话框（OIDC 注册、权限模板套用）不一致。`PermissionPicker` 的 `hideSave` 此前只在 `page` 形态生效，`dialog` 形态忽略，
导致 `Steps` 页脚无法承接主操作。

现有 `api-tokens` 规格要求：`令牌作用域选择器可操作`——1440×900 下表单与选择器保持两栏且列表视口高度 ≥260px；390×844 下
选择器非零高度可滚动、邮件 scope 可达可勾选、无横向溢出。

## Goals / Non-Goals

**Goals:**
- 对话框迁到共享 `Steps variant="dialog"`：固定标题「创建访问令牌」、`sr-only` 描述、纵向紧凑步骤条、独立滚动内容区、
  `DialogFooter` 页脚承接全部工作按钮；删除手写 stage 标题/说明句与手写按钮切换。
- 保留「只读令牌不打断流程」，并把 1 步 / 2 步语义明确化（见 Decision 1）。
- 保留校验、payload、一次性明文与校验、错误态、取消重开重置、焦点与可访问性、390 44px、1440 两栏 + 列表视口 ≥260px。
- `PermissionPicker` dialog 形态支持 `hideSave`，`Steps` 页脚唯一承接主操作；page 形态与 invite-registrations 不回归。

**Non-Goals:**
- 不改 `Steps` 组件本体、`components/ui/dialog.tsx`、`OneTimeSecretDialog`、列表/吊销/403/空态、`PageHeader` 身份注册。
- 不改后端 API、payload 字段、scope 白名单/预设/默认值。
- 不改 `PermissionPicker` page 形态 `/capabilities` 行为与 dialog 默认（未传 `hideSave`）行为。

## Decisions

1. **动态步数：只读 = 1 步直创，写权限 = 2 步确认（保留「只读不打断」）**。
   - `steps` 由当前选择是否含写作用域动态推导（`selectedWriteScopes(scopes)`）：
     - 只读（默认 12 项读取类 scope 或用户只选读取类）：`steps = [{ id: "fill", title: "填写令牌信息" }]`。
       `Steps` 单步 `current="fill"`；页脚主按钮「创建令牌」校验通过后直接 `POST /api/tokens`——无确认步、无跳转。
     - 含任一写作用域（如「部署」「全权」预设或手动勾选写项）：`steps = [fill, confirm]`，标题「确认写权限范围」。
       页脚主按钮切为「下一步：确认写权限」，校验通过后进入 `confirm`；确认步展示危险 `Alert` 与摘要，页脚
       「上一步 / 仍要创建」。
   - 理由：把「只读不打断」表达为**根本不存在的确认步**，而不是「显示第 2 步却永远跳过」；步骤条始终真实反映接下来要做的事，
     也只让写权限令牌看到确认负担。副作用是选择写项/切回只读时步骤条 1 ↔ 2 动态变化，恰好即时提示「这枚令牌需要确认」。
   - 备选 A（固定 2 步，只读点「创建令牌」直接跳过确认步）→ 步骤条永远显示「确认写权限范围」却不会被访问，`aria-current`
     语义与实际流程不符，弃。
   - 备选 B（只读单步 + 独立二次确认弹窗）→ 失去「同弹层 Steps」统一形态与共享焦点/无障碍语义，且与旧手写 stage 等价，弃。
   - 备选 C（只读也显示 2 步并把确认步做成「只读确认」）→ 违背「只读令牌不打断流程」原始语义，弃。
   - 状态机：`step: "fill" | "confirm"`；草稿 `name`/`expiresInDays`/`scopes` 由对话框持有（受控 state 天然保留）；
     `pendingInput: { name, days }` 仅在通过校验进入确认步时定格提交值。`Steps` 只对已完成步触发 `onStepChange`，
     `jumpToStep` 仅接受 `fill` 且仅在 `!create.isPending` 时生效；运行时若写作用域被清空则派生 `activeStep = fill`。

2. **固定 Dialog 壳与 Steps 布局**：
   - `DialogContent`：`flex max-h-[calc(100dvh-2rem)] w-[min(860px,calc(100vw-2rem))] max-w-none flex-col gap-0 overflow-hidden p-0
     sm:max-w-none md:h-[min(868px,calc(100dvh-2rem))]`（md+ 吃满 900 视口可用高度，为选择器列表留 ≥260px；窄屏 `max-h` +
     `Steps` 内容区单一滚动）。
   - `DialogHeader`：`shrink-0 gap-1 px-4 pt-4 pr-12 max-md:pr-16`，`DialogTitle`「创建访问令牌」，
     `DialogDescription className="sr-only"`「填写令牌名称、有效期与作用域；含写权限时再确认写权限范围。」（无可见说明句）。
   - `Steps variant="dialog"`：`ariaLabel="创建访问令牌步骤"`；页脚：
     `DialogFooter className="mx-0 mb-0 shrink-0 flex-row items-center justify-between gap-2 rounded-b-none p-0 px-4 py-3 sm:justify-between"`，
     `fill` 左「取消」ghost / 右「创建令牌」或「下一步：确认写权限」；`confirm` 左「上一步」ghost / 右 destructive「仍要创建」；
     按钮统一 `TOUCH = "max-md:h-11 pointer-coarse:h-11"`。
   - 内容：`fill` 步为两栏包装 `flex flex-col gap-3 md:min-h-0 md:flex-1 md:flex-row`：左表单
     `shrink-0 md:w-56`（「创建失败」Alert + 名称/过期天数 + 既有安全提示），右 `PermissionPicker`（`hideSave`，
     `className="min-h-0 max-md:flex-none md:flex-1"`）——md+ 两栏、选择器内部 `ScrollArea` 滚动；<md 上下堆叠由 `Steps`
     内容区滚动（单一滚动容器）。`confirm` 步为危险 Alert + 摘要卡（令牌名、作用域数、写权限数、过期天数）。
   - 理由：与 OIDC 注册/模板套用对话框同壳层类名；选择器列表高度由 900 视口可用高度保障（实测见 manifest 断言），不修改
     `Steps` 组件本身。

3. **`PermissionPicker` dialog `hideSave`**：dialog 底部摘要条保留统计（已选/安全/敏感/危险）、SelectionChips、未保存提示；
   `hideSave` 为真时隐藏动作行（取消/保存按钮）与危险授予门（Alert + 确认勾选），与 page 形态 `hideSave` 的「把保存与危险确认
   交给外层步骤」语义一致。`dialog + hideSave` 下已应用预设的差异提示 `<details>` 默认折叠（仍可点开；底部 chips/统计与
   确认步摘要已列出写权限与作用域数）：展开时在 1440×900 选「部署」会把列表视口压到 170px（<260px 规格），折叠后为 276px。
   默认 `hideSave=false` 输出逐类不变（`/invite-registrations` 预设提示仍展开、page 形态不回归）。
   - 理由：`Steps` 页脚是唯一主操作入口，避免对话框内出现两套「创建令牌/取消」按钮；同时不把 tokens 的专用逻辑塞进 `PermissionPicker`。

4. **校验、提交与错误语义保持**：
   - `validate()`：名称 `trim()` 非空（「请输入令牌名称」）、≤64 字符（「名称最多 64 个字符」）、过期天数 1–90 整数
     （「过期天数须为 1–90 的整数」）；失败驻留 `fill` 步、就地 `FieldError` + 聚焦名称输入、不切换步骤、不发 POST。
   - 只读 `创建令牌`：校验通过即 `doCreate({ name: trimmed, days }, scopes)`。
   - 写权限 `下一步：确认写权限`：校验通过 → `setPendingInput({ name, days })` + `setStep("confirm")` + 清 `serverError`；
     `仍要创建` → `doCreate(pendingInput, scopes)`。
   - `doCreate` 发送 `{ name, scopes: toTokenScopesPayload(scopes), expiresInDays: days }` 逐字段不变；成功
     `toast.success` + `reset()` + `onCreated(result)`（父级关闭创建框、打开一次性明文框）；失败 `setServerError` + 退回 `fill` 步。
   - 回跳（`fill` 已完成步触发器或「上一步」）清 `serverError`，保留名称/天数/作用域草稿。
   - 在途：`onStepChange={create.isPending ? undefined : jumpToStep}`（`Steps` 已完成步降级为 `step-label` 标签不可点）、
     页脚按钮 `disabled={create.isPending}`；主按钮 `Spinner`。
   - 关闭：`Dialog onOpenChange` 关闭时 `reset()`（名称空、默认只读 12 项、30 天、清错误、`step="fill"`、`pendingInput=null`）。

5. **焦点与可访问性**：`Steps` 既有语义（`ol`/`li`、`aria-current="step"`、已完成步原生 Button、回跳后焦点交给当前步标签、
   内容区 `role=region aria-labelledby` 当前步标题）直接复用；Dialog 固定标题提供可访问名称，`sr-only` 描述保留
   `aria-describedby`；不新增焦点锁/z-index。

6. **测试与证据**：单测覆盖只读单步直创（payload 精确）、写权限 2 步、前进/后退/回跳草稿与焦点、校验拦截、确认步摘要/payload、
   在途禁回跳/页脚禁用（只读 + 写权限）、失败退回 `fill`、取消/关闭重开重置、390 44px 与独立滚动、桌面两栏类名；
   `permission-picker.test.tsx` 增 dialog `hideSave`。截图矩阵覆盖 1440/390 × dark/light（before/after）：只读填写步、写权限
   填写步（2 步出现）、确认步、校验态、提交在途、一次性明文；manifest 采样 1440 选择器列表视口 ≥260px、两栏几何、390 无溢出/触控。

## Risks / Trade-offs

- [Steps 壳层占用高度导致 1440×900 选择器列表视口 <260px] → 填写步 md+ 定高 `min(868px,calc(100dvh-2rem))`、隐藏选择器内置动作行、
  `dialog+hideSave` 预设差异提示默认折叠、窄屏单滚动；真实浏览器采样 `pickerViewportHeight`（只读 314px / 选「部署」276px）写入 manifest
  并在 gen-steps 断言 ≥260。确认步内容短，不定高（随内容收缩，实测 1440 高约 317px），避免大片空白。
- [切步时页脚同位置按钮复用会让「下一步」的焦点/外观/过渡带到 destructive「仍要创建」] → 给不同步骤/不同角色按钮不同 React key
  强制重挂载，焦点交给 Steps 当前步标签；截图复核确认「仍要创建」为稳定 destructive 样式（无 100ms 过渡中间态）。
- [只读↔写权限切换时步骤条 1↔2 动态变化] → 是设计意图（写项即提示需确认）；单测覆盖默认只读单步、选部署后 2 步、回跳草稿保留；
  审查如需固定 2 步可后续调整，但会牺牲「只读不打断」的显式语义。
- [在途时 `PermissionPicker` 内部仍可点选 scope] → payload 在点击提交时已定格（`pendingInput`/传入 `doCreate` 的数组），
  不改变本次请求；页脚与回跳均已禁用。与旧实现一致，不新增行为差异。
- [`PermissionPicker` dialog `hideSave` 改变既有组件输出] → 仅当调用方显式传 `hideSave` 时生效，默认分支不变；
  `/invite-registrations` 与 page 形态测试回归覆盖。
- [DialogContent 覆写官方 geometry 可能命中 lint] → 与既有 dialog 同口径，改动文件 `vp lint --deny-warnings` 验证 0 新诊断。
- [短桌面视口（如 1024×600）两栏高度被 Steps 头部/页脚压缩] → 既有 before 同视口列表已仅 55px；本 change 不新增该视口要求，
  仍保持选择器可滚动不撑破横向；报告记录 1024×600 采样为已知边界。

## Migration Plan

- 单批交付：`PermissionPicker` dialog `hideSave`（含测试）→ `CreateTokenDialog` 迁 Steps 动态步数 → 单测更新/新增 →
  before/after 截图 + 报告 → 提交推送。
- 回滚：回退本次提交即可恢复手写 stage 对话框；无数据/接口迁移。

## Open Questions

无。
