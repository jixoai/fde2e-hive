# accounts Specification

## Purpose
Hive 账号体系的注册（开放/邀请/内部三种模式）、内部账号首登强改密、用户名规则、账户 schema 完整性、会话与凭证安全基线、管理面最小能力与子账号承载。

## Requirements

### Requirement: 三种注册模式

系统 SHALL 按 realm 分别提供注册策略：internal 员工仅允许管理员代开与内部邀请核销，MUST NOT 对公网提供自助注册；external 客户 SHALL 有独立的注册策略（`open | invite | closed`）并可配置，对外公开自助注册 MUST NOT 创建 `realm=internal` 账号。外部注册 MUST 落 `realm=external`、`actor_kind=human`，并按「客户默认」权限模板授予可授予能力。

#### Scenario: 开放注册

- **WHEN** 策略为 `open` 且访客提交合法 username 与密码到 `POST /api/auth/register/open`（accounts 域外部注册）
- **THEN** 建号成功（`realm=external`、`actor_kind=human`、`createdVia='open'`）并直接建立会话进入登录态；默认获得客户模板能力，不自动开工作邮箱

#### Scenario: 邀请注册核销

- **WHEN** 访客或受邀成员提交有效邀请注册凭证与合法 username/密码到 `POST /api/auth/register/invite`
- **THEN** 按邀请行 `realm`/`org_id`/`template_id` 建号（internal 邀请建 `realm=internal`，组织邀请建/加入 `realm=external` 组织成员），
  邀请 `used_count+1`、核销记录落库、预置 `grants`/模板写入该账户能力集；上述任何收尾写入失败时建号 MUST 被撤销、
  注册整体失败（all-or-nothing）——补偿含回滚邀请预占与孤儿清理；连续补偿失败时账号 MUST 被自动封禁

#### Scenario: 邀请码不可用时拒绝

- **WHEN** 邀请码不存在、已吊销、已过期或用尽
- **THEN** 注册被拒（对外统一错误文案，防枚举）；并发重复提交同一码时仅一次成功；
  依赖暂不可用（锁/连接超时等）返回 503 `E_UNAVAILABLE`，不得伪装为码无效

#### Scenario: 策略关闭

- **WHEN** external 策略为 `invite` 时调用外部开放注册接口，或 external 策略为 `closed` 时调用任何外部注册接口
- **THEN** 返回 403，不建号；internal 公网注册入口恒不可用

### Requirement: 内部注册与首登强改密

内部账号（`realm='internal'`）SHALL 仅由管理员创建或经 internal 邀请注册核销创建，MUST NOT
通过公网自助注册入口创建。管理员代开或 internal 邀请核销 MUST 以一次性初始密码建号并令
`mustChangePassword=true`、初始密码带有效期（默认 72h）；账号首次登录 MUST 被强制修改密码后
才可使用其他功能。internal 邀请 MUST 显式声明 `realm='internal'`（迁移后旧邀请不默认
internal，未使用旧邀请按外部邀请处理或吊销，见 `tasks.md` 1.2）。

#### Scenario: 管理员代开账号

- **WHEN** 管理员提交 username 创建内部账号（`realm='internal'`）
- **THEN** 返回一次性初始密码；账号 `mustChangePassword=true`、初始密码带有效期（默认 72h）

#### Scenario: 首登强改密门

- **WHEN** 持有初始密码的用户登录成功
- **THEN** 除 `GET /api/auth/me`、`POST /api/auth/logout`、`POST /api/auth/password`
  之外的**需登录业务接口**一律返回 403 `E_PASSWORD_CHANGE_REQUIRED`，直至改密成功

#### Scenario: 初始密码过期

- **WHEN** 用户在初始密码有效期过后尝试登录
- **THEN** 登录被拒并记审计；管理员可重置初始密码使其重走强改密流程

#### Scenario: 内部邀请核销建号

- **WHEN** 访客提交 `realm='internal'` 的有效邀请凭证与合法 username/密码
- **THEN** 建号 `realm='internal'`、`actor_kind='human'`（受邀请模板/能力约束），一次性初始密码并
  `mustChangePassword=true`，核销后不可重复；邀请 `realm` 非 internal 无法建出 internal 账号

### Requirement: 用户名规则（域名体系同源）

username SHALL 为小写归一后的连续字母数字串（`^[a-z0-9]{3,30}$`），SHALL 大小写不敏感
唯一，SHALL 拒绝保留字且创建后不可修改；该规则同时是 `*.site.fde2e.com` 域名分配
（`<service>-<username>`）的准入约束。

#### Scenario: 非法用户名拒绝

- **WHEN** 注册提交含特殊符号、过短/过长或保留字的用户名
- **THEN** 返回校验错误，不建号

### Requirement: 账户 schema 完整性与可演进

账户数据模型 SHALL 覆盖：账户主体（realm、actor_kind、role、status、可选联系方式字段）、凭证与会话、邀请与核销、
能力分配（个体与组织）、认证审计、系统设置。核心认证表 SHALL 以编号 SQL 固化进迁移链；
新增认证方式（邮箱/手机/第三方/二次验证/公钥等）MUST 以插件或新增表（additive）方式演进，不得要求破坏性迁移。

#### Scenario: 新认证方式接入不迁移旧数据

- **WHEN** 后续启用邮箱/短信/第三方认证或公钥凭据
- **THEN** 通过新增表/列 additive 接入，既有账户数据零改动

#### Scenario: 核心表来源可审

- **WHEN** 检查 `db/migrations` 迁移链
- **THEN** 核心账号/会话/凭证表与新增列均在编号迁移文件中可读可审，且与应用运行时一致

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

系统 SHALL 提供管理员：代开内部员工账号、创建/吊销/列出邀请注册、列出/禁用/解禁员工与客户账号、
重置初始密码、读写内部与外部注册策略、管理能力分配、管理权限模板与应用发布状态、
管理客户与组织（成员/角色/席位/组织邀请/组织授权）；全部管理动作 SHALL 落审计，且 MUST 仅对 `realm=internal` 的 admin 开放。

#### Scenario: 非管理员拒绝

- **WHEN** 非 admin 会话或 external 账号调用 `/api/admin/*`
- **THEN** 403，且记审计

#### Scenario: 管理端只列企业账号

- **WHEN** 系统存在 internal 员工账号与 external 客户账号
- **THEN** 管理员 `GET /api/admin/accounts` 默认（`realm=internal`）只返回员工账号、`realm=external` 只返回客户账号，不互相混入；`POST /api/admin/accounts` 创建的账号为 `realm=internal`；`/api/apps/magpie/accounts` 的绑定目标列表仍包含两类账号

### Requirement: 功能分配与子账号承载（schema 就绪）

账户能力分配 SHALL 由 `capability_grants` 承载（来源 manual/invite/plan/template，无价格字段）；
账户 MUST 具备 `realm`（internal/external）与 `actor_kind`（human/agent）字段，`role=admin` 仅允许 internal human；
旧 `kind`（personal/sub）与 `parentId` 字段 MUST 删除，企业成员关系由 `org_members` 与
`org_capability_grants` 承载（见 `org-management`）；
本期 SHALL 提供最小管理 API 与 `/api/auth/me` 能力回声，完整产品面由员工管理/客户管理/企业管理承接。
`/api/auth/me` 的 `account` MUST 携带 `passwordUpdatedAt`、`avatarUrl`（无头像为 null）与
`avatarUpdatedAt`（均 nullable RFC3339；见 account-avatars）。

#### Scenario: /me 回显能力

- **WHEN** 已登录用户请求 `GET /api/auth/me`
- **THEN** 返回账户信息（含 realm、actor_kind 的人话标签）、能力清单（含自身与组织继承标注）、
  `mustChangePassword` 状态与 `passwordUpdatedAt`

#### Scenario: 改密后 passwordUpdatedAt 更新

- **WHEN** 用户调用 `POST /api/auth/password` 成功后再请求 `GET /api/auth/me`
- **THEN** `account.passwordUpdatedAt` 为最近的凭证更新时间（ISO 时间，晚于改密前值）；无密码凭证的账号为 `null`

#### Scenario: /me 回显头像字段

- **WHEN** 账号已上传头像后请求 `GET /api/auth/me`
- **THEN** `account.avatarUrl` 为 `/api/avatars/{accountId}`、`account.avatarUpdatedAt` 非空 ISO 时间；未上传或已移除时为 `null`

### Requirement: 账号属性（/api/me/attributes）

Hive SHALL 提供 accounts 用户自助面的通用账号属性表 `account_attributes(account_id, key, value jsonb,
created_at, updated_at)`（主键 `(account_id, key)`，账号删除级联），并经由 `/api/me/attributes` 读写本人属性；
写入端 MUST 用服务端 allowlist 限 key（首个 key 仅 `trade_password`），MUST 校验 value shape 后落库，
MUST 拒绝任何含明文密码/KEK 的输入形态。迁移 `0058_account_attributes.sql` MUST 建表并带 key 格式
（`^[a-z][a-z0-9_.-]{0,63}$`）与 value 序列化大小（≤4096 字节）CHECK，其 Down MUST 删除该表。

#### Scenario: 设置与读取 trade_password

- **WHEN** 已登录用户以 accounts 会话 cookie 或 chat Bearer 调用 `PUT /api/me/attributes/trade_password`，
  body 为合法 PBKDF2 verifier（v=1、alg=PBKDF2-HMAC-SHA256、iterations=600000、
  salt=fde2e-trade-verifier-v1:<本人 accountId>、hash 为 43 字符 base64url(32B)）
- **THEN** 返回 200 `{key,value,updatedAt}`；`GET /api/me/attributes/trade_password` 返回同值；
  `GET /api/me/attributes` 按 key 排序含该条；响应 `Cache-Control: no-store`

#### Scenario: 删除属性幂等

- **WHEN** 用户调用 `DELETE /api/me/attributes/trade_password`
- **THEN** 已存在时 200 `{ok:true,deleted:true}`、不存在时 200 `{ok:true,deleted:false}`；删除后 GET 为 404 `E_NOT_FOUND`

#### Scenario: verifier shape 校验拒绝且不落库

- **WHEN** PUT `trade_password` 的 value 违反 v≠1、alg 不符、iterations 非整数或不在 100000..2000000、
  hash 非 43 字符 base64url 或解码不等于 32 字节、含未知字段、或序列化 >4096 字节
- **THEN** 返回 400 `E_VALIDATION` 且 `technical.details[].location` 指向 `body.value.*`；随后 GET 仍为 404

#### Scenario: salt 绑定账号与跨账号隔离

- **WHEN** 用户 B 提交 salt 为 `fde2e-trade-verifier-v1:<A 的 accountId>` 的 verifier，或读取 A 已设置的属性
- **THEN** B 的 PUT 返回 400 `E_VALIDATION`；B 的 GET A 的属性返回 404；B 的列表不含 A 的属性

#### Scenario: 未开放 key 拒绝

- **WHEN** 用户对不在 allowlist 的 key（如 avatar、TRADE_PASSWORD、foo）调用 GET/PUT/DELETE
- **THEN** 返回 400 `E_VALIDATION`，不读写任何数据

#### Scenario: 鉴权——聊天令牌可读写属性、PAT 与越权被拒

- **WHEN** 携带 chat_sessions Bearer 访问 `/api/me/attributes`；携带已撤销/过期 token；携带
  hive-audience cookie；携带 PAT/CLI 机器凭据；banned 或 mustChangePassword 账号访问
- **THEN** chat Bearer 可读写本人属性；未知/过期 token 401；hive-audience cookie 403；PAT/CLI 机器
  凭据 403 `E_FORBIDDEN`（四个操作均拒）；banned 401、mustChangePassword 403 `E_PASSWORD_CHANGE_REQUIRED`

#### Scenario: chat Bearer 不放宽其它 /api/me/*

- **WHEN** 携带 chat Bearer 访问 `/api/me/orgs`、`/api/me/apps` 等其它 `/api/me/*`
- **THEN** 返回 401/403，不被接受（仅 `/api/me/attributes` 前缀允许 chat Bearer）

#### Scenario: 审计不含属性值

- **WHEN** 成功 PUT 或 DELETE 属性
- **THEN** `audit_events` 写入 `account_attribute.set` / `account_attribute.delete`，meta 仅含
  `attributeKey` / `valueBytes`（delete 为 `deleted`），不含 value/hash/verifier 任何字段；
  审计与业务写同事务

#### Scenario: 迁移与级联

- **WHEN** 应用 0058 Up 后账号删除，或执行 Down
- **THEN** 账号删除级联删除其全部属性行；非法 key 与超 4096 字节 value 被 DB CHECK 拒绝；Down 后表不存在

#### Scenario: 入口与编码硬化

- **WHEN** 请求 `/api/me/attributes` 前缀相关路径携带编码斜杠 `%2f`/`%5c` 或 `..` 段，或 PUT 的 `hash` 为非规范 base64url，或 PUT 请求体超过 8192 字节
- **THEN** 含编码斜杠/点段的 `/api` 路径在入口被 400 `E_VALIDATION` 拒绝（`/api/apps/skills/skills/{name}` 的 `%2F` 单段技能名为唯一例外）；前缀判定单源；非规范 hash 400 不落库；超限请求 413；无效 cookie 且有效 chat Bearer 时按无 cookie 回退 chat Bearer
