# Hive Accounts Portal — 设计原型（accounts.fde2e.com 用户端 + 认证页）

> 归属：`openspec/changes/hive-account-domains` 的设计物（**不写生产代码、不改 openspec、不提交**）。
> 产物：本目录 `portal.html`（自包含单文件，file:// 可直接打开）+ `screens/` 截图证据 + 本 README。
> 原型内姓名、组织、应用、会话均为**演示数据**；页面内所有颜色/材质/尺寸都来自 solid-glass 语义令牌镜像，
> 生产实现必须使用 shadcn 官方件 + `apps/web/src/glass.css` 与 `vendor/solid-glass.css` 的真实令牌，**不得复制本目录 CSS 到 `apps/web`**。

## 1. 信息架构（IA）

```
accounts.fde2e.com（统一登录中心 + 用户端；所有人类账号都在这里登录）
├─ 未登录 · 认证页
│   ├─ /login                    统一登录：用户名+密码 / Passkey / 注册入口（按策略）/ 忘记密码
│   │   └─ ?redirectTo=…         hive 管理端跳转（仅 internal admin 可换取 hive 会话）
│   ├─ /register?policy=…        外部客户注册：open | invite | closed；套用「客户默认」模板，不承诺工作邮箱
│   └─ /forgot-password          内部员工：工作邮箱验证码；外部客户：引导联系管理员重置
└─ 已登录 · 用户端壳层（侧栏 288 + 顶栏 56 + 内容区 max 1144）
    ├─ 我的账号
    │   ├─ 资料                 身份与归属、可选联系方式、工作邮箱模块（仅 internal + mail.basic）
    │   ├─ 安全与通行密钥       改密；Passkey 凭据管理卡（列表/添加/内联重命名/确认删除/备份徽标/五态）
    │   └─ 已授权应用           应用名 + 状态 + 授权范围 + 撤销授权（含停止服务状态）
    ├─ 组织（仅 external 企业）
    │   ├─ 我的组织             组织列表：角色、席位用量、成员/应用计数
    │   ├─ 组织详情 · 成员与席位  owner/admin/member、席位 progress、组织能力只读、成员操作（改角色/移除）
    │   ├─ 组织邀请             邀请列表、状态（待接受/已过期/已吊销）、新建/吊销邀请、席位满 409 提示
    │   └─ 组织应用授权         组织已开通应用 + 能力白名单、开通/回收（owner/admin 才可操作）
    ├─ 应用中心                 外部视角：可用 / 尝鲜名单内/外 / 停止服务(public_off) / 未授权 / 内部专属不可见
    │   └─ 应用停止服务页        public_off 可读状态页，不请求业务接口、无死链
    └─ （internal admin 额外）Hive 管理端外链 → hive.fde2e.com
```

- **外部客户（external）**：没有「工作邮箱」模块（显示为说明卡，不提供入口）；可属多个组织。
- **内部员工（internal）**：`mail.basic` 时资料页可见工作邮箱入口；普通员工无管理端外链；admin 可见「Hive 管理端」与作用域「全站」项。
- **组织角色不越权**：owner/admin/member 只影响组织内成员、邀请、席位与组织授权，不授予管理端。
- **路径对应**：原型用演示栏/URL 参数模拟页面切换；实现时的 canonical 路径建议为 `/login`、`/register`、`/forgot-password`、`/account/profile|security|apps`、`/orgs`、`/orgs/:id`、`/orgs/:id/invitations`、`/orgs/:id/apps`、`/apps`、`/apps/:key/stopped`（以实际路由表为准）。

## 2. 页面清单与演示入口

打开 `portal.html` 后，顶部可折叠演示栏（页面/身份 realm/五态/主题/Passkey 环境/应用发布状态）驱动全部状态；
也支持深链 `?page=<id>&realm=<external|internal|internal-user>&state=<default|loading|empty|error|forbidden|success>&theme=<dark|light>&passkey=<supported|unsupported>&publish=<public_on|beta-out|beta-in|public_off>&authbanner=<…>`。

| # | 页面 `page=` | 类别 | 设计要点 |
|---|---|---|---|
| 1 | `login` | 认证 | 用户名/密码、Passkey 登录按钮（支持态）、注册入口按策略、忘记密码链接 |
| 2 | `login-hive` | 认证 | hive 跳转：提示仅 internal admin；非 admin 登录后显示「无法进入管理端」但仍留在 accounts 域 |
| 3 | `login-pk-unsupported` | 认证 | Passkey 禁用 + `aria-describedby` 明确原因（浏览器不支持 WebAuthn） |
| 4 | `forgot` | 认证 | 外部客户：无工作邮箱、三步管理员重置引导；internal：邮箱验证码 → 新密码两步 |
| 5 | `register-open` | 注册 | 「客户默认」模板提示、不承诺工作邮箱、条款勾选、成功态 |
| 6 | `register-invite` | 注册 | 邀请码、说明邀请决定 realm/组织/模板、不可用错误态 |
| 7 | `register-closed` | 注册 | 关闭态：说明 + 返回登录 CTA |
| 8 | `account-profile` | 我的账号 | 身份与归属、可选联系方式内联表单、工作邮箱模块（external 无入口 / internal 有入口 / internal 无 mail.basic 为权限不足态） |
| 9 | `account-security` | 我的账号 | 改密卡 + Passkey 管理卡（列表/添加/重命名/删除确认/备份徽标/空/加载/错误/不支持） |
| 10 | `account-apps` | 我的账号 | 已授权应用：名称、状态、授权范围、来源、打开/撤销（停止服务时只给状态入口） |
| 11 | `orgs` | 组织 | 组织列表 + 席位 progress + 角色徽标 + 空/加载/错误/创建 |
| 12 | `org-detail` | 组织 | 席位指标（有口径/上限）、成员表（桌面）/卡片（移动）、组织能力只读、角色权限门、席位满提示 |
| 13 | `org-invite` | 组织 | 邀请指标 + 列表 + 吊销 + 权限不足（member）态 + 空态 |
| 14 | `org-apps` | 组织 | 应用授权卡（能力白名单）+ 开通/回收 + 权限门 |
| 15 | `apps` | 应用中心 | 按分类分组的应用卡：可用/尝鲜可用/尝鲜名单外/停止服务/未开放/未授权 |
| 16 | `app-stopped` | 应用中心 | `public_off` 可读状态页 + 「停止服务时会发生什么」四步 |
| 17 | `states` | 证据页 | 五态 + 停止服务六块总览 |

五态参数 `state=` 在每个已登录页可切换：`loading`（同形骨架）/`empty`（带主操作）/`error`（人话 + 重试 + 技术详情折叠）/`forbidden`（权限不足就地说明 + 归位）/`success`（行内/Toast 回执）；认证页错误用 `state=error|forbidden` 与 `authbanner=` 呈现。

## 3. 与 shadcn 官方件 / solid-glass 令牌映射

### 3.1 组件映射（实现侧禁手写仿制）

| 原型区域 | shadcn 官方件（36 白名单） | 业务组合块（26 白名单） |
|---|---|---|
| 应用壳层侧栏/顶栏 | `Sidebar`、`SidebarInset`、`SidebarTrigger`、`Separator`、`DropdownMenu` | `AppSidebar`、`AccountMenu`（NavUser）、`ScopeSwitcher`、`BrandMark` |
| 页头/面包屑 | — | `PageHeader`、`Breadcrumb` |
| 认证卡片 | `Card`、`Field`、`Input`、`Label`、`Button`、`Alert` | `LoginForm`、`RegisterForm`、`ChangePasswordForm` |
| Passkey 登录按钮/管理卡 | `Button`、`Badge`、`Item`、`Input`、`AlertDialog`、`Empty`、`Skeleton`、`Spinner`、`Alert`、`Card` | `ConfirmDestructive`（删除确认） |
| 已授权应用/组织列表 | `Table`（桌面）、`Item`/`ItemGroup`（移动卡片）、`Badge`、`Progress`、`Card`、`AlertDialog`、`DropdownMenu`、`Tabs` | `ListPageLayout`、`MobileCardList`、`RowActions`、`StatusBadge`、`EmptyState`、`ErrorState`、`ErrorBlock`、`ConfirmDestructive` |
| 组织详情/邀请/应用授权 | `Table`、`Badge`、`Progress`、`Tabs`、`Dialog`、`Select`、`Input`、`Card` | `PageHeader`、`ConfirmDestructive`、`RowActions`、`MobileCardList` |
| 应用中心 | `Card`、`Badge`、`Button`、`Alert`、`Skeleton`、`Empty` | `EmptyState`、`ErrorState`、`StatusBadge` |
| 五态与回执 | `Skeleton`、`Empty`、`Alert`、`Sonner`、`Spinner`、`Progress` | `EmptyState`、`ErrorState`、`ErrorBlock`（大块）、`TableSkeletonRows`/`MobileCardSkeleton` |
| 图标 | `lucide-react` 单色（原型内联 SVG 仅作视觉占位，无 emoji） | — |

### 3.2 令牌与材质映射（原型 CSS 变量名 → 生产令牌）

| 原型变量/类 | 生产令牌 / 类（`glass.css` + `vendor/solid-glass.css`） | 用途 |
|---|---|---|
| `--background` / `--foreground` | `--background` / `--foreground` | 页面底与正文 |
| `.glass-panel` / `--panel` | `.glass-panel` / `--panel` | 侧栏、顶栏、演示条（最薄板面） |
| `.card` / `--card` | `.bg-card` / `--card`（内容区 `data-glass="flat"` 关闭 blur） | 所有内容卡与列表容器 |
| `.popover` / `.popover` | `.bg-popover` / `--popover` | 浮动菜单、对话框、Toast（最厚玻璃） |
| `.glass-control` / `--glass-control` | `.glass-control` / `--glass-control` | 次按钮、图标块、chip、头像底 |
| `.btn-primary` / `--primary` | `Button` 默认墨面 + `--primary-*` | 唯一主操作；teal 不作大色块 |
| `.input` / `--field`、`--field-rim`、`--field-edge` | `Input`/`Select`/`Textarea` 官方件字段令牌 | 输入框；聚焦只改 `--focus-line` |
| `--focus-line` | `--focus-line`（全局单一焦点环） | `:focus-visible` 2px 外描 |
| `--brand*` | `--color-brand-*` / `--brand`（teal 仅图标/弱底/链接强调） | 链接、品牌标记、`badge-brand` |
| `--color-danger*` / `success*` / `warning*` / `info*` | 同名四族（`-soft` / `-soft-foreground` / `-line`） | 状态三件套；无第二套语义色 |
| `--color-neutral-soft*` | `--color-neutral-soft*` | 中性徽标/提示条 |
| `--row-hover` / `--color-row-hover` | 同名 | 表格/列表行悬停 |
| `--layer-backdrop/float/veil/dialog/toast` | 同名五档 | 浮层层叠；页面不写裸 z-index |
| `--sidebar-width` / `--header-height` | 288 / 56 | 壳层骨架 |
| `--container-page-wide` | 71.5rem（1144px） | 内容栅格 |
| `--radius` / `--radius-control` / `--radius-xl` | `--radius` 0.875rem、`--radius-control` 0.7rem、`calc(--radius*1.4)` | 圆角档位 |
| 字体 | `--font-sans`（Geist → PingFang SC/YaHei UI）/ `--font-mono` | 中文落系统 UI 字体栈 |
| `prefers-reduced-motion` | 同 | 动画/过渡降为 0.01ms；无无限装饰动画 |

- **暗色是原态**：默认 `html.dark`；亮色是日光变体（去 `.dark`，面/边/影成对翻面）。
- **不叠边框**：卡片与面板用 vendor 的 rim/hairline/shadow，不再加 border。
- **透明度禁令**：承担文字的色均为实色令牌（`-soft-foreground` 等）；无 `/80` 修饰符。
- **无硬编码色**：组件规则内只有 `var(--*)`；所有色值只在 `:root` / `.dark` 令牌镜像块内以 oklch 声明（与 `apps/web` 同值）。
- **无自造材质**：无 gradient/glow/backdrop-blur 声明；玻璃层级只取 panel < card < popover。

## 4. 五态与响应式

### 五态（每页显式实现，不是兜底）

| 状态 | 形态 | 页面示例（演示参数） |
|---|---|---|
| 加载 | 与内容同形骨架（行/卡片高度近似，不跳版） | `?page=org-detail&state=loading`、`?page=account-security&state=loading`、`?page=apps&state=loading` |
| 空 | 图标 + 人话标题 + 价值 + 1 主操作（+ 次操作） | `?page=account-apps&state=empty`、`?page=org-invite&state=empty`、`?page=orgs&state=empty`、`?page=apps&state=empty` |
| 错误 | 人话标题 + 原因 + 重试 + 技术详情折叠（原始错误码只进折叠） | `?page=apps&state=error`、`?page=org-detail&state=error`、`?page=account-profile&state=error`、`?page=login&state=error` |
| 权限不足 | 就地「权限不足/角色不足」说明 + 归位动作，不跳走不白屏 | `?page=org-detail&realm=external&state=forbidden`（member 角色）、`?page=org-invite&state=forbidden`、`?page=account-security&state=forbidden`；工作邮箱缺 `mail.basic` 时在资料页内联 gate |
| 成功 | 行内更新 + Toast（`role=status`、`aria-live=polite`）；一次性凭据只展示一次（Passkey 添加为演示） | 所有表单提交（改密/资料/邀请/重命名/删除/撤销授权/开通应用）与 `?page=register-open&state=success` |

> 说明：原型中骨架为静态占位（无 shimmer），避免 reduced-motion 下仍是无限动画；生产实现用官方 `Skeleton`（shimmer 由官方件自带，`prefers-reduced-motion` 下由官方样式降级）。

### 响应式

- **1440**：侧栏 288 + 顶栏 56 + 内容 1120/1144；组织/应用/资料用 2–3 列网格；设置类单列卡（本设计「安全」为改密卡 + Passkey 卡）。
- **390**：单列；侧栏转抽屉（顶栏汉堡 → 覆盖式侧栏 + scrim）；页面动作满宽；表格 DOM 隐藏、改卡片列表（成员/邀请）；触控热区 ≥44px（`btn`/`icon-btn`/`input`/`nav-item`/`tab`）；无横向滚动。
- **768–1023**：`hide-secondary` 隐藏次列（加入日期/有效期）；网格降为单列/两列。
- **1024/1440** 实测无页面横滚（见 §5）。

## 5. 验收自证（实际执行 + 未验证项）

### 5.1 已执行的检查

- **设计审计脚本**（design skill `scripts/audit.mjs`，Playwright + 系统 Chrome 159，在 1440×900 与 390×844 各跑一次）：
  - 覆盖：`login`、`login-hive`、`login-pk-unsupported`、`forgot`、`register-open`、`register-invite`、`register-closed`、`account-profile`（external/internal/internal-user）、`account-security`、`account-apps`、`orgs`、`org-detail`、`org-invite`、`org-apps`、`apps`、`app-stopped`、`states`，以及 `loading/empty/error/forbidden` 变体。
  - 结果：**must-fix total = 0**（每页 1440 与 390 均为 0）；无 consoleError、无 externalResource、无 horizontalOverflow、无 lowContrast、无 smallText、无 truncated、无 textCollision、无 canvas/edge 越界。
  - 仍存在的 **advisory**（非缺陷、按 check.md 为「看情况」）：`echoLabel`（如页面 eyebrow/crumb 与 h1 共享字词）、`leftEdge`（页头与内容栏水平起点一致但被审计算作一列差异）、个别页 `headingSkip`（h1 后直接 h2 在卡片内，语义上属 section 级）。这些不影响通过线。
- **截图证据**：`screens/` 共 36 张（1440/390、暗/亮、五态、Passkey 空/重命名/删除确认、登录错误/hive 拒绝等），均已逐张目检（含 01/02/03/06/07/09/10/12/16/17/18/21/23/24/25/26/33 等）。
- **交互冒烟**（Playwright 实际点击/提交，0 console error）：组织成员菜单 → 改角色 → 移除；邀请成员（Dialog 表单）→ 邀请列表新增；吊销邀请；账户菜单打开/Escape 关闭；主题切换；Passkey 添加 → 重命名 → 删除确认；登录提交 → 进入账号资料；开放注册提交 → 成功态；内部邮箱验证码找回 step1 → step2；390 抽屉导航打开 → 点导航项关闭并切页。
- **键盘/ARIA**：跳转链接（跳过导航到 `#main`）、单一 `:focus-visible` 全局焦点环、对话框 `role=dialog aria-modal` + Tab 循环 + Escape 关闭、菜单 `role=menu` 打开后聚焦首项、`aria-current="page"` 导航、表单 `aria-label`/`aria-describedby`、Toast `role=status aria-live=polite`、进度条 `role=progressbar` 带上下限与标签、`html[lang=zh-CN]`、无 emoji 图标（全为内联单色 SVG）。
- **自包含**：单文件 `portal.html`（内联 CSS/JS/SVG），无外部请求、无 `type=module`、无 fetch/XHR、file:// 直接打开；`<html data-zcode-design>`。
- **reduced-motion**：有 `@media (prefers-reduced-motion: reduce)` 将动画/过渡降为 0.01ms；原型无无限装饰循环（仅运行时登录 spinner/静态骨架）。

### 5.2 未验证 / 已知限制（如实）

- **未在真实生产路由/真实 API 下验证**：原型数据与状态切换均为前端演示，不验证服务端 401/403/409/429/5xx 分型映射；`lib/errors.ts::errorInfo()` 的真实文案需实现时对齐。
- **未做屏幕阅读器实机走查**（只做了 DOM/ARIA 属性与键盘脚本测试）；焦点在移动抽屉的初始归位为演示级（打开后未强制聚焦首选 nav 项，实现时用官方 `Sheet`/`Dialog` 的 focus trap）。
- **未测 768–1023 真实设备截图**（只按 CSS 断点与 1440/390 审计）；1024 横滚审计通过，但 768 的实际表格隐藏逻辑仅由 CSS 媒体查询保证，未单独出帧。
- **亮色只覆盖登录/安全/五态总览**（3 张 1440 亮色截图）；其余页面亮色由同一套 `.dark` 翻转令牌保证，未逐页截图。
- **Passkey 真实 WebAuthn 仪式未接入**：`supported`/`unsupported` 通过演示栏与 URL 参数模拟（`navigator.credentials` 未调用），生产需接 `passkey-login-button`/`passkey-manager` 组合块。
- **演示栏与页面内容重叠**：演示栏展开较高时首屏内容下移（桌面可折叠；390 自动收起）；生产环境无此演示栏。
- **Passkey 添加数上限 5 为演示假设**；真实上限以服务端为准。
- **图标路径**为 lucide 线性图标的手写内联副本（用于离线自包含），生产应直接 `lucide-react`。
- 截图 `screens/` 为 Playwright 自动截取，已目检主要页面；所有 36 张未逐张细读（按代表性页面 + 状态页目检）。

## 6. 文件清单

```
design/accounts-domains/accounts-portal/
├─ README.md                      本文件（IA / 页面清单 / 映射 / 五态与响应式 / 自证）
├─ portal.html                    自包含可交互原型（file:// 打开，深链参数见 §2）
└─ screens/                       36 张截图（1440/390、暗/亮、五态、交互弹层）
```

> 复跑审计（工作目录任意，需本机 Chrome + Playwright 可用）：
> `node <design-skill>/scripts/audit.mjs "<绝对路径>/portal.html?page=org-detail&realm=external" 1440,390`
