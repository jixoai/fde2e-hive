# FDE2E 账号门户 — 设计原型（accounts.fde2e.com 用户端 + 认证页）

> 归属：`openspec/changes/hive-account-domains` 的设计物（**不写生产代码、不改 openspec、不提交**）。
> 产物：本目录 `portal.html`（自包含单文件，file:// 可直接打开）+ `screens/` 截图证据 + 本 README。
> 原型内姓名、组织、应用、会话均为**演示数据**；品牌为 **FDE2E / FDE2E 账号**（登录是登录 FDE2E，不是登录 Hive；Hive 仅是内部管理端应用）。
> 所有颜色/材质/尺寸取自 solid-glass 语义令牌镜像；生产实现使用 shadcn 官方件 + `apps/web/src/glass.css` 与 `vendor/solid-glass.css` 的真实令牌，**不得复制本目录 CSS 到 `apps/web`**。

## 1. 信息架构（IA）

```
accounts.fde2e.com（统一登录中心 + 用户端；所有人类账号都在这里登录）
├─ 未登录 · 认证页（不区分 realm，同一套表单与文案）
│   ├─ /login                    登录 FDE2E：用户名+密码 / Passkey（支持/不支持态）/ 注册入口（仅按公开注册策略）/ 忘记密码
│   │   └─ ?redirectTo=…         来自 Hive 跳转的登录仍是「登录 FDE2E」页，只附带最小上下文「登录后返回 hive.fde2e.com」
│   ├─ /register?policy=…        注册：open（创建账号）| invite（使用邀请码注册）| closed（注册未开放）；不承诺工作邮箱
│   └─ /forgot-password          找回密码：工作邮箱验证码；「没有工作邮箱？联系管理员重置」进入三步管理员重置引导
└─ 已登录 · 用户端壳层（侧栏 288 + 顶栏 56 + 内容区 max 1144）
    ├─ 我的账号
    │   ├─ 资料                 身份与归属、可选联系方式表单、工作邮箱模块（external 说明 / internal + mail.basic 入口 / internal 缺能力 gate）
    │   ├─ 安全与通行密钥       改密；Passkey 凭据管理卡（列表/添加/内联重命名/确认删除/备份徽标/五态）
    │   └─ 已授权应用           应用名 + 停止服务状态 + 授权范围 + 打开/撤销授权
    ├─ 组织（仅 external 企业）
    │   ├─ 我的组织             组织列表：角色、席位用量、成员/应用计数
    │   ├─ 组织详情              席位指标、成员与角色（owner/admin/member）、组织能力只读、成员操作（改角色/移除）、权限门
    │   ├─ 组织邀请              邀请列表与状态（待接受/已过期/已吊销/已使用）、新建/吊销、席位满提示、权限门
    │   └─ 组织应用授权          已开通应用 + 能力白名单 + 模板/开通时间、开通/回收、权限门
    ├─ 应用中心                 外部视角：可用 / 尝鲜名单内/外 / 停止服务(public_off) / 未授权 / 内部专属不显示
    │   └─ 应用停止服务页        public_off 可读状态页，不请求业务接口
    └─ （internal admin 额外）Hive 管理端外链 → hive.fde2e.com
```

- **登录不区分 realm**：认证页（登录/注册/找回）不读取演示栏的 realm 选择；同一登录表单，注册入口只按公开注册策略呈现（演示栏「公开注册策略」控制）。演示栏 realm 只影响已登录页面。
- **外部客户（external）**：没有「工作邮箱」模块（说明卡，无入口）；可属多个组织；所属组织角色只影响组织内动作，不授予管理端。
- **内部员工（internal）**：有 `mail.basic` 时资料页可见工作邮箱入口；缺能力时显示内联 gate；普通员工无管理端外链；admin 可见「Hive 管理端」与作用域「全站」项。
- **路径对应**（实现时建议的 canonical 路径）：`/login`、`/register`、`/forgot-password`、`/account/profile|security|apps`、`/orgs`、`/orgs/:id`、`/orgs/:id/invitations`、`/orgs/:id/apps`、`/apps`、`/apps/:key/stopped`。

## 2. 页面清单与演示入口

打开 `portal.html` 后，顶部演示栏可切换页面/已登录身份（realm）/页面五态/主题/公开注册策略/Passkey 环境/应用发布状态；也支持深链：
`?page=<id>&realm=<external|internal|internal-user>&state=<default|loading|empty|error|forbidden|success>&theme=<dark|light>&passkey=<supported|unsupported>&publish=<public_on|beta-out|beta-in|public_off>&policy=<open|invite|closed>&forgot=3&authbanner=<…>`

| # | 页面 `page=` | 类别 | 设计要点 |
|---|---|---|---|
| 1 | `login` | 认证 | 登录 FDE2E；用户名/密码、Passkey（支持持）、注册入口按公开策略、忘记密码 |
| 2 | `login-hive` | 认证 | 同一「登录 FDE2E」页；仅附最小上下文「登录后返回 hive.fde2e.com」；非管理员登录后提示不能进入 Hive 管理端 |
| 3 | `login-pk-unsupported` | 认证 | Passkey 按钮禁用 + 明确原因 |
| 4 | `forgot` | 认证 | 工作邮箱 → 验证码 → 新密码；「没有工作邮箱？联系管理员重置」入口 |
| 5 | `forgot-admin` | 认证 | 无工作邮箱：三步管理员重置引导 + 返回登录 |
| 6 | `register-open` | 注册 | 创建账号；用户名/密码/确认密码/条款；成功态 |
| 7 | `register-invite` | 注册 | 邀请码 + 用户名/密码；邀请码不可用错误态 |
| 8 | `register-closed` | 注册 | 注册未开放 + 返回登录 |
| 9 | `account-profile` | 我的账号 | 资料、身份与归属、联系信息表单；工作邮箱模块按账号状态呈现 |
| 10 | `account-security` | 我的账号 | 修改密码 + Passkey 管理卡（列表/添加/重命名/删除确认/备份徽标/空/加载/错误/不支持） |
| 11 | `account-apps` | 我的账号 | 已授权应用、停止服务状态、撤销授权确认 |
| 12 | `orgs` | 组织 | 组织列表 + 席位 progress + 角色 + 空/加载/错误/创建 |
| 13 | `org-detail` | 组织 | 席位/成员/能力指标、成员表（桌面）/卡片（移动）、角色门、席位满提示 |
| 14 | `org-invite` | 组织 | 邀请指标、邀请列表、吊销、权限门、空态 |
| 15 | `org-apps` | 组织 | 应用授权卡 + 能力白名单 + 开通/回收 + 权限门 |
| 16 | `apps` | 应用中心 | 按分类的应用卡：可用/未授权/尝鲜名单外/停止服务/未开放 |
| 17 | `app-stopped` | 应用中心 | 停止服务可读状态页 |
| 18 | `states` | 证据页 | 五态 + 停止服务六块总览 |

五态参数 `state=` 在每个已登录页生效：`loading`（同形骨架）/`empty`（带主操作）/`error`（人话 + 重试 + 技术详情折叠）/`forbidden`（权限不足就地说明 + 归位）/`success`（行内/Toast 回执）；认证页错误用 `state=error|forbidden` 与 `authbanner=`。

## 3. 遵循 UI 设计圣杯（`8def71331` 的 `ui-doctrine.md` + `ui-copy.md`）

- **品牌**：全部「Hive 账号 / 登录到 Hive 账号 / 登录并继续前往 Hive 管理端」已改为「FDE2E / 登录 FDE2E」；brand-name 为 FDE2E；footer 长文案已删；无「Hive 密码」措辞。
- **认证页不区分 realm**：`login`/`forgot`/`register-*` 渲染不读取 realm，文案与入口只按公开注册策略变化（已用脚本对比 external/internal/internal-user 三种身份输出完全一致）。
- **删文案**：移除所有 `.eyebrow` 眉标、补零编号、可见文案中的 ` · ` 分隔连词；删除页面副标题、卡片说明、字段 helper 段落、介绍性 alert 段落；保留字段标签、placeholder、按钮动作、状态/错误与下一步、一次性提醒（验证码有效 10 分钟、初始密码提示）。标题即标题，h1 下不再放目的说明句（仅 Hive 跳转页保留一行上下文）。
- **每个视图只有一个实心主按钮**：已逐页检查（`doctrine-check` 脚本）：默认态每页 0–1 个 `.btn-primary`；错误/加载/空/权限分支移除冲突的页头主按钮或降级为 outline；应用中心与已授权应用无主按钮（卡片动作均为 outline）。选中态不改变字重。
- **徽章只用于异常**：角色（所有者/管理员）、成员、备份等默认元数据改为普通文本；仅保留异常/阻塞状态（未授权、停止服务、尝鲜名单外、未开放、未备份、待接受、已过期、已吊销）与管理员标记。
- **输入框只 1 个标签**：登录密码输入移除重复 `aria-label`；各表单字段仅 1 个 label + placeholder。

### 与 shadcn 官方件 / solid-glass 令牌映射

| 原型区域 | shadcn 官方件（36 白名单） | 业务组合块（26 白名单） |
|---|---|---|
| 应用壳层侧栏/顶栏 | `Sidebar`、`SidebarInset`、`SidebarTrigger`、`Separator`、`DropdownMenu` | `AppSidebar`、`AccountMenu`、`ScopeSwitcher`、`BrandMark` |
| 页头 | — | `PageHeader` |
| 认证卡片 | `Card`、`Field`、`Input`、`Label`、`Button`、`Alert`、`Checkbox` | `LoginForm`、`RegisterForm`、`ChangePasswordForm` |
| Passkey 登录/管理卡 | `Button`、`Badge`、`Item`、`Input`、`AlertDialog`、`Empty`、`Skeleton`、`Spinner`、`Alert`、`Card` | `ConfirmDestructive` |
| 已授权应用/组织 | `Table`、`Item`/`ItemGroup`、`Badge`、`Progress`、`Card`、`AlertDialog`、`DropdownMenu`、`Tabs`、`Dialog`、`Select` | `ListPageLayout`、`MobileCardList`、`RowActions`、`StatusBadge`、`EmptyState`、`ErrorState`、`ErrorBlock`、`ConfirmDestructive` |
| 应用中心 | `Card`、`Badge`、`Button`、`Alert`、`Skeleton`、`Empty` | `EmptyState`、`ErrorState`、`StatusBadge` |
| 五态与回执 | `Skeleton`、`Empty`、`Alert`、`Spinner`、`Progress` | `EmptyState`、`ErrorState`、`ErrorBlock`、`TableSkeletonRows`/`MobileCardSkeleton` |
| 图标 | `lucide-react` 单色（原型内联 SVG 仅占位，无 emoji） | — |

| 原型变量/类 | 生产令牌 / 类（`glass.css` + `vendor/solid-glass.css`） | 用途 |
|---|---|---|
| `--background` / `--foreground` | 同名 | 页面底与正文 |
| `.glass-panel` / `--panel` | `.glass-panel` / `--panel` | 侧栏、顶栏、演示条（最薄） |
| `.card` / `--card` | `.bg-card` / `--card`（内容区 `data-glass="flat"`） | 内容卡与列表 |
| `.popover` / `--popover` | `.bg-popover` / `--popover` | 菜单、对话框、Toast（最厚） |
| `.glass-control` / `--glass-control` | `.glass-control` / `--glass-control` | 次按钮、图标块、chip |
| `.btn-primary` / `--primary-*` | `Button` 墨面 + `--primary-*` | 唯一主操作；teal 不作大色块 |
| `.input` / `--field`、`--field-rim`、`--field-edge` | 官方字段令牌 | 输入框；聚焦只改 `--focus-line` |
| `--focus-line` | `--focus-line` 全局单一焦点环 | `:focus-visible` |
| `--brand*` | `--color-brand-*` | 链接、品牌标记、弱底 |
| `--color-danger*/success*/warning*/info*` | 同名四族（soft/soft-foreground/line） | 状态三件套 |
| `--row-hover` / `--color-row-hover` | 同名 | 行悬停 |
| `--layer-*` | 五档 | 浮层层叠 |
| `--sidebar-width` / `--header-height` / `--container-page-wide` | 288 / 56 / 1144px | 壳层与内容栅格 |
| `--radius*` | `--radius` 0.875rem 等 | 圆角档 |
| 字体 | `--font-sans`（Geist → PingFang SC/YaHei UI）/ `--font-mono` | 中文系统 UI 栈 |
| `prefers-reduced-motion` | 同 | 过渡/动画降为 0.01ms |

- 暗色是原态（默认 `html.dark`），亮色是日光翻转；无硬编码色（除 `:root`/`.dark` 令牌镜像）、无 backdrop-blur/渐变/外发光；卡片不叠边框；透明度禁令（文字用实色令牌）。

## 4. 五态与响应式

| 状态 | 形态 | 演示参数 |
|---|---|---|
| 加载 | 与内容同形骨架（行/卡片高度近似） | `?page=org-detail&state=loading`、`?page=account-security&state=loading`、`?page=apps&state=loading` |
| 空 | 图标 + 人话标题 + 1 主操作（+ 次操作） | `?page=account-apps&state=empty`、`?page=org-invite&state=empty`、`?page=orgs&state=empty`、`?page=apps&state=empty` |
| 错误 | 人话标题 + 原因 + 重试 + 技术详情折叠 | `?page=apps&state=error`、`?page=org-detail&state=error`、`?page=account-profile&state=error`、`?page=login&state=error` |
| 权限不足 | 就地角色/会话不足说明 + 归位动作 | `?page=org-detail&state=forbidden`（member）、`?page=org-invite&state=forbidden`、`?page=account-security&state=forbidden`；工作邮箱缺 `mail.basic` 时资料页内联 gate |
| 成功 | 行内更新 + Toast（`role=status`、`aria-live=polite`）；一次性凭据只展示一次（Passkey 添加为演示） | 所有表单提交与 `?page=register-open&state=success` |

> 原型骨架为静态占位（无 shimmer），避免 reduced-motion 下仍有无限动画；生产用官方 `Skeleton`（其 shimmer 自带 reduced-motion 降级）。

- **1440**：侧栏 288 + 顶栏 56 + 内容 1120/1144；2–3 列网格。
- **390**：单列；侧栏转抽屉（汉堡 + scrim）；页面动作满宽；表格隐藏改卡片列表；触控热区 ≥44px；无横向滚动。
- **768–1023**：`hide-secondary` 隐藏次列；网格降为单列/两列。
- 演示栏展开时仅把页面内容下推（sticky 侧栏/顶栏相对文档流），390 默认收起演示栏。

## 5. 验收自证（实际执行 + 未验证项）

### 5.1 已执行

- **设计审计**（design skill `audit.mjs`，Playwright + 系统 Chrome 159，1440×900 与 390×844）：覆盖 `login`、`login-hive`、`login-pk-unsupported`、`forgot`、`forgot-admin`、`register-open`、`register-invite`、`register-closed`、`account-profile`（external/internal/internal-user）、`account-security`、`account-apps`、`orgs`、`org-detail`、`org-invite`、`org-apps`、`apps`、`app-stopped`、`states` 及 loading/empty/error/forbidden 变体 —— **每页 must-fix total = 0**（1440 与 390 均 0），**0 console error**，无 externalResource、无 horizontalOverflow、无 lowContrast/smallText/truncated/textCollision/edge 越界。剩余 advisory 仅为 echoLabel/leftEdge/headingSkip 类启发项。
- **UI 圣杯脚本检查**（`doctrine-check`）：每页 `.eyebrow` = 0、可见 ` · ` = 0、主按钮 0–1 个、无「Hive 账号/登录到 Hive/统一登录中心」残留、brand-name = FDE2E。
- **登录页不区分 realm**：脚本对比 `login`/`forgot`/`register-open` 在 external、internal、internal-user 三种 realm 下 innerText 完全一致。
- **截图**：`screens/` 共 38 张（1440/390、暗/亮、五态、Passkey 空/重命名/删除确认、登录错误/Hive 拒绝、无工作邮箱找回等），已目检代表性页面。
- **交互冒烟**（Playwright 真实点击/提交，0 console error）：组织成员菜单→改角色→移除；邀请成员对话框→列表新增；吊销邀请；账户菜单打开/关闭；主题切换；Passkey 添加→重命名→删除确认；登录→资料；注册→成功态；邮箱找回 step1→step2；390 抽屉导航。
- **键盘/ARIA**：跳过导航、单一全局焦点环、对话框 `role=dialog aria-modal` + Tab 循环 + Escape、菜单 `role=menu` 聚焦首项、`aria-current="page"`、Toast `role=status aria-live=polite`、进度条 `role=progressbar`、`html[lang=zh-CN]`、无 emoji 图标。
- **自包含**：单文件（内联 CSS/JS/SVG），无外部请求、无 `type=module`、无 fetch/XHR，file:// 可开；`<html data-zcode-design>`。
- **reduced-motion**：`@media (prefers-reduced-motion: reduce)` 将动画/过渡降为 0.01ms；无无限装饰循环（仅登录 spinner，运行时）。

### 5.2 未验证 / 已知限制（如实）

- 原型为前端演示数据：未验证真实 API 错误分型（401/403/409/429/5xx 与 `lib/errors.ts::errorInfo()` 文案对齐）及真实 WebAuthn 仪式（Passkey 支持/不支持为参数模拟，生产接 `passkey-login-button`/`passkey-manager`）。
- 未做屏幕阅读器实机走查（仅 ARIA 属性 + 键盘脚本）；移动抽屉打开后未强制聚焦首选导航项（生产用官方 `Sheet`/`Dialog` focus trap）。
- 未单出 768–1023 设备截图（仅断点 CSS 与 1440/390 审计；1024 无横滚）。
- 亮色仅截登录/安全/五态总览 3 页；其余页面由同一翻转令牌保证、未逐页出帧。
- Passkey 添加上限 5 为演示假设；演示栏展开时首屏内容下移（390 自动收起）。
- 图标为 lucide 线性图标内联副本，生产直接 `lucide-react`。
- 38 张截图已目检代表性页面，未逐张细读。

## 6. 文件清单

```
design/accounts-domains/accounts-portal/
├─ README.md                      本文件
├─ portal.html                    自包含可交互原型（file:// 打开，深链见 §2）
└─ screens/                       38 张截图
```

> 复跑审计：`node <design-skill>/scripts/audit.mjs "<绝对路径>/portal.html?page=org-detail&realm=external" 1440,390`
