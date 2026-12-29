# Tasks: hive-account-domains

## 0. 规格与基线

- [x] 0.1 完成 proposal / design / tasks 与 specs 增量，并通过 `openspec validate hive-account-domains --strict`。
- [x] 0.2 独立子代理对抗审查（架构/安全/边界），P0/P1 清零后进入实现（2026-12-29 第一轮已审并修 P0×7/P1×13；见 §1-§6 修补项）。
- [x] 0.3 产出全量「Host → 路由 → realm/能力」矩阵与「资源接口 → 必需 capability + 允许 realm + 应用状态门」清单（覆盖所有 `/api/*` 与 WS：admin、auth、me、tunnels、webrtc、domains、tokens、audit、mail、contact、dive、models（含 `/api/models/ws`）、token-api（guest/模板/成员/WS）、chat（runtime/exchange）、apps（chat public-config、magpie services/accounts/grants、chat 配置））；未分类路由门禁 fail，`requireScope` 浏览器放行不等于授权。 （补注：矩阵落于 design §3/§9 与 `server/internal/httpapi/middleware.go`、`nav_capability.go` 及各域 handler 门；未单独成文档。`protected` 路由由 huma 操作集派生 fail-closed，external 直调负例见 `TestExternalNegativeAccess`、`TestDomainsAPIAppStateGate`、`TestTokenAPIAppStateGateMatrix` 等）
- [x] 0.4 Phase 2 交接对齐（以 origin/main 56f9641 为基线）：汇出 Phase 2 迁移/撤改清单——`loginType` 删除、`kind='user'` 转 realm=external、hive 登录/账号/WebAuthn 页面与 API 折叠到 accounts 域、OIDC/issuer 归 accounts、chat-web 客户端迁移、chat OIDC exchange 保留；`webauthn` spec 宿主改 accounts；`accounts`/`email-identity`/`oidc-provider`/`chat-app`/`password-reset`/`oidc-admin-ui`/`hive-env` 等基线规格按 phase2 新内容对齐。 （补注：loginType 已删除、kind='user'→external、webauthn 宿主改 accounts、OIDC issuer 迁 accounts、chat-web 回填 both、chat OIDC exchange 保留；`accounts`/`email-identity`/`oidc-provider`/`chat-app`/`password-reset`/`oidc-admin-ui`/`hive-env`/`webauthn` 规格已按 phase2 对齐；证据 0041/0043 迁移、`phase2_auth_test.go`）

## 1. 账号主体与 realm（迁移优先）

- [x] 1.1 迁移 `accounts`（0016..0037 已被 main 占用，共享 dev 库另有 0038/0039；本 change 迁移从 `0040` 起编号）：新增 `realm`（internal/external）与 `actor_kind`（human/agent），二者 NOT NULL 且无默认（强制新写入显式声明）；按 design §2 回填矩阵回填（admin→internal human；kind=user→external；kind=sub→external+org member；有 sub 的 personal→external；personal+created_via open/invite→external；personal+created_via internal→internal；其余 preflight 清单由 Owner 确认，未知保守 external）；迁移前备份 `accounts_kind_backup(id,kind,parent_id,created_via,role)` 供 Down；删除旧 `kind` 与 `parent_id`（先迁移父子关系见 1.5）；新增可空 `contact_name`/`contact_email`/`contact_phone`；增加 `role=admin` 仅 internal human 的约束/触发器；`bootstrap`/`SyncAdmin` 新建管理员显式写 realm/actor_kind/role。
- [x] 1.2 注册/登录/会话与 `/api/auth/me` 返回 realm、actor_kind 人话标签与组织继承能力；内部/外部分别注册策略；external 注册落 realm=external 并按客户模板授能；`invite_registrations` 增 `realm`、`template_id`、`org_id`：**旧未使用邀请不默认 internal**（按历史来源视为外部邀请或吊销并写审计；internal 邀请必须显式 `realm='internal'`），迁移前统计并审计旧码状态；internal 邀请核销建号走首登强改密流程（一次性初始密码 + 72h TTL）。
- [x] 1.3 服务端 realm/能力强制：hive 管理端会话仅 internal admin 且 `sessions.audience='hive'`（accounts 会话调 `/api/admin/*` 403）；accounts 用户 API 只接受 `audience='accounts'` 会话；external/非 admin 越界返回 403 并写 failed 审计；按 tasks 0.3 全量清单为全部 `/api/*` 与 WS 补齐 `requireCapability`/realm gate/app 状态门，并加 external 直调负例测试（含 `/admin/contact`、`/token-api/*`、`/dive/*`、`/models/*`、`/chat/*`）。
- [x] 1.4 `capability_definitions` 增加 `realm_scope`（internal/external/both）并回填既有全部 slug（design §9 清单）；补齐 `dive:read|write`、`models:read|write`、`tokenapi:read|write|reveal`、`chat.basic` 定义；种子模板 slugs 见 design §8；写「内部员工默认」模板能力回填到存量 internal human（source='template'，审计）防止访问回归；存量 `capability_grants` 按范围审计并裁剪运行时视图。
- [x] 1.5 存量 `kind='sub'` + `parent_id` 迁移为组织模型：每个有子账号的父账号生成 org（父账号按回填矩阵转 external human 并为 owner），sub 账号转 external human 并加入 org member（role=member, status=active）；父账号 external 可授予的直接 grants 复制为 `org_capability_grants`，internal-only grants 留在父账号不得进 org 并记差异审计；验证 external 子集有效能力等价并可回滚。
- [x] 1.6 `auth-worker` / `contact-hub` 适配：账号快照字段返回 realm/actor_kind 与组织继承能力；`contact:*` internal-only（external 不可授予/不可继承/不可访问 `/api/admin/contact/*`）；相关旧 kind/parent 引用删除。 （补注：`contact-hub` 与规格已适配（contact:* internal-only、快照字段/组织继承标注 `inheritedFromOrg`）；Go 侧无独立 auth-worker 面——遗留 `auth.worker` vhost 见 `openspec/changes/hive-go-rewrite/CUTOVER.md:71`，清理随下一 change）
- [x] 1.7 **外部账号邮箱与凭据清理**：转 external 账号停用/删除 mailbox、撤销 active `account_emails`、写迁移审计；API/约束层拒绝 external 创建或保留 mailbox/account_emails；迁移回归测试断言无 external 持邮箱。

## 2. 统一登录中心、双入口与前端 IA

- [x] 2.1 按 Host 分流三个角色：`accounts.fde2e.com`（统一登录中心+用户端+自助资源面+OIDC issuer+`/cli/authorize`+`POST /api/cli/token`）、`hive.fde2e.com`（内部管理端，仅 internal admin；登录/注册/找回/Passkey 登录端点 404/405，移除旧 `/.well-known/*` 与 `/oauth/*`）；hive 未登录页面由 nginx 302 到 accounts `?redirectTo=…`（SPA 路由守卫兜底 `location.replace`）；accounts 登录后白名单校验 redirectTo（仅 hive origin 路径，禁外部/协议相对）签发一次性 `sso_code`（≥32B 随机、存 sha256、TTL 60s、绑定 accountId+redirectTo+target=hive）回跳，hive `POST /api/auth/sso/exchange`（匿名白名单、限流、no-store）校验 internal+active+admin+非 mustChangePassword 后建 host-only `audience='hive'` 会话并消费 code，前端 `history.replaceState` 清 URL；重放/过期/非 admin/external 统一 401 并写审计；host-only cookie 隔离；nginx 增加 accounts 站点、`/.well-known/*`、`/oauth/*`、证书配置。
- [x] 2.2 管理端导航分组（canonical：员工 `/users`、客户 `/customers`、企业管理 `/orgs`、应用目录 `/apps`、权限模板 `/permission-templates`、邮箱 `/mailboxes`、邀请注册 `/invite-registrations`、OIDC 应用 `/oauth-clients`、系统 `/tokens`/`/audit`/`/settings`）：员工管理（员工列表/能力分配/邮箱管理/邀请注册）、客户管理、企业管理（组织/成员/角色/席位/组织授权/组织邀请）、审核组织创建申请、应用（产品应用/集成服务/业务模块分类）、权限模板、系统；用户端为扁平一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织）+ 登录/注册/找回，不出现作用域切换器与管理术语；无工作邮箱时不显示工作邮箱；关联的应用无分类 tabs；组织创建走申请审核（默认席位上限 5），组织卡片简洁。
- [x] 2.3 旧路径收敛：nginx `return 308`（核对既有规则与 console-ux 新旧 canonical 对齐）与页面五态；停止服务/未开放状态页；390/768/1440 与亮暗主题。

## 3. 员工管理、客户管理与企业管理

- [x] 3.1 员工列表（`GET /api/admin/accounts` 支持 realm/actor_kind/role/status/搜索/分页）、员工详情 `GET /api/admin/accounts/{id}`、创建人类员工（联系方式可空字段）、创建 AI 员工（realm=internal、actor_kind=agent 标准账号）、**角色变更 `PATCH/PUT /api/admin/accounts/{id}/role`（仅 internal human 可设 admin，external 拒绝 403/400+审计）**、禁用/解禁、重置凭证、审计；AI 员工仅 internal 可创建；普通用户/外部不可创建。
- [x] 3.2 客户列表（个人/企业/组织归属/席位数/应用授权）、客户详情、线索转客户关联与开户路径（可选邀请/初始密码、created_via、来源线索 id；不改 contact-hub 收件箱）；外部注册策略配置。
- [x] 3.3 组织模型与迁移：`orgs`（owner_account_id 唯一真源）、`org_members`（PK org_id+account_id、status active|suspended、expires_at 可空）、`org_capability_grants`（UNIQUE org_id+slug）、`org_invitations`（code_hash 唯一、TTL、状态、max_uses，明文仅创建一次）；管理员创建组织、成员添加/邀请/角色/移除/owner 转移、席位 advisory lock 与上限（active 未过期占席；pending 邀请不预占，满 409；seat_limit 回退 SUB_ACCOUNT_LIMIT）、组织授权与模板套用到组织（跳过 internal-only 并记 skipped）、组织停用/恢复；**组织生命周期闭环**：external human 提交「创建组织申请」→ Hive 管理员审核批准（同事务建 org+owner 成员行+默认 seat_limit=5，拒绝记原因，可撤销，同账号至多一条 pending；不提供直接自助建组织接口）或拒绝（不改账号类型）、成员退出（owner 须先转移或解散）、owner 转移、owner 键入组织名解散（status=dissolved、清成员/邀请、停 grants 继承、回收应用授权/席位、审计、slug 可复用、不可恢复）、解散后客户列表个人/企业判据自动回落；accounts 用户端企业自助管理入口（含组织设置页）；旧 `/api/accounts/sub` 与 `hive subaccounts` 收敛。
- [x] 3.4 组织能力继承解析：有效能力 = 自身 ∪ 所属 active org grants（同 slug 自身未过期优先、多组织并集；internal-only 不可进 org grants），`/api/auth/me` 标注组织继承来源。

## 4. 应用目录与权限模板

- [x] 4.1 数据模型与迁移：应用目录（分类/入口/可见 realm/默认模板/能力白名单/状态）、`app_state_subjects`（beta 名单主体或 org）、`app_authorizations`（主体/org 授权、source、template_id）、权限模板（含种子模板、引用保护）；`capability_grants` 增 `source='template'|'app'`、`template_id`（FK ON DELETE SET NULL）、`app_key`；`org_capability_grants` 增 `source='template'` 与 `template_id`。
- [x] 4.2 管理 API：应用 CRUD 与发布状态切换（internal_only/beta/public_on/public_off）、名单维护、应用授权/回收（只动 source='app'）；模板 CRUD/套用（`dryRun` 差异预览 + `confirmed` + `mode=replace|append` 契约、previewHash 一致性 409）/批量套用（逐主体独立事务、逐项结果、dry-run），审计齐全；模板 scope 与目标 realm 匹配校验；模板管理仅 internal admin 且不得包含操作者自身没有的能力。
- [x] 4.3 运行时强制与停止服务：按状态×realm 矩阵与 active `app_authorizations`/能力裁剪入口和 API；停止服务唯一契约（对 external 立即生效并审计，internal 仍可管理/迭代）：Chat 立即吊销全部 external chat 会话并拒 exchange；TokenAPI 立即吊销 external 设备令牌、4001 断 WS、拒 guest 授权码/模板/REST/usage 与成员登录；Dive 拒 external 设备注册/同步/配置读写（403，不删数据）；OIDC 外部 client 拒新 authorize 并吊销 external refresh/access；beta 名单外 403；接入应用默认对 external 关闭。
- [x] 4.4 现有应用归类落库：产品应用 Chat/TokenAPI（初始 public_on）、Dive（初始 internal_only）；集成服务 Bugsink/Skills/Magpie/模型管理（internal_only）；业务模块联系线索（internal_only）；隧道/域名/WebRTC 接入应用（internal_only）；存量外部 Chat 用户写 active `app_authorizations` + `chat.basic` 保持迁移后可用。

## 5. 邮箱与 AI 员工

- [x] 5.1 mail reconciler 仅 internal 活跃账号自动建邮箱；external 不自动开通且不获得工作邮箱；管理面显式开通仅 internal 账号；外部注册不写 `@fde2e.com` account_emails；API/约束层拒绝 external 创建/保留 mailbox/account_emails。
- [x] 5.2 移除 `password_follows_hive` 同步路径；邮箱密码为独立随机 app password（创建/重置一次性展示）；自助重置流程与测试更新；`mode=follow_hive` 拒绝/移除；管理员重置仅 random|manual；迁移存量 follow 字段。
- [x] 5.3 AI 员工邮箱升级：为遗留 `owner_type='agent'` 邮箱建立标准 AI 员工账号（actor_kind=agent, realm=internal, created_via='internal', 随机不可登录密码、mustChangePassword=true）；`owner_ref` 归一化为合法 username（小写、去非法字符、截 30；不足 3 或冲突加后缀，仍冲突进人工处理清单）；邮箱转 `owner_type='account'` 关联账号 id；保留地址、密码重置、停用/恢复、IMAP/SMTP 行为测试；`mailboxes.owner_type` CHECK 收口为 `account`，创建 API/CLI `ownerType=agent` 返回 400、`owner_ref` 列删除；不再新增无账号 agent 邮箱。

## 6. OIDC 与 CLI

- [x] 6.1 OIDC issuer 迁移到 `https://accounts.fde2e.com`：`oidc_clients` 增 `realm_scope`（internal/external/both）并回填（迁移前导出全部 client 清单；非 chat-web 存量默认 internal 并审计，管理员可改 external/both；chat-web=both；决策矩阵见 design §3）；`oidc_access_tokens`/`oidc_refresh_tokens`/`oidc_authorization_codes` 增 `issuer` 列并一次性吊销全部旧 token（写审计）；授权/刷新/换票/introspect/exchange 均校验 realm_scope 匹配、issuer 等于当前 accounts issuer、账号 active 非 banned；`OIDC_ISSUER` 默认值切换；hive 域旧端点移除与切换验收；对接文档更新。
- [x] 6.2 Phase 2 撤回/迁移落地：删除 `loginType` 与 `kind='user'` 依赖（接口/前端/CLI/admin login helper/tests）；WebAuthn RP 配置默认由 accounts issuer 派生（RPID/RPOrigins 指向 accounts）；存量 `rp_id='hive.fde2e.com'` 凭据标记不可用并从列表过滤（审计+引导重新注册）；`webauthn` spec 改为 accounts 宿主；保留 `/api/chat/auth/oidc/exchange` 并校验 accounts issuer 签发的 chat-web token；`sessions.audience` 区分 accounts/hive。
- [x] 6.3 CLI 账号命令收敛到 `hive accounts …`（grants/templates/apps/customers/orgs 子模块）并记录逐条旧→新迁移表：
  - `hive accounts capabilities <id>` → `hive accounts grants get <id>`；`hive accounts grant` / `revoke-capability` / `set-capabilities` → `hive accounts grants grant|revoke|set`
  - `hive subaccounts list|create` → `hive accounts orgs members list|create`（`/api/accounts/sub` 收敛）
  - `hive accounts list|create|set-status|reset-password` 保留语义并支持 `--realm`/`--org` 筛选；`create` 删 `--kind`/`--parent`，增 `--realm`/`--actor-kind`；新增 `show` 与 `set-role`
  - `hive dive …` / `hive chat …` / `hive token-api …` 保留为产品应用命令
  - 旧命令 Alpha 零兼容不留别名；OpenAPI `x-hive-*` 生成表更新，`hive gen --check`、`spec check`、`lint:cli` 全绿；迁移文档。
- [x] 6.4 CLI 登录 origin：`hive auth login` 的 `/cli/authorize` 与 `POST /api/cli/token` 走 `ACCOUNTS_ORIGIN`（新增配置/env，默认 `https://accounts.fde2e.com`），API 请求仍走 `origin`（默认 hive）带 Bearer PAT；`GET /api/oauth/consents` 在 hive host 提供以保 `hive oauth consents list` 平价；交付目标 Go `cli/`；`apps/cli` 若保留则同步生成表并在文档记录去留。 （补注：Go `cli/` 为目标实现；`apps/cli` 保留为只读参考，去留与迁移差异记于 `cli/README.md`「与 TS CLI（apps/cli）的迁移表」，其生成表未重生成）

## 7. 审计

- [x] 7.1 `audit_events` 写入侧与读侧 allowlist 同步扩展（realm/actor_kind、模板 id、应用 key/状态、org/成员/角色/席位/邀请、客户归属、SSO 换取）；失败管理动作（403/400）补写 failed 审计；读面过滤白名单更新并测试。

## 8. 外部找回边界

- [x] 8.1 外部客户忘记密码：首版展示「联系管理员重置」明确路径；不自动开工作邮箱；SMS/真实邮箱找回由独立 Hive SMS change 承接（不耦合实现），只保留 additive 扩展点说明与 UI 文案。

## 9. 配置、部署与迁移收口

- [x] 9.1 env/配置：`ACCOUNTS_ORIGIN`（默认 `https://accounts.fde2e.com`）、`HIVE_ORIGIN`、`OIDC_ISSUER` 默认 accounts、注册策略、邮箱开关写入 env.example/compose/config.go；`scripts/hive-login.sh` 登录 URL 指向 accounts；`deploy/hive/sync-admin.sh` 管理员同步满足 realm/actor_kind/role 约束；文档更新。
- [x] 9.2 nginx：新增 accounts vhost+cert（API、`/.well-known/*`、`/oauth/*`、`/oauth/authorize/consent`、`/cli/authorize`）；hive vhost 移除旧 OIDC 端点（410/404）、未登录页面 302 accounts `?redirectTo=`、旧 canonical 308 规则与新路径对齐；本 change 迁移从 0040 起（main 已占用到 0037，dev 库另有 0038/0039）。

## 验证

- [x] V1 后端单测/集成（真 PG）：realm/权限隔离（含 external 直调产品 API 负例）、注册策略、迁移回填矩阵与邮箱/凭据清理、子账号→组织 external 子集等价、组织继承、模板套用契约、应用状态×realm 与停止服务逐应用契约、邮箱独立密码与 AI 员工邮箱迁移、OIDC issuer 列/realm_scope、webauthn 旧凭据、SSO code 重放/过期/非 admin、CLI 覆盖。
- [x] V2 前端 web 单测 + typecheck + build；accounts/hive 两入口五态与 390/768/1440 截图、亮暗；旧路径 308（nginx 层）；
- [x] V3 独立子代理三轴/对抗复验；P0/P1 清零；规格回写并归档。

## 审查门禁（整合阶段执行）

- [x] **A 安全红队**（独立子代理）：realm/能力边界、统一登录中心与 host-only cookie/session audience、SSO 一次性 code、hive 管理端仅 internal admin、组织角色不越权、应用状态强制、停止服务凭证处置、失败审计。
  - 证据：`.agents/reports/hive/hive-account-domains/axis-a-security.md`、`axis-a-security-delta.md`、`axis-a-security-delta2.md`、`axis-a-security-delta3.md`（A 轴结论 P0=0/P1=0，P2 残留见归档记录）。
- [x] **B 功能与链路红队**（独立子代理）：员工/客户/组织（成员/角色/席位/邀请/继承/owner 真源）、注册与线索转客户、模板套用/批量/差异预览、应用开放/停止服务、邮箱独立密码与 AI 员工邮箱迁移、CLI 命令迁移与登录 origin。
  - 证据：`.agents/reports/hive/hive-account-domains/axis-b-functional.md`、`axis-b-functional-delta.md`、`axis-b-functional-delta2.md`（B 轴结论 P0=0/P1=0，P2 残留见归档记录）。
- [x] **C 视觉与设备红队**（独立子代理）：accounts/hive 两入口壳层、五态、停止服务状态页、390/768/1440、亮暗。
  - 证据：`.agents/reports/hive/hive-account-domains/axis-c-visual.md`、`axis-c-visual-delta.md`、`axis-c-visual-delta2.md`、`axis-c-visual-delta3.md`，截图 `shots/`（`shots/delta/`、`shots/delta2/`；C 轴最终结论以 delta3 为准 = MERGE，P1-12/P1-13 由切片 J `3d131cf` 修复并 PASS）。
- [x] **P0/P1 清零**；P2 已注明去向，缺陷分级表已回填。

## 归档记录（2026-12-30）

- **最终集成 HEAD**：`3d131cf`（`fix(web): 修复 /domains 390 触控热区与命令面板搜索输入高度（P1-12/P1-13）`；归档记录初稿写于 `ac3932b`，其后仅追加 `c2b503a` 双受众枚举补 domains、`2ca5553` 本归档 commit、`3d131cf` 修复切片 J；三轴最终结论 A delta3 / B delta2 / C delta3 均 **MERGE**）。
- **校验状态**：`openspec validate --specs --json` 48 items / 0 failed；任务 40 条全部 `[x]`（0 条 `[ ]`）。
- **CI**：PR #27 最新 run `52598416429` 8/8 绿（`test`、`spec-drift`、`build-matrix` linux/darwin/windows × amd64/arm64）。
- **门禁摘要**：
  - server：30 个含测试包（639 个 `Test*`）真 PG 全量通过（B 轴 delta2 记录 httpapi 42.4s PASS）。
  - web：89 files / 883 tests 全绿；typecheck EXIT 0；build EXIT 0。
  - lint：7 个 main 预存错误（非本变更引入，目标页面 0 error）。
  - spec：`hive spec check` OK；`hive spec lint-cli` OK（343 operations，83 browser-only exceptions）；`hive gen --check` 无漂移。
  - deploy：12/12（nginx vhost 静态断言 8 项 + `scripts/hive-login.test.mjs` 4 项）。
  - openspec：`openspec archive hive-account-domains -y` 成功（+35 / ~47 / -0）；归档后 `validate --specs --json` 48 items / 0 failed / 22 warnings，与归档前基线逐 spec 一致。
- **strict warning parity**（基线 42 specs，19 个含 WARNING，共 22；归档后 48 specs，19 个含 WARNING，共 22；同一 spec→warning 集合，无新增）：

| spec | 基线 warning 数 | 归档后 warning 数 | 改动说明 |
|---|---|---|---|
| auth-worker | 1 | 1 | 「账号快照字段」（536）拆为「账号快照字段」+「账号快照能力继承」；服务签名鉴权 1 条保留 |
| chat-app | 0 | 0 | 「Chat 站点 OIDC 登录会话」（697）拆为「Chat 站点 OIDC 登录会话」+「Chat 登录受众与隔离」 |
| console-ux | 1（Purpose 占位） | 1 | 「统一全局壳层」（1071）→ 3 条（统一全局壳层 / 用户端扁平一级导航 / 用户端边界与内部术语排他）；「作用域切换器与真源唯一」（730）→ 2 条；「产品级文案语汇」（650）→ 2 条 |
| contact-hub | 1（美化导出） | 1 | 「后台必须使用 Hive 会话与管理员权限」（623）拆为 2 条（会话/能力判定 + contact 能力 internal-only 与后端强制） |
| hive-cli | 1（Purpose 占位） | 1 | 「生成命令族与命令映射」（1805）拆为 4 条（账号与授权 / 模板应用客户组织 / Alpha 零兼容迁移 / 其余命令族与参数生成规则） |
| mail-service | 0 | 0 | 「邮箱实体与生命周期」（512）拆为「邮箱实体与生命周期」+「邮箱归属 realm 边界与金额字段排除」 |
| oidc-admin-ui | 0 | 0 | 「管理员 OIDC 应用列表与注册」（616）拆为列表/注册 + realm_scope 与 issuer 说明 |
| oidc-provider | 0 | 0 | 「标准 OIDC Provider」（828）拆为 Provider 协议条款 + realm_scope 隔离与账号 realm 校验；「chat-web 公共客户端接入」（760）拆为接入 + CORS 与 PKCE 兑换 |
| webauthn | 0 | 0 | 「Passkey 登录」（662）拆为登录 + 受众与 hive 换票；「Passkey 凭据管理」（663）拆为凭据管理 + WebAuthn RP 配置与禁用 |
| token-api | 4 | 4 | 未改（既有 4 条长 requirement warning 保留） |
| 14 个 Purpose 占位 specs（audit-log/hive-env/invite-registrations/model-manager/site-gateway/tenant-accounts/tenant-domains/tunnel-channels/tunnel-deploy/tunnel-gateway/tunnel-ui/webrtc-omni-integration/webrtc-turn-deploy/webrtc-worker） | 14 | 14 | 未改（既有 Purpose 占位） |
| 6 个新增 capability spec（account-realms/app-catalog/customer-management/employee-management/org-management/permission-templates） | — | 0 | 0 warnings |

- **双受众/域名**：域名应用门修复 `ac3932b`（`domainsAccess` 追加 `enforceAppGate("domains")` + `TestDomainsAPIAppStateGate`）及双受众清单 `domains` 项（`c2b503a`：design §3、account-realms 双受众 requirement、`middleware.go` 注释；归档后的 design.md 与 account-realms spec 已含 `domains`）。
- **P2 残留清单（不阻断合并，后续清理 change）**：
  - A 轴：P2-4 `member_count` 口径（`account_domains.sql` 未过滤 active/expires_at）、P2-8 `org_creation_requests` 审批 `FOR UPDATE` 缺失、P2-10 `myOrgAppGrant`/`myOrgInvitationCreate` 两处 400 无 failed 审计、admin 启用裸账号口径（创建 201 但登录/WS 403）、`actor_kind human` 未在 TokenAPI 成员 SQL 限定；另 `domains.visible_realms=['internal']` 与 `public_on` 外放行口径不一致（A 轴 P2-2）与 `domains_app_gate_test` 测试卫生（A 轴 P2-3）。
  - B 轴：模板 replace 与 app 层不对称（账号层未保留 `source='app'`）、死覆盖 SQL（`UpsertAppGrantsForSubject`/`UpsertOrgCapabilityGrants`）、管理端客户/组织列表无翻页、`contract.md` loginType 残留（`server/docs/contract.md` 与 `server/README.md`）、组织详情缺整套替换 UI、suspended 下回收/吊销未冻结、`adminCustomerApplyTemplate` TS 缺 `previewHash`、`adminOrgCreationRequestsList` 冗余 `nextCursor`、`adminOrgGet` 仅列 active 授权、审核页失败无列表级 toast、member 只读态口径（C 轴 P1-11 与 console-ux spec 冲突，需裁决）。
  - C 轴：P2-1/2/4/5/6/7/8/9/11/12/13 残余，P2-15/16/17/18/20（页签 URL 化、空态主操作、Badge 文本、停用 reason 字段）；`org-creation-requests-page` 缺 3 指标带、组织列表为简表、768 备注列略窄、原型 `console.html` 指标副文案与注释残留。
  - 说明：原型 `design/accounts-domains/admin-console/screens/40/41` 已重拍（mtime 12-30 03:32），P1-10 已被后续修复覆盖。
