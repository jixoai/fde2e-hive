## ADDED Requirements

### Requirement: 提供端单任务失败不得中断同机并发任务

提供端 `hive service serve` 在并发执行多个任务时，单个任务的执行失败、校验失败或签名拒绝 MUST 仅影响该任务本身，不得取消提供端监听连接或中止同机其他正在运行的任务和下载。

#### Scenario: 并发任务中一个任务失败不影响另一个任务完成

- **GIVEN** 提供端同时运行两个自定义命令任务 A 与 B
- **WHEN** 任务 A 以非零状态退出并上报失败
- **THEN** 提供端保持监听连接不中断，任务 B 继续执行并正常上报成功结果

### Requirement: 传输配对必须隔离协议模式并原子发布执行租约

Hive 服务端传输配对 MUST 将 `p2p` 与 `ws` 按独立通道隔离，不得在回退窗口期内把不同传输模式的双端误配到同一会话。上传传输在解除调用端配对等待前 MUST 已原子发布提供端执行租约哈希，确保整个中继或信令提交阶段都受执行租约约束。下载方向的 P2P 可恢复失败竞态 MUST 与上传方向一致地免于被误判为终态失败，且 P2P 信令协程在会话结束时 MUST 及时退出。

#### Scenario: 调用端先连入上传传输仍强制校验执行租约

- **GIVEN** 调用端先建立上传传输连接并等待提供端，提供端随后携带有效执行租约连入
- **WHEN** 传输完成提交或传输中途租约失效
- **THEN** 服务端在配对唤醒前已记录提供端租约哈希，租约失效时拒绝提交而非跳过租约检查

#### Scenario: 回退切换窗口不会将 P2P 与 WS 误配

- **GIVEN** 某未完成 transfer 刚进入可恢复 P2P 回退状态
- **WHEN** 一端已以 `transport=ws` 重连，另一端仍有迟到的 `transport=p2p` 请求到达
- **THEN** 服务端不会把两端配对到同一传输对，也不会在双端同模式配对前提前放行失效的 `p2p` 连接

#### Scenario: 下载方向可恢复 P2P 失败不被误杀

- **GIVEN** 已完成任务的下载 transfer 处于可恢复 P2P 失败回退窗口
- **WHEN** 服务端在信令循环中检查到该可恢复状态
- **THEN** 服务端直接退出信令循环以便双端回退 WS，不把该下载传输标记为 `unavailable` 终态错误

### Requirement: 签名轮换 pending 状态必须可通过重试命令自愈核销

当本地服务定义因网络中断或落盘失败停留在 `signingKeyRotationPending=true` 时，提供端执行器 MUST 继续拒绝签名任务，但重新执行 `hive service key rotate` MUST 能够读取该本地定义并与 Hive 远端服务绑定状态对账，在确认远端与本地目标一致后解除 pending 状态。

#### Scenario: 轮换中断后重跑 rotate 自动核销 pending

- **GIVEN** Hive 已将服务绑定到新密钥，本地服务定义因中断保留 `signingKeyRotationPending=true`
- **WHEN** 操作者重新执行 `hive service key rotate <service-id> <new-key-id> --yes`
- **THEN** CLI 读取本地 pending 定义、核实 Hive 远端绑定匹配并清除 `signingKeyRotationPending`，服务恢复可用
