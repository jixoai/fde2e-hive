# email-identity Specification (delta: rename-accounts-host)

## MODIFIED Requirements

### Requirement: 邮箱/用户名登录

`POST /api/auth/login` SHALL 在 account.fde2e.com 统一登录中心接受 `identifier` 为 username 或
邮箱地址，大小写不敏感；邮箱解析到 active `account_emails` 对应的账号。登录 MUST NOT 要求
`loginType` 或按账号分类分流（Phase 2 的 `loginType=user|enterprise` 与 `kind='user'` 分支移除）：
internal 员工与 external 客户共用同一登录端点，external 客户无邮箱身份时以 username+密码登录；
不匹配/不存在/封禁 MUST 与密码错误返回同一 401 `invalid_credentials`（防枚举）。错误响应 MUST
统一，不得泄露账号是否存在；登录 MUST 限流并写审计。hive 管理端仅通过 accounts 登录后换取
host-only 会话，不接受密码直输。

#### Scenario: 邮箱密码登录
- **WHEN** 内部员工账号提交 `hiveowner@fde2e.com` + 正确 FDE2E 密码（无需 loginType）
- **THEN** 返回 200 并创建 accounts 域 session；审计记录标识为邮箱归一化值

#### Scenario: 不存在/封禁统一失败
- **WHEN** 邮箱不存在、账号 banned、密码错误或账号 realm 不允许该入口
- **THEN** 返回同一 401 文案；不产生成功审计

#### Scenario: 普通用户登录不走邮箱
- **WHEN** external 客户账号（无 `account_emails` 邮箱身份）以用户名+密码登录，或以邮箱形式提交该账号
- **THEN** 用户名+密码返回 200 创建 accounts 域 session；以未绑定邮箱提交返回统一 401

### Requirement: 邮箱验证码登录与找回

系统 SHALL 提供 `POST /api/auth/email/start` 与 `/verify`，以及
`POST /api/auth/password/email/start|verify`（均位于 account.fde2e.com）。验证码 MUST 为 6 位、
10 分钟有效、单次消费、最多 5 次尝试、每邮箱+IP 每小时最多 5 次；存储 MUST 为不可逆 HMAC；
start MUST 始终 202 以防枚举。本 change 中 external 客户 SHALL 无 `@fde2e.com` 邮箱身份：邮箱
验证码登录、邮箱找回密码与管理员为其添加 `@fde2e.com` 邮箱 MUST 对其拒绝（start 保持防枚举
202，verify 统一 401；管理端返回可读 400）；外部客户的真实邮箱/短信找回由独立 change 承接，
首版引导联系管理员重置。

#### Scenario: 验证码登录
- **WHEN** internal 账号 active 邮箱请求验证码并在有效期内提交正确码
- **THEN** 创建 accounts 域 session；该码立即失效；审计 `login.email.ok`

#### Scenario: 重放/超限
- **WHEN** 已消费的码再次提交，或同一邮箱超过小时限额
- **THEN** 返回统一 401/429；不创建 session；审计失败原因

#### Scenario: 普通用户无邮箱
- **WHEN** external 客户账号提交邮箱验证码登录/找回，或管理员为其添加 `@fde2e.com` 邮箱
- **THEN** 验证码 verify 返回统一 401、start 仍 202；管理端加邮箱返回 400 可读错误；`/api/auth/me` 返回 `primaryEmail:null` 与空 `emails`
