# Design: hive-console-redesign（控制台产品化设计规格）

> 本文是**单一真源**的界面设计规格：IA、布局、状态、交互、材质、文案、与 Cloudflare 的
> 对齐关系，全部可被实现方与复核方直接消费。视觉事实来源＝现码（worktree `apps/web/src/**`）
> 与 E2E 截图（主仓 `.agents/reports/hive/**`）；方法论出处＝OJO
> `app-ui-ux-best-practices`（Convention Track）＋ memi `information-architecture`/
> `interaction-design`/`content-design`。证据分级：**现码/截图**＝一手，**Cloudflare 文档**＝
> 公开一手（附 URL），**判断**＝标注。

---

## 0. 产品模型（Product Model）——先定对象，再定界面

> 纪律（评审记分卡「产品模型约束」）：动手设计界面前，先回答对象/归属/生命周期/状态/
> 配置边界。hive 仓根当前**无** `PRODUCT_MODEL.md`；本节即其种子，实现阶段应提升为仓根文件。

### 0.1 层级（术语唯一信源＝主仓 `.agents/docs/PRODUCT-UNIVERSE.md`）

```
产品宇宙
└─ Hive（企业 SaaS 中枢／「公司」层，服务器为载体：域名/密钥/知识库/服务集合）
   ├─ 账户（Account）——登录主体
   │   ├─ 个人账号（kind=personal）——拥有子账号、域名、通道、令牌
   │   └─ 子账号（kind=sub, parentAccountId）——独立凭证；能力默认继承父；不可再嵌套
   └─ 能力（Capability）＝ 功能授权（capability 名 + 来源 + 有效期）；价格不入此层
```

### 0.2 对象模型门（Entity / Ownership / Lifecycle / State / 配置边界）

| 对象 | 归属 | 生命周期 | 状态 | 唯一真源页（canonical） |
|---|---|---|---|---|
| 账户 | 自身 | 创建→（禁用↔解禁）→（强改密） | `banned` / `mustChangePassword` / 初始密码有效期 | `/account`（我的）/ `/users`（全站列表，admin） |
| 子账号 | 父账号 | 开通→使用（不可嵌套、不可改用户名） | 同账户 | `/subaccounts`（作用域自适应） |
| 能力授权 | 账户 | 授予→回收／过期 | 生效中 / 已过期 / 继承 | `/capabilities`（admin 分配）/ `/account`（我的，只读） |
| 域名 | 账户 | 申请→生效→释放→冷却期 | `active` / `released`(+`cooldownUntil`) | `/domains`（作用域自适应） |
| 通道 | 账户 | 创建→生效→（到期／吊销） | `active` / `revoked` / `expired` | `/tunnels`（作用域自适应） |
| TURN 凭证 | 账户（瞬时） | 领取→TTL 到期 | 有效 / 已过期（配额内） | `/webrtc`（仅「我的」，无全站视图） |
| 邀请码 | 签发管理员 | 创建→核销→（用尽／过期／吊销） | `active`/`exhausted`/`expired`/`revoked` | `/invites`（admin） |
| 注册策略 | 部署（全局单例） | 读→改 | `open`/`invite`/`closed` + TTL | `/settings`（admin） |
| 审计事件 | 系统（不可改） | 追加写 | 只读、不可删 | `/audit`（作用域自适应） |
| API 令牌 | 账户 | 创建→使用→吊销／过期 | `active` / `revoked` / `expired` | `/tokens`（作用域自适应） |

### 0.3 关键裁决（One Concept → One Canonical Location）

- **作用域是一个维度，不是一套页面**。域名/通道/子账号/令牌/审计各设**一个** canonical 页；
  页面数据按顶栏「作用域切换器」取值（`我的资产` vs `全站`，后者仅 admin）。现状
  `/domains` 与 `/admin/domains` 双注册同一组件＝**结构性失败**，本 change 收敛为一页。
- **账户 vs 成员是两个对象**：`/account`（我这个人）与 `/users`（组织成员列表）是不同对象，
  各有真源页——不是同一概念的两个入口。
- **只有 admin 才出现的页**（账户管理/邀请码/能力/注册策略）**不是**独立壳，而是同一壳内
  在 `全站` 作用域下解锁的导航项。
- 旧 `/admin/*` 路径**保留 308 重定向**到新 canonical（快捷入口可留，但必须 converge）。

---

## 1. 视觉方向简报（OJO 赛道结论与基调刻度）

- **赛道＝Convention Track**（OJO `app-ui-ux-best-practices` §Step 0）：Hive 是 B 端中枢／
  开发者与运维者工具，产品价值在**效用**而非视觉体验；过度设计工具类比欠缺设计更糟。
  → 不自造设计语言；直接采用家族既定材质基座 + 业已成型的控制台信息架构范式（Cloudflare）。
- **材质隐喻＝Solid Glass**（家族锁定，非自选）：厚烟灰玻璃片，**光在边上**（顶缘 rim /
  一圈发丝线 / 底下收拢的影），**不做面上渐变**；深度＝厚度（panel < card < popover）；
  **一种状态**（悬停/选中/展开同一小块清玻璃）。出处：vendor 头注释
  （`fde2e-bu-v1/apps/extension/src/ui/vendor/solid-glass.css` 行 1-31）。
- **基调五刻度**（每条附证据，OJO §Style Register Derivation）：

  | 刻度 | 取值 | 证据 |
  |---|---|---|
  | Energy | quiet | 运维控制台，饱和度预算极低；品牌 teal 仅 8–12% 面积 |
  | Finish | polished | 家族材质是精密玻璃件；对齐/CJK 字重必须干净 |
  | Density | dense | 「工作台」档：表格 + 工具条 + 分区卡片，信息密度高但阅读序明确 |
  | Weight | heavy | solid-glass 厚片＝重量感；暗色底 + 实感面板 |
  | Seriousness | solemn | 危险操作、审计、密钥＝严肃语域；圆角克制（`--radius` 单源） |

- **反 AI 味红线**（OJO `references/anti-patterns.md`，评审一票否决）：禁紫/紫蓝暗底、
  禁霓虹辉光描边、禁彩色渐变按钮、禁「科幻仪表盘」；暗底必须**派生自 vendor 的中性烟灰**
  （hue 265 微冷，非紫）。solid-glass 的 `--panel/--card/--popover` 已满足——**任何**偏离
  vendor 材质的手绘玻璃（自定义 blur/rim/glow）一律禁止。

---

## 2. 信息架构（IA）

### 2.1 全局壳层（Global Shell）

一套 shadcn 官方 `sidebar` 家族壳（收编范式＝现 `admin-layout.tsx` + `admin-sidebar.tsx`，
扩为全站）：

```
┌──────────────┬──────────────────────────────────────────────────────────────┐
│ SidebarHeader│ Topbar:                                                        │
│  BrandMark   │  [SidebarTrigger] [作用域: 我的资产 ▾]  …  [⌘K 命令] [🔔] [◐] [Avatar▾] │
│  「FDE2E Hive」│                                                              │
│──────────────┼──────────────────────────────────────────────────────────────┤
│ SidebarGroup │ Breadcrumb: 平台 / 域名                                       │
│  总览         │                                                              │
│  域名         │  Page header: 标题 + 一句话说明 + 主操作（右上）              │
│  通道         │  ─────────────────────────────────────────────────────────  │
│  WebRTC       │  内容区（分区卡片 / 表格 / 表单）                             │
│──────────────│                                                              │
│ SidebarGroup │                                                              │
│  子账号       │                                                              │
│  API 令牌     │                                                              │
│  审计日志     │                                                              │
│  我的账户     │                                                              │
│──────────────│                                                              │
│ SidebarGroup │                                                              │
│  （admin）管理 │                                                              │
│  账户/邀请码/ │                                                              │
│  能力/注册策略│                                                              │
│──────────────│                                                              │
│ SidebarFooter│                                                              │
│  NavUser     │                                                              │
└──────────────┴──────────────────────────────────────────────────────────────┘
```

- **组件映射（shadcn 官方件，禁手写）**：`Sidebar*`/`SidebarProvider`/`SidebarRail`/
  `SidebarTrigger`、`Breadcrumb*`、`DropdownMenu*`、`Command*`（命令面板）、`Popover`、
  `Avatar`、`Separator`、`Sheet`（移动端侧栏，由 `useIsMobile` 驱动）、`Tooltip`。
- **材质映射**：侧栏／顶栏＝solid-glass「最薄的板」（`.glass-panel` 语义，
  `--panel`）；内容卡片＝`bg-card`（vendor 自动上材质）；浮层/菜单/对话框＝`bg-popover`
  （最厚）。**不需要**为任何组件写材质 class——用 `bg-card`/`bg-popover`/`bg-sidebar` 即得
  材质（vendor 规则写在色 token 上）。
- **作用域切换器语义**：
  - `我的资产`：所有登录用户可见；数据＝本人拥有的对象。
  - `全站`：仅 admin；数据＝全库（后端 `all=true` 或 admin 端点）。切换器在顶栏，
    **切换不换页**——同一 canonical 页换数据作用域（避免「换作用域=换页面」的认知断层）。
  - 非 admin 不渲染切换器（或仅显示静态「我的资产」标签 + 说明）。
- **通知中心**（`Popover` + `Badge`）：系统事件（域名 fail-closed 回滚、初始密码到期、
  配额告警）的收件箱；语义分级见 §3.6。
- **命令面板**（`Command` dialog，⌘K / Ctrl+K）：跳页 + 全局动作（开账号、创建通道、申请
  域名、复制当前身份）。**标记为可选**（见 §8 开放问题）——建议纳入，但可延后一轮。

### 2.2 路由表（canonical，扁平化）

| 路径 | 页面 | 作用域 | 可见性 | 数据端点（现状/新增） |
|---|---|---|---|---|
| `/` | 总览 Dashboard | 我的/全站 | 所有 | 聚合现有 GET（`/api/auth/me` + 各列表 total） |
| `/domains` | 域名 | 我的/全站 | 所有 | `GET /api/domains`（`all=true` 为全站） |
| `/tunnels` | 通道 | 我的/全站 | 所有 | `GET /api/tunnels`（`all=true` 为全站） |
| `/webrtc` | WebRTC / TURN 凭证 | 仅我的 | 所有 | `GET /api/webrtc/ice` |
| `/subaccounts` | 子账号 | 我的/全站 | 非 sub 账号 | `GET /api/accounts/sub` |
| `/tokens` | API 令牌 | 我的/全站 | 所有 | **新增** `GET/POST/DELETE /api/tokens`（spec: api-tokens） |
| `/audit` | 审计日志 | 我的/全站 | 所有 | **新增** `GET /api/audit`（spec: audit-log） |
| `/account` | 我的账户 | 仅我的 | 所有 | `GET /api/auth/me`、`POST /api/auth/password` |
| `/users` | 账户管理 | 仅全站 | admin | `GET /api/admin/accounts` 等 |
| `/invites` | 邀请码 | 仅全站 | admin | `GET/POST /api/admin/invites` |
| `/capabilities` | 能力分配 | 仅全站 | admin | `GET/PUT/POST/DELETE /api/admin/accounts/:id/capabilities` |
| `/settings` | 注册策略 | 仅全站 | admin | `GET/PUT /api/admin/settings/auth` |
| `/login` `/register` `/change-password` | 公共/强改密 | — | 匿名/持初始密码 | 既有 |

- **迁移**：`/admin` → `/users`；`/admin/accounts` → `/users`；`/admin/invites` → `/invites`；
  `/admin/capabilities` → `/capabilities`；`/admin/settings` → `/settings`；
  `/admin/domains` → `/domains`（作用域=全站）；`/admin/subaccounts` → `/subaccounts`。
  全部 308 重定向，保留旧链可达。
- **懒加载**：非首屏页继续 `React.lazy` 分包（沿用 `router.tsx` 策略）。

### 2.3 每页布局规格 + 状态矩阵

> 通用页面骨架（所有页）：`PageHeader`（标题 + 一句话说明 + 右上主操作/次操作）→
> `Toolbar`（筛选/搜索/视图控制）→ 内容区 → `Pagination`（列表页）。
> 状态矩阵五态固定：**加载**（骨架，形状=内容布局）/ **空**（Empty + 引导动作）/
> **错误**（Alert destructive + 重试 + 错误码人话）/ **权限不足**（Empty + 说明 + 归位动作）/
> **成功反馈**（行内或 Toast，回执指向下一步）。

| 页 | 分区 | shadcn 官方件 | 材质类 | 状态要点 |
|---|---|---|---|---|
| **总览 `/`** | ①身份条（账户/角色/作用域）②指标卡组（域名 N / 通道 N / 子账号 N / 令牌 N）③配额与用量（TURN 日额度、通道上限、子账号上限）④最近活动（审计最近 5 条）⑤快捷动作（申请域名/创建通道/开子账号） | `Card`×N、`Badge`、`Progress`、`Item`、`Button` | 卡片=`bg-card`；指标数字用 `tabular-nums` | 指标卡各自骨架；空=「还没有域名」+引导；用量口径写「24h 滚动」 |
| **域名 `/domains`** | ①工具条（状态筛选、刷新）②表格（域名/所有者[全站]/服务/目标/状态/时间/操作）③分页 | `Table*`、`Badge`、`DropdownMenu`（行操作）、`Select`、`Pagination`、`Empty`、`AlertDialog` | 表格容器=圆角边框；行悬停=`--row-hover` | 空/搜索无果/错误三态区分；释放=type-to-confirm（§3.1） |
| **通道 `/tunnels`** | ①工具条②表格（域名/所有者[全站]/服务/本地目标/状态/有效期/操作）③一次性 frpc 配置对话框 | 同上 + `Dialog`、`Textarea`（配置，`font-mono`）、`Alert`（令牌仅一次） | 配置块=`bg-muted` 分区 | 创建配额错误就地呈现；吊销=type-to-confirm |
| **WebRTC `/webrtc`** | ①凭证卡（状态/倒计时/到期）②配额（日额度 + 并发）③iceServers（JSON，可复制）④使用说明与安全边界 | `Card`、`Badge`、`Progress`、`Textarea`、`Alert`、`Empty` | 卡片=`bg-card` | 过期态显著（Badge destructive + 重新获取）；配额/封禁错误分型（沿用现 `IssueErrorAlert` 语义但用语表归一） |
| **子账号 `/subaccounts`** | ①工具条（搜索）②表格（子账号/父账号/注册方式/状态/时间/操作）③开通对话框（一次性初始密码） | `Table*`、`InputGroup`（搜索）、`Dialog`、`Field*` | 同列表页 | sub 账号访问=权限不足态（非 bare Alert，用 Empty + 归位）；上限提示 |
| **API 令牌 `/tokens`** | ①工具条（搜索/状态筛选）②表格（名称/前缀/作用域/创建/最近使用/到期/操作）③创建对话框（名称+能力作用域+过期）→ 一次性明文 ④吊销=type-to-confirm | `Table*`、`Dialog`、`InputGroup`（一次性明文+复制）、`Select`、`Alert`（仅一次） | 明文区=`bg-muted` | 无明文回显（列表只显示前缀）；空态引导「创建第一枚令牌」 |
| **审计日志 `/audit`** | ①工具条（动作类型筛选、时间范围、actor[全站]）②只读表格（时间/actor/动作/对象/结果）③游标分页（「加载更多」） | `Table*`、`Select`、`Badge`（结果） 、`ScrollArea` | 表格容器同列表 | 只读（无行操作）；空/错误；敏感字段永不渲染（§7） |
| **我的账户 `/account`** | ①身份卡（用户名/显示名/邮箱/类型/父账号/角色/注册方式/创建时间）②安全（改密、会话说明）③能力（只读清单，含继承标记）④危险区（登出） | `Card`、`Item`、`Badge`、`Button`、`Alert` | 卡片=`bg-card` | 初始密码到期横幅（warning 语义）；无开发者口吻（去「占位/后续版本」） |
| **账户管理 `/users`** | ①工具条（搜索/列显隐）②表格（账户/状态/注册方式/能力/时间/操作）③分页④对话框组（开账号/重置密码/禁用） | `Table*`（TanStack Table 9）、`DropdownMenu`、`Dialog`、`AlertDialog` | 同列表页 | 行操作=一个「⋯」菜单；禁用/重置=分级确认（§3.1） |
| **邀请码 `/invites`** | ①工具条②表格（邀请码/状态/使用/过期/备注/预置能力/操作）③创建对话框④吊销确认 | `Table*`、`Dialog`、`AlertDialog`、`Badge` | 同列表页 | 状态四态 Badge；创建后一次性邀请码 + 复制 |
| **能力分配 `/capabilities`** | ①选择账户（搜索 + Select）②能力清单（只读，含过期）③有效能力（can 语义）④整套保存（勾选 = 全集）⑤授予单项 | `Card`、`Item`、`Checkbox`、`Select`、`Field*`、`AlertDialog` | 卡片=`bg-card` | 加载失败禁用整套保存（防误清空，沿用现纪律）；回收=AlertDialog |
| **注册策略 `/settings`** | ①注册模式（RadioGroup 三档 + 说明）②初始密码有效期（Input number）③保存/还原 | `Card`、`RadioGroup`、`Field*`、`Button` | 卡片=`bg-card` | dirty 追踪；保存成功 Toast；范围校验就地提示 |

---

## 3. 交互规格

### 3.1 危险操作确认形态（分级规则）

**规则**（`interaction-design`：「Require confirmation only when consequence and reversibility
justify it」＋ Cloudflare 惯例：不可逆操作 require 键入资源名）：

| 操作 | 可逆性 | 形态 | 具体要求 |
|---|---|---|---|
| 禁用账号 | 可逆（解禁） | `AlertDialog` + 原因必填 | 文案含影响面（「立即吊销全部会话，被禁用账号无法登录」）；确认钮 destructive |
| 解禁账号 | 可逆 | 直接执行 + Toast | 无需确认 |
| 重置初始密码 | 半可逆（吊销全部会话） | `AlertDialog` + **type-to-confirm 用户名** | 输入目标用户名方可启用确认钮；一次性密码只显示一次 |
| 吊销通道 | 不可逆 | `AlertDialog` + **type-to-confirm 子域标签** | 说明「网关路由立即 404、拒绝后续 frpc 登录、请同时停止本机 frpc」 |
| 释放域名 | 不可逆 + 冷却 | `AlertDialog` + **type-to-confirm 域名标签** | 说明冷却天数与「期间任何人不可申请」 |
| 吊销邀请码 | 不可逆（已核销不受影响） | `AlertDialog` | 一句话 + 影响面 |
| 回收能力 | 可逆（重授即可） | `AlertDialog` | 一句话 |
| 吊销 API 令牌 | 不可逆 | `AlertDialog` + **type-to-confirm 令牌名** | 说明「使用该令牌的请求立即 401」 |
| 退出登录 | 可逆 | 直接执行 | 无确认 |

**type-to-confirm 组件规格**（合成官方件，非新造）：`AlertDialog` + `Field`（`Input`），
`Input` 值 === 资源标识（大小写敏感、去的态）时确认钮 `disabled=false`；
标识展示为 `font-mono` 并配「复制」；确认钮文案 = 动词 + 对象（如「吊销通道」「释放域名」），
禁用 OJO 禁语「OK/确定/提交」。

### 3.2 表格行为（列表统一契约）

- **排序**：服务端支持则走查询参数；不支持则**不做**表头排序（禁止客户端假排序）。
  默认按 `createdAt` 倒序（现值即如此）。
- **筛选**：状态维度用 `Select`（全部/各状态）；搜索用 `InputGroup`（用途 `SearchIcon`），
  防抖 400ms（沿用 `useDebouncedValue`），关键词回写 URL（可分享/可回退）。
- **分页**：服务端分页（`page`/`pageSize`）；页脚左=范围计数、右=每页大小 + 页导航
  （≤lg 隐藏「首页/末页」）；审计日志用**游标分页**（「加载更多」），因其为只读事件流。
- **行操作**：**一个** `DropdownMenu`（`⋯`）承载该行全部动作（现域/通道页把「吊销/释放」
  直出为按钮、管理页用下拉——**统一为下拉**，密度更稳、移动端更友好）。
  危险项在菜单内用 destructive 样式。
- **批量**：**本 change 不做**（后端无批量端点）。在 design/UI 中**不渲染**任何批量控件
  （不造假批量）。列为 future（见 §8）。
- **空/加载/错误**：骨架行数=内容高度（避免跳动）；空态区分「无数据」与「筛选无果」；
  错误态 `Alert` + 重试，**不出现无限骨架**。

### 3.3 表单校验与错误呈现

- 校验用 `zod`（家族既有）＋ 官方 `Field*` 族（`FieldLabel/FieldDescription/FieldError`）。
- **字段级**：`aria-invalid` + `FieldError` 紧贴字段；服务端字段错误（如 `E_USERNAME_TAKEN`）
  回填到对应字段，不落通用 `Alert`。
- **服务端错误映射**（既有 `ApiError`：`code` 机器可读 + `message` 中文人话）：
  字段类归字段、限流类（`E_RATE_LIMITED`/`Retry-After`）带等待时长、配额类就地说明上限、
  其余落页面级 `Alert`。错误呈现遵循「何因/何改」三段式（`content-design` §错误恢复）。
- 提交中：按钮 `disabled` + `Spinner`；**重复提交安全**（后端幂等或前端禁用）。

### 3.4 键盘可达与 focus 管理

- **Skip link**：`跳到主要内容`（首 Tab 直达 `<main>`）。
- **命令面板**：⌘K/Ctrl+K 打开（若纳入）；`Esc` 关闭；`Command` 官方件自带键盘导航。
- **对话框/浮层**：官方 `Dialog/AlertDialog/DropdownMenu/Popover` 自带 focus trap 与
  `Esc`（base-ui 栈保证「后开先关」）；关闭后焦点**归还触发元素**。
- **表格**：行内链接/按钮可 Tab 到达；`⋯` 菜单支持方向键（官方件）；粘性操作列在键盘
  聚焦时保持可见（避免「focus 到不可见元素」）。
- **可见焦点环**：solid-glass `--ring`（家族同源），`focus-visible` 全局统一；
  **禁止** `outline: none` 无替代。`aria-live`（`sonner` Toaster）播报成功/错误回执。
- **图标按钮**：一律 `aria-label`（现 `aria-label="复制 …"` 已是好例，全面化）。
- **对比度**：正文 AA（≥4.5:1）；solid-glass 的 teal 深档（`brand-700` 等）承担亮色正文，
  暗色用浅档（家族已验证账，见 omni `app.css` 对比度账）。

### 3.5 390 移动断点布局

- **壳**：`Sidebar` collapsed 在 `< md` 落 `Sheet` 抽屉（官方 `useIsMobile` + `Sheet`），
  顶栏留 `SidebarTrigger` + 作用域切换器（窄屏可折成图标 + 弹层）。
- **表格**：沿用并**系统化**现策略——受控横向滚动 + 「操作」列常驻右侧（不透明底 +
  左缘渐隐提示「更多列」）+ `< md` 一行提示「左右滑动查看全部列」；`min-w` 稳定三态列宽；
  页面级不横溢。**优先**：390 下把列表切为**卡片列表**（每条一张卡，主字段 + 状态 + `⋯`）——
  比横滚更可读；横滚为退化方案（见 §8 开放问题取舍）。
- **PageHeader**：主操作在窄屏下移到底部满宽（可达性，`anti-patterns.md`「thumb-reach」）。
- **触控目标** ≥44px（官方件默认尺寸满足；自查而非手改几何）。

---

## 4. 材质与视觉（solid-glass 收编方案）

### 4.1 收编步骤（实现阶段执行；此处为规格）

1. **vendor 落位（字节级快照，零手改）**：`apps/web/vendor/solid-glass.css` 取
   `fde2e-bu-v1/apps/extension/src/ui/vendor/solid-glass.css`（sha256
   `c3c9e4e739f2b3f991d2412c07970f53df4a54f9d416ec3e8e1c0d5261e84bc3`，55827B，
   上游 `deeplethe/solid-glass` @ `6e8903e494a15491ceda38afafea5056c95a74d44`）；
   同目录落 `LICENSE.solid-glass`（MIT）与 `PROVENANCE.solid-glass.md`（改路径口径）。
   ⚠ **快照源＝BU vendor**（洁净上游），**不**取 omni 的 `solid-glass.css`（omni 版＝
   vendor + 13 行本仓扩展，见 `diff`），以保证「vendor＝上游原件、零手改」。
2. **导入顺序**（vendor 头注释要求，`index.css` 改为）：
   `@import "tailwindcss"` → `tw-animate-css` → `shadcn/tailwind.css` →
   `./vendor/solid-glass.css` → `./glass.css`。**删除**现 `index.css` 里 shadcn init 写入的
   `:root/.dark` 色彩变量（vendor 取代它们）；保留 `@theme inline` 的语义色别名（vendor 已给）。
3. **适配层 `apps/web/src/glass.css`（本仓自写，唯一允许的自定义处）**：
   - CJK 字体栈覆写（`--font-sans` 补 `PingFang SC/Hiragino Sans GB/Microsoft YaHei UI`；
     等宽补 `Cascadia Code/Consolas`）——沿用 omni 收窄层做法；
   - 品牌 **teal 阶** `--color-brand-50..900`（值照 omni `app.css`，锚点
     `--brand` = vendor 同值 `oklch(0.78 0.13 166)`）；
   - 语义族 `--color-danger/success/warning-*`（值照 omni，正文档下移深档保 AA）；
   - **层叠阶** `--layer-backdrop/float/veil/dialog/toast`（20/30/40/50/60）；
   - `--row-hover` 合成色（粘性列用，现 `index.css` 已有，迁入）；
   - **性能收窄**：长列表/网格卡片**不加** `backdrop-filter`（只有浮层/栏/抽屉/Toast/导航
     才模糊）——原始主题给所有 `bg-card` 上 `blur(26px)`，本仓按「性能敏感列表慎用」收窄
     （与 BU/omni 同纪律）。
   - **红线**：BU 侧的「透明窗禁外溢 shadow」是**桌面扩展窗**约束，**不适用于 web**；
     web 侧红线只有一条——**全站材质只出自 vendor**，`glass.css` 不得自造 blur/rim/glow。
4. **brand 与 token 归属**：`--primary`＝vendor 墨面（**不改**，主钮走 vendor `bg-primary`
   材质规则）；teal 只作强调锚（BrandMark/选中/焦点环/图标/链接/进度）。
5. **HTML 元信息**：`index.html` 补 `favicon.svg`（BrandMark 同构几何，单色可辨识）、
   `theme-color`（亮/暗各一，与 body 底同源）、`<html lang="zh-CN">`（已有）。
6. **默认主题＝dark**（solid-glass「Dark is the material as designed」）：`ThemeProvider`
   `defaultTheme="dark"`；亮色＝「日光」变体，仍可切换。

### 4.2 令牌单源与 lint 硬门

- 圆角/间距/字号/阴影/动效一律走令牌（`--radius-*`、`spacing` 刻度、`--font-*`、层级）；
  **禁**硬编码色/原始调色板类/裸 arbitrary 值/`!important`/inline style/双层 Card/
  手写仿制官方件——即根 `vite.config.ts` 的 10 条 `agent-ui/*` 规则。
- 验收：根 `pnpm lint --deny-warnings` **0 违规**；新页面**不得**用
  `oxlint-disable`/`eslint-disable` 绕（`require-disable-reason` 亦为 error；若确需 disable
  必须写 `-- 原因`，但本 change 目标是不需要 disable）。
- 图标＝**lucide 单色**（家族锁定；现码已用）。禁 emoji、禁彩/渐变图标、禁多图标库混用。
- `**/vendor/**` 已在 lint ignore 内（根 `vite.config.ts` ignorePatterns）→ 快照零 lint 负担。

### 4.3 动效

- 仅**有意义**的动效（`motion-system` Purpose Test）：按钮按压 `active:scale-[0.98]`、
  浮层入场/退场、行悬停；统一时长/缓动（`ease-out` 入场、`ease-in` 退场，±20% 内）。
- 尊重 `prefers-reduced-motion`（全局降级为即时）。禁「什么都动」「随机时长」。

---

## 5. 文案语汇（产品级措辞表，禁开发者口吻）

**术语定则**（`content-design` §terminology）：一个概念一个首选词，全局一致。

| 概念 | 首选词 | 禁用/待替换 |
|---|---|---|
| 账户 | 账户 / 用户 | 账号、user |
| 子账号 | 子账号 | sub、子账户 |
| 能力 | 能力 | capability（裸 slug）、权限、功能 |
| 域名 | 域名 | site、fqdn（面向用户处） |
| 通道 | 通道 | tunnel、proxy |
| API 令牌 | API 令牌 | token、密钥（密钥另有含义） |
| 审计日志 | 审计日志 | 日志、audit |
| 禁用/解禁 | 禁用 / 解禁 | 封禁、ban |
| 释放（域名） | 释放 | 删除、remove |
| 吊销（通道/令牌/邀请码） | 吊销 | 删除、revoke |

**按钮（动词 + 对象，OJO 禁语）**：

| 场景 | 现在 | 改为 |
|---|---|---|
| 开账号 | 开账号 | 创建账户 |
| 重置密码 | 重置初始密码 | 重置密码（副文案说明会吊销会话） |
| 释放域名 | 释放 | 释放域名 |
| 吊销通道 | 吊销 | 吊销通道 |
| 打开菜单 | （图标） | `⋯` + `aria-label="更多操作"` |
| 确认类 | 确认禁用/确认吊销 | 禁用账户 / 吊销通道（动词+对象） |

**空态（承认 + 价值 + 动作，禁「No data/Nothing here yet」）**：

| 页 | 文案骨架 |
|---|---|
| 域名空 | 「还没有域名」+「申请一个 `*.site.fde2e.com` 域名，把本机服务接上公网。」+「申请域名」 |
| 通道空 | 「还没有通道」+「创建通道后复制 frpc 配置即可接入。」+「创建通道」 |
| 令牌空 | 「还没有 API 令牌」+「令牌用于脚本/CI 免登录调用 Hive API。」+「创建令牌」 |
| 审计空 | 「暂无审计记录」+「账户、域名、通道等关键操作会记录在这里。」 |
| 搜索无果 | 「没有匹配的 X」+「换个关键词，或清除筛选。」 |

**错误（何因/何改，禁「Something went wrong」）**：

| 情形 | 文案 |
|---|---|
| 加载失败 | 「{资源}暂时无法加载」+ 错误人话 + 「重试」 |
| 权限不足 | 「需要管理员权限」+「当前账号没有访问该页面的权限。」+「返回总览」 |
| 限流 | 「请求过于频繁」+「请 {N 秒/分钟} 后再试」 |
| 配额 | 「已达上限」+「{上限口径，如：24 小时内最多创建 N 条}」+ 何时重置 |
| 强改密 | 「请先修改初始密码」+ 到期时间 + 「去修改密码」 |

**帮助/信任时刻**（`content-design` §trust）：
- 一次性明文（初始密码/令牌/邀请码/frpc）：统一「**仅显示一次**；关闭后无法再次查看，
  请复制并通过安全渠道保存。」+ 复制钮 + `Alert`（warning 语义）。
- 不可逆操作：前置说明「影响面 + 不可撤销 + 后续怎么办」。
- WebRTC：明确「凭证只存本页内存、不写入浏览器存储；Hive 不保存/不转发你的 TURN 密码」。

**现状待清除的开发者口吻**（现码证据）：
- `account-page.tsx:183` 邮箱徽章「占位」→ 邮箱是真实字段，移除占位徽章（或改真实值）。
- 子账号卡「将在后续版本开放」→ 该功能已上线，改为可用文案（现码已迭代，见 S13 截图）。
- `createdVia` 英文枚举（`account-page.tsx:199-205`、`subaccounts-page.tsx:219`）→ 统一走
  中文映射表（`open→开放注册 / invite→邀请注册 / internal→管理员代开`）。
- 能力名以裸 slug 展示 → 保留 slug（技术标识）但**补一句用户可理解的说明**或归类。
- 页面副标题里的 `共 N 条（全站视图）` 裸计数 → 改为有意义的摘要 + 计数靠右弱化。

---

## 6. 与 Cloudflare 的对齐点 / 刻意差异（附出处）

> 标杆＝Cloudflare Dashboard（dash.cloudflare.com）／wrangler 的产品化经验。以下每条标注
> **对齐**或**刻意差异**，并给公开出处（证据等级：公开一手文档）。

**对齐（采用）**：

1. **作用域/资源选择器 + 扁平导航**：Cloudflare 把「用户域 vs 账户域」分开（用户令牌在
   *My Profile > API Tokens*，账户令牌在 *Manage Account > API Tokens*），并在需要时
   「选择域」进入域级页面。→ hive 对齐为**顶栏作用域切换器**（我的资产/全站）+**扁平侧栏**
   （不设 `/admin` 独立壳）。
   出处：[Create API token](https://developers.cloudflare.com/fundamentals/api/get-started/create-token/)
2. **资源详情页分区共享同一上下文**：Cloudflare 域级 Analytics 的 tab（Traffic/Performance/
   Security/Cache/Origin/DNS/Visitors）**共享一个时间范围与一套筛选**。→ hive 资源页分区
   （概览/设置/日志）共享同一上下文（如审计页筛选、域名的状态筛选跨分区一致）。
   出处：[Zone Analytics](https://developers.cloudflare.com/analytics/account-and-zone-analytics/zone-analytics/)
3. **用量与配额可视化 + 明确口径**：Cloudflare 用时间范围下拉 + 面积/折线/地图/表格，
   并给出术语定义（如 *Requests* = an HTTP request；*Data Transfer* = total HTTP data
   transferred in responses）。→ hive 配额（TURN 日额度、通道上限、子账号上限）用
   `Progress` + **口径明确**（「24 小时滚动」「上限 N」），不写含糊百分比。
   出处：同上（Zone Analytics）
4. **通知/告警语义分层 + 历史**：Cloudflare 把告警放在 *Observability > Alerts*，分
   **Monitors**（用户定义）与 **Platform Notifications**（平台预置），投递 Email/Webhook/
   PagerDuty，并保留 **Alert history**。→ hive 通知中心（🔔）+ 横幅分层：**系统横幅**（影响面，
   如 fail-closed 回滚）> **页面级 Alert** > **行内校验** > **Toast 回执**；与事件历史对应
   `/audit`。
   出处：[Notifications](https://developers.cloudflare.com/notifications/)
5. **API 令牌页形态**：Cloudflare 令牌 = 名称（why/how）+ 作用域策略（policy type ∈
   Account/User/Zone）+ 资源规则 + 权限（Read/Edit）+ 可选过期 + IP 过滤；secret
   **只显示一次**、新令牌带可辨识前缀（`cfut_`）、页内给 `verify` 自测命令。→ hive API 令牌页
   照此形态（名称 + 能力作用域 + 过期 + 仅一次明文 + 前缀 + 自测），secret 前缀式可辨识。
   出处：[Create API token](https://developers.cloudflare.com/fundamentals/api/get-started/create-token/)

**刻意差异（不照搬）**：

6. **无多账户概念**：Cloudflare 是「一个用户 → 多账户 → 多域」；hive 是「一个部署 → 账户树
   （个人 → 子账号）」。故 hive 的切换器是**作用域**（我的/全站）而非**账户选择器**——
   不引入「多租户账户切换」，避免造出不存在的对象。判据：hive 无「成员/多组织」模型（见
   `openspec/specs/accounts`，仅个人/子账号）。
7. **不做批量操作**：Cloudflare 表格有批量选择与 batch 变更；hive 后端**无**批量端点，
   本 change **不渲染假批量**（见 §3.2）。列为 future（需后端先行）。
8. **不做危险操作「键入域名」的默认强摩擦之外的花样**：Cloudflare 的 zone 删除要求键入域名
   （不可撤销）；hive 采纳但**按后果分级**（§3.1），可逆操作不施加 type-to-confirm，避免
   把日常操作变成仪式。
   （Cloudflare 该交互为公开产品行为观察；官方支持文档措辞随版本变化，故仅作惯例引用。）

---

## 7. 迁移、既有 spec 收编与安全边界

- **既有 UI Requirement 归属**：`openspec/specs/tunnel-ui`（通道管理页/视觉与响应式基线）、
  `openspec/specs/webrtc-turn-selfservice`（「我的 WebRTC」页面）与 `openspec/specs/accounts`
  （管理面最小能力）中的 **UI 表述**由本 change 的 `console-ux` 归一；实现阶段以
  MODIFIED Requirements 落到对应归档 spec（本 change 不直接改 archived change）。
- **后端契约**：`audit-log`（读面，基于既有审计写入）与 `api-tokens`（全新能力）以本 change
  的 delta 定义；既有前端契约（`apps/web/src/lib/api.ts`）不得因 UI 重做而变语义。
- **安全边界（不可妥协）**：审计读面**永不**返回 cookie/authorization/令牌明文/密码；
  API 令牌**只存哈希**、明文**仅创建响应出现一次**、列表只回显前缀；令牌鉴权与能力校验
  在服务端，前端只负责呈现。
- **价格纪律**：能力/令牌页**只做计量与作用域**，价格与套餐永不出现（`openspec/config.yaml`）。

---

## 8. 开放问题（需 Owner / 主线程裁量）

1. **命令面板（⌘K）是否纳入首轮**？（建议：纳入，但排在 G1 末尾，可独立回退。）
2. **390 列表形态**：卡片列表（推荐，可读性高）vs 横滚表格（保留现策略、实现省）。
   建议按页定：账户/用户类卡片列表，域/通道此类宽表横滚 + 粘性列。
3. **`/users` 命名**：Cloudflare 叫 Members；hive 现叫「账户管理」。是否改叫「成员」？
   建议保留「账户管理」（与 `accounts` spec 术语一致）。
4. **API 令牌的作用域语义**：令牌能否带**能力子集**（如仅 `domain.*`）？涉及新后端授权模型，
   建议首版**只发全权令牌**（等同会话能力），能力细粒度列 future。
5. **审计保留期与可见性**：普通用户是否可见自己的审计记录（本 change 默认**可见自己的**）？
6. **升级既有 spec 的时机**：`tunnel-ui`/`webrtc-turn-selfservice` 的 UI Requirement 在实现
   阶段以 MODIFIED 落盘，还是另开一个「spec 归一」change？建议实现阶段随页面重做一并归。
