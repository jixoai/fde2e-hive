# console-ux Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 统一全局壳层

控制台 SHALL 按 Host 提供两个入口：`accounts.fde2e.com` 是统一登录中心与用户端（所有人类账号登录、我的账号、已授权应用、按 realm/能力开放的自助面 tunnels/webrtc/tokens 等）；`hive.fde2e.com` 是内部管理端（仅 internal admin 可建立管理会话，承载员工管理/客户管理/企业管理/应用/权限模板/系统）。两入口分别使用各自的一套壳层与导航，但共享同一套基础组件、材质与路由 canonical 表；同一入口内 MUST NOT 存在「用户页一套壳、管理页另一套壳」。管理端侧栏 MUST 为可折叠分组导航，分组为：员工管理（员工列表、能力分配、邮箱管理、邀请注册）、客户管理、企业管理（组织/成员/角色/席位/组织授权/组织邀请）、应用（按产品应用/集成服务/业务模块分类呈现）、权限模板、系统；用户端 MUST 提供与主流消费级账号门户同构的**扁平一级导航**（不做多级分组）：`首页`（账号概览：头像/名字/用户名、可用应用快捷、常用入口）、`我的应用`（可打开的 FDE2E 应用，只显示可用/尝鲜/停止服务状态与「打开」）、`账号信息`（名字/用户名/可选联系方式；不展示 realm/actor_kind/role 等内部枚举；无工作邮箱时不显示工作邮箱）、`登录与安全`（改密码、通行密钥、登录设备、个人访问令牌（仅具 tokens:read）；工作邮箱仅账号确有工作邮箱（internal 且有 mail.basic）时出现，否则整块隐藏）、`关联的应用`（使用 FDE2E 账号登录的应用，可搜索/移除关联；无分类 tabs——数据只有一类，移除「全部/已使用 FDE2E 账号登录」筛选）、`我的组织`（仅组织成员或有待审核创建申请时可见；组织卡片简洁：名称、角色、成员数、席位进度，正常状态不加徽章；创建组织走「申请创建组织」→ 管理员审核，待审核/被拒绝（显示原因，可重新申请）/可撤销；进入组织为 成员/邀请/应用/设置 四页；管理员在 Hive 管理端审核创建申请）；另有登录/注册/改密/找回入口。用户端 MUST NOT 出现管理导航、作用域切换器或内部术语（授权范围、能力 slug、组织授权、模板、席位、主体类型、账号类型）。普通 internal 员工（非 admin）MUST NOT 进入 hive 管理端，其自助面在 accounts 用户端。两入口顶栏 MUST 含作用域切换器、通知、主题切换与账户菜单。

#### Scenario: 同一壳服务所有登录页

- **WHEN** 已登录用户依次访问同一入口下的 `/`、`/tunnels`、`/webrtc`、`/mail`、`/users`
- **THEN** 该入口内页面共用同一侧栏与顶栏（品牌标识、导航分组、作用域切换器、账户菜单一致），仅内容区不同

#### Scenario: 移动端侧栏为抽屉

- **WHEN** 视口宽度 < 768px
- **THEN** 侧栏以抽屉（Sheet）呈现，顶栏保留抽屉触发钮与作用域切换器，内容区不横向溢出

#### Scenario: 双入口壳层分流

- **WHEN** internal admin 访问 `hive.fde2e.com`，或任意人类账号访问 `accounts.fde2e.com`
- **THEN** hive 呈现管理端壳层与员工管理/客户管理/企业管理/应用/权限模板/系统导航；accounts 呈现用户端壳层与扁平一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织），不出现管理导航与作用域切换器

#### Scenario: 管理端导航分组

- **WHEN** 管理员展开 `hive.fde2e.com` 侧栏
- **THEN** 可见员工管理（含员工列表、能力分配、邮箱管理、邀请注册）、客户管理、企业管理、应用、权限模板、系统分组；应用分组内的应用目录按产品应用与集成服务分类呈现；不存在「子账号」「账户管理」旧导航名

#### Scenario: 普通内部员工使用用户端自助

- **WHEN** 普通 internal 员工（非 admin）登录 `accounts.fde2e.com`
- **THEN** 可按能力进入隧道/WebRTC/个人令牌等自助面，不出现管理导航；访问 `hive.fde2e.com` 或管理 API 被拒

### Requirement: 作用域切换器与真源唯一

控制台 SHALL 提供顶栏**作用域切换器**（`我的资产` / `全站`）；`全站` MUST 仅对 internal admin 可见（仅出现在有全站视图的页面上）。每个对象概念（域名/通道/组织成员/API 令牌/审计日志/员工/客户/组织/应用/权限模板）MUST 只有一个 canonical 页面，其数据随作用域切换；MUST NOT 为同一概念维护「用户页 + 管理页」两套页面。旧「子账号」概念已删除，统一由「组织成员」承载。旧管理台路径与旧账户管理路径 SHALL 以 308 收敛到 canonical 路径：`/admin`、`/admin/accounts` → `/users`（员工）；`/admin/capabilities` → `/capabilities`（员工管理下能力分配）；`/admin/subaccounts`、`/subaccounts` → `/orgs`（企业管理/组织成员）；`/admin/settings` → `/settings`；`/admin/mailboxes` → `/mailboxes`；`/admin/domains` → `/domains`；`/admin/oauth-clients` → `/oauth-clients`。canonical 路径包括员工 `/users`、客户 `/customers`、企业管理 `/orgs`（含组织/成员/角色/席位/组织授权/组织邀请）；应用目录 canonical 为 `/apps`（应用目录页，不冲突于既有 `/apps/<应用>` 入口页）、权限模板 canonical 为 `/permission-templates`。

#### Scenario: 非 admin 不可见全站作用域

- **WHEN** 普通账号打开控制台
- **THEN** 作用域切换器不提供 `全站` 选项（或呈现为不可选的静态「我的资产」）

#### Scenario: 切换作用域不换页

- **WHEN** admin 在 `/tunnels` 把作用域从「我的资产」切到「全站」
- **THEN** 仍在 `/tunnels`（不跳转新路径），列表数据从本人隧道变为全库隧道

#### Scenario: 旧管理台路径收敛

- **WHEN** 请求历史路径 `/admin`、`/admin/accounts`、`/admin/domains`、`/admin/capabilities`、`/admin/settings`、`/admin/subaccounts`
- **THEN** 返回 308 重定向到对应 canonical 路径（如 `/admin/accounts` → `/users` 员工、`/admin/capabilities` → `/capabilities` 能力分配、`/admin/subaccounts` → `/orgs` 企业管理）

#### Scenario: 组织成员取代子账号路径

- **WHEN** 访问旧 `/subaccounts` 或查阅管理端导航
- **THEN** `/subaccounts` 经 308 收敛到 `/orgs`；界面上不存在「子账号」页面或导航，组织成员统一在企业管理 `/orgs` 下管理

### Requirement: 页面状态矩阵

每个数据页面 MUST 覆盖五态：**加载**（与内容同形骨架）、**空**（引导式空态）、**错误**（可重试 + 人话原因）、**权限不足**（说明 + 归位动作）、**成功**（行内或 Toast 回执）。MUST NOT 出现无限骨架或静默失败。管理面页面（员工管理/客户管理/企业管理/应用/权限模板/系统）仅 internal admin 可访问；普通 internal 员工与 external 账号访问时 MUST 呈现权限不足态并归位到 accounts 用户端或总览。组织 role=member 访问组织成员、邀请、应用管理页时 MUST 呈现权限不足态（不渲染成员/邀请/应用列表），并归位到组织详情（返回成员或返回我的组织）或账户中心；界面统一使用「组织成员」措辞，不使用「子账号」。

#### Scenario: 加载态不跳动

- **WHEN** 页面数据加载中
- **THEN** 显示与最终内容同形的骨架（表格为行骨架、卡片为块骨架），布局高度稳定

#### Scenario: 空态需含引导动作

- **WHEN** 列表为空且非筛选所致
- **THEN** 呈现空态标题 + 价值说明 + 一个直达主操作的按钮（如「申请域名」「创建员工」「创建组织」）

#### Scenario: 权限不足需归位

- **WHEN** 非 admin（含普通 internal 员工或 external 账号）访问管理面页面，或组织 role=member 访问组织成员/邀请/应用管理页
- **THEN** 呈现权限不足态（标题 + 说明 + 归位动作：返回账户中心 `accounts.fde2e.com`、组织详情或我的组织；成员页不渲染成员列表/邀请列表/应用列表），而非裸错误

#### Scenario: 管理面新页面五态覆盖

- **WHEN** 打开企业管理/客户管理/应用/权限模板页面（分别处于加载中、空列表、接口失败、非 admin 访问、操作成功）
- **THEN** 依次呈现同形骨架、引导式空态、可重试错误、权限不足归位态与成功回执，无无限骨架或静默失败

### Requirement: 产品级文案语汇

界面文案 MUST 使用产品级中文措辞，遵循统一术语表（员工/员工管理/客户/客户管理/组织/成员/角色/席位/组织授权/组织邀请/集成服务/权限模板/应用/能力/域名/通道/API 令牌/审计日志/禁用·解禁/释放·吊销/停止服务）。MUST NOT 出现开发者口吻或实现痕迹：英文枚举直出、裸标识符、占位符（「占位」「TODO」「将在后续版本开放」）、通用动词（「确定」「提交」）。一次性明文（初始密码/令牌/邀请码/frpc 配置）MUST 统一标注「仅显示一次」与安全送达提示。主体枚举 SHALL 经中文映射呈现：human → 人类（人类员工/个人客户）、agent → AI 员工、internal → 内部、external → 外部；旧「子账号」措辞 MUST NOT 出现，改称「组织成员」或「席位」；应用发布状态枚举 internal_only/beta/public_on/public_off MUST 映射为 内部可用/尝鲜名单/公开/停止服务。用户端文案 MUST 使用消费级白话（`首页`、`我的应用`、`账号信息`、`登录与安全`、`关联的应用`、`我的组织`、`移除关联`），MUST NOT 出现「OIDC 授权 / 授权范围 / 能力 slug / 主体类型 / 账号类型 / 席位 / 角色」等内部术语；`我的应用` 卡片不展示能力 slug；无工作邮箱时 MUST NOT 渲染工作邮箱卡片/空态说明；组织正常状态不加徽章（徽章只用于停用/待审核等异常）。

#### Scenario: 无开发者口吻泄漏

- **WHEN** 检索界面文案
- **THEN** 不存在「占位」「后续版本」「TODO」「子账号」等字样，且枚举值（如 `internal`、`external`、`human`、`agent`、`internal_only`）一律经中文映射呈现

#### Scenario: 一次性明文规范

- **WHEN** 展示初始密码、API 令牌明文、邀请码或 frpc 配置
- **THEN** 呈现「仅显示一次」警示、提供复制动作，且明确「关闭后无法再次查看」

## ADDED Requirements

### Requirement: 启用中应用与停止服务状态页

控制台 SHALL 在用户端「我的应用」与管理端应用页展示发布状态：internal_only（内部可用）、beta（尝鲜名单）、public_on（公开）、public_off（停止服务）。用户端「我的应用」MUST 只展示当前账号可用的应用；未授权或 internal_only 的应用 MUST NOT 渲染卡片或「联系管理员开通」死路（隐藏不适用部分）。停止服务应用 MUST 呈现可读的「停止服务」状态页与返回入口，不得留下死链或 500；管理员在应用页可见发布状态、名单（主体/组织）与切换动作。

#### Scenario: 停止服务的应用

- **WHEN** 外部客户访问已置为 public_off 的应用入口
- **THEN** 页面展示停止服务说明与返回入口，不继续调用业务接口

#### Scenario: 尝鲜名单外客户

- **WHEN** 外部客户不在 beta 名单内（其所属组织也不在名单内）打开尝鲜应用
- **THEN** 显示未开放说明，后端接口同样拒绝

#### Scenario: 内部应用对外隐藏

- **WHEN** external 客户查看「我的应用」
- **THEN** 不展示 internal_only 应用与未授权应用（不出现卡片或开通引导）；直接访问入口显示未开放状态，后端接口返回 403
