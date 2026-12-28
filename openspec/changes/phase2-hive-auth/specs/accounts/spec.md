# accounts delta

## MODIFIED Requirements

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
