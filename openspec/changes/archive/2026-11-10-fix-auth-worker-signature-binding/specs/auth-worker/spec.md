# auth-worker Specification

## MODIFIED Requirements

### Requirement: 健康探针

auth worker 面 SHALL 提供公开 `GET /v1/healthz`，语义为**依赖探活**（数据库可用性），
与 hive `/healthz`（进程探活）独立：DB 可达 MUST `200 {"ok":true}`，不可达 MUST
`503 {"ok":false}` 且响应不含错误细节；非 GET/HEAD MUST 405（由 vhost 层承担——
应用层直连对非 GET 的该路径为 404 语义等价拒绝，均不构成可达面）。

#### Scenario: DB 可用

- **WHEN** 数据库可查询时请求 `GET /v1/healthz`
- **THEN** 200 且 body 为 `{"ok":true}`

#### Scenario: DB 不可用

- **WHEN** 数据库探活失败时请求 `GET /v1/healthz`
- **THEN** 503 且 body 为 `{"ok":false}`

### Requirement: 会话核验接口

auth worker 面 SHALL 提供 `POST /v1/introspect`，仅限**已验签的服务调用方**使用。
被核验的会话凭据 MUST 由请求体承载：`{"cookie":"<原始 Cookie 头值>"}`——凭据进 body
（而非独立头）以便签名覆盖 body hash，使签名与凭据**绑定**，杜绝 ±300s 内签头被重放
至他人凭据（复核 H1 加固）。请求体非 JSON、缺 `cookie` 字段或长度非法（空或 >16 KiB）
MUST 400 `E_VALIDATION`。服务端 MUST 用该值经引擎 `getSession` 核验会话
（MUST NOT 自行解析/比对 session token、MUST NOT 启用 cookie 缓存）。
无会话、会话已过期/已被吊销（含改密全吊销）、账号行不存在 MUST 返回 401
`E_INVALID_SESSION`。

#### Scenario: 有效会话核验

- **WHEN** 服务方以正确服务签名（body 含有效 Cookie）调用 `/v1/introspect`
- **THEN** 200，返回账号快照（字段见「账号快照字段」要求）

#### Scenario: 改密后旧会话

- **WHEN** 账号改密（既有语义：全部会话吊销）后用旧 Cookie 核验
- **THEN** 401 `E_INVALID_SESSION`

#### Scenario: 无 Cookie

- **WHEN** 签名正确但请求体缺 `cookie` 字段（含请求体非 JSON／空体）
- **THEN** 400 `E_VALIDATION`（凭据缺失属请求形状错误；会话无效才为 401）

#### Scenario: 签名与凭据绑定

- **WHEN** 以 user1 凭据的签名配 user2 凭据的请求体
- **THEN** 401 `E_SERVICE_AUTH`（body hash 不符）

### Requirement: 服务签名鉴权

`/v1/introspect` MUST 使用共享服务签名规范（`packages/shared`：
`v1\n<METHOD>\n<PATH_WITH_QUERY>\n<timestampMs>\n<sha256(body)hex>`，
头 `x-hive-ts`/`x-hive-sign`，时间窗 ±300s，常量时间比较）；`PATH_WITH_QUERY` MUST
取**原始 request-target**（保留 %-编码、不做路径解码——复核 H2 加固：解码后路径会让
`/v1/%69ntrospect` 等变体以 `/v1/introspect` 的签名通过验签）；缺 `SERVICE_SECRET`
MUST 503（明确未配置）；缺头/时间戳非法或超窗/body 篡改/签名不符 MUST 401
`E_SERVICE_AUTH` 且不执行任何查询副作用。该路由 MUST NOT 依赖浏览器 Origin/Referer
校验（服务间调用），鉴权 MUST 完全由签名承担。请求的 Cookie（含请求体内的凭据值）、
签名、时间戳与 body MUST NOT 写入日志或响应。

#### Scenario: 合法签名

- **WHEN** 调用方以当前时间戳与正确签名调用
- **THEN** 请求进入会话核验流程

#### Scenario: 篡改/过期

- **WHEN** 签名不符、时间戳超出 ±300s、body 被篡改或缺签名头
- **THEN** 401 `E_SERVICE_AUTH`，响应与日志均不含凭据明文

#### Scenario: 原始路径验签

- **WHEN** 以 `/v1/introspect` 的签名请求 `%-编码变体`（如 `/v1/%69ntrospect`）
- **THEN** 不为 200（401 签名不符或 404 未匹配，均拒绝）

#### Scenario: 未配置密钥

- **WHEN** 服务端未配置 `SERVICE_SECRET`
- **THEN** 503 `E_UNAVAILABLE`，不静默放行
