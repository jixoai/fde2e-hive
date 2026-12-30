# Proposal: feat-hive-pay（Hive PAY 管理应用 + pay-kit 原子套件）

## Why

关联 issue：jixoai/fde2e-hive#26；关联仓：jixoai/pay-kit（public，MIT）。

Hive 需要给企业、应用和站长提供交易能力：站长/企业用像 `xiaoman2027.com` 这样的应用，在 Hive 配置
交易渠道、生成 `appid + appsecret` 之后，只需改一处对接地址即可收款。PerPay（MIT）证明了「支付宝
个人静态码 + 账务明细查询 + 尾数匹配 + 签名回调」可行，但它只有单管理员、Node/SQLite、无多租户与
归属模型，不能直接作为 Hive 的多账号能力。

Owner 2026-12-29 裁决：

- **`pay-kit` 仓库只做原子化的 pay-dev-kit 封装**（签名、协议、金额槽位、渠道适配器契约、
  QR 渲染等），**不做业务聚合**；仓库 public、文档不含任何内部项目信息、可直接外部贡献与 CI/CD；
- **最终在 Hive 组装成 PAY 管理应用**（控制台页面、归属、能力门、审计、对账、运维）；
- **`pay.fde2e.com` 是独立的服务域**：面向应用对接（原生 API、易支付 V1/V2、收银台），
  与 `hive.fde2e.com` 控制面分离；
- 模型：**应用（App）＝ appid + appsecret**，绑定 1..N 个**交易渠道（Channel）**；
  渠道 `kind` 枚举预留个人静态码（首期实现）与企业支付宝（后续适配器），两者不冲突；
  应用可分配给 Hive 个人账号使用。

## What Changes

1. **`jixoai/pay-kit`**（Go module `github.com/jixoai/pay-kit`，public，MIT）：原子包
   `sign`（原生 HMAC 请求签名 + 通知签名，PerPay 签名向量 oracle）、`webhook`（通知签名/ACK/事件解析）、
   `epay`（易支付 V1 MD5/V2 RSA 协议）、`amount`（应付金额槽位/冷却/渠道选择纯函数）、
   `qr`（收款码校验 + SVG）、`channel`（渠道适配器契约）、`ledger`（整数分复式记账原语）、
   `testkit`（冻结向量与一致性测试辅助）。**不含 HTTP 服务、数据库 schema、页面、业务实体与策略**。
2. **Hive 服务端装配 `pay` 切片**（`server/internal/pay` + `httpapi/pay*.go` +
   独立网关 `server/internal/paygateway`）：
   - 迁移 `0047_pay.sql`：`pay_channels`、`pay_apps`、`pay_app_channels`、`pay_app_assignments`、
     `pay_orders`、`pay_payment_slots`、`pay_channel_entries`、`pay_events`、
     `pay_webhook_deliveries`、`pay_webhook_signing_keys`、`pay_reconciliations`、`pay_api_nonces`、
     `pay_jobs`、`pay_scheduler_leases`；能力目录 `pay` 组（`pay:read` / `pay:operate` /
     `pay:secrets` / `pay:reconcile` / `pay:admin`），`/me` 派生与令牌 scope。
   - **接单网关**：`hive serve pay`（`HIVE_PAY_PORT=8810`，仅回环）独立 router，不经过
     `httpapi.NewHandler` 的会话/能力中间件，也不注册控制面与 `/admin`；提供 `/api/v1/*` 原生 API、
     易支付 V1/V2、`/checkout/:token` 收银台、`/healthz`、`/readyz`。
   - **控制面 API**（`/api/pay/*`，仅挂主 `hive serve` 的 huma）：应用/渠道/分配/订单/流水/对账/
     通知/系统；Hive 会话 + 能力门 + 归属校验 + 审计 fail-closed；CLI 投影与生成 CLI 命令。
   - **查账对账引擎**：渠道定时查账（支付宝 `accountlog.query`）、尾数匹配、人工认款、争议撤销、
     通知投递（outbox + 退避 + 补发限制）；PG advisory lock/lease 保证单实例调度，手动扫描经 `pay_jobs`。
3. **Hive Web `/pay` 页面**：Hive 壳层与令牌体系下重做信息架构（总览、应用、渠道、订单、对账、
   通知、系统），五态齐备；能力目录/中文标签同步。
4. **部署**：`deploy/hive` 增加 `pay` 服务容器、`pay.fde2e.com`（先 `alpha-pay.fde2e.com`）OpenResty
   vhost（路由白名单 + 默认 404）、`deploy-go.sh` 安装 vhost、环境变量模板与 `PORT.md` 登记 8810。
5. **`pay-kit` 作为 Hive Go 依赖**：public 仓固定版本（`require github.com/jixoai/pay-kit vX.Y.Z`），
   构建镜像与 CI 无需私有凭据；升级 kit 必须通过其冻结向量与 Hive 协议一致性测试。

## Impact

- 新增/更新仓 `jixoai/pay-kit`（Go 库，MIT，public，无运行时服务）。
- Hive 服务端：新迁移、新 `pay` slice、新 `paygateway` 包、`hive serve pay` 子命令、OpenAPI 重生成、
  CLI 投影与命令、`endpointcrypto.DerivePayKey`。
- Hive Web：`/pay` 导航组与页面；`routes/pay/*`、`capability-catalog.ts`/`capability-labels.ts`；
  shadcn 官方件。
- 部署：新容器、新 vhost、回环端口 8810、新 env 段；主仓 `PORT.md` 登记。
- 规格：新增 `pay-kit` 与 `pay-platform` 两个 capability。

## Non-Goals

- 不在 `pay-kit` 里做业务聚合（没有 HTTP 服务、没有数据库、没有页面、没有应用/渠道/归属实体）。
- 不直接搬运 PerPay 的 admin/认证/数据库；PerPay 只作协议与行为参考（MIT NOTICE 归属）。
- 首期只实现 `static_qr_alipay` 渠道；`alipay_merchant`（企业支付宝动态下单）只预留契约。
- 首期不做退款打款、分账、代付、进件、微信/银行卡通道。
- 不做收银台完整工坊（主题库/图片素材编辑器）；首期仅应用级「品牌外观」字段（展示名/Logo/主题色）。
- 不在本 change 做备份恢复 UI（随 Hive PG 备份与 `AUTH_SECRET` 保管 runbook；`pay:admin` 不包含备份操作）。
- 不把价格/套餐写进 schema：只做金额与计量。
