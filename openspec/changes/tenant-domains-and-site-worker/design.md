# Design: tenant-domains-and-site-worker

## 0. 结论与边界

一条纵线：**账号（主/子）→ 能力（直接/继承）→ 域名（注册/冷却/释放）→ 网关路由（site-worker）**。
四个环节都以数据库事实为准，跨服务同步失败一律 fail-closed（不让「域名显示已释放、网关还在转发」
这种安全中间态长期存在）。

- 规则单源：`packages/shared`（username、service slug、host 解析、服务签名）。
- 状态单源：hive PG 的 `"user"` / `account_capabilities` / `user_domains`；site-worker PG 的
  `site_routes` 是**派生态**（由 hive 同步驱动，可重建）。
- 价格永不入 schema：本 change 所有新表/事件不含金额、套餐、租户收费字段。

## 1. 域名体系与规则（与 username 同源）

### 1.1 形态

```
https://<service>-<username>.site.fde2e.com[/path...]
```

- `username`：沿用 `accounts-registration` 的 `^[a-z0-9]{3,30}$`、小写归一、保留字黑名单、
  创建后不可改。语义不变，规则实现迁到 `packages/shared` 并由 hive `auth/username.ts` 再导出，
  site-worker 直接消费同一份。
- `service`（服务 slug）：`^[a-z][a-z0-9]{1,19}$` 且必须在**白名单**内。
  本期白名单：`app / web / docs / portal / console / chat / blog / shop / status`。
  白名单是代码常量（shared），新增服务走代码评审，不做用户可配——服务名是产品面命名，
  不能让租户自由创造。
- 完整 host label：`<service>-<username>`，总长 ≤63（DNS 标签），且不得命中
  `RESERVED_HOST_LABELS`（`www / api / admin / auth / site / hive / mail / ns / …`，
  与 username 保留字同源维护）。因为 username 已拒绝保留字，绝大多数冲突已被挡住；
  host 级保留主要用于未来 service 扩白名单时的兜底。
- 域名只在 `site.fde2e.com` 下分配；`site.fde2e.com` 本身与其它子域不在此体系。

### 1.2 申请对象

任意已登录（且已过首登强改密门）的账号都可以为自己的 username 申请域名；主账号与子账号
一视同仁。域名归属 `user_id`；**不允许**代他人申请（admin 也只能给自己申请；管理面可释放
任意域名）。子账号若要独立域名，用子账号自身 username 申请，天然得到
`<service>-<subUsername>`，不会与父账号冲突。

### 1.3 目标（target）

本期 `target_kind ∈ {channel, upstream}`，两者都要求 `target` 是绝对 `http(s)://` URL：

- `upstream`：直连上游地址（例如本机/内网服务）。
- `channel`：预留的逻辑通道语义；当前 site-worker 对两种 kind 使用相同的 HTTP 代理行为，
  区别只在注册表记录与后续 tunnel 接入的演进位（tunnel 接入后 channel 会解析为隧道站点）。

校验：URL 可解析、协议 http/https、有 host、无 userinfo、无 fragment、长度 ≤500；
拒绝明显的内网元数据地址（`169.254.169.254`、`metadata.google.internal`）与空 host。
（生产上是否允许私网目标由部署网络边界决定，本 change 不把私网目标一刀切禁掉——自托管场景
本来就要代理内网服务。）

### 1.4 唯一性与冷却（防抢注）

- **active 唯一**：`user_domains` 上 `fqdn` 的部分唯一索引 `WHERE status='active'`，
  保证同一时刻全库只有一个 active 域名；同一用户同一 service 也只有一个 active。
- **历史保留**：release 后行保留（status='released'、released_at、released_by），
  便于审计与对账。
- **冷却期**：同一 fqdn 最近一次 released_at 之后 `DOMAIN_COOLDOWN_DAYS`（默认 30 天）
  内，任何人（含原主）再次申请都拒绝，返回 `409 E_DOMAIN_COOLDOWN` ＋ `{availableAt}`。
  冷却期防「释放→他人秒抢」与「恶意占名再释放」的骚扰；到期后可重新申请（同一个 fqdn
  允许新历史行，active 唯一索引保证不并存）。
- 解释「全库唯一 fqdn」：**active 集合内全库唯一**；历史 released 行不参与唯一约束，
  否则冷却与回收都失去意义。该语义写进 spec 与迁移注释。

## 2. 数据库（hive：`0003_tenant_domains.sql`）

```sql
CREATE TABLE user_domains (
  id          uuid PRIMARY KEY DEFAULT gen_random_uuid(),
  user_id     text NOT NULL,                         -- 归属账号（"user".id）
  service_slug text NOT NULL,                        -- 白名单内的服务名
  fqdn        text NOT NULL,                         -- <service>-<username>.site.fde2e.com
  target_kind text NOT NULL CHECK (target_kind IN ('channel','upstream')),
  target      text NOT NULL,                         -- http(s)://...
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active','released')),
  created_by  text,                                  -- 操作者 user.id（自申请即本人）
  created_at  timestamptz NOT NULL DEFAULT now(),
  released_at timestamptz,
  released_by text,
  CHECK (status <> 'released' OR released_at IS NOT NULL)
);

CREATE UNIQUE INDEX user_domains_active_fqdn_uq ON user_domains (fqdn) WHERE status = 'active';
CREATE UNIQUE INDEX user_domains_active_service_uq ON user_domains (user_id, service_slug) WHERE status = 'active';
CREATE INDEX user_domains_user_idx ON user_domains (user_id, created_at DESC);
CREATE INDEX user_domains_released_idx ON user_domains (fqdn, released_at DESC) WHERE status = 'released';
```

- 不加价格/套餐/租户计费列（永久纪律）。
- 行内不存冷却期截止时间：冷却由 `released_at + config.domainCooldownDays` 推导，
  改配置对所有历史一致生效。
- 与引擎 `user` 表不建外键：与既有域表（`invite_redemptions` 等）一致，删号补偿显式清理
  （`compensateFailedRegistration` 增删 `user_domains`）。

### 2.1 配置（环境变量，非 schema）

| 变量 | 默认 | 说明 |
|---|---|---|
| `SUB_ACCOUNT_LIMIT` | 5 | 每个父账号可拥有的子账号上限（1–100） |
| `DOMAIN_COOLDOWN_DAYS` | 30 | 释放后同 fqdn 冷却天数（0–365） |
| `SERVICE_SECRET` | 无 | hive ↔ site-worker 共享 HMAC 密钥（≥32 字符；缺失则域名同步 503） |
| `SITE_WORKER_BASE_URL` | `http://127.0.0.1:15440` | site-worker 内网地址 |
| `SITE_WORKER_TIMEOUT_MS` | 5000 | 服务调用超时 |
| `SITE_DOMAIN`（site-worker） | `site.fde2e.com` | 网关根域 |

上限与冷却走部署配置而非管理面：它们是**部署安全参数**，不应被租户管理员随手改动；
将来若要产品化配置，另立 change 迁移到 settings（settings 已有先例）。

## 3. API 契约（hive）

### 3.1 子账号

`POST /api/accounts/sub`（登录＋过强改密门）

```json
{ "username": "zhangsan", "displayName": "张三", "password": "可选", "parentAccountId": "可选" }
```

- 权限：admin 可指定任意父账号（父必须存在且 `kind='personal'`）；非 admin 只能给自己开
  （`parentAccountId` 必须缺省或等于自己），且自己必须是 `kind='personal'`。
  子账号不能开子账号（不嵌套）；非 admin 给他人开 → 403。
- 配额：在父账号行锁下 count（`pg_advisory_xact_lock(hashtext(parentId))` 专用连接，
  严格不超限），达到上限 → 409 `E_SUB_ACCOUNT_LIMIT` ＋ `{limit}`。
- 建号：与内部开号同路径（`registrationContext(mode='internal', kind='sub', parentAccountId)`）
  → 系统生成 16 字符初始密码（若未提供）→ `mustChangePassword=true`、72h 有效期、
  `createdVia='internal'`、`createdBy=操作者`。明文初始密码只随响应返回一次。
- 审计：`account.sub.create`（`meta.parentAccountId/operatorId/generated`）。
- 失败补偿：建号后审计失败 → 撤销账号（复用 fail-closed 补偿；同时清 `user_domains`、
  `account_capabilities` 孤儿行）。
- `GET /api/accounts/sub?page=&pageSize=&search=&parentAccountId=`：
  admin 可看全部/按父过滤；主账号只看自己的孩子；子账号 → 403。响应含
  `{total,page,pageSize,limit,items:[AccountDto+{parentUsername}]}`。
- 响应 DTO 复用 `toAccountDto`（含 `kind/parentAccountId`），子账号页可直接展示。

### 3.2 域名

`GET /api/domains/options`（登录）：`{siteDomain, serviceSlugs, targetKinds, cooldownDays,
usernamePattern, example}`——UI 的选项与预览单源，不硬编码在前端。

`POST /api/domains`（登录；限流 `domainApplyPerIp` 10 次/小时/IP）

```json
{ "serviceSlug": "app", "targetKind": "upstream", "target": "http://127.0.0.1:8080" }
```

流程：校验 service slug（白名单）→ 取会话账号 username → 构造 fqdn → host 保留字/长度校验 →
target 校验 → active 冲突检查（409 `E_DOMAIN_CONFLICT`）→ 冷却检查（409 `E_DOMAIN_COOLDOWN`
＋`availableAt`）→ 服务同步（site-worker `POST /api/routes`）→ 写 `domain.apply` 审计 → 返回 DTO。

失败语义：
- 同步失败（无 `SERVICE_SECRET`/超时/5xx/冲突）→ 撤销刚插入的 domain 行 → 503
  `E_UNAVAILABLE`（不留下「hive 有域名、网关没路由」的假注册）。
- 审计失败 → 反向吊销已建 route，撤销 domain 行 → 500（fail-closed，与注册路径同哲学）。
- `domain.reject` 审计：所有拒绝分支（白名单/格式/冲突/冷却/目标/保留字）尽力写审计
  （`meta.reason`），审计自身故障只记 stderr，不把 4xx 变成 5xx。

`GET /api/domains?page=&pageSize=&status=&all=&userId=`
- 普通账号：只返回自己的域名；admin 可 `all=true` 看全库（域名管理页用），可 `userId=` 过滤。
- 用户名列随行（admin 视图）；`released` 行附 `cooldownUntil`。

`POST /api/domains/:id/release`
- 权限：拥有者或 admin；非 owner 非 admin → 403 `E_FORBIDDEN`。
- 已 released → 409 `E_CONFLICT`。
- 顺序：调 site-worker 吊销 route → 更新 DB（status/released_at/released_by）→ 写
  `domain.release` 审计。DB 更新或审计失败 → 尽力重建 route、状态回滚 active → 5xx。
- 释放后冷却按 §1.4。

### 3.3 能力分配（can(x) 语义）

- 直接分配（own）继续存 `account_capabilities`；来源 `manual/invite/plan` 不变。
- **有效能力**：
  - 主账号：= 自身生效能力。
  - 子账号：= 父账号生效能力 ∪ 自身生效能力；同名 capability 以子账号自身行为准
    （自身行存在且未过期即覆盖父行；自身行过期则不覆盖，父行继续生效）。父账号失效
    （封禁/删除）时，仅继承能力不再可用（查询时父行不存在即无继承）。
- `GET /api/auth/me` 的 `capabilities` 返回**有效能力**，每项带
  `{capability, source, grantedAt, expiresAt, inheritedFromParent, inheritedFromUserId}`；
  普通账号 `inheritedFromParent=false`（向后兼容）。
- `GET /api/admin/accounts/:id/capabilities`：
  `{items: 直接分配（全量含过期）, effective: 有效能力, parentAccountId, inheritedFromParent}`。
- `PUT /api/admin/accounts/:id/capabilities`：整套替换（幂等）
  `{grants:[{capability, expiresAt?}]}`——删除未列出的 own 行、新增/更新列出的行（source=manual、
  granted_by=操作者）；caps 上限 100，重复 capability 400。逐项 diff 写 `capability.grant/revoke`
  审计（不新增价格字段）。POST/DELETE 旧接口保留（增量操作）。
- 该设计让前端可以统一用 `can(cap)`＝`effective.some(c => c.capability === cap && 未过期)`，
  不再关心「自己是主号还是子号」。

## 4. 服务互联（HMAC 服务令牌）

### 4.1 签名算法（shared 单源）

```
bodyHash = sha256(rawBodyBytes) 的 hex（GET/DELETE 空 body 用空串哈希）
signing   = "v1\n" + METHOD + "\n" + PATH_WITH_QUERY + "\n" + timestampMs + "\n" + bodyHash
signature = HMAC-SHA256(SERVICE_SECRET, signing) 的 hex
headers   = x-hive-ts: <timestampMs>, x-hive-sign: <signature>
```

- `PATH_WITH_QUERY`：请求路径＋查询串（`/api/routes?status=active`），防参数篡改。
- 时间窗：服务端允许 ±300s（shared 常量），拒绝过期/未来时间；先校验时间窗再算 HMAC
  （早退省算力），HMAC 用 `timingSafeEqual` 常量时间比较。
- 签名头不带版本号字段，版本前缀在 signing 串内（将来轮换可加 `v2`）。
- 密钥只存部署环境（`SERVICE_SECRET`），不入库、不入仓库、不落日志。

### 4.2 hive 侧客户端

`createSiteWorkerClient(config)`：`upsertRoute` → `POST /api/routes`；
`revokeRoute` → `DELETE /api/routes/<encoded host>`；
`listRoutes` → `GET /api/routes`（对账用）。
- 每次请求现签，不缓存签名；`AbortSignal.timeout(config.siteWorkerTimeoutMs)`。
- 无 `SERVICE_SECRET` → 抛 `ServiceNotConfiguredError`，域名 API 映射 503。
- 客户端接口注入 `AppDeps`（`siteWorker`），测试可替换为 fake，不触网。

## 5. site.worker

### 5.1 进程与端口

- 新 workspace 包 `@fde2e-hive/site-worker`；Node 24 原生 type stripping，无构建步骤。
- 默认 `127.0.0.1:15440`（避开 15433/15434 与主仓隧道段）；生产由 OpenResty 443 反代。
- `GET /healthz` → `{ok:true}`；启动时打印配置告警（缺 `SERVICE_SECRET` 时管理 API 不可用）。

### 5.2 路由表（site-worker 自己的 PG）

`apps/site-worker/db/migrations/0001_site_routes.sql`：

```sql
CREATE TABLE site_routes (
  host        text PRIMARY KEY,                      -- 规范化小写 fqdn
  target_kind text NOT NULL CHECK (target_kind IN ('channel','upstream')),
  target      text NOT NULL,
  status      text NOT NULL DEFAULT 'active' CHECK (status IN ('active','revoked')),
  version     bigint NOT NULL DEFAULT 1,             -- 每次内容变更 +1（网关回传版本）
  domain_id   uuid,                                  -- hive user_domains.id（不建跨库外键）
  created_at  timestamptz NOT NULL DEFAULT now(),
  updated_at  timestamptz NOT NULL DEFAULT now(),
  revoked_at  timestamptz
);
CREATE INDEX site_routes_status_idx ON site_routes (status, updated_at DESC);
CREATE INDEX site_routes_domain_idx ON site_routes (domain_id);

CREATE TABLE site_route_events (                     -- 路由管理审计（append-only）
  id         bigint GENERATED ALWAYS AS IDENTITY PRIMARY KEY,
  host       text,
  type       text NOT NULL,                          -- route.create|route.update|route.revoke|route.conflict
  meta       jsonb NOT NULL DEFAULT '{}',
  ip         inet,
  created_at timestamptz NOT NULL DEFAULT now()
);
```

迁移 runner 使用 `site_schema_migrations` 表名，避免与 hive 共享同一 PG 时和
`schema_migrations` 相撞；site-worker 也支持独立数据库。

### 5.3 管理 API（全部要求服务签名）

- `POST /api/routes`：body `{host, targetKind, target, domainId?, replace?}`。
  - host 规范化（小写、去端口、去尾点）且必须是合法 `<service>-<username>.site.fde2e.com`。
  - 幂等：同 host 同 targetKind/target/domainId → 200，version 不变；
    同 host 内容变化 → 更新并 version+1；同 host 已有 active 且 `domain_id` 不同 →
    409 `E_ROUTE_CONFLICT`（除非 `replace:true`，仅供运维手工接管）。
  - 新 host → 201；revoked 行重新接活 → 200、version+1。
  - 审计 `site_route_events`。
- `GET /api/routes?status=&host=&domainId=&limit=&offset=`：对账/运维清单（含版本与时间）。
- `DELETE /api/routes/:host`：置 revoked、version+1、revoked_at=now；不存在也 200
  （幂等）；审计 `route.revoke`。
- 鉴权失败统一 401 `E_UNAUTHENTICATED`（不泄露内部细节）；管理写操作限 body 32KB。

### 5.4 网关

- Host 解析：shared `parseSiteHost`；不匹配站点域 → 品牌化 404。
- 路由查找：`RouteStore` 内存缓存，每项 TTL `SITE_ROUTES_CACHE_TTL_MS`（默认 1000ms），
  负缓存同样 TTL；管理 API 写后按 host 失效缓存。**热更新语义：多实例下新变更最迟
  1 秒（TTL）生效；本实例写后立即生效。** 选择 TTL 轮询而非 LISTEN/NOTIFY：site-worker
  可能独立库、跨库通知不可用；轮询实现简单、语义可测，1s 对上线足够（后续要亚秒再换）。
- 代理：保留 method/path/query/body 流式转发；改写 `Host` 为目标 host，追加
  `X-Forwarded-For` / `X-Forwarded-Host` / `X-Forwarded-Proto`；
  删除 hop-by-hop 头（connection/keep-alive/proxy-*/te/trailer/upgrade/transfer-encoding）。
  30s 超时；上游不可达 502、超时 504（品牌化错误页）。
- 响应：原状态码＋过滤后的响应头＋流式 body；加 `x-site-route-version` 便于排障。
- 未注册/已吊销/非法 host/目标非法：品牌化 404 HTML（中文，自包含样式，亮暗自适应，
  无外部资源，不泄露内部路由信息）。
- 请求日志：每请求一行 JSON（requestId、host、method、path、status、durationMs、
  routeVersion、targetKind、ip），不记录 cookie/authorization/body。
- 审计：管理变更写 `site_route_events`；网关 404/502/504 写 `site_route_events`
  （`meta.reason`）best-effort（审计写失败不阻断请求，只 stderr）。
- WebSocket：本 change 不代理 Upgrade（返回 501 品牌页）；另立 change。

### 5.5 与 hive 的双向对账

- apply：hive 先建 domain（DB），再 upsert route；失败回滚 domain（§3.2）。
- release：hive 先 revoke route，再标记 released；失败回滚（§3.2）。
- 人工对账：`GET /api/routes`（site-worker）vs `GET /api/domains?all=true&status=active`
  （hive），按 fqdn/domainId 对比；本 change 提供两个接口与部署 README 的对账步骤，
  不引入后台 daemon 对账任务（避免双写复杂度；同步已是主路径）。

## 6. 前端（shadcn 官方一手件）

- 全部页面沿用既有官方底座件（Table/Card/Dialog/AlertDialog/Field/Select/InputGroup/Empty/
  Skeleton/Badge/Button），组合层只做业务接线；不新增手写组件。
- 路由：`/admin/domains`、`/admin/subaccounts` 懒加载；侧栏与面包屑加两项。
- 域名管理页状态：加载骨架 / 空态 / 列表（active+released）/ 申请对话框（含 fqdn 实时预览）/
  释放确认（显示冷却截止）/ 错误＋重试 / 390 横向滚动 sticky 操作列。
- 子账号页：列表（含父账号列、封禁状态）/ 开子账号对话框（admin 可选父账号）/
  一次性初始密码展示＋复制 / 配额提示 / 空态 / 错误。
- 功能分配页：新增「有效能力（can(x)）」卡片（继承来源 Badge）与「整套保存（PUT）」
  卡片（勾选＋自定义添加，保存时整套替换）；保留既有单项 grant/revoke。
- 截图：`tools/` 下 Playwright 脚本对 `vite preview`（构建产物）注入 mock API，
  14 个状态 × 390/1280 × 亮/暗，落 `.agents/reports/hive/tenant-domains/shots/`。

## 7. 部署资产（S6 执行）

- `deploy/site/nginx/site.fde2e.com.conf`：泛域 `server_name ~^.+\.site\.fde2e\.com$`，
  443 TLS（`*.site.fde2e.com` 证书），proxy_pass `http://127.0.0.1:15440`，
  `proxy_set_header Host $host`（网关据此路由）、XFF 追加、HTTP/1.1、超时与 body 上限。
- `deploy/site/certbot/README.md`：`*.site.fde2e.com` 与 `site.fde2e.com` 的 DNS-01
  签发/续期（境外 80/443 备案拦截约束下必须 DNS-01），DNS 记录说明
  （`*.site` A/CNAME 指向边缘；不配置通配 A 时逐条记录）。
- `deploy/site/docker-compose.site-worker.yml`：site-worker 容器（回环端口映射、
  `SERVICE_SECRET`/`DATABASE_URL`/`SITE_DOMAIN`、healthcheck、restart、资源上限）。
- `deploy/site/env.example`：变量清单（无真实密钥）。
- 根 `README.md`：开发端口表（15440）、site-worker 起法/迁移/测试、S6 部署步骤指针。

## 8. 安全与失败语义清单

- 域名/子账号 API 均要求会话＋强改密门；domain 申请限流；释放要求 owner/admin。
- HMAC：常量时间比较、时间窗、method/path/body 全覆盖；密钥不入库/日志。
- 同步 fail-closed＋补偿（apply 撤销行；release 回滚状态并重建 route）。
- 审计：domain.apply/release/reject、account.sub.create、capability.grant/revoke；
  拒绝原因可查；无价格字段。
- 网关不透传 hop-by-hop 头；Host 改写；404 不泄露路由存在性；请求日志脱敏。
- 冷却期防抢注；active 唯一索引防并发双注册（第二个 INSERT 触发唯一冲突 → 409）。
- 迁移 0003 只增表/索引，不改既有表；site-worker 迁移独立表名，可同库共存。

## 9. 决策记录

1. service slug 用**代码白名单**（shared 常量），不做租户自定义；新增服务走评审。
2. fqdn 唯一性＝active 部分唯一索引；历史 released 行保留，冷却期由 `released_at` 推导。
3. 冷却/子账号上限用部署环境变量（安全参数），不开放管理面随意改。
4. 子账号建号复用引擎 signUpEmail＋registrationContext（非 admin 主账号也能开），
   不依赖引擎 admin 插件的权限门；父账号行锁严格保配额。
5. 能力继承「父 ∪ 子，子同名覆盖」；`/api/auth/me` 返回有效能力，前端统一 `can(x)`。
6. site-worker 路由表独立迁移/独立库可选；同库时用 `site_schema_migrations` 隔离。
7. 热更新=1s TTL 轮询（多实例最迟 1s，本实例写后即生效），不用 LISTEN/NOTIFY。
8. channel 本期与 upstream 同为 http 代理；tunnel 接入另立。
9. 同步失败一律补偿回滚，不留半状态；人工对账用两个列表接口。
10. 不实现 WS 代理、DNS 自动签发、域名交易与价格（Non-Goals）。
