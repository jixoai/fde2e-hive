# Design: hive-account-domains

## 1. 仓库与部署形态

**一个仓库、同一 Go 后端、同一数据库，两个 Host 入口**：

- `accounts.fde2e.com`：用户端 + 统一账号中心（登录/注册/改密/我的账号/已授权应用/OIDC issuer）。
- `hive.fde2e.com`：内部管理端（员工管理/客户管理/应用/集成服务/系统治理）。
- 同一 nginx 边缘按 Host 路由到同一 API 进程；SPA 按 `window.location.host`（或构建期配置）选择入口壳层与路由表。
- 会话 cookie 使用 host-only（`Path=/`、`Secure`、`HttpOnly`、`SameSite=Lax`），MUST NOT 设 `Domain=.fde2e.com`；两个入口分别持有自己的会话，后端按 realm 与能力校验。

## 2. 账号主体模型（realm × actor_kind × account_kind × role）

| 轴 | 取值 | 语义 |
|---|---|---|
| realm | internal / external | 硬边界：入口、可授予能力、能否进管理端/工作邮箱 |
| actor_kind | human / agent | 法律/社会身份标记：human 有明确社会身份/联系方式，agent 默认无（AI 员工） |
| account_kind | personal / sub | 个人主账号 / 子账号（企业席位），保留 `parent_id` 能力继承 |
| role | admin / user | 仅 internal human 可为 admin；不等于能力模板 |
| org_id | uuid（可空） | 企业客户归属；子账号在企业主账号下 |

- 列模型定稿：现有 `accounts.kind` 拆为 `actor_kind ∈ ('human','agent')` 与 `account_kind ∈ ('personal','sub')`（Alpha 零兼容一次性迁移，不保留旧 `kind` 语义）；`parent_id` 保留，`sub` 必须挂 `parent_id`。
- `role=admin` 应用层与数据库约束共同保证仅 internal human（`CHECK (role <> 'admin' OR (realm = 'internal' AND actor_kind = 'human'))` 由迁移/触发器或应用事务保证）。
- 人类员工社会身份/联系方式字段：`accounts` 增加可选 `contact_name`、`contact_email`、`contact_phone` 之类字段（human 可由管理员填写，agent 默认为空）；可见性/脱敏按管理面与审计边界处理，不向外部泄露。
- 存量回填（迁移）：现有全部账号默认 `realm=internal`；`role=admin` 保持 internal human；现有 `kind=sub` → `account_kind=sub`；既有外部概念（created_via='open' 的账号若有）需在迁移前由 Owner 清单确认；存量 `capability_grants` 按新可授予范围审计，越界记录保留但运行时按 realm 裁剪并标记待清理。

## 3. 双入口路由与注册策略

- 路由按 Host 分流：`/api/*` 同一后端。**Host→路由→realm/能力矩阵**：
  - `accounts.fde2e.com`（用户端）：`/api/auth/*`（登录/注册/改密/找回）、`/api/me/*`、`/api/apps/*` 对外安全面（按应用发布状态与授权）、OIDC 协议端点（`/.well-known/*`、`/oauth/*`）。所有 realm 的人类账号可登录。外部客户只在此入口。
  - `hive.fde2e.com`（内部管理端）：`/api/admin/*`、资源管理面（tunnels/domains/webrtc/tokens/audit/mail 管理面）及内部应用集成 API；仅 internal 账号可达，管理端点仅 internal admin。
  - 普通 internal 员工使用 hive 管理端的非管理面（我的资产/隧道/WebRTC 等按能力授权）；external 客户访问 hive 返回 403/登录被拒。
- 注册策略拆两套：内部员工仅管理员代开 + 内部邀请（`invite_registrations` 增加 `realm`、`template_id`，内部邀请仅生成 internal）；外部客户独立 `open|invite|closed`，注册落 `realm=external`、默认套用「客户默认」权限模板。
- OIDC issuer 统一为 `https://accounts.fde2e.com`：`oidc_clients` 增加 `realm`（internal/external/any？）列并回填，内部业务 client（Echo 等）与外部应用 client 分开注册；授权时校验账号 realm 与 client 允许 realm；外部账号不得通过任何 client 获得 internal API 权限。Alpha 零兼容下旧 issuer `https://hive.fde2e.com` 一次性失效/迁移（`OIDC_ISSUER` 默认值切换、nginx 在 accounts 域暴露 `/.well-known/*` 与 `/oauth/*`、文档与 Echo 配置更新），不长期保留双 issuer。

## 3.1 注册/找回/邮箱身份的外部策略

- external 账号默认不创建真实工作邮箱；注册不再写 `@fde2e.com` 的 `account_emails`（或仅保留显式占位标记）。密码找回：外部账号首版可通过管理员重置，或后续 additive 邮箱/短信通道；当前 change 必须明确外部账号的找回路径，不能留成不可自助的死路（文档化为「管理员重置」并给出 UI 引导）。
- 工作邮箱（`@fde2e.com`）仅 internal 员工：mail reconciler 仅对 `realm=internal` 活跃账号自动建邮箱；external 不自动开通；管理员显式开通仅按内部策略，外部客户不获得工作邮箱。
- AI 员工（`account_kind=personal/…`, `actor_kind=agent`, realm=internal）邮箱归属统一为账号型（`owner_type=account` 关联其账号 id）；基线 `owner_type=agent` 的无账号邮箱形态保留为内部服务身份遗留/或迁移为账号型（change 需在迁移任务内明确并保留兼容测试）。

## 4. 员工与客户

- **员工管理**：internal realm 的 human + agent 列表；创建/邀请/禁用/重置凭证/能力分配；`actor_kind` 仅做标签与字段（human 需社会身份/联系方式，agent 默认无），统一用户名+密码登录，不设机器令牌技术分支。
- **客户管理**：external realm 列表（个人/企业）；企业主账号 + 子账号席位；套用权限模板；线索转客户（只建关联，不改 contact-hub 收件箱）；外部注册策略。
- 子账号维持 `parent_id` + 能力继承，父账号必须是 external human 主账号。

## 5. 应用目录与发布状态

- 应用实体：`key`、名称、分类（产品应用/集成服务/业务模块）、入口路由、可见 realm、默认权限模板、可授予能力白名单、状态 `internal_only|beta|public_on|public_off`、beta 名单（主体 id 或 org id）。
- 可见/可授权矩阵：
  - `internal_only`：仅 internal realm（员工/管理员）可见可授权；external 不可见不可授权。
  - `beta`：internal 可用；external 仅名单内主体/org 可见可授权，名单外接口 403。
  - `public_on`：internal 与 external 均可按能力授权使用。
  - `public_off`：对 external 隐藏入口并拒绝新授权；internal 管理面保留状态与数据，管理员可编辑或重新上线。
- 停止服务（`public_off`）的既定凭证处置：Chat 拒新登录/配置请求并吊销或拒绝新 chat 会话（既有会话按文档化短窗或立即失效）；TokenAPI 拒新成员登录/WS 握手并按文档化断开或拒绝续连；OIDC 外部 client 新授权拒绝、既有 refresh 按文档化处理。所有处置写入 change 的验收场景。
- 现有应用归类：Chat、TokenAPI 为产品应用；Bugsink、Skills、Magpie 服务、Dive 远程配置、模型管理为集成服务/自有服务（设计中需按是否对外部客户开放明确标注）；联系线索为业务模块。隧道/域名/WebRTC 自助作为「接入应用」可登记，默认对 external 关闭。
- 授权：给主体开通应用时套用应用默认模板并只授予白名单内、realm 可授予的能力。

## 6. 权限模板（v1 不做实时权限组）

- 表：`permission_templates`（id、name、description、scope internal/external/both、slugs、builtin、created_by/at、updated_at）。
- 套用语义**定稿**：套用默认**整套替换**主体直接授予（与现有 PUT capabilities 一致），套用前必须返回差异预览（added/removed）并经确认；另提供显式「合并追加」选项。编辑模板不追溯已套用主体；批量重套用显式命令（dry-run + 逐项结果 + 审计）。
- 应用授权与模板分两层：应用授权只追加/回收该应用白名单内的能力（additive，不冲掉别的应用能力）；客户模板为主体基线；`capability_grants` 增加 `source='template'` 并记录模板 id（或审计 meta 记录模板 id 与 diff），运行时取并集。
- 种子模板：客户默认（应用基础能力）、企业席位、内部员工默认、管理员（不可套用给非 admin）。邀请注册可引用模板 id。
- 模板管理仅限 internal admin；模板内不得包含操作者自身没有的能力；被邀请/应用引用的模板禁止删除（409）。
- 后续若出现多层级组织/高频基线变更，再做声明式基线 reconciliation（非经典多级 RBAC 组）。

## 6.1 组织（org）实体

- 新增 `orgs` 表（id、name、owner_account_id 主账号、created_at 等）；`accounts.org_id` 外键到 orgs（可空，external 企业客户非空、internal 空）；主账号 = org.owner_account_id 且为 external human personal；子账号挂主账号并继承能力。提供 org CRUD/成员/席位数查看；席位上限沿用 SUB_ACCOUNT_LIMIT 或按 org 配置。
- 企业客户列表展示 org、主账号、席位数；beta 名单可包含 org id。

## 6.2 资源接口能力/域强制清单

- 需在实现前落成「资源接口 → 必需 capability slug + 允许 realm」清单：tunnels/domains/webrtc/tokens/audit/mail 管理面/内部集成服务/管理面；外部账号默认只允许应用授权能力（客户模板最小集），其余一律 403。`requireScope` 对浏览器会话放行不等于免能力检查，需补齐 `requireCapability`/realm gate 并加负例测试。

## 7. 邮箱与 AI 员工

- 工作邮箱仅 internal 员工：mail reconciler 不再为 external 客户自动建邮箱；显式管理开通按内部策略，外部客户不获得工作邮箱。
- 取消 `password_follows_hive`：邮箱密码为每邮箱独立随机 app password（创建/重置时一次性展示，库内不存明文，Stalwart 保存）；改密不再同步；自助重置校验当前 Hive 密码或会话后生成新随机串；`mode=follow_hive` 拒绝/移除，`邮箱密码模式与管理员重置` 改为仅 random|manual。
- AI 员工沿用统一账号密码登录；`actor_kind=agent` 仅标记法律身份。管理员可通过重置/禁用管理，审计记录操作者与目标；私钥/机器令牌作为 additive 后续选项。

## 8. CLI 命名与迁移表

- 账号类命令统一收进 `hive accounts` 顶层功能模块，再按模块原子命令：
  - `hive accounts list|show|create|reset-password|set-status …`（员工/客户共用或加 `--realm` 筛选）
  - `hive accounts customers …` / `hive accounts employees …`（按模块嵌套）
  - `hive accounts capabilities …`（注意与旧 `hive accounts capabilities <id>` 的子命令命名避让，建议能力分配改为 `hive accounts grants …` 或 `hive accounts capabilities get|set|grant|revoke …`）
  - `hive accounts templates …`、`hive accounts apps …`
  - 现顶层 `hive subaccounts list|create` 收进 `hive accounts subordinates`/`hive accounts seats …` 或保留 `hive accounts subaccounts …` 并写入映射表。
- 不再使用 `hive employee`/`hive customer` 顶层命令；旧 `hive accounts` 命令按 Alpha 零兼容直接更名/收敛，`operations_generated.go` 与 OpenAPI `x-hive-*` 由 `hive gen` 重生成；在 tasks 给出逐条旧→新迁移表（含 `account grant|revoke-capability|set-capabilities`、`subaccounts`、`domains` 实际不存在命令族的修正）。

## 9. 风险、审计与兼容

- Alpha 零兼容：`account_kind`/`actor_kind` 旧枚举、旧 issuer、旧 CLI 名、旧邮箱同步与路由全部按迁移说明直接切换，不保留双轨。
- 审计：`audit_events` 写入侧与读侧 allowlist 同步扩展（realm/actor_kind 人话、模板 id、应用 key/状态、org/客户归属）；失败管理动作（403/400）补写 failed 审计；`meta` 不落凭据。
- 安全：realm 边界必须在服务端所有接口 enforced；现有只做 `requireSession` 的资源接口需补齐能力门/域门并加负例测试。
- 部署：nginx 增加 accounts host 与 cert、`/.well-known/*` 与 `/oauth/*` 在 accounts 域直达 API、旧 issuer 切换步骤；env 增加 accounts/hive origin、`OIDC_ISSUER` 新默认、邮箱/注册开关。
- 迁移：需要可回滚 Down；存量账号回填矩阵见 §2；存量 `invite_registrations` 增加 realm/template_id 并回填；存量 oidc_clients 增加 realm 并回填。
