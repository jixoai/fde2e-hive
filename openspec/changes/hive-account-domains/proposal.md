# Proposal: hive-account-domains

## Why

Hive 目前只有一套账号模型，直接把「企业内部员工」与「外部产品客户」混在 `accounts` 里：`role=admin` 控制管理面、`kind=personal|sub` 表达子账号、开放注册默认开放给所有人、`mail reconciler` 给所有活跃账号自动建工作邮箱。结果：

- TokenAPI 为了给外部用户使用，绕出 `guest` 授权码；Chat 站点直接校验 Hive 账密，却硬编码提示「先到 hive.fde2e.com 改密码」——外部客户走不通；
- `hive.fde2e.com`（内部中控台）与外部产品没有身份边界；客户若进同一 API，大量资源接口只做 `requireSession`、未做能力门，所谓「窄权限」只是前端隐藏；
- AI 员工与人类员工共用账密暗示着 AI 员工可被管理员拿密码冒充、可进浏览器会话，语义模糊；
- 「账户管理」这个词同时指内部员工治理和外部客户治理；「能力分配」夹在管理组中，未与主体类型、应用授权关联；应用（Chat / TokenAPI / Magpie…）各自的开放状态和默认授权没有统一承载。

现在要把账号内核、两个入口、两类主体和应用授权一次理顺，避免先做成一套再推倒。

## What Changes

- **一个仓库、两个入口**：同一后端/数据库，按 Host 分流——`accounts.fde2e.com` 是用户端（统一账号中心/OIDC issuer），`hive.fde2e.com` 是管理端（内部员工中控台）。
- **账号主体模型**：`accounts` 增加 `realm`（internal / external），把旧 `kind` 拆为 `actor_kind`（human / agent，法律/社会身份标记）与 `account_kind`（personal / sub，子账号/企业席位）；`role=admin` 仅限 internal human；`accounts` 增加可选 `org_id`（企业）。Alpha 零兼容一次性迁移，不保留旧 `kind` 语义。
- **员工统一主体**：人类员工与 AI 员工共用同一账号、凭证、会话、登录方式与能力体系；`actor_kind` 仅作为法律/社会身份标记（人类员工须有明确社会身份与联系方式字段，AI 员工默认无），不作为技术认证分支。AI 员工能力仅向 internal realm 开放，普通用户与外部客户暂不可创建/使用 AI 员工。
- **邮箱**：工作邮箱只服务内部员工；外部客户不自动漂移开通邮箱；取消邮箱密码跟随 Hive 密码（`password_follows_hive`），改为独立邮箱 app password。
- **认证**：人类员工与 AI 员工统一使用账号凭证登录（用户名/密码，首登强改密等既有流程），不单设机器令牌登录分支；公钥/私钥或机器令牌作为后续 additive 选项。
- **员工管理**（原账户管理）：内部人类员工 + AI 员工，统一列表筛选，支持角色/状态/重置/禁用；二级导航纳入「能力分配」（原能力管理）、「邮箱管理」、「邀请注册」。
- **客户管理**：新增外部客户列表/详情，支持散户与企业（企业主账号 + 子账号席位），支持「线索转客户」（只新增关系，不改 contact-hub）。
- **应用目录与开放状态**：把应用建模为一等实体；状态为 `internal_only | beta | public_off | public_on`（`beta` 支持名单），支持迭代下线；应用声明默认权限模板与可授予能力白名单；应用分三类：产品应用（Chat、TokenAPI、未来接入应用）、集成服务（Bugsink、Skills、Magpie 等上游集成）、业务模块（联系线索等）。
- **权限模板**：持久化「默认能力包」模板（套用一次、显式写入 `capability_grants`），员工/客户/应用/邀请共用；v1 不做实时权限组。种子模板：客户默认（应用基础能力）、企业席位、内部员工默认、管理员（不可套用给普通账号）。
- **权限边界强制**：新增 realm 与能力边界检查——external 账号不可进管理面、不可授予内部能力；`capability_definitions` 增加可授予范围（internal/external）；现有资源接口（隧道/域名/WebRTC/令牌/邮箱/审计）补齐能力门。
- **OIDC**：issuer 统一为 `https://accounts.fde2e.com`；内部业务（Echo 等）与外部应用分别注册 client；会话 cookie 按 host-only；提供旧 issuer 迁移方案（Alpha 零兼容）。
- **控制台 IA**：管理端 `hive.fde2e.com` 分组为 员工管理 / 客户管理 / 应用 / 集成服务 / 系统；用户端 `accounts.fde2e.com` 为我的账号、已授权应用、注册、忘记密码等；共用同一 UI 代码库/壳层按 host 渲染。
- **CLI 命名统一**：所有账号类命令归入 `hive accounts …`，按功能模块分二级子命令（`accounts list|show|create|…`、`accounts capabilities …`、`accounts templates …`、`accounts apps …`、`accounts customers …` 等）；不再用 `hive employee|customer` 顶层分组；旧命令按 Alpha 零兼容直接更名，CLI 生成表与 OpenAPI 同步。
- **配置与运维**：新增/调整配置项（`ACCOUNTS_ORIGIN`、`HIVE_ORIGIN`、`OIDC_ISSUER`、邮箱开关、公开注册策略等），deploy/Hive nginx 增加 accounts 站点与 API 分流。

## Capabilities

### New Capabilities
- `account-realms`: 账号 realm（internal/external）、主体类型（human/agent）、双入口 Host 分流、会话与能力跨域隔离。
- `employee-management`: 内部员工目录，统一人类员工与 AI 员工主体；AI 员工仅 internal realm 可创建。
- `customer-management`: 外部客户列表/详情/企业席位、客户模板、线索转客户、外部注册策略。
- `app-catalog`: 应用目录、发布状态（internal_only/beta/public_on/public_off）与名单、应用能力默认模板与可授予白名单。
- `permission-templates`: 持久化权限模板（能力包）的增删改查、套用与审计、公共模板可见性。

### Modified Capabilities
- `accounts`: 主体模型、登录/注册策略（内部 vs 外部）、会话与凭证、管理面最小能力、子账号承载。
- `tenant-accounts`: 子账号归入企业席位，能力继承保留，外部账号子账号边界。
- `console-ux`: 管理端与用户端双入口 IA、导航分组、作用域与页面归属、旧路径收敛。
- `hive-cli`: 账号类命令收敛到 `hive accounts …` 模块化子命令、生成表与迁移。
- `oidc-provider`: issuer 改为 accounts 域、按 realm 注册 client 与会话边界。
- `email-identity`: 取消邮箱密码跟随 Hive 密码，改为独立 app password；外部账号不绑定邮箱身份。
- `mail-service`: 工作邮箱仅内部员工；reconciler 不再为外部客户建邮箱；外部客户无邮箱服务。
- `chat-app`: Chat 接入外部客户，移除硬编码的 hive 改密路径提示，改为 accounts 域统一登录/改密。
- `token-api`: 企业子账号成员与客户账号的映射、guest 授权码与应用授权的关系。
- `audit-log`: realm/主体/模板/应用发布状态与客户管理变更的审计事件。

## Impact

- **后端（Go）**：迁移（accounts 新列 actor_kind/account_kind/realm/org 与回填、capability 范围、app catalog、permission templates、orgs、invite realm/template、oidc client realm、audit 类型）；HTTP API（账户/客户/应用/模板/员工）；所有现有 `requireSession` 的资源接口补齐能力/域门；`hive spec emit` 与 OpenAPI 重新生成。
- **前端（web）**：按 host 渲染管理端/用户端两套壳层；账户管理→员工管理、客户管理页、应用页、权限模板页；登录/注册/改密路由适配 accounts 域。
- **部署**：nginx 增加 accounts.fde2e.com 与 API 分流，证书/会话 cookie 规则；配置项与 env 模板；DNS/alpha 预交付。
- **CLI**：命令树/生成表/文档与迁移表（旧 `hive accounts` 改名）。
- **规格**：更新上述已有 spec 与新增 5 个 capability 增量。

## Non-Goals

- 不做多租户计费/套餐价格（价格永不入 schema）。
- 不做实时权限组（RBAC group）——v1 仅权限模板一次性套用。
- 不强制 AI 员工私钥由 Hive 托管（托管副本作为后续 additive break-glass）。
- 不重写 contact-hub（只加线索转客户关系，不改收件箱模型）。
- 不实现第三方 SSO / 外部身份联邦（后续 additive）。
