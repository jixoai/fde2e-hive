# Tasks: feat-hive-pay

## 0. 仓与依赖

- [x] 0.1 核对 `jixoai/pay-kit` 已有骨架（main `9dd53e8`）与 `feat/atomic-kit` 分支（K1–K8 + 文档/CICD）；
      复核后合并到 main；确认 README/AGENTS/docs 不含任何内部项目信息、CI 绿
- [x] 0.2 Hive 引用 kit：`server/go.mod` 定稿 `require github.com/jixoai/pay-kit vX.Y.Z`（public 仓固定
      tag；本地开发可用 `replace` 指向同机 checkout，**不提交 replace 行到 main**）；构建镜像/CI 无需
      私有凭据；`server/README.md` 记录升级流程；验收：`cd server && go build ./...` 含 kit 依赖

## K. pay-kit 原子套件（仓 `jixoai/pay-kit`，不含业务聚合）

> 文件范围：`jixoai/pay-kit` 全部；验收命令：`go vet ./... && go test -race ./...`（仓根）+ 边界门禁；
> 证据：各包 `*_test.go` + `docs/vectors/` + `.github/workflows/*`；依赖：0.1。

- [x] K1 `sign/`：原生 API 请求签名/验签（`PERPAY-HMAC-SHA256` v1）；冻结向量含 PerPay api 向量
- [x] K2 `webhook/`：通知签名（`perpay:webhook:v1`）、ACK 契约、事件解析；冻结向量含 webhook 向量
- [x] K3 `epay/`：易支付 V1 MD5 / V2 RSA-SHA256 解析/签名/验签、白名单、金额元↔分、V2 时间窗校验（±300s；重放状态由装配层保存）
- [x] K4 `amount/`：整数分校验、尾数槽位候选/冷却、fixed/random/weighted 渠道选择纯函数
- [x] K5 `qr/`：payload 校验（可信 scheme 白名单）与确定性 SVG（转义、无外部资源）
- [x] K6 `channel/`：适配器契约 + `StaticQRReconciler`/`MerchantTradeGateway` 类型 + Registry（code 校验）
- [x] K7 `ledger/`：整数分复式记账原语（借贷平衡、幂等键、金额格式化）
- [x] K8 `testkit/`：`Vectors()` 冻结向量加载与一致性辅助（Hive 亦引用）
- [x] K9 公开仓库治理与 CICD：README/AGENTS/docs 干净（零内部项目信息）；CONTRIBUTING、
      CODE_OF_CONDUCT、SECURITY、CHANGELOG；`.github/workflows/ci.yml`（ubuntu/macos/windows：
      gofmt、go vet、`go test -race`、`go mod tidy` 漂移门）、`codeql.yml`、`release.yml`（tag 前测）、
      `dependabot.yml`、PR/issue 模板；AST 边界门禁测试

## P. Hive 装配层：数据模型与协议网关

> 文件范围：`server/db/migrations/0047_pay.sql`、`server/internal/pay/**`、`server/internal/config/config.go`、
> `server/internal/paygateway/**`、`server/internal/httpapi/pay*.go`、`server/internal/endpointcrypto`
> （`DerivePayKey`）、`server/cmd/hive/main.go`（`serve pay` 子命令）、`deploy/hive/**`、
> `scripts/hive-env-check`；验收：`cd server && TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_test_pay go test ./... -count=1 && go run ./cmd/hive spec check`；
> 依赖：0.2、K1–K8。

- [x] P1 迁移 `0047_pay.sql`（rebase 到 main #27 后由 0040 改号 0047，后续 0048；先确认 origin/main 最高迁移号）：`pay_channels`/`pay_apps`/
      `pay_app_channels`/`pay_app_assignments`/`pay_orders`/`pay_payment_slots`/`pay_channel_entries`/
      `pay_events`/`pay_webhook_signing_keys`/`pay_webhook_deliveries`/`pay_reconciliations`/
      `pay_api_nonces`/`pay_jobs`/`pay_scheduler_leases`（PK/FK/UNIQUE/CHECK/部分唯一索引完整；`checkout_token_hash`、`request_fingerprint`、扫描健康列）；
      能力目录 `pay` 组（sort_order 17，main #27 chat 组占 16，`pay:secrets`/`pay:admin` danger，`ON CONFLICT DO UPDATE`）；
      `+goose Down` 先清 `capability_grants`/`invite_registrations.grant_slugs` 再删定义
- [x] P2 `server/internal/pay` 领域服务：渠道/应用/归属/订单/槽位/流水入库/自动匹配/人工认款/撤销/争议/
      通知 outbox/投递/审计事件/加密存储（`DerivePayKey` + AES-256-GCM）；raw pgx SQL（不走 sqlc，
      同 `sms/store.go` 先例）；测试对齐 `requireDatabase`（显式 `TEST_DATABASE_URL`，不自动建库）
- [x] P3 `server/internal/paygateway` + `hive serve pay`：独立 chi 最小栈 + 限流 + 原生 API v1 + 易支付
      V1/V2 + 公开收银台（SSR + 状态/QR/素材）+ 回调出站；`/healthz` + `/readyz`；不注册控制面与
      `/admin`；主 `NewHandler` 不挂网关；负例测试（双向 404）；`ValidateForServePay`（`AUTH_SECRET`+`DATABASE_URL`，
      `HIVE_PAY_PORT` 默认 8810，`HIVE_PAY_PUBLIC_URL` 非 dev 必须 https）
- [x] P4 渠道适配器 `static_qr_alipay`：支付宝 V3 `accountlog.query` 客户端（签名/运输/分页/错误分类）+
      连通性测试；凭据密文存储；`alipay_merchant` 创建返回 422 未实现
- [x] P5 控制面 API `/api/pay/*` + CLI：应用/渠道/绑定/分配/订单/对账/通知/系统；能力门 + 归属/角色 +
      originGuard + 审计 fail-closed；`auth.go` `/me` 派生；`security.go` scope 白名单（仅全局五项，不含 `pay.app:*`）+ 测试；
      `apierr`/`humanize` 新码与中文标签；`cli_operations.go` 投影 + `cli/internal/cmd/pay*.go` +
      `operations_generated.go` + CLI README；`hive spec emit` 重生成 `server/api/openapi.json`；
      `hive spec lint-cli` + CLI `gen --check` 过
- [x] P6 后台调度：租约（`pay_scheduler_leases` 续租/抢占）、查账（指数退避/长冷却）、自动匹配、
      通知投递（退避/最大 8 次/4xx 终止/补发上限）、`pay_jobs` 手动查账、槽位过期释放、nonce 清理；
      状态全在 PG，重启重建
- [x] P7 部署（配置/脚本侧）：`Dockerfile.go`/`deploy-go.sh` 内嵌 Dockerfile `EXPOSE 8810`；`docker-compose.go.yml`
      增 `pay` service（depends_on pg、default 网络、mem_limit 64m 初值 + `GOMEMLIMIT=32MiB`、
      healthcheck）；`deploy/hive/nginx/pay.fde2e.com.conf` + `alpha-pay.fde2e.com.conf`（白名单 +
      `location / { return 404; }`，`/admin`、`/api/admin`、控制面 404）；`deploy-go.sh` tar/install/reload
      两 vhost；`env.example` 增 `HIVE_PAY_*` 段；`scripts/hive-env-check` 可选键（配置/脚本/主仓 `.agents/docs/PORT.md` 8810 登记已完成；待运维：alpha-pay 预交付部署验收后切 `pay.fde2e.com`）

## W. Hive Web：`/pay` 页面

> 文件范围：`apps/web/src/routes/pay/**`、`components/blocks/nav-items.ts`、`router.tsx`、
> `lib/capability-catalog.ts`、`lib/capability-labels.ts`、`lib/pay-*.ts` 及对应测试；
> 验收：`pnpm --filter @fde2e-hive/web typecheck && pnpm --filter @fde2e-hive/web test`；
> 依赖：W1 仅依赖 P1 模型定稿；实现依赖 P5。

- [x] W1 信息架构与五态（参考 PerPay 既有 UI/UX + fde2e-frontend-standards + design skill：总览/应用/渠道/订单/对账/通知/系统；视觉沿
      solid-glass + shadcn base-nova 令牌；参考稿未逐页跑 OpenDesign 评审）
- [x] W2 应用目录登记（merge main #27）：`0047_pay.sql` 插入 `applications` 行 `pay`（module、/pay、
      public_on、both、allowed=pay:read/operate/reconcile/secrets）；`requirePayEntry`/SSE 复核 `enforceAppGate("pay")`；
      `app-entry.ts` accounts 映射 `/pay`；停用门测试
- [x] W2 导航与路由（merge main #27 后双入口）：hive 管理端「应用」组与 accounts 用户端导航各加 `/pay` 交易
      （`capabilityAny: ["pay:read","pay.app:*"]`，NavItem 扩展 capabilityAny + `can` 前缀通配）；两套子路由
      各注册 `/pay/*` 懒加载 PayApp；动态详情页 `ROUTE_META` + `:param` 模板匹配；移动卡片化；`nav-items.test.ts`
- [x] W3 能力目录同步：`capability-catalog.ts`（+1 组 `pay`、+5 项，sort_order 17，`pay:read/operate/reconcile`
      risk=read/write/write、`pay:secrets`/`pay:admin` danger）、`capability-labels.ts`、`capability-catalog.test.ts`
      （数量 36→41、14→15、风险分布、admin.slugs/预设/effective 断言）、`permission-presets.ts` 与测试
- [x] W4 应用与渠道页：列表/详情/密钥按需查看（60s 清除）/轮换/渠道绑定/分配/品牌外观；渠道配置/
      收款码上传/连通性测试/状态
- [x] W5 订单/流水/对账页：筛选分页、详情抽屉/直链、人工认款/撤销/争议、CSV、金额三栏与来源标注
- [x] W6 通知与系统页：投递/重试/补发；状态/手动查账/任务/审计入口；五态
      （C 轴复核后已补：分配角色门、表格外壳/骨架同形/移动审计卡片、≥44px 触控、SSE `/api/pay/events/stream` + 15s 兜底轮询、文案清理；
      1440/390/1024 与明暗截图证据由 C 轴复核生成保存在 /tmp/hive-pay-review-C/screens（不入分支））

## V. 验证

- [x] V1 kit：`go vet ./...`、`go test -race ./...`、边界门禁、PowerShell/AST 门禁；GitHub CI 绿
- [x] V2 Hive：`gofmt`、`go vet`、`TEST_DATABASE_URL=... go test ./... -count=1`、`hive spec check`、
      `hive spec lint-cli`、CLI `gen --check`、迁移 up→down→up、构建镜像含 kit 依赖
- [x] V3 端到端：全链由 Go 集成测试覆盖（`pay` 域建渠道→建应用→分配→下单→尾数槽位→流水匹配→
      认款/撤销→通知签名投递；`paygateway` 原生 API/易支付/收银台/SSR；`httpapi` 控制面含 SSE 与
      `Server.Shutdown` 止流）；浏览器 5 态截图由 C 轴复核生成（`/tmp/hive-pay-review-C/screens-198/` 56 张，
      不入分支）；独立双进程真机冒烟随 V5 部署演练
- [x] V4 安全负例：越权（owner/分配/角色/`pay:secrets`、只读 owner 写 403、机器凭据密钥明文 403、
      自助 PAT pay:admin 403）、nonce 重放、时间窗、Webhook 伪造/篡改/撤销后重发、槽位并发、SSRF 目标拒绝、
      路由隔离双向 404（主 API 无网关路由；pay 网关无控制面/`/admin`）、vhost 白名单外 404
      （A 轴红队 + `httpapi`/`paygateway` 测试）
- [x] V5 部署演练（2026-12-30）：alpha-pay.fde2e.com 预交付验收（白名单协议面真实网关响应、控制面/`/admin` 404、account/hive/legacy smoke 全绿）→ 切 pay.fde2e.com（服务器人工安装 vhost，`HIVE_PAY_PUBLIC_URL` 切正式域，pay 容器重启日志 `public_url=https://pay.fde2e.com`）→ 清理 alpha vhost（`alpha-pay.fde2e.com` 现 404）；镜像 `go-202612301628`，本次部署应用 migrations 0040–0049（其中 pay 为 0047–0048；0049 为 domains 范围授权），`fde2e-hive-pay` healthy（127.0.0.1:8810，mem 64m），pay.fde2e.com `/healthz` `/readyz` 200、`/` `/api/pay/apps` `/admin` 404
- [x] V6 change 归档与 issue 收口；pay-kit 先合并推送（main 117d392 / tag v0.1.0）、Hive 依赖版本固定
      `github.com/jixoai/pay-kit v0.1.0`；主仓 fde2e-hive-v0 指针随归档批更新

## 审查门禁（三轴，独立子代理）

- [x] A 安全红队：越权/密钥泄露/验签绕过/重放/回调伪造/SSRF/路由隔离 — 多轮；最终 head 1029c83
      **MERGE（P0=0，P1=0）**。d3fe8e8 轮曾判 NO-MERGE（P1-1 浏览器写路由能力门、P1-2 机器凭据读密钥明文），
      已在 102b45a/1029c83 修复并附回归测试（`TestPayBrowserWriteRequiresOperateScope`、
      `TestPayMachineTokenCannotViewSecretPlaintext`、`TestPayOrdersCSVNeutralizesFormulas`、
      `TestPayUppercaseUUIDPathSecretRotateView`）
- [x] B 功能与链路红队：全链每步可观察、状态一致、重启恢复、调度租约 — 0b54a96 MERGE；1029c83
      **MERGE（P0=0，P1=0）**；其 P2（空闲匹配通知、对账队列渠道范围、文档口径）在 b65dd85 及后续清零
- [x] C 视觉与设备红队：`/pay` 各页 375/390/1024/1440 明暗截图、五态、控件、对比度 — 19806db
      **MERGE/PASS**；1029c83 维持 **MERGE/PASS**（改名仅文案，无布局改动）

## 归档记录

- 合并提交：`f5274505`（PR #28，rebase/squash 到 main `0f52637` #29 之上）。
- 复核：A/B/C 三轴独立子代理在最终 head `1029c83` 均 MERGE；遗留非阻断项：旧 pre-rebase pay 开发库
  需重建（Alpha 零兼容）、系统路径（查账流水写入/投递状态/调度扫描）审计覆盖可继续补齐、
  `payAppSecretRotate` 的自助 PAT 策略待 Owner 确认、`alpha-pay` 部署演练见 V5。
