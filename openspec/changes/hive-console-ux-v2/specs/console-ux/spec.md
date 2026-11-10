# console-ux Specification (delta: hive-console-ux-v2)

## ADDED Requirements

### Requirement: 产品化页面骨架

每个登录后页面 SHALL 由统一产品骨架组成：**目的陈述**（一句话说明本页替用户完成什么）、
**唯一主操作**、**关键指标带**（可选，1–4 个带口径/上限/下一步的数字）、**内容区**、
**教学或下一步**。MUST NOT 存在只有表头与数据表、没有目的与主操作的页面。

#### Scenario: 工作台回答三个问题

- **WHEN** 用户登录后打开 `/`
- **THEN** 首屏内可见：我是谁（名字+角色人话）、我有什么（域名/通道/子账号/令牌数量与口径）、
  哪里需要注意（待办或风险，无则显式「一切正常」）、下一步可做什么（快捷动作）

#### Scenario: 列表页有主操作与空态引导

- **WHEN** 用户打开 `/tunnels` 且没有任何通道
- **THEN** 页面呈现引导式空态（标题 + 价值说明 + 「创建第一台通道」主操作），
  而非只有表头或空白

### Requirement: 数据可读化（原始标识不上一级视图）

用户界面 SHALL 优先呈现人话：状态用中文语义徽章、时间用统一格式化、对象用名称/标签；
原始 id、原始枚举、IP、`meta` JSON、`E_*` 错误码 MUST 收进「技术详情」折叠区或复制控件，
MUST NOT 作为一级信息直出。术语（serviceSlug/fqdn/frpc/TURN/PKCE/scope 等）SHALL 有中文名与
一句话解释，并通过帮助入口可达。

#### Scenario: 审计一级视图无原始 id

- **WHEN** 用户打开 `/audit`
- **THEN** 每行显示人话摘要（谁 + 做了什么 + 对象标签 + 相对时间）；原始事件 id、IP、
  `meta` JSON 仅在展开的「技术详情」中出现

#### Scenario: 错误码降级

- **WHEN** 某页请求失败返回 `E_UNAVAILABLE`
- **THEN** 首屏显示中文原因与可执行动作（重试/查看状态/联系管理员），原始错误码只在
  「技术详情」或复制入口中提供

### Requirement: 能力驱动 UI 与权限不足态

控制台 SHALL 以能力集驱动条件渲染与禁用（`can(x)` Provider 模式），MUST NOT 以身份枚举
（`role==="admin"` / `kind==="sub"`）作为唯一分支。服务端 403 MUST 呈现「权限不足」态：
缺少的能力名（人话）+ 影响说明 + 申请/返回动作；MUST NOT 被误述为「暂时无法加载」。

#### Scenario: 无能力时动作不可用

- **WHEN** 当前账号缺少 `domains:write` 能力
- **THEN** 「申请域名」主操作禁用或隐藏，并在页面提供「如何获得该能力」的说明入口

#### Scenario: 403 有归位动作

- **WHEN** 任意页面收到 403
- **THEN** 呈现权限不足态（能力名 + 说明 + 返回工作台/申请能力），而非通用错误

### Requirement: 共享交互契约单源

控制台 SHALL 使用统一共享件，MUST NOT 页内手搓等价实现：
`StatusBadge`（tone 单源）、`lib/format`（时间/相对时间/时长）、`CopyButton`/`CopyableId`、
`OneTimeSecretDialog`（一次性凭据唯一形态）、`DangerConfirm`（可逆/不可逆两级）、
`ListPageLayout`（列表页骨架、分页与移动卡片分支）、`EmptyState`/`ErrorState`（五态与错误分型）。
危险操作 MUST 全部纳入分级确认：不可逆键入资源标识，可逆给影响面说明。

#### Scenario: 一次性凭据只有一种形态

- **WHEN** 任一操作产生一次性凭据（frpc 配置/初始密码/API 令牌/邀请码）
- **THEN** 使用同一 `OneTimeSecretDialog`：字段列表 +「仅显示一次」警示 + 复制 + 完成，
  字段与文案由调用方传入，不另写对话框

#### Scenario: 危险操作无遗漏

- **WHEN** 用户执行解禁账户、整套能力保存、登出、领取 TURN 凭证
- **THEN** 均出现与后果相称的确认（可逆＝影响面说明；不可逆＝键入资源标识）

### Requirement: 实时性（SSE 主通道 + 轮询兜底）

审计新事件、通道状态与通知 SHALL 通过 SSE 秒级到达界面；断线时 SHALL 指数退避重连并降级
轮询（≤30s）；MUST NOT 以「手动刷新才可见」作为主要机制。

#### Scenario: 新事件无需刷新

- **WHEN** 用户在 `/audit` 停留期间发生一条新的审计事件
- **THEN** 数秒内列表顶部出现该事件（或出现「N 条新事件」提示并可一键载入），无需手动刷新

## MODIFIED Requirements

### Requirement: 统一全局壳层

控制台 SHALL 为所有登录后页面提供**同一套**全局壳层（侧栏 + 顶栏 + 内容区）；侧栏 MUST 为
可折叠的**任务导向分组**导航（接入/安全/成员/设置等，按用户任务而非技术分层），每项 SHALL
有一句话说明；顶栏 MUST 含作用域切换器、通知、主题切换与账户菜单。页面标题 MUST 在侧栏、
面包屑与页内 h1 三处一致（单源）。**当前作用域 MUST 在内容区有可见提示**（可关闭的上下文条）。

#### Scenario: 同一壳服务所有登录页

- **WHEN** 已登录用户依次访问 `/`、`/domains`、`/tunnels`、`/users`
- **THEN** 四页共用同一侧栏与顶栏，仅内容区不同；三处标题一致

#### Scenario: 移动端侧栏为抽屉

- **WHEN** 视口宽度 < 768px
- **THEN** 侧栏以抽屉（Sheet）呈现，顶栏保留抽屉触发钮与作用域切换器，内容区不横向溢出

#### Scenario: 作用域切换可见

- **WHEN** admin 在 `/domains` 把作用域从「我的资产」切到「全站」
- **THEN** 仍在 `/domains`，内容区出现「当前查看：全站」提示条，列表数据变为全库
