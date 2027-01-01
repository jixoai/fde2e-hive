# agent-attachment Specification (delta: feat-agent-default-quick-access)

## ADDED Requirements

### Requirement: AI 员工默认挂靠到 HiveOwner

新建内部 AI 员工（`actorKind=agent`）SHALL 默认挂靠到 HiveOwner：解析顺序为 `HIVE_ADMIN_USERNAME` 指定的 active internal human admin，不存在时回退最早创建的 active internal human admin，仍不存在则跳过不失败。默认挂靠与建号同事务，`expires_at` 为空、`created_by` 为操作人，写 `agent.attachment.create` 审计（`auto:true`、`reason:default_owner`）。contact-hub 自动建的 AI 员工 SHALL 幂等确保同一挂靠。迁移 0061 SHALL 为存量 AI 员工回填默认挂靠（已有有效对不重复）并可逆。

#### Scenario: 管理员开号创建 AI 员工自动挂靠

- **WHEN** internal admin 调用 `POST /api/admin/accounts {actorKind:"agent"}`，且系统存在 active internal human admin
- **THEN** 新账号在同一事务内获得一条指向默认管理员的 active 挂靠（`expires_at NULL`、`created_by`＝操作人），并写 `agent.attachment.create` 审计（meta 含 `auto:true`、`reason:"default_owner"`、`agentAccountId`、`mentorAccountId`、`attachmentId`、`operatorId`）；响应形状不变

#### Scenario: 默认管理员解析顺序

- **WHEN** 配置了 `HIVE_ADMIN_USERNAME` 且该用户名对应 active internal human admin，或该名字不存在/未配置
- **THEN** 优先取该管理员；不存在或不匹配时回退到最早创建（`created_at ASC, id ASC`）的 active internal human admin；没有任何合格管理员时跳过默认挂靠且建号仍然成功

#### Scenario: contact-hub AI 员工幂等挂靠

- **WHEN** contact-hub 首次或再次确保其 AI 员工账号（`ensureAgentAccount`）且存在 active internal human admin
- **THEN** 以 `INSERT ... ON CONFLICT (agent_account_id, mentor_account_id) WHERE revoked_at IS NULL DO NOTHING` 幂等确保挂靠到最早 active internal human admin；仅实际插入时写一条 `agent.attachment.create` 审计（actor `contact`）；无管理员时静默跳过

#### Scenario: 存量 AI 员工回填且不重复

- **WHEN** 迁移 0061 在已有数据的库上执行 Up，库内存在 active internal human admin 与若干 `realm=internal AND actor_kind=agent` 账号，其中某对已有 active 挂靠
- **THEN** 为每个尚无该管理员有效挂靠的内部 AI 员工插入挂靠（`created_by IS NULL`、`expires_at NULL`）并逐条写 `agent.attachment.create` 审计（actor `migration:0061`、`reason:"default_owner_backfill"`）；已有有效对不重复；human/external 账号不动；其他受托方的既有挂靠保留；无管理员时整段跳过

#### Scenario: 迁移 Down 可逆

- **WHEN** 迁移 0061 执行 Down
- **THEN** 删除 `created_by IS NULL` 的挂靠行并清理 `actor_name='migration:0061'` 的审计；手动创建（`created_by` 非空）的挂靠保留；再次 Up 可重新回填出相同集合
