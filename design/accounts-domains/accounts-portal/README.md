# FDE2E 账号 — 设计原型（accounts.fde2e.com 用户端 + 认证页）

> 归属：`openspec/changes/hive-account-domains` 的设计物（**不写生产代码、不改 openspec、不提交**）。
> 产物：本目录 `portal.html`（自包含单文件，file:// 可直接打开）+ `screens/` 截图证据 + 本 README。
> 原型内姓名、组织、应用、登录记录均为**演示数据**；品牌为 **FDE2E / FDE2E 账号**（登录是登录 FDE2E，不是登录 Hive；Hive 仅是内部管理端应用）。
> 所有颜色/材质/尺寸取自 solid-glass 语义令牌镜像；生产实现使用 shadcn 官方件 + `apps/web/src/glass.css` 与 `vendor/solid-glass.css` 的真实令牌，**不得复制本目录 CSS 到 `apps/web`**。
>
> **Owner 2026-12-29 反馈修订（本版）**：旧版「我的账号/已授权应用/应用中心/我的组织」多级分组与「主体类型/账号类型/human/role/能力 slug/撤销授权/组织授权/模板」等管理员思维已全部移除；本版改为**消费级白话 + 扁平一级导航**，参照 Google 账号、Microsoft 账户、Apple 账户、华为账号中心（`../references/`）。
> **Owner 2026-12-29 四点反馈修订**：① 没有工作邮箱就完全不显示（账号信息/登录与安全都不渲染工作邮箱卡片或空态文案）；② 登录与安全不再出现工作邮箱空卡；③ 关联的应用移除「全部 / 已使用 FDE2E 账号登录」tabs，只保留搜索 + 列表；④ 组织卡片简化为 名称/身份/成员进度/进入组织（正常状态无徽章、无「状态 正常」文字），创建组织改为「申请创建组织」→ 管理员审核（待审核可撤销、未通过显示原因并可重新申请，默认成员上限 5）；组织内文案去掉「席位/角色」管理词，改为「成员/权限/名额」。

## 1. 信息架构（IA）

```
accounts.fde2e.com（统一登录中心 + 用户端；所有人类账号都在这里登录）
├─ 未登录 · 认证页（不区分 realm，同一套表单与文案）
│   ├─ /login                    登录 FDE2E：用户名+密码 / 通行密钥（支持/不支持态）/ 注册入口（仅按公开注册策略）/ 忘记密码
│   │   └─ ?redirectTo=…         来自 Hive 跳转的登录页仍是「登录 FDE2E」，只附最小上下文「登录后返回 hive.fde2e.com」
│   ├─ /register?policy=…        注册：open（创建账号）| invite（使用邀请码注册）| closed（注册未开放）；不承诺工作邮箱
│   └─ /forgot-password          找回密码：工作邮箱验证码；「没有工作邮箱？联系管理员重置」进入三步管理员重置引导
└─ 已登录 · 用户端壳层（侧栏 288 + 顶栏 56 + 内容区 max 1144；无作用域切换器、无多级分组）
    ├─ 顶栏：品牌 FDE2E · 页面标题 · 搜索（命令搜索对话框）· 主题切换 · 账户菜单（账号信息 / 登录与安全 / 退出登录；admin 多「Hive 管理端」外链）
    ├─ 侧栏一级项（全部平级；移动 <768 转抽屉）
    │   ├─ 首页            账号概览：头像/名字/用户名 + 可打开的应用快捷（卡片整块可点）+ 常用入口（修改密码、通行密钥）
    │   ├─ 我的应用        只列当前账号可用的 FDE2E 应用（Chat / TokenAPI / 尝鲜应用…）；卡上只有状态（可用 / 尝鲜 / 停止服务）与「打开」；
    │   │                  未授权与内部专属应用不渲染卡片、无「联系管理员开通」；无能力 slug、无撤销授权；停止服务进只读状态页（返回）
    │   ├─ 账号信息        名字、用户名、姓名/联系邮箱/联系电话（可选）；工作邮箱仅 internal 有 mail.basic 时显示地址 + 打开 Webmail；
    │   │                  没有工作邮箱时整张卡片不渲染；不展示 realm / actor_kind / role
    │   ├─ 登录与安全      密码（状态卡：上次更新时间；点修改密码就地展开表单）、通行密钥（卡：列表/添加/重命名/删除/备份徽标/五态）、
    │   │                  登录设备（示意：列出设备 + 退出其它设备）、工作邮箱（仅确有工作邮箱时出现，否则整块隐藏）、访问令牌（仅 tokens:read 的内部员工）
    │   ├─ 关联的应用      使用 FDE2E 账号登录过的第三方应用（Google linked apps 风格）：搜索 +
    │   │                  列表（应用名、最近登录时间）+ 「移除关联」+ 确认；无分类 tabs；空态；无 OIDC/授权范围/scope 术语
    │   └─ 我的组织        仅组织成员或有创建申请时可见（无组织且无申请不显示导航项；演示可用身份切换查看）：组织卡片（名称、所有者/管理员/成员、成员进度、进入组织）；
    │                      「申请创建组织」→ 待审核（可撤销）/ 未通过（显示原因，可重新申请）
    │        ├─ 成员        成员列表、权限、邀请（邀请成员对话框）、移除；所有者锁定不可操作；成员已满提示；普通成员无查看/管理权限，呈现权限不足态（口径与 console-ux spec 一致）
    │        ├─ 邀请        邀请列表（待接受/已过期/已吊销/已使用）、新建邀请、吊销；普通成员呈现权限不足态、不渲染邀请列表
    │        ├─ 应用        组织已开通应用（打开），owner/admin 可把应用从组织移除；普通成员呈现权限不足态
    │        └─ 设置        更改名称、转让所有者（owner）、退出组织（非 owner）/ 解散组织（owner，需键入组织名称确认）；成员无管理权限时不显示管理操作
    └─ 五态总览（设计证据页）
```

- **登录不区分 realm**：认证页（登录/注册/找回）不读取演示栏的身份选择；同一登录表单，注册入口只按公开注册策略呈现（演示栏切换策略）。realm 只影响已登录页面。
- **个人/企业用白话，不用管理词**：个人→企业＝申请创建组织 → 管理员审核；审核通过后成为所有者，账号本身不变（不出现「账号类型」字段）。组织内只出现「所有者/管理员/成员」「成员」「权限」「名额」「应用」「邀请」。
- **路径对应**（实现时建议的 canonical 路径）：`/login`、`/register`、`/forgot-password`、`/`（首页）、`/apps`、`/apps/:key/stopped`、`/account/profile`、`/account/security`、`/account/linked-apps`、`/orgs`、`/orgs/:id`（members / invitations / apps / settings 四页签）。
- **组织可见性**：无组织且无创建申请时不渲染「我的组织」导航项；直接访问组织页时给出可读的空态（可申请创建组织）。有 pending/rejected 申请时显示导航项与申请卡片。内部员工没有组织，直接访问时给出「没有可查看的组织」。

## 2. 演示栏与深链

打开 `portal.html` 后，顶部演示栏（可折叠，390 默认收起）可切换：页面 / 身份（realm）/ 页面五态 / 主题 / 公开注册策略 / 通行密钥环境 / Chat 发布状态 / 通行密钥卡状态；也支持深链：

`?page=<id>&realm=<external|external-noorg|external-member|internal|internal-user>&state=<default|loading|empty|error|forbidden|success>&theme=<dark|light>&passkey=<supported|unsupported>&pk=<default|empty|error|loading|unsupported>&publish=<public_on|public_off>&policy=<open|invite|closed>&org=<id>&req=<pending|rejected>&search=<text>&pw=1&app=<key>&authbanner=<…>&dialog=<invite|remove-linked|delete-passkey|dissolve-org|rename-org|leave-org|remove-member|org-request|search>`

| # | 页面 `page=` | 类别 | 设计要点 |
|---|---|---|---|
| 1 | `login` | 认证 | 登录 FDE2E；用户名/密码、通行密钥登录、注册入口按公开策略、忘记密码 |
| 2 | `login-hive` | 认证 | 同一「登录 FDE2E」页；仅附最小上下文「登录后返回 hive.fde2e.com」；非 admin 登录后提示不能进入 Hive 管理端 |
| 3 | `login-pk-unsupported` | 认证 | 通行密钥按钮禁用 + 明确原因 |
| 4 | `forgot` | 认证 | 工作邮箱 → 验证码 → 新密码；「没有工作邮箱？联系管理员重置」入口 |
| 5 | `forgot-admin` | 认证 | 无工作邮箱：三步管理员重置引导 + 返回登录 |
| 6 | `register-open` | 注册 | 创建账号；用户名/密码/确认密码/条款；成功态 |
| 7 | `register-invite` | 注册 | 邀请码 + 用户名/密码；邀请码不可用错误态 |
| 8 | `register-closed` | 注册 | 注册未开放 + 返回登录 |
| 9 | `home` | 首页 | 头像/名字/用户名居中（Google 首页式）+ 我的应用快捷卡 + 常用入口（修改密码 / 通行密钥） |
| 10 | `apps` | 我的应用 | 可用应用卡：状态（可用 / 尝鲜 / 停止服务）与「打开」；未授权与内部应用不渲染；`publish=public_off` 时 Chat 转「停止服务 + 查看状态」 |
| 11 | `app-stopped` | 我的应用 | 停止服务只读状态页 + 返回我的应用 |
| 12 | `account-profile` | 账号信息 | 头像+名字+用户名；名字/用户名/可选联系信息表单；工作邮箱仅 internal 显示地址+打开 Webmail，没有工作邮箱时整张卡片不渲染（无空态文案） |
| 13 | `account-security` | 登录与安全 | 状态卡网格：通行密钥卡（列表/添加/重命名/删除确认/未备份徽标/空/加载/错误/不支持）、登录设备、密码（上次更新时间 + 修改密码就地表单）、工作邮箱（仅确有工作邮箱时渲染）、访问令牌（仅 tokens:read） |
| 14 | `linked` | 关联的应用 | 搜索 + 列表（应用名、最近登录时间）+ 移除关联确认；无分类 tabs；空态与无搜索结果态 |
| 15 | `orgs` | 我的组织 | 组织卡片（名称、身份、成员进度条、进入组织）+ 「申请创建组织」对话框；待审核卡（可撤销）、未通过卡（原因 + 可重新申请）；无组织空态 |
| 16 | `org-detail` | 我的组织 | 成员：成员表（桌面）/卡片（移动）、权限、待接受徽标、邀请成员、成员操作菜单（改权限/移除，仅所有者）、成员已满/权限门内联提示 |
| 17 | `org-invite` | 我的组织 | 邀请：列表 + 待接受/已过期/已吊销徽标、新建邀请、吊销；权限门 |
| 18 | `org-apps` | 我的组织 | 应用：组织已开通应用卡（打开），owner/admin 行菜单从组织移除；普通成员呈现权限不足态 |
| 19 | `org-settings` | 我的组织 | 设置：更改名称、转让所有者、退出组织 / 解散组织（所有者键入组织名确认）；成员无管理权限时不显示管理操作 |
| 20 | `states` | 设计证据 | 五态 + 停止服务六块总览 |

五态参数 `state=` 在每个已登录页生效：`loading`（同形骨架）/`empty`（带主操作）/`error`（人话 + 重试 + 技术详情折叠）/`forbidden`（权限不足就地说明 + 归位）/`success`（行内/Toast 回执）；认证页错误用 `state=error|forbidden` 与 `authbanner=`。

## 3. 遵循 UI 设计圣杯（`ui-doctrine.md` + `ui-copy.md`）

- **无 `.eyebrow`、无补零编号、无可见 ` · ` 分隔连词**；无页面副标题、卡片说明、字段说明段落（保留状态/错误/一次性提醒/确认文案）。
- **每视图 0–1 个实心主按钮**：首页/我的应用/账号信息/登录与安全/关联的应用/组织应用为 0 个（卡片动作用 outline）；组织列表只有「创建组织」、成员与席位只有「邀请成员」、邀请只有「新建邀请」；空/错/权限不足分支移除冲突页头主按钮。
- **徽章只用于异常**：停止服务、尝鲜、未备份、待接受、已过期、已吊销、已停用；角色、成员、席位、状态「可用」用普通文本。
- **输入框单标签**：所有字段只有 1 个 label（可选字段以「可选」后缀呈现，无重复 aria-label）；选中态不改字重。
- **无 emoji、无 Sparkles**：图标全部是 lucide 线性图标内联副本；演示栏图标改为 `shapes`。
- **无硬编码色、无手写仿制新件**：CSS 只复用并扩展原有 solid-glass 令牌镜像（新组件仅组合现有 `.card`/`.glass-control`/`.btn-*`/`.badge`/`.list-row`/`.tabs` 等）；无渐变、无外发光、无 backdrop-blur 新增。
- **删除测试**：页面上的每句可见文案均只承担标签/状态/动作/确认/错误；不写「从这里可以…」「说明」段落。
- **内部术语 grep 为零**：可见文案中 `realm` / `actor_kind` / `human` / `external` / `internal` / `slug` / `OIDC` 仅出现在演示栏控件选项、状态常量与脚本注释，不在用户可见页面（见 §5 自证）。

### 与 shadcn 官方件 / solid-glass 令牌映射

| 原型区域 | shadcn 官方件（36 白名单） | 业务组合块（26 白名单） |
|---|---|---|
| 壳层侧栏/顶栏 | `Sidebar`、`SidebarInset`、`SidebarTrigger`、`Separator`、`DropdownMenu`、`Command` | `AppSidebar`、`AccountMenu`（NavUser）、`CommandPalette`、`BrandMark` |
| 页头/搜索 | `Command`、`Dialog` | `PageHeader`、`CommandPalette` |
| 首页概览 | `Avatar`、`Card`、`Button` | `EmptyState` |
| 我的应用 | `Card`、`Badge`、`Button`、`Skeleton`、`Empty` | `StatusBadge`、`EmptyState`、`ErrorState` |
| 账号信息 | `Card`、`Field`、`Label`、`Input`、`Button`、`Avatar` | `ChangePasswordForm` 同族表单块 |
| 登录与安全 | `Card`、`Button`、`Badge`、`Item`/`ItemGroup`、`Input`、`AlertDialog`、`Empty`、`Skeleton`、`Spinner`、`Alert`、`Dialog` | `ConfirmDestructive`、`EmptyState`、`ErrorState` |
| 关联的应用 | `Input`、`Item`/`ItemGroup`、`Button`、`AlertDialog`、`Skeleton`、`Empty` | `EmptyState`、`ErrorState`、`ConfirmDestructive` |
| 我的组织 | `Tabs`、`Table`、`Card`、`Badge`、`Progress`、`DropdownMenu`、`Dialog`、`Input`、`Textarea`、`Select` | `ListPageLayout`、`MobileCardList`、`RowActions`、`ConfirmDestructive` |
| 认证页 | `Card`、`Field`、`Input`、`Label`、`Button`、`Alert`、`Checkbox` | `LoginForm`、`RegisterForm` |
| 五态与回执 | `Skeleton`、`Empty`、`Alert`、`Spinner`、`Sonner` | `EmptyState`、`ErrorState`、`ErrorBlock`、`TableSkeletonRows`/`MobileCardSkeleton` |
| 图标 | `lucide-react` 单色（原型内联 SVG 仅占位，无 emoji） | — |

| 原型变量/类 | 生产令牌 / 类（`glass.css` + `vendor/solid-glass.css`） | 用途 |
|---|---|---|
| `--background` / `--foreground` | 同名 | 页面底与正文 |
| `.glass-panel` / `--panel` | `.glass-panel` / `--panel` | 侧栏、顶栏、演示条（最薄） |
| `.card` / `--card` | `.bg-card` / `--card`（内容区 `data-glass="flat"`） | 内容卡与列表 |
| `.popover` / `--popover` | `.bg-popover` / `--popover` | 菜单、对话框、Toast（最厚） |
| `.glass-control` / `--glass-control` | `.glass-control` / `--glass-control` | 次按钮、图标块、头像底 |
| `.btn-primary` / `--primary-*` | `Button` 墨面 + `--primary-*` | 唯一主操作；teal 不作大色块 |
| `.btn-outline` / `.btn-danger` / `.btn-ghost` | `Button` `variant="outline"` / `destructive` / `ghost` | 次操作与破坏性确认 |
| `.input` / `--field`、`--field-rim`、`--field-edge` | 官方字段令牌 | 输入框；聚焦只改 `--focus-line` |
| `--focus-line` | `--focus-line` 全局单一焦点环 | `:focus-visible` |
| `--brand*` | `--color-brand-*` | 链接、品牌标记、弱底 |
| `--color-danger*/success*/warning*/info*` | 同名四族（soft/soft-foreground/line） | 状态三件套 |
| `--row-hover` / `--color-row-hover` | 同名 | 行悬停 |
| `--layer-*` | 五档 | 浮层层叠 |
| `--sidebar-width` / `--header-height` / `--container-page-wide` | 288 / 56 / 1144px | 壳层与内容栅格 |
| `--radius*` | `--radius` 0.875rem 等 | 圆角档 |
| 字体 | `--font-sans`（Geist → PingFang SC/YaHei UI）/ `--font-mono` | 中文系统 UI 栈；等宽仅机器文本 |
| `prefers-reduced-motion` | 同 | 过渡/动画降为 0.01ms |

- 暗色是原态（默认 `html.dark`），亮色是日光翻转；无硬编码色（除 `:root`/`.dark` 令牌镜像）、无 backdrop-blur/渐变/外发光；卡片不叠边框；透明度禁令（文字用实色令牌）。

## 4. 五态与响应式

| 状态 | 形态 | 演示参数 |
|---|---|---|
| 加载 | 与内容同形骨架（行/卡片高度近似） | `?page=apps&state=loading`、`?page=org-detail&state=loading`、`?page=account-security&state=loading` |
| 空 | 图标 + 人话标题 + 1 主操作（+ 次操作） | `?page=apps&state=empty`、`?page=linked&state=empty`、`?page=orgs&state=empty`、`?page=org-detail&state=empty`、`?page=orgs&realm=external-noorg` |
| 错误 | 人话标题 + 原因 + 重试 + 技术详情折叠 | `?page=apps&state=error`、`?page=org-detail&state=error`、`?page=account-security&pk=error`、`?page=login&state=error` |
| 权限不足 | 就地会话/角色不足说明 + 归位动作 | `?page=account-security&state=forbidden`、`?page=org-detail&realm=external-member`（返回我的组织）、`?page=org-invite&realm=external-member`/`?page=org-apps&realm=external-member`（返回成员）、`?page=org-settings&realm=external-member` 内联 gate |
| 成功 | 行内回执 + Toast（`role=status`、`aria-live=polite`） | 所有表单提交与 `?page=account-security&state=success` |
| 停止服务 | 应用卡「停止服务 + 查看状态」→ 只读状态页 | `?page=apps&publish=public_off`、`?page=app-stopped&app=chat&publish=public_off` |

- **1440**：侧栏 288 + 顶栏 56 + 内容 1144；我的应用卡自适应 3 列；组织卡片网格最大 920px；登录与安全两栏（左密码/工作邮箱，右通行密钥/设备）。
- **1024**：登录与安全降为单列、通行密钥卡置顶；内容无横滚（已审计 3 页 must-fix=0）。
- **390**：单列；侧栏转抽屉（汉堡 + scrim）；页面动作满宽；表格隐藏改卡片列表；触控热区 ≥44px；无横向滚动。
- 演示栏展开时仅把页面内容下推（sticky 侧栏/顶栏相对文档流），390 默认收起。
- 模态打开时隐藏底层页面（`inert` + 不可见），单焦点屏幕，无文本叠印。

## 5. 验收自证（实际执行 + 未验证项）

### 5.1 已执行

- **设计审计**（design skill `audit.mjs`，Playwright + 系统 Chrome）：对 `login`、`login-hive`、`login-pk-unsupported`、`forgot`、`forgot-admin`、`register-open`、`register-invite`、`register-closed`、`home`、`apps`、`apps&publish=public_off`、`app-stopped`、`account-profile`（external / internal）、`account-security`、`account-security&pk=empty|error|loading|unsupported`、`linked`、`linked&search=a6`、`linked&state=empty`、`orgs`、`orgs&realm=external-noorg`、`org-detail`（owner / member）、`org-invite`（owner / member）、`org-apps`、`org-settings`（owner / member）、`states`、`loading/empty/error/forbidden/success`、`login&state=error`、`login-hive&authbanner=hive-denied`、`linked&dialog=remove-linked`、`org-settings&dialog=dissolve-org` 在 **1440×900 与 390×844** 下审计 —— 全部 **must-fix total = 0**（每页 1440/390 均 0），**0 console error**，无 horizontalOverflow / lowContrast / smallText / truncated / textCollision / externalResource；`home`/`org-detail`/`account-security` 另跑 1024×768 亦为 0。剩余 advisory 仅 `echoLabel`（演示栏 `demo-current` 与页面标题重复，属演示栏固有）与 `loneItem`（网格自然行）。
- **UI 圣杯脚本检查**（`doctrine-all`，Playwright 真实渲染）：12 页 × 5 身份 × 6 状态组合（360 次加载）—— `.eyebrow` = 0、每视图 `.btn-primary` ≤ 1、可见 ` · ` = 0、内部术语（`realm|actor_kind|human|external|internal|slug|OIDC|主体类型|账号类型|授权范围|能力 slug|组织授权|模板|子账号`）在页面可见文案 = 0、`scrollWidth == clientWidth` 全过、console error = 0；另核 席位/角色 消费端文案为零（成员/权限/名额）。
- **登录页不区分 realm**：脚本对比 `login` / `forgot` / `register-open` 在 external、external-noorg、external-member、internal、internal-user 五种身份下 `#main` innerText 完全一致。
- **交互冒烟**（Playwright 真实点击/输入，0 console error）：关联的应用搜索（a6 → 1 条）→ 移除关联确认 → 列表清空；通行密钥空态/错误态；修改密码（展开 → 校验 → 成功回执「已更新密码」+ 上次更新时间刷新）；主题切换；390 抽屉打开/点 scrim 关闭；解散组织确认对话框；转让所有者对话框；**申请创建组织**（无组织空态 → 对话框「申请创建组织」→ 提交 → 待审核卡片 + 页头主按钮消失 + 导航出现我的组织；撤销 → 回到无组织空态）；待审核深链主按钮=0；external 账号信息/登录与安全均不含工作邮箱卡片（internal 有）；关联的应用 `.tab`=0；成员身份组织设置只显示「退出组织」+ 权限门。
- **截图**：`screens/` 共 57 张（本版全量重截 + 2026-12-30 增量重拍）：首页 1440/390/亮色、我的应用（可用/停止服务）与状态页、账号信息 external/internal/390、登录与安全 external/internal/1440/390/亮色/空/错误、关联的应用 列表/搜索/移除确认/空态/390（无 tabs）、我的组织 列表/待审核/未通过/申请对话框/无组织空态/亮色/390、组织 成员/邀请/应用/设置/解散确认/成员设置/390、认证页 01–08b、五态总览暗+亮、loading/empty/error/forbidden/login-error/hive-denied。2026-12-30 按「member 权限不足态」口径增量：重拍 36/37（五态权限不足块）并新增 46–49（member 视角组织成员/邀请/应用 1440+390 权限不足态）。
- **设计审计**（本版改动页）：`orgs`、`orgs&req=pending`、`orgs&req=rejected`、`orgs&dialog=org-request`、`account-profile`（external）、`account-security`（external）、`linked`、`org-detail`（owner/member）在 1440×900 与 390×844 下 `must-fix total = 0`。
- **键盘/ARIA**：跳过导航、单一全局焦点环、对话框 `role=dialog aria-modal` + Tab 循环 + Escape + 底层 inert、菜单 `role=menu` 聚焦首项、`aria-current="page"`、页签 `aria-selected`、Toast `role=status aria-live=polite`、`html[lang="zh-CN"]`、`html[data-zcode-design] class="dark"`。
- **自包含**：单文件（内联 CSS/JS/SVG），无外部请求、无 `type=module`、无 fetch/XHR，file:// 可开。

### 5.2 未验证 / 已知限制（如实）

- 原型为前端演示数据：未验证真实 API 错误分型（401/403/409/429/5xx 与 `lib/errors.ts::errorInfo()` 文案对齐）及真实 WebAuthn 仪式（通行密钥支持/不支持、添加/重命名/删除均为参数模拟）。
- 未做屏幕阅读器实机走查（仅 ARIA 属性 + 键盘脚本）；移动抽屉打开后未强制聚焦首选导航项。
- 未单出 768–1023 设备截图（仅断点 CSS 与 1024×768 三页审计通过）。
- 亮色仅截登录、首页、登录与安全、五态总览 4 张；其余页面由同一翻转令牌保证、未逐页出帧。
- 组织成员数/成员上限为演示数字；所有组织页仅按演示身份（所有者 / 成员）切换，未实现真实多组织权限写接口。
- 顶栏搜索为页面导航搜索（非全站全文检索）；创建组织申请在原型中为本地演示状态（提交→待审核→撤销/未通过重报），未接真实审核 API；未验证管理员批准后的页面刷新回跳。
- 登录设备/访问令牌为静态示意（退出其它设备/移除仅 Toast 回执）；访问令牌在演示身份中仅 internal 显示，internal-user 不显示（演示数据未模拟 tokens:read 独立开关）。
- 图标为 lucide 线性图标的手写内联副本（离线自包含用），生产应直接 `lucide-react`。
- 57 张截图已抽检代表性页面（登录、首页、我的应用、账号信息 external/internal、登录与安全 external/internal、关联的应用、组织列表/待审核/未通过/申请对话框/无组织空态、组织详情/设置/解散、390、亮色、五态总览），未逐张细读。

## 6. 文件清单

```
design/accounts-domains/accounts-portal/
├─ README.md                      本文件
├─ portal.html                    自包含可交互原型（file:// 打开，深链见 §2）
└─ screens/                       57 张截图（本版全量重截 + 2026-12-30 增量重拍）
```

> 复跑审计：`NODE_PATH=<含 playwright 的 node_modules> node <design-skill>/scripts/audit.mjs "file://<绝对路径>/portal.html?page=home" 1440,390`
