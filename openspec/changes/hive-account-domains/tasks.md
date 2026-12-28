# Tasks: hive-account-domains

## 0. 规格与基线

- [ ] 0.1 完成 proposal / design / tasks 与 specs 增量，并通过 `openspec validate hive-account-domains --strict`。
- [ ] 0.2 独立子代理对抗审查（架构/安全/边界），P0/P1 清零后进入实现。
- [ ] 0.3 产出「Host → 路由 → realm/能力」矩阵与「资源接口 → 必需 capability + 允许 realm」清单（见 design §3/§6.2）。

## 1. 账号主体与 realm（迁移优先）

- [ ] 1.1 迁移 `accounts`：新增 `realm`（默认 internal 回填）、`actor_kind`（human/agent）、`account_kind`（由旧 `kind` 迁移 personal/sub）、`org_id`；新增 human 社会身份/联系方式字段（可空，agent 空）；增加 `role=admin` 仅 internal human 的约束/触发器；存量回填矩�阵：既有账号一律 realm=internal，admin 保持 internal human，`kind=sub`→`account_kind=sub`，记录回填审计；提供可回滚 Down。
- [ ] 1.2 注册/登录/会话与 `/api/auth/me` 返回 realm、actor_kind 人话标签；内部/外部分别注册策略；external 注册落 realm=external 并按客户模板授能；`invite_registrations` 增加 `realm`、`template_id` 并回填存量（默认 internal）。
- [ ] 1.3 服务端 realm/能力强制：管理 API 仅 internal admin；external 越界返回 403 并写 failed 审计；按 design §6.2 清单为 tunnels/domains/webrtc/tokens/audit/mail/内部集成服务补齐 `requireCapability`/realm gate，并加负例测试。
- [ ] 1.4 `capability_definitions` 增加可授予范围列（internal/external/both）并回填既有 30+ slug；补齐 Chat/TokenAPI/Bugsink/Skills/Contact 等应用能力 slug 与四个种子模板的 slug 清单；存量 `capability_grants` 按范围审计并裁剪运行时视图。

## 2. 双入口与前端 IA

- [ ] 2.1 按 Host 分流两个入口壳层：`hive.fde2e.com` 管理端、`accounts.fde2e.com` 用户端；host-only cookie 隔离；nginx 增加 accounts 站点、`/.well-known/*` 与 `/oauth/*` 直达 API、证书配置。
- [ ] 2.2 管理端导航分组：员工管理（员工列表/能力分配/邮箱管理/邀请注册）、客户管理、应用、集成服务、系统；用户端导航（我的账户/已授权应用等）；明确普通 internal 员工使用 hive 非管理面。
- [ ] 2.3 旧路径收敛/308 与页面五态；停止服务/未开放状态页；移动端与亮暗主题。

## 3. 员工管理与客户管理

- [ ] 3.1 员工列表（human/agent 筛选、角色、状态、搜索/分页）、创建（含 human 联系方式字段）、禁用、重置凭证、审计；AI 员工仅 internal 可创建；普通用户/外部不可创建 AI 员工。
- [ ] 3.2 客户列表（个人/企业、企业主账号与席位数、应用授权）、企业席位子账号开通/继承、客户归属 org。
- [ ] 3.3 `orgs` 表与 CRUD（企业客户：name、owner_account_id 主账号、成员/席位上限，org 维度 beta 名单可选）；线索转客户关联（新增关联字段/表 + 开户路径：可选发送邀请/初始密码、created_via、来源线索 id；不改 contact-hub 收件箱）；外部注册策略配置；客户模板套用。

## 4. 应用目录与权限模板

- [ ] 4.1 数据模型与迁移：应用目录（分类/入口/可见 realm/默认模板/能力白名单/状态/beta 名单）、权限模板（含种子模板、引用保护）；`capability_grants` 增加 `source='template'` 与模板 id 追溯（或审计 meta）。
- [ ] 4.2 管理 API：应用 CRUD 与发布状态切换（internal_only/beta/public_on/public_off）、名单维护、模板 CRUD/套用（整套替换 + 差异预览 + 显式合并追加）/批量套用（逐主体独立事务、逐项结果、dry-run），审计齐全；模板管理仅 internal admin 且不得包含操作者自身没有的能力。
- [ ] 4.3 运行时强制：按发布状态与授权裁剪入口和 API；停止服务返回可读错误并按应用凭证处置契约（Chat/TokenAPI/OIDC 既有会话吊销或拒绝续期并审计）；beta 名单外拒绝；接入应用默认对 external 关闭。

## 5. 邮箱与 AI 员工

- [ ] 5.1 mail reconciler 仅 internal 活跃账号自动建邮箱；external 不自动开通且不获得工作邮箱；管理面显式开通仅按内部策略；外部注册不写 `@fde2e.com` account_emails。
- [ ] 5.2 移除 `password_follows_hive` 同步路径；邮箱密码为独立随机 app password（创建/重置一次性展示）；自助重置流程与测试更新；`mode=follow_hive` 拒绝/移除；管理员重置仅 random|manual；迁移存量 follow 字段。
- [ ] 5.3 AI 员工邮箱归属统一为账号型（或明确遗留 owner_type=agent 去留并迁移），保留 IMAP/SMTP 与停用/恢复测试。

## 6. OIDC 与 CLI

- [ ] 6.1 OIDC issuer 迁移到 `https://accounts.fde2e.com`：`oidc_clients` 增加 `realm` 列并回填存量 client；按 realm 注册/授权约束与测试（外部 client 拒 internal、内部 client 拒 external）；`OIDC_ISSUER` 默认值切换；旧 issuer 失效/切换步骤与验收；对接文档更新。
- [ ] 6.2 CLI 账号命令收敛到 `hive accounts …`（含 grants/templates/apps/customers/subaccounts 子模块）；在 tasks 记录逐条旧→新迁移表：`hive accounts list|create|reset-password|set-status` 保留语义、`hive accounts capabilities <id>` → `hive accounts grants …`、`hive accounts grant|revoke-capability|set-capabilities` 去留、`hive subaccounts list|create` → `hive accounts subaccounts …`、`hive domains …` 实际不存在命令族修正；OpenAPI `x-hive-*` 生成表更新，`hive gen --check`、`spec check`、`lint:cli` 全绿；旧命令清理与迁移文档。

## 7. 审计

- [ ] 7.1 `audit_events` 写入侧与读侧 allowlist 同步扩展（realm/actor_kind、模板 id、应用 key/状态、org/客户归属）；失败管理动作（403/400）补写 failed 审计；读面过滤白名单更新并测试。

## 验证

- [ ] V1 后端单测/集成（真 PG）：realm/权限隔离、注册策略、迁移回填、模板、应用状态与凭证处置、邮箱、OIDC、CLI 覆盖。
- [ ] V2 前端 web 单测 + typecheck + build；两入口五态与移动端截图；旧路径 308。
- [ ] V3 独立子代理三轴/对抗复验；P0/P1 清零；规格回写并归档。

## 审查门禁（整合阶段执行）

- [ ] **A 安全红队**（独立子代理）：realm/能力边界、跨域 cookie、管理 API 403、应用状态强制、失败审计。
  - 证据：待填（`.agents/reports/<group>/<slice>/gates/axis-a-*`）。
- [ ] **B 功能与链路红队**（独立子代理）：员工/客户/企业席位、注册、模板套用/批量、应用开放/停止服务、邮箱独立密码、CLI 命令迁移。
  - 证据：待填。
- [ ] **C 视觉与设备红队**（独立子代理）：两入口壳层、五态、停止服务状态页、390/768/1440、亮暗。
  - 证据：待填。
- [ ] **P0/P1 清零**；P2 已注明去向，缺陷分级表已回填。
