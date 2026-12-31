# pay-platform Specification

## Purpose
定义 Hive 交易（PAY）管理平台：应用与渠道模型、归属/能力门与 realm、独立接单网关 pay.fde2e.com、收银台与订单状态、防重放限流、查账/自动匹配/人工对账、签名回调与通知投递、凭据密文与按需明文、控制面实时事件流、审计与单实例调度。

## Requirements

### Requirement: 应用与渠道模型

Hive SHALL 以 `pay_apps`（appid + appsecret、归属账号、回调/回跳域、易支付凭据）和 `pay_channels`
（交易渠道）为核心资源；应用 SHALL 绑定 1..N 个渠道并支持固定/随机/加权分配；应用 SHALL 可分配给
Hive 个人账号（read/operate/manage）。渠道 `kind` 枚举预留 `static_qr_alipay` 与 `alipay_merchant`，
首期仅实现前者；应用 API 密钥格式与熵 MUST 符合 schema 约束（`pp_api_` 前缀 + 32 字节随机）；通知签名密钥由
`pay_webhook_signing_keys` 表（`key_id` + secret）承载。

#### Scenario: 小满的空间

- **WHEN** 管理员创建渠道（小满、小晴两个个人收款码）并创建应用「小满的空间」绑定两渠道
- **THEN** 返回 appid + appsecret（明文在创建/轮换响应出现，并可按 `pay:secrets` 经 `POST /api/pay/apps/{id}/secrets/{kind}/view` 短时查看，60 秒后清除、no-store、审计不含值）；应用列表可见渠道与分配关系

#### Scenario: 企业渠道未实现

- **WHEN** 创建 `kind=alipay_merchant` 的渠道
- **THEN** 首期返回 422 未实现错误；不产生半成品记录

#### Scenario: 跨归属绑定拒绝

- **WHEN** 把他人渠道绑定到自己的应用且调用者无 `pay:admin`
- **THEN** 返回 422 并记失败审计

### Requirement: 归属隔离与能力门

控制面每条 /api/pay/* 路由 SHALL 默认需要登录会话（fail-closed，hive 与 accounts 双入口会话均可，对应
主仓 #27 双入口架构）并同时满足：全局能力门
（`pay:read/operate/secrets/reconcile/admin`）**或**由分配派生的应用级能力 `pay.app:<appid>:<role>`，
以及资源级角色（owner 视作 manage；分配记录 read/operate/manage）；
普通账号 MUST NOT 读取他人应用、渠道、订单与密钥。管理员 SHALL 拥有全部能力；`pay:admin` 蕴含
`pay:operate` 蕴含 `pay:read`；`pay:secrets` 与 `pay:reconcile` 显式授予。

#### Scenario: 越权拒绝

- **WHEN** 账号 A 请求并非自己所有且未分配给 A 的应用详情或订单
- **THEN** 返回 404 且不泄露资源是否存在；有分配但角色不足的写操作返回 403 并记失败审计

#### Scenario: 应用目录登记与停用门

- **WHEN** 管理员查看应用目录或 external 企业账号查看 `/api/me/apps`
- **THEN** 目录含 `key=pay`（category=module、status=public_on、visibleRealms=internal+external）；
  external 仅在持有 `pay:read` 等能力或 active `pay` 应用授权时可见可用；`pay` 应用置 `public_off`
  后 external 调 `/api/pay/*` 或 SSE 返回 403 并审计 `app.access.denied`

#### Scenario: 内部员工与企业外部账号

- **WHEN** internal 或 external realm 的人类账号（含企业组织成员）被分配应用 read 角色
- **THEN** 该账号可读该应用与订单，不能管理其他应用或查看未分配资源；`pay:read/operate/reconcile/secrets`
  可授予 external 账号（realm_scope=both），`pay:admin` 仅 internal 可授予

### Requirement: 能力目录与 /me 派生

迁移 SHALL 注册 `pay` 能力组与 `pay:read/operate/secrets/reconcile/admin` 定义（`pay:secrets`、
`pay:admin` risk=danger），并在 `/me` 返回派生能力（admin⇒operate⇒read；被分配应用的账号可获得
应用级能力摘要 `pay.app:<appid>:read|operate|manage`，仅作 UI 摘要，不作为令牌 scope）；机器令牌 scope
白名单 MUST 包含全局五项 `pay:read/operate/secrets/reconcile/admin`。

#### Scenario: 导航与接口一致

- **WHEN** 非 admin 账号被授予 `pay:operate` 或 `pay:admin`
- **THEN** `/me` 同时包含 `pay:read` 且 API 放行，hive 管理端「应用」组保留「交易」条目（能力门 `pay:read` / `pay.app:*`，admin 直通）；未被授权时 hive 导航隐藏且 API 返回 403
- **WHEN** 账号查看 `account.fde2e.com` 用户端导航或访问 `/pay`
- **THEN** 用户端扁平导航不显示「交易」top-level 条目，且 accounts 域已删除 `/pay` 控制台路由（Alpha 零兼容，旧链接落 NotFound）；internal 账号经「Hive」应用进入 hive 管理端 `/pay`（能力门不变）；external 账号不进入 hive 管理端，其用户订单入口为 accounts 用户端「订单」页（`/orders`，见 account-orders），交易控制面仅在 hive 管理端承载

#### Scenario: 应用内写动作按应用角色（分配角色与全局能力等价）

- **WHEN** 非 admin 账号被分配某应用 manage/operate 角色（无全局 `pay:operate`）
- **THEN** 该账号可在该应用执行对应角色的写操作（编辑配置、绑定渠道、分配账号、关单、重试通知），
  前端以 `myRole`（或 `pay:admin`）判定；全局 `pay:operate` 不替代应用 read 角色（非 owner 无更高
  分配时应用内写操作仍 403）；**写路由的全局能力门对浏览器会话同样生效**：仅持 `pay:read` 或
  `pay:secrets` 的 owner 访问写路由（`PUT/DELETE /api/pay/apps/{id}`、绑定/分配 PUT、关单、通知重试等）
  返回 403（owner 只读时 `myRole` 投影为 `read`）；`pay:secrets`/`pay:reconcile` 仍额外要求全局显式授予；
  被分配 manage 的账号调用 `PUT /api/pay/apps/{id}`、渠道绑定/分配替换与 `DELETE` 返回 200 而非 403；
  被分配 operate+ 的账号可只读归属者渠道详情（渠道变更仍需归属账号且全局 `pay:operate`）

### Requirement: 独立接单网关 pay.fde2e.com

Hive SHALL 以独立进程角色 `hive serve pay`（回环端口 8810）在独立包 `paygateway` 中提供面向应用对接的协议面：原生 API v1、易支付 V1/V2、公开收银台、回调出站。网关 MUST NOT 注册 `/admin`、`/api/admin/*` 或控制面路由；主 API 进程 MUST NOT 注册网关路由；两套 router 不得共享中间件栈。

#### Scenario: 控制面与网关互不可达

- **WHEN** 在 `pay.fde2e.com` 请求控制面路径（`/api/pay/apps*`、`/api/pay/channels*`、`/api/pay/orders*` 等）
- **THEN** 返回 404；控制面仅存在于 `hive.fde2e.com`

#### Scenario: 应用对接

- **WHEN** `xiaoman2027.com` 用 appid + appsecret 调 `https://pay.fde2e.com/api/v1/orders`
- **THEN** 创建订单并返回收银台链接；买家付款确认后向应用配置的 notify_url 发签名回调

#### Scenario: 路由隔离负例

- **WHEN** 请求主 API 的 `/checkout/x`、`/submit.php`、`/api/v1/orders`，或请求 pay 网关的
  `/api/pay/apps`、`/admin`、`/api/admin/v1/sites`
- **THEN** 均返回 404；vhost 白名单外路径一律 404

### Requirement: 收银台与订单状态

系统 SHALL 为每笔订单分配唯一应付金额（原价 ± 尾数，`-0.10..+0.10` 元，优先负尾数「幸运红包」，
受渠道槽位与冷却约束）或接受显式精确应付金额（充值商品池已选定），并提供收银台展示与轮询状态；
订单 SHALL 支持幂等键与商户单号去重、关闭、过期；金额字段 MUST 区分下单金额、应付金额与实收金额；
收银台 token MUST 为 32 字节 base64url 高熵随机、不携带 PII、按 IP 限流；订单表 SHALL 保存
`checkout_token_hash`（唯一）以按 token 查单并保存密文 token 供重放复用；幂等重放与易支付重复查询
MUST 返回同一 `checkout_url`；用户订单（`chat_recharge_orders` 等归属于账号的订单）SHALL 由用户端 `/api/me/orders` 只读本人订单并支持取消（见 account-orders）。

#### Scenario: 尾数防冲突

- **WHEN** 同一渠道同时存在多个待付订单且未指定精确应付金额
- **THEN** 每个订单的应付金额尾数互不相同；优先 `-0.01..-0.10`（幸运红包），负尾数耗尽后再用 `0` 与 `+0.01..+0.10`；
  槽位耗尽时下单返回 503 `pay_slots_exhausted` 与 `Retry-After`

#### Scenario: 幂等重放

- **WHEN** 同 (app, idempotency_key) 同载荷重放，或不同载荷重放
- **THEN** 前者返回原订单 200；后者返回 409 `pay_idempotency_conflict`

#### Scenario: 已确认订单不可关单

- **WHEN** 对 CONFIRMED 或 DISPUTED 订单调用关闭
- **THEN** 返回 409 且不改变订单

#### Scenario: 收银台尾数文案与负尾数显示

- **WHEN** 订单应付金额小于原价（如原价 1000 分、应付 999 分）或大于原价
- **THEN** 收银台与公开状态 `display` 展示原价与「幸运红包 −¥0.01」或「手续费 +¥0.01」说明，金额相等时不展示尾数说明

#### Scenario: 已关闭/过期/争议订单收银台

- **WHEN** 订单 `checkout_status` 为 CLOSED/EXPIRED 或 `payment_status` 为 DISPUTED
- **THEN** 收银台二维码打码（模糊 + 覆盖层文案）且不再提供「我已支付，立即核实」按钮；公开状态 JSON 含 `qrBlurred=true`

### Requirement: 防重放与限流

原生 API 请求 SHALL 校验 ±5 分钟时间窗口与 nonce 重放（`pay_api_nonces(appid, nonce)` 唯一键，TTL 清理）；
易支付 V2 请求 SHALL 校验 ±300 秒时间窗口，重放以 `out_trade_no`（= 订单 `merchant_order_no`）幂等唯一键拒绝（复用 `pay_orders(app_id, merchant_order_no)` 唯一约束，不另建已处理表）（易支付 V1
无协议级时间窗/防重放，依赖 `out_trade_no` 幂等与网关限流）；全部接口按 appid 限流，收银台公开接口
MUST 按 IP 限流；超限 SHALL 返回 429 且带 `Retry-After`。

#### Scenario: nonce 重放

- **WHEN** 同一 appid 在有效期内重复使用同一 nonce
- **THEN** 返回 409 且不创建重复订单

### Requirement: 查账、自动匹配与人工对账

系统 SHALL 定时经渠道适配器查询支付宝账务流水（`pay_channel_entries` 按 `(channel_id, external_txn_id)`
去重）并按「渠道 + 实收金额尾数 + 付款时间」推断匹配；一笔流水 MUST 只能确认一个订单且一笔订单
只能被一条有效流水确认（部分唯一索引兜底）；冲突与差额 SHALL 进入人工对账，支持人工认款、关联、
撤销与争议登记。撤销后 MUST NOT 重发已撤销的 `PAYMENT_CONFIRMED`。

#### Scenario: 自动确认

- **WHEN** 买家按收银台显示的完整应付金额付款，账单出现同渠道同金额的入账
- **THEN** 订单变为已确认并生成 `PAYMENT_CONFIRMED` 事件与首条通知投递；槽位释放并进入冷却

#### Scenario: 秒级付款时间与人工认款金额

- **WHEN** 渠道流水的秒级付款时间与订单创建时间落在同一秒内，或人工认款未显式指定实收金额
- **THEN** 自动匹配按秒区间重叠命中该订单；人工认款缺省实收金额取所关联流水的金额（支持部分支付），
  不取订单应付金额

#### Scenario: 撤销与争议

- **WHEN** 管理员撤销一笔已确认订单
- **THEN** 生成 `PAYMENT_DISPUTED` 事件；原 `PAYMENT_CONFIRMED` 不可重试或补发（DISPUTED→CONFIRMED 的新确认产生新 `order_version` 的新事件，不属于原事件补发）；操作记录审计

### Requirement: 签名回调与通知投递

系统 SHALL 以 outbox 模式在确认/争议事务内写入事件与首条投递，通知格式由订单创建入口固定在
`pay_orders.notify_format`（原生 API 恒为 `webhook`；易支付网关写 `epay_v1`/`epay_v2`；客户端 metadata
不能改变投递协议）。失败按退避重试（最大 8 次），4xx 终止，支持后台手动重试与未撤销事件补发（每事件每小时 ≤3 次）。

#### Scenario: 回调送达

- **WHEN** 应用 notify_url 返回 200 与合法 ACK JSON
- **THEN** 投递标为已送达并记录回执；重复或乱序事件不改变已确认状态

#### Scenario: 原生 API 回调签名

- **WHEN** 原生 API 订单确认后投递通知
- **THEN** JSON 回调签名 MUST 通过 kit 的 `perpay:webhook:v1` 生成并记录签署 key_id（轮换宽限期 24h，旧 key 在宽限内仍可验签重试），接收端 MUST 返回 4 字段 ACK JSON 才视为送达

#### Scenario: 易支付回调签名

- **WHEN** 易支付订单确认后投递通知
- **THEN** 按订单记录的 `notify_format` 生成 V1（MD5）或 V2（RSA-SHA256）签名 GET 回调（`pid/trade_no/out_trade_no/type/trade_status/name/money/param[/timestamp/sign_type]/sign`，保留目标 URL 原有查询参数并整体签名），接收端返回 2xx 且正文 trim 后为 `success` 视为送达

#### Scenario: 易支付争议无通知格式

- **WHEN** 易支付订单撤销确认生成 `PAYMENT_DISPUTED` 投递
- **THEN** 投递直接标为 `dead`（`epay_non_confirmed_unsupported`），不发送 HTTP 请求也不记录成功

#### Scenario: SSRF 与目标约束

- **WHEN** 应用配置的 notify_url 指向私网/回环地址或非 https（非 development）
- **THEN** 下单/投递被拒绝（422 `pay_webhook_target_invalid` / 网关 netguard 校验）且不发起连接；不跟随重定向

### Requirement: 凭据密文与按需明文

渠道密钥与应用密钥 SHALL 以 AES-256-GCM 密文存储（`DerivePayKey` 独立派生域，AAD 绑定行 id 与用途）；通知签名密钥以 `pay_webhook_signing_keys` 为唯一真源
（`key_id` + `version` + 状态）；列表/日志/审计 MUST 只出现掩码与指纹；明文 SHALL 仅在 `pay:secrets` 能力下
按需短时返回（`Cache-Control: no-store`，查看 60s 后清除，`pay.app.secret.viewed` 审计不含值）；API 密钥
轮换后旧值立即失效，通知密钥轮换后旧 key 按 key_id 宽限 24 小时保留。

#### Scenario: 无权限看不到明文

- **WHEN** 持 `pay:read` 或应用 read 角色的账号调用 `POST /api/pay/apps/{id}/secrets/{kind}/view`
- **THEN** 返回 403；响应只含密钥指纹/掩码；审计记录失败

#### Scenario: 机器凭据不能查看密钥明文

- **WHEN** 持 `pay:secrets` scope 的 API 令牌（PAT/CLI 令牌）调用 `POST /api/pay/apps/{id}/secrets/{kind}/view`
- **THEN** 返回 403（browser-only 披露）并记失败审计；响应不含 `pp_api_` 明文

### Requirement: 控制面实时事件流

Hive SHALL 在控制面提供 `GET /api/pay/events/stream`（SSE，需要交易入口能力），以 PostgreSQL
`LISTEN/NOTIFY`（`pay_events`）为主通道：任何写入业务 `pay_*` 表的进程（控制面、网关、`hive serve pay`
调度器；不含 `pay_scheduler_leases`/`pay_api_nonces` 心跳表）都在同事务提交后触发通知，流推送 `ready` 与 `change` 帧（250ms 合并突发写入）；浏览器据此失效
交易查询缓存，SSE 断开或不可用时以 15s 轮询兜底。流每 30s 复核会话与入口能力，撤销后断开。

#### Scenario: 独立进程写入秒级可见

- **WHEN** `hive serve pay` 调度器完成自动匹配或生成通知投递（另一进程写入 `pay_orders`/`pay_webhook_deliveries`）
- **THEN** 控制面浏览器的 `/pay/orders` 与 `/pay/notifications` 在 1 秒内自动刷新，无需手动刷新或重启

### Requirement: 审计与调度单实例

每个 pay 写操作 SHALL 与业务写同事务写 Hive `audit_events`（`pay.*` 事件类型，fail-closed）；
查账/匹配/投递调度 MUST 经 `pay_scheduler_leases` 单实例租约执行；手动查账经 `pay_jobs` 落库并
回写结果；重启后从 PG 状态恢复且不重复确认/重复投递。

#### Scenario: 审计随事务回滚

- **WHEN** 业务写失败
- **THEN** 不产生成功审计行；失败操作另有失败审计（不含密钥）

#### Scenario: 双进程争租约

- **WHEN** 两个 `hive serve pay` 实例同时启动
- **THEN** 只有持有租约者执行调度；另一实例不查账不投递

### Requirement: 交易模块子导航与入口

Hive 控制台交易模块（`/pay/*`，仅 hive 管理端承载；accounts 域已删除 `/pay` 双入口路由）SHALL 在模块容器内
提供常驻子导航（shadcn `Tabs` `variant="line"` 行内页签 + `NavLink` 深链），覆盖总览 `/pay`、应用
`/pay/apps`、渠道 `/pay/channels`、订单 `/pay/orders`、对账中心 `/pay/reconciliation`、通知投递
`/pay/notifications`、交易系统 `/pay/system` 七个页签。

#### Scenario: 从总览到渠道页

- **WHEN** 持有 `pay:read` 的账号在 `/pay` 总览点击「交易渠道」指标卡或子导航「渠道」
- **THEN** 跳转到 `/pay/channels` 渠道列表，子导航「渠道」为激活态

#### Scenario: 详情页激活所属页签

- **WHEN** 访问 `/pay/channels/{id}` 或 `/pay/orders/{id}`
- **THEN** 子导航对应「渠道」/「订单」页签为激活态，其余页签可继续跳转

#### Scenario: 子导航在双入口可用

- **WHEN** 在 hive 管理端（`hive.fde2e.com/pay`）打开交易模块；或在 accounts 域请求 `/pay`（旧双入口链接）
- **THEN** hive 管理端渲染完整子导航且链接为入口内相对路径，不产生跨域死链；accounts 域因已删除 `/pay` 路由（Alpha 零兼容）落 NotFound，不再提供 accounts 入口的子导航

### Requirement: 对账页签按能力显示

子导航「对账中心」页签 MUST 仅在调用者具备 `pay:admin`，或同时具备 `pay:reconcile` 与
`pay:operate` 时显示（与服务端口径一致：对账需 `pay:reconcile` 且同持 `pay:operate`）；
无该能力的账号不可见该页签，直接访问 `/pay/reconciliation` 仍由页面权限态兜底。

#### Scenario: 无对账能力不显示对账页签

- **WHEN** 仅持 `pay:read` 的账号打开 `/pay` 或 `/pay/apps`
- **THEN** 子导航不出现「对账中心」；持 `pay:admin` 或 `pay:reconcile`+`pay:operate` 的账号可见并可跳到 `/pay/reconciliation`
- **WHEN** 仅持 `pay:reconcile`（缺 `pay:operate`）的账号打开 `/pay`
- **THEN** 子导航不出现「对账中心」

### Requirement: 按金额收款码库

`static_qr_alipay` 渠道配置 SHALL 支持可选的 `amountQrCodes`（金额分 → 收款码 payload 映射，字符串
键为 1..9999999999 的十进制整数分，值为合法支付宝收款码内容，最多 1000 条）；配置以密文存储，
`config_meta` 只输出条数 `amountQrCount`，不得输出链接。

#### Scenario: 按订单应付金额取码

- **WHEN** 订单 `payable_cents` 在渠道 `amountQrCodes` 中有对应条目（如 `1003` → 专属码链接）
- **THEN** 收银台 `/api/public/v1/checkouts/{token}/qr.svg` 渲染该专属码；未命中时回退默认 `qrCodePayload`

#### Scenario: 非法金额码被拒绝

- **WHEN** 提交 `amountQrCodes` 含非整数键、0 或负数、非法收款码内容或超过 1000 条
- **THEN** 渠道创建/更新返回 422，不保存半成品

### Requirement: 渠道配置局部更新

`PUT /api/pay/channels/{id}` 的 `config` SHALL 按局部更新处理：省略或留空（空字符串）的
`alipayAppId`/`privateKeyPem`/`alipayPublicKeyPem`/`qrCodePayload`/`endpoint`/证书 SN 保持已存密文值，
仅非空字段替换；`amountQrCodes` 省略（nil）保持既有码库、显式 `{}` 清空、非空整体替换。
创建（`POST /api/pay/channels`）仍要求四项渠道配置必填。

#### Scenario: 只改按金额收款码

- **WHEN** 渠道归属账号在详情页只填「按金额收款码」并保存（其余四项留空）
- **THEN** 请求体只含 `config.amountQrCodes`；服务端合并既有密文配置、校验通过后保存，应用 ID/私钥/公钥/默认收款码保持不变

#### Scenario: 全空不提交

- **WHEN** 详情页编辑配置未填写任何字段且未勾选清空按金额收款码就点击保存
- **THEN** 前端提示「请至少填写一项要修改的配置」且不发起 PUT

### Requirement: 应用凭据按需查看口径

应用凭据（API 密钥、通知签名密钥、易支付凭据）明文 SHALL 在创建/轮换响应中返回，并可在应用详情页
按 `pay:secrets` 能力按需短时查看（仅浏览器会话、60 秒自动清除、审计不含值）；前端创建弹窗、轮换提示、
CLI 帮助与 OpenAPI 文档 MUST NOT 宣称「仅显示一次/只显示一次」。

#### Scenario: 创建应用后仍可查看

- **WHEN** 持 `pay:secrets` 的管理员创建应用并在弹窗点击「完成」后再打开应用详情页
- **THEN** 详情页密钥区提供「查看」入口获取明文；创建弹窗文案说明之后可在详情页按需再次查看

#### Scenario: 无 pay:secrets 仍不可见

- **WHEN** 持 `pay:read` 的账号打开应用详情页
- **THEN** 查看按钮禁用并提示需要「查看交易密钥」能力，不发起 `secrets/.../view` 请求

### Requirement: PAY 使用帮助 Modal

交易模块子导航 SHALL 提供「使用帮助」入口，打开帮助 Modal，包含「绑定渠道」与「创建应用后如何使用」
两个页签；每个页签 MUST 以可复制的 AI 提示词（提示词优先）为第一内容，其次给出人工步骤或协议文档。
帮助内容 MUST 覆盖：创建支付宝个人收款码渠道（应用 ID、应用私钥、支付宝公钥、收款码内容、按金额收款码、
测试连通性、局部更新）与应用的渠道绑定（通知回调域/回跳域、添加渠道、分配模式、保存绑定）；应用对接
原生 API v1（`PERPAY-HMAC-SHA256` 签名头与签名原文、下单字段、收银台链接、查询/关单）与
`perpay:webhook:v1` 回调（验签原文、事件体、4 字段 ACK、重试规则）以及易支付 V1/V2 备选。

#### Scenario: 打开帮助查看绑定渠道提示词

- **WHEN** 可进入 /pay 的账号在交易模块子导航点击「使用帮助」
- **THEN** 打开帮助 Modal 并默认展示「绑定渠道」页签：顶部有提示词说明与「复制」按钮，提示词原文可整段复制，人工步骤列在其后

#### Scenario: 切换创建应用后如何使用

- **WHEN** 用户在帮助 Modal 切换到「创建应用后如何使用」页签
- **THEN** 展示对接提示词（含 `PERPAY-HMAC-SHA256`、`X-PerPay-Signature`、`/api/v1/orders`、`perpay:webhook:v1`、`perpay:webhook-ack:v1`、`PAYMENT_CONFIRMED`）与对接文档要点（凭据获取、下单、查询/关单、回调与 ACK、易支付备选、回调域规则）

### Requirement: 收银台返回商户链接

公开收银台页 SHALL 在订单配置了 `return_url` 时展示「返回商户」链接（指向 `/checkout/{token}/return`，
由网关 302 回跳 `return_url`）；公开状态 JSON MUST 仅暴露相对路径 `returnPath`，不得暴露商户回跳主机。

#### Scenario: 配置了 return_url 的订单

- **WHEN** 买家打开带 `return_url` 订单的收银台页面
- **THEN** 页面渲染「返回商户」链接（href=`https://pay.fde2e.com/checkout/{token}/return`），公开状态 JSON 含 `returnPath=/checkout/{token}/return` 且不含商户回跳域名

#### Scenario: 未配置 return_url 的订单

- **WHEN** 订单未配置 `return_url`
- **THEN** 收银台不渲染「返回商户」链接，公开状态 JSON 的 `returnPath` 省略

### Requirement: 交易总览事实链接行与统计卡

`/pay` 总览 MUST 用普通事实链接行展示交易应用、交易渠道、待支付订单、终止的通知投递，点击分别跳转
`/pay/apps`、`/pay/channels`、`/pay/orders?status=UNPAID`、`/pay/notifications?status=dead`；MUST 展示
1 张可溯源统计卡「近 7 天订单」（数据来自 `GET /api/pay/stats/orders?bucket=day`，卡内迷你堆叠柱，
点击展开只读详情图表与按天明细：日期/新增/已确认/待支付/争议）；无 `series` 时不渲染卡片（与 SMS 样板一致），
接口失败时仅行内非卡片提示。`/pay/system` 汇总计数为普通事实行，不做大字 KPI 卡。

#### Scenario: 点击事实链接行到达列表
- **WHEN** 持有 `pay:read` 的账号在 `/pay` 点击「交易应用」「交易渠道」「待支付订单」「终止的通知投递」事实行
- **THEN** 分别跳转到对应列表页（待支付/终止通知带对应筛选参数）

#### Scenario: 近 7 天订单统计卡
- GIVEN `GET /api/pay/stats/orders?bucket=day` 返回近 7 天序列
- WHEN 打开 `/pay`
- THEN 显示「近 7 天订单」统计卡（汇总 + 7 天迷你堆叠柱状图），点击整卡打开只读详情对话框（完整 7 天图表 + 按天明细表），关闭回到总览

#### Scenario: 无时序不渲染
- GIVEN 后端未返回 `series`（旧接口）
- WHEN 渲染 `/pay`
- THEN 不渲染「近 7 天订单」统计卡（不显示占位图），其余区块可用
- WHEN 统计接口失败
- THEN 不渲染统计卡，仅行内非卡片提示，其余区块可用

### Requirement: 交易订单按天时序统计接口

`GET /api/pay/stats/orders` SHALL 返回订单窗口汇总 `summary{created,confirmed,unpaid,disputed}`；
`bucket=day`（仅 day，非法 400）时另返回按 UTC 日分桶（`date_trunc('day', created_at AT TIME ZONE 'UTC')`）
序列 `series[{day,created,confirmed,unpaid,disputed}]`；订单按创建日归桶、按当前 `payment_status`
归类，`created = confirmed + unpaid + disputed`；空桶省略、按 `day` 升序；桶求和恒等于同窗口 `summary`
（同一 repeatable-read 只读快照）。`from`/`to` 为 RFC3339（`to` 不含，非法或 `from>to` 400）。可见范围
与订单列表一致（admin/`pay:admin` 全量，否则仅本人拥有或被分配应用的订单），需 `pay:read`。

#### Scenario: 按天分桶且求和一致
- GIVEN 窗口内有跨日订单，含已确认/待支付/争议
- WHEN 调用 `GET /api/pay/stats/orders?bucket=day&from=...&to=...`
- THEN `series` 按天升序且省略空桶；各桶 `created/confirmed/unpaid/disputed` 求和等于同窗口 `summary`

#### Scenario: 非法参数与可见范围
- WHEN `bucket=week` 或 `from>to` 或时间非 RFC3339
- THEN 返回 400；非 admin 仅见其可见应用订单，其它账号订单不计入汇总与序列

### Requirement: 商品货架

PAY 控制面 SHALL 提供可上架商品 `pay_products`：归属交易应用，字段含分类 `category`、名称 `name`、
描述 `description`、缩略图 URL `thumbnailUrl`、价格 `priceCents`、可选到账 `creditsCents`、状态
`listed|unlisted`、排序。管理 API SHALL 为 `GET/POST /api/pay/products` 与
`GET/PUT/DELETE /api/pay/products/{id}`，能力/应用角色与既有交易资源同口径，写审计 `pay.product.*`，
CLI 投影 `hive pay products list|get|create|update|delete`。商品 MUST NOT 存二维码池字段。

#### Scenario: 上架商品与权限

- **WHEN** 管理员为应用创建 `{category:"chat-points", name:"100 积分", priceCents:1000, creditsCents:100, status:"listed"}`，或非 owner 且无 pay 能力账号访问商品 API
- **THEN** 创建 201 并写审计，列表可见；无权限列表 403/单商品 404，无 `pay:operate` 不能写；请求体带 `qrPool` 字段被拒绝为 422（未知字段校验）

### Requirement: 商品二维码池动态过滤

商品二维码池 SHALL 动态由所属应用绑定的启用渠道统一「按金额收款码」（`amountQrCodes`）按金额区间
`[priceCents-10, priceCents+10]` 过滤得到，仅用于展示；商品 DTO MUST 只回动态计数 `qrPoolCount`（区间内
已配码数）与 `qrPoolAvailable`（当前无活跃占用且不在冷却的码数）。

#### Scenario: 动态池计数

- **WHEN** 商品价格 1000 分，渠道 `amountQrCodes` 含 990、999、1000、1005、1011
- **THEN** 商品 DTO `qrPoolCount=4`（1011 超出区间不计）；某个金额被活跃订单占用时 `qrPoolAvailable` 减 1

### Requirement: PAY 帮助文案与 UI 精简

PAY 帮助 Modal、渠道页与订单 DTO 的尾数口径 SHALL 改为「幸运红包（原价 −0.01..−0.10，必要时 +0.01..+0.10
手续费）」；帮助 Modal MUST NOT 使用 Sparkles 等装饰图标；`/apps/chat` 管理页 MUST 移除页面/卡片/字段说明文字
（帮助信息只放 Modal 或 tooltip）。

#### Scenario: 文案与图标

- **WHEN** 打开 /pay 帮助 Modal 或查看渠道表单/订单 DTO
- **THEN** 文案描述幸运红包与手续费区间，不出现「原价+0.01..0.99」旧口径；Modal 内不含 Sparkles 图标

#### Scenario: /apps/chat 说明文字清除

- **WHEN** 渲染 /apps/chat 管理页
- **THEN** 不渲染 `CardDescription`/`FieldDescription` 说明段与「·」拼连说明（字段标签/按钮/状态/错误除外）
