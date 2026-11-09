# tunnel-gateway Specification

## Purpose
TBD - created by archiving change tunnel-worker-service. Update Purpose after archive.

## Requirements

### Requirement: channel 路由注册

tunnel.worker SHALL 在创建通道时通过服务令牌向 site.worker 注册
`{host, targetKind:"channel", target:"<FRPS_VHOST_URL>", domainId:<channelId>}` 路由；
site.worker MUST 复用既有 host 解析/幂等/冲突/缓存语义；注册失败 MUST 使通道创建失败
并回滚，不得留下「有通道、无路由」的半状态。

#### Scenario: 注册成功

- **WHEN** 创建通道且 site.worker 可达
- **THEN** `site_routes` 出现 active channel 路由，target 指向 frps vhost 回环地址

#### Scenario: 网关冲突

- **WHEN** 同一 host 已有其他来源的 active 路由（如 user_domains 的 upstream）
- **THEN** site.worker 返回 409 `E_ROUTE_CONFLICT`，通道创建回滚并返回冲突

### Requirement: channel 转发 Host 保真

site.worker SHALL 对 `target_kind='channel'` 的路由保留原始站点 Host
（`<slug>-<username>.site.fde2e.com`）转发到目标（frps vhost），不得像 upstream 路由那样
改写 Host 为目标 host；MUST 保留 method/path/query/body、追加 `X-Forwarded-For`、
设置 `X-Forwarded-Host`、过滤 hop-by-hop 头；上游不可达 502、超时 504 品牌页；
upstream 路由的既有 Host 改写行为 MUST 保持不变。

#### Scenario: vhost 按原始 Host 选路

- **WHEN** 请求 `Host: app-zhangsan.site.fde2e.com` 命中 channel 路由
- **THEN** frps vhost 收到的 `Host` 仍为 `app-zhangsan.site.fde2e.com`，按 subdomain 命中 proxy

#### Scenario: upstream 不受影响

- **WHEN** 请求命中 `target_kind='upstream'` 路由
- **THEN** 上游收到的 Host 仍为目标 host（与既有行为一致）

### Requirement: frps 每通道鉴权

frps SHALL 通过 server plugin 对 Login/NewProxy 做每通道鉴权：plugin MUST 校验
`channelId/channelToken` 与 active 未过期通道的哈希一致；NewProxy MUST 校验
`proxy_name/subdomain/proxy_type` 属于该通道；不符 MUST 拒绝。frps MUST NOT 配置全局
`auth.token`（frp 的 auth.token 同时是控制连接加密密钥，无法 per-channel），控制连接
MUST 由 TLS 保护；用户 frpc 只持有自己的通道令牌。

#### Scenario: 合法通道登录

- **WHEN** frpc 以有效通道令牌 + channelId 登录并注册 subdomain proxy
- **THEN** plugin 放行，frps 用空 token 完成 Login 校验并建立控制连接

#### Scenario: 伪造/过期令牌

- **WHEN** 通道令牌错误、通道 revoked/expired，或 proxy 的 subdomain/name 不属于该通道
- **THEN** plugin 拒绝，frps 不建立该 proxy

### Requirement: 吊销与过期生效

通道吊销/过期后，site.worker 路由 MUST 被吊销（本实例立即、多实例 ≤1 TTL），公网请求
MUST 返回 404；frps plugin MUST 拒绝该通道的新登录/新 proxy。已建立连接的既有访问
MUST 因路由吊销而不可达；重新生效 MUST 通过重新创建通道完成。

#### Scenario: 吊销后公网 404

- **WHEN** 吊销通道后请求其域名
- **THEN** site.worker 返回品牌化 404，不发起 frps 上游请求

#### Scenario: 过期回收

- **WHEN** reaper 发现 active 通道已过期
- **THEN** 先吊销 site.worker 路由再置 expired 并写审计；路由吊销失败则保留 active 重试

### Requirement: 健康与可观测性

tunnel.worker SHALL 提供 `GET /healthz`（DB 探活）；网关请求日志 MUST 记录 host/method/
path/status/duration/routeVersion/targetKind，MUST NOT 记录令牌、cookie、authorization
或 body；frps plugin 拒绝事件 SHALL best-effort 落审计。

#### Scenario: 健康检查

- **WHEN** 数据库可达
- **THEN** `/healthz` 返回 200 `{ok:true}`

#### Scenario: 日志脱敏

- **WHEN** 任一网关/plugin 请求被记录
- **THEN** 日志与审计中不出现通道令牌明文
