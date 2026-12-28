# email-identity delta

## MODIFIED Requirements

### Requirement: 邮箱/用户名登录

`POST /api/auth/login` SHALL 接受 `identifier` 为 username 或邮箱地址，大小写不敏感；
邮箱解析到 active account_email 对应的账号。请求 MUST 提供 `loginType`（`user|enterprise`）：
`user` 只匹配 `kind='user'` 普通用户，`enterprise` 只匹配 `kind IN ('personal','sub')` 企业账号；
不匹配 MUST 与密码错误返回同一 401 `invalid_credentials`（防枚举）。错误响应 MUST 统一，
不得泄露账号是否存在；登录 MUST 限流并写审计。

#### Scenario: 邮箱密码登录
- **WHEN** 企业账号提交 `hiveowner@fde2e.com` + 正确 Hive 密码且 `loginType=enterprise`
- **THEN** 返回 200 并创建 session；审计记录标识为邮箱归一化值

#### Scenario: 不存在/封禁统一失败
- **WHEN** 邮箱不存在、账号 banned、密码错误或 `loginType` 与账号 kind 不匹配
- **THEN** 返回同一 401 文案；不产生成功审计

#### Scenario: 普通用户登录不走邮箱
- **WHEN** `kind='user'` 普通用户以用户名+密码且 `loginType=user` 登录
- **THEN** 返回 200 创建 session；以 `loginType=enterprise` 提交同一账号返回 401

### Requirement: 邮箱验证码登录与找回

系统 SHALL 提供 `POST /api/auth/email/start` 与 `/verify`，以及
`POST /api/auth/password/email/start|verify`。验证码 MUST 为 6 位、10 分钟有效、单次消费、
最多 5 次尝试、每邮箱+IP 每小时最多 5 次；存储 MUST 为不可逆 HMAC；start MUST 始终 202
以防枚举。`kind='user'` 普通用户 SHALL 无邮箱能力：邮箱验证码登录、找回密码与管理员
添加邮箱 MUST 对其拒绝（start 保持防枚举 202，verify 统一 401；管理端返回可读 400）。

#### Scenario: 验证码登录
- **WHEN** active 邮箱请求验证码并在有效期内提交正确码
- **THEN** 创建 session；该码立即失效；审计 `login.email.ok`

#### Scenario: 重放/超限
- **WHEN** 已消费的码再次提交，或同一邮箱超过小时限额
- **THEN** 返回统一 401/429；不创建 session；审计失败原因

#### Scenario: 普通用户无邮箱
- **WHEN** `kind='user'` 账号提交邮箱验证码登录或管理员为其添加邮箱
- **THEN** 验证码 verify 返回统一 401、start 仍 202；管理端加邮箱返回 400 可读错误；`/api/auth/me` 返回 `primaryEmail:null` 与空 `emails`
