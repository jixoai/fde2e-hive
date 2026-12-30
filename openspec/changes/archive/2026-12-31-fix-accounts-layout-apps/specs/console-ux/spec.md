# console-ux Specification (delta: fix-accounts-layout-apps)

## MODIFIED Requirements

### Requirement: 统一全局壳层

控制台 SHALL 按 Host 提供两个入口：`account.fde2e.com` 是统一登录中心与用户端（人类账号登录、我的账号、已授权应用等消费级自助面，见「用户端扁平一级导航」）；`hive.fde2e.com` 是内部管理端（仅 internal admin 可建立管理会话，承载员工管理/客户管理/企业管理/应用/权限模板/系统）。两入口各有壳层与导航但共享基础组件、材质与路由 canonical 表；同一入口内 MUST NOT 存在「用户页一套壳、管理页另一套壳」。管理端侧栏 MUST 为可折叠分组导航：员工管理、客户管理、企业管理、应用、权限模板、系统（分组条目见「管理端导航分组」场景）；hive 顶栏 MUST 含作用域切换器、搜索、通知、主题切换与账户菜单；accounts 顶栏 MUST 仅含搜索、通知、主题切换与账户菜单，无作用域切换器。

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

- **WHEN** internal admin 打开 `account.fde2e.com` 顶栏账户菜单
- **THEN** 菜单出现「Hive 管理端」入口并可跳转到 hive 管理端；非 internal 或非 admin 账号不出现该入口

#### Scenario: 用户端顶栏无作用域切换器

- **WHEN** 任意账号打开 `account.fde2e.com`
- **THEN** 顶栏仅有搜索、通知、主题切换与账户菜单，不出现作用域切换器（作用域切换器仅在 hive 管理端顶栏）

### Requirement: 主体枚举映射与用户端文案边界

主体枚举 SHALL 经中文映射呈现：human → 人类（人类员工/个人客户）、agent → AI 员工、internal → 内部、external → 外部；旧「子账号」措辞 MUST NOT 出现，改称「组织成员」或「席位」；应用发布状态枚举在管理端应用页与管理端目录 MUST 映射为 内部可用/尝鲜名单/公开/停止服务；accounts 用户端「我的应用」卡片 MUST 使用消费级短标签：public_on → 「可用」（普通文本）、beta → 「尝鲜」（info 徽标）、public_off → 「停止服务」（warning 徽标）、internal_only 不显示徽标（且对 external 隐藏）；首页快捷卡：beta → 「尝鲜」（info 徽标）、public_off → 「停止服务」（warning 徽标），public_on/internal_only 不显示状态徽标。用户端文案 MUST 使用消费级白话（`首页`、`我的应用`、`账号信息`、`登录与安全`、`关联的应用`、`我的组织`、`移除关联`），MUST NOT 出现「OIDC 授权 / 授权范围 / 能力 slug / 主体类型 / 账号类型 / 席位 / 角色」等内部术语；`我的应用` 卡片不展示能力 slug；无工作邮箱时 MUST NOT 渲染工作邮箱卡片/空态说明；组织正常状态不加徽章（徽章只用于停用/待审核等异常）。`我的应用` 卡片 MUST 呈现应用图标（`AppIcon`：图标库名称路由图或 lucide 单色字形兜底）、名称、状态行与打开/查看状态按钮，MUST NOT 展示描述长句或能力 slug；首页 MUST 为 hero（头像/名字/用户名）+ 图标化应用快捷卡 + 常用入口。

#### Scenario: 无开发者口吻泄漏

- **WHEN** 检索界面文案
- **THEN** 不存在「占位」「后续版本」「TODO」「子账号」等字样，且枚举值（如 `internal`、`external`、`human`、`agent`、`internal_only`）一律经中文映射呈现

### Requirement: 启用中应用与停止服务状态页

控制台 SHALL 在用户端「我的应用」与管理端应用页展示发布状态：管理端应用页按枚举标签展示 internal_only（内部可用）、beta（尝鲜名单）、public_on（公开）、public_off（停止服务）；accounts 用户端「我的应用」卡片按消费级短标签展示：public_on → 「可用」（普通文本）、beta → 「尝鲜」（info 徽标）、public_off → 「停止服务」（warning 徽标）、internal_only 不显示徽标；首页快捷卡：beta → 「尝鲜」（info 徽标）、public_off → 「停止服务」（warning 徽标），public_on/internal_only 不显示状态徽标。用户端「我的应用」MUST 只展示当前账号可用的应用；未授权或 internal_only 的应用 MUST NOT 渲染卡片或「联系管理员开通」死路（隐藏不适用部分）。停止服务应用 MUST 呈现可读的「停止服务」状态页与返回入口，不得留下死链或 500；管理员在应用页可见发布状态、名单（主体/组织）与切换动作。

#### Scenario: 停止服务的应用

- **WHEN** 外部客户访问已置为 public_off 的应用入口
- **THEN** 页面展示停止服务说明与返回入口，不继续调用业务接口

#### Scenario: 尝鲜名单外客户

- **WHEN** 外部客户不在 beta 名单内（其所属组织也不在名单内）打开尝鲜应用
- **THEN** 显示未开放说明，后端接口同样拒绝

#### Scenario: 内部应用对外隐藏

- **WHEN** external 客户查看「我的应用」
- **THEN** 不展示 internal_only 应用与未授权应用（不出现卡片或开通引导）；直接访问入口显示未开放状态，后端接口返回 403

## ADDED Requirements

### Requirement: 内容容器宽度与登录与安全两栏

控制台壳层非 webmail 内容区 MUST 置于居中受限容器（最大宽度＝`--container-page-wide` 71.5rem／1144px，
两侧自适应留白），MUST NOT 随视口拉满至无界宽度。accounts `登录与安全`（`/account/security`）MUST 为
两栏结构：`≥1024px` 并排两列（左列＝通行密钥卡＋访问令牌卡（仅 `tokens:read`）；右列＝密码状态卡＋工作
邮箱卡（仅确有工作邮箱且 `mail.basic`））；`<1024px` 单列且通行密钥列在前。密码卡 MUST 是状态卡：显示
「上次更新于 <日期>」＋「修改密码」按钮，点击就地展开表单，成功后就地显示「密码已更新」；通行密钥卡
MUST NOT 常驻名称输入框（点击添加后才展开）。

#### Scenario: 1440 视口下内容不被拉满

- **WHEN** 打开 `https://account.fde2e.com/account/security`（1440×900）
- **THEN** 内容区（含卡片与输入框）宽度不超过 1144px 且水平居中；页面无横向溢出

#### Scenario: 两栏与窄屏折叠

- **WHEN** 视口宽度 ≥1024px 或 390×844 打开 `登录与安全`
- **THEN** 宽屏下「通行密钥/访问令牌」列与「密码/工作邮箱」列并排等宽；窄屏下单列且通行密钥卡排在密码卡之前

#### Scenario: 密码状态卡的就地展开与提交

- **WHEN** 用户点击「修改密码」并提交合法的当前密码/新密码/确认新密码
- **THEN** 卡片展开表单 → 调用 `POST /api/auth/password` → 成功后就地显示「密码已更新」且「上次更新于」随新
  `passwordUpdatedAt` 更新；取消收起表单不发请求；校验失败给出可读错误
