# Proposal: hive-account-domains

## Why

Hive 目前只有一套账号模型，直接把「企业内部员工」与「外部产品客户」混在 `accounts` 里：`role=admin` 控制管理面、`kind=personal|sub` 表达子账号、开放注册默认开放给所有人、`mail reconciler` 给所有活跃账号自动建工作邮箱。结果：

- TokenAPI 为了给外部用户使用，绕出 `guest` 授权码；Chat 站点直接校验 Hive 账密，却硬编码提示「先到 hive.fde2e.com 改密码」——外部客户走不通；
- `hive.fde2e.com`（内部中控台）与外部产品没有身份边界；客户若进同一 API，大量资源接口只做 `requireSession`、未做能力门，所谓「窄权限」只是前端隐藏；
- AI 员工被当成 `owner_type=agent` 的游离身份，没有标准账号；人类员工与 AI 员工的差异没有用统一模型表达；
- 「账户管理」这个词同时指内部员工治理和外部客户治理；企业客户只有 `parent_id` 子账号这种单层父子关系，缺少现代的组织/成员/席位模型；
- 应用（Chat / TokenAPI / Dive / Magpie…）各自的开放状态和默认授权没有统一承载。

现在要把账号内核、统一登录入口、企业管理（组织/成员/角色/席位）、两类主体和应用授权一次理顺，避免先做成一套再推倒。

## What Changes

- **一个仓库、统一登录中心与两个入口**：同一后端/数据库、同一身份内核；`accounts.fde2e.com` 是统一账号中心与用户端（所有人类账号登录、OIDC issuer；消费级扁平导航：首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）；`hive.fde2e.com` 是内部管理端（员工管理/客户管理/企业管理/应用/权限模板/系统）。管理端会话通过 accounts 登录换取，仅 internal 账号可建立。
- **账号主体模型**：`accounts` 增加 `realm`（internal / external）与 `actor_kind`（human / agent，法律/社会身份标记）；删除旧 `kind`（personal/sub）与 `parent_id` 父子模型，企业成员关系改由「组织成员」承载。`role=admin` 仅限 internal human；human 的社会身份/联系方式字段为可选，不做强制校验；AI 员工（actor_kind=agent）默认无。
- **员工统一主体**：人类员工与 AI 员工共用同一账号、凭证、会话、登录方式与能力体系；AI 员工就是标准 AI 员工账号（actor_kind=agent、realm=internal），可用能力、可被禁用/重置，普通用户与外部客户暂不可创建/使用 AI 员工。
- **企业管理（全新）**：新增 `orgs`、`org_members`（角色 owner/admin/member，状态 active/…）、`org_capability_grants`、`org_invitations`、`org_creation_requests`（创建组织需管理员审核、默认席位上限 5）；组织是一等实体，一个外部客户可属于多个组织，企业客户＝组织；原 `subaccounts` 收敛为组织成员/席位，能力继承改为从所属组织继承。
- **邮箱**：工作邮箱只服务内部员工（human 与 AI 员工账号）；外部客户不自动开通且不获得工作邮箱；取消邮箱密码跟随 FDE2E 密码（`password_follows_hive`），改为独立邮箱 app password；AI 员工邮箱迁移为标准 AI 员工账号的账号型邮箱（保留邮箱能力，不丢弃）。
- **认证**：人类员工与 AI 员工统一使用账号凭证登录（用户名/密码，首登强改密等既有流程），不单设机器令牌登录分支；公钥/私钥或机器令牌作为后续 additive 选项。
- **员工管理**（原账户管理）：内部人类员工 + AI 员工，统一列表筛选，支持角色/状态/重置/禁用；二级导航纳入「能力分配」（原能力管理）、「邮箱管理」、「邀请注册」。
- **客户管理**：外部客户列表/详情；企业管理（组织列表/详情/成员/角色/席位/组织授权/组织邀请）；散户与企业客户统一视图；支持「线索转客户」（只新增关系，不改 contact-hub 收件箱）；外部注册策略。
- **应用目录与开放状态**：把应用建模为一等实体；状态为 `internal_only | beta | public_off | public_on`（`beta` 支持主体/组织名单），支持迭代下线；应用声明默认权限模板与可授予能力白名单；应用分三类：产品应用（Chat、TokenAPI、Dive、未来接入应用）、集成服务（Bugsink、Skills、Magpie、模型管理等）、业务模块（联系线索等）。
- **权限模板**：持久化「默认能力包」模板（套用一次、显式写入 `capability_grants` 或 `org_capability_grants`），员工/客户/组织/应用/邀请共用；v1 不做实时权限组。种子模板：客户默认、企业席位、内部员工默认、管理员（不可套用给普通账号）。
- **权限边界强制**：新增强 realm 与能力边界检查——external 账号不可进管理面、不可授予内部能力；`capability_definitions` 增加可授予范围（internal/external/both）；为隧道/域名/WebRTC/令牌/邮箱/审计/集成服务等资源接口补齐能力/域门并列出「接口→能力」清单。
- **OIDC**：issuer 统一为 `https://accounts.fde2e.com`（OIDC 归属 accounts，Owner 2026-12-29 裁决）；内部业务（Echo 等）与外部应用（Chat/Dive/TokenAPI）分别注册 client；`oidc_clients` 增加 `realm_scope`（internal/external/both）并回填；旧 issuer 按 Alpha 零兼容一次性切换并验证；chat-web 公共客户端随 accounts issuer 迁移，Chat OIDC exchange 保留。
- **控制台 IA**：管理端 `hive.fde2e.com` 分组为 员工管理 / 客户管理 / 企业管理 / 应用（按产品应用/集成服务/业务模块分类）/ 权限模板 / 系统；用户端 `accounts.fde2e.com` 为扁平一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）+ 登录/注册/忘记密码；共用同一 UI 代码库/壳层按 host 渲染。
- **CLI 命名统一**：所有账号类命令归入 `hive accounts …`，按功能模块分二级子命令（`accounts list|show|create|…`、`accounts grants/templates/apps/customers/orgs …` 等）；不再用 `hive employee|customer` 顶层分组；旧命令按 Alpha 零兼容直接更名，给出逐条迁移表，CLI 生成表与 OpenAPI 同步。
- **配置与运维**：新增/调整配置项（`ACCOUNTS_ORIGIN`、`HIVE_ORIGIN`、`OIDC_ISSUER`、邮箱开关、公开注册策略等），deploy/Hive nginx 增加 accounts 站点与 API 分流、`/.well-known/*` 与 `/oauth/*` 路由、旧 issuer 切换步骤。
- **Phase 2 迁移/撤改（交接 2026-12-29）**：Phase 2 的 `loginType`、`kind='user'`、`hive.fde2e.com` 登录/账号/WebAuthn 页面与 API 折叠到 accounts 域；访问 hive 未登录跳转 `accounts.fde2e.com/?redirectTo=…`；OIDC/issuer 归 accounts；保留 Chat OIDC exchange、chat 配置与 Magpie；`webauthn` spec 宿主改 accounts。

## Capabilities

### New Capabilities
- `account-realms`: 账号 realm（internal/external）、主体类型（human/agent）、统一登录中心与双入口 Host 分流、会话与能力跨域隔离。
- `employee-management`: 内部员工目录，统一人类员工与 AI 员工主体；AI 员工仅 internal realm 可创建。
- `customer-management`: 外部客户列表/详情、客户模板、线索转客户、外部注册策略。
- `org-management`: 企业组织、组织成员与角色、席位、组织能力继承、组织邀请与组织级授权。
- `app-catalog`: 应用目录、发布状态（internal_only/beta/public_on/public_off）与名单、应用能力默认模板与可授予白名单。
- `permission-templates`: 持久化权限模板（能力包）的增删改查、套用与审计、公共模板可见性。

### Modified Capabilities
- `accounts`: 主体模型、登录/注册策略（内部 vs 外部）、会话与凭证、管理面最小能力。
- `tenant-accounts`: 子账号模型收敛为组织成员/席位，能力继承改为组织继承。
- `console-ux`: 管理端与用户端双入口 IA、导航分组、企业管理与停止服务状态页、旧路径收敛。
- `nav-capability`: 双入口导航（管理端 6 分组 admin-only + 用户端扁平能力门），域名管理条目归位应用组/用户端扁平导航。
- `domain-management`: `/domains` 管理端与用户端平价、`/admin/domains` → `/domains`、导航条目归位。
- `hive-cli`: 账号类命令收敛到 `hive accounts …` 模块化子命令、生成表与迁移。
- `oidc-provider`: issuer 改为 accounts 域、client realm_scope 与会话边界；`chat-web` 客户端随 accounts issuer 迁移。
- `oidc-admin-ui`: 管理端 OIDC 应用页展示/编辑 `realm_scope`，账号页「关联的应用」（白话命名）归属 accounts 用户端。
- `hive-env`: 管理员凭据同步满足 realm/actor_kind/role 约束，`pnpm hive:login` 登录 URL 指向 accounts 域。
- `email-identity`: 取消邮箱密码跟随 FDE2E 密码，改为独立 app password；统一登录删除 loginType/kind 分支；外部账号无邮箱身份，外部找回走管理员重置。
- `mail-service`: 工作邮箱仅内部员工与 AI 员工账号；reconciler 不再为外部客户建邮箱；AI 员工邮箱改为账号型。
- `chat-app`: Chat 接入外部客户，移除硬编码的 hive 改密路径提示，改为 accounts 域统一登录/改密。
- `token-api`: 企业成员映射到组织成员，guest 授权码与应用授权的关系。
- `dive-remote-config`: Dive 归为需要 Token/设备凭据的产品应用，受应用目录开放状态约束。
- `auth-worker`: 账号快照字段适配 realm/actor_kind 与组织继承能力。
- `contact-hub`: 子账号继承措辞改为组织继承，权限评估适配新模型。
- `webauthn`: Passkey 登录/凭据管理/登录页宿主改 accounts 域，RP 由 accounts issuer 派生，会话经 SSO 回跳 hive。
- `password-reset`: 邮箱验证码找回限定 accounts 域；external 引导管理员重置。
- `audit-log`: realm/主体/模板/应用发布状态与客户/组织管理变更的审计事件。

## Impact

- **后端（Go）**：迁移（accounts 列与回填、orgs/org_members/org_capability_grants、invite realm/template/org、oidc client realm_scope、mail 账号型迁移、app catalog、permission templates、capability 范围、audit 类型）；HTTP API（账户/客户/组织/应用/模板/员工）；按清单补齐资源接口能力/域门；`hive spec emit` 与 OpenAPI 重新生成。
- **前端（web）**：按 host 渲染管理端/用户端两套壳层；账户管理→员工管理、客户管理、企业管理页、应用页、权限模板页；登录/注册/改密路由适配 accounts 域。
- **部署**：nginx 增加 accounts.fde2e.com 与 API 分流、OIDC 协议端点、证书/会话 cookie 规则；配置项与 env 模板；DNS/alpha 预交付。
- **CLI**：命令树/生成表/文档与迁移表（旧 `hive accounts`、`subaccounts` 等改名或收敛）。
- **规格**：更新上述已有 spec 与新增 6 个 capability 增量。

## Non-Goals

- 不做多租户计费/套餐价格（价格永不入 schema）。
- 不做实时权限组（RBAC group）——v1 仅权限模板一次性套用；组织继承是组织级静态 grants，不是实时组。
- 不强制 AI 员工私钥由 Hive 托管（托管副本作为后续 additive break-glass）。
- 不重写 contact-hub（只加线索转客户关系，不改收件箱模型）。
- 不实现第三方 SSO / 外部身份联邦（后续 additive）；外部自助找回（SMS/真实邮箱）不在本 change，由独立 change 承接。
