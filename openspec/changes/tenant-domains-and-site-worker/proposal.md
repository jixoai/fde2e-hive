# Change: tenant-domains-and-site-worker

## Why

Owner 2026-11-09 指令：hive「域名与租户体系」一次做到底（S2）——**子账号、功能分配完善、
域名管理（`*.site.fde2e.com`）、site.worker 网关服务**。

`accounts-registration` 已把 username 规则（`^[a-z0-9]{3,30}$`＋保留字）定为域名体系准入约束，
并留下 `kind='sub'`／`parentAccountId`／`account_capabilities` 的 schema 与最小 grant API；
但当前没有：子账号的开通与配额、域名的申请/释放与冷却、能力继承语义、以及真正把
`<service>-<username>.site.fde2e.com` 送到用户服务的网关。Hive 作为「公司层」要把多个 Agent
与人的住处（域名）和身份（账号）统一管起来，否则企业只能自己维护 DNS/反代/租户映射——
这正是 Hive 要产品化掉的组织成本。

本 change 补齐这条纵线，并坚持既有产品纪律：**价格永不入 schema**（只做审计与计量事实）、
自托管与 fde2e 托管同构、一切 UI 用 shadcn 官方一手件。

## What Changes

- **hive 后端（`apps/api`）**
  - 子账号：`POST/GET /api/accounts/sub`（`kind='sub'`＋`parentAccountId`；命名规则与主账号
    完全一致；仅 admin 或主账号可开；每父账号上限可配）。子账号走一次性初始密码＋首登强改密，
    与内部开号一致。
  - 域名注册表：新表 `user_domains`（编号迁移 `0003_tenant_domains.sql`）＋
    `POST/GET /api/domains`、`POST /api/domains/:id/release`、`GET /api/domains/options`；
    服务 slug 白名单、username 规则、全库（active）唯一 fqdn、保留 host、释放冷却期防抢注。
  - 审计：新增 `domain.apply` / `domain.release` / `domain.reject` / `account.sub.create`
    （无价格字段）；拒绝原因写 `meta.reason`。
  - 能力分配完整化：`GET/PUT /api/admin/accounts/:id/capabilities`（PUT 为整套替换语义），
    返回「直接分配 / 有效能力（含父账号继承）」；子账号有效能力＝父账号生效能力 ∪ 自身能力
    （同名以子账号自身为准），`GET /api/auth/me` 回声有效能力并标注继承来源（`can(x)` 语义）。
  - 服务互联：hive → site-worker 的 **HMAC 服务令牌**（`SERVICE_SECRET`；`x-hive-ts` +
    `x-hive-sign`，签名含 method + path + body hash + 时间戳窗口）。
- **site.worker（新 `apps/site-worker`，Node 24 + TS + Hono，同 pnpm workspace）**
  - 网关：监听回环端口（默认 `15440`），按 Host 解析 `<service>-<username>.site.fde2e.com`，
    查 `site_routes` 注册表（host→target_kind/target/status/version），反向代理到
    `http://upstream` 形态目标；未注册/已吊销/非法 host 返回品牌化 404；`/healthz`；
    结构化请求日志＋路由事件审计；路由缓存秒级热更新（TTL 轮询，语义见 design）。
  - 管理 API：`POST/GET /api/routes`、`DELETE /api/routes/:host`（服务令牌鉴权、幂等、
    冲突检测、吊销）；hive 域名 apply/release 与 route 建立/吊销双向对账（fail-closed 补偿）。
  - 共享规则包 `packages/shared`：username 规则、service slug 白名单、host 解析/构造、
    服务签名算法——hive 与 site-worker 同源，杜绝两套规则漂移。
- **hive UI（`apps/web`）**：管理台新增「域名管理」「子账号」页，完善「功能分配」页
  （有效能力/继承标识/整套保存）；导航入口；全状态 × 390/1280 × 亮/暗截图。
- **部署资产（`deploy/site/`）**：`*.site.fde2e.com` 泛域 OpenResty vhost 模板＋
  `*.site.fde2e.com` DNS-01 证书说明＋site-worker compose 片段；README 增补 S6 部署节。

## Impact

- 仅本仓 `fde2e-hive-v0`：`apps/api`、`apps/web`、新增 `apps/site-worker` 与
  `packages/shared`、`db/migrations/0003_tenant_domains.sql`、`deploy/site/`。
- 不改其他仓、不改任何线上服务；DNS/证书/容器的实际执行归 S6（本 change 只交付可执行资产
  与步骤，不在本机碰生产 DNS）。
- 新依赖：无新增第三方运行时依赖（复用 hive 既有的 Hono/pg/zod 体系；site-worker 亦同）。
- 兼容性：既有 `/api/admin/accounts/:id/capabilities` POST/DELETE 保留；`/api/auth/me`
  的 `capabilities` 从「直接分配」升级为「有效能力」，普通账号结果不变。
- 数据：新增 `hive_test_site` 独立测试库；既有 `hive_test` 不受影响；迁移 0003 只新增表/索引。

## Non-Goals

- 不实现 DNS 自动写入（Route53/阿里云 DNS API）与证书自动签发；只给 DNS-01 步骤与 vhost
  模板（生产执行归 S6）。
- 不实现 tunnel 自动接线：本期 `target_kind='channel'` 也只消费 `http://` 目标（tunnel 接入
  另立 change）；不做 WebSocket 升级代理。
- 不做域名交易/转让/价格（价格永不入 schema）；不做子账号配额套餐与计费。
- 不做邮箱/手机/第三方认证、跨 worker SSO、auth.worker 抽取。
- 不实现「子账号域名需父账号审批」流程（本期父账号/管理员直接开通）。
