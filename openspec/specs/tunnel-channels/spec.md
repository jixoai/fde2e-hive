# tunnel-channels Specification

## Purpose
TBD - created by archiving change tunnel-worker-service. Update Purpose after archive.

## Requirements

### Requirement: 通道模型与生命周期

tunnel.worker SHALL 以 `tunnel_channels` 表为通道状态的唯一事实源：每条通道包含
`user_id/username/slug/subdomain/proxy_name/fqdn/token_hash/target_host/target_port/
status/expires_at`，状态 MUST 为 `active|revoked|expired`；同一时刻同一 fqdn 与同一
`(user_id, slug)` 只允许一条 active 记录。通道 MUST 有显式有效期，过期即不可再登录/转发。

#### Scenario: 创建通道

- **WHEN** 以合法 userId/username/slug/targetHost/targetPort 调用创建接口
- **THEN** 落一条 active 通道，`fqdn=<slug>-<username>.site.fde2e.com`，
  `expires_at` 按默认有效期生成，并返回一次性通道令牌

#### Scenario: 有效期内重复创建同域名

- **WHEN** 同一用户对同一 slug 再次创建通道
- **THEN** 返回 409 `E_TUNNEL_CONFLICT`，不产生第二条 active 行

#### Scenario: 过期通道

- **WHEN** 通道 `expires_at` 已过
- **THEN** 状态变为 `expired`，网关路由被吊销，后续 frpc 登录/新 proxy 被拒绝

### Requirement: 每通道令牌只存哈希

创建通道 SHALL 生成至少 256 位随机令牌；明文 MUST 只在创建响应返回一次，数据库 MUST
只存 SHA-256 哈希；列表/详情/审计/日志 MUST NOT 回显令牌明文。令牌校验 MUST 使用
常量时间比较。

#### Scenario: 创建响应返回令牌

- **WHEN** 创建通道成功
- **THEN** 响应含一次性 `token` 与可直接粘贴的 frpc 配置，数据库只存哈希

#### Scenario: 列表不回显令牌

- **WHEN** 查询通道列表或详情
- **THEN** 响应不含令牌明文或可逆凭证，仅含通道元数据

### Requirement: 服务令牌 API

tunnel.worker SHALL 提供服务令牌鉴权的通道 API：`POST /api/channels`（创建并同步
site.worker channel 路由）、`GET /api/channels`（按 user/all/status 查询）、
`DELETE /api/channels/:id`（幂等吊销）。鉴权 MUST 使用 `TUNNEL_SERVICE_SECRET` 的
HMAC-SHA256 签名（method + path/query + body hash + 时间窗）；缺失密钥 MUST 503，
签名失败 MUST 401 且不执行写操作。

#### Scenario: 合法服务签名

- **WHEN** hive 以当前时间戳和正确签名调用通道 API
- **THEN** 请求被接受并按语义执行

#### Scenario: 篡改/过期签名

- **WHEN** method/path/body 被篡改、时间戳超窗或密钥缺失
- **THEN** 分别返回 401/503，不产生任何写操作

### Requirement: 配额

tunnel.worker SHALL 在事务内以 `advisory_xact_lock` 严格限制每账号 active 通道数与
每账号 24 小时创建数；超限 MUST 返回 409 `E_TUNNEL_QUOTA` 并带
`{quota:"active"|"daily",limit,used}`；并发创建 MUST NOT 突破上限。

#### Scenario: active 配额

- **WHEN** 账号已有 active 通道数达到上限后再创建
- **THEN** 返回 409 `E_TUNNEL_QUOTA`，不落新行、不建路由

#### Scenario: 日创建配额

- **WHEN** 账号 24 小时内创建次数达到上限后再创建
- **THEN** 返回 409 `E_TUNNEL_QUOTA`（quota=daily），不落新行

### Requirement: 审计

tunnel.worker SHALL 以 append-only `tunnel_events` 记录
`tunnel.channel.create/revoke/expire/reject` 与 `tunnel.plugin.reject`；事件 MUST NOT
含价格/套餐字段，MUST NOT 含令牌明文。创建/吊销的审计写失败 MUST 使操作失败并补偿
（create 撤销路由与行；revoke 返回可重试错误）。

#### Scenario: 创建落审计

- **WHEN** 创建通道成功
- **THEN** `tunnel_events` 有对应 `tunnel.channel.create` 行，meta 含 channelId/fqdn

#### Scenario: 审计失败补偿

- **WHEN** 创建成功后审计写入失败
- **THEN** 已建 site.worker 路由与通道行被撤销，接口返回 5xx，不返回令牌

### Requirement: hive 用户面代理

Hive SHALL 提供 `GET /api/tunnels/options`、`POST/GET /api/tunnels`、
`DELETE /api/tunnels/:id`：普通账号 MUST 只能看到/操作自己的通道；admin 可
`all=true`/`userId=` 查看与吊销；创建 MUST 经服务令牌调用 tunnel.worker 并写
`auth_events` 的 `tunnel.channel.create`，审计失败 MUST 反向吊销；令牌不可配置时
MUST 503。

#### Scenario: 普通账号越权

- **WHEN** 非 owner 非 admin 吊销他人通道
- **THEN** 返回 403，通道保持不变

#### Scenario: 创建审计失败

- **WHEN** tunnel.worker 创建成功但 hive 审计写入失败
- **THEN** hive 反向吊销该通道并返回 5xx，不留下无审计的 active 通道
