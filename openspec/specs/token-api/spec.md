# token-api Specification

## Purpose
FDE2E Hive 的 Token API 应用服务：参数化配置模板与批量应用、授权码/设备席位/注销、WebSocket 控制面（席位广播/配置推送/断开停内核）、Magpie 用量与服务信息（/v1/magpie/me）代理。

## Requirements

### Requirement: 配置模板参数化

Hive SHALL 提供账号级 Token API 配置模板 CRUD；模板 body MUST 为 JSON object，服务端
MUST 自动识别 body 中全部 `{{name}}` 占位符并形成参数字段列表（含 label/secret 元数据）。
应用模板到授权码时 MUST 要求每个参数字段非空，否则整体拒绝且不写入任何授权码；替换后
MUST 不存在未解析占位符。

#### Scenario: 自动识别参数字段
- GIVEN 管理员提交 body 含 `"apiKey": "{{apiKey}}"` 与 `"server": "magpie.aiweb.xin:28444"`
- WHEN 保存模板
- THEN 响应 params 包含 `apiKey` 字段（默认 secret=true），不包含 `server`。

#### Scenario: 缺少参数拒绝应用
- GIVEN 模板声明参数 `apiKey`
- WHEN `POST /api/token-api/templates/{id}/apply` 对某授权码未提供 `apiKey` 或为空
- THEN 返回 400，响应指明缺失字段，且该授权码模板绑定保持不变。

#### Scenario: 批量应用逐码参数
- GIVEN 同一模板与两个授权码
- WHEN 批量应用请求为两个授权码分别提供不同的 `apiKey`
- THEN 两个授权码均绑定该模板，解析后的配置分别包含各自的 APIKEY；在线设备收到 `config`
  推送。

### Requirement: 授权码与设备席位

Hive SHALL 为账号提供授权码生成、列表、详情、修改（名称/席位上限）、注销、恢复、删除
与 reveal；授权码默认 `max_devices = 3`，后台可改但 MUST NOT 低于已绑定设备数；授权码
明文 SHALL 在创建响应返回，并可在任意时刻通过显式 reveal 再次查看（授权码不是一次性
凭据；每次 reveal MUST 写入审计），库内只存 sha256 hash 与 AES-256-GCM 密文。

#### Scenario: 生成与注销
- GIVEN 已登录用户
- WHEN 创建授权码（未指定 maxDevices）
- THEN 返回 `TK-` 开头的 4 组授权码明文与 `maxDevices=3`；注销后状态为 `revoked`，在线
  WebSocket 收到 `revoked` 并断开，后续 `hello` 返回 `code_revoked`。

#### Scenario: 授权码始终可查看
- GIVEN 授权码已创建并已绑定设备
- WHEN 属主或管理员再次点击「查看授权码」/ 调用 reveal
- THEN 返回与创建时相同的完整明文；关闭弹窗后仍可再次点击查看，且不依赖剪贴板保留。

#### Scenario: 席位上限
- GIVEN 授权码 `max_devices=1` 且已绑定设备 A
- WHEN 设备 B 通过 WebSocket `hello` 绑定该授权码
- THEN 服务端返回 `device_limit` 错误并关闭，不新增设备行；设备 A 仍在线。

#### Scenario: 设备可见席位与其它设备
- GIVEN 授权码绑定设备 A 与 B，A 在线、B 离线
- WHEN 设备 A 发送 `hello` 并通过校验
- THEN `welcome.data.seats` 包含 `maxDevices=2`、`used=2` 与两台设备（A `self=true`,
  B `self=false`、`online=false`）；B 上线后 A 收到 `seats` 广播。

#### Scenario: 跨账号隔离
- GIVEN 账号 X 的授权码/模板
- WHEN 账号 Y（非 admin）读取/修改/注销/应用
- THEN 返回 404，不泄露存在性或配置。

### Requirement: WebSocket 在线与配置推送

Hive SHALL 提供 `GET /api/token-api/ws` WebSocket；首帧 `hello` MUST 提交授权码、设备
id 与设备 secret；校验通过后下发 `welcome`（含解析后的模板配置）。模板更新、模板应用、
席位变更 MUST 向该授权码在线连接推送最新 `seats` / `config`。授权码注销、授权码删除或
设备解绑 MUST 主动断开会话。

#### Scenario: 模板更新推送
- GIVEN 设备 A 已连接某授权码
- WHEN 管理员更新其绑定模板 body（如改服务器地址）或批量应用新参数
- THEN A 收到 `config` 消息，config 为最新解析结果。

#### Scenario: 解绑断开
- GIVEN 设备 A 已连接
- WHEN 属主解绑设备 A
- THEN A 收到 `unbound` 并断开，席位 used 减 1，其它设备收到 `seats` 广播。

#### Scenario: 心跳超时
- GIVEN 设备连接后长时间无任何消息
- WHEN 超过 45 秒
- THEN 服务端关闭连接并广播该设备离线。

### Requirement: Magpie 用量查询

Hive SHALL 提供基于 API-KEY 的 Magpie 用量查询：`POST /api/token-api/magpie/usage`
（Hive 认证）、WebSocket `usage.query`（单次查询）以及 WebSocket `usage.subscribe`
（服务端驱动的推送订阅；`usage.unsubscribe` 取消，新订阅替换旧订阅）。服务端 MUST 用
`MAGPIE_WEB_KEY` 登录 Magpie Web，解析 API-KEY 对应 caller key，代理
`/api/usage/requests`；返回 JSON MUST 保持 Magpie 顶层结构一致，且 `callerKeys` /
`by.callerKey` / `series[*].by.callerKey` 只包含该 API-KEY 自身，不泄露其它 key 的用量。
周期值 MUST 规范化为 Magpie 原生 id：`24h` 映射为 `last:24h`（Magpie 对未识别的周期会
静默回退 30d），并支持 `today/last:24h/7d/30d/all`。`usage.subscribe` 首帧立即返回
结果（无 push 标志），随后按间隔（默认 5s）与配置推送时推送 `push=true` 的
`usage.result`，直至会话关闭或取消订阅。

#### Scenario: 未配置 Magpie
- GIVEN 服务端未配置 `MAGPIE_WEB_KEY`
- WHEN 调用用量查询
- THEN 返回 503 `E_APP_NOT_CONFIGURED`。

#### Scenario: 按 API-KEY 查询
- GIVEN `MAGPIE_WEB_KEY` 已配置且 API-KEY 匹配某 caller key
- WHEN 调用用量查询（指定 period=24h 等筛选）
- THEN 返回包含 `rows/total/callerKeys/by/series` 的 Magpie 结构；rows 仅含该 key，
  callerKeys/by.callerKey/series[*].by.callerKey 仅含该 key，其它 key 不出现在响应中；
  请求 Magpie 时 period 被映射为 `last:24h` 并原样返回 `period: "last:24h"`。

#### Scenario: WebSocket 订阅推送
- GIVEN 设备已连接并发送 `usage.subscribe`（含 id 与 period/offset/limit 参数）
- WHEN 首帧查询完成
- THEN 立即返回同 id 的 `usage.result`（不带 `push`）；随后服务端按间隔或配置变更推送
  `push=true`、同 id 的 `usage.result`；发送 `usage.unsubscribe` 后不再推送。

#### Scenario: 未知 API-KEY
- GIVEN 提供的 API-KEY 不在 Magpie caller keys 中
- WHEN 调用用量查询
- THEN 返回 404 可读错误，不泄露任何用量数据。

### Requirement: 服务信息查询（官方 /v1/magpie/me）

Hive SHALL 提供 `POST /api/token-api/magpie/me`（Hive 认证）与 WebSocket `service.query`
（携带 id），用授权码解析出的 API-KEY 作为 Bearer 调官方 Magpie `/v1/magpie/me`，
原样返回 `{name,readOnly,version,tiers,models,limits,usage,topModels}` 结构（模型列表、
额度限额与周期用量），供客户端「服务」页展示。REST 端点 MUST 与用量查询一样校验
API-KEY 属于调用账号（管理员控制台除外）；WS 返回 `service.result`（成功）或
`service.error`（失败，错误码与 WS 用量错误一致），不得回显上游原始错误体。

#### Scenario: 服务信息返回模型与额度
- GIVEN 授权码已配置模板且其 API-KEY 可用
- WHEN 客户端发送 `service.query`（带 id）
- THEN 立即返回同 id 的 `service.result`，data 含 Magpie 的 `models/limits/usage/version` 字段。

#### Scenario: 网关拒绝 API-KEY
- GIVEN `/v1/magpie/me` 返回 401
- WHEN 调用服务信息查询
- THEN 返回可读错误（REST 400 `E_VALIDATION` / WS `service.error`），不泄露 key 或上游响应体。

### Requirement: Token scope 与 CLI 契约

Token API 读写操作 SHALL 受 `tokenapi:read` / `tokenapi:write` scope 约束，reveal MUST
要求 `tokenapi:reveal` scope（`tokenapi:read` 与 `tokenapi:write` 均不足以 reveal，除非
同时带有 `tokenapi:reveal`；浏览器会话按 `requireScope` 语义放行并保持属主/管理员边界）；
`tokenapi:reveal` MUST 属于 scope 白名单。所有 HTTP 操作 MUST 登记 CLI projection 并通过
`hive spec check`、`hive spec lint-cli` 与 CLI `gen --check`；`hive token-api me --api-key`
MUST 覆盖 `POST /api/token-api/magpie/me`。

#### Scenario: 只读令牌拒绝写操作
- GIVEN 仅有 `tokenapi:read` 的 PAT
- WHEN 调用创建授权码/应用模板
- THEN 返回 403；列表/详情读取成功。

#### Scenario: reveal 需要 tokenapi:reveal
- GIVEN 仅有 `tokenapi:read` 或仅有 `tokenapi:write` 的 PAT
- WHEN 调用 `POST /api/token-api/codes/{id}/reveal`
- THEN 返回 403；带有 `tokenapi:reveal` 的 PAT 返回 200 与完整明文并写审计。

#### Scenario: 契约无漂移
- GIVEN 改动已提交
- WHEN 运行 `go run ./cmd/hive spec check` 与 `go run ./cmd/hive spec lint-cli` 及 CLI `hive gen --check`
- THEN 均以 0 退出；`hive token-api me` 与 `hive token-api codes reveal` 均可解析执行。
