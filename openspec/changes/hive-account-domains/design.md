# Design: hive-account-domains

## 1. 仓库与部署形态

**一个仓库、同一 Go 后端、同一数据库、同一身份内核；统一登录中心 + 两个入口**：

- `accounts.fde2e.com`：**统一登录中心与用户端**。所有人类账号（internal 与 external）都在这里登录、注册、改密、找回、查看「首页 / 我的应用 / 关联的应用」等；OIDC issuer 固定为 `https://accounts.fde2e.com`。
- `hive.fde2e.com`：**内部管理端**（员工管理 / 客户管理 / 企业管理 / 应用 / 权限模板 / 系统）。仅 internal 且具管理权限（admin）的账号可建立管理端会话；管理会话通过 accounts 登录获得（见 §3），不单独维护第二套密码入口。普通 internal 员工（非 admin）不自建 hive 管理会话，其自助面在 accounts 用户端。
- 同一 nginx 边缘按 Host 路由到同一 API 进程；SPA 按 `window.location.host`（或构建期配置）选择入口壳层与路由表，共用同一 UI 代码库。
- **CLI 登录与 API origin**：`hive auth login` 的浏览器授权页与换票端点在 accounts 域（`https://accounts.fde2e.com/cli/authorize`、`POST https://accounts.fde2e.com/api/cli/token`，用 accounts 会话批准）；CLI 配置新增 `ACCOUNTS_ORIGIN`（默认 `https://accounts.fde2e.com`，可 env/flag 覆盖），API `origin` 仍默认 `https://hive.fde2e.com`，换取 PAT 后以 `Authorization: Bearer` 访问 hive API（不依赖跨域 cookie）；`GET /api/oauth/consents` 同时在 hive host 可用以保 CLI 平价。hive host 不提供登录/注册/找回/Passkey 登录端点（404/405），仅保留 `GET /api/auth/me`、`POST /api/auth/logout`、`POST /api/auth/password` 与 `POST /api/auth/sso/exchange`。
- 会话 cookie 使用 host-only（`Path=/`、`Secure`、`HttpOnly`、`SameSite=Lax`），MUST NOT 设 `Domain=.fde2e.com`；accounts 与 hive 各自持有会话，后端按 realm 与能力校验。
- **hive 登录跳转（Owner 2026-12-29 裁决）**：nginx 边缘对 `hive.fde2e.com` 的页面请求未登录（无有效 hive 会话）时 302 到 `https://accounts.fde2e.com/?redirectTo=<当前 hive URL 编码>`；SPA 路由守卫作为兜底 `location.replace` 同 URL（API 未登录返回 401，不做 302）。accounts 完成登录后按白名单校验 `redirectTo`（仅 hive origin 下的路径，禁外部 host / `//` 开头的协议相对地址）并签发一次性 `sso_code`（≥32 字节随机、库内存 sha256、TTL 60s、绑定 accountId+redirectTo+target=hive，单次事务消费），302 回 `<redirectTo>?sso_code=<code>`；hive 边缘/SPA 读取 `sso_code` 调 `POST /api/auth/sso/exchange {code}`（匿名白名单、限流、`Cache-Control: no-store`），校验未用/未过期/账号 `realm=internal` 且 active 且 `role=admin` 且非 `mustChangePassword` 后，写 hive host-only 会话 cookie（`sessions.audience='hive'`）并消费 code；前端立即用 `history.replaceState` 清除 URL 中的 `sso_code`；重放/过期/非 admin/external 一律统一 401 并写审计。凭据只提交到 accounts host，hive 不接受密码直输。
- **登录不区分主体（Owner 2026-12-29 裁决）**：登录是登录 FDE2E，不是登录 Hive；统一登录页/注册页/忘记密码/Passkey 登录对 internal 与 external 呈现**同一套**表单与文案，MUST NOT 按 realm 切换登录方式、身份选择器或提示；realm/角色只在登录后的授权与入口可见性上生效（如无 admin 权限访问 hive 会被拒回 accounts）。品牌与文案用「FDE2E 账号 / 登录 FDE2E」，MUST NOT 使用「Hive 账号 / Hive 密码 / 登录 Hive」；Hive 仅为内部管理端应用名称；仅在 hive 跳转 `redirectTo` 上下文用最少文字说明将返回 hive。
- **用户端面向普通网民（Owner 2026-12-29 参照 Google/Microsoft/Apple/Huawei 账号中心）**：accounts 用户端采用扁平一级导航 + 账号概览首页，概念用消费级白话：`首页`（头像/名字/用户名 + 可用应用快捷）、`我的应用`（只列可用应用，卡上只有状态与「打开」，无能力 slug、无撤销授权）、`账号信息`（名字/用户名/可选联系方式；不展示 realm/actor_kind/role/社会身份；**无工作邮箱就不显示工作邮箱**）、`登录与安全`（改密码/通行密钥/登录设备/个人访问令牌；**工作邮箱仅账号确有工作邮箱（internal 且有 mail.basic）时出现，否则整块隐藏**）、`关联的应用`（使用 FDE2E 账号登录的应用，可搜索/移除；无分类 tabs——数据只有一类，不用 OIDC/授权范围术语）、`我的组织`（仅组织成员或有待审核创建申请时可见；组织内 成员/邀请/应用/设置 四页；创建组织走申请→管理员审核，卡片简洁展示角色/成员数/席位进度，正常状态不加徽章）。MUST NOT 在用户端出现作用域切换器、多级分组、能力 slug、组织授权/模板/席位等管理术语；未授权/内部应用隐藏不渲染。
- **文案与 UI 遵循设计圣杯（ui-doctrine，fde2e 8def71331）**：应用界面不写说明文字/副标题/卡片说明/字段说明，每句过删除测试；无眉标（eyebrow）/补零编号/全大写/可见 `·` 分隔连词；每视图一个实心主按钮；徽章只用于必须注意的异常；输入框一个标签。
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
- **存量回填矩阵（显式，不做隐式默认；`realm`/`actor_kind` 列 NOT NULL 且无默认值）**：
  - `role='admin'` → `internal` human（保留 admin）；
  - `kind='user'` → `external` human；
  - `kind='sub'` → `external` human + 所属组织成员（见 §6）；
  - `kind='personal'` 且被 `parent_id` 引用（有子账号）→ `external` human（企业主账号→org owner）；其 sub 同上；
  - `kind='personal'` 且 `created_via IN ('open','invite')` → `external` human（历史公开/邀请注册不是员工）；
  - `kind='personal'` 且 `created_via='internal'`（非 admin、无子账号）→ `internal` human；
  - 其余/不确定 → 迁移 preflight 输出清单由 Owner 确认，未确认默认 `external`（保守）。
- **迁移前 preflight** 与 **外部账号邮箱清理**：转 `external` 的账号 MUST NOT 保留 `@fde2e.com` 工作邮箱或 active `account_emails`——迁移停用/删除其 mailbox、撤销其 account_emails、写迁移审计并断言无残留（API/约束层拒绝 external 再持有二者）。
- **grants 与组织继承等价**：存量 `capability_grants` 按可授予范围审计，external 账号持有 internal-only 时运行时裁剪并标记待清理；子账号→组织迁移复制父账号 grants 到 `org_capability_grants` MUST 只取 external 可授予子集（internal-only 留在父账号 direct grants 并记差异审计），等价性测试限定 external 子集。
- **Down 与改造点**：迁移前备份 `accounts_kind_backup(id, kind, parent_id, created_via, role)` 供 Down 恢复旧 kind/parent；旧 `kind` 列与 CHECK、`parent_id` 删除；`bootstrap`/`SyncAdmin` 新建管理员 MUST 显式写 `realm='internal'`、`actor_kind='human'`、`role='admin'`。

## 3. 统一登录中心、Host 分流与注册策略

**Host→路由→realm/能力矩阵**：

- `accounts.fde2e.com`（统一登录中心/用户端）：`/api/auth/*`（登录/注册/改密/找回/Passkey）、`/api/me/*`、`/api/oauth/consents`、自助资源 API（按能力：tunnels/webrtc/domains/tokens/mail me 等）、`/api/apps/*` 对外安全面（public-config/magpie user key 等）、OIDC 协议端点（`/.well-known/*`、`/oauth/*`）与 `POST /api/cli/token`；`/cli/authorize` SPA 页面。`/api/admin/*` 在 accounts host 不代理（404）。所有人类账号可登录，按 realm/能力看到可用入口。
- `hive.fde2e.com`（内部管理端）：`/api/admin/*`、资源治理/管理面（tunnels/webrtc/domains/tokens/audit/mail 管理/contact/admin models 等）、`GET /api/oauth/consents`（CLI 平价）及 `GET /api/auth/me`/`POST /api/auth/logout`/`POST /api/auth/password`/`POST /api/auth/sso/exchange`；登录/注册/找回/Passkey 登录端点不提供（404/405）。仅 internal admin 会话可达，非 admin 与 external 一律拒绝；旧 `/.well-known/*` 与 `/oauth/*` 在 hive host 移除（410/404，按 Alpha 零兼容）。
- 跨入口登录：hive 管理端只通过 accounts 登录（nginx 302 accounts → 一次性 `sso_code` 回跳 → `POST /api/auth/sso/exchange` 换 hive host-only 会话）；hive 不接受密码直输；hive 不接受 external 账号或普通 internal 员工（非 admin）。
- **会话受众**：`sessions` 记录 `audience ∈ {accounts, hive}` 与 host；hive 管理 API（`/api/admin/*`）只接受 `audience='hive'` 会话，accounts 专属 API（`/api/me/*`、`/api/mail/me*`、`/api/chat/*`、`/api/oauth/consent/*`、`/api/cli/*`、`/api/auth/*` 自助面）只接受 `audience='accounts'` 会话（同库复制 cookie 也被拒），登出/封禁/改密按账号全受众吊销。
  - **双受众资源治理 API**：内部管理端（hive host）与 accounts 用户端都会调用资源治理/管理面 API（`tunnels`、`webrtc`、`domains`、`tokens`、`audit`、`models`、`apps`、`token-api`、`dive`、`mail` 管理、`contact` 管理、`GET /api/oauth/consents`）——这些端点接受 `sessions.audience ∈ {accounts, hive}` 两种会话（不按 host 受众拒绝），但每个端点 MUST 逐条强制 realm、capability、应用状态/授权与（console-only 操作）`requireAdminConsole`（internal admin + `issued_via=cli`）；`/api/models/ws`、`/api/token-api/ws` 等独立 WS 在握手内执行同一规则。

**注册策略拆两套**：

- 内部员工：仅管理员代开 + 内部邀请核销（`invite_registrations` 增加 `realm`、`template_id`、`org_id` 可空），MUST NOT 公网自助注册。
- 外部客户：独立 `open|invite|closed` 策略，注册落 `realm='external'`、`actor_kind='human'`，默认套用「客户默认」权限模板；可创建个人账户（散户）或受邀成为组织成员。

**OIDC**：issuer 统一 `https://accounts.fde2e.com`。`realm_scope ∈ {internal, external, both}`：`internal`＝仅 internal、`external`＝仅 external、`both`＝两者均可用；决策矩阵：Echo 等内部业务 client=`internal`；`chat-web`=`both`（内部员工与外部客户均可用 Chat）；Dive/TokenAPI 等产品 client 若内部也使用则 `both`，纯外部产品用 `external`。存量迁移 preflight 导出全部 client 清单，非 `chat-web` 的存量 client 默认 `internal`（保守，管理员可按清单改 `external|both` 并审计）；迁移一次性吊销全部旧 `oidc_access_tokens`/`refresh_tokens`/`authorization_codes` 并写审计，三表增加 `issuer` 列（新 token 写入当前 issuer，验证/刷新/introspect/exchange 必须等于配置的 accounts issuer）。授权、刷新、换票、introspect 均校验账号 realm 与 client `realm_scope` 匹配；外部账号不得通过任何 client 获得 internal API 权限。Alpha 零兼容下旧 issuer `https://hive.fde2e.com` 一次性切换（`OIDC_ISSUER` 默认值、accounts 域 `/.well-known/*` 与 `/oauth/*`、hive 域旧端点移除、文档与 Echo 配置更新），不长期保留双 issuer。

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

- `orgs`：`id`、`name`、`slug`（可选）、`status`（active/suspended）、`owner_account_id`（唯一真源）、`seat_limit`（可空＝沿用 `SUB_ACCOUNT_LIMIT`）、`created_by`、时间戳。
- `org_members`：`org_id`、`account_id`、`role ∈ {owner, admin, member}`、`status ∈ {active, suspended}`、`invited_by`、`joined_at`、`expires_at`（可空）、时间戳；`PRIMARY KEY (org_id, account_id)`；`role='owner'` 行 MUST 与 `orgs.owner_account_id` 一致（应用层维护 + 触发器/校验，迁移 owner 唯一）。同一账号可属于多个组织。
- `org_capability_grants`：`org_id`、`capability_slug`、`source`、`expires_at`、`granted_by`；`UNIQUE (org_id, capability_slug)`；组织级能力。
- `org_invitations`：`id`、`org_id`、`code_hash`（sha256，唯一）、`code_hint`、目标（username/email 可空）、`role`、`template_id`、`expires_at`、`status ∈ {active, revoked}`、`used_count`/`max_uses`、`created_by`——待加入状态只存在于 `org_invitations`，核销才建立 active member。

**规则**：

- 组织能力继承：成员有效能力 ＝ 自身直接 grants ∪ 所属组织（active）org_capability_grants ∪ 组织内 effect（如企业席位模板套到组织上）；同 slug 以自身未过期优先（沿用既有个体优先语义）。一个账号属多组织时取并集（按 org 逐条合并）。
- 席位：外部客户个人账号不计席位；`org_members.status='active'`（未过期）占用席位，任期满/停用/离开释放；受 `seat_limit`/`SUB_ACCOUNT_LIMIT` 限制，并发用 advisory lock 防超并锁内重读；**pending 组织邀请不预占席位**（接受时若满 409，可改邀请上限）。
- 组织角色（owner/admin/member）只影响组织内管理动作（成员邀请/角色/移除、组织授权），不授予 Hive 管理端任何权限，也不能绕过 realm 边界。
- 原 `subaccounts` 语义收敛：原 `kind='sub'` 父账号变为「企业客户个人主账号 → 创建组织并为 owner」，原 sub 账号变为该组织成员；`/api/accounts/sub` 与 `hive subaccounts` 按 Alpha 零兼容收敛为 org members/席位 API/CLI（见 §11 迁移表）。
- 组织生命周期（闭环）：**个人→企业＝申请创建组织 → 管理员审核批准**（不改变账号类型；`org_creation_requests` pending→approved/rejected/withdrawn，管理员批准同事务建 org + owner 成员行 + `seat_limit` 默认 5，拒绝记原因；管理员直接建组织视为已审核；同账号至多一条 pending）；**成员退出**（非 owner 可退，释放席位；owner 必须先转移或解散）；**owner 转移**（同事务改 owner_account_id 与 owner 行，原 owner 降 admin/member）；**解散**（owner 键入组织名确认 → status=`dissolved`、记 dissolved_at/by、清成员/邀请、停 grants 继承、回收组织级应用授权与席位、写审计，slug 可复用、不可恢复；成员个人 grants 不受影响）；**管理员停用/恢复**（status=`suspended`：成员保留但组织 grants/应用授权暂停、邀请不可核销、席位冻结；dissolved 不可恢复）。
- 企业管理页：组织列表/详情（成员、角色、席位、组织授权、组织邀请）、停用/恢复组织；外部客户自己的组织管理入口在 accounts 用户端。
- 企业管理页与客户列表的「个人/企业」判据：拥有或属于至少一个非 dissolved 组织→企业客户，否则个人客户；组织解散后自动回落；判据仅用于列表筛选与展示，不改变账号模型。
- **命名决策（Owner 2026-12-29 提议「空间」后评估）**：保留「组织」为唯一术语（schema/API/CLI/管理端/用户端一致），不改「空间」。理由：身份与 B2B 多租户业界（Auth0 Organizations、Okta、Clerk、WorkOS）统一用 Organization；本实体承载企业客户、席位、应用授权与未来计费主体，语义是企业/法人而非"容器"；「空间」易与存储/网盘空间混淆，且偏协作产品（Slack/Notion workspace）术语。若未来出现「一个客户多个工作空间」的产品模型，再在组织下引入 Workspace 作为子容器。
- **生命周期决策定稿**：解散=软删除（org 行保留 `status='dissolved'` + 审计，不可恢复）；解散后 slug 可复用（审计保留历史）；owner 不可直接退出（先转让 owner 或解散）；管理员不可解散组织（仅停用/恢复；紧急风险走封禁 owner 账号），解散仅 owner 可执行。

## 7. 应用目录与发布状态

- 应用实体：`key`、名称、分类（产品应用/集成服务/业务模块）、入口路由、可见 realm、默认权限模板、可授予能力白名单、状态 `internal_only|beta|public_on|public_off`；名单表 `app_state_subjects(app_id, subject_type account|org, subject_id)`（beta 名单）；应用授权表 `app_authorizations(id, app_id, account_id/org_id 二选一, status active|revoked, source admin|register|org, template_id, granted_by, created_at, revoked_at)`；beta 名单 org 命中＝账号属于该 active org。
- **状态 × realm 矩阵定稿**：`internal_only` internal 可用、external 隐藏+403；`beta` internal 可用、external 仅名单内主体/org；`public_on` internal 可用、external 按授权可用；`public_off`（停止对用户开放）external 隐藏入口、拒绝新授权与既有授权续用并执行停止服务处置，**internal 仍可管理/迭代使用**（数据与状态保留）。可用 = 状态允许 ∧ 具 active `app_authorizations`（或 `public_on` 下按能力授权规则确立的授权）∧ 具备对应能力。
- **停止服务（`public_off`）逐应用唯一契约**（对外部账号立即生效并审计，恢复 `public_on` 后需重新登录/授权）：Chat＝立即吊销全部 external `chat_sessions` 并拒绝 exchange；TokenAPI＝立即吊销全部 external 成员设备令牌、断开在线 member WS（4001）、拒绝 guest 授权码/模板/REST/usage 与成员登录；Dive＝拒绝 external 设备注册/同步/配置读写（403 可读），不删数据；OIDC 外部 client＝拒绝 external 新 authorize，吊销既有 external refresh/access（client 本身 disabled 或 app 停止时按 app 处置）；「关联的应用」展示「已停止服务」。
- **初始归类与状态**：产品应用 Chat（`public_on`）、TokenAPI（`public_on`）、Dive（`internal_only`，后续由管理员开放）；集成服务 Bugsink、Skills、Magpie 服务、模型管理（`internal_only`）；业务模块 联系线索（`internal_only`）；隧道/域名/WebRTC 自助作为「接入应用」（`internal_only`，默认对 external 关闭）。存量外部 `kind='user'` 用户迁移时保留 Chat 访问（写 `app_authorizations` + `chat.basic`）。
- 授权：给主体开通应用时建立 `app_authorizations`、套用应用默认模板并只授予白名单内、realm 可授予的能力（grant 记 `source='app'` 与 app key）；应用授权与模板/组织授权分两层（回收应用只回收本应用 source='app' 的能力，不冲掉其它应用或模板/组织基线）。

## 8. 权限模板（v1 不做实时权限组）

- 表：`permission_templates`（id、name、description、scope internal/external/both、slugs、builtin、created_by/at、updated_at）。
- 套用语义与 API 契约**定稿**：`POST /api/admin/permission-templates/{id}/apply` body `{dryRun?:boolean, mode:"replace"|"append", accountIds?:[], orgId?:string, confirmed?:boolean}`——`dryRun:true` 只返回逐目标差异 `{added, removed, unchanged}` 与 `previewHash`，不写库；写入必须 `confirmed:true` 且 `mode` 必填，服务端重算 diff，若与确认时不一致（可选带 previewHash 校验）返回 409 要求重新预览；默认 `replace` 整套替换主体直接 grants（与现有 PUT capabilities 一致），`append` 合并追加不回收；组织套用写 `org_capability_grants` 不覆盖成员自身 grants。编辑模板不追溯已套用主体；批量套用对每主体独立事务并逐项结果。
- template scope 与目标 realm：`scope` 必须匹配目标 realm（internal 模板不能套 external、external 模板不能套 internal，返回 400）；`scope=both` 套到 external 时只授予 external 可授予 slug，internal-only 项跳过并在 diff 标 skipped+审计；管理员模板不可套给非 admin。
- 种子模板 slugs：客户默认=`[chat.basic]`；企业席位=`[chat.basic]`；内部员工默认=`[mail.basic, chat.basic, tunnels:read, tunnels:write, webrtc:read, webrtc:issue]`；管理员=全部 slug（internal-only + both）。存量 internal human 迁移回填「内部员工默认」能力（source='template'，写审计）以防新能力门造成访问回归。
- `capability_grants` 增加 `source='template'`/`'app'` 与 `template_id`（nullable FK `ON DELETE SET NULL`）、`app_key`（nullable）；`org_capability_grants` 增加 `source='template'` 与 `template_id`；运行时不重复计权。被邀请/应用/组织引用的模板禁止删除（409）；仅被已套用 grants 引用的模板删除时 `template_id` 置 NULL、已生效能力保留。
- 模板管理仅 internal admin；模板内不得包含操作者自身没有的能力。
- 后续若出现高频基线变更，再做声明式基线 reconciliation（非经典多级 RBAC 组）。

## 9. 资源接口能力/域强制清单

- **`capability_definitions` 增加 `realm_scope ∈ {internal, external, both}`** 并回填：`tunnels:*`、`webrtc:*`、`domains:*`、`chat.basic`、`dive:read|write`、`tokenapi:read|write|reveal` → `both`（仍受应用状态/授权约束）；`accounts:*`、`audit:read`、`capabilities:read|write`、`invites:*`、`settings:read|write`、`endpoints:*`、`tokens:read|write`、`mail.basic`（原 `mail.basic` 仅 internal 员工有工作邮箱）、`mail:admin|read|write|send`、`bugtracker:*`、`skills:*`、`models:read|write`、`contact:*` → `internal`（conservative；新增 slug 补齐 `dive:read|write`、`models:read|write`、`tokenapi:read|write|reveal`、`chat.basic` 定义）。
- **全量「路由 → 必需 capability + 允许 realm + 应用状态门」清单（tasks 0.3 落表）**，覆盖所有 `/api/*` 与 WS：`/api/admin/*`（各域 capability 或 admin 直通，且仅 `audience='hive'` 会话+internal admin）；`/api/auth/*`；`/api/me/*`；`/api/tunnels*`、`/api/webrtc*`、`/api/domains*`、`/api/tokens*`、`/api/audit*`；`/api/mail*`（me vs admin）；`/api/admin/contact/*`（internal-only，contact:*）；`/api/dive/*`、`/api/models/*`（WS `/api/models/ws`）、`/api/token-api/*`（guest 授权码、模板、成员、`/api/token-api/ws`）、`/api/chat/*`（运行时、exchange）、`/api/apps/*`（chat public-config、magpie services/accounts/grants、chat 配置）。`requireScope` 对浏览器会话放行不等于授权：每个资源路由 MUST 显式 `requireCapability`（或 internal admin/choke-point realm gate）+ 应用发布状态与授权检查，未分类路由门禁 fail；外部账号默认只允许应用授权能力（客户模板最小集），其余一律 403；每类加 external 直调负例测试。

## 10. 邮箱与 AI 员工

- 工作邮箱仅 internal 员工（human + AI 员工账号）：mail reconciler 仅对 `realm='internal'` 活跃账号自动建邮箱；external 不自动开通且不获得工作邮箱；API/约束层拒绝给 external 创建或保留 mailbox/`account_emails`；迁移对转 external 账号停用/删除 mailbox、撤销 account_emails 并审计。
- 取消 `password_follows_hive`：邮箱密码为每邮箱独立随机 app password（创建/重置时一次性展示，库内不存明文，Stalwart 保存）；改密不再同步；`mode=follow_hive` 拒绝/移除；`邮箱密码模式与管理员重置` 改为仅 random|manual。
- **AI 员工邮箱保留且升级**：AI 员工 = 标准 `accounts`（actor_kind=agent, realm=internal）账号；其工作邮箱迁移为账号型 `mailboxes.owner_type='account'` 关联该账号 id。遗留无账号的 `owner_type='agent'` 邮箱按迁移任务建立对应 AI 员工账号后转账号型：`owner_ref` 归一化为合法 username（小写、去非法字符、截 30；不足 3 或与现有账号冲突时加 `-agent`/数字后缀，仍冲突则标人工处理清单）；新账号 `realm=internal, actor_kind=agent, created_via='internal'`、随机不可登录密码并 `mustChangePassword=true`（管理员可重置显示一次性初始密码），写迁移审计；保持地址、密码重置、停用/恢复、IMAP/SMTP 可用；`mailboxes.owner_type` CHECK 收口为 `account`，创建 API/CLI `ownerType=agent` 返回 400、`owner_ref` 列移除；不再保留游离于账号之外的 agent 邮箱形态。

## 11. CLI 命名与迁移表

- 账号类命令统一收进 `hive accounts`，按功能模块分子命令：`hive accounts list|show|create|reset-password|set-status …`、`hive accounts grants …`（原能力分配）、`hive accounts templates …`、`hive accounts apps …`、`hive accounts customers …`、`hive accounts orgs …`（组织/成员/席位/邀请）。
- 旧→新映射（写入 tasks，Alpha 零兼容不留别名）：`hive accounts capabilities <id>` / `grant` / `revoke-capability` / `set-capabilities` → `hive accounts grants get|grant|revoke|set`；`hive subaccounts list|create` → `hive accounts orgs members list|create`（或 `orgs seats …`）；`hive accounts list|create|set-status|reset-password` 保留语义并支持 `--realm`/`--org` 筛选；`hive dive …` 保留现有命令但与 `hive chat …` 同属产品应用命令。
- `hive accounts create` 参数迁移：删除 `--kind personal|sub` 与 `--parent`，新增 `--realm internal|external`（默认 internal）与 `--actor-kind human|agent`（默认 human）；组织成员开通走 `hive accounts orgs members create`；新增 `hive accounts set-role <id> --role admin|user`（仅 internal human、管理员）；`hive accounts show <id>`（新增 `GET /api/admin/accounts/{id}` 详情）。
- CLI 登录：`hive auth login` 的授权页与换票走 `ACCOUNTS_ORIGIN`（新增配置/env，默认 `https://accounts.fde2e.com`；`/cli/authorize` 与 `POST /api/cli/token`），API 请求仍走 `origin`（默认 `https://hive.fde2e.com`）携带 Bearer PAT；`hive oauth consents list` 走 hive host 的 `GET /api/oauth/consents`。
- 交付目标为 Go `cli/`（npm `fde2e-hive`）；仓库内 `apps/cli`（TS 聚合 CLI）若仍保留须同步生成表并在 tasks 6.2 记录去留。
- 不新增 `hive employee`/`hive customer` 顶层命令；OpenAPI `x-hive-*` 与 `operations_generated.go` 由 `hive gen` 重生成；`hive spec check`、`lint:cli`、`gen --check` 全绿。

## 12. 审计与发送边界

- `audit_events` 写入侧与读侧 allowlist 同步扩展（realm/actor_kind、模板 id、应用 key/状态、org/成员/席位/邀请）；失败管理动作（403/400）补写 failed 审计；meta 不落凭据。
- 外部找回密码首版为管理员重置；SMS 验证码/找回由独立会话的 Hive SMS change 承接，本 change 不耦合其实现，只在接口/能力层预留（如 `account_phones` 由 SMS change 负责）。

## 13. 风险与兼容

- Alpha 零兼容：旧 `accounts.kind` 与 `parent_id` 子账号、旧 issuer、旧 CLI 名、旧邮箱同步与路由全部按迁移说明直接切换，不保留双轨。
- 迁移需可回滚 Down：存量账号回填矩阵见 §2；存量 `invite_registrations` 增 realm/template_id/org_id 回填；存量 `oidc_clients` 增 realm_scope 回填；存量 `kind='sub'` 与 `kind='personal'` 的父子关系转 org/org_members（保留能力继承等价性测试）。
- 安全：realm 边界必须在服务端所有接口 enforced；管理端/用户端 cookie host-only 隔离；外部账号访问 hive 403；所有新写路径 fail-closed。
- WebAuthn 存量凭据：现有 `webauthn_credentials.rp_id='hive.fde2e.com'` 在 RP 改 accounts 后不可认证——迁移标记不可用（`unusable_at`/过滤列表并审计），在 accounts 域引导重新注册，列表不展示不可用凭据。
- 部署：nginx 增加 accounts vhost + cert 与 `/.well-known/*`、`/oauth/*`、`/oauth/authorize/consent`、`/cli/authorize` 到 API/SPA；hive vhost 移除旧 `/.well-known/*`、`/oauth/*`（410/404）并 302 未登录页面到 accounts；env.example/compose/`scripts/hive-login.sh`（登录 URL 指向 accounts）/`deploy/hive/sync-admin.sh`/docs 同步更新 `ACCOUNTS_ORIGIN`、`HIVE_ORIGIN`、`OIDC_ISSUER`（默认 accounts）、注册策略、邮箱开关。
- 会话 cookie 与受众：host-only 之外，`sessions.audience` 服务端强制（见 §3）；SSO code 单次、60s、存 sha256、限流与负例测试。
