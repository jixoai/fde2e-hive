## ADDED Requirements

### Requirement: transfer 最终提交必须在提交事务内原子复核身份

Hive MUST 在写入 transfer 成功状态的事务内重新锁定并核验两端 Hive 身份（账号状态、session/PAT 有效性、必需 scope）与设备凭据（当前/previous 及有效期）。身份撤销与 transfer 提交 MUST 通过数据库行锁串行化，撤销先完成时提交 MUST 失败且不得写入完成状态。

#### Scenario: 周期复核通过后发生登出或密钥轮换到期

- **GIVEN** transfer 已通过周期授权检查并准备提交
- **WHEN** 在提交事务取得身份锁之前 session/PAT 被撤销、账号被封禁或设备 previous credential 到期
- **THEN** 提交事务拒绝完成，transfer 不写入 `completed_at`

#### Scenario: 撤销与提交并发

- **GIVEN** 撤销事务与 transfer 提交事务同时竞争同一 session/PAT/账号/设备行
- **WHEN** 撤销先取得锁并提交
- **THEN** 提交事务随后看到身份无效并失败关闭

### Requirement: 临时授权依赖错误不得误判为凭据撤销

Hive MUST 区分确定身份无效与数据库等依赖暂时不可用。只有确定身份无效时才能立即终止并失败活动任务；依赖暂时不可用时 MUST 停止当前续租/传输且不得把活动任务标记失败或写入终态失败，交由租约过期与恢复机制处理。

#### Scenario: 授权查询遇到临时数据库错误

- **GIVEN** provider listen 正在续租活动任务，或 transfer 正在周期复核
- **WHEN** 授权查询因连接失败、超时或上下文取消返回操作错误
- **THEN** 连接/传输停止当前路径，但 job 保持未失败状态且不触发终态 callback
