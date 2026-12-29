# email-identity Specification

## Purpose
账号邮箱身份能力：account_emails 绑定与唯一性、邮箱/用户名登录、邮箱验证码登录与找回密码、系统信发送、邮箱密码与 Hive 密码/管理员重置的联动。

## Requirements

### Requirement: 账号邮箱身份

系统 SHALL 以 `account_emails` 维护账号的邮箱身份：地址大小写不敏感、active 集合内全局
唯一；每个账号 SHOULD 有一个 primary 邮箱；邮箱身份 MUST 独立于 mailbox 生命周期，
删除 mailbox 不得自动删除登录身份。内部员工（含 AI 员工账号）注册或开通时 SHALL 立即写入
主邮箱；external 外部客户 MUST NOT 自动写入 `@fde2e.com` 工作邮箱作为 `account_emails`
登录身份，也不自动开通工作邮箱。外部客户找回密码首版 SHALL 走管理员重置（UI 给出明确引导），
真实邮箱/短信自助找回由独立 change 承接，本 change MUST NOT 实现外部自助找回。

#### Scenario: 回填已有账号

- **WHEN** 迁移执行且账号已有 active mailbox
- **THEN** 该 mailbox 地址成为账号 primary 邮箱；重复执行不产生重复行

#### Scenario: 删除邮箱后仍可登录

- **WHEN** 管理员删除某账号的 mailbox，但 account_emails 仍为 active
- **THEN** 该邮箱仍可用于登录账号中心/Hive；邮件收发不可用直到重建 mailbox

#### Scenario: 外部客户注册不绑工作邮箱

- **WHEN** external 客户在 accounts 域完成注册
- **THEN** 不自动创建 `@fde2e.com` 的 `account_emails` 记录，不自动开通工作邮箱

#### Scenario: 外部客户找回走管理员重置

- **WHEN** external 客户忘记密码并请求找回
- **THEN** 页面引导联系管理员重置，不发起 `@fde2e.com` 邮箱验证码找回；
  本 change 不提供外部自助找回

### Requirement: 邮箱/用户名登录

`POST /api/auth/login` SHALL 在 accounts.fde2e.com 统一登录中心接受 `identifier` 为 username 或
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
`POST /api/auth/password/email/start|verify`（均位于 accounts.fde2e.com）。验证码 MUST 为 6 位、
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

### Requirement: 系统信发送

系统 SHALL 使用 `noreply@fde2e.com`（或配置的 `MAIL_SYSTEM_FROM`）发送验证码/找回邮件；
发送 MUST 经 Stalwart 本地域投递，日志/审计 MUST NOT 包含验证码明文；发送失败 MUST 可观测
且不泄露给未认证调用方。

#### Scenario: 本地域验证码投递

- **WHEN** 请求发送验证码到 `@fde2e.com` 邮箱
- **THEN** 邮件进入该邮箱 INBOX；API 不等待外部中继；日志只有 message-id/状态

### Requirement: 邮箱密码跟随 Hive 密码

系统 MUST NOT 让邮箱密码跟随或自动同步 FDE2E 登录密码，SHALL 移除
`mailboxes.password_follows_hive` 行为：邮箱凭据 SHALL 为每邮箱独立的随机 app password，
创建或重置时一次性展示明文，库内不保存明文，Stalwart 侧保存认证凭据。Hive 登录成功、
改密成功 MUST NOT 向邮件引擎同步密码，MUST NOT 因邮件引擎失败影响账号侧。自助重置邮箱密码
SHALL 校验当前 FDE2E 密码或会话并生成新随机邮箱 app password（一次性展示）；不再提供
`mode=follow_hive`。（标题保留历史名，语义以本段为准：独立 app password。）

#### Scenario: 首次登录即可用同一密码登录 Webmail

- **WHEN** 历史账号存在 `password_follows_hive=true` 且未重置为独立密码
- **THEN** 迁移后该字段移除/视为 false；首次 FDE2E 密码登录不再自动同步 FDE2E 密码到 Stalwart；
  Webmail/IMAP 需使用单独重置得到的 app password

#### Scenario: 同步失败不阻塞登录

- **WHEN** FDE2E 密码登录成功但邮件引擎不可用
- **THEN** 登录仍返回 200 并建立会话；不再尝试密码同步，不写密码同步审计

#### Scenario: 独立邮箱密码不被覆盖

- **WHEN** 用户以 manual/random 模式设置邮箱密码后修改 FDE2E 密码
- **THEN** 邮箱密码保持不变；不存在 follow_hive 恢复同步路径

#### Scenario: 重置邮箱密码为独立随机串

- **WHEN** 用户以正确 FDE2E 密码请求重置邮箱密码
- **THEN** 生成新的随机邮箱 app password 并只在本次响应展示一次；旧邮箱密码失效；FDE2E 密码不变

#### Scenario: 旧 follow 行为不再存在

- **WHEN** 管理员或用户请求 `mode=follow_hive` 或检查设置
- **THEN** 返回 400 `E_VALIDATION` 或该字段已移除，不执行同步

### Requirement: 邮箱密码模式与管理员重置

自助 `POST /api/mail/me/password` SHALL 只支持 `mode=random|manual`（MUST NOT 接受
`follow_hive`）：random 生成一次性随机 app password 并明文只返回一次；manual 校验两次一致
与策略后设置且不返回明文；缺省等价 random。管理员重置 SHALL 只允许 `random|manual`，
MUST NOT 使用 `follow_hive`；任何模式明文 MUST NOT 落库、写日志或写审计，且重置邮箱密码
MUST NOT 改变 Hive 登录密码。

#### Scenario: manual 校验

- **WHEN** manual 模式两次密码不一致或不足 10 位
- **THEN** 返回 400 E_VALIDATION，邮箱密码不变；响应不回显明文

#### Scenario: follow_hive 被拒绝

- **WHEN** 自助或管理员请求提交 `mode=follow_hive`
- **THEN** 返回 400，邮箱密码不变，不产生同步或成功审计
