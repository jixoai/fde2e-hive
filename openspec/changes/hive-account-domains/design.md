# Design: hive-account-domains

## 1. 仓库与部署形态

**一个仓库、同一 Go 后端、同一数据库、同一身份内核；统一登录中心 + 两个入口**：

- `accounts.fde2e.com`：**统一登录中心与用户端**。所有人类账号（internal 与 external）都在这里登录、注册、改密、找回、查看「我的账号 / 已授权应用」；OIDC issuer 固定为 `https://accounts.fde2e.com`。
- `hive.fde2e.com`：**内部管理端**（员工管理 / 客户管理 / 企业管理 / 应用 / 权限模板 / 系统）。仅 internal 且具管理权限（admin）的账号可建立管理端会话；管理会话通过 accounts 登录获得（见 §3），不单独维护第二套密码入口。普通 internal 员工（非 admin）不自建 hive 管理会话，其自助面在 accounts 用户端。
- 同一 nginx 边缘按 Host 路由到同一 API 进程；SPA 按 `window.location.host`（或构建期配置）选择入口壳层与路由表，共用同一 UI 代码库。
- 会话 cookie 使用 host-only（`Path=/`、`Secure`、`HttpOnly`、`SameSite=Lax`），MUST NOT 设 `Domain=.fde2e.com`；accounts 与 hive 各自持有会话，后端按 realm 与能力校验。
- **hive 登录跳转（Owner 2026-12-29 裁决）**：访问 `hive.fde2e.com` 需要登录时 302 到 `https://accounts.fde2e.com/?redirectTo=<当前 hive URL 编码>`；accounts 完成登录后按白名单校验 `redirectTo`（仅 hive 管理端允许的 origin/path）并 302 回带一次性 code，hive 用 `POST /api/auth/sso/exchange` 换取 hive host-only 会话；凭据只提交到 accounts host，hive 不接受密码直输。
- **Phase 2 迁移/撤改（交接 2026-12-29）**：Phase 2 已上线的 `loginType=user|enterprise`、`kind='user'` 登录/注册分支、`hive.fde2e.com` 登录/注册/账号/改密/找回/OAuth consent/CLI authorize 页面与相关 API 折叠到 accounts 域；WebAuthn Relying Party 默认改由 accounts issuer 派生（`WEBAUTHN_RP_ID/RP_ORIGINS` 指向 accounts）；`webauthn` spec 中的登录页/账号安全页宿主改为 accounts。**保留** Chat OIDC exchange（`/api/chat/auth/oidc/exchange`，`chat-web` 客户端改挂 accounts issuer、`realm_scope=both`（internal 员工与 external 客户均可用 Chat））、chat 运行时配置、Magpie 能力与后台管理页。**替换** `kind='user'` 语义为 `realm=external、actor_kind=human`，删除 `loginType`。

## 2. 账号主体模型（realm × actor_kind × role）

| 轴 | 取值 | 语义 |
|---|---|---|
| realm | internal / external | 硬边界：可授予能力、能否进管理端/工作邮箱、OIDC client 可见性 |
| actor_kind | human / agent | 法律/社会身份标记：human 可填社会身份/联系方式（**可选、不强校验**），agent（AI 员工）默认无 |
| role | admin / user | 仅 internal human 可为 admin；不是权限模板 |
| status | active / banned | 既有封禁语义，跨入口传播 |

- 列模型定稿：现有 `accounts.kind`（personal/sub）**删除**；新增 `actor_kind ∈ ('human','agent')` 与 `realm ∈ ('internal','external')`。`parent_id` 父子子账号模型删除，企业成员关系改由 `org_members`（见 §6）。
- 约束：`role=admin` 必须满足 `realm='internal' AND actor_kind='human'`（数据库 CHECK/触发器 + 应用层双保险）；hive 管理端只接受满足该条件的会话。
- 人类员工社会身份/联系方式：`accounts` 增加可空 `contact_name`、`contact_email`、`contact_phone`（仅为记录/展示，不做强校验，agent 默认为空），管理面脱敏展示，不向外部泄露。
- 存量回填（迁移，含 Phase 2 数据）：`kind='user'` 账号（普通用户）转 `realm='external'`、`actor_kind='human'`；`kind='sub'` 账号转 `realm='external'`、`actor_kind='human'` 并按 `parent_id` 生成/加入对应组织成员（见 §6）；`kind='personal'` 账号默认转 `realm='internal'`、`actor_kind='human'`（`role=admin` 保持 internal human），阶段如需把某些企业主账号划为 external 由 Owner 清单确认。存量 `capability_grants` 按新可授予范围审计，越界记录运行时按 realm 裁剪并标记待清理；旧 `kind` 列与 CHECK 约束删除，`parent_id` 删除（迁移完成后）。

## 3. 统一登录中心、Host 分流与注册策略

**Host→路由→realm/能力矩阵**：

- `accounts.fde2e.com`（统一登录中心/用户端）：`/api/auth/*`（登录/注册/改密/找回）、`/api/me/*`、自助资源面（按能力：tunnels/webrtc/tokens 等，包含原控制台非管理面）、`/api/apps/*` 对外安全面（按应用发布状态与授权）、OIDC 协议端点（`/.well-known/*`、`/oauth/*`）。所有人类账号可登录，按 realm/能力看到可用入口。
- `hive.fde2e.com`（内部管理端）：`/api/admin/*`、资源治理/管理面（tunnels/webrtc/tokens/audit/mail 等管理接口）及内部应用集成 API；仅 internal admin 会话可达，非 admin 与 external 一律拒绝。
- 跨入口登录：hive 管理端只通过 accounts 登录（跳转 accounts 完成认证后回到 hive，或由 accounts 会话换取 hive host-only 会话）；hive 不接受密码直输；hive 不接受 external 账号或普通 internal 员工（非 admin）。

**注册策略拆两套**：

- 内部员工：仅管理员代开 + 内部邀请核销（`invite_registrations` 增加 `realm`、`template_id`、`org_id` 可空），MUST NOT 公网自助注册。
- 外部客户：独立 `open|invite|closed` 策略，注册落 `realm='external'`、`actor_kind='human'`，默认套用「客户默认」权限模板；可创建个人账户（散户）或受邀成为组织成员。

**OIDC**：issuer 统一 `https://accounts.fde2e.com`。`oidc_clients` 增加 `realm_scope`（`internal|external|both`）并回填存量；内部业务 client（Echo 等）与外部应用 client（Chat/Dive/TokenAPI 等）分开注册，授权时校验账号 realm 与 client `realm_scope` 匹配；外部账号不得通过任何 client 获得 internal API 权限。Alpha 零兼容下旧 issuer `https://hive.fde2e.com` 一次性切换（`OIDC_ISSUER` 默认值、nginx accounts 域 `/.well-known/*` 与 `/oauth/*`、文档与 Echo 配置更新），不长期保留双 issuer。

## 3.1 外部找回与邮箱身份

- 外部客户不自动创建 `@fde2e.com` 工作邮箱，也不写 `account_emails`；首版外部找回密码走管理员重置（UI 给出明确引导）；真实邮箱/短信找回由 Hive SMS 等独立 change 承接（见 §12）。
- 工作邮箱仅 internal 员工与 AI 员工账号；mail reconciler 只为 `realm='internal'` 活跃账号自动建邮箱；external 不自动开通且不获得工作邮箱。

## 4. 员工管理（internal）

- internal realm 的 human + agent 员工列表（筛选 actor_kind/role/status/搜索，分页）；创建人类员工（可填 social/contact 字段，可空）、创建 AI 员工（**标准 AI 员工账号**：actor_kind=agent、realm=internal）、邀请、禁用/解禁、重置凭证、能力分配；全部审计。
- 人类员工与 AI 员工统一用户名+密码登录、会话、改密、禁用/重置；不因 actor_kind 走不同认证分支；AI 员工能力仅 internal 可授予，普通用户/外部客户不可创建/管理 AI 员工。
- 员工二级导航分组：员工列表 / 能力分配（原能力管理）/ 邮箱管理 / 邀请注册。

## 5. 客户管理（external）

- external 列表分个人客户与企业客户；企业客户展示组织、主账号/owner、席位数、应用授权、组织授权。
- 线索转客户：新增关联（`contact_submissions` 关联客户 id 或关系表），可选开户路径（创建 external 客户 + 可选邀请/初始密码，记录 created_via、来源线索 id）；不改 contact-hub 收件箱/订阅模型。

## 6. 企业管理（orgs：一步到位的现代模型）

**实体**：

- `orgs`：`id`、`name`、`slug`（可选）、`status`（active/suspended）、`owner_account_id`、`seat_limit`（可空＝沿用 `SUB_ACCOUNT_LIMIT`）、`created_by`、时间戳。
- `org_members`：`org_id`、`account_id`、`role ∈ {owner, admin, member}`、`status ∈ {active, invited, suspended}`、`seat_occupied`（活跃席位占用）、`invited_by`、`joined_at`。同一账号可属于多个组织；`UNIQUE (org_id, account_id)`。
- `org_capability_grants`：`org_id`、`capability_slug`、`source`、`expires_at`、`granted_by`；组织级能力。
- `org_invitations`：组织邀请（email/用户名、role、expires_at、used/revoked），用于外部企业邀请成员。

**规则**：

- 组织能力继承：成员有效能力 ＝ 自身直接 grants ∪ 所属组织（active）org_capability_grants ∪ 组织内 effect（如企业席位模板套到组织上）；同 slug 以自身未过期优先（沿用既有个体优先语义）。一个账号属多组织时取并集（按 org 逐条合并）。
- 席位：外部客户个人账号不计席位；组织成员为席位，受 `seat_limit`/`SUB_ACCOUNT_LIMIT` 限制，并发用 advisory lock 防超；邀请占用与释放口径明确（pending 邀请可预占或拒新邀请，实现固定并测试）。
- 组织角色（owner/admin/member）只影响组织内管理动作（成员邀请/角色/移除、组织授权），不授予 Hive 管理端任何权限，也不能绕过 realm 边界。
- 原 `subaccounts` 语义收敛：原 `kind='sub'` 父账号变为「企业客户个人主账号 → 创建组织并为 owner」，原 sub 账号变为该组织成员；`/api/accounts/sub` 与 `hive subaccounts` 按 Alpha 零兼容收敛为 org members/席位 API/CLI（见 §11 迁移表）。
- 企业管理页：组织列表/详情（成员、角色、席位、组织授权、组织邀请）、封禁/停用组织；外部客户自己的组织管理入口在 accounts 用户端。

## 7. 应用目录与发布状态

- 应用实体：`key`、名称、分类（产品应用/集成服务/业务模块）、入口路由、可见 realm、默认权限模板、可授予能力白名单、状态 `internal_only|beta|public_on|public_off`、beta 名单（主体 id 或 org id）。
- 可见/可授权矩阵：`internal_only` 仅 internal；`beta` internal 可用、external 仅名单内主体/org；`public_on` internal 与 external 均可按能力授权；`public_off` 对 external 隐藏入口并拒绝新授权、internal 管理面保留状态与数据。
- 停止服务（`public_off`）凭证处置：Chat 拒新登录/配置请求并吊销或拒绝续期既有外部 chat 会话并审计；TokenAPI 拒新成员登录/WS 握手并按文档化策略断开或拒绝续连；OIDC 外部 client 新授权拒绝、既有 refresh 按文档化处理；**Dive 同产品应用**（新设备注册/同步按停止服务拒绝，既有设备按文档化处理）。
- 现有应用归类：Chat、TokenAPI、**Dive 远程配置**为产品应用（Dive 需 Token/设备凭据，类似 Chat；默认对外状态按管理员配置）；Bugsink、Skills、Magpie 服务、模型管理为集成服务/自有服务；联系线索为业务模块。隧道/域名/WebRTC 自助作为「接入应用」可登记，默认对 external 关闭。
- 授权：给主体开通应用时套用应用默认模板并只授予白名单内、realm 可授予的能力；应用授权与模板分两层（应用只 additive 追加/回收本应用白名单能力，不冲掉其它应用或模板/组织基线）。

## 8. 权限模板（v1 不做实时权限组）

- 表：`permission_templates`（id、name、description、scope internal/external/both、slugs、builtin、created_by/at、updated_at）。
- 套用语义**定稿**：默认**整套替换**主体直接授予（与现有 PUT capabilities 一致），套用前必须返回差异预览（added/removed）并经确认；另提供显式「合并追加」。编辑模板不追溯已套用主体；批量重套用显式命令（dry-run + 逐项结果 + 审计）。组织套用写入 `org_capability_grants`，不覆盖成员自身 grants。
- 种子模板：客户默认、企业席位、内部员工默认、管理员（不可套用给非 admin）。邀请注册可引用模板 id。
- `capability_grants` 增加 `source='template'` 与模板 id（或审计 meta 记录 templateId/diff），运行时不重复计权。
- 模板管理仅 internal admin；模板内不得包含操作者自身没有的能力；被邀请/应用引用的模板禁止删除（409）。
- 后续若出现高频基线变更，再做声明式基线 reconciliation（非经典多级 RBAC 组）。

## 9. 资源接口能力/域强制清单

- 实现前落成「资源接口 → 必需 capability slug + 允许 realm」清单：tunnels、domains（若仍有域名自助）、webrtc、tokens、audit、mail 管理面、集成服务、管理面；外部账号默认只允许应用授权能力（客户模板最小集），其余一律 403。`requireScope` 对浏览器会话放行不等于免能力检查，需补齐 `requireCapability`/realm gate 并加负例测试。`capability_definitions` 增加可授予范围列（internal/external/both）并回填既有全部 slug。

## 10. 邮箱与 AI 员工

- 工作邮箱仅 internal 员工（human + AI 员工账号）：mail reconciler 仅对 `realm='internal'` 活跃账号自动建邮箱；external 不自动开通且不获得工作邮箱。
- 取消 `password_follows_hive`：邮箱密码为每邮箱独立随机 app password（创建/重置时一次性展示，库内不存明文，Stalwart 保存）；改密不再同步；`mode=follow_hive` 拒绝/移除；`邮箱密码模式与管理员重置` 改为仅 random|manual。
- **AI 员工邮箱保留且升级**：AI 员工 = 标准 `accounts`（actor_kind=agent, realm=internal）账号；其工作邮箱迁移为账号型 `mailboxes.owner_type='account'` 关联该账号 id。遗留无账号的 `owner_type='agent'` 邮箱按迁移任务建立对应 AI 员工账号后转账号型（保持地址、密码重置、停用/恢复、IMAP/SMTP 可用）；不再保留游离于账号之外的 agent 邮箱形态。

## 11. CLI 命名与迁移表

- 账号类命令统一收进 `hive accounts`，按功能模块分子命令：`hive accounts list|show|create|reset-password|set-status …`、`hive accounts grants …`（原能力分配）、`hive accounts templates …`、`hive accounts apps …`、`hive accounts customers …`、`hive accounts orgs …`（组织/成员/席位/邀请）。
- 旧→新映射（写入 tasks，Alpha 零兼容不留别名）：`hive accounts capabilities <id>` / `grant` / `revoke-capability` / `set-capabilities` → `hive accounts grants get|grant|revoke|set`；`hive subaccounts list|create` → `hive accounts orgs members list|create`（或 `orgs seats …`）；`hive accounts list|create|set-status|reset-password` 保留语义并支持 `--realm`/`--org` 筛选；`hive dive …` 保留现有命令但与 `hive chat …` 同属产品应用命令。
- 不新增 `hive employee`/`hive customer` 顶层命令；OpenAPI `x-hive-*` 与 `operations_generated.go` 由 `hive gen` 重生成；`hive spec check`、`lint:cli`、`gen --check` 全绿。

## 12. 审计与发送边界

- `audit_events` 写入侧与读侧 allowlist 同步扩展（realm/actor_kind、模板 id、应用 key/状态、org/成员/席位/邀请）；失败管理动作（403/400）补写 failed 审计；meta 不落凭据。
- 外部找回密码首版为管理员重置；SMS 验证码/找回由独立会话的 Hive SMS change 承接，本 change 不耦合其实现，只在接口/能力层预留（如 `account_phones` 由 SMS change 负责）。

## 13. 风险与兼容

- Alpha 零兼容：旧 `accounts.kind` 与 `parent_id` 子账号、旧 issuer、旧 CLI 名、旧邮箱同步与路由全部按迁移说明直接切换，不保留双轨。
- 迁移需可回滚 Down：存量账号回填矩阵见 §2；存量 `invite_registrations` 增 realm/template_id/org_id 回填；存量 `oidc_clients` 增 realm_scope 回填；存量 `kind='sub'` 与 `kind='personal'` 的父子关系转 org/org_members（保留能力继承等价性测试）。
- 安全：realm 边界必须在服务端所有接口 enforced；管理端/用户端 cookie host-only 隔离；外部账号访问 hive 403；所有新写路径 fail-closed。
- 部署：nginx 增加 accounts host 与 cert、`/.well-known/*` 与 `/oauth/*` 在 accounts 域直达 API、hive 管理端登录跳转 accounts；env 增加 accounts/hive origin、`OIDC_ISSUER` 新默认、邮箱/注册开关。
