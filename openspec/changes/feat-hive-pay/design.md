# Design: feat-hive-pay（Hive PAY 管理应用 + pay-kit 原子套件）

## 0. 边界（Owner 2026-12-29）

- `pay-kit`（`jixoai/pay-kit`，public，Go module `github.com/jixoai/pay-kit`）＝**pay-dev-kit**：
  只放无状态原子能力包；不做业务聚合、不连数据库、不起 HTTP。文档干净（不含任何内部项目信息），
  面向公开贡献者。
- **Hive**＝**装配层**：用 pay-kit 的原子包组装 PAY 管理应用（控制面 + 接单网关 + 页面）。
- **`pay.fde2e.com`＝独立接单服务域**：只承载应用对接协议与买家收银台；控制台只在 `hive.fde2e.com`。
  网关是独立包 `server/internal/paygateway` + 独立进程 `hive serve pay`，与主 API 的
  `httpapi.NewHandler` 完全隔离。

## 1. pay-kit 原子包（kit 契约）

| 包 | 职责 | 明确不做 |
|---|---|---|
| `sign` | 原生 API 请求签名/验签（`PERPAY-HMAC-SHA256` v1 规范目标、nonce/时钟、常量时间比较） | HTTP 客户端、凭据存储 |
| `webhook` | 出站通知签名（`perpay:webhook:v1` 7 行原文）、ACK 解析/生成、事件载荷解析 | 队列、重试调度 |
| `epay` | 易支付 V1 MD5 / V2 RSA-SHA256 参数解析、签名/验签、回调字段白名单、金额元↔分 | 数据库、路由 |
| `amount` | 整数分校验、`+0.01..+0.99` 尾数槽位候选/冷却、固定/随机/加权渠道选择纯函数 | 表结构、调度 |
| `qr` | 收款码 payload 校验与确定性 SVG 渲染（无网络） | 图片上传 |
| `channel` | 渠道适配器契约：`CreatePayment`/`QueryPayment`/`ClosePayment`/`CallbackVerifier`/`Capabilities`/`ConfigFields` + `Registry` | 具体渠道业务状态机 |
| `ledger` | 整数分复式记账原语（借贷平衡 `Journal`、幂等键、金额格式化） | 账户余额/价格策略 |
| `testkit` | 冻结向量加载（`docs/vectors/*.json`）与协议一致性测试辅助 | — |

冻结向量：PerPay 公开签名向量（api/webhook）为第一批 oracle；`epay`/`amount`/`qr`/`ledger`
的向量由 kit 自产并纳入 `testkit`。Hive 测试引用 kit 的 `testkit.Vectors()`，kit 版本变更后
向量不一致即失败（不静默跳过）。**Hive 对 `ledger` 的消费点**：仅用于「对账/退款金额核对」与
「费率/结算场景」的记账原语测试；Hive 不建复式总账表（源数据表已足够），kit `ledger` 保持可被
其他装配方使用。

**kit 仓库治理**：public；`CONTRIBUTING.md`、`CODE_OF_CONDUCT.md`、`SECURITY.md`、`CHANGELOG.md`；
GitHub Actions：`ci.yml`（ubuntu/macos/windows 矩阵：gofmt、`go vet`、`go test -race`、
`go mod tidy` 漂移门）、`codeql.yml`、`release.yml`（`v*` tag 前跑测试并发 Release）、
`dependabot.yml`；包边界由 AST 门禁测试守住（禁止 `http.ListenAndServe`/`http.Server`、
禁止 `database/sql`、禁止 `.sql` 文件）。

## 2. 领域模型（Hive PG，迁移 `0047_pay.sql`）

> 迁移号：本 change rebase 到 origin/main（已占用 0038–0046，main #27 账号域重构）后使用 **0047/0048**；P1 先确认最高迁移号。

### 2.1 表与约束

**`pay_channels`** — 交易渠道
- `id uuid PK`、`owner_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT`、
  `kind text NOT NULL CHECK (kind IN ('static_qr_alipay','alipay_merchant'))`、
  `label text NOT NULL CHECK (char_length(label) BETWEEN 1 AND 80)`、
  `status text NOT NULL CHECK (status IN ('active','paused','disabled')) DEFAULT 'active'`、
  `sealed_config bytea NOT NULL`（AES-256-GCM，AAD=`pay-channel/<id>/config`）、
  `config_meta jsonb NOT NULL DEFAULT '{}'`（非敏感摘要：appId、endpoint、label、收款码指纹等）、
  `scan_interval_seconds int NOT NULL DEFAULT 60 CHECK (BETWEEN 1 AND 3600)`、
  `cooldown_ms bigint NOT NULL DEFAULT 300000 CHECK (>=0)`、`pay_window_seconds int NOT NULL DEFAULT 600`、
  `revision int NOT NULL DEFAULT 0`、`created_at/updated_at timestamptz`。
- 唯一：`(owner_account_id, kind, label)` WHERE `status <> 'disabled'`（防同名活跃渠道）。
- 扫描健康字段：`last_scan_at timestamptz`、`last_scan_ok bool`、`last_scan_error text`、`last_scan_attempt_at timestamptz`。
- 说明：`kind` 首期只实现 `static_qr_alipay`；`alipay_merchant` 仅枚举预留（创建时返回 422 未实现）。

**`pay_apps`** — 应用
- `id uuid PK`、`appid text NOT NULL UNIQUE CHECK (appid ~ '^app_[A-Za-z0-9]{16,32}$')`、
  `name text NOT NULL CHECK (char_length(name) BETWEEN 1 AND 80)`、
  `owner_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE RESTRICT`、
  `status text NOT NULL CHECK (status IN ('active','paused','disabled')) DEFAULT 'active'`、
  `sealed_api_secret bytea NOT NULL`、`api_secret_fingerprint text NOT NULL`、
  `api_secret_prefix text NOT NULL`（掩码）、`webhook_key_fingerprint text NOT NULL`
  （冗余自 active `pay_webhook_signing_keys`；真源见下）、
  `notification_origin text`、`return_origin text`、`epay_pid text UNIQUE`、
  `sealed_epay_config bytea`、`brand jsonb NOT NULL DEFAULT '{}'`
  （展示名/主题色/Logo 引用，非敏感；不做完整工坊）、`revision int NOT NULL DEFAULT 0`、
  `created_at/updated_at timestamptz`。
- 应用密钥格式：`appsecret = "pp_api_" + base64url(32B)`（32 字节随机，签名时去前缀解码，格式 CONSTRAINT
  `^pp_api_[A-Za-z0-9_-]{43}$`）；通知签名密钥由 `pay_webhook_signing_keys` 生成 `key_id`（UUID）+ 32 字节 secret（明文展示用 `pp_wh_` 前缀
  封装，真源仍是 `pay_webhook_signing_keys`）。

**`pay_app_channels`** — 应用↔渠道绑定与分配策略
- PK `(app_id, channel_id)`；`app_id REFERENCES pay_apps(id) ON DELETE CASCADE`、
  `channel_id REFERENCES pay_channels(id) ON DELETE RESTRICT`、
  `mode text NOT NULL CHECK (mode IN ('fixed','random','weighted')) DEFAULT 'fixed'`、
  `weight int NOT NULL DEFAULT 1 CHECK (BETWEEN 0 AND 1000)`、
  `enabled bool NOT NULL DEFAULT true`、`created_at timestamptz`。
- 归属校验（服务层 + 测试）：绑定只允许 `app.owner_account_id = channel.owner_account_id`
  或调用者具 `pay:admin`；跨 owner 绑定返回 422。

**`pay_app_assignments`** — 应用分配给个人账号
- PK `(app_id, account_id)`；`app_id REFERENCES pay_apps(id) ON DELETE CASCADE`、
  `account_id REFERENCES accounts(id) ON DELETE CASCADE`、
  `role text NOT NULL CHECK (role IN ('read','operate','manage'))`、
  `granted_by uuid REFERENCES accounts(id) ON DELETE SET NULL`、`created_at timestamptz`。

**`pay_orders`** — 订单
- `id uuid PK`、`app_id REFERENCES pay_apps(id) ON DELETE RESTRICT`、
  `channel_id REFERENCES pay_channels(id) ON DELETE RESTRICT`、`channel_kind text NOT NULL`、
  `merchant_order_no text NOT NULL`、`idempotency_key text`、`requested_cents bigint NOT NULL CHECK (1..9999999998)`、
  `payable_cents bigint NOT NULL CHECK (>= requested_cents)`、`received_cents bigint`、
  `payment_status text NOT NULL CHECK (payment_status IN ('UNPAID','CONFIRMED','DISPUTED')) DEFAULT 'UNPAID'`、
  `checkout_status text NOT NULL CHECK (checkout_status IN ('OPEN','EXPIRED','CLOSED')) DEFAULT 'OPEN'`、
  `basis text NOT NULL CHECK (basis IN ('NONE','INFERRED','MANUAL')) DEFAULT 'NONE'`、
  `version int NOT NULL DEFAULT 0`、`created_at timestamptz`、`expires_at timestamptz NOT NULL`、
  `closed_at/paid_at/confirmed_at timestamptz`、`product_name text`、`note text`、
  `notify_url text`、`return_url text`、`checkout_token_hash text NOT NULL UNIQUE`、
  `sealed_checkout_token bytea`（迁移 0048 追加，token 密文，供幂等重放复用原链接；查询仍按 hash；0048 前旧行 NULL 时重放省略收银台链接）、
  `notify_format text NOT NULL DEFAULT 'webhook'`（迁移 0048 追加，创建入口固定：原生 API=`webhook`、易支付=`epay_v1`/`epay_v2`）、
  `request_fingerprint text NOT NULL`（幂等载荷指纹）、`metadata jsonb`（预留）。
- 唯一：`(app_id, merchant_order_no)`、`(app_id, idempotency_key)` WHERE idempotency_key IS NOT NULL。
- **幂等语义**：同 `(app_id, idempotency_key)` 同载荷重放返回原订单 200 与**同一** `checkout_url`（不轮换 token）；不同载荷返回 409
  `idempotency_conflict`；同 `merchant_order_no` 不同载荷 409 `merchant_order_no_conflict`。
- **状态机**：`OPEN/UNPAID → CONFIRMED`（匹配/人工）、`OPEN/UNPAID → EXPIRED`（到期）、
  `OPEN/UNPAID → CLOSED`（商户/管理员关单）、`CONFIRMED → DISPUTED`（撤销/争议）、
  `DISPUTED → CONFIRMED`（重新确认，需新 `version` 与新事件）。禁止对 `CONFIRMED/DISPUTED` 关单。
- `expires_at` 默认 300s（应用/全局可配，首期常量）。

**`pay_payment_slots`** — 应付金额尾数槽位
- `id uuid PK`、`channel_id REFERENCES pay_channels(id) ON DELETE CASCADE`、
  `payable_cents bigint NOT NULL`、`order_id REFERENCES pay_orders(id) ON DELETE CASCADE`、
  `generation int NOT NULL`、`occupied_at timestamptz NOT NULL`、
  `released_at timestamptz`、`cooling_until timestamptz`（= released_at + channel.cooldown_ms）。
- 唯一：`(channel_id, payable_cents)` WHERE `released_at IS NULL`（同一渠道同一应付金额只能有一个活跃占用）。
- 冷却判定：`released_at IS NOT NULL AND cooling_until > now()` 的槽位不可复用。`generation`
  每次同槽位重新占用 +1（守单调，审计用）。

**`pay_channel_entries`** — 渠道查账得到的原始流水（避免与 kit `ledger` 混淆）
- `id uuid PK`、`channel_id REFERENCES pay_channels(id) ON DELETE RESTRICT`、
  `external_txn_id text NOT NULL`、`amount_cents bigint NOT NULL`、`occurred_at timestamptz NOT NULL`、
  `direction text CHECK (direction IN ('income','expense'))`、`payer text`、`memo text`、
  `raw_ref jsonb NOT NULL DEFAULT '{}'`（脱敏原始证据摘要）、
  `state text NOT NULL CHECK (state IN ('unassigned','candidate','allocated','conflict','ignored')) DEFAULT 'unassigned'`、
  `first_seen_at/last_seen_at timestamptz`。
- 唯一：`(channel_id, external_txn_id)`。

**`pay_reconciliations`** — 收款确认/撤销/人工对账
- `id uuid PK`、`order_id REFERENCES pay_orders(id) ON DELETE RESTRICT`、
  `entry_id REFERENCES pay_channel_entries(id) ON DELETE RESTRICT`、
  `basis text NOT NULL CHECK (basis IN ('inferred','manual'))`、
  `actor_account_id REFERENCES accounts(id) ON DELETE SET NULL`、`resolved_at timestamptz`、
  `operation_id text`（幂等键，唯一）、`dispute_reason text`、
  `status text NOT NULL CHECK (status IN ('active','reversed')) DEFAULT 'active'`、
  `reversed_by uuid`、`reversed_at timestamptz`。
- 部分唯一索引：`UNIQUE (entry_id) WHERE status='active'`（一笔流水只确认一单）、
  `UNIQUE (order_id) WHERE status='active'`（一笔订单只有一条有效确认）。

**`pay_events`** — 事件
- `id uuid PK`、`app_id uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT`、
  `order_id uuid NOT NULL REFERENCES pay_orders(id) ON DELETE RESTRICT`、
  `event_type text NOT NULL CHECK (event_type IN ('PAYMENT_CONFIRMED','PAYMENT_DISPUTED','REFUND_UPDATED'))`、
  `order_version int NOT NULL`、`payload jsonb NOT NULL`、`occurred_at timestamptz NOT NULL DEFAULT now()`。
- 唯一：`(order_id, event_type, order_version)`（幂等 + 版本单调）。

**`pay_webhook_signing_keys`** — 通知签名密钥版本（通知签名密钥唯一真源）
- `id uuid PK`、`app_id uuid NOT NULL REFERENCES pay_apps(id) ON DELETE CASCADE`、
  `key_id uuid NOT NULL UNIQUE`、`version int NOT NULL`、`sealed_secret bytea NOT NULL`、
  `fingerprint text NOT NULL`、`status text NOT NULL CHECK (status IN ('active','retired')) DEFAULT 'active'`、
  `created_at timestamptz NOT NULL DEFAULT now()`、`retired_at timestamptz`、`expires_at timestamptz`（宽限期至）。
- 唯一：`(app_id, version)`；部分唯一索引 `UNIQUE (app_id) WHERE status='active'`（每个应用仅一个 active 签名 key）。
- 轮换：新 key 置 active，旧 key 置 retired + `expires_at = now()+24h`；宽限期内新投递用 active，
  在途重试仍可用其记录的 key_id 验签；到期后旧 key 失效。`pay_apps.webhook_key_fingerprint` 同步。

**`pay_webhook_deliveries`** — 通知投递（outbox）
- `id uuid PK`、`event_id uuid NOT NULL REFERENCES pay_events(id) ON DELETE RESTRICT`、
  `app_id uuid NOT NULL REFERENCES pay_apps(id) ON DELETE RESTRICT`、
  `order_id uuid NOT NULL REFERENCES pay_orders(id) ON DELETE RESTRICT`、`delivery_no int NOT NULL DEFAULT 1`、
  `key_id uuid REFERENCES pay_webhook_signing_keys(key_id)`（迁移 0048 改为可空：`notify_format='webhook'` 必填、易支付行 NULL，CHECK `(notify_format='webhook')=(key_id IS NOT NULL)`）、
  `target_url text NOT NULL`（创建时快照通知目标）、`notify_format text NOT NULL DEFAULT 'webhook'`（`webhook`/`epay_v1`/`epay_v2`）、`status text CHECK (status IN ('queued','leased','succeeded','dead'))`、
  `attempt int NOT NULL DEFAULT 0`、`next_attempt_at timestamptz NOT NULL`、`leased_until timestamptz`、
  `last_status int`、`last_error text`、`ack jsonb`、`created_at/updated_at`。
- 唯一：`(event_id, delivery_no)`。重试只 `attempt+1` 更新行；补发创建 `delivery_no+1` 新行（≤3 次/小时/事件）。

**`pay_api_nonces`** — 原生 API 防重放
- PK `(appid, nonce)`、`expires_at timestamptz NOT NULL`；插入冲突即重放（409）。TTL = 时钟窗口
  （±5min）+ 余量；随调度清扫过期行。

**`pay_jobs`** — 手动任务请求（如手动查账）
- `id uuid PK`、`kind text NOT NULL CHECK (kind IN ('scan_channel'))`、
  `channel_id uuid REFERENCES pay_channels(id) ON DELETE SET NULL`、
  `requested_by uuid REFERENCES accounts(id) ON DELETE SET NULL`、
  `status text NOT NULL CHECK (status IN ('queued','running','done','failed')) DEFAULT 'queued'`、
  `created_at/started_at/finished_at timestamptz`、`error text`。

**`pay_scheduler_leases`** — 单实例调度租约
- `name text PRIMARY KEY`（如 `pay-scheduler`）、`holder text NOT NULL`、`expires_at timestamptz NOT NULL`。
- 调度器启动/每 tick 续租；未获租约的实例不跑查账/投递/匹配（防多副本双跑）。

**迁移 0048_pay_notify_stream.sql**：追加 `pay_orders.sealed_checkout_token`/`notify_format` 与
`pay_webhook_deliveries.notify_format`/`key_id` 可空 + CHECK，并创建 `pay_notify_change()` + 12 张业务
`pay_*` 表的语句级触发器（排除 `pay_scheduler_leases`/`pay_api_nonces` 等 5s 心跳表，避免空闲 tick 制造
change 帧风暴），变更时 `pg_notify('pay_events', TG_TABLE_NAME)`（控制面 SSE 主通道；含 Down）。

**审计**：复用 Hive `audit_events`，事件类型清单：`pay.channel.created|updated|deleted|checked`、
`pay.app.created|updated|deleted`、`pay.app.secret.rotated|viewed`、
`pay.app.assignment.granted|revoked`、`pay.order.closed`、`pay.order.reconciled|reversed`、
`pay.notification.retried|resent`、`pay.job.requested`。审计与业务写同事务（fail-closed），
meta 只含 id/金额/操作者/摘要，不含密钥与完整 URL。

**密钥派生**：在 `server/internal/endpointcrypto` 新增 `DerivePayKey(authSecret)`，独立
salt/info（`fde2e-hive/pay` / `aes-256-gcm/v1`），与 endpoint-header/token-api 派生域隔离；
AES-256-GCM 加密，AAD 绑定 `pay-channel/<id>/config`、`pay-app/<id>/api-secret`、
`pay-app/<id>/epay-config`、`pay-key/<key_id>/secret`。

### 2.2 归属、能力与分配

- **所有权**：`owner_account_id` 归属每个应用与渠道；`pay_app_assignments.role`：
  - `read`：只读应用详情/订单/通知（不含密钥、不含对账写）；
  - `operate`：创建/关闭订单、测试渠道、重试/补发通知、查看非敏感配置；
  - `manage`：改应用配置（回调域/回跳域/品牌/渠道绑定/分配）、轮换密钥（仍需 `pay:secrets` 查看明文）。
- **全局能力**（isAdmin 直通，同现有模型）：`pay:read`（进入模块/列表）、`pay:operate`
  （写操作基础能力）、`pay:secrets`（查看/轮换密钥明文）、`pay:reconcile`（人工认款/撤销/争议）、
  `pay:admin`（全局视图、系统任务、停用/恢复渠道）。蕴含：`pay:admin ⇒ pay:operate ⇒ pay:read`；
  `pay:secrets` 不蕴含其他，`pay:reconcile` 需与 `pay:operate` 同持（或 `pay:admin`）。
- **能力门与归属同时满足**：控制面路由先过「入口能力」判定——管理员直通；非 admin 须持全局对应能力
  （`pay:read`/`pay:operate`/…）**或**由分配派生的应用级能力 `pay.app:<appid>:<role>`（`/me` 同步派生，
  分配记录本身可进入该应用）——再过应用级角色检查（`read` 只读、`operate` 写、`manage` 配置；owner 视作
  manage）；密钥明文永远额外要求 `pay:secrets` 且仅浏览器会话（机器凭据即使带 `pay:secrets` 也 403）；
  人工对账额外要求 `pay:reconcile`；全局列表/系统任务要求 `pay:admin`。**写路由的全局能力门对浏览器
  会话同样生效**：`pay:operate` 路由需全局 `pay:operate` 或任一 operate+ 分配（仅持 `pay:read`/`pay:secrets`
  的 owner 写操作 403，`myRole` 投影为 `read`）；`pay:read` 路由需全局 `pay:read` 或任一分配；应用内
  写动作仍按应用角色判定：全局 `pay:operate` 不替代应用 read 角色（非 owner 无更高分配时写操作仍 403）；
  被分配 operate+ 可只读归属者渠道与流水。
- **账号 realm**（对齐主仓 #27 账号域重构，旧 `kind`/子账号模型已删除）：internal 员工与企业
  external 账号（含组织成员）均可被分配应用角色；effective capabilities 沿用现有
  `ListEffectiveCapabilities`（自身 direct grants ∪ 所属 active 组织 grants），但 `pay:*` 默认不随
  0047 回填授予任何非 admin 账号（无回填）。`pay:read/operate/reconcile/secrets` 的
  `realm_scope=both`（external 企业用户可配置自己的收款码并创建应用），`pay:admin` 保持
  `realm_scope=internal`（全局视图/系统任务仅内部员工）。
- **越权**：非 owner 且无分配 → 404（不泄露存在性）；有分配但角色不足 → 403；写失败记审计。

## 3. 网关与协议面（`server/internal/paygateway`，仅 `hive serve pay`）

- **进程与路由隔离**：`paygateway.New(cfg, deps)` 自建最小 `chi.Mux` + 自身中间件（request id、
  限流、无 session/origin/capability 中间件）；`httpapi.NewHandler` **MUST NOT** 注册任何
  paygateway handler；`hive serve pay` 不注册 huma 控制面、不注册 `/api/admin/*`、不构建 admin SPA。
  主 API（`hive serve`）同样不注册 `/checkout/*`、`/submit.php`、`/mapi.php`、`/api/v1/*`。
- **路由白名单**：
  - 原生 API：`POST /api/v1/orders`、`GET /api/v1/orders/{id}`、
    `GET /api/v1/orders/by-merchant-no/{merchantOrderNo}`、
    `POST /api/v1/orders/{id}/actions/close`、`GET /api/v1/events/{id}`、`GET /api/v1/system/status`；
    认证：per-app `api_secret` HMAC（kit `sign`），nonce 表防重放，时钟 ±5min；
  - 易支付：`GET/POST /submit.php`、`POST /mapi.php`、`GET/POST /api.php`、
    `POST /api/pay/submit|create|query|close`、`GET/POST /api/merchant/info`、`POST /api/merchant/orders`
    （kit `epay`；`/api/pay/*` 在此域是易支付命名空间，与控制面同名不同域/不同进程）；
  - 公开收银台：`GET /checkout/{token}`（SSR）、`GET /api/public/v1/checkouts/{token}`、
    `POST /api/public/v1/checkouts/{token}/check`、`.../qr.svg`、`.../logo.png`、`.../assets/{kind}`、
    `GET .../return`；token=32 字节 base64url（≥43 字符），无 PII；rate limit per IP；
  - 健康：`GET /healthz`（进程活）、`GET /readyz`（PG ping）。
- **监听**：`127.0.0.1:8810`（`HIVE_PAY_PORT`），`pay.fde2e.com` → OpenResty 443；
  公网 vhost 仅以上白名单，其余（含 `/admin`、`/api/admin/*`、`/api/pay/apps` 等控制面）由 `location / { return 404; }` 兜底；`/api/pay/submit`、`/api/pay/create`、`/api/pay/query`、`/api/pay/close` 各写一条精确 location（不用 `/api/pay/` 前缀）。
- **限流**：每 appid 令牌桶（原生 API/易支付：如 60 req/s burst 30；收银台按 IP 120 burst/20 rps）；
  超限 429 + `Retry-After`；限流在网关内（单进程内存），多副本由租约/单实例约束。
- **SSRF**：应用 `notification_origin`/`return_origin` 与订单级 `notify_url`/`return_url` 仅允许 https
  （development 允许 localhost）；订单级 URL MUST 与对应 origin 同 host（`notify_url` 属于
  `notification_origin`、`return_url` 属于 `return_origin`），否则下单 422 `webhook_target_invalid`；出站回调
  解析后走 `netguard.DialControl` 拒绝私网/回环/元数据地址、禁止重定向、响应 ≤16KB、超时 10s。
- **openapi**：网关路由不进入 Hive `server/api/openapi.json`（控制面契约）；在
  `docs/pay-gateway.md` 或 `server/internal/paygateway/API.md` 列出网关协议面。

## 4. 控制面（`hive.fde2e.com`，huma `/api/pay/*`）

- **实时事件流**：`GET /api/pay/events/stream`（SSE，`pay-entry` 能力门）；每 API 进程一个共享 LISTEN
  连接（`ensureListener` 单飞，独立 1-conn pgxpool，不占 API 请求池；断线重连）监听 `pay_events`，内存 fan-out 给所有浏览器流；
  `Server.Shutdown` 调用 `payEvents.shutdown()` 关闭监听并终止已打开的 SSE 流（流循环 select `h.stop`）；
  推送 `ready` 与 `change`（250ms 合并），每 20s 心跳、每 30s 以**重新读取的会话快照**复核会话、
  realm 与入口能力（降权/换 realm/停用应用即断流）；前端 SSE 不可用/断线时 15s 轮询兜底。

- 所有操作经 `sessionMiddleware` fail-closed + originGuard + 能力门/归属；写操作审计 fail-closed。
- 路由（`authz` 标注：R=`pay:read`/分配 read+，O=`pay:operate`/操作角色，S=`pay:secrets`，
  C=`pay:reconcile`，A=`pay:admin`）：
  - 应用：`GET /api/pay/apps`(R)、`POST /api/pay/apps`(O)、`GET/PUT/DELETE /api/pay/apps/{id}`(R/O manage)、
    `POST /api/pay/apps/{id}/secrets/{api|webhook|epay}/rotate`(manage+S)、`.../view`(S)；
  - 渠道：`GET /api/pay/channels`(R)、`POST`(O)、`GET/PUT/DELETE /api/pay/channels/{id}`(R/O)、
    `POST /api/pay/channels/{id}/check`(O)；
  - 绑定/分配：`GET/PUT /api/pay/apps/{id}/channels`(manage)、`GET/PUT /api/pay/apps/{id}/assignments`(manage)；
  - 订单：`GET /api/pay/orders`(R)、`GET /api/pay/orders/{id}`(R)、`POST .../close`(O)、
    `POST /api/pay/orders/{id}/reconcile`(C)、`POST /api/pay/orders/{id}/reverse`(C)、
    `GET /api/pay/orders/export`(R，CSV)；
  - 流水与对账：`GET /api/pay/entries`(R)、`GET /api/pay/reconciliation/candidates|exceptions`(C)；
  - 通知：`GET /api/pay/notifications`(R)、`POST /api/pay/notifications/{id}/retry`(O)、
    `POST /api/pay/notifications/{id}/resend`(O，仅未撤销的 CONFIRMED)；
  - 系统：`GET /api/pay/system/status`(R)、`POST /api/pay/jobs`(A，scan_channel)、
    `GET /api/pay/jobs/{id}`(A)、`GET /api/pay/audit`(A，过滤 `pay.*` 的既有审计视图入口即可)。
- **CLI 投影**：每个 operation 配 `x-hive-name`（`hive pay apps list` 等）与 `audience`
  （user/admin/browser）；密钥明文查看、收银台预览等用 `browser(reason)`；同时新增
  `cli/internal/cmd/pay*.go` 手写命令与生成表 `operations_generated.go`；`go run ./cmd/hive spec emit`
  重生成 `server/api/openapi.json`；`TestGeneratedTableFresh`/`TestGeneratedCommandsResolve` 通过。
- **令牌 scope**：`pay:read`/`pay:operate`/`pay:secrets`/`pay:reconcile`/`pay:admin` 加入
  `security.go` `tokenScopeOrder`/`pickTokenScopes` 白名单与 `security_test.go`；机器令牌按 scope 限权。
- **`/me` 派生**：`auth.go` 追加 pay 蕴含（admin⇒operate⇒read；`secrets`/`reconcile` 显式；
  被分配应用的角色在 `/me` 摘要中可出现 app 级能力 `pay.app:<appid>:read|operate|manage`，
  供 `can(x)` 与导航使用），并更新相关测试。
- **错误码**：新增/复用 `apierr`/`humanize`：`pay_not_configured`、`pay_channel_unavailable`、
  `pay_slots_exhausted`（503 + Retry-After）、`pay_site_paused`、`pay_webhook_disabled`、
  `pay_webhook_target_invalid`、`pay_idempotency_conflict`、`pay_reconcile_conflict`、
  `pay_secret_forbidden` 等；`humanize` 加中文标签。
- **数据访问**：直接使用 pgx（`a.pool`）写 SQL，与 `internal/sms/store.go` 一致，不走 sqlc；
  若引入 sqlc 须 `sqlc generate` 且生成物零手改（tasks 中明确二选一，默认 raw pgx）。

## 5. 查账、对账与通知（装配层）

- **调度单实例**：`hive serve pay` 启动后台循环；每 tick 用 `pay_scheduler_leases` 续租/抢占
  `pay-scheduler` 租约（`holder=hostname:pid:random`，TTL 30s，tick 5s）；未持有租约不执行。
- **查账**：每 active 渠道按 `scan_interval_seconds` 调渠道适配器（`static_qr_alipay`：支付宝 V3
  `accountlog.query`，`app_id`/私钥/支付宝公钥/收款码 payload 从 `sealed_config` 解密）→ 流水按
  `(channel_id, external_txn_id)` upsert 到 `pay_channel_entries`；失败指数退避（最大 15min），
  非重试错误（鉴权/权限）长冷却 15min；每次结果写健康状态与审计摘要。
- **手动查账**：控制面 `POST /api/pay/jobs` 写 `pay_jobs`；调度器每 tick 取 queued 执行并回写结果。
- **自动匹配**：候选条件 `channel_id` 相同、`amount_cents = order.payable_cents`、流水时间落在
  订单创建~expires+pay_window 内（流水秒级时间戳按 `[T, T+1)` 与订单 `created_at` 重叠判定，同秒付款也命中）、订单 OPEN/UNPAID；一流水只匹配一单（部分唯一索引兜底），
  多候选进 conflict 人工队列；匹配成功在同一事务：写 `pay_reconciliations`(active) + 更新订单
  `CONFIRMED`/`received_cents`/`basis=INFERRED`/version+1 + 写 `pay_events(PAYMENT_CONFIRMED)` +
  写首条 `pay_webhook_deliveries`(queued) + 释放槽位（released_at + cooling_until）。
- **人工对账**：`POST .../reconcile`（候选流水 + 可选显式实收金额；缺省取所关联流水金额，支持部分支付；`operation_id` 幂等，`expectedVersion` 必填乐观锁）；
  `POST .../reverse`（写 reversed 确认、订单 `DISPUTED`、`PAYMENT_DISPUTED` 事件 + 首条投递；
  撤销后新确认需新 version 新事件；已撤销的 CONFIRMED 禁止重试/重发/补发）。
- **通知投递**：调度器领取 queued/超时 leased 的 delivery（`leased_until` 租约）；原生订单按
  `pay_webhook_signing_keys` 记录的 key_id 签名（kit `webhook`）POST JSON，ACK 合法 → succeeded；
  易支付订单按 `notify_format=epay_v1|epay_v2` 生成签名 GET 通知（保留目标原有查询参数整体签名），
  2xx 且正文 `success` → succeeded；
  `429/5xx/网络/3xx` → attempt+1，退避 `min(5s*2^attempt, 1h)`，最大 attempt 8 次后 `dead`；
  `4xx`（除 429）→ `dead`；人工 retry 重置 `next_attempt_at`（仅未撤销事件）；补发生成新 delivery
  （原 event_id，新 delivery id）最多 3 次/小时/事件。
- **重启恢复**：所有状态在 PG；启动时重建（leased 超时回收、queued 继续、槽位过期释放）；
  无内存任务队列。

## 6. 前端（Hive Web `/pay`）

- 导航（对齐主仓 #27 双入口）：`nav-items.ts` 在 hive 管理端「应用」组与 accounts 用户端扁平导航
  各加 `交易`（`/pay`，`capabilityAny: ["pay:read", "pay.app:*"]`，被分配应用并在 `/me` 摘要可见
  `pay.app:*` 的账号同样可见）；`router.tsx` 在 hive 与 accounts 两套子路由各注册 `/pay/*` 懒加载
  容器 `PayApp`（`routes/pay-app.tsx`），内含子路由 `/pay`、`/pay/apps`、`/pay/apps/:id`、
  `/pay/channels`、`/pay/channels/:id`、`/pay/orders`、`/pay/orders/:id`、`/pay/reconciliation`、
  `/pay/notifications`、`/pay/system`；动态详情页由 `routeMetaFor` 的 `:param` 模板匹配出面包屑。
- 页面：总览（指标/待处理/健康）；应用（列表/详情/密钥按需查看+短时显示/渠道绑定/分配/品牌）；
  渠道（列表/详情/配置/收款码上传预览/连通性测试/状态）；订单（筛选/分页/详情/CSV/关单）；
  对账（候选/异常/人工认款/撤销/争议）；通知（投递/重试/补发）；系统（状态/手动查账/任务/审计）。
- 设计前置：W1 不依赖 P5，可在 P1 模型定稿后先出 OpenDesign 信息架构 + 五态；实现按
  `fde2e-frontend-standards`（shadcn base-nova 官方件 + 语义令牌 + lucide）。
- 能力目录同步：`apps/web/src/lib/capability-catalog.ts`（+1 组 `pay`、+5 项，sort_order 17（main #27 chat 组占 16），
  `pay:secrets`/`pay:admin` risk=danger；risk 值：read/write/write/danger/danger）、`capability-labels.ts`、
  `capability-catalog.test.ts`（数量 36→41、14→15、风险分布、admin.slugs/预设 grantable/effective 断言同步）、
  `permission-presets.ts` 核对与测试、`nav-items.test.ts`；导航项扩展 `capabilityAny`（`pay:read` 或
  `pay.app:*` 任一）以支持被分配账号可见。
- 应用目录与门禁（对齐主仓 #27 app-catalog）：`applications` 注册 `key='pay'`（category=module、
  entry_route=/pay、status=public_on、visible_realms=internal+external、allowed_capabilities=`pay:read/operate/reconcile/secrets`，
  不含 internal-only 的 `pay:admin`）；`/api/me/apps` 对 external 按「状态×realm×能力/授权」裁剪，
  `requirePayEntry` 与 SSE 会话复核调用 `enforceAppGate(..., "pay")`，`pay` 应用 `public_off` 后 external 控制面被拒。
  前端 `app-entry.ts` 把 `pay` 映射到 accounts 路由 `/pay`。
- 密钥展示：`one-time-secret-dialog` 模式；`view` 后 60s 自动清除、标签页隐藏/会话失效即清、
  `Cache-Control: no-store`；关闭/切换后不保留明文。

## 7. 部署与运维

| 项 | 值 |
|---|---|
| 进程 | `hive serve pay`（独立子命令，同二进制；`HIVE_PAY_PORT=8810` 默认，仅 127.0.0.1；`GOMEMLIMIT=32MiB`，容器 `mem_limit: 64m` 初值，P7 实测调整） |
| 配置段 | `HIVE_PAY_PORT`（默认 8810）、`HIVE_PAY_PUBLIC_URL`（默认 `https://pay.fde2e.com`，非 development 必须 https 公网）；独立校验 `ValidateForServePay`（不要求 OIDC/mail/WebAuthn；仅要求 `AUTH_SECRET`+`DATABASE_URL`） |
| 公网域 | 先预交付 `alpha-pay.fde2e.com`（按 fde2e-ops 预交付红线），验收后 `pay.fde2e.com`；vhost 仅白名单路由 + `location / { return 404; }`；`/admin`、`/api/admin/*`、控制面路径 404 |
| 部署脚本 | `Dockerfile.go`/`deploy-go.sh` 内嵌 Dockerfile `EXPOSE 8810`；`docker-compose.go.yml` 增 `pay` service（depends_on pg、只挂 default 网络、mem_limit、healthcheck `/healthz`）；`deploy-go.sh` tar 含 `nginx/pay.fde2e.com.conf`/`alpha-pay.fde2e.com.conf` 并 install+reload；`env.example` 增段；`scripts/hive-env-check` 新键可选 |
| nginx 白名单 | 精确 location：`/api/v1/`、`/submit.php`、`/mapi.php`、`/api.php`、`= /api/pay/submit`、`= /api/pay/create`、`= /api/pay/query`、`= /api/pay/close`、`/api/merchant/`、`/checkout/`、`/api/public/v1/`、`/healthz`、`/readyz`；`location / { return 404; }`（不用 `/api/pay/` 前缀，避免控制面 `/api/pay/apps` 被转发） |
| 端口台账 | 主仓 `.agents/docs/PORT.md` 登记「8810 回环（Hive pay 网关）+ `pay.fde2e.com` vhost」；先登记后占用 |
| 数据 | 复用 Hive PG（`pay_*` 表）；随 Hive PG 备份；`AUTH_SECRET` 派生 `DerivePayKey`，`AUTH_SECRET` 必须异地备份（丢失则密钥不可解） |
| 观测 | 网关 `/healthz` `/readyz`；审计 `pay.*`；日志打 request id / appid / 状态，不打密钥/完整回调 URL |

**预交付/生产顺序**：本地 E2E → `alpha-pay.fde2e.com` → 验收 → `pay.fde2e.com`；alpha 验收后清理。

## 8. 风险与对策

| 风险 | 对策 |
|---|---|
| 网关与控制面露混/匿名暴露 | 独立包 + 独立进程 + 负例测试（主 API 404 / pay 网关 404 控制面）+ nginx 白名单默认 404 |
| 对账匹配语义与 PerPay 不一致 | kit 冻结向量 + Hive 集群测试对拍 PerPay 场景（时间窗/冲突/撤销/重复入账） |
| 多副本双跑调度 | `pay_scheduler_leases` 租约 + 调度幂等（唯一索引/upsert） |
| 密钥泄露 | 独立 `DerivePayKey` 派生域 + AES-GCM + `pay:secrets` 门 + 短时明文 + 审计不记值 |
| 越权 | 每条路由能力门 + 归属/角色检查 + A 轴越权负例 |
| 企业支付宝 | `alipay_merchant` 仅预留契约，后续适配器不动应用协议 |
| 内存预算 | 网关进程轻量（无 SSR 前端、无 admin 资产）；`GOMEMLIMIT` + 容器限额实测 |
