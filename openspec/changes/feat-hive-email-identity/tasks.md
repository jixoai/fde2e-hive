# Tasks: feat-hive-email-identity

## 1. 数据模型与回填

- [x] 1.1 迁移：`account_emails`（address lower unique active、account_id FK、source、
  is_primary、verified_at、status）与部分唯一索引（一个账号一个 primary）
- [x] 1.2 迁移：`email_login_codes`（account_id、address、purpose、code_hash、expires_at、
  attempts、consumed_at、ip、user_agent、created_at）
- [x] 1.3 回填：active mailbox → account_emails（primary）；无邮箱账号按 username@domain
  仅在地址空闲时补；已有 `hiveowner` 验证可解析
- [x] 1.4 注册/开通/删除/停用/封禁/解封联动 account_emails；删除邮箱不删登录身份
- [x] 1.5 `mailboxes.password_follows_hive`（默认 true）；Hive 密码登录/改密成功后
  同步到 active mailbox，失败只记录/审计、不阻塞、下次登录重试
- [x] 1.6 邮箱密码三模式：`follow_hive | random | manual`；random/manual 置
  follow=false；自助 follow_hive 恢复同步；管理员只允许 random/manual

## 2. 登录与验证码

- [x] 2.1 `POST /api/auth/login` 改 `identifier`（username/email）；邮箱解析、统一错误、
  限流、审计；保留 username 路径
- [x] 2.2 `POST /api/auth/email/start`：生成 6 位码、HMAC 存储、10 分钟、5 次/小时/邮箱+IP；
  始终 202
- [x] 2.3 `POST /api/auth/email/verify`：校验/单次消费/尝试上限；账号 active 且邮箱 active
  才建 session；失败统一 401；审计
- [x] 2.4 `POST /api/auth/password/email/start|verify`：邮箱所有权验证后改密码；
  撤销旧会话（按现有策略）；审计
- [x] 2.5 系统信：`noreply@fde2e.com` 服务邮箱 + Stalwart 本地投递；模板/超时/失败重试；
  日志不含码

## 3. API/前端

- [x] 3.1 `/api/auth/me` 返回 primaryEmail/emails；账户 DTO 与 OpenAPI 重生成
- [x] 3.2 登录页「用户名或邮箱」+「邮箱验证码」；注册页展示主邮箱；账户页邮箱身份
- [x] 3.5 邮箱自助/管理重置对话框加模式选择；manual 双密码框 + 显隐 + 一致性；
  卡片展示「与 Hive 密码同步/独立邮箱密码」
- [ ] 3.3 管理面：查看/新增/删除账号邮箱、设 primary；审计
- [ ] 3.4 错误文案人话化；防枚举（不区分账号不存在/已禁用）

## 4. 验证

- [x] 4.1 单元/集成：大小写归一、唯一约束、primary、回填、OTP 过期/重放/尝试/限流
- [x] 4.2 E2E：生产已验证 `hiveowner` 密码登录与邮箱 OTP 登录（2026-12-03，tag go-202612030200）；
  邮箱找回/banned/停用拒绝由集成测试覆盖（不对生产管理员执行改密）。
  - 期间发现并修复 systemmail EHLO 非 FQDN 导致 Stalwart 550、验证码不投递。
- [x] 4.3 安全：枚举、重放、并发、日志泄漏、CSRF/origin；P0/P1=0
  - 独立复核：P0=0；P1×5 已修复并补回归测试（OTP 原子限额、旧码失效、改密清码、
    argon2 排队/无存在性 oracle、管理员/CLI 重置同步邮箱）。
  - 残余 P2 进入 hardening change：跨表地址唯一性、SMTP deadline、找回密码 UI 等。
- [x] 4.5 邮箱密码模式测试：follow 同步成功/失败不阻塞登录、Hive 改密同步、
  manual 两次不一致/策略 400、random 一次性、admin manual 不返回、恢复 follow
- [ ] 4.4 Go/Web/spec/OpenSpec 全绿；子仓提交推送；主仓指针；archive
