# accounts Specification

## Purpose
TBD - created by archiving change accounts-registration. Update Purpose after archive.

## Requirements

### Requirement: 三种注册模式

系统 SHALL 提供开放、邀请、内部三种注册方式，注册策略（`open | invite | closed`）SHALL
可由管理员配置，注册事实（`createdVia` 与邀请核销记录）SHALL 落库可审计。开放/邀请注册
SHALL 创建 `kind='user'` 的普通用户账号（无邮箱身份，不写 `account_emails`）；普通用户
SHOULD 能使用基本应用登录与 Passkey 登录。

#### Scenario: 开放注册

- **WHEN** 策略为 `open` 且访客提交合法 username 与密码到 `POST /api/auth/register/open`
- **THEN** 建号成功（`createdVia='open'`、`kind='user'`、不写 `account_emails`）并直接建立会话进入登录态

#### Scenario: 邀请注册核销

- **WHEN** 访客提交有效邀请码与合法 username/密码到 `POST /api/auth/register/invite`
- **THEN** 建号成功（`createdVia='invite'`、`kind='user'`）；邀请 `used_count+1`、核销记录落库、
  预置 `grants` 写入该账户能力集；上述任何收尾写入失败时，建号 MUST 被撤销、
  注册整体失败（all-or-nothing）——补偿含回滚邀请预占与孤儿清理；连续补偿失败时
  账号 MUST 被自动封禁

#### Scenario: 邀请码不可用时拒绝

- **WHEN** 邀请码不存在、已吊销、已过期或用尽
- **THEN** 注册被拒（对外统一错误文案，防枚举）；并发重复提交同一码时仅一次成功；
  依赖暂不可用（锁/连接超时等）返回 503 `E_UNAVAILABLE`，不得伪装为码无效

#### Scenario: 策略关闭

- **WHEN** 策略为 `invite` 时调用开放注册接口，或策略为 `closed` 时调用任何注册接口
- **THEN** 返回 403，不建号

### Requirement: 内部注册与首登强改密

内部账号 SHALL 仅由管理员创建，初始密码由系统生成且仅展示一次，SHALL 具有有效期；
该账号首次登录 MUST 被强制修改密码后才可使用其他功能。

#### Scenario: 管理员代开账号

- **WHEN** 管理员提交 username 创建账号
- **THEN** 返回一次性初始密码；账号 `mustChangePassword=true`、初始密码带有效期（默认 72h）

#### Scenario: 首登强改密门

- **WHEN** 持有初始密码的用户登录成功
- **THEN** 除 `GET /api/auth/me`、`POST /api/auth/logout`、`POST /api/auth/password`
  之外的**需登录业务接口**一律返回 403 `E_PASSWORD_CHANGE_REQUIRED`，直至改密成功

#### Scenario: 初始密码过期

- **WHEN** 用户在初始密码有效期过后尝试登录
- **THEN** 登录被拒并记审计；管理员可重置初始密码使其重走强改密流程

### Requirement: 用户名规则（域名体系同源）

username SHALL 为小写归一后的连续字母数字串（`^[a-z0-9]{3,30}$`），SHALL 大小写不敏感
唯一，SHALL 拒绝保留字且创建后不可修改；该规则同时是 `*.site.fde2e.com` 域名分配
（`<service>-<username>`）的准入约束。

#### Scenario: 非法用户名拒绝

- **WHEN** 注册提交含特殊符号、过短/过长或保留字的用户名
- **THEN** 返回校验错误，不建号

### Requirement: 账户 schema 完整性与可演进

账户数据模型 SHALL 一次覆盖：账户主体（含子账号承载字段）、凭证与会话（认证引擎核心表）、
邀请与核销、能力分配、认证审计、系统设置。核心认证表 SHALL 由认证引擎拥有并以生成的 SQL
**固化进编号迁移链**（引擎锁精确补丁版本、升级走显式迁移）；新增认证方式（邮箱/手机/第三方/
二次验证等）MUST 以引擎插件或新增表（additive）方式演进，不得要求破坏性迁移。

#### Scenario: 新认证方式接入不迁移旧数据

- **WHEN** 后续启用邮箱或第三方认证
- **THEN** 通过引擎插件/新增表 additive 接入，既有账户数据零改动

#### Scenario: 核心表来源可审

- **WHEN** 检查 `db/migrations` 迁移链
- **THEN** 引擎核心表与插件列的建表 SQL 均在编号迁移文件中可读可审，且与应用运行时一致

### Requirement: 会话与凭证安全基线

密码 SHALL 以 argon2id 存储；会话令牌 SHALL 高熵（32 字节）；会话 cookie SHALL 为
`httpOnly; SameSite=Lax; Secure`（本地 http 除外）；登录与注册 SHALL 有限流；登录失败 SHALL
使用统一文案不泄露账号存在性；改密成功 SHALL 吊销该账户其他会话，且系统 MUST NOT 启用会使
吊销延迟的会话缓存（cookieCache）。

#### Scenario: 会话吊销

- **WHEN** 用户完成改密
- **THEN** 同一账户的其他全部会话立即失效（401），当前会话继续有效

#### Scenario: 策略门不可绕过

- **WHEN** 直接请求认证引擎的原生注册/登录端点路径
- **THEN** 一律不可达（404/405——对外只暴露薄封装契约，防止绕过注册策略与审计）

### Requirement: 管理面最小能力

系统 SHALL 提供管理员：代开内部账号、创建/吊销/列出邀请注册、列出/禁用/解禁账户、
重置初始密码、读写注册策略、分配/回收能力；全部管理动作 SHALL 落审计。管理端
`/api/admin/accounts` 列表与代开 SHALL 只作用于企业账号（`kind IN ('personal','sub')`）。
`/api/apps/magpie/accounts` 的账号简报 SHALL 仍包含普通用户（Magpie 绑定/余额分发目标）。

#### Scenario: 非管理员拒绝

- **WHEN** 非 admin 会话调用 `/api/admin/*`
- **THEN** 403，且记审计

#### Scenario: 管理端只列企业账号

- **WHEN** 存在 `kind='user'` 普通用户与企业账号
- **THEN** 管理员 `GET /api/admin/accounts` 只返回 `personal/sub`；`POST /api/admin/accounts` 创建的账号为 `kind='personal'`；Magpie 绑定目标列表包含两类账号

### Requirement: 功能分配与子账号承载（schema 就绪）

账户能力分配 SHALL 由 `account_capabilities` 承载（来源 manual/invite/plan，无价格字段）；
子账号（域名/配额容器）SHALL 由账户扩展字段 `kind='sub'` ＋ `parentAccountId` 承载；
本期 SHALL 仅提供最小管理 API 与 `/api/auth/me` 能力回声，完整产品面留后续 change。

#### Scenario: /me 回显能力

- **WHEN** 已登录用户请求 `GET /api/auth/me`
- **THEN** 返回账户信息、能力清单与 `mustChangePassword` 状态
