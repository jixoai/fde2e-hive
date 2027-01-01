# Hive 管理端 — 设计原型（hive.fde2e.com 内部管理端）

> 归属：`openspec/changes/hive-account-domains` 的设计物（**不写生产代码、不改 openspec、不提交**）。
> 产物：本目录 `console.html`（自包含单文件，file:// 可直接打开）+ `screens/` 截图证据 + 本 README。
> 原型内姓名、组织、应用、审计均为**演示数据**；页面内所有颜色/材质/尺寸都来自 solid-glass 语义令牌镜像，
> 生产实现必须使用 shadcn 官方件 + `apps/web/src/glass.css` 与 `vendor/solid-glass.css` 的真实令牌，**不得复制本目录 CSS 到 `apps/web`**。
>
> **措辞口径（Owner 2026-12-29 修订）**：登录是登录 **FDE2E**（统一在 `account.fde2e.com`），Hive 只是内部管理端应用。
> 原型中不出现「Hive 账号 / Hive 密码 / 登录 Hive」，管理端自身称「Hive 管理端」，返回入口称「我的 FDE2E 账号」。
> 登录不区分 realm，登录页不出现内部/外部身份选择（auth 页在兄弟目录 `design/accounts-domains/accounts-portal/`）。
>
> **UI 设计圣杯（commit `8def71331` 的 `ui-doctrine.md` + `ui-copy.md`）**：无 `.eyebrow` 眉标、无补零编号、可见文案无「 · 」分隔连词、无页面副标题/卡片说明/字段说明/helper 段落（`pageHead` 只用 h1，`page-desc`/`field-desc`/`choice-desc` 全部移除）、输入框只留 1 个标签、每视图 1 个实心主按钮、徽章只用于必须注意的异常（禁用/待处理/已过期/已吊销等），默认与普通元数据用 `cell-muted` 文本。

## 1. 信息架构（IA）

```
hive.fde2e.com（内部管理端；未登录由 SPA 渲染 Hive 自有登录页，点「使用 FDE2E 账户登录」→ account.fde2e.com 登录 → sso_code 回跳换 hive 会话）
├─ 侧栏 6 分组（可折叠）
│   ├─ 员工管理      员工列表 / 能力分配 / 邮箱管理 / 邀请注册
│   ├─ 客户管理      客户列表（客户 / 联系线索两页签）、客户详情
│   ├─ 企业管理      组织列表 / 创建申请审核 / 组织详情（成员与席位 / 组织授权 / 组织邀请）
│   ├─ 应用          应用目录（产品应用 / 集成服务 / 业务模块 / 接入应用 四分类；无顶级「集成服务」分组）
│   ├─ 权限模板      全部模板 / 创建编辑 / 套用（差异预览）/ 批量 dry-run
│   └─ 系统          系统设置 / 审计日志
└─ 顶栏：移动抽屉触发 · 搜索（⌘K 命令面板）· 作用域切换器（全站 / 我的资产）· 通知 · 主题 · 账户菜单
```

- **只有 internal admin 可进入**：管理端页面均为全站视图；普通 internal 员工与 external 客户访问时呈现权限不足态并归位到 FDE2E 账号（accounts 用户端），而不是裸 403/白屏。
- **无顶级「集成服务」分组**：Bugsink / Skills / Magpie / 模型管理属于应用目录里的「集成服务」分类；联系线索属于应用目录里的「业务模块」分类（其收件箱在 `/contact`）。
- **canonical 路径**：`/users`、`/capabilities`、`/mailboxes`、`/invite-registrations`、`/customers`、`/orgs`、`/orgs/creation-requests`（原型 `org-requests`：external 用户「申请创建组织」→ 管理员批准/拒绝；同一账号至多一条待审核，批准后为申请人创建组织并设为所有者、默认席位上限 5）、`/orgs/:id`（内 members / grants / invites 三页签）、`/apps`、`/permission-templates`（`new` / `:id/edit` / `:id/apply` / `:id/apply?dryRun=batch`）、`/settings`、`/audit`；旧 `/admin/*`、`/subaccounts` 按 console-ux spec 308 收敛。原型用演示栏与深链模拟页面切换。
- **措辞**：界面统一「组织成员」「席位」，不出现「子账号」；枚举值经中文映射（internal/external → 内部/外部，human/agent → 人类/AI 员工，internal_only/beta/public_on/public_off → 内部可用/尝鲜名单/公开/停止服务）。

## 2. 页面清单与演示入口

打开 `console.html` 后，顶部可折叠演示栏（页面 / 五态 / 主题 / 弹层场景）驱动全部状态；也支持深链：
`?page=<id>&state=<default|loading|empty|error|forbidden|success>&theme=<dark|light>&tab=<...>&id=<...>&dialog=<type>[:<arg>]&targetType=<subject|org>&targets=<id,id>&mode=<replace|append>&ui=success`。

| # | 页面 `page=` | 类别 | 设计要点 |
|---|---|---|---|
| 1 | `users` | 员工管理 | 列表：全部/人类员工/AI 员工页签、角色/状态筛选、搜索分页、行菜单（分配能力/角色/重置/禁用）；桌面表格 + 390 卡片 |
| 2 | `capabilities` | 员工管理 | 3 步 Steps 工作流（feat-hive-capabilities-steps）：步骤 1 选择账户（搜索 + 单选，`?accountId=` 深链直达步骤 2）→ 步骤 2 配置能力（主体摘要 + 能力目录 + 变更摘要，页脚「下一步：确认并保存」）→ 步骤 3 确认并保存（只读变更清单 + 直接能力明细 + 单项回收 + 保存）。生产见 `apps/web/src/routes/admin/capabilities-page.tsx`（Steps 组件 = 官方底座件组合）；`console.html` 保留历史三栏构图，生产以本条为准 |
| 3 | `mailboxes` | 员工管理 | 工作邮箱列表（仅 internal 与 AI 员工）、配额、状态、重置密码（一次性展示） |
| 4 | `invite-registrations` | 员工管理 | 仅内部员工邀请（无公网自助注册）；创建/吊销、一次性邀请码、状态（待接受/已兑换/已过期/已吊销） |
| 5 | `customers` | 客户管理 | 客户列表（个人/企业、组织、应用、状态）；页签切到 `tab=leads` 为线索转客户列表 |
| 6 | `customers&tab=leads` | 客户管理 | 线索转客户入口；已转线索显示「已转客户」与原客户，不重复开户 |
| 7 | `customer-detail&id=acc_2001` | 客户管理 | 账号信息、所属组织与席位（只读）、应用授权、有效能力、客户操作（禁/解禁、套模板、分配能力） |
| 8 | `orgs` | 企业管理 | 组织卡片：席位 progress、所有者、成员/邀请计数、状态；页头「创建申请审核（N）」+「创建组织（管理员直接创建，视为已审核，默认席位 5）」；空/加载/错误覆盖 |
| 8b | `org-requests` | 企业管理 | 创建申请审核：页签 待审核/已通过/已拒绝/全部、指标、搜索、行内批准/拒绝、已通过可查看组织；聚合空态与筛选无结果态；`org-request-approve` / `org-request-reject` 弹层 |
| 9 | `org-detail&id=org-ys` | 企业管理 | 成员与席位页签：指标（席位/成员/组织授权）、成员表（owner 锁定不可操作）、组织信息（调整席位上限/停用/恢复） |
| 10 | `org-detail&id=org-ys&tab=grants` | 企业管理 | 组织能力（套用模板到组织/授予组织能力/移除）+ 组织应用授权（开通/回收） |
| 11 | `org-detail&id=org-ys&tab=invites` | 企业管理 | 组织邀请（不预占席位）、待接受 badge、吊销 |
| 12 | `apps` | 应用 | 应用目录按产品应用/集成服务/业务模块/接入应用分组；状态指标；卡显示状态、默认模板、能力白名单（+N）、可见范围、beta 名单、入口路由、切换发布状态 |
| 13 | `permission-templates` | 权限模板 | 列表（范围、种子、能力数、使用数）+ 批量 dry-run 入口；行菜单（编辑/套用/删除） |
| 14 | `template-edit` / `template-edit&id=…` | 权限模板 | 两栏：表单（名称/说明/范围 radio/能力 slug 选择器）+ 右侧摘要（范围、能力数、超范围项、选中列表、保存校验提示） |
| 15 | `template-apply&tpl=…&targetType=…&targets=…` | 权限模板 | 目标搜索 + 列表（限 6 个默认，显示全部）、套用方式（整套替换/合并追加）、预览差异（added 绿 / removed 红 / skipped / unchanged =）、previewHash、确认写入（stale 409 提示） |
| 16 | `template-dry-run&tpl=…` | 权限模板 | 批量 dry-run：模板与方式切换、可写入/不可套用/跳过统计、逐目标 diff 表 + 单目标套用 |
| 17 | `settings` | 系统 | 外部客户注册策略（open/invite/closed）+ 右侧变更摘要 + 保存前确认 |
| 18 | `audit` | 系统 | 审计日志（操作者、动作、对象、细节） |
| 19 | `states` | 设计证据 | 应用发布状态 × realm 矩阵、五态入口（点击即切换）、关键口径 |

弹层（`dialog=` 或页面内点击）：`employee-create:human|agent`、`employee-role`、`employee-reset`→一次性初始密码、`employee-toggle`、`lead-convert`、`customer-toggle`、`org-create`、`org-request-approve:oreq_1`（批准创建组织，默认席位 5，可调 1–100）、`org-request-reject:oreq_1`（拒绝原因必填）、`org-role`、`org-owner-transfer`、`org-member-remove`、`org-invite-create`→一次性邀请码、`org-invite-revoke`、`org-seat-limit`、`org-suspend`、`org-apply-template`（组织套用差异预览）、`org-grant-cap`、`org-grant-remove`、`org-grant-app`、`org-app-revoke`、`app-state`（四态 radio + beta 名单维护 + 停止服务影响预览 + 确认勾选）、`quick-apply`、`template-delete`（被引用/种子 409 拦截）、`invite-create`、`invite-revoke`、`mailbox-reset`、`one-time-secret`。全部是单个原生 `<dialog>`（无嵌套模态）。

五态参数 `state=` 在每个数据页可用：`loading`（同形骨架）/`empty`（带主操作）/`error`（人话 + 重试 + 技术详情折叠）/`forbidden`（权限不足归位）/`success`（行内回执 + Toast）；`ui=success` 可直接展示回执条。

## 3. 与 shadcn 官方件 / solid-glass 令牌映射

### 3.1 组件映射（实现侧禁手写仿制）

| 原型区域 | shadcn 官方件（36 白名单） | 业务组合块（26 白名单） |
|---|---|---|
| 壳层侧栏/顶栏 | `Sidebar`、`SidebarInset`、`SidebarTrigger`、`Separator`、`DropdownMenu` | `AppSidebar`、`AccountMenu`（NavUser）、`ScopeSwitcher`、`NotificationMenu`、`CommandPalette`、`BrandMark` |
| 页面身份 | 顶栏 `Breadcrumb`（分组 + h1 + 动态事实 meta） | `PageHeader`（注册标题、仅内容区操作条） |
| 列表页（员工/客户/组织/邀请/模板/审计） | `Table`、`Tabs`、`Pagination`、`Badge`、`Progress`、`Card`、`DropdownMenu`、`Input`、`Select` | `ListPageLayout`、`Toolbar`、`DataPagination`、`RowActions`、`MobileCardList`、`EmptyState`、`StatusBadge` |
| 能力分配 / 套用预览 / 模板编辑 | `Checkbox`、`RadioGroup`、`Input`、`Textarea`、`Field`、`Label`、`Card`、`Button`、`Badge` | `PermissionPicker`（主体 + 目录 + 摘要）、`ConfirmDestructive`、`OneTimeSecretDialog`、`CopyButton` |
| 组织详情 | `Tabs`、`Table`、`Progress`、`Badge`、`Card`、`Dialog`、`Select`、`Input` | `PageHeader`、`ConfirmDestructive`、`RowActions`、`MobileCardList` |
| 应用目录 | `Card`、`Badge`、`Button`、`Dialog`、`RadioGroup`、`Checkbox`、`Skeleton` | `EmptyState`、`ErrorState`、`StatusBadge` |
| 五态与回执 | `Skeleton`、`Empty`、`Alert`、`Sonner`、`Spinner`、`Progress` | `EmptyState`、`ErrorState`、`ErrorBlock`、`TableSkeletonRows`、`MobileCardSkeleton` |
| 图标 | `lucide-react` 单色（原型内联 SVG 仅作离线视觉占位，无 emoji，无 `Sparkles` 装饰图标） | — |

### 3.2 令牌与材质映射（原型 CSS 变量 → 生产令牌）

| 原型变量/类 | 生产令牌 / 类（`glass.css` + `vendor/solid-glass.css`） | 用途 |
|---|---|---|
| `--background` / `--foreground` | `--background` / `--foreground` | 页面底与正文 |
| `.glass-panel` / `--panel` | `.glass-panel` / `--panel` | 侧栏、顶栏、演示条（最薄板面） |
| `.card` / `--card` | `.bg-card` / `--card`（内容区 `data-glass="flat"` 关闭 blur） | 所有内容卡与列表容器 |
| `.popover`/`.menu`/`dialog`/`.toast` | `.bg-popover` / `--popover` | 浮层、菜单、对话框、Toast（最厚玻璃） |
| `.glass-control` / `--glass-control` | `.glass-control` / `--glass-control` | 次按钮、图标块、chip、头像底 |
| `.btn-primary` / `--primary-*` | `Button` 默认墨面 + `--primary-*` | 每视图唯一主操作；teal 不作大色块 |
| `.input` / `--field`、`--field-rim`、`--field-edge` | `Input`/`Select`/`Textarea` 字段令牌 | 输入框；聚焦只改 `--focus-line` |
| `--focus-line` | `--focus-line`（全局单一焦点环） | `:focus-visible` 2px 外描 |
| `--brand*` | `--color-brand-*` / `--brand` | 链接、品牌标记、选中强调 |
| `--color-danger*/success*/warning*/info*` | 同名四族（`-soft` / `-soft-foreground` / `-line`） | 状态三件套，无第二套语义色 |
| `--row-hover` / `--color-row-hover` | 同名 | 表格/列表行悬停 |
| `--layer-*` | 同名五档 | 浮层层叠；页面不写裸 z-index |
| `--sidebar-width` / `--header-height` | 288 / 56（<1024 两行顶栏 108，含 meta 折行） | 壳层骨架（`--header-height` 在 `glass.css` 单源声明；沉浸式：内容以 `.app-content-safe` padding 让出安全区） |
| `--header-bar-height` / `--footer-height` / `--footer-panel-height` / `--content-inset` | 56 / 0（有页脚时 = 面板高）/ 56（<1024 68）/ 24（<1024 16） | 沉浸式壳层（change feat-hive-mobile-header-autohide）：窄屏收起单行高、按需页脚占位、内容安全区常规内距 |
| `--container-page-wide` | 71.5rem（1144px） | 内容栅格 |
| `--radius` / `--radius-control` / `--radius-xl` | 0.875rem / 0.7rem / ×1.4 | 圆角档位 |
| 字体 | `--font-sans`（Geist → PingFang SC）/ `--font-mono` | 中文落系统 UI 字体栈；等宽只用于机器文本（slug、ID、key） |
| `prefers-reduced-motion` | 同 | 动画/过渡降为 0.001ms；无无限装饰动画 |

- **暗色是原态**：默认 `html.dark`；亮色是日光变体（去 `.dark`）。
- **不叠边框**：卡片与面板用 vendor 的 rim/hairline/shadow，不再加 border。
- **透明度禁令**：承担文字的色均为实色令牌（`-soft-foreground` 等）。
- **无硬编码色**：组件规则内只有 `var(--*)`；色值只在 `:root` / `.dark` 令牌块以 oklch 声明（镜像 `apps/web`）。
- **无自造材质**：无 gradient/glow/彩色阴影；玻璃层级只取 panel < card < popover；长列表/网格 `data-glass="flat"`。

## 4. 五态与响应式

### 五态（每页显式实现，不是兜底）

| 状态 | 形态 | 示例深链 |
|---|---|---|
| 加载 | 与内容同形骨架（表格式行 / 卡片块 / 指标块，高度近似不跳版） | `?page=users&state=loading`、`?page=org-detail&id=org-ys&state=loading`、`?page=apps&state=loading` |
| 空 | 图标 + 人话标题 + 1 个主操作（+ 次操作） | `?page=users&state=empty`、`?page=org-detail&id=org-ys&state=empty`、`?page=apps&state=empty` |
| 错误 | 人话标题 + 原因 + 重试 + 技术详情折叠（原始错误码只进折叠） | `?page=users&state=error`、`?page=org-detail&id=org-ys&state=error` |
| 权限不足 | 全页面禁入态（管理窗口壳）或组织内就地权限门 + 归位动作 | `?page=users&state=forbidden`（返回我的 FDE2E 账号）、`?page=org-detail&id=org-ys&state=forbidden`（组织成员角色不足） |
| 成功 | 行内回执条 + Toast（`role=status`、`aria-live=polite`）；一次性凭据进专用 `<dialog>` 并提示仅显示一次 | `?page=users&ui=success`、创建员工/重置/套用/状态切换后的实际提交结果 |

> 骨架为静态占位（无 shimmer），避免 reduced-motion 下仍是无限动画；生产用官方 `Skeleton`（其 shimmer 由官方样式在 reduced-motion 下降级）。

### 响应式

- **1440**：侧栏 288 + 顶栏 56 + 内容 1144；指标 3–4 列；设置/套用/模板编辑为 `minmax(0,1fr) + 22rem` 两栏（右侧摘要 `sticky`）；应用目录 3 列、组织 3 列。
- **1279 以下**：能力主体列表转 2 列、套用/编辑右栏 20rem、组织 2 列、应用 2 列。
- **1023 以下**：次列 `hide-secondary` 隐藏；设置/套用/编辑单栏；指标 2 列；顶栏搜索收起为图标。
- **767 以下（390 实测）**：侧栏转固定抽屉（顶栏汉堡 → 覆盖式侧栏 + scrim + 关闭钮）；页面动作/主操作满宽；表格 DOM 隐藏改 `m-card` 卡片列表；工具栏换行；触控热区 ≥44px（`btn`/`icon-btn`/`input`/`nav`/`tab`/`page-btn`）；无横向滚动（`documentElement.scrollWidth === clientWidth`）。
- **reduced-motion**：`@media (prefers-reduced-motion: reduce)` 把动画/过渡降为 0.001ms，无循环装饰动画。

## 5. 验收自证（实际执行 + 未验证项）

### 5.1 已执行的检查

- **设计审计脚本**（design skill `scripts/audit.mjs`，Playwright + 系统 Chrome，在 1440×900 与 390×844 各跑一次）：覆盖默认员工列表、能力分配、邮箱、邀请注册、客户列表/线索/详情、组织列表/详情三页签、应用目录、模板列表/编辑/套用(含 targets)/dry-run、系统设置、审计、五态、以及 `employee-create:human`、`app-state:public_off`、`org-apply-template`、`org-suspend` 等对话框深链。
  - 结果：**must-fix total = 0**（每页 1440 与 390 均为 0；含 light 主题、五态、主要对话框）；无 `consoleError`、`externalResource`、`horizontalOverflow`、`lowContrast`、`smallText`、`truncated`、`textCollision`、`reducedMotion`、`headingSkip`。
  - 仍存在的 **advisory**（非缺陷，按 check.md 为「看情况」）：`leftEdge`（多列/紧凑布局的起点对齐差异）、`loneItem`（3 列网格最后一行 1 张卡，属网格自然结果）、`noSectionNav`（长页面提示，管理端列表页不做页内 TOC 属有意）。这些不影响通过线。
- **交互冒烟**（Playwright 真实点击/输入，0 console error）：员工搜索筛选；创建人类员工（dialog → 提交 → 成功回执 + 一次性初始密码对话框 → 列表新增）；行菜单 → 更改角色（AI 员工不可选 admin）；主题切换（dark→light）；⌘K 命令面板搜索「权限」→ Enter 跳转权限模板；套用模板预览 → 确认写入（成功回执）；能力分配勾选 → 保存（回执+Toast）；390 抽屉导航打开。
- **截图证据**：`screens/` 共 45 张（1440/390、暗/亮、五态、对话框、差异预览），已目检主要代表性页面（员工列表 1440/390/亮、能力分配 390、创建员工人类/390 AI、角色、一次性初始密码、客户详情、组织列表/详情 1440+390/授权/邀请、**创建申请审核 1440/390/未通过/批准弹层/拒绝弹层/亮色**、组织模板差异对话框、应用目录 1440/390、应用停止服务对话框 1440、模板列表/编辑/套用 diff/套用 diff 预览 1440、dry-run、五态页、loading/empty/error/forbidden/success、设置、审计、命令面板、390 抽屉）。其中 28（五态口径）、38/39（指标副文案）、40/41/42（批准/拒绝弹层文案）、43（亮色审核页）已于 2026-12-30 按去架构词版 `console.html` 重拍。
- **创建申请交互冒烟**（Playwright 真实点击/输入，0 console error）：待审核 2 条 → 批准（默认席位 5）→ 组织创建、申请置已通过、待审核计数 1、OC.ORGS 4→5；拒绝（原因必填）→ 申请置已拒绝并记录原因；390 无横向溢出且转卡片列表；`?dialog=org-request-approve:oreq_1` 与 `:reject` 深链可用。
- **设计审计（本版新页）**：`org-requests`、`org-requests&tab=all`、`orgs` 在 1440×900 与 390×844 下 `must-fix total = 0`；两弹层深链的 `textCollision` 为原型 `<dialog>` 覆盖底层页的审计已知假阳性（与既有 `employee-create` / `app-state` 等弹层同类，截图中无视觉重叠）。
- **键盘/ARIA**：跳转链接（跳到 `#main`）、单一 `:focus-visible` 全局焦点环、原生 `<dialog>` showModal（Esc 关闭 + backdrop + Tab 陷阱）、菜单 `role=menu` 打开后聚焦首项、`aria-current="page"` 导航/页签 `aria-selected`、`aria-expanded`/`aria-haspopup`、表单 `aria-label`/`aria-describedby`/`aria-invalid`、Toast `role=status aria-live=polite`、进度条 `role=progressbar` 带上下限与标签、`html[lang="zh-CN"]`、无 emoji（全为内联单色 SVG）、无 `Sparkles` 图标、等宽只用于 slug/ID/key。
- **自包含**：单文件 `console.html`（内联 CSS/JS/SVG），无外部请求、无 `type=module`、无 fetch/XHR、`file://` 直接打开；`<html data-zcode-design>`。
- **UI 圣杯自查**：无 `.eyebrow`、无补零编号、可见文案无「 · 」分隔连词（页面内 0 处，仅演示栏数据标签用括号）、无 `page-desc`/`card-desc` 解释性副标题（保留的仅状态/一次性提醒/错误原因）、输入框单标签、每视图 1 个实心主按钮（列表页行内动作用 outline/菜单）、徽章只用于异常状态（已禁用/待处理/已过期/已吊销/已停用/跳过/不可套用）与发布状态强调（尝鲜/停止服务/内部可用），默认态用普通文本。
- **无 `Hive 账号` 概念**：`grep` 全源码 0 处「Hive 账号 / Hive 密码 / 登录 Hive」；管理端称「Hive 管理端」，返回入口为「我的 FDE2E 账号」。

### 5.2 未验证 / 已知限制（如实）

- **未在真实生产路由/真实 API 下验证**：原型数据与状态切换均为前端演示，不验证服务端 401/403/409/429/5xx 分型映射与真实 `lib/errors.ts::errorInfo()` 文案对齐。
- **未做屏幕阅读器实机走查**（只做了 DOM/ARIA 属性与键盘脚本测试）；原生 `<dialog>` 焦点陷阱为原生能力 + 手写 Tab 补层。
- **未逐张目检全部 45 张截图**：目检了代表性页面与弹层（约 25 张），其余为同一套壳层/令牌/五态逻辑的变体。
- **亮色只截了员工列表/组织列表/成功回执**，其余页面亮色由同一套 `.dark` 翻转令牌保证，未逐页截图。
- **未测 768–1023 设备截图**（只按 CSS 断点与 1440/390 审计）；768 逻辑由 CSS 媒体查询保证。
- **未覆盖 1024 宽度审计**（只跑了 1440 与 390，与同门 `accounts-portal` 口径一致）。
- **演示栏与页面内容**：演示栏展开占首屏高度（桌面可折叠；390 默认收起）；生产环境无此栏。
- **应用停止服务对话框在 390 下**需滚动，未单独出图（1440 已出图）。
- **图标**为 lucide 线性图标的手写内联副本（离线自包含用），生产应直接 `lucide-react`。
- **合并追加模式 / 409 stale** 在页面逻辑中已实现（真实点击变更目标后确认会触发 diff 变化跳过），但未在自动化脚本中逐一断言 409 分支。
- **`app-state` 弹层里 beta 名单维护**（组织/客户增删）为内存演示，未接真实名单校验。

## 6. 文件清单

```
design/accounts-domains/admin-console/
├─ README.md                      本文件（IA / 页面清单 / 映射 / 五态与响应式 / 自证）
├─ console.html                   自包含可交互原型（file:// 打开；深链参数见 §2）
├─ screens/                       45 张截图（1440/390、暗/亮、五态、弹层、差异预览）
└─ src/                           设计物源码（构建进 console.html）
   ├─ build.mjs                   组装脚本（node src/build.mjs → console.html）
   ├─ tokens.css                  solid-glass 令牌镜像（来自 apps/web）
   ├─ base.css                    基础与组件层（令牌/壳层/表格/表单/浮层/响应式）
   ├─ console.css                 页面补充层（演示栏、抽屉、应用卡、命令面板、弹层等）
   ├─ icons.js / data.js / core.js
   ├─ pages-staff.js / pages-customers.js / pages-orgs.js / pages-apps.js / pages-templates.js / pages-system.js
   └─ dialogs.js / actions.js / boot.js
```

> 复跑审计（需本机 Chrome + Playwright 可用；用绝对路径的 file URL 带查询串）：
> `node <design-skill>/scripts/audit.mjs "file://<绝对路径>/console.html?page=org-detail&id=org-ys" 1440,390`
