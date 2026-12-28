# accounts Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 三种注册模式

系统 SHALL 按 realm 分别提供注册策略：internal 员工仅允许管理员代开与内部邀请核销，MUST NOT 对公网提供自助注册；external 客户 SHALL 有独立的注册策略（`open | invite | closed`）并可配置，对外公开自助注册 MUST NOT 创建 `realm=internal` 账号。外部注册 MUST 落 `realm=external`、`actor_kind=human`，并按「客户默认」权限模板授予可授予能力。

#### Scenario: 开放注册

- **WHEN** 策略为 `open` 且访客提交合法 username 与密码到 `POST /api/auth/register/open`（accounts 域外部注册）
- **THEN** 建号成功（`realm=external`、`actor_kind=human`、`createdVia='open'`）并直接建立会话进入登录态；默认获得客户模板能力，不自动开工作邮箱

#### Scenario: 邀请注册核销

- **WHEN** 访客提交有效 internal 邀请码与合法 username/密码到 `POST /api/auth/register/invite`
- **THEN** 建号成功（`realm=internal`、`createdVia='invite'`）；邀请 `used_count+1`、核销记录落库、
  预置 `grants`/模板写入该账户能力集；上述任何收尾写入失败时，建号 MUST 被撤销、
  注册整体失败（all-or-nothing）——补偿含回滚邀请预占与孤儿清理；连续补偿失败时
  账号 MUST 被自动封禁

#### Scenario: 邀请码不可用时拒绝

- **WHEN** 邀请码不存在、已吊销、已过期或用尽
- **THEN** 注册被拒（对外统一错误文案，防枚举）；并发重复提交同一码时仅一次成功；
  依赖暂不可用（锁/连接超时等）返回 503 `E_UNAVAILABLE`，不得伪装为码无效

#### Scenario: 策略关闭

- **WHEN** external 策略为 `invite` 时调用外部开放注册接口，或 external 策略为 `closed` 时调用任何外部注册接口
- **THEN** 返回 403，不建号；internal 公网注册入口恒不可用

### Requirement: 管理面最小能力

系统 SHALL 提供管理员：代开内部员工账号、创建/吊销/列出邀请注册、列出/禁用/解禁员工与客户账号、
重置初始密码、读写内部与外部注册策略、分配/回收能力、管理权限模板与应用发布状态、
管理客户与企业席位；全部管理动作 SHALL 落审计，且 MUST 仅对 `realm=internal` 的 admin 开放。

#### Scenario: 非管理员拒绝

- **WHEN** 非 admin 会话或 external 账号调用 `/api/admin/*`
- **THEN** 403，且记审计

### Requirement: 功能分配与子账号承载（schema 就绪）

账户能力分配 SHALL 由 `capability_grants` 承载（来源 manual/invite/plan/template，无价格字段）；
子账号 SHALL 由 `account_kind='sub'` ＋ `parentAccountId` 承载并归属 external 企业主账号；
账户 MUST 具备 `realm`（internal/external）、`actor_kind`（human/agent）、`account_kind`（personal/sub）字段，`role=admin` 仅允许 internal human；
本期 SHALL 提供最小管理 API 与 `/api/auth/me` 能力回声，完整产品面由员工管理/客户管理承接。

#### Scenario: /me 回显能力

- **WHEN** 已登录用户请求 `GET /api/auth/me`
- **THEN** 返回账户信息（含 realm、actor_kind 的人话标签）、能力清单与 `mustChangePassword` 状态
