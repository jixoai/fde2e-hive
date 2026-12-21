# model-manager Specification

## Purpose

TBD - created by archiving change hive-model-manager. Update Purpose after archive.

## Requirements

### Requirement: 独立模型管理配置档

Hive SHALL 为已登录账号提供 app 无关的模型配置档 CRUD 与「另存为设备私有副本」；
配置档分 `shared`（账号共享）与 `device`（绑定单设备）两种 scope，config 为对齐
Keel v2 模型文档的归一结构（`schemaVersion=2`、`providers[]`、`models[]`、`routes`），
不得包含 app 专属字段。

#### Scenario: 共享保存同步多设备
- GIVEN 设备 A 与 B 共用 shared 模型配置档 P
- WHEN 账号更新 P
- THEN version + 1、账号 revision + 1；B 下一次 sync 返回新配置。

#### Scenario: 另存副本只给当前设备
- GIVEN 设备 A 与 B 可见 shared 档 P
- WHEN 以 `POST /api/models/profiles/{id}/copy` 指定 deviceId=A 另存
- THEN 新建 device 档 P' 并设为 A 的 activeProfile；B 仍使用 P。

#### Scenario: 跨账号/跨设备隔离
- GIVEN 账号 X 的 device 档绑定设备 A
- WHEN 账号 Y 读取/更新/删除该档，或同账号设备 B 访问 A 的私有档
- THEN 返回 404，不泄露配置或密钥。

### Requirement: 模型文档校验

Hive SHALL 按 Keel v2 模型文档规则校验 `config`：`kind` 为闭集九类，`providers[].wire`
按 kind 校验协议与 baseUrl（realtime 允许 ws/wss），`models[]` 引用已声明 provider 且
provider wire 覆盖该 kind，capabilities 按 kind 校验字段与范围，未知字段拒绝；
`routes` 仅允许固定能力路由键（text/vision/image/video/realtime/tts/asr/embedding/rerank/decision），
值可解析为已声明模型的 `providerId/modelId` 或外部 `vendor:model` 规格，已解析模型
kind 必须与路由角色兼容（vision 要求 text 且 input 含 image）。

#### Scenario: 只配置带视觉文本模型
- GIVEN 一个 provider 声明 text wire、模型 `deepseek-v4.1-flash` kind=text 且 capabilities.input 含 image
- WHEN 提交 routes `{"text":"a6api/deepseek-v4.1-flash","vision":"a6api/deepseek-v4.1-flash"}`
- THEN 校验通过；图片/视频路由可缺省（由应用侧用文本模型模拟）。

#### Scenario: 非法文档拒绝
- GIVEN provider wire 未覆盖某模型 kind，或 kind 未知，或 capabilities 含别 kind 字段
- WHEN 创建/更新配置档
- THEN 返回 400 校验错误，不写入数据库。

### Requirement: 凭据加密与掩码

`credentials` SHALL 与 config 分离并以 AES-256-GCM 加密落库（AAD 绑定 profile id）；
列表/详情/Web 响应仅返回掩码 `••••••••`；明文只出现在设备 sync 快照的
`activeProfile.config.credentials`。`access.ref=secret:<NAME>` 必须对应有效凭据。
更新语义：省略＝保持；`null`＝清空全部；键值 `null`/空串＝删除；掩码前缀 `•`＝保持；
新值＝覆盖。审计与日志 SHALL NOT 包含 config 或凭据。

#### Scenario: 密文落库与掩码
- GIVEN 创建含 `credentials: {"A6API_KEY":"sk-..."}` 的配置档
- WHEN 查询数据库、列表与详情
- THEN `secrets_sealed` 不含明文；列表/详情只含 `••••••••`。

#### Scenario: sync 明文下发
- GIVEN 设备已选择该配置档并以 `models:read` 令牌 + 正确设备 secret 调用 sync
- THEN `activeProfile.config.credentials` 为明文；`profiles[]` 中为掩码。

### Requirement: 设备凭据隔离与在线

Hive SHALL 为每个 `(account_id, device_id)` 绑定设备 secret（服务端仅存
`secret_hash=sha256(deviceSecret)`）；device-scoped 机器请求 SHALL 携带
`X-Model-Device-Secret` 且常量时间比对通过，否则统一 404。在线判定为
`last_seen_at` 60 秒窗口。

#### Scenario: 同账号另一设备伪造 deviceId
- GIVEN 设备 A/B 属于同一账号且各自注册不同 secretHash
- WHEN B 的令牌以 deviceId=A 访问 list/get/update/delete/select/copy/sync/heartbeat/offline/WS，不带 secret、带 B 的 secret 或错误 secret
- THEN 所有请求返回 404（或 WS 拒绝握手），不泄露 A 的配置。

#### Scenario: 机器令牌列表不暴露设备私有档
- GIVEN 账号下存在 shared 档与绑定设备 A 的 device 档
- WHEN 机器令牌调用 `GET /api/models/profiles` 不带 deviceId
- THEN 只返回 shared 档。

#### Scenario: 在线与离线
- GIVEN 设备 60 秒内调用过 sync/heartbeat/register
- WHEN 查询设备列表
- THEN `online=true`；调用 offline 或超时后 `online=false`。

### Requirement: 同步（WS 通知 + 长轮询兜底）

Hive SHALL 提供 `GET /api/models/devices/{deviceId}/sync?revision=N&wait=25` 长轮询
（revision 未变且 wait>0 时最多等待 wait 秒，变更后迅速返回 `changed=true` 与新
revision），并 SHALL 提供 `GET /api/models/ws?deviceId=` WebSocket 订阅
（Bearer 令牌需 `models:read` + 设备 secret）：连接后与账号 revision 变更时推送
`{"type":"revision","revision":N}`，客户端收到后自行拉取 sync 快照；WS 不下发配置。

#### Scenario: 长轮询推送变更
- GIVEN 设备以当前 revision 发起 `sync?wait=25`
- WHEN 账号更新配置档或切换设备选档
- THEN 请求迅速返回 `changed=true` 与新 revision；无变更时等待到超时返回 `changed=false`。

#### Scenario: WS 订阅后拉取
- GIVEN 设备以正确令牌与设备 secret 连接 `/api/models/ws?deviceId=`
- WHEN 账号更新配置档
- THEN 连接收到新的 revision 通知；随后调用 sync 获取新快照。

### Requirement: 权限作用域

模型 API SHALL 受 token scope `models:read`（列表/详情/sync）与 `models:write`
（创建/更新/删除/另存、设备注册/选档/心跳/离线）约束；浏览器属主会话全权。
Web 控制台 `/apps/models` SHALL 提供配置档与设备管理。

#### Scenario: 只读令牌被拒写
- GIVEN 仅含 `models:read` 的令牌
- WHEN 创建配置档或注册设备
- THEN 返回 403；列表与 sync 仍可用。仅含 `models:write` 的令牌列表返回 403。
