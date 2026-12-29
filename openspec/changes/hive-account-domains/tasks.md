# Tasks: hive-account-domains

## 0. 规格与基线

- [ ] 0.1 完成 proposal / design / tasks 与 specs 增量，并通过 `openspec validate hive-account-domains --strict`。
- [ ] 0.2 独立子代理对抗审查（架构/安全/边界），P0/P1 清零后进入实现。
- [ ] 0.3 产出「Host → 路由 → realm/能力」矩阵与「资源接口 → 必需 capability + 允许 realm」清单（见 design §3/§9）。
- [ ] 0.4 Phase 2 交接对齐（以 origin/main 56f9641 为基线）：汇出 Phase 2 迁移/撤改清单——`loginType` 删除、`kind='user'` 转 realm=external、hive 登录/账号/WebAuthn 页面与 API 折叠到 accounts 域、OIDC/issuer 归 accounts、chat-web 客户端迁移、chat OIDC exchange 保留；`webauthn` spec 宿主改 accounts；`accounts`/`email-identity`/`oidc-provider`/`chat-app` 等基线规格按 phase2 新内容对齐。

## 1. 账号主体与 realm（迁移优先）

- [ ] 1.1 迁移 `accounts`（迁移编号与在飞的 Hive SMS `0034/0035` 协调，排在已合并最大编号之后）：新增 `realm`（存量默认 internal 回填）、`actor_kind`（human/agent）；删除旧 `kind` 与 `parent_id`（先迁移父子关系见 1.5）；新增可空 `contact_name`/`contact_email`/`contact_phone`；增加 `role=admin` 仅 internal human 的约束/触发器；提供可回滚 Down。
- [ ] 1.2 注册/登录/会话与 `/api/auth/me` 返回 realm、actor_kind 人话标签与组织继承能力；内部/外部分别注册策略；external 注册落 realm=external 并按客户模板授能；`invite_registrations` 增加 `realm`、`template_id`、`org_id` 并回填存量（默认 internal）。
- [ ] 1.3 服务端 realm/能力强制：hive 管理端会话仅 internal admin；external/非 admin 越界返回 403 并写 failed 审计；按 design §9 清单为 tunnels/webrtc/tokens/audit/mail/内部集成服务/管理面补齐 `requireCapability`/realm gate，并加负例测试。
- [ ] 1.4 `capability_definitions` 增加可授予范围列（internal/external/both）并回填既有全部 slug；补齐 Chat/TokenAPI/Dive/Contact 等应用能力 slug 与种子模板 slug 清单；存量 `capability_grants` 按范围审计并裁剪运行时视图。
- [ ] 1.5 存量 `kind='sub'` + `parent_id` 迁移为组织模型：每个有子账号的父账号生成 org（父为 owner），sub 账号转 external human 并加入 org member（role=member, status=active）；把父账号的直接 grants 复制为 org_capability_grants 以保证有效能力等价；验证迁移前/后有效能力一致并可回滚。
- [ ] 1.6 `auth-worker` / `contact-hub` 适配：账号快照字段返回 realm/actor_kind 与组织继承能力；contact-hub 权限评估改为成员经 active org 继承；相关旧 kind/parent 引用删除。

## 2. 统一登录中心、双入口与前端 IA

- [ ] 2.1 按 Host 分流三个角色：`accounts.fde2e.com`（统一登录中心+用户端+自助资源面+OIDC issuer）、`hive.fde2e.com`（内部管理端，仅 internal admin）；hive 通过 accounts 登录换取 host-only 会话；不接受密码直输/external/非 admin；host-only cookie 隔离；nginx 增加 accounts 站点、`/.well-known/*` 与 `/oauth/*` 直达 API、证书配置。
- [ ] 2.2 管理端导航分组（canonical：员工 `/users`、客户 `/customers`、企业管理 `/orgs`、应用目录 `/apps`、权限模板 `/permission-templates`、邮箱 `/mailboxes`、邀请注册 `/invite-registrations`、OIDC 应用 `/oauth-clients`、系统 `/tokens`/`/audit`/`/settings`）：员工管理（员工列表/能力分配/邮箱管理/邀请注册）、客户管理、企业管理（组织/成员/角色/席位/组织授权/组织邀请）、应用（含产品应用与集成服务分类）、权限模板、系统；用户端导航（我的账号/已授权应用/原自助资源面）。
- [ ] 2.3 旧路径收敛/308 与页面五态；停止服务/未开放状态页；移动端与亮暗主题。

## 3. 员工管理、客户管理与企业管理

- [ ] 3.1 员工列表（actor_kind/role/status/搜索/分页）、创建人类员工（联系方式可空字段）、创建 AI 员工（标准 AI 员工账号）、禁用/解禁、重置凭证、审计；AI 员工仅 internal 可创建；普通用户/外部不可创建。
- [ ] 3.2 客户列表（个人/企业/组织归属/席位数/应用授权）；线索转客户关联与开户路径（可选邀请/初始密码、created_via、来源线索 id；不改 contact-hub 收件箱）；外部注册策略配置。
- [ ] 3.3 组织模型与迁移：`orgs`、`org_members`、`org_capability_grants`、`org_invitations`；管理员创建组织、成员添加/邀请/角色/移除、席位锁与上限（seat_limit 回退 SUB_ACCOUNT_LIMIT）、组织授权与权限模板套用到组织、组织封禁；accounts 用户端的企业自助管理入口；旧 `/api/accounts/sub` 与 `hive subaccounts` 收敛。
- [ ] 3.4 组织能力继承解析：有效能力 = 自身 ∪ 所属 active org grants（同 slug 自身未过期优先、多组织并集），`/api/auth/me` 标注组织继承来源。

## 4. 应用目录与权限模板

- [ ] 4.1 数据模型与迁移：应用目录（分类/入口/可见 realm/默认模板/能力白名单/状态/beta 主体或 org 名单）、权限模板（含种子模板、引用保护）；`capability_grants` 与 `org_capability_grants` 增加 `source='template'` 与模板 id 追溯。
- [ ] 4.2 管理 API：应用 CRUD 与发布状态切换（internal_only/beta/public_on/public_off）、名单维护、模板 CRUD/套用（整替 + 差异预览 + 合并追加）/批量套用（逐主体独立事务、逐项结果、dry-run），审计齐全；模板管理仅 internal admin 且不得包含操作者自身没有的能力。
- [ ] 4.3 运行时强制与停止服务：按发布状态与授权裁剪入口和 API；停止服务返回可读错误并按应用凭证处置契约（Chat 吊销/拒绝续期外部 chat 会话、TokenAPI 拒新登录/WS 并断开或拒绝续连、Dive 拒新设备注册/同步、OIDC 外部 client 拒绝新授权与 refresh 处理）并审计；beta 名单外拒绝；接入应用默认对 external 关闭。
- [ ] 4.4 现有应用归类落库：产品应用 Chat/TokenAPI/Dive；集成服务 Bugsink/Skills/Magpie/模型管理；业务模块联系线索；为每个应用声明默认权限模板、白名单与初始发布状态（Dive 默认状态按管理员配置）。

## 5. 邮箱与 AI 员工

- [ ] 5.1 mail reconciler 仅 internal 活跃账号自动建邮箱；external 不自动开通且不获得工作邮箱；管理面显式开通仅 internal 账号；外部注册不写 `@fde2e.com` account_emails。
- [ ] 5.2 移除 `password_follows_hive` 同步路径；邮箱密码为独立随机 app password（创建/重置一次性展示）；自助重置流程与测试更新；`mode=follow_hive` 拒绝/移除；管理员重置仅 random|manual；迁移存量 follow 字段。
- [ ] 5.3 AI 员工邮箱升级：为遗留 `owner_type='agent'` 邮箱建立标准 AI 员工账号（actor_kind=agent, realm=internal），邮箱转 `owner_type='account'` 关联账号 id；保留地址、密码重置、停用/恢复、IMAP/SMTP 行为测试；不再新增无账号 agent 邮箱。

## 6. OIDC 与 CLI

- [ ] 6.1 OIDC issuer 迁移到 `https://accounts.fde2e.com`：`oidc_clients` 增加 `realm_scope`（internal/external/both）并回填存量 client（含 `chat-web`）；按 realm_scope 授权约束与测试（外部 client 拒 internal、内部 client 拒 external）；`OIDC_ISSUER` 默认值切换；旧 issuer 失效/切换步骤与验收；对接文档更新。
- [ ] 6.3 Phase 2 撤回/迁移落地：删除 `loginType` 与 `kind='user'` 依赖（接口/前端/CLI/admin login helper/tests）；hive 未登录访问 302 `accounts.fde2e.com/?redirectTo=…` 并实现一次性 code 回调换取 hive host-only 会话；WebAuthn RP 配置默认由 accounts issuer 派生（RPID/RPOrigins 指向 accounts）；`webauthn` spec 改为 accounts 宿主；保留 `/api/chat/auth/oidc/exchange` 并校验 accounts issuer 签发的 chat-web token。
- [ ] 6.2 CLI 账号命令收敛到 `hive accounts …`（grants/templates/apps/customers/orgs 子模块）并记录逐条旧→新迁移表：
  - `hive accounts capabilities <id>` → `hive accounts grants get <id>`；`hive accounts grant` / `revoke-capability` / `set-capabilities` → `hive accounts grants grant|revoke|set`
  - `hive subaccounts list|create` → `hive accounts orgs members list|create`（`/api/accounts/sub` 收敛）
  - `hive accounts list|create|set-status|reset-password` 保留语义并支持 `--realm`/`--org` 筛选
  - `hive dive …` / `hive chat …` / `hive token-api …` 保留为产品应用命令
  - 旧命令 Alpha 零兼容不留别名；OpenAPI `x-hive-*` 生成表更新，`hive gen --check`、`spec check`、`lint:cli` 全绿；迁移文档。

## 7. 审计

- [ ] 7.1 `audit_events` 写入侧与读侧 allowlist 同步扩展（realm/actor_kind、模板 id、应用 key/状态、org/成员/角色/席位/邀请、客户归属）；失败管理动作（403/400）补写 failed 审计；读面过滤白名单更新并测试。

## 8. 外部找回边界

- [ ] 8.1 外部客户忘记密码：首版展示「联系管理员重置」明确路径；不自动开工作邮箱；SMS/真实邮箱找回由独立 Hive SMS change 承接（不耦合实现），只保留 additive 扩展点说明与 UI 文案。

## 验证

- [ ] V1 后端单测/集成（真 PG）：realm/权限隔离、注册策略、迁移回填与子账号→组织等价、组织继承、模板、应用状态与凭证处置、邮箱独立密码与 AI 员工邮箱迁移、OIDC realm_scope、CLI 覆盖。
- [ ] V2 前端 web 单测 + typecheck + build；accounts/hive 两入口五态与移动端截图；旧路径 308。
- [ ] V3 独立子代理三轴/对抗复验；P0/P1 清零；规格回写并归档。

## 审查门禁（整合阶段执行）

- [ ] **A 安全红队**（独立子代理）：realm/能力边界、统一登录中心与 host-only cookie、hive 管理端仅 internal admin、组织角色不越权、应用状态强制、失败审计。
  - 证据：待填（`.agents/reports/<group>/<slice>/gates/axis-a-*`）。
- [ ] **B 功能与链路红队**（独立子代理）：员工/客户/组织（成员/角色/席位/邀请/继承）、注册与线索转客户、模板套用/批量、应用开放/停止服务、邮箱独立密码与 AI 员工邮箱迁移、CLI 命令迁移。
  - 证据：待填。
- [ ] **C 视觉与设备红队**（独立子代理）：accounts/hive 两入口壳层、五态、停止服务状态页、390/768/1440、亮暗。
  - 证据：待填。
- [ ] **P0/P1 清零**；P2 已注明去向，缺陷分级表已回填。
