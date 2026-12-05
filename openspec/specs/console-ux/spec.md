# console-ux Specification

## Purpose
TBD - created by archiving change hive-console-redesign. Update Purpose after archive.

## Requirements

### Requirement: 统一全局壳层

控制台 SHALL 为所有登录后页面提供**同一套**全局壳层（侧栏 + 顶栏 + 内容区），
MUST NOT 存在「用户页一套壳、管理页另一套壳」的双壳结构。侧栏 MUST 为可折叠的分组导航，
顶栏 MUST 含作用域切换器、通知、主题切换与账户菜单。

#### Scenario: 同一壳服务所有登录页

- **WHEN** 已登录用户依次访问 `/`、`/domains`、`/tunnels`、`/webrtc`、`/users`
- **THEN** 五页共用同一侧栏与顶栏（品牌标识、导航分组、作用域切换器、账户菜单一致），
  仅内容区不同

#### Scenario: 移动端侧栏为抽屉

- **WHEN** 视口宽度 < 768px
- **THEN** 侧栏以抽屉（Sheet）呈现，顶栏保留抽屉触发钮与作用域切换器，内容区不横向溢出

### Requirement: 作用域切换器与真源唯一

控制台 SHALL 提供顶栏**作用域切换器**（`我的资产` / `全站`）；`全站` MUST 仅对 admin 可见。
每个对象概念（域名/通道/子账号/API 令牌/审计日志）MUST 只有一个 canonical 页面，
其数据随作用域切换；MUST NOT 为同一概念维护「用户页 + 管理页」两套页面。

#### Scenario: 非 admin 不可见全站作用域

- **WHEN** 普通账号打开控制台
- **THEN** 作用域切换器不提供 `全站` 选项（或呈现为不可选的静态「我的资产」）

#### Scenario: 切换作用域不换页

- **WHEN** admin 在 `/domains` 把作用域从「我的资产」切到「全站」
- **THEN** 仍在 `/domains`（不跳转新路径），列表数据从本人域名变为全库域名

#### Scenario: 旧管理台路径收敛

- **WHEN** 请求历史路径 `/admin`、`/admin/accounts`、`/admin/domains`、
  `/admin/capabilities`、`/admin/settings`、`/admin/subaccounts`
- **THEN** 返回 308 重定向到对应 canonical 路径（如 `/admin/accounts` → `/users`）

### Requirement: 家族材质收编（solid-glass）

控制台 SHALL 采用产品家族统一材质 solid-glass 作为**唯一**视觉基座：
`apps/web/vendor/solid-glass.css` MUST 为上游字节级快照（含 LICENSE 与 PROVENANCE），
MUST NOT 手工修改；一切适配（CJK 字体栈、品牌 teal 阶、语义族、层叠阶、性能收窄）
MUST 写在独立适配层 `apps/web/src/glass.css`。**暗色 MUST 为设计原态**（默认主题）。
品牌锚 MUST 为 teal（值＝vendor `--brand`）；主按钮 MUST 沿用 vendor 墨面 `--primary`，
MUST NOT 以品牌色覆写 `--primary`。

#### Scenario: 供应商件零手改

- **WHEN** 计算 `apps/web/vendor/solid-glass.css` 的 sha256
- **THEN** 等于快照源（`fde2e-bu-v1/.../vendor/solid-glass.css`）的 sha256

#### Scenario: 无自造玻璃

- **WHEN** 检索 `apps/web/src/**`（排除 `vendor/`）中的 `backdrop-filter` / 玻璃阴影手写规则
- **THEN** 仅出现在 `glass.css` 的性能收窄声明中，业务组件与页面 MUST NOT 自造 blur/rim/glow

#### Scenario: 暗色为默认

- **WHEN** 首次访问控制台（无用户主题偏好）
- **THEN** 呈现暗色（solid-glass 原生材质），用户仍可切换到亮色变体

### Requirement: 组件来源与令牌纪律

所有 UI MUST 由 shadcn 官方 registry 组件与 lucide 单色图标构成；MUST NOT 手写仿制官方件。
颜色/圆角/间距/字号/层级 MUST 全部走令牌，MUST NOT 使用硬编码色、原始调色板类、
非令牌 arbitrary 值、`!important` 或内联样式。实现 MUST 通过根 `pnpm lint --deny-warnings`
（10 条 `agent-ui/*` 规则）且 MUST NOT 以 disable 注释绕行。

#### Scenario: lint 零违规

- **WHEN** 在仓库根执行 `pnpm lint --deny-warnings`
- **THEN** 退出码为 0，无 `agent-ui/*` 违规，且新增/改动文件中无 `oxlint-disable`/`eslint-disable`

### Requirement: 页面状态矩阵

每个数据页面 MUST 覆盖五态：**加载**（与内容同形骨架）、**空**（引导式空态）、
**错误**（可重试 + 人话原因）、**权限不足**（说明 + 归位动作）、**成功**（行内或 Toast 回执）。
MUST NOT 出现无限骨架或静默失败。

#### Scenario: 加载态不跳动

- **WHEN** 页面数据加载中
- **THEN** 显示与最终内容同形的骨架（表格为行骨架、卡片为块骨架），布局高度稳定

#### Scenario: 空态需含引导动作

- **WHEN** 列表为空且非筛选所致
- **THEN** 呈现空态标题 + 价值说明 + 一个直达主操作的按钮（如「申请域名」）

#### Scenario: 权限不足需归位

- **WHEN** 非 admin 访问管理面页面（或子账号访问子账号页）
- **THEN** 呈现权限不足态（标题 + 说明 + 返回总览/账户中心的动作），而非裸错误

### Requirement: 危险操作分级确认

不可逆操作（吊销通道、释放域名、吊销 API 令牌、重置密码）MUST 使用 **type-to-confirm**：
对话框内需键入目标资源标识（域名标签/子域标签/令牌名/用户名）方可启用确认键；
确认键文案 MUST 为「动词 + 对象」。可逆操作（禁用账号、回收能力）MUST 用含影响面说明的
确认对话框，无需键入。危险操作 MUST 明示影响面与不可撤销性。

#### Scenario: 不可逆操作需键入资源名

- **WHEN** 用户对某通道点击「吊销通道」
- **THEN** 弹出的确认对话框含输入框；仅当输入值等于该通道的子域标签时确认键才可用，
  且对话框文案说明「网关路由立即失效并拒绝后续登录」

#### Scenario: 可逆操作不施加键入摩擦

- **WHEN** 用户点击「禁用账户」
- **THEN** 弹出含原因字段与影响面说明的确认对话框，无需键入资源名即可确认

### Requirement: 表格统一契约

列表页 SHALL 统一：服务端排序（无服务端支持则不出排序控件）、状态筛选、搜索（防抖并回写
URL）、服务端分页（或事件流的游标「加载更多」）、以及**每行单一**操作菜单（`⋯`）。
MUST NOT 渲染后端不支持的批量操作控件。

#### Scenario: 不造假批量

- **WHEN** 列表页渲染
- **THEN** 不存在行选择框或批量操作条（后端无批量端点，禁止呈现不可用的批量 UI）

#### Scenario: 行操作收敛为单菜单

- **WHEN** 任意列表行渲染
- **THEN** 该行所有操作收纳在一个「更多操作」菜单中，危险项在菜单内以 destructive 样式呈现

### Requirement: 键盘可达与焦点管理

控制台 MUST 支持：首 Tab 可达的「跳到主要内容」、对话框/浮层 `Esc` 关闭并**归还焦点**至
触发元素、全站可见 `focus-visible` 焦点环、图标按钮具 `aria-label`、成功/错误回执经
`aria-live` 播报；MUST 尊重 `prefers-reduced-motion`。

#### Scenario: 关闭弹层焦点归还

- **WHEN** 用户从某行按钮打开操作菜单后按 `Esc`
- **THEN** 菜单关闭且键盘焦点回到该行触发按钮

#### Scenario: 降低动效偏好

- **WHEN** 系统启用 `prefers-reduced-motion: reduce`
- **THEN** 入场/退场与过渡动效降级为即时，不改变可用性

### Requirement: 移动断点布局

控制台 MUST 在 390px 宽度可用且**无页面级横向溢出**：宽表以受控横向滚动 + 常驻「操作」列
（或卡片列表）呈现，主操作在窄屏下移入可达区域，触控目标 ≥44px。

#### Scenario: 无横向溢出

- **WHEN** 在 390px 视口打开任一列表页
- **THEN** `document.documentElement.scrollWidth <= window.innerWidth`（页面不横溢），
  表格容器内可横滚且「操作」列常驻可见

### Requirement: 产品级文案语汇

界面文案 MUST 使用产品级中文措辞，遵循统一术语表（账户/子账号/能力/域名/通道/API 令牌/
审计日志/禁用·解禁/释放·吊销）。MUST NOT 出现开发者口吻或实现痕迹：英文枚举直出、
裸标识符、占位符（「占位」「TODO」「将在后续版本开放」）、通用动词（「确定」「提交」）。
一次性明文（初始密码/令牌/邀请码/frpc 配置）MUST 统一标注「仅显示一次」与安全送达提示。

#### Scenario: 无开发者口吻泄漏

- **WHEN** 检索界面文案
- **THEN** 不存在「占位」「后续版本」「TODO」等字样，且枚举值（如 `internal`）一律经中文映射呈现

#### Scenario: 一次性明文规范

- **WHEN** 展示初始密码、API 令牌明文、邀请码或 frpc 配置
- **THEN** 呈现「仅显示一次」警示、提供复制动作，且明确「关闭后无法再次查看」

### Requirement: 品牌元信息

控制台 MUST 提供品牌 favicon 与主题色：`favicon.svg`（与 BrandMark 同构、单色可辨识）、
亮/暗两套 `theme-color`（与页面底色同源）。页面加载 MUST NOT 产生 favicon 404。

#### Scenario: 无 favicon 404

- **WHEN** 加载任一控制台页面并记录网络请求
- **THEN** 不存在 `/favicon.ico` 404，且存在 `theme-color` 元信息

### Requirement: 邀请注册导航与命令面板

控制台管理组 SHALL 以「邀请注册」作为邀请功能的唯一导航名，canonical 路径 SHALL 为
`/invite-registrations`；面包屑、命令面板条目与搜索关键词 MUST 同源使用该名称，
并 SHALL 可通过中文「邀请注册」与英文「Invite registration」检索。单张凭证在页面内
MAY 继续称「邀请码」。

#### Scenario: 导航与面包屑

- **WHEN** 管理员查看侧栏或进入 `/invite-registrations`
- **THEN** 侧栏条目、页面标题与面包屑均为「邀请注册」

#### Scenario: 中英文搜索

- **WHEN** 管理员在命令面板输入「邀请注册」或「Invite registration」
- **THEN** 均能命中并跳转到 `/invite-registrations`

### Requirement: 旧邀请路由不保留

`/invites` 与 `/admin/invites` MUST NOT 作为邀请注册页的 canonical 路径或兼容重定向；
访问旧路径 MUST 落入 404/NotFound。历史管理台路径收敛列表中的邀请条目 SHALL 删除。

#### Scenario: 旧路径不再收敛

- **WHEN** 请求 `/admin/invites` 或 `/invites`
- **THEN** 不被重定向到 `/invite-registrations`
