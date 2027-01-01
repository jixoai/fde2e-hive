# token-api Specification

## Purpose
FDE2E Hive 的 Token API 应用服务：参数化配置模板与批量应用、授权码/设备席位/注销、WebSocket 控制面（席位广播/配置推送/断开停内核）、Magpie 用量与服务信息（/v1/magpie/me）代理。

## Requirements

### Requirement: 配置模板参数化

Hive SHALL 提供账号级 Token API 配置模板 CRUD；模板 body MUST 为 JSON object，支持
`client` 与 `server` 两段：`client` MUST 含非空 `routes` 数组并可含
`listen/apiKey/injectHeaders`（仅此段解析渲染后下发给客户端 WebSocket）；`server` MUST
含 `url`（Magpie Web 的 http/https origin），可含 `webKey`（`{{MAGPIE_WEB_KEY}}`，密文存储，
可选）与 `apiKey`（缺省继承 client.apiKey 或注入头）；`server` 段 MUST NOT 出现在任何客户端
welcome/config 推送中。服务端 MUST 自动识别 body 中全部 `{{name}}` 占位符并形成参数字段
列表（含 label/secret 元数据）。应用模板到授权码或成员 access 时 MUST 要求每个参数字段
非空，否则整体拒绝且不写入任何目标；替换后 MUST 不存在未解析占位符。服务端用量/服务
查询 MUST 按授权码解析出的模板 `server.url` 选择对应 Magpie 实例：配置 `server.webKey`
时经 Web 登录按 caller key 查询，未配置 `server.webKey` 时经该 origin 的 `apiKey` Bearer
网关用量接口 `/v1/magpie/usage/requests` 直接查询；旧扁平模板按线路 `serverName`/host
推断 origin（宿主 `magpie.aiweb.xin` 或未配置 origin 时 fallback 全局
`MAGPIE_WEB_URL/MAGPIE_WEB_KEY`）。模板 `client.routes[*].kind` MUST 仅允许空、
`direct`/`proxy`/`relay`/`service`；`service` 表示经服务方 HTTPS（ALPN HTTP/1.1）直连线路。
默认模板 MUST 提供 FDE2E 双线路（`fde2e-ip-direct` `154.81.12.236:28444`，`kind:"direct"`，
`serverName:"fde2e.aiweb.xin"`；`fde2e-service-direct` `fde2e.aiweb.xin:443`，`kind:"service"`，
`serverName:"fde2e.aiweb.xin"`）并带 `server` 段（`url:"https://fde2e.aiweb.xin"`、
`apiKey:"{{apiKey}}"`）；同时 MUST 保留 Magpie 旧双线路预设
（`ip-direct`/`service-direct` 指向 `magpie.aiweb.xin`，`server.url:"https://magpie.aiweb.xin"`、
`apiKey:"{{apiKey}}"`）供选择创建，默认新建模板预填 FDE2E 预设。

#### Scenario: 自动识别参数字段
- GIVEN 管理员提交 body 含 `"apiKey": "{{apiKey}}"` 与 `"server": "fde2e.aiweb.xin:443"`
- WHEN 保存模板
- THEN 响应 params 包含 `apiKey` 字段（默认 secret=true），不包含 `server`。

#### Scenario: 缺少参数拒绝应用
- GIVEN 模板声明参数 `apiKey`
- WHEN `POST /api/token-api/templates/{id}/apply` 对某授权码或成员 access 未提供 `apiKey` 或为空
- THEN 返回 400，响应指明缺失字段，且该目标模板绑定保持不变。

#### Scenario: 批量应用逐码参数
- GIVEN 同一模板与两个授权码
- WHEN 批量应用请求为两个授权码分别提供不同的 `apiKey`
- THEN 两个授权码均绑定该模板，解析后的配置分别包含各自的 APIKEY；在线设备收到 `config`
  推送。

#### Scenario: 批量应用逐目标参数
- GIVEN 同一模板与两个目标（授权码或成员 access）
- WHEN 批量应用请求为两个目标分别提供不同的 `apiKey`
- THEN 两者均绑定该模板，解析后的配置分别包含各自的 APIKEY；在线设备（含成员设备）收到
  `config` 推送。

#### Scenario: 双线路模板与 service 直连校验
- GIVEN 管理员提交含 `kind:"service"` 线路的模板或打开默认模板
- WHEN 保存模板 / 解析配置
- THEN `service` kind 通过校验（其它未支持 kind 返回 400），默认模板同时包含
  `fde2e-ip-direct`（154.81.12.236:28444，serverName fde2e.aiweb.xin）与
  `fde2e-service-direct`（fde2e.aiweb.xin:443）及 `server` 段（url fde2e.aiweb.xin，
  apiKey 占位）；另有保留的 Magpie 旧预设（`ip-direct` 154.81.12.236:28444 +
  `service-direct` magpie.aiweb.xin:443）。客户端内核将两条线路同池按容量动态分担。

#### Scenario: 模板 server 段按码隔离查询 Magpie
- GIVEN 授权码绑定拆分模板，server.url 指向 Magpie 实例 A；server.webKey 可配置为 A 的 web key（可选）
- WHEN 客户端发送 usage.query/usage.subscribe 或调用 REST 用量接口
- THEN 服务端按 server.url 选择 A：配置 webKey 时登录解析该码 apiKey 的 caller key；未配置
  webKey 时用该码 apiKey 作为 Bearer 调 A 的 `/v1/magpie/usage/requests`；返回请求列表；
  welcome/config 与任何客户端推送中都不出现 server 段、webKey 或 url；全局 MAGPIE_WEB_URL 不生效。

#### Scenario: 旧扁平模板推断网关 origin
- GIVEN 旧扁平模板无 server 段，线路 `serverName` 为 `fde2e.aiweb.xin`
- WHEN 查询该授权码用量
- THEN 服务端推断 origin `https://fde2e.aiweb.xin`，用模板 apiKey 直连网关用量接口返回请求列表；
  宿主 `magpie.aiweb.xin` 线路保持全局 MAGPIE_* Web 登录 fallback。

### Requirement: 授权码与设备席位

Hive SHALL 为账号提供访客授权码生成、列表、详情、修改（名称/席位上限）、注销、恢复、删除
与 reveal；授权码默认 `max_devices = 3`，后台可改但 MUST NOT 低于已绑定设备数；授权码
明文 SHALL 在创建响应返回，并可在任意时刻通过显式 reveal 再次查看（授权码不是一次性
凭据；每次 reveal MUST 写入审计），库内只存 sha256 hash 与 AES-256-GCM 密文。成员 access
共用 `token_api_codes` 行（kind=member）与同一设备席位表，但成员行没有可展示的授权码明文。

#### Scenario: 生成与注销
- GIVEN 已登录用户
- WHEN 创建授权码（未指定 maxDevices）
- THEN 返回 `TK-` 开头的 4 组授权码明文与 `maxDevices=3`；注销后状态为 `revoked`，在线
  WebSocket 收到 `revoked` 并断开，后续 `hello` 返回 `code_revoked`。

#### Scenario: 授权码始终可查看
- GIVEN 访客授权码已创建并已绑定设备
- WHEN 属主或管理员再次点击「查看授权码」/ 调用 reveal
- THEN 返回与创建时相同的完整明文；关闭弹窗后仍可再次点击查看，且不依赖剪贴板保留。

#### Scenario: 设备可见席位与其它设备
- GIVEN 授权码绑定设备 A 与 B，A 在线、B 离线
- WHEN 设备 A 发送 `hello` 并通过校验
- THEN `welcome.data.seats` 包含 `maxDevices=2`、`used=2` 与两台设备（A `self=true`,
  B `self=false`、`online=false`）；B 上线后 A 收到 `seats` 广播。

#### Scenario: 席位上限
- GIVEN 授权码（或成员 access）`max_devices=1` 且已绑定设备 A
- WHEN 设备 B 通过 WebSocket `hello` 绑定该授权码
- THEN 服务端返回 `device_limit` 错误并关闭，不新增设备行；设备 A 仍在线。

#### Scenario: 跨账号隔离
- GIVEN 账号 X 的授权码/模板/成员 access
- WHEN 账号 Y（非 admin）读取/修改/注销/应用
- THEN 返回 404，不泄露存在性或配置。

### Requirement: WebSocket 在线与配置推送

Hive SHALL 提供 `GET /api/token-api/ws` WebSocket；首帧 `hello` MUST 提交授权码（guest 分支）
或 `memberToken`（成员分支）、设备 id 与设备 secret；校验通过后下发 `welcome`（含
`kind`、成员分支 `member`、解析后的模板配置与席位）。模板更新、模板应用、席位变更 MUST
向该 access 在线连接推送最新 `seats` / `config`。成员 access 注销/删除、设备解绑或成员
账号/工作区封禁 MUST 主动断开会话（注销 4001 `revoked`、解绑 4003 `unbound`、封禁错误帧）。

#### Scenario: 成员令牌校验与断开
- GIVEN 成员已登录取得 memberToken
- WHEN 用正确 token+deviceId+deviceSecret 连接并 `hello`
- THEN 收到 `welcome.data.kind="member"` 与 `member` 信息；注销后收到 `revoked` 并以 4001
  关闭；解绑设备收到 `unbound` 并以 4003 关闭；封禁成员账号收到 `account_banned` 并断开；
  伪造/过期 token 返回 `invalid_member_token`，撤销后返回 `member_revoked`。

#### Scenario: 密码轮换失效成员令牌
- GIVEN 成员持有有效 `hm_` 设备令牌并可能在线连接
- WHEN 管理员重置初始密码、成员改密或邮箱验证码重置密码成功
- THEN 该成员全部 `token_api_member_tokens` 被删除，在线 Token API WebSocket 收到
  `invalid_member_token` 错误帧并关闭（`member_credentials_rotated`）；后续 `hello.memberToken`
  校验亦拒绝（须重新登录）；WS 绑定同时复核 `must_change_password=false`、凭据未过期且
  令牌签发不早于凭据更新时间。

#### Scenario: 模板更新推送
- GIVEN 设备 A（guest 或成员）已连接某 access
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
（服务端驱动的推送订阅；`usage.unsubscribe` 取消，新订阅替换旧订阅）。服务端 MUST 按授权码模板 `server.url`
（有 `server.webKey` 时登录 Magpie Web；无时用 apiKey Bearer 调网关用量接口 `/v1/magpie/usage/requests`；
旧模板/未配置时 fallback 全局 `MAGPIE_WEB_URL/MAGPIE_WEB_KEY`），解析 API-KEY 对应
caller key，代理 `/api/usage/requests`；返回 JSON MUST 保持 Magpie 顶层结构一致，且 `callerKeys` /
`by.callerKey` / `series[*].by.callerKey` 只包含该 API-KEY 自身，不泄露其它 key 的用量。
周期值 MUST 规范化为 Magpie 原生 id：`24h` 映射为 `last:24h`（Magpie 对未识别的周期会
静默回退 30d），并支持 `today/last:24h/7d/30d/all`。`usage.subscribe` 首帧立即返回
结果（无 push 标志），随后按间隔（默认 5s）与配置推送时推送 `push=true` 的
`usage.result`，直至会话关闭或取消订阅。

REST 与 WebSocket 用量响应 MUST 在返回前完成「实际 served 模型 → 请求模型」结构转换：
响应中的模型标识与显示名 MUST 只反映请求模型（`req`，空则退 `req_name`），MUST NOT
暴露实际 served / wire / routed / swapped 模型 ID 或显示名。

- `rows`：每行 `model` MUST 置为请求模型 id，`model_name` MUST 置为请求显示名
  （优先非空 `req_name`，否则请求 id）；`served` / `wire` / `routed` / `swapped`
  等实际/替换模型字段 MUST 被删除；`req` 与 `req_name` 均为空的行 MUST 删除
  `model` / `model_name`，MUST NOT 回退为实际模型；时间、耗时/速度、tokens、
  cache、cost、provider、agent、状态等业务字段保留。
- 服务端 MUST 先扫描全部 `rows` 建立实际模型（每行 `served` 与 `model`，支持精确与
  小写归一匹配）到请求模型的映射，并为同一请求模型维护显示名 label（优先非空
  `req_name`，否则请求模型 id）；同一实际模型映射到多个请求模型时 MUST 以确定性
  规则裁决（优先直接请求 `req` 非空、其次出现次数多、再按首次出现顺序），不得报错。
- `by.model` / `by.modelAt` / `series[*].by.model` / `series[*].by.modelAt`：模型
  条目或 map 键 MUST 映射为请求模型 id、名称 MUST 映射为请求显示名 label；
  `modelAt` 形如 `provider/served-model` MUST 保留 provider 前缀并输出
  `provider/requested-model`，显示名保留 ` · providerName` 后缀（providerName 可取
  自 `by.provider` 条目 id→name）。映射后同一 id/key 的条目 MUST 合并：数值聚合字段
  （calls/errors/retried/canceled/input/output/cache_read/cache_write/reasoning/
  cost/unpriced/timed/ttft_ms/decode_ms/decode_out/decode_n/up_*/down_bytes 等）与
  嵌套 `rates` 计数求和；若条目含 `tps`，MUST 按合并后的 `decode_out` / `decode_ms`
  重算；按原顺序输出到首次出现位置。
- `speeds`：条目 `model` / `name` MUST 映射为请求模型 id 与请求显示名；同一请求模型
  MUST 合并：`requests` / `tps_n` 求和，`tps` 按 `tps_n`（无则 `requests`）加权
  平均，`ttft_ms` / `ms` 按 `requests` 加权平均（无 `requests` 时按等权处理）。
- `provider_speeds`：按 provider + 请求模型合并，`model` / `name` 为请求模型 id 与
  显示名，`requests` / `tries` / `failed` / `swapped` 求和，`tps` 按 `tps_n` 加权
  平均，`ttft_ms` / `ms` 按 `requests` 加权平均，保留 provider / provider_name /
  icon；`asked` 若存在 MUST 映射为请求模型或删除，MUST NOT 暴露实际模型。
- 未映射条目：`calls` / 总量为零的条目 MUST 丢弃；有数据但无法映射的条目 MUST 合并
  到稳定脱敏桶 `id="__unknown__"`、`name="未知模型"`（`modelAt` 使用
  `provider/__unknown__` 与 `未知模型 · providerName`），MUST NOT 输出真实模型
  id/name。
- 其它顶层字段（period/offset/total/callerKeys/by.provider/by.agent/by.callerKey/
  totals/cache 等）与 `scopeUsageResponse` 的 callerKey 隔离语义保持不变；
  `POST /api/token-api/magpie/me` 的代理契约不因本需求改变。

#### Scenario: 未配置 Magpie
- GIVEN 服务端未配置 `MAGPIE_WEB_KEY` 且授权码模板未提供可用 server.url
- WHEN 调用用量查询
- THEN 返回 503 `E_APP_NOT_CONFIGURED`。

#### Scenario: 按 API-KEY 查询
- GIVEN `MAGPIE_WEB_KEY` 已配置且 API-KEY 匹配某 caller key
- WHEN 调用用量查询（指定 period=24h 等筛选）
- THEN 返回包含 `rows/total/callerKeys/by/series` 的 Magpie 结构；rows 仅含该 key，
  callerKeys/by.callerKey/series[*].by.callerKey 仅含该 key，其它 key 不出现在响应中；
  请求 Magpie 时 period 被映射为 `last:24h` 并原样返回 `period: "last:24h"`；
  响应中模型字段只展示请求模型，不含 served/wire 等实际模型 ID 或显示名。

#### Scenario: 模型字段转换为请求模型
- GIVEN Magpie 返回 rows 含 `req=deepseek-v4.1-flash`、`served=deepseek-v4.1-flash-eco-1214`、
  `model_name=DeepSeek-V4.1-Flash (SG)`，by.model/by.modelAt/series/speeds/provider_speeds
  含实际模型 ID 与显示名
- WHEN 客户端通过 REST 或 WebSocket 调用用量查询
- THEN rows.model 为请求模型 id、model_name 为请求显示名且无 served/wire 字段；
  by.model/by.modelAt/series/speeds/provider_speeds 只含请求模型并按新键合并数值；
  `__unknown__` 脱敏桶承接有数据但未映射的条目，零调用未映射条目被丢弃。

#### Scenario: 缺请求模型的行不泄露实际模型
- GIVEN 某行 `req` 与 `req_name` 均为空，但 `served` / `model` 为实际模型
- WHEN 用量响应返回
- THEN 该行删除 `model` / `model_name`，响应中不出现该实际模型 ID 或名称。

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

Token API 读写操作（含成员管理）SHALL 受 `tokenapi:read` / `tokenapi:write` scope 约束，
reveal MUST 要求 `tokenapi:reveal` scope（`tokenapi:read` 与 `tokenapi:write` 均不足以
reveal，除非同时带有 `tokenapi:reveal`；浏览器会话按 `requireScope` 语义放行并保持属主/
管理员边界）；`tokenapi:reveal` MUST 属于 scope 白名单；`POST /api/token-api/member/login`
MUST 是匿名公开端点（不走 session gate），其 CLI projection MUST 为 browser-only 并写明
「不得代持成员密码」理由。所有 HTTP 操作 MUST 登记 CLI projection 并通过 `hive spec check`、
`hive spec lint-cli` 与 CLI `gen --check`；CLI SHALL 提供
`hive token-api members list|get|create|update|revoke|restore|delete|devices-delete`；
`hive token-api me --api-key` MUST 覆盖 `POST /api/token-api/magpie/me`。

#### Scenario: 只读令牌拒绝写操作
- GIVEN 仅有 `tokenapi:read` 的 PAT
- WHEN 调用创建授权码/应用模板/创建或注销成员
- THEN 返回 403；列表/详情读取成功。

#### Scenario: reveal 需要 tokenapi:reveal
- GIVEN 仅有 `tokenapi:read` 或仅有 `tokenapi:write` 的 PAT
- WHEN 调用 `POST /api/token-api/codes/{id}/reveal`
- THEN 返回 403；带有 `tokenapi:reveal` 的 PAT 返回 200 与完整明文并写审计。

#### Scenario: 成员登录公开与 CLI 不代持密码
- GIVEN 未登录客户端
- WHEN 调用 `POST /api/token-api/member/login`
- THEN 不被 session gate 401，按成员登录规则返回 200/401/403/409/429；`hive spec lint-cli`
  将该 operation 列为 browser-only 例外并给出理由；`hive token-api members` 命令树可解析执行。

#### Scenario: 契约无漂移
- GIVEN 改动已提交
- WHEN 运行 `go run ./cmd/hive spec check` 与 `go run ./cmd/hive spec lint-cli` 及 CLI `hive gen --check`
- THEN 均以 0 退出；`hive token-api me`、`hive token-api codes reveal` 与
  `hive token-api members list` 均可解析执行。

### Requirement: 成员账号直接登录（Token API members）

Hive SHALL 在既有 Token API 授权码底座上提供企业成员账号直接登录：成员 access 与访客授权码
共用 `token_api_codes` 行（`kind='guest'|'member'`）、设备席位、模板参数、WebSocket、用量/
服务信息底座。一个成员账号全局 MUST 只能在一个工作区启用一条 member 记录（含 revoked 行，
重复创建 409 可读提示）；member 行 MUST 保留内部随机 TK 码但 UI/CLI 永不展示其明文
（`reveal` 返回 400 `E_VALIDATION`「成员账号没有授权码明文」）。Token API 成员 MUST 为 human
账号：external 成员 SHALL 映射到组织成员（`org_members`），登录与 WS 时 MUST 仍是访问属主
担任 owner/admin 的 active 组织内 status=active 且未过期的 external human 成员；internal
human 账号可由管理员启用为成员，不要求组织成员关系（内部员工/自用账号），登录与 WS MUST NOT
因缺少组织关系被拒绝；agent 或其他 realm MUST 被拒绝。成员管理 SHALL 提供列表（仅 kind=member，管理员
all=1）、创建（目标账号必须存在、active 且为 human；非管理员只能为自己担任 owner/admin 的 active 组织
中 status=active 的 external 人类成员创建/管理成员 access，admin 可启用任意 active 的 human
账号，其中 internal human 不要求组织关系）、详情、修改（名称/席位，不得低于已绑定设备数）、注销、恢复、删除与设备解绑，并写对应
审计事件（`token-api.member.*`，只记元数据）；组织角色 MUST NOT 换取 Hive 管理端权限。
公共登录端点 `POST /api/token-api/member/login` MUST 匿名可用（不走 session，加入
publicAPIPaths），复用统一账号登录安全语义（用户名或邮箱 identifier、argon2 校验与假哈希、
限流 429；未知账号/错密码统一 401「账号或密码错误」；banned 与凭据错误同响应；初始密码过期
403 `E_INITIAL_PASSWORD_EXPIRED`；`mustChangePassword` 403 `E_PASSWORD_CHANGE_REQUIRED`
并提示到 account.fde2e.com 统一改密，MUST NOT 硬编码 hive 域）；未启用或已注销 403 可读
「该成员账号尚未启用 Token API 或已注销，请联系管理员」；事务内绑定/校验设备席位（席位满
409 可读、deviceSecret 恒定时间比对），签发 30 天有效 `hm_` 成员设备令牌（库内只存 sha256，
同 (access_id, device_id) 重新登录替换旧令牌），返回 `{token, expiresAt, access}` 且
`Cache-Control: no-store`；成功审计 `token-api.member.login` 只记元数据（禁止密码/令牌
明文）。TokenAPI 作为产品应用 SHALL 受应用目录发布状态与 realm 约束：停止服务或 beta 名单外
时拒绝外部客户新登录、新设备 WS 握手并展示可读停止服务状态，既有设备按文档化策略处理并审计。

#### Scenario: 成员启用与隔离

- GIVEN 组织 A 的 owner/admin 账号 P 名下有 active external 组织成员 M，另有他人账号/组织 B
- WHEN P 用 M 的用户名创建成员 access（默认 maxDevices=3）
- THEN 返回 201 `{member: {... kind:"member", member:{accountId,username,displayName}}}`；
  P 再次创建同一成员返回 409；P 用 B 或非所属组织的成员创建被拒绝；非 admin 的 all=1 返回
  403；另一账号读取/修改/注销/删除 M 的 access 返回 404。

#### Scenario: 成员登录换取设备令牌
- GIVEN 成员 M 的 access 为 active、未到期凭证且 `mustChangePassword=false`
- WHEN 客户端调用 `POST /api/token-api/member/login` 提交 M 的用户名/密码/deviceId/deviceSecret
- THEN 返回 200 `{token:"hm_...", expiresAt, access}`（no-store），库内 `token_api_member_tokens`
  只存 sha256，审计写入 `token-api.member.login` 且不含密码/令牌明文；同设备重复登录替换旧令牌；
  错误密码/不存在账号 401「账号或密码错误」；banned 401/403；`mustChangePassword=true` 403
  提示到 accounts 域改密；未启用/已注销 403 可读；deviceSecret 不匹配 403；席位已满 409 可读
  「设备席位已满」；高频失败 429；TokenAPI 停止服务或名单外返回可读停止服务错误。

#### Scenario: 管理员启用的内部 human 成员

- GIVEN 管理员为 active internal human 账号 M 创建 member access（M 无组织成员关系）
- WHEN M 调用 `POST /api/token-api/member/login` 并以返回的 memberToken 连接 WS
- THEN 登录 200 且 WS welcome（`kind:"member"`）；不受外部组织成员校验影响；internal agent 不能作为成员启用

#### Scenario: 成员 WS 全链路
- GIVEN 成员 M 已通过登录获得 memberToken 且 access 已应用模板参数
- WHEN 成员客户端以 `{type:"hello", memberToken, deviceId, deviceSecret}` 连接
  `GET /api/token-api/ws`
- THEN 首帧校验通过下发 `welcome`（`kind:"member"`、`member:{accountId,username,displayName}`、
  `code:{id,name}`、seats/config）；模板更新、批量应用、席位修改推送 `config`/`seats`；
  `service.query`/`usage.query` 按该成员 access 模板的 APIKEY 返回；注销收到 `revoked` 并以
  4001 关闭；解绑设备收到 `unbound` 并以 4003 关闭；封禁成员账号断开在线会话并拒绝新连接；
  伪造/过期令牌与 deviceSecret 不匹配被拒绝；同一 (access_id, device_id) 不可绕过 secret。

#### Scenario: TokenAPI 停止服务

- GIVEN 管理员将 TokenAPI 应用置为 public_off
- WHEN 外部客户调用成员登录或设备 WS 握手
- THEN 返回可读停止服务错误并拒绝新会话；已绑定设备的既定策略按文档化降级/断开并写审计

### Requirement: 成员 access 与授权码共用模板

Hive SHALL 允许 `POST /api/token-api/templates/{id}/apply` 的 `items[].codeId` 同时接受
guest 授权码 id 与 member access id；同一模板批量应用时每个目标的参数 MUST 独立存储与
解析。`GET/PATCH/DELETE /api/token-api/codes/{id}`、`POST /codes/{id}/revoke|restore`、
`DELETE /codes/{id}/devices/{deviceId}` MUST 仅作用于 guest 授权码（member id 返回 404）；
`POST /api/token-api/codes/{id}/reveal` 对 member id 返回 400 `E_VALIDATION`。
`GET /api/token-api/codes` 只返回 guest 授权码，`GET /api/token-api/members` 只返回 member
access。

#### Scenario: 给成员应用模板参数
- GIVEN 同一模板与一个 guest 授权码、一个成员 M
- WHEN 批量应用分别为两个 codeId 填写不同 apiKey
- THEN 两者均绑定模板且参数各自独立；成员 WS welcome/config 使用成员自己的 apiKey；
  guest 授权码流程与 reveal 不回归。

#### Scenario: 成员 reveal 拒绝
- GIVEN 成员 M 的 access id
- WHEN 调用 `POST /api/token-api/codes/{id}/reveal`
- THEN 返回 400 `E_VALIDATION`，message 含「成员账号没有授权码明文」，且不写入明文审计。

### Requirement: 成员启用与外部企业席位的映射

Token API 成员 MUST 为 human 账号：非 admin 创建成员时目标 MUST 为当前账号担任 owner/admin 的 active 组织内 status=active 的 external human 成员；admin 可启用任意 active 的 internal human 账号（不要求组织关系）或 active 组织内有效 external human 成员；agent 账号 MUST 被拒绝。external 成员账号的 realm 变更、封禁、删除或移出组织 MUST 使其成员 access 失效或断开，并写审计；internal human 成员账号封禁、删除或改为非 human MUST 使其成员 access 失效或断开。

#### Scenario: 内部账号不能作为成员启用

- **WHEN** 非 admin 账号尝试启用 internal 员工或其他非所属组织成员为成员
- **THEN** 返回 403/400，不创建成员记录，写失败审计

#### Scenario: 组织成员移除后 access 失效

- **WHEN** 组织成员 M 被移出所属组织或账号被封禁后再连接成员 WS
- **THEN** 成员 access 被判定失效或在线连接被断开，后续登录被拒并写审计

### Requirement: TokenAPI 停止服务时的凭证处置

TokenAPI 应用置为 `public_off`（对外部停止服务）时 MUST：立即吊销全部 external 成员设备令牌、
断开在线 external 成员 WS（4001）、拒绝 external 成员登录与设备 WS 握手、拒绝 external 访问
guest 授权码/模板/REST/usage 接口（403 可读停止服务错误），并写审计（含受影响设备/令牌计数）；
internal 员工在 `public_off` 下仍可按能力管理/迭代（app-catalog 矩阵）。恢复 `public_on` 后既有
设备可重新登录；既有令牌不自动复活。

#### Scenario: 停止服务后设备重连被拒

- **WHEN** TokenAPI 停止服务后既有 external 成员设备尝试握手或续连，或客户端访问 guest 授权码/模板/usage 接口
- **THEN** 被可读停止服务错误拒绝，不继续下发配置；在线 external member WS 以 4001 断开；管理员可查询受影响设备与审计

#### Scenario: 停止服务不影响内部管理与迭代

- **WHEN** TokenAPI 为 public_off 且 internal admin 访问管理接口
- **THEN** 管理面仍可查看与配置；external 全部被拒

### Requirement: Token API 启用概览为入口与快照事实

`/apps/token-api` 顶部「启用概览」MUST 以双入口（企业成员账号 / 访客授权码）呈现：标题 + 说明 +
动作链接，点击进入对应 Tab；有效数/在线设备/席位等当前快照 MUST 以普通事实小字呈现，MUST NOT 做
大字 KPI 数字卡；单侧接口失败时显示不可用且不编造数字，双侧失败整体隐藏。

#### Scenario: 入口切换 Tab
- GIVEN 成员与授权码列表都返回数据
- WHEN 打开 `/apps/token-api` 并点击「管理授权码」
- THEN 切换到访客授权码 Tab；概览不再出现大字 KPI 数字，仅事实小字（有效数/在线/席位）

#### Scenario: 单侧失败不编造数字
- GIVEN 成员列表失败、授权码成功
- WHEN 渲染启用概览
- THEN 成员侧显示「暂时无法加载」，授权码侧仍可进入并显示事实小字
