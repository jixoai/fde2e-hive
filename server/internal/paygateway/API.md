# Hive PAY 网关协议面（pay.fde2e.com）

> 独立进程 `hive serve pay`（`server/internal/paygateway`）。默认 `127.0.0.1:8810`（`HIVE_PAY_PORT`），
> 公网经 OpenResty 白名单暴露。本网关**不**注册主控制面 `/api/pay/*`、`/admin`、`/api/admin/*`；
> 主 API（`hive serve`）**不**注册本文件的任何路径。网关路由不进入 `server/api/openapi.json`。

## 通用约定

- 统一错误体：`{"error":{"code":"...","message":"...","request_id":"..."}}`；`Cache-Control: no-store`。
- 限流：原生 API/易支付按 appid 令牌桶（默认 60 req/s，burst 30）；公开收银台按 IP（默认 20 req/s，
  burst 120）。超限 `429` + `Retry-After`。
- 限流在网关进程内（单进程内存）；多副本由 `pay_scheduler_leases` / 单实例部署约束。
- 请求 ID：响应头 `X-Request-Id`；访问日志只记 path，不记 query/密钥/完整回调 URL。

## 路由白名单

### 健康

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/healthz` | 进程存活 |
| GET | `/readyz` | PG ping（不可达 503） |

### 原生 API v1（`PERPAY-HMAC-SHA256` v1）

认证头：`X-PerPay-Client-Id`、`X-PerPay-Timestamp`、`X-PerPay-Nonce`、`X-PerPay-Signature-Version`、
`X-PerPay-Signature`。签名覆盖大写方法、origin-form target（path+raw query）、时间戳、nonce、
client id、请求体 SHA-256；时钟窗口 ±5 分钟；nonce 落 `pay_api_nonces(appid, nonce)` 防重放
（`409 api_nonce_replayed`）。认证失败统一 `401 api_authentication_failed`。

| 方法 | 路径 | 说明 |
|---|---|---|
| POST | `/api/v1/orders` | 创建订单；同 `(app, idempotency_key)` 同载荷重放 200，不同载荷 `409 idempotency_conflict`；同 `merchant_order_no` 不同载荷 `409 merchant_order_no_conflict` |
| GET | `/api/v1/orders/{id}` | 查询订单（跨 app 404） |
| GET | `/api/v1/orders/by-merchant-no/{merchantOrderNo}` | 按商户单号查询 |
| POST | `/api/v1/orders/{id}/actions/close` | 关闭订单（已确认/争议 409） |
| GET | `/api/v1/events/{id}` | 事件详情（含 `revoked`） |
| GET | `/api/v1/system/status` | 系统时间/协议版本 |

下单请求体仅接受白名单字段：`merchant_order_no`、`idempotency_key`、`amount_cents`
（别名 `requested_cents`）、`currency`（仅 CNY）、`product_name`、`note`、`notify_url`、
`return_url`、`metadata`；未知字段（PII）422；请求体 >16 KiB 413。

`notify_url` 必须与应用的 `notification_origin` 同 host、`return_url` 与 `return_origin` 同 host，
且 https（development 允许 localhost）；违反返回 `422 webhook_target_invalid`。

### 易支付 V1 / V2

| 方法 | 路径 | 说明 |
|---|---|---|
| GET/POST | `/submit.php` | V1 下单后 302 跳转收银台（错误为 HTML 页） |
| POST | `/mapi.php` | V1 下单，返回 JSON `code=1 / payurl / qrcode` |
| GET/POST | `/api.php` | V1 `act=query|order|orders` |
| GET/POST | `/api/merchant/info` | 商户信息 |
| POST | `/api/merchant/orders` | 商户订单列表（`page`/`limit`/`status`） |
| POST | `/api/pay/submit` | V2 下单（RSA-SHA256，±300s 时间窗），`action=submit` |
| POST | `/api/pay/create` | V2 下单，`action=create` |
| POST | `/api/pay/query` | V2 查询（`out_trade_no` 或 `trade_no`） |
| POST | `/api/pay/close` | V2 关单 |

`/api/pay/*` 在网关域是**易支付命名空间**（与控制面 `/api/pay/apps...` 同名不同域/不同进程）；
OpenResty 只对 `submit|create|query|close` 写精确 location，不用 `/api/pay/` 前缀。
V1 签名 MD5；V2 签名 RSA-SHA256（`sign_type=RSA`），V2 接口强制 RSA 与时间窗。
`out_trade_no` 幂等复用 `pay_orders(app_id, merchant_order_no)` 唯一约束。

易支付配置（密封在 `pay_apps.sealed_epay_config`）键名：`v1Key`、`v2PrivateKey`（平台私钥，用于
响应签名）、`v2AppPublicKey`（应用公钥，用于验证请求）；兼容 `v1_key`/`md5Key` 等别名。

### 公开收银台

token 为 32 字节 base64url（43 字符），无 PII；按 IP 限流。

| 方法 | 路径 | 说明 |
|---|---|---|
| GET | `/checkout/{token}` | SSR 收银台页面（自包含，无外部资源） |
| GET | `/checkout/{token}/return` | 浏览器回跳：配置了 `return_url` 则 302，否则渲染状态页 |
| GET | `/api/public/v1/checkouts/{token}` | 公开状态 JSON（无 PII/无密钥） |
| POST | `/api/public/v1/checkouts/{token}/check` | 同步触发一次有界渠道查账（仅 UNPAID/OPEN） |
| GET | `/api/public/v1/checkouts/{token}/qr.svg` | 收款码内联 SVG（确定性渲染） |
| GET | `/api/public/v1/checkouts/{token}/logo.png` | 首期未配置素材 → 404 |
| GET | `/api/public/v1/checkouts/{token}/assets/{kind}` | 首期未配置素材 → 404 |
| GET | `/api/public/v1/checkouts/{token}/return` | 同 `/checkout/{token}/return` |

### 白名单之外

`/admin*`、`/api/admin/*`、控制面 `/api/pay/apps*`、`/api/pay/channels*`、`/api/pay/orders*`
以及其他任何路径均为 `404`（chi NotFound；OpenResty 侧 `location / { return 404; }` 兜底）。

## 安全

- 无 session/origin/capability 中间件；路由隔离由 `paygateway` 自建最小 chi 栈实现。
- 出站回调（`server/internal/pay/webhooks.go`）：仅 https（development 允许 localhost），
  `netguard.DialControl` 拒绝私网/回环/元数据地址，不跟随重定向，响应 ≤16 KiB，超时 10s。
- 错误码与 `pay.Error` 领域码映射见 `errors.go`（如 `order_not_found`、`idempotency_conflict`、
  `api_nonce_replayed`、`webhook_target_invalid`）。
