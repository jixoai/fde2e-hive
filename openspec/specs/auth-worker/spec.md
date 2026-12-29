# auth-worker Specification

## Purpose

Hive 四个服务面之一（认证核心）：以服务级身份核验 API（`auth.worker.fde2e.com`，
`GET /v1/healthz` + `POST /v1/introspect`）让 site/tunnel/webrtc 等 worker 在互联互认时
核验「某会话对应哪个账号、具备哪些能力」。认证引擎（better-auth）仍内嵌 hive API 进程，
本面只做只读核验（不签发/刷新/注销会话、不承载用户登录域），暴露面由独立 vhost 限定为
`/v1/*`。

## Requirements

### Requirement: auth worker 面边界（引擎内嵌不变）

`auth.worker.fde2e.com` SHALL 只是 hive API 之上的**服务级身份核验面**：认证引擎
（better-auth）MUST 继续内嵌 `apps/api` 进程与同一数据库，本 change MUST NOT 抽取容器、
MUST NOT 提供登录/注册/改密/登出/会话签发等用户面端点；人类账号的登录域 MUST 变更为统一
登录中心 `accounts.fde2e.com`（Alpha 零兼容一次性切换，原「用户登录域必须仍只有
hive.fde2e.com」不再成立），`hive.fde2e.com` 仅作为内部管理端通过 accounts 登录换取
host-only 管理会话。

#### Scenario: 引擎仍在 hive 内

- **WHEN** 检查 auth worker 面实现
- **THEN** 会话解析由 `apps/api` 内的引擎实例完成（`auth.api.getSession`），
  无独立认证进程/镜像/数据库

#### Scenario: 非核验端点不存在

- **WHEN** 在 auth worker 面请求 `/api/*`（如 `/api/auth/me`）
- **THEN** 返回 404，不触达 hive 产品面路由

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

### Requirement: 账号快照字段

核验成功时响应 SHALL 含 `{ok:true, account, session:{expiresAt}}`：
`account.id/username/displayName/realm/actorKind/createdVia/mustChangePassword`
取自 `user` 表（旧 `kind`/`parentAccountId` 字段 MUST 删除，不再返回）；
`account.status` 为派生值（`banned` 为真 → `"banned"`，否则 `"active"`）；
`session.expiresAt` 为会话绝对到期时间。

#### Scenario: 字段完整

- **WHEN** 有效会话核验成功
- **THEN** `account` 含 id/username/displayName/realm/actorKind/status/banned/
  mustChangePassword/createdVia/capabilities（含组织继承标注）；`session.expiresAt`
  可解析为时间；不出现旧 `kind`/`parentAccountId`

### Requirement: 账号快照能力继承

`account.capabilities` SHALL 为**有效能力集**（自身未过期直接 grants ∪ 所属 active 组织未过期
`org_capability_grants`，同 slug 以自身未过期行优先、多组织取并集），并 MUST 标注每项/
继承能力是否来自组织继承（如能力项携带来源标注或 `inheritedCapabilities` 列表，供消费方
区分直接与组织继承；来源 `capability_grants` / `org_capability_grants`）。

#### Scenario: 能力继承

- **WHEN** 组织成员会话核验（成员自身无某能力，所属 active 组织持有该未过期能力）
- **THEN** `capabilities` 含自身有效能力与所属 active 组织有效能力的并集（同名以自身未过期为准），
  组织来源能力标注为组织继承；非 active 组织或已过期 grants 不计入

### Requirement: 封禁与强改密标志

被封禁账号的**存活会话** MUST 返回 200 并置 `banned=true`、`status="banned"`
（事实查询语义，由消费方决策）；`mustChangePassword=true` MUST 同样 200 返回标志
（不套用强改密门）。

#### Scenario: 封禁账号

- **WHEN** 账号被禁用但会话行仍存在（多实例/竞态场景）时核验
- **THEN** 200，`banned=true` 且 `status="banned"`

#### Scenario: 首登强改密账号

- **WHEN** `mustChangePassword=true` 的账号会话核验
- **THEN** 200，`mustChangePassword=true`，不返回 403 强改密门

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

### Requirement: 限流

`/v1/introspect` SHALL 按客户端 IP 限流 60 次/分钟（独立桶，与登录/注册/域名/通道桶
互不影响）；超限 MUST 429 且带 `Retry-After`；IP 解析不出时归入统一桶。

#### Scenario: 超限

- **WHEN** 同 IP 一分钟内第 61 次调用
- **THEN** 429 `E_RATE_LIMITED`，响应含 `Retry-After`

### Requirement: 暴露面与部署资产

`deploy/hive/nginx/auth.worker.fde2e.com.conf` SHALL 仅暴露 `= /v1/healthz`
（GET/HEAD，其余 405）与 `^~ /v1/`（透传 Host/Cookie/body，timeout 10s），
其余路径 MUST 404；80 MUST 301 到 https；证书 MUST 复用 `*.worker.fde2e.com`。
`deploy/hive/deploy.sh` 与 `deploy/hive/README.md` SHALL 将该 vhost 纳入
安装/校验/健康清单；本 change MUST NOT 新增端口、容器、数据库迁移或新秘密。

#### Scenario: 最小暴露

- **WHEN** 在 auth.worker 域请求非 `/v1/*` 路径
- **THEN** 404（`/api/*`、`/healthz`、SPA 路径均不暴露）

#### Scenario: 部署清单同步

- **WHEN** 阅读 deploy.sh 与 README 的 vhost/健康清单
- **THEN** `auth.worker.fde2e.com` 与 `/v1/healthz` 断言在列，
  README 注明「需重建 api 镜像；无新端口/新 env/无迁移」
