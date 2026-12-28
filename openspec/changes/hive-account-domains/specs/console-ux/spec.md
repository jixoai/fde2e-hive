# console-ux Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 统一全局壳层

控制台 SHALL 按 Host 提供两个入口：`hive.fde2e.com` 是内部管理端，`accounts.fde2e.com` 是用户端；两个入口分别使用各自的一套壳层与导航，但共享同一套基础组件、材质与路由 canonical 表。管理端侧栏 MUST 为可折叠分组导航，分组为 员工管理 / 客户管理 / 应用 / 集成服务 / 系统；用户端 MUST 提供我的账户、已授权应用、注册/登录/找回密码等入口。顶栏 MUST 含作用域切换器、通知、主题切换与账户菜单。

#### Scenario: 同一壳服务所有登录页

- **WHEN** 已登录用户依次访问同一入口下的 `/`、`/domains`、`/tunnels`、`/webrtc`、`/users`
- **THEN** 该入口下页面共用同一侧栏与顶栏（品牌标识、导航分组、作用域切换器、账户菜单一致），仅内容区不同

#### Scenario: 管理端壳层

- **WHEN** 内部管理员打开 `hive.fde2e.com` 并登录
- **THEN** 可见员工管理（含员工列表/能力分配/邮箱管理/邀请注册）、客户管理、应用、集成服务、系统分组；普通员工不可见管理导航

#### Scenario: 用户端壳层

- **WHEN** 任意人类账号打开 `accounts.fde2e.com` 并登录
- **THEN** 可见我的账户、已授权应用等用户面入口，不出现员工/客户/系统管理导航

#### Scenario: 移动端侧栏为抽屉

- **WHEN** 视口宽度 < 768px
- **THEN** 侧栏以抽屉（Sheet）呈现，顶栏保留抽屉触发钮与作用域切换器，内容区不横向溢出

### Requirement: 作用域切换器与真源唯一

控制台 SHALL 提供顶栏**作用域切换器**（`我的资产` / `全站`）；`全站` MUST 仅对 internal admin 可见。
每个对象概念（域名/通道/子账号/API 令牌/审计日志/员工/客户/应用/模板）MUST 只有一个 canonical 页面，
其数据随作用域切换；MUST NOT 为同一概念维护「用户页 + 管理页」两套页面。旧管理台路径
（`/admin/accounts` 等）与旧账户管理路径 SHALL 收敛到新 canonical 路径（如 `/users` 员工、
`/customers` 客户）。

#### Scenario: 非 admin 不可见全站作用域

- **WHEN** 普通账号打开控制台
- **THEN** 作用域切换器不提供 `全站` 选项（或呈现为不可选的静态「我的资产」）

#### Scenario: 切换作用域不换页

- **WHEN** admin 在 `/tunnels` 把作用域从「我的资产」切到「全站」
- **THEN** 仍在 `/tunnels`（不跳转新路径），列表数据从本人隧道变为全库隧道

#### Scenario: 旧管理台路径收敛

- **WHEN** 请求历史路径 `/admin`、`/admin/accounts`、`/admin/domains`、
  `/admin/capabilities`、`/admin/settings`、`/admin/subaccounts`
- **THEN** 返回 308 重定向到对应 canonical 路径（如 `/admin/accounts` → `/users`，`/capabilities` → 员工管理下能力分配）

### Requirement: 产品级文案语汇

界面文案 MUST 使用产品级中文措辞，遵循统一术语表（员工/员工管理/客户/客户管理/应用/集成服务/权限模板/子账号/能力/域名/通道/API 令牌/审计日志/禁用·解禁/释放·吊销）。MUST NOT 出现开发者口吻或实现痕迹：英文枚举直出、裸标识符、占位符（「占位」「TODO」「将在后续版本开放」）、通用动词（「确定」「提交」）。一次性明文（初始密码/令牌/邀请码/frpc 配置）MUST 统一标注「仅显示一次」与安全送达提示。主体类型枚举（human/agent/internal/external）SHALL 经中文映射呈现。

#### Scenario: 无开发者口吻泄漏

- **WHEN** 检索界面文案
- **THEN** 不存在「占位」「后续版本」「TODO」等字样，且枚举值（如 `internal`）一律经中文映射呈现

#### Scenario: 一次性明文规范

- **WHEN** 展示初始密码、API 令牌明文、邀请码或 frpc 配置
- **THEN** 呈现「仅显示一次」警示、提供复制动作，且明确「关闭后无法再次查看」

## ADDED Requirements

### Requirement: 启用中应用与停止服务状态页

控制台 SHALL 在应用入口与应用页展示发布状态：`internal_only`（内部可用）、`beta`（尝鲜名单）、
`public_on`（公开）、`public_off`（停止服务）。停止服务或未获授权的应用 MUST 呈现可读的
「停止服务/未开放」状态与归位动作，不得留下死链或 500；管理员可见发布状态与切换动作。

#### Scenario: 停止服务的应用

- **WHEN** 外部客户访问已置为 public_off 的应用入口
- **THEN** 页面展示停止服务说明与返回入口，不继续调用业务接口

#### Scenario: 尝鲜名单外客户

- **WHEN** 外部客户不在 beta 名单内打开尝鲜应用
- **THEN** 显示未开放说明，后端接口同样拒绝
