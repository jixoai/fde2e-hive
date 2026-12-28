# email-identity Specification

## Purpose
TBD - created by archiving change feat-hive-email-identity. Update Purpose after archive.

## Requirements

### Requirement: 账号邮箱身份

系统 SHALL 以 `account_emails` 维护账号的邮箱身份：地址大小写不敏感、active 集合内全局
唯一；每个账号 SHOULD 有一个 primary 邮箱；邮箱身份 MUST 独立于 mailbox 生命周期，
删除 mailbox 不得自动删除登录身份。注册时 SHALL 立即写入主邮箱。

#### Scenario: 回填已有账号

- **WHEN** 迁移执行且账号已有 active mailbox
- **THEN** 该 mailbox 地址成为账号 primary 邮箱；重复执行不产生重复行

#### Scenario: 删除邮箱后仍可登录

- **WHEN** 管理员删除某账号的 mailbox，但 account_emails 仍为 active
- **THEN** 该邮箱仍可用于登录 Hive；邮件收发不可用直到重建 mailbox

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

### Requirement: 系统信发送

系统 SHALL 使用 `noreply@fde2e.com`（或配置的 `MAIL_SYSTEM_FROM`）发送验证码/找回邮件；
发送 MUST 经 Stalwart 本地域投递，日志/审计 MUST NOT 包含验证码明文；发送失败 MUST 可观测
且不泄露给未认证调用方。

#### Scenario: 本地域验证码投递

- **WHEN** 请求发送验证码到 `@fde2e.com` 邮箱
- **THEN** 邮件进入该邮箱 INBOX；API 不等待外部中继；日志只有 message-id/状态

### Requirement: 邮箱密码跟随 Hive 密码

系统 SHALL 默认让邮箱密码跟随 Hive 登录密码（`mailboxes.password_follows_hive` 默认 true）：
Hive 密码登录成功或改密成功后，若账号有 active mailbox 且 follow=true，SHALL 把刚验证的
明文同步到 Stalwart 并更新 `password_set_at`。同步失败 MUST NOT 阻塞登录/改密，只记录/审计，
并在下次 Hive 密码登录重试；接受「邮箱密码泄露即 Hive 密码泄露」的风险。

#### Scenario: 首次登录即可用同一密码登录 Webmail

- **WHEN** 账号有 active mailbox 且 `password_follows_hive=true`，用户第一次用
  正确的 Hive 密码登录
- **THEN** Stalwart 账户密码被同步为该 Hive 密码；`password_set_at` 更新；
  Webmail/IMAP 可直接用同一密码登录

#### Scenario: 同步失败不阻塞登录

- **WHEN** Stalwart 暂时不可用但 Hive 密码校验成功
- **THEN** 登录仍返回 200 并建立会话；写 `mail.password.sync.fail` 审计；
  下一次 Hive 密码登录再次尝试同步

#### Scenario: 独立邮箱密码不被覆盖

- **WHEN** 用户以 manual/random 模式设置邮箱密码（follow=false）后修改 Hive 密码
- **THEN** 邮箱密码保持不变；用户可再次选择 follow_hive 恢复同步

### Requirement: 邮箱密码模式与管理员重置

自助 `POST /api/mail/me/password` SHALL 支持 `mode=follow_hive|random|manual`：
follow 校验当前 Hive 密码后同步并置 follow=true，不返回明文；random 生成一次性密码并置
follow=false，明文只返回一次；manual 校验两次一致与策略后置 follow=false，不返回明文；
缺省等价 random。管理员重置 SHALL 只允许 random|manual，MUST NOT 使用 follow_hive；
任何模式明文 MUST NOT 落库、写日志或写审计。

#### Scenario: manual 校验

- **WHEN** manual 模式两次密码不一致或不足 10 位
- **THEN** 返回 400 E_VALIDATION，邮箱密码不变；响应不回显明文
