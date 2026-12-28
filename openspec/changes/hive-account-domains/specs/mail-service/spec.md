# mail-service Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 账号开通/封禁的最终一致同步

邮箱开通 MUST NOT 阻塞账号注册/登录/建号。系统 SHALL 由周期性 reconciler 仅为 `realm='internal'`
的活跃账号补建 `mailboxes(status='pending')` 与 `mail_jobs` 任务（不修改账号开通事务）；
external 客户账号 MUST NOT 被自动开通工作邮箱，外部客户 MUST NOT 获得工作邮箱（仅内部员工）；
已删除邮箱 MUST NOT 被自动重建（管理员可手动重开）；reconciler SHALL 幂等调用邮件引擎，
失败 MUST 按退避重试，并可在管理面/健康接口观察 pending/failed 数量。账号被封禁 SHALL 入队
`suspend`，解封 SHALL 入队 `resume`；邮件引擎不可用时账号侧行为 MUST 不受影响。

#### Scenario: 邮件引擎故障时建号

- **WHEN** 内部员工注册成功但 Stalwart 暂时不可达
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

### Requirement: AI 员工邮箱身份

系统 SHALL 允许 internal realm 的 AI 员工（`actor_kind=agent`）拥有工作邮箱：优先归属其统一账号
（`owner_type=account` 关联账号 id）；基线遗留的无账号 `owner_type=agent` 形态保留为内部服务身份
或迁移为账号型（迁移任务需明确并保留兼容测试），支持创建、停用、恢复、删除、配额与密码重置。
凭据 MUST 只在**重置密码**响应中返回一次（创建不返回）；系统 MUST NOT 持久化明文邮箱密码。
AI 员工通过标准 IMAP/SMTP 使用邮箱；本 change MUST NOT 要求 Hive 代理邮件流量。

#### Scenario: 创建 agent 邮箱

- **WHEN** 管理员为 AI 员工创建邮箱
- **THEN** 邮箱可用 IMAP/SMTP 认证；凭据只返回一次；停用后认证失败；不依赖单独游离于账号体系之外的 agent 身份
