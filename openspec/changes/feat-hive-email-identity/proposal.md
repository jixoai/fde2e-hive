# Proposal: feat-hive-email-identity（邮箱身份内核 + 邮箱登录）

## Why

当前 Hive 账号的唯一登录标识是 `username`，`accounts` 表没有真实邮箱字段；邮箱是独立
`mailboxes` 实体，只能收发，不能参与认证。邮件的真实地址（`hiveowner@fde2e.com`）无法用于
登录，验证码/找回密码仍需站内或管理员操作，邮箱没有成为账户体系的一部分。

本 change 把邮箱升级为**账户身份内核**：一个账号可有主邮箱/附加邮箱，登录标识接受
username 或邮箱；邮箱验证码登录与找回密码走自有 Stalwart 投递，不依赖外部中继。

## What Changes

- **身份数据**：新增 `account_emails`（account_id、address 唯一、source、is_primary、
  verified_at、status）与 `email_login_codes`（purpose、code_hash、expires_at、attempts、
  consumed_at、IP/UA）；从 active mailboxes 回填；注册时立即写入主邮箱。
- **登录**：`POST /api/auth/login` 的 `username` 改为 `identifier`（username 或 email）；
  邮箱大小写不敏感解析到账号；统一错误、限流、审计；`/api/auth/me` 返回主邮箱/邮箱列表。
- **邮箱验证码**：`POST /api/auth/email/start` / `/verify`；6 位数字、10 分钟、5 次尝试、
  5 次/小时/邮箱+IP、单次消费、HMAC 存储；始终 202 防枚举。
- **邮箱找回密码**：`POST /api/auth/password/email/start|verify`，验证码证明邮箱所有权后
  设置新密码；不泄露账号是否存在。
- **系统信**：新增 `noreply@fde2e.com` 服务邮箱；API 经 Stalwart 本地投递验证码，
  不依赖 Resend；模板纯文本+HTML，日志不含验证码。
- **生命周期联动**：邮箱创建/删除/停用/封禁与 `account_emails`、登录拒绝联动；
  删除邮箱不删除登录身份（策略明确可审计）；AI 员工邮箱仍可无 Hive 登录。
- **邮箱密码默认跟随 Hive 密码（产品决策）**：`mailboxes.password_follows_hive`
  默认 true；Hive 密码登录/改密成功后把已验证的明文密码同步到 Stalwart
  （失败只记录/审计，不阻塞登录，下次登录重试）。自助重置分
  `follow_hive | random | manual` 三种模式；random/manual 后置 false，Hive 改密
  不再覆盖；自助可重新选 follow_hive 恢复同步。管理员只能 random/manual。
  明确接受「邮箱密码泄露即 Hive 密码泄露」的风险，换取「一个密码记两处」的便利。
- **重置密码 API**：`POST /api/mail/me/password` 与管理员
  `POST /api/admin/mailboxes/{id}/reset-password` 支持模式选择；manual 必须两次
  一致且过密码策略，不返回明文；random 只返回一次；follow_hive 不返回明文。
- **前端**：登录页支持“用户名或邮箱”与“邮箱验证码”两种方式；注册页展示主邮箱；
  账户页展示/管理邮箱身份。

## Impact

- 数据库：新增 `account_emails`、`email_login_codes`，`mailboxes` 增加
  `password_follows_hive`（默认 true）；迁移 additive，回填幂等。
- API：登录契约 `identifier`；新增 email start/verify、password email start/verify；
  OpenAPI 重生成；登录测试/CLI 同步。
- 服务：新增系统信发送适配（Stalwart 本地投递）、OTP 服务、限流/审计。
- 前端：登录/注册/账户页；不改变邮箱管理页主体。
- 不改变：邮件收发协议、Stalwart 数据面、现有 username 登录仍可作为标识。

## Non-goals

- 不在本 change 实现 Webmail UI（→ feat-hive-webmail-v2）。
- 不支持 Gmail 等外部邮箱身份（需 Resend 验证，后续 change）。
- 不做社交登录/OIDC/SAML。
- 不把邮箱客户端密码作为 Hive 登录密码。
