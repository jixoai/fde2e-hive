## ADDED Requirements

### Requirement: 回调投递 lease 必须有界且只能由当前 claim 完成

Hive MUST 在 callback claim 时强制最多五次尝试；worker 只认领即时可执行的 due callbacks，lease MUST 覆盖单次请求和结果写入时间。更新 callback 状态及终态审计 MUST 以 job ID 和本次 attempt 做 compare-and-set，过期 worker 不得覆盖新 attempt 或重复写审计。

#### Scenario: 第五次 worker 崩溃后不得无限 claim

- **GIVEN** callback 已经被 claim 五次，但最后一次 worker 在记录结果前崩溃
- **WHEN** 后续 dispatcher 扫描该 callback
- **THEN** Hive 将其标记为 failed 并写一次终态审计，不创建第六次 attempt

#### Scenario: lease 过期后旧 worker 返回

- **GIVEN** callback attempt A 的 lease 已被 attempt B 取代
- **WHEN** attempt A 晚于 attempt B 返回 HTTP 结果
- **THEN** attempt A 的状态更新与审计均不生效

### Requirement: 服务端连接与传输必须持续验证双方身份凭据

长连接服务端 MUST 在任务发布、执行租约续期和 transfer 重授权时验证 Hive 账号状态、session/PAT 有效性、必需 scope 与设备凭据有效性。transfer 的每端身份 MUST 保留到 pair 生命周期结束，并在传输授权间隔和提交阶段重新校验。

#### Scenario: PAT 或浏览器会话被撤销

- **GIVEN** provider websocket 或 transfer 已建立，之后其 PAT 被撤销、session 登出或账号被封禁
- **WHEN** provider 请求续租或 transfer 到授权复核点
- **THEN** Hive 拒绝续租/提交并终止相关连接，未完成任务转失败状态并执行配置的终态 callback

#### Scenario: 设备凭据 overlap 到期

- **GIVEN** transfer pair 使用轮换前的设备凭据，旧凭据宽限期到期
- **WHEN** transfer 进入下一授权检查或最终提交
- **THEN** Hive 拒绝旧凭据并停止传输

### Requirement: P2P ready 不能延长固定总时限

服务端 MUST 只在双方第一次 ready 时启动 P2P 总时限。重复的 `p2p_ready` MUST NOT 重置总时限或延长 quota slot。

#### Scenario: 重复 ready 不重置 timer

- **GIVEN** 双方已 ready 且 P2P timer 正在运行
- **WHEN** 任一 peer 重发多个 `p2p_ready` frame
- **THEN** 原定时限保持不变，超时后 transfer 进入既有失败/回退路径

### Requirement: 加密托管密钥可用于跨提供端轮换和历史 lineage 核验

CLI MUST 允许将同账号同组有效 `hive_encrypted` key 作为轮换目标，即使元数据中的原始 provider ID 不同。lineage 历史 key 可以已过期或源自同组加密托管，但必须核对类型、指纹、账号、分组、key chain 和 active custody 状态；当前活动 key 仍须有效。

#### Scenario: 新提供端轮换到同组已托管 key

- **GIVEN** 新 provider 已 pull 同组托管 key 并通过本地证书验证
- **WHEN** provider 使用该 key ID 执行 Android 或 Apple 服务轮换
- **THEN** CLI 允许请求提交，服务端核验其 custody 与同组归属后更新 binding

#### Scenario: lineage 包含过期历史证书

- **GIVEN** Android lineage 中历史证书已过期，但活动证书有效，所有历史材料都本地可验证且 key 未撤销
- **WHEN** provider 验证 lineage 并执行签名/轮换
- **THEN** CLI 验证历史指纹与链路但不因历史证书到期拒绝，活动 key 仍按正常到期规则检查

### Requirement: provider 重连和 worker 错误必须安全恢复

CLI `service serve` MUST 在每次 websocket reconnect 前重新读取并验证设备凭据。worker 可恢复错误 MUST 对同一 job 进行有界协调或安全重试，不能无限等待服务端 lease，也不得重放非幂等 command。无输入命令 MUST 有界等待 stdout/stderr pipe drain，`exec.ErrWaitDelay` MUST 作为失败处理。

#### Scenario: reconnect 使用已轮换凭据

- **GIVEN** serve 初次启动后设备凭据在本机已轮换，旧凭据 overlap 已结束
- **WHEN** provider listener 重连
- **THEN** CLI reloads and validates the new credential before opening websocket and then renews jobs normally

#### Scenario: 暂时性结果报告失败后继续完成 callback

- **GIVEN** Apple 公证任务已有持久 submission ID，或结果已有可验证 manifest，但一次状态/结果报告请求暂时失败
- **WHEN** 同一 provider connection 后续重试该 job
- **THEN** CLI 从持久状态恢复、不重复执行非幂等任务，最终报告终态并使 callback 被投递

#### Scenario: 后台子进程持有标准输出管道

- **GIVEN** 无输入 command 进程退出，但后台子进程仍持有 stdout 或 stderr pipe
- **WHEN** CLI 等待命令完成
- **THEN** pipe drain 在 WaitDelay 内结束，进程组清理执行，任务按 `exec.ErrWaitDelay` 失败，不发布不完整输出
