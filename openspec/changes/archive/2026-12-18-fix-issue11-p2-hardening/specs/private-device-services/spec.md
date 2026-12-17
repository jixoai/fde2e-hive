## ADDED Requirements

### Requirement: 签名轮换的服务端与提供端状态必须一致

签名轮换 MUST 在 Hive 已提交但 CLI 未收到响应时保持本地服务停用，直到 CLI 查询并确认 Hive 当前 key ID、Android 包身份和 lineage 与本地定义一致。回滚请求 MUST 提交服务端要求的完整前置条件，失败时 MUST 保留可恢复的 pending 状态并给出人工恢复指引。

#### Scenario: 轮换 API 超时但 Hive 已提交

- **GIVEN** Hive 已将服务切换至新 key ID，CLI 未收到成功响应
- **WHEN** CLI 恢复连接并读取服务端状态
- **THEN** CLI 对账服务端 key ID、包名与 lineage，匹配后才解除本地 pending

#### Scenario: 本地保存新定义失败

- **WHEN** Hive 已提交轮换，但 CLI 写入本地定义失败且服务端回滚失败
- **THEN** 本地定义保留 pending 并阻止签名任务执行，不得恢复成未经核实的旧状态

### Requirement: Android 输出必须对应活动服务签名身份

Android 签名任务完成后，提供端 MUST 检查输出 APK 的实际签名证书指纹等于 Hive 中服务绑定的活动 key 指纹。lineage 历史密钥的有效期 MUST 与当前用于签名的活动密钥分开判断；历史证书可用于验证 lineage 连续性，但不得用于新的签名。

#### Scenario: 非 lineage 输出签名身份一致

- **GIVEN** Android 服务绑定了有效 key ID 和 SHA-256 指纹
- **WHEN** 提供端签名并验证输出 APK
- **THEN** 输出 signer 指纹须与该 key ID 的 Hive 指纹一致后才允许发布

#### Scenario: 输出由错误证书签名

- **WHEN** apksigner 成功退出但输出 APK 的 signer 指纹与服务绑定 key 不同
- **THEN** 提供端报告终态签名失败并删除或隔离产物

#### Scenario: 已过期历史证书仍出现在有效 lineage

- **GIVEN** 当前签名密钥有效，lineage 历史只用于证明升级链
- **WHEN** 历史证书的 notAfter 已过去但证书指纹和 lineage 验证仍通过
- **THEN** Hive 允许使用当前有效密钥签名，且仍拒绝任何已撤销或身份不匹配的历史密钥

### Requirement: 设备凭据、任务与传输必须有生命周期边界

设备凭据 MUST 支持有时限的轮换，且服务端 MUST 安全验证活动凭据与过渡凭据。任务过期后 MUST 不得创建或领取新的 transfer。过期任务和关联 transfer MUST 在有界批处理中清理，提供端 MUST 清理超过保留期的临时任务输入、输出、manifest 和恢复状态。

#### Scenario: 轮换设备凭据

- **GIVEN** 设备使用未过期的当前凭据
- **WHEN** 管理员轮换凭据
- **THEN** 新凭据立即可用，旧凭据仅在短暂过渡期可用并随后失效

#### Scenario: 设备凭据轮换响应丢失后安全重试

- **GIVEN** CLI 已把同一随机幂等键安全写入本机设备文件，Hive 已提交轮换但响应未到达
- **WHEN** CLI 使用相同幂等键重试
- **THEN** Hive 返回同一新凭据并避免重复审计；不同幂等键不能在旧凭据过渡期内覆盖正在恢复的轮换

#### Scenario: 已过期任务不得创建下载

- **GIVEN** job 的 expiresAt 已过去但尚未清理
- **WHEN** 调用设备申请结果或建立 transfer
- **THEN** Hive 拒绝新 transfer 且不泄露制品内容

#### Scenario: 服务端和提供端清理过期数据

- **GIVEN** job/transfer 或提供端任务文件超过保留期限
- **WHEN** 周期或下一次服务维护触发清理
- **THEN** 服务端按有界批次清理 job 并级联删除 transfer，提供端只处理受保护目录中名称符合任务 ID 规则的文件；过期普通文件被删除，同名符号链接仅 unlink 且绝不跟随

### Requirement: 服务任务输入格式与本地文件路径必须受约束

每个服务预设 MUST 声明一致的输入格式契约。CLI 接收、持久化和提供端执行的格式必须相同。所有由 API job ID 构造的文件路径 MUST 使用统一严格 ID 校验，拒绝路径分隔符、符号链接和非普通文件。相对本地命令 MUST 在注册服务时记录的工作目录下运行。

#### Scenario: tar 输入契约一致

- **WHEN** command 服务以 tar 格式提交输入
- **THEN** API、传输、提供端输入校验和本地命令都将其作为 tar 输入处理，签名预设拒绝不适用格式

#### Scenario: 非法任务 ID 不得拼接为路径

- **WHEN** 服务事件携带包含路径分隔符或不符合 UUID 规则的 job ID
- **THEN** 提供端拒绝事件，不访问或创建服务任务目录之外的路径

#### Scenario: 相对命令在登记目录运行

- **GIVEN** 服务定义中包含相对可执行文件或相对脚本路径
- **WHEN** 提供端从不同 shell 工作目录启动 `service serve`
- **THEN** 命令仍在注册时记录的服务工作目录中执行

### Requirement: 服务处理容量与跨实例投递必须有界且可靠

提供端 MUST 使用有界 worker 处理 job 与下载事件，下载事件不得在唯一事件读取循环中同步等待文件传输。提供端恢复连接及服务端定期扫描 MUST 能补投尚未完成的授权下载事件。provider、transfer、lease token 和任务 controller 状态 MUST 在对应生命周期结束后移除并有总量上限。设备撤销 MUST 与 listen/transfer 注册串行，撤销完成后不得留下新的活跃授权连接。

#### Scenario: 下载传输不阻塞任务事件

- **WHEN** 提供端正在传输较大的下载结果，同时收到新 job 事件
- **THEN** 新 job 会被有界 worker 及时处理，不等待当前下载循环完成

#### Scenario: 不同 API 实例间补投下载

- **GIVEN** fetch 请求命中实例 A，提供端 listen 连接位于实例 B
- **WHEN** 实时事件不能跨实例到达
- **THEN** 实例 B 的有限间隔 pending-download 扫描会将授权下载投递给提供端

#### Scenario: 设备撤销与连接建立并发

- **WHEN** 设备撤销与 provider listen 或 transfer pair 建立同时发生
- **THEN** 撤销完成后连接不可保持活动，之后的请求被拒绝

#### Scenario: TURN 中继创建与撤销并发

- **WHEN** TURN 分配正在登记受跟踪的中继 socket，账号撤销同时尝试关闭该中继
- **THEN** 撤销关闭操作会等待登记完成，再关闭并移除资源，不产生数据竞争或遗留分配

#### Scenario: 长时间运行不会累积过期 hub 状态

- **WHEN** provider 断连、transfer 结束、lease 到期或 job 终态
- **THEN** 对应 hub/controller/lease 索引在有界时间内移除且有总量上限

### Requirement: 服务调用和领取支持速率限制与幂等请求

job create 与 fetch MUST 使用账户和设备维度的有界速率限制。调用端可提交幂等键；相同调用方与幂等键的重试 MUST 返回已有 job 或 transfer，不得重复执行命令或生成重复收费计量事件。服务授权和 requester/account/group 的关联 MUST 由数据库约束或等效事务验证维护。

#### Scenario: 创建任务超出速率

- **WHEN** 设备在账户限额窗口内创建过多 job
- **THEN** Hive 返回 429 和 retry-after 提示，不创建额外 job

#### Scenario: 创建任务请求安全重试

- **GIVEN** 同一调用设备和幂等键已创建一个 job
- **WHEN** 客户端因超时使用同一幂等键重试
- **THEN** Hive 返回已存在 job，不重复执行或计量

#### Scenario: 数据库拒绝跨账号 requester

- **WHEN** 写入引用其他账号、分组或 provider 的 requester/service/key 关联
- **THEN** 事务被数据库完整性约束拒绝
