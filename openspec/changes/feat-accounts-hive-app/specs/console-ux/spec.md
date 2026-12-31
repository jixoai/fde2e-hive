# console-ux Specification (delta: feat-accounts-hive-app)

## MODIFIED Requirements

### Requirement: 统一全局壳层

控制台 SHALL 按 Host 提供两个入口：`account.fde2e.com` 是统一登录中心与用户端（人类账号登录、我的账号、已授权应用等消费级自助面，见「用户端扁平一级导航」）；`hive.fde2e.com` 是内部管理端（所有 internal 账号（human 与 agent）可建立会话并使用按能力开放的应用自助页；员工管理/客户管理/企业管理/应用目录/权限模板/系统等管理组仅 internal admin 可用）。两入口各有壳层与导航但共享基础组件、材质与路由 canonical 表；同一入口内 MUST NOT 存在「用户页一套壳、管理页另一套壳」。管理端侧栏 MUST 为可折叠分组导航：员工管理、客户管理、企业管理、应用、权限模板、系统（分组条目见「管理端导航分组」场景）；非 admin 的 internal 员工在 hive 侧栏只看到「应用」组中能力门通过的条目（隧道/WebRTC/域名管理/工作邮箱/交易等），管理组整组隐藏；hive 顶栏 MUST 含作用域切换器、搜索、通知、主题切换与账户菜单；accounts 顶栏 MUST 仅含搜索、通知、主题切换与账户菜单，无作用域切换器。

#### Scenario: 同一壳服务所有登录页

- **WHEN** 已登录用户依次访问同一入口下的 `/`、`/tunnels`、`/webrtc`、`/mail`、`/users`
- **THEN** 该入口内页面共用同一侧栏与顶栏（品牌标识、导航分组、账户菜单一致；作用域切换器仅在 hive 管理端顶栏，accounts 无），仅内容区不同

#### Scenario: 移动端侧栏为抽屉

- **WHEN** 视口宽度 < 768px
- **THEN** 侧栏以抽屉（Sheet）呈现，顶栏保留抽屉触发钮（hive 顶栏另保留作用域切换器；accounts 无），内容区不横向溢出

#### Scenario: 管理端导航分组

- **WHEN** 管理员展开 `hive.fde2e.com` 侧栏
- **THEN** 可见员工管理（含员工列表、能力分配、邮箱管理、邀请注册）、客户管理、企业管理、应用、权限模板、系统分组；应用分组内含应用目录、短信服务、阿里云 RAM、域名管理、隧道、WebRTC、工作邮箱、Chat 应用、Magpie 服务、积分管理、交易等；系统分组内含 OIDC 应用、API 令牌、审计日志、注册策略；不存在「子账号」「账户管理」旧导航名

#### Scenario: 用户端账户菜单的 Hive 管理端入口

- **WHEN** internal 账号打开 `account.fde2e.com` 顶栏账户菜单
- **THEN** 菜单出现「Hive 管理端」入口并可跳转到 hive 管理端；external 账号不出现该入口

#### Scenario: 用户端顶栏无作用域切换器

- **WHEN** 任意账号打开 `account.fde2e.com`
- **THEN** 顶栏仅有搜索、通知、主题切换与账户菜单，不出现作用域切换器（作用域切换器仅在 hive 管理端顶栏）


### Requirement: 用户端边界与内部术语排他

用户端 MUST NOT 出现管理导航、作用域切换器或内部术语（授权范围、能力 slug、组织授权、模板、席位、主体类型、账号类型）。普通 internal 账号（非 admin）可进入 hive 管理端使用其能力门通过的应用自助页（管理组仍仅 admin）；accounts 用户端保持消费级扁平导航。

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 账号（非 admin）登录 `account.fde2e.com`
- **THEN** 用户端不出现管理导航；可按能力经「Hive」应用进入 hive 管理端使用隧道/WebRTC/域名/工作邮箱/交易等应用自助页；访问 management 组页面与 `/api/admin/*` 被拒并呈现权限不足态

#### Scenario: 普通内部员工使用 hive 应用自助

- **WHEN** 普通 internal 账号（非 admin）登录 `account.fde2e.com`
- **THEN** 用户端不出现管理导航；可按能力经「Hive」应用进入 hive 管理端使用隧道/WebRTC/域名/工作邮箱/交易等应用自助页；访问 management 组页面与 `/api/admin/*` 被拒并呈现权限不足态


### Requirement: 用户端应用卡片与首页版式

accounts 用户端 `我的应用` 卡片 MUST 使用消费级短标签：public_on → 「可用」（普通文本）、beta →
「尝鲜」（info 徽标）、public_off → 「停止服务」（warning 徽标）、internal_only 不显示徽标（且对
external 隐藏）；首页快捷卡：beta → 「尝鲜」（info 徽标）、public_off → 「停止服务」（warning
徽标），public_on/internal_only 不显示状态徽标。卡片 MUST 呈现应用图标（`AppIcon`：图标库名称路由图
或 lucide 单色字形兜底）、名称、状态行与打开/查看状态按钮，MUST NOT 展示描述长句或能力 slug。internal 账号的「我的应用」与首页快捷卡 MUST 把 hive 托管的控制台页面（交易/隧道/WebRTC/域名/工作邮箱/访问令牌/应用目录等）聚合为单一「Hive」应用卡（打开跳 `https://hive.fde2e.com/`），不再逐条列出这些页面；外站产品应用（Chat）保留各自卡片；external 账号不渲染「Hive」卡，也不渲染任何 hive 控制台页面卡片（服务端若仍返回无法打开的 hive 控制台 key，前端按入口解析为不可用并整卡不渲染，不出现「可用」却无打开按钮的死链卡）；「登录与安全」的访问令牌卡仅 internal 且 `tokens:read` 时渲染（external 即使有遗留能力也不显示，因为 hive `/tokens` 不可达）。首页
MUST 为 hero（头像 72px / 名字 / 用户名）+ 图标化应用快捷卡 + 常用入口；无工作邮箱时 MUST NOT 渲染
工作邮箱卡片/空态说明；组织正常状态不加徽章（徽章只用于停用/待审核等异常）。

#### Scenario: 用户端状态标签与卡片内容

- **WHEN** external 客户打开 accounts「我的应用」
- **THEN** public_on 卡片显示「可用」文本、beta 显示「尝鲜」info 徽标、public_off 显示「停止服务」warning 徽标且按钮为「查看状态」，卡片含图标 tile、名称与打开按钮，不显示描述长句与能力 slug

#### Scenario: 首页快捷卡徽标

- **WHEN** 同一客户打开 accounts 首页
- **THEN** 快捷卡仅 beta 显示「尝鲜」徽标、public_off 显示「停止服务」徽标，public_on 不显示状态徽标；页面为 hero（头像/名字/用户名）+ 图标化快捷卡 + 常用入口（修改密码/通行密钥）

#### Scenario: internal 用户的「我的应用」聚合为单一 Hive 应用

- **WHEN** internal 账号（admin 或普通员工）打开 accounts「我的应用」或首页
- **THEN** 显示一张「Hive」应用卡（图标 tile 用 lucide 字形兜底，打开跳 `https://hive.fde2e.com/`）与 Chat 等外站产品应用卡；不再出现 交易/隧道/WebRTC/域名/工作邮箱/令牌/应用目录 等独立卡片与 `/pay` 等 accounts 域控制台链接

#### Scenario: external 的 hive 控制台应用与访问令牌卡

- **WHEN** external 账号打开 accounts「我的应用」、首页或「登录与安全」
- **THEN** 不出现「Hive」卡，也不出现任何无法打开的 hive 控制台应用卡（如服务端残留的 `pay`/`domains`/`tunnels`）；「登录与安全」不出现访问令牌卡（即使有遗留 `tokens:read`），因为入口指向的 hive `/tokens` 对 external 不可达

