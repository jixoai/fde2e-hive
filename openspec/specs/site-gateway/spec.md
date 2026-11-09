# site-gateway Specification

## Purpose
TBD - created by archiving change tenant-domains-and-site-worker. Update Purpose after archive.

## Requirements

### Requirement: 站点 Host 解析

site-worker SHALL 仅接受 `<service>-<username>.site.fde2e.com` 形态的 Host（大小写不敏感、
去端口、去尾点），其中 service MUST 命中白名单、username MUST 符合账号规则；其它 Host
MUST 视为未注册并返回品牌化 404。

#### Scenario: 合法 Host 解析

- **WHEN** 请求 Host 为 `app-zhangsan.site.fde2e.com`
- **THEN** 解析出 service=`app`、username=`zhangsan` 并进入路由查找

#### Scenario: 非法 Host

- **WHEN** Host 缺段、含非法字符或不在站点根域下
- **THEN** 返回品牌化 404，不查询/不泄露内部路由

### Requirement: 路由注册表管理 API

site-worker SHALL 提供服务令牌鉴权的路由管理 API：`POST /api/routes`（幂等注册，
同 host 内容变更 version 递增，跨 domain 冲突 409）、`GET /api/routes`（对账清单）、
`DELETE /api/routes/:host`（幂等吊销）。所有写操作 SHALL 落路由事件审计。

#### Scenario: 幂等注册

- **WHEN** 以相同 host/target/domainId 重复 POST
- **THEN** 返回成功且不改变 version，不产生重复行

#### Scenario: 冲突检测

- **WHEN** host 已有 active 路由且 `domain_id` 不同
- **THEN** 409 `E_ROUTE_CONFLICT`，原路由不被覆盖

#### Scenario: 幂等吊销

- **WHEN** 对不存在或已吊销的 host 调用 DELETE
- **THEN** 返回 200；已有路由被置 revoked 且 version 递增

### Requirement: 服务令牌签名

hive 与 site-worker 之间的服务请求 SHALL 使用 `SERVICE_SECRET` 的 HMAC-SHA256 签名：
`x-hive-ts` 为毫秒时间戳，`x-hive-sign` 覆盖 signing string
`v1|METHOD|PATH_WITH_QUERY|timestamp|sha256(body)`；服务端 MUST 校验时间窗（±300s）、
body 哈希与常量时间签名比较，任一项不符 MUST 401。密钥 MUST NOT 入库或落日志。

#### Scenario: 合法签名通过

- **WHEN** hive 以当前时间戳与正确签名调用管理 API
- **THEN** 请求被接受

#### Scenario: 篡改或过期拒绝

- **WHEN** method/path/body 被篡改、时间戳超出窗口或签名错误
- **THEN** 401 `E_UNAUTHENTICATED`，不执行任何写操作

### Requirement: 网关反向代理

已注册且 active 的路由 SHALL 将请求按原 method/path/query/body 流式代理到目标
（`http://upstream` 形态），改写 Host 并追加 X-Forwarded-*，过滤 hop-by-hop 头；
上游不可达返回 502、超时返回 504（品牌化错误页）。未注册/已吊销路由 MUST 返回品牌化 404。

#### Scenario: 代理成功

- **WHEN** 请求命中 active 路由
- **THEN** 上游收到原方法、路径、查询与 body，客户端收到上游状态与响应体

#### Scenario: 已吊销路由

- **WHEN** 路由已吊销后请求该 Host
- **THEN** 返回 404，不发起上游请求

### Requirement: 热更新与可观测性

路由变更 SHALL 在秒级生效：site-worker 使用内存缓存（默认 TTL 1s，负缓存同 TTL），
管理 API 写后立即失效本实例缓存；多实例最迟一个 TTL 周期生效。系统 SHALL 提供
`GET /healthz`，并为每个网关请求输出结构化日志（不记录 cookie/authorization/body），
网关错误与路由变更 SHALL 尽力写审计事件。

#### Scenario: 注册后立即可达

- **WHEN** 通过管理 API 注册路由后立即请求该 Host
- **THEN** 本实例无需重启即可按新路由代理（缓存已失效）

#### Scenario: 吊销后秒级失效

- **WHEN** 路由被吊销后超过一个 TTL 周期再请求
- **THEN** 返回 404；期间不得继续使用已吊销路由
