# Tasks: tenant-domains-and-site-worker

> 工作流：COMPACT-WORKFLOW + RemixCode（子代理推进、子代理交叉复核；本项目禁用 Codex）。
> UI 一律 shadcn 官方 registry 一手件；价格永不入 schema；一切产出走 openspec 验收。

## T1 · 共享规则包与迁移

- [x] **T1.1 `packages/shared`**：username 规则/保留字（从 `apps/api/src/auth/username.ts`
  平移到 shared，API 侧再导出保持调用点不变）、service slug 白名单、host 构造/解析、
  保留 host label、目标校验常量。
  - 验收：api/site-worker 均从同一包导入；host 解析正反例单测绿。
- [x] **T1.2 迁移 0003**：`db/migrations/0003_tenant_domains.sql`（`user_domains`＋
  active 唯一索引＋冷却查询索引）；`resetTestDatabase` 纳入新表；补偿清理覆盖新表。
  - 验收：空库迁移 0001→0003 成功、重跑幂等；`hive_test_site` 全量测试可跑。

## T2 · hive 后端：子账号

- [x] **T2.1 `POST /api/accounts/sub`**：admin/主账号权限矩阵、父账号校验（personal、
  存在）、`SUB_ACCOUNT_LIMIT` 严格配额（父行锁）、一次性初始密码＋强改密、审计
  `account.sub.create`、失败补偿。
- [x] **T2.2 `GET /api/accounts/sub`**：分页/搜索/父过滤、admin 全量、主账号自己的孩子、
  子账号 403；响应含 `parentUsername` 与 `limit`。
  - 验收：集成测试覆盖成功/越权/上限/子账号再开子账号/撞名/列表权限。

## T3 · hive 后端：域名注册表

- [x] **T3.1 域层**：`domain/domains.ts`（插入/查询/释放/冷却查询/sync 补偿）；
  service slug 白名单与 username 规则共用 shared。
- [x] **T3.2 API**：`GET /api/domains/options`、`POST /api/domains`、
  `GET /api/domains`（own/admin all）、`POST /api/domains/:id/release`；
  限流 `domainApplyPerIp`；`E_DOMAIN_CONFLICT`/`E_DOMAIN_COOLDOWN` 错误码与 `availableAt`。
- [x] **T3.3 审计**：`domain.apply`/`domain.release`/`domain.reject`（reason 元数据；
  无价格字段）；申请/释放同步失败补偿（fail-closed）。
  - 验收：集成测试覆盖 apply 成功、重复冲突、冷却、非法 slug/target、非 owner 释放、
  sync 失败回滚、审计落行。

## T4 · hive 后端：服务令牌与能力完善

- [x] **T4.1 HMAC 服务令牌**：shared `service-auth`（sign/verify、时间窗、常量时间比较）；
  hive `siteWorkerClient`（upsert/revoke/list＋超时）；`SERVICE_SECRET` 缺失映射 503。
- [x] **T4.2 能力**：`listEffectiveCapabilities`（父∪子、子覆盖）；`/api/auth/me` 返回
  有效能力＋`inheritedFromParent`；`GET/PUT /api/admin/accounts/:id/capabilities`
  （PUT 整套替换、diff 审计）；旧 POST/DELETE 保留。
  - 验收：客户端签名单测（篡改 method/path/body/过期 ts 全拒）；继承/覆盖/过期/
  PUT 幂等集成测试。

## T5 · site.worker 服务

- [x] **T5.1 包与迁移**：`apps/site-worker`（Hono/pg/zod，同 workspace）；独立迁移
  `0001_site_routes.sql`（`site_routes`＋`site_route_events`，`site_schema_migrations`）。
- [x] **T5.2 管理 API**：服务签名鉴权；`POST /api/routes`（幂等/冲突/version）、
  `GET /api/routes`、`DELETE /api/routes/:host`（幂等吊销）；写路由事件审计。
- [x] **T5.3 网关**：Host 解析（shared）、RouteStore 1s TTL 缓存（负缓存）、反向代理
  （方法/路径/查询/body 流、XFF/Host 改写、hop-by-hop 过滤、30s 超时）、品牌化 404/502/504、
  `/healthz`、结构化请求日志、缓存失效。
  - 验收：host 解析/注册/查找/404/鉴权/幂等/冲突/吊销/热更新/上游错误集成测试全绿。

## T6 · hive UI（shadcn 官方件）

- [x] **T6.1 域名管理页**：申请对话框（service 选项＋fqdn 预览）、列表（active/released＋
  冷却截止）、复制完整域名、释放确认、空/加载/错误态、390/1280 适配。
- [x] **T6.2 子账号页**：列表（父账号/状态）、开子账号（admin 可选父）、一次性密码展示、
  配额提示、空/加载/错误态。
- [x] **T6.3 功能分配页完善**：有效能力（can(x)）卡片＋继承 Badge＋整套保存（PUT）卡片。
- [x] **T6.4 导航**：侧栏/面包屑加「域名管理」「子账号」；账户中心/`me` 继承标识。

## T7 · 测试与绿门

- [x] **T7.1 hive 全量**：`TEST_DATABASE_URL=.../hive_test_site pnpm test`；
  原 78 项不回归；新增子账号/域名/能力/签名/同步测试。
- [x] **T7.2 site.worker 全量**：单测＋集成（独立库表）；`pnpm typecheck` 三包 0 错。
- [x] **T7.3 web build**：`pnpm --filter @fde2e-hive/web build` 成功；vitest 绿。
- [x] **T7.4 截图**：390/1280 × 亮/暗 × 全状态，落
  `.agents/reports/hive/tenant-domains/shots/`；无 UNCOVERED 新增页面。

## T8 · 部署资产与交付

- [x] **T8.1 `deploy/site/`**：OpenResty 泛域 vhost 模板、DNS-01 证书说明与 DNS 记录、
  site-worker compose 片段、env 模板（占位符，无真实密钥）。
- [x] **T8.2 文档**：根 README 增补 site-worker 起法/迁移/测试/端口与 S6 部署节；
  api `.env.example` 增补 `SERVICE_SECRET`/`SITE_WORKER_*`/`SUB_ACCOUNT_LIMIT`/
  `DOMAIN_COOLDOWN_DAYS`。
- [x] **T8.3 规格校验**：`openspec validate tenant-domains-and-site-worker --strict` 通过。

## 非目标提醒（防蔓延）

- DNS 自动签发、tunnel 自动接线、WebSocket 代理、域名交易/转让/价格、子账号审批流、
  计费套餐——均不在本 change（见 proposal Non-Goals）。
