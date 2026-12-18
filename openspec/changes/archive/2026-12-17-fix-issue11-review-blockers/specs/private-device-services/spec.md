## MODIFIED Requirements

### Requirement: 设备优先直传和自动回退

上传和领取文件 MUST 先尝试基于 Hive 信令的 WebRTC 有序可靠数据通道，无法连接时自动改用同一授权会话、同一 transfer ID 的 WebSocket 中继。P2P 失败状态只能在允许的回退窗口内被 WS 重连消费，普通完整性失败、过期或权限失败不得被重置为可重试传输。

WebSocket 中继 MUST 在空闲超时或达到总时长上限时关闭连接并将传输标记为失败。中继 MUST 限制同时连接数和非末尾小数据帧，且不得对每个数据帧各执行一次数据库授权查询。授权变更仍须在有界时间内被发现。

#### Scenario: P2P 失败后回退到同一传输的 WebSocket

- **GIVEN** 未完成 transfer 的 P2P 协商以受控 P2P fallback reason 结束
- **WHEN** 同一授权设备以同一 transfer ID 请求 WebSocket 传输
- **THEN** Hive 允许建立中继、清除回退状态并继续校验长度和 SHA-256

#### Scenario: 两条路径一致

- **WHEN** 先在可直连网络，后在无法建立数据通道的网络传输相同制品
- **THEN** 首次仅走直连，第二次自动中继，两次都验证字节数和摘要，传输重试不重复运行任务

#### Scenario: 直连失败自动回退

- **WHEN** 两端 ICE / DataChannel 未能在协商时限内建立，或直连期间连接中断
- **THEN** Hive 只转发 offer/answer/ICE 信令，不收到直连制品内容；客户端收到回退信号后用同一传输 ID 经 WebSocket 分块重试，只有完整校验成功才允许提供端受理

#### Scenario: 普通失败不能伪装成回退

- **WHEN** transfer 因完整性错误、未知权限、过期或已完成而结束
- **THEN** 同一 transfer ID 的 WebSocket 请求仍被拒绝，不得重新打开传输

#### Scenario: WebSocket 中继空闲超时

- **GIVEN** 两端已建立 WS 中继
- **WHEN** 一端在空闲期限内没有发送数据
- **THEN** Hive 关闭该传输并释放连接资源，客户端可按普通失败处理

#### Scenario: WebSocket 中继达到总时长上限

- **GIVEN** WS 中继持续运行
- **WHEN** 传输达到配置的最大运行时长
- **THEN** Hive 关闭中继并释放连接资源

#### Scenario: 中继连接额度已满

- **GIVEN** 同一账号已达到并发传输连接上限
- **WHEN** 该账号再建立 WS 或 P2P 传输连接
- **THEN** Hive 在升级 WebSocket 前拒绝请求并返回可重试的限流错误

#### Scenario: 非末尾小帧被拒绝

- **WHEN** WS 中继收到小于最小帧大小、且不是文件剩余字节的二进制帧
- **THEN** Hive 结束该传输并记录无效帧

## ADDED Requirements

### Requirement: 服务授权必须显式列出调用设备

服务注册 MUST 显式提供至少一个允许调用设备。空的 `allowedDevices` 不得代表同组所有设备可调用。提供端设备自身仍可管理和执行服务，但其他设备只有出现在 allow-list 中才可发现、创建任务、查询任务或领取结果。

#### Scenario: command 服务缺少 allow-list

- **WHEN** 注册 command 服务时没有提供允许调用设备
- **THEN** Hive 拒绝注册并要求明确的设备授权列表

#### Scenario: 同组但未授权设备调用 command 服务

- **GIVEN** command 服务只允许设备 A
- **WHEN** 同组设备 B 尝试发现、创建任务或领取结果
- **THEN** Hive 拒绝请求且不泄露任务或服务状态

### Requirement: Android 签名服务绑定包身份，轮换时必须更换包名

注册 Android 签名服务时 MUST 显式指定应用包名，Hive MUST 将其保存在服务元数据中。Android `new-package` 轮换 MUST 提交目标新包名。Hive MUST 与服务端保存的当前包名比较并拒绝相同值，避免清空 signing lineage 却继续签同一应用。

#### Scenario: Android 签名服务注册必须有包名

- **WHEN** 注册 android-sign 服务时未指定 `--package-id`
- **THEN** CLI 或 Hive 拒绝注册，并提示必须绑定 APK 应用身份

#### Scenario: 相同包名的新包轮换

- **GIVEN** Android 服务在 Hive 中已绑定应用包名 `org.example.app`
- **WHEN** 管理员以 `new-package` 方式再次指定 `org.example.app`
- **THEN** Hive 以服务端保存的包名为准拒绝轮换，并保留原 signing lineage 和服务密钥绑定

#### Scenario: 不同包名的新包轮换

- **GIVEN** Android 服务已有旧包名
- **WHEN** 管理员指定不同的新包名
- **THEN** Hive 接受新包身份，清除旧 lineage 引用，提供端只允许新包名 APK 使用新密钥
