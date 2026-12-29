# mail-service Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 邮箱实体与生命周期

系统 SHALL 以 `mailboxes` 为工作邮箱唯一实体，地址为 `<local-part>@<domain>`，归属类型
SHALL 收敛为 `account`（FDE2E 账号，含 internal human 与 AI 员工账号）：AI 员工邮箱 MUST 关联
标准 AI 员工账号 id；遗留无账号的 `owner_type='agent'` 邮箱经迁移建立对应 AI 员工账号并转为
`account`，之后 MUST NOT 再保留游离于账号之外的 agent 邮箱形态。状态 SHALL 为
`pending | active | suspended | deleted`。同一地址在非 deleted 集合内 MUST 唯一；同一
`owner_account_id` 同时 MUST 最多一个非 deleted 邮箱。仅 `realm='internal'` 账号可拥有工作邮箱，
external 客户 MUST NOT 获得工作邮箱。邮箱 MUST 有配额（`quota_bytes`）与可空的用量
（`used_bytes`）。任何价格/套餐金额字段 MUST NOT 进入 schema。

#### Scenario: 为账号开通

- **WHEN** 管理员为合法 internal 账号提交 `ownerType=account`、合法 `localPart`/`displayName`/`quotaBytes`
- **THEN** 创建邮箱记录（状态 `pending` 或 `active`）并返回 201；同时产生 `provision` 任务；
  Stalwart 账户最终存在；写 `mail.mailbox.create` 审计；创建响应不返回密码

#### Scenario: 为 AI 员工开通

- **WHEN** 管理员为标准 AI 员工账号（`actor_kind=agent`、`realm=internal`）提交
  `ownerType=account`、`ownerRef=<AI 员工账号 id>`、`localPart=echo`
- **THEN** 创建 `echo@fde2e.com` 且 `owner_account_id` 为该 AI 员工账号 id；初始密码由重置接口
  一次性下发（创建不返回密码）；凭据不出现在后续查询响应中

#### Scenario: 地址冲突与非法地址

- **WHEN** 地址已被非 deleted 邮箱或别名占用，或 local part 违反规则/命中普通邮箱保留字
- **THEN** 返回 409 `E_MAIL_ADDRESS_CONFLICT` 或 400 `E_VALIDATION`，不创建记录、不产生任务

#### Scenario: 删除与重新开通

- **WHEN** 管理员以 `confirmAddress` 等于邮箱地址删除邮箱
- **THEN** 状态置 `deleted`、写 `mail.mailbox.delete` 审计；Stalwart 账户销毁成功后才释放地址；
  引擎删除失败 SHALL 退避重试，地址保持占用，管理员可重试 failed 任务后重新开通

#### Scenario: 失败任务重试

- **WHEN** 管理员调用 `POST /api/admin/mail/jobs/retry`（可带 `mailboxId`）
- **THEN** 该范围内的 `failed` 任务重置为 `pending` 并写 `mail.jobs.retry` 审计；
  reconciler 下一轮重新执行

#### Scenario: 外部账号不可开通工作邮箱

- **WHEN** 管理员提交 `ownerType=account` 但目标账号为 `realm='external'` 或不存在
- **THEN** 返回 400/403，不创建邮箱或任务，不写成功审计

### Requirement: 自助邮箱设置

系统 SHALL 提供 `GET /api/mail/me` 与 `POST /api/mail/me/password`。自助面 MUST 要求登录且
具备 `mail.basic` 能力，并只返回/操作当前账号自己的内部工作邮箱；external 账号 MUST NOT
获得工作邮箱。`GET` 返回地址、状态、配额/用量、别名、webmail URL 与 IMAP/SMTP 参数；
无邮箱 SHALL 返回 404 `E_MAIL_NOT_FOUND`。密码重置 MUST 校验当前 FDE2E 密码、生成新随机邮箱
app password、调用邮件引擎生效，并只在响应中一次性返回明文；邮箱密码 MUST 为每邮箱独立
app password，MUST NOT 跟随或同步 FDE2E 密码；明文 MUST NOT 出现在日志、审计或后续查询中。
重置 SHALL 按用户限流。

#### Scenario: 查看自己的邮箱

- **WHEN** 已登录且有 active 邮箱的用户请求 `GET /api/mail/me`
- **THEN** 返回自己的地址/配额/用量/客户端参数；不返回密码；不返回他人邮箱

#### Scenario: 无邮箱

- **WHEN** 已登录但无邮箱的用户请求 `GET /api/mail/me`
- **THEN** 返回 404 `E_MAIL_NOT_FOUND`，前端显示空态而非错误

#### Scenario: 密码重置

- **WHEN** 用户提交正确的当前 FDE2E 密码
- **THEN** 返回一次性新随机邮箱 app password；旧邮箱密码立即失效；FDE2E 密码不变且不发生同步；
  写 `mail.mailbox.password.reset` 审计（不含明文）；同一账号 5 次错误/小时（含并发在途）
  返回 429，校验串行执行避免 argon2 OOM

#### Scenario: 自助面能力门

- **WHEN** 已登录但缺少 `mail.basic` 的账号请求 `GET /api/mail/me` 或重置密码
- **THEN** 返回 403；重置密码在验证当前密码前即拒绝，不消耗 argon2

#### Scenario: 不接受 follow_hive 模式

- **WHEN** 用户请求 `POST /api/mail/me/password` 并提交 `mode=follow_hive`
- **THEN** 返回 400 `E_VALIDATION`，邮箱密码不变，不发生同步

### Requirement: 管理面

系统 SHALL 提供 admin-only（MUST 为 `realm='internal'` 且 `role='admin'`）的邮箱列表/详情/
创建/更新/删除、重置密码、别名 CRUD、reconcile、health 与 failed 任务重试接口。列表 MUST
支持分页及 `status`/`ownerType`（收敛为 `account`）/`q`/`realm` 筛选。所有写操作 MUST 写审计；
删除 MUST 要求 `confirmAddress` 与地址一致；重置密码响应 MUST `Cache-Control: no-store` 且
不记录明文；创建响应 MUST NOT 返回密码。

#### Scenario: 非管理员拒绝

- **WHEN** 非 admin 用户（含 external 账号或 internal 非 admin）调用任意 `/api/admin/mail*` 接口
- **THEN** 返回 403，不产生数据变化或成功审计

#### Scenario: 列表筛选

- **WHEN** 管理员按 `status=suspended&ownerType=account` 查询
- **THEN** 只返回匹配的邮箱，分页信息正确；空结果返回空数组而非 404；`ownerType=agent` 创建/筛选返回 400（字段已收敛，不再接受 agent 类型）

#### Scenario: 健康检查

- **WHEN** 管理员请求 `GET /api/admin/mail/health`
- **THEN** 返回邮件引擎/中继连通性、DNS 记录检查、pending/failed 任务计数与内存提示；
  某一项失败时返回对应可读状态而非 500

#### Scenario: 仅 internal 账号邮箱

- **WHEN** 管理员按 `ownerType=account` 查看列表
- **THEN** 仅出现 internal human 与 AI 员工账号的邮箱，不出现 external 外部客户邮箱

### Requirement: 账号开通/封禁的最终一致同步

邮箱开通 MUST NOT 阻塞账号注册/登录/建号。系统 SHALL 由周期性 reconciler 仅为 `realm='internal'`
的活跃账号补建 `mailboxes(status='pending')` 与 `mail_jobs` 任务（不修改账号开通事务）；
external 客户账号 MUST NOT 被自动开通工作邮箱，外部客户 MUST NOT 获得工作邮箱（仅内部员工）；
已删除邮箱 MUST NOT 被自动重建（管理员可手动重开）；reconciler SHALL 幂等调用邮件引擎，
失败 MUST 按退避重试，并可在管理面/健康接口观察 pending/failed 数量。账号被封禁 SHALL 入队
`suspend`，解封 SHALL 入队 `resume`；邮件引擎不可用时账号侧行为 MUST 不受影响。

#### Scenario: 邮件引擎故障时建号

- **WHEN** 内部员工账号创建成功（管理员代开或邀请核销）但 Stalwart 暂时不可达
- **THEN** 账号创建成功且可登录；邮箱为 `pending`；reconciler 后续成功将其置 `active`；
  `mail_jobs` 保留 attempts/last_error

#### Scenario: 重复 reconcile 幂等

- **WHEN** 同一 `provision` 任务被执行两次，或 Stalwart 账户已存在
- **THEN** 第二次视为成功，不产生重复账户，不重复写审计成功事件

#### Scenario: 删除后不被自动重建

- **WHEN** 管理员删除某账号的邮箱且引擎账户已销毁
- **THEN** 后续 auto-provision 扫描不为该账号重建邮箱；管理员仍可手动创建新邮箱

#### Scenario: 封禁与解封

- **WHEN** 管理员封禁已有 active 邮箱的账号
- **THEN** 邮箱最终为 `suspended`，引擎账户通过 `disabledPermissions` 拒绝认证/收发；
  解封后恢复 `active`，原邮箱密码继续可用（不轮换密码）

#### Scenario: 外部客户不自动开邮箱

- **WHEN** external 客户账号注册或变为活跃
- **THEN** reconciler 不为该账号创建 mailbox；外部客户不获得工作邮箱

#### Scenario: 迁移清理转 external 账号的邮箱与邮箱身份

- **WHEN** 迁移把原 personal(sub/user) 账号重映射为 `realm='external'`
- **THEN** 停用/删除其 mailbox、撤销 active `account_emails`、写迁移审计；迁移后断言不存在 realm='external' 且持 active mailbox/account_emails 的账号

### Requirement: AI 员工邮箱身份

系统 SHALL 仅允许 internal realm 的 AI 员工拥有账号型工作邮箱：AI 员工是标准 `accounts`
（`actor_kind=agent`、`realm=internal`）账号，其邮箱 MUST 为 `owner_type='account'` 并关联该
账号 id，支持创建、停用、恢复、删除、配额与密码重置。遗留无账号的 `owner_type='agent'` 邮箱
MUST 由迁移任务建立对应 AI 员工账号后转为账号型，保持地址、密码重置、停用/恢复与 IMAP/SMTP
可用；不再保留游离于账号之外的 agent 邮箱形态。凭据 MUST 只在**重置密码**响应中返回一次
（创建不返回）；系统 MUST NOT 持久化明文邮箱密码。AI 员工通过标准 IMAP/SMTP 使用邮箱；
本 change MUST NOT 要求 Hive 代理邮件流量。

#### Scenario: 创建 agent 邮箱

- **WHEN** 管理员为标准 AI 员工账号（`actor_kind=agent`、`realm=internal`）创建邮箱
- **THEN** `echo@fde2e.com` 可用 IMAP/SMTP 认证；凭据只返回一次；停用后认证失败；
  不依赖单独游离于账号体系之外的 agent 身份

#### Scenario: 遗留 agent 邮箱迁移为账号型

- **WHEN** 迁移任务遇到遗留无账号的 `owner_type='agent'` 邮箱
- **THEN** 建立对应 AI 员工账号（`actor_kind=agent`、`realm=internal`）并把邮箱转为
  `owner_type='account'` 关联该账号 id；地址不变；密码重置、停用/恢复与 IMAP/SMTP 可用；
  写迁移审计

#### Scenario: 停用与恢复

- **WHEN** 管理员停用再恢复 AI 员工邮箱
- **THEN** 停用期间 IMAP/SMTP 认证失败；恢复后 `active`，原独立 app password 继续可用
  （不轮换密码）

### Requirement: 邮箱凭据用途说明

邮箱管理界面 SHALL 在设置/重置密码时说明凭据用途：AI 员工与账号邮箱密码均用于标准 IMAP/SMTP
邮件客户端，MUST NOT 被描述为可登录 FDE2E 账号中心或 Hive 管理端；账号邮箱不再有「与 FDE2E 密码同步/
跟随」语义，凭据为独立 app password，重置不影响 FDE2E 密码。界面 SHOULD 同时展示 IMAP/SMTP
host/port/secure 与登录名（完整邮箱地址）。

管理员邮箱列表 SHALL 返回客户端连接配置（不含任何密钥），用于重置对话框直接展示。

#### Scenario: AI 员工邮箱重置密码

- **WHEN** 管理员为 AI 员工账号的邮箱（`owner_type='account'` 关联 `actor_kind=agent` 账号）
  生成随机密码或手动设置密码
- **THEN** 对话框展示 IMAP/SMTP 参数和「用于邮件客户端、不能登录 FDE2E 账号中心或 Hive 管理端」说明；
  一次性密码仍只展示一次

#### Scenario: 账号邮箱不受影响

- **WHEN** 管理员为 internal 人类员工账号邮箱重置密码
- **THEN** 展示独立 app password（只一次），IMAP/SMTP 使用新密码；FDE2E 密码不变，
  不再有同步/跟随语义

#### Scenario: 邮箱凭据不能登录控制台

- **WHEN** 用户尝试用邮箱 app password 登录 FDE2E 账号中心或 Hive 管理端
- **THEN** 认证失败，不影响账号自身用户名/密码登录；界面说明与实际一致
