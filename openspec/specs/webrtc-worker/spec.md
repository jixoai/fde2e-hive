# webrtc-worker Specification

## Purpose
TBD - created by archiving change webrtc-worker-service. Update Purpose after archive.

## Requirements

### Requirement: 服务令牌鉴权（HMAC）

`apps/webrtc-worker` 的凭证签发与管理 API SHALL 仅接受携带完整 HMAC 服务令牌头
（`X-FDE2E-Service` / `X-FDE2E-Timestamp` / `X-FDE2E-Nonce` / `X-FDE2E-Signature`）的请求；
签名 SHALL 按 design §2 的 canonical string 与 `SERVICE_SECRET` 计算，SHALL 使用常量时间
比较，SHALL 校验 ±300s 时间窗并拒绝 nonce 重放。任一项不满足 MUST 返回 401 且不得降级为
匿名访问。

#### Scenario: 合法签名通过

- **WHEN** 调用方按 design §2.4 向量构造请求（方法/路径/时间戳/nonce/body 与签名一致）
- **THEN** 请求被接受并进入业务处理

#### Scenario: 签名或窗口异常拒绝

- **WHEN** 签名错误、body/路径被篡改、时间戳超出窗口或同一 nonce 重复使用
- **THEN** 返回 401 `E_SERVICE_UNAUTHENTICATED`（`extra.reason` 标明原因），
  且不产生凭证、不写业务审计行

### Requirement: 临时 TURN 凭证签发

`POST /v1/turn-credentials` SHALL 按 `account` / 可选 `sub` 签发 coturn REST 临时凭证：
`username = "<expiry>:<sub>"`、`credential = base64(HMAC-SHA1(TURN_SECRET, username))`；
TTL 缺省 3600s，SHALL 允许 300..86400s 配置/传参，越界 MUST 400。响应 SHALL 同时返回
可直接使用的 `iceServers`（STUN + TURN UDP/TCP）与当前配额快照。

#### Scenario: 签发成功

- **WHEN** 合法服务令牌调用 `POST /v1/turn-credentials {account, sub?, ttlSeconds?}`
- **THEN** 返回 200，`username` 前缀为到期 Unix 秒、密码与独立 HMAC 计算一致，
  `turn_credentials` 新增一行且 `expires_at` 与 TTL 一致

#### Scenario: 参数非法

- **WHEN** `account`/`sub` 不符合 `^[A-Za-z0-9._-]{1,64}$`，或 TTL 越界
- **THEN** 返回 400 `E_VALIDATION`，不签发、不入库

### Requirement: 配额与封禁

系统 SHALL 对每个账号执行并发有效凭证数与 24h 滚动日额度限制；超额 MUST 返回 429
（`E_TURN_CONCURRENT_QUOTA` / `E_TURN_DAILY_QUOTA`）并带 `Retry-After`；被封禁账号 MUST
返回 403 `E_TURN_BANNED`。同一账号的签发 MUST 串行化（行锁）以保证并发请求不能绕过额度。

#### Scenario: 并发额度耗尽

- **WHEN** 账号有效凭证数达到 `concurrent_limit` 后再次签发
- **THEN** 返回 429 `E_TURN_CONCURRENT_QUOTA`，`Retry-After` ≥ 最早凭证剩余 TTL

#### Scenario: 日额度耗尽

- **WHEN** 账号 24h 内签发数达到 `daily_limit` 后再次签发
- **THEN** 返回 429 `E_TURN_DAILY_QUOTA`，`Retry-After` ≥ 最早一笔滑出 24h 窗口的秒数

#### Scenario: 封禁账号

- **WHEN** 账号处于封禁态时签发凭证
- **THEN** 返回 403 `E_TURN_BANNED`，不产生凭证行

### Requirement: 审计与用量观测

每次成功签发 SHALL 在同一事务写入 `turn.credential.issue` 审计事件；审计写失败 MUST
导致签发整体失败（fail-closed）。拒绝签发 SHALL 记录 `turn.credential.denied`
（`meta.reason`）。审计与响应 MUST NOT 包含密码、`TURN_SECRET`、`SERVICE_SECRET` 或签名原文。

#### Scenario: 签发即审计

- **WHEN** 凭证签发成功
- **THEN** `webrtc_events` 出现 `turn.credential.issue` 行（含 account/sub/expiresAt/via），
  且 meta 中不存在 `credential`/`password` 字段

#### Scenario: 审计失败不签发

- **WHEN** 审计写入失败
- **THEN** 整个签发事务回滚，调用方收到 5xx，绝无「已返回凭证但无审计」的窗口

### Requirement: ICE 配置面

`GET /v1/ice` SHALL 在无服务令牌时仅返回一期公共 STUN 形态
`{"iceServers":[{"urls":["stun:webrtc.fde2e.com:3478"]}]}`（`max-age=300`）；
携带完整服务令牌与 `account` 时 SHALL 返回 STUN + 带临时凭证的 TURN（`no-store`）；
仅携带部分/非法服务令牌头 MUST 返回 401，不得静默降级为匿名响应。

#### Scenario: 匿名只给 STUN

- **WHEN** 未带任何 `X-FDE2E-*` 头的客户端请求 `/v1/ice`
- **THEN** 响应与一期逐字一致，不含 TURN 条目与任何凭证

#### Scenario: 签名调用给 TURN

- **WHEN** 合法服务令牌带 `?account=` 请求 `/v1/ice`
- **THEN** 返回 STUN + TURN（UDP/TCP）条目，并完成一次凭证签发与配额记账

#### Scenario: 半套签名头拒绝

- **WHEN** 请求只带部分 `X-FDE2E-*` 头或签名非法
- **THEN** 返回 401（不返回匿名 STUN 响应）

### Requirement: 健康探针

`GET /healthz` SHALL 检查数据库可用性与 coturn 可达性（UDP STUN Binding，超时可配）；
两项均正常 SHALL 返回 200，任一失败 SHALL 返回 503 并给出 `{db, coturn}` 状态；
响应 MUST NOT 暴露 secret 或内部连接串。

#### Scenario: 健康

- **WHEN** 数据库可查询且 coturn 在超时内返回 Binding 成功
- **THEN** 200 `{ok:true, db:"ok", coturn:{reachable:true, rttMs}}`

#### Scenario: coturn 不可达

- **WHEN** coturn 探针超时/无响应
- **THEN** 503 `{ok:false, db:"ok", coturn:{reachable:false, error}}`

### Requirement: 管理 API

系统 SHALL 提供（均要求服务令牌）：配额读取/更新、账号封禁/解封、
用量统计（签发/拒绝/活跃凭证/按天序列/最近事件）与活跃凭证查询；
配额与封禁变更 SHALL 落审计（`turn.quota.update` / `turn.account.ban` /
`turn.account.unban`）。管理响应 MUST NOT 返回凭证密码。

#### Scenario: 配额调整

- **WHEN** 管理员调用 `PUT /v1/admin/quotas/:account` 修改并发/日额度
- **THEN** 返回更新后的配额，后续签发按新额度执行，并落 `turn.quota.update`

#### Scenario: 封禁与解封

- **WHEN** 调用 ban 后签发，再调用 unban 后签发
- **THEN** 前者 403，后者恢复 200；两次管理动作均有审计

#### Scenario: 未授权管理调用

- **WHEN** 无有效服务令牌调用任一 `/v1/admin/*`
- **THEN** 401，不产生任何变更
