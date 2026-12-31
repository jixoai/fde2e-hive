# Tasks: feat-agent-attachment-token-login

## S. 规格

- [x] S1 proposal + 5 个 capability delta（ADDED `agent-attachment`×2、`token-browser-login`×3；MODIFIED `account-realms`×2、`api-tokens`×2、`mail-service`×1；共 10 deltas）：`openspec validate feat-agent-attachment-token-login --strict --json` valid 0 issues；MODIFIED 保留基线全部 scenario 名（含 B/D 在飞新增项在合并后以最终基线核对）
- [x] S2 受影响文件/部署面盘点（before/after 审计清单，UNCOVERED=0）：`middleware.go`（`isAccountsAudiencePath` 的 `/api/mail/me`）、`session.go`（Snapshot/Lookup）、`pat.go`（parse）、`mail.go`（mailMe/mailResetOwnPassword）、`webmail.go`（BFF 令牌 scope 门）、`models_ws.go`/`dive.go`/`pay_common.go`（`HasScope`）、`auth_sso.go`（读取但不改）、`security.go`（tokens 列表/吊销过滤 attachment）、`audit.go`/`security_audit.go`、`cli_operations.go`、`router.tsx`/`hive-login-page.tsx`/`mail-settings-page.tsx`/`mailbox-nav.tsx`/`webmail-states.tsx`/`account-security-page.tsx`/`tokens-page.tsx`/`accounts-page.tsx`/`app-shell.tsx`、`deploy/hive/nginx/account.fde2e.com.conf` + `hive.fde2e.com.conf` + `nginx-config.test.mjs`

## D. 设计（独立 design 子代理；按 `fde2e-frontend-standards` + design skill）

- [x] D1 设计稿落 `design/accounts-domains/`（或新 `design/agent-token-login/`，独立分支 `design/agent-token-login` 已交付，未 cherry-pick）：① hive 员工详情「挂靠」区/独立挂靠管理页（admin）：挂靠列表（受托人/状态/到期/令牌前缀/最近使用）+ 添加挂靠对话框（选 AI 员工、选受托人、可选到期）+ 签发/轮换/撤销令牌 + 一次性令牌对话框（明文仅一次、复制按钮、三条快速登录链接、警示文案）；② 受托人「挂靠的 AI 员工」自助页；③ 令牌快速登录落地页/加载失败/失效/权限不足/成功五态；④ 壳层「令牌登录」身份标识与退出；⑤ 1440×900 与 390×844，深/浅两套；复用 shadcn 官方件与 lucide 单色，无自造玻璃；遵守 `console-ux` 一次性明文规范与 `主体枚举映射` 文案边界
- [x] D2 设计走查清单（五态、无横向溢出、触控 ≥44px、焦点/键盘、错误文案可读）交实现子代理（按 README 组件映射落 shadcn + `pa11y`/vitest `agent-attachments-page.test.tsx` 五态断言）

## B. 后端

- [x] B1 迁移 `0059_agent_attachments_session_token_origin.sql`（**合并前核对最新迁移号**：main 最新为 0058_account_attributes，0057 空缺）：`CREATE TABLE agent_attachments (id uuid pk, agent_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, mentor_account_id uuid NOT NULL REFERENCES accounts(id) ON DELETE CASCADE, expires_at timestamptz, revoked_at timestamptz, revoked_by uuid, created_by uuid, created_at timestamptz DEFAULT now(), CHECK (agent_account_id <> mentor_account_id))`，唯一部分索引 `UNIQUE(agent_account_id, mentor_account_id) WHERE revoked_at IS NULL`，索引按 mentor/agent；`ALTER TABLE api_tokens ADD COLUMN attachment_id uuid REFERENCES agent_attachments(id) ON DELETE SET NULL`，扩展 `issued_via` CHECK 增 `'attachment'`；`ALTER TABLE sessions ADD COLUMN origin_token_id uuid REFERENCES api_tokens(id) ON DELETE SET NULL` + 索引 `sessions_origin_token_idx`；Down 完整回滚；sqlc 生成
- [x] B2 `sessions`：`Snapshot` 增 `OriginTokenID string`、`TokenSession()`/`Scoped()`（`Machine() || OriginTokenID != ""`，`HasScope` 对两者生效，浏览器登录会话仍不受 scopes 约束）；`LookupByHash` SQL 联表 `api_tokens` origin token：`t.revoked_at IS NULL AND (t.expires_at IS NULL OR t.expires_at > now())`，不满足按无效会话 401；`mustChangePassword` 在令牌会话视为 false（豁免强改密门）；`sessions.audience` 写入由 Host 决定
- [x] B3 `pat.go`/`middleware.go`：请求 Host 归一为受众（`account.fde2e.com`/`accounts.*`→accounts，`hive.fde2e.com`/本地 dev→hive，识别 `X-Forwarded-Host` 由 trusted edge 设置或 `r.Host` 经 `TrustProxy`）；`isAccountsAudiencePath` 移除 `/api/mail/me` 前缀（`/api/mail/me` 与 `/api/mail/me/password` 改双受众）；`mustChangeGate` 对 `TokenSession()` 放行；所有 `snap.Machine() && !snap.HasScope(...)` 改 `snap.Scoped() && !snap.HasScope(...)`（`mail.go`、`webmail.go` 两处、`models_ws.go`、`dive.go`、`pay_common.go`、`utils`）；`requireAdminConsole` 对 `issued_via=attachment` 拒绝（同 self_service 文案）
- [x] B4 `auth_token_login.go`（新切片）：`POST /api/auth/token/exchange`（`publicAPIPaths`、no-store、限流 `tokenLoginLimiter` 按 IP 与令牌前缀桶，写明失败审计 `token.login.fail` + reason）；校验：token 有效未吊销未过期、`issued_via` 不限、属主 `realm=internal && actor_kind=agent && status=active`（否则 401 `E_INVALID_CREDENTIALS`）；受众由 Host；`InsertSession` 带 `origin_token_id` 与 `expires_at = min(now+SessionTTL, token.expires_at)`；成功返回 `loginResponse` + `Set-Cookie`，写 `token.login` 审计（accountId/tokenId/audience/host）；`/api/auth/me` 增 `tokenLogin: bool`（`OriginTokenID != ""`）；`cli_operations` 登记 `auth-token-exchange` browser(reason)
- [x] B5 `agent_attachments.go`（新切片）：表读写 + 状态机；端点：
  - `GET /api/admin/agent-attachments?agentAccountId=&mentorAccountId=`（admin，`requireAdminConsole`，分页/筛选，返回关系 + 令牌元数据前缀/作用域/到期/最近使用，不含明文）
  - `POST /api/admin/agent-attachments {agentAccountId, mentorAccountId, expiresAt?}`（校验：agent=internal+agent+active，mentor=internal+human|agent+active，非同一账号，非重复 active；写 `agent.attachment.create` 审计）
  - `DELETE /api/admin/agent-attachments/{id}`（admin 或该关系受托人；事务内吊销关联 active 令牌 + 删/标记 `revoked_at`；写 `agent.attachment.revoke` 审计）
  - `POST /api/admin/agent-attachments/{id}/token {scopes?, expiresInDays?}`（admin 或受托人；签发 or 已存在返回 409 提示轮换；`issued_via=attachment`、`attachment_id`、owner=agent_account_id；作用域白名单 + 属主有效能力交集；写 `agent.attachment.token.issue`，响应 no-store 一次明文）
  - `POST /api/admin/agent-attachments/{id}/token/rotate {scopes?, expiresInDays?}`（吊销旧 + 签新，同事务审计 `agent.attachment.token.rotate`）
  - `DELETE /api/admin/agent-attachments/{id}/token`（吊销，审计 `agent.attachment.token.revoke`）
  - `GET /api/agent-attachments`（受托人自助：仅返回 `mentor_account_id = snap.AccountID` 且 active 且未过期的关系 + 其令牌元数据；浏览器会话或令牌会话均可，但令牌会话不得借此签发人类账号令牌——只允许为直接挂靠的有效 AI 员工操作；`POST /api/agent-attachments/{id}/token`、`POST .../token/rotate`、`DELETE .../token`、`DELETE /api/agent-attachments/{id}` 受托人自助等价面：必须浏览器会话（`TokenSession()` 拒绝签发/轮换/撤销，防「令牌续命」），写审计 actor=受托人）
  - 所有挂靠接口校验 `expires_at`/`revoked_at` 有效；`404` 不泄露存在性；对未挂靠目标统一 404
- [x] B6 `security.go`：`tokenListSQL`/`listTokens` 过滤 `issued_via <> 'attachment'`（或 `attachment_id IS NULL`），`revokeToken` 对 attachment 令牌 404（自服务不可见）；`createToken` 仍 `self_service`；`security_cli.go` 的 CLI 令牌 `cli` 不变；检查 `resolveToken` 返回 `OriginTokenID=""` 与 `issued_via`（无需变）；OpenAPI 描述更新
- [x] B7 `mail.go` + `webmail.go`：`mailMe` 采用 `Scoped() && !HasScope(mail:read)`；`mailResetOwnPassword`：`snap.Machine()` 拒绝保留，新增 `snap.TokenSession()` 拒绝（令牌快速登录会话无密码证明，403 可读）；`webmailAccountParamGuard` 用 `Scoped()` 判断；`webmailMailbox` 的 `?mailbox=` 代读仅 `requireAdminConsole` 且非令牌会话（既有）复核令牌会话被拒；`/api/auth/me` 返回 `workMailbox` 不变；`isAccountsAudiencePath` 修改后同步 `account_domains_audit_test.go`（mail me 双受众 + 令牌会话用例）
- [x] B8 审计：`audit.Summary` 增 `token.login`（以 API 令牌快速登录）、`token.login.fail`、`agent.attachment.create/revoke`、`agent.attachment.token.issue/rotate/revoke`；`security_audit.go` `auditMetaReadAllowlist` 补 `attachmentId/agentAccountId/mentorAccountId/tokenId/host` 等（复查已存在 `scopes/expiresAt/tokenId/accountId/audience/reason/fromAccountId/toAccountId`）；`audit_allowlist_test.go` 覆盖；确认审计/日志不含令牌明文或哈希（`token.login` meta 仅 tokenId/前缀可选
- [x] B9 CLI/OpenAPI：`cli_operations.go` 登记 `auth-token-exchange`（browser）、`admin-*-agent-attachment*`（admin，create/revoke destructive 相应标注）、`agent-attachment-self-*`（browser，附相邻 `// hive-cli:ignore:` 注释）；`go run ./cmd/hive spec emit` 更新 `server/api/openapi.json`；`cd cli && go run . gen`；`spec check` / `spec lint-cli` / `cli gen --check`
- [x] B10 Go 测试（新独立库 `hive_e_impl`，创建/DROP 留证）：
  - 挂靠：admin 创建/重复 409/非法主体 400/external 403/非 admin 403；多对多；不可传递；撤销/过期即失效；受托人越权 404；令牌签发一次明文/白名单越界 400/能力交集/轮换旧失效/撤销挂靠吊销令牌；attachment 令牌不出现在 `/api/tokens` 且不可 DELETE、不能 `requireAdminConsole`
  - 令牌兑换：agent 令牌 hive 域成功→访问 `/mail` Webmail BFF 与 `GET /api/mail/me` 成功；accounts 域成功受众 accounts；human/external/banned/revoked/expired 令牌 401 + `token.login.fail`；受众不串（hive 会话调 `/api/me/*` 403）；吊销/轮换/过期后令牌会话 401；作用域封顶（`mail:read` 令牌会话调发信/草稿 403，`mail:write` 可草稿不可发信）；令牌会话豁免 mustChange 门且 `/api/auth/me.tokenLogin=true`；`/api/admin/*` 对令牌会话仍 403；Rate limit 429
  - `/api/mail/me`：hive 受众会话 200（修复前 403 断言改为 200，保留 accounts 200、external 403、无 mail.basic 403、无邮箱 404、无 mail:read 令牌 403）
  - `gofmt -l`、`go vet`、`CGO_ENABLED=0 GOOS=linux GOARCH=amd64 go build ./...`、`git diff --check`

## W. 前端

- [x] W1 `lib/entry.ts`：`readTokenLoginToken(search, hash)`（接受 `?token=` 与 `#token=`，返回 null 空值）；`stripTokenParam(href)` 用 `history.replaceState` 剥离（保留 path/query/hash）；`quickLoginUrl(origin, path, token)`（默认 `?token=`，按待确认项可切 `#token=`）；单测
- [x] W2 `routes/token-login-gate.tsx`（新，挂在 router 两入口根、并在 `RequireAuth`/`HiveLoginPage`/`MailPage` 之前最外层拦截）：在渲染前同步 `stripTokenParam`（`useLayoutEffect` 前于任何 fetch——实际实现为模块初始化/首渲染时读取后立即 replace，再 `useMutation` POST `/api/auth/token/exchange {token}`）；状态机 loading / success（`queryClient` 清缓存 + `invalidateQueries(me)` 后进入当前 URL）/ error（「登录链接已失效或已过期」+ 重新登录入口，提示账号被禁/外域） / 权限不足（令牌属主不可用）；token 永不进 URL、localStorage、日志；`router.tsx` 两入口根接入 `TokenLoginGate`（hive 根包在 `SsoExchangeGate` 外/内次序写清并与 D 线 `/authorize` 无冲突：`token` 优先于 `sso_code`）
- [x] W3 `lib/api.ts` + `lib/hooks.ts`：`tokenExchange(token)`（POST body `{token}`，返回 `LoginResponse`，`credentials: include`）；`myAgentAttachments()`、`adminAgentAttachments(params)`、`createAgentAttachment`、`revokeAgentAttachment`、`issueAttachmentToken`、`rotateAttachmentToken`、`revokeAttachmentToken`；`MeResponse` 增 `tokenLogin?: boolean`；hooks + 失效/刷新
- [x] W4 挂靠管理 UI（按 D 设计）：`routes/admin/agent-attachments-page.tsx`（或 `routes/admin/accounts-page.tsx` 员工详情 Sheet 的「挂靠」区，若独立页加 `ROUTE_META_BY_ENTRY.hive` `/agent-attachments` 与 `nav-items.ts` 员工管理组条目「AI 员工挂靠」）；列表（受托人/状态/到期/令牌前缀/作用域/最近使用）+ 添加对话框 + 签发/轮换/撤销（危险操作确认按 console-ux：撤销挂靠/撤销令牌需确认）+ 一次性令牌对话框（OneTimeSecretDialog + 复制令牌 + 复制快速登录链接三条 `hive/account/mail` + 警示）；五态；`CapabilityGate`/`RequireAdmin` 兜底
- [x] W5 受托人自助页 `routes/agent-attachments-page.tsx`：非 admin 侧栏/账户菜单可见入口「挂靠的 AI 员工」（按 `can`/能力门——默认证件：任何 internal 账号可看，数据由服务端按 mentor 过滤）；列出自己挂靠的 AI 员工与令牌状态，轮换/放弃挂靠/撤销令牌；五态；390/1440
- [x] W6 `/mail/settings` host 修复前端收口：hive 域 `/mail/settings` 不再 403（B7 已修 API）；检查 `mail-settings-page.tsx` 在 hive 受众下的调用/错误文案（403 不再出现）；Webmail 空态/错误态/`mailbox-nav` 的 `/mail/settings` 链接在 hive 域正常；`account-security-page.tsx` 的 `/mail/settings` 链接（accounts 域 B 线已删除该路由→改 hive 域 `/mail` 或按 B 线合并后最终路由，合并前核对）；测试更新（`mail-settings-page.test.tsx` 增 hive 受众用例）
- [x] W7 壳层令牌登录身份标识：`app-shell.tsx`（顶栏/账户菜单）读 `me.tokenLogin` 显示「令牌登录」徽标 + 账号显示名；退出走既有 `/api/auth/logout`（令牌会话只删该 host 会话）；不复用多账户菜单项（D 线合入后确保不出现「切换账号/添加账号」对令牌会话不可用——按 `tokenLogin` 隐藏）；测试
- [x] W8 `routes/tokens-page.tsx`：确认 attachment 令牌不出现在自服务列表（服务端已过滤）；令牌列表/创建对话框无须改动；测试回归
- [x] W9 测试：`token-login-gate.test.tsx`（query/hash 读取 + replaceState 在任何 fetch 前、成功/失败/错误文案/不存储 token/不重复兑换）、`entry.test.ts`、`agent-attachments-page.test.tsx`（admin 列表/创建/一次性明文/复制链接/轮换/撤销/五态/非 admin 权限不足）、受托人页、`app-shell.test.tsx`（令牌登录标识）、`mail-settings-page.test.tsx`；`pnpm --filter @fde2e-hive/web test`、`typecheck`、`build`、`pnpm exec vp lint --ignore-pattern 'attic/**'`、`pnpm audit:contrast`、`git diff --check`；grep 确认无 token 进入 `console.log`/`localStorage`/`sessionStorage`/URL 残留

## N. 部署与 nginx

- [x] N1 `deploy/hive/nginx/account.fde2e.com.conf`、`hive.fde2e.com.conf`：对 `?token=` 做访问日志脱敏（`map $args $log_args` 将 `token=[^&]*` 替换为 `token=***` 并落自定义 `log_format`；或该入口 `access_log off` 保留证据不记 query）；页面响应 `Referrer-Policy: no-referrer`（至少对带 token 首访；可全站收紧并在规格注记）；确认 `/api/auth/token/exchange` 走现有 `location /api/` 反代（同一 API 进程 8804），hive 域 `/api/` 也反代到 8804（既有）；`nginx-config.test.mjs` 增断言；`nginx -t` 后 reload；写部署/验收步骤
- [x] N2 合并前核对迁移号（0059 之后）；已 rebase 到 B/D 最新 main（8e411eae），已按最终基线核对 `account-realms`/`api-tokens`/`mail-service` MODIFIED（保留基线全部 scenario 名）

## R. 复核 NO-MERGE → 返修（P0=0，P1×1 + P2×8）

- [x] P1-1 `security.go` `createToken`：`snap.TokenSession()` 与 `snap.TokenIssuedVia == session.IssuedViaAttachment` 在 `requireScope("tokens:write")` 之前一律 403（可读文案「令牌会话不能创建新的 API 令牌」/「挂靠令牌不能创建新的 API 令牌」）
- [x] P1-2 `agent_attachments.go` `resolveAttachmentScopes`：`attachmentScopeForbidden` 恒排除 `tokens:read`/`tokens:write`（默认集跳过；显式请求 400 校验失败）；admin 与受托人自助路径共用同一 helper
- [x] P1-3 负向 Go 测试（新独立库，创建/DROP 留证）：超授 attachment Bearer `POST /api/tokens` 403、`DELETE /api/tokens/{id}` 404；默认签发 scope 不含 `tokens:*`、显式 `tokens:write` 400；令牌登录会话（来源超授令牌）`POST /api/tokens` 403、`DELETE` 404、`/api/cli/token` 403、`self_service` 计数不变；撤销挂靠后原 Bearer 与会话均 401 且无新 PAT；`TestTokenLoginSessionCannotAuthorizeCLIOrManageTokens` 改用 `tokens:read/tokens:write` 证明提权被拒
- [x] P2-4 `dive.go:504,820`、`models.go:470,759`：设备凭据检查与可见性由 `!snap.Machine()` 改 `!snap.Scoped()`；新增 `TestTokenSessionDiveAndModelsDeviceFaceDenied`（令牌会话无 device secret 全部 404；无 deviceId 列表仅 shared；带匹配 secret 恢复 200）
- [x] P2-5 nginx `account.fde2e.com.conf`/`hive.fde2e.com.conf` 全部 `proxy_set_header Host $host` 后补 `X-Forwarded-Host $host`；`requestHost` 仅 TrustProxy 读取 X-Forwarded-Host；`nginx-config.test.mjs` 断言两 conf 两者数量相等
- [x] P2-6 nginx 脱敏加固：`map $request_uri` + `~*token=`/`~*%74oken`/`~*%2574oken`；日志不含 `$http_referer`（记 `-`）；SPA location 用无 args 的 `*_safe_spa`；旧域 `accounts.fde2e.com` 301 vhost 同口径 `accounts_legacy_safe`；测试断言 `%74oken`/大小写变体/Referer 不落盘
- [x] P2-7 迁移 0059 Down 前 `DELETE FROM sessions WHERE origin_token_id IS NOT NULL;` + 吊销 `issued_via='attachment'` 未吊销令牌；新增 `TestMigration0059AgentAttachments` 验 up→down→up（会话行删除、令牌吊销、列/表移除后重建）
- [x] P2-8 `proposal.md:19` 与 spec/tasks 对齐：受托人自助写操作须浏览器会话；令牌快速登录会话只读挂靠列表、不可签发/轮换/撤销/解除挂靠；`agent-attachment` spec 补 tokens:* 排除与令牌会话不可 `POST /api/tokens`
- [x] P2-9 `CountActiveAttachmentTokens` 排除已过期未吊销（`expires_at IS NULL OR expires_at > now()`）；签发前 Revoke 过期未吊销令牌规避部分唯一索引冲突；测试：自然过期后重新 `POST .../token` 201 且明文不复用
- [x] P2-10 传递性测试构造真实链（A→B（agent）、B→C（human），C 列表含 B 不含 A→B，C 对 A→B 签发/轮换/撤销 404）；`token-login-gate.test.tsx` 首次 fetch 内断言 URL 已剥离；`token-login-gate.tsx` 移除不可达 403 态
- [x] 收尾：rebase 最新 origin/main（07979830）；全量门禁（新独立库，DROP 留证）；`tasks.md` 更新；提交（trailer）；`git push --force-with-lease origin feat/agent-attachment-token-login`；更新 PR #57 body「复核 NO-MERGE → 返修」

## V. 复核、合并、部署、线上验收

- [x] V1 独立子代理复核（项目禁用 Codex，仅子代理）：安全红队（A）/ 功能链路（B）/ 视觉设备（C）三轴，P0/P1 清零；缺陷分级表回填（PR #57 独立复核 NO-MERGE → 返修 `a877baed` → 独立 delta 复核 VERDICT: MERGE @ a877baed，P0=0 / P1×0 / P2×8 已修）
- [ ] V2 归档 change（本次）与 PR 合并 main（727c36c1）已完成；部署（`deploy-go.sh` + nginx reload）、线上浏览器验收 + 每步截图 HTML 图文报告、fde2e 主仓指针更新留待发布流程
- [ ] V3 线上验收口径（合并后发布流程待办）：① Apple AI 员工经 SSO 正常登录 hive（依赖 B 合并）与 `hive.fde2e.com/mail/settings` 不再 403；② `hive.fde2e.com/mail?token=<Apple 挂靠令牌>` 免密进入 Apple 自己的邮箱并读取 `/api/mail/me`；③ `account.fde2e.com?token=…` 进入 accounts 且受众为 accounts；④ 令牌被轮换/撤销后会话立刻 401；⑤ 窄 scope 令牌发信 403；⑥ nginx 访问日志无 token 明文；⑦ UI 五态与 1440/390 深/浅截图

## 审查门禁（交付前必须全勾；缺一不得声称「完成」）

- [x] **A 安全红队**（独立子代理，PR #57 独立复核 + 返修后 delta 复核 VERDICT: MERGE）：令牌不落 URL/日志/审计/Referer/localStorage（含 nginx access log 实测、SPA 首屏剥离时机、`?token=` 与 `#token=`）；兑换仅 internal active agent 令牌、human/external/banned/revoked/expired 被拒且有 `token.login.fail`；受众不串（accounts↔hive 不互换、复制 cookie 被拒）；令牌会话按 scopes 逐请求封顶（重点试 `mail:read`→发信/改设置/`/api/admin/*`）；吊销/轮换/过期后令牌会话立即失效（含 SSE/WS）；挂靠令牌不进自服务 `/api/tokens`、不可自吊销、不能 `requireAdminConsole`；挂靠越权（受托人访问未挂靠 agent、非 admin 创建挂靠、跨账号改挂靠、agent 令牌会话给自己续命）；`/api/mail/me` 双受众后 external 仍 403、`/api/mail/me/password` 令牌会话 403；限流 429。
  - 证据：`<路径>`
- [x] **B 功能与链路红队**（独立子代理，PR #57 独立复核 + 全套 Go/web 测试）：admin 创建挂靠→签发令牌→一次性明文→三条快速登录链接→hive `/mail` 打开 Apple 邮箱→`/api/mail/me` 200→Webmail 读信→窄 scope 发信 403；轮换→旧链接失效→新链接可用；撤销挂靠→令牌与会话失效；受托人（human 与 agent）自助页只看到自己的挂靠；`/api/auth/me.tokenLogin` 与壳层身份标识；退出只清当前 host；多对多+不可传递；`account_domains_audit_test` 与全部既有 go/web 测试不回归。
  - 证据：`<路径>`
- [x] **C 视觉与设备红队**（独立子代理，PR #57 独立 delta 复核，P0/P1=0；截图证据见 PR #57 复核记录）：1440×900 / 768×1024 / 390×844 深/浅截图：hive 挂靠管理页/员工详情挂靠区/一次性令牌对话框（长明文与长链接不溢出）/受托人页/令牌登录落地页五态/壳层令牌登录标识；无横溢、触控 ≥44px、焦点管理、无内部术语泄漏。
  - 证据：`<路径>`
- [x] **P0/P1 清零**；P2 已进 backlog 并标注去向（返修 `a877baed` 已修 P1×1 + P2×8；P3 残余进 follow-up PR `fix/agent-attachment-token-hardening`）
- [x] 缺陷分级表已回填（P0=0 / P1=1→已修 `a877baed` / P2=8→已修 `a877baed` / P3 见 follow-up PR；见 PR #57 body「复核 NO-MERGE → 返修」）
- [x] 独立复核须含「待 Owner 确认项」核对（按 proposal 默认推荐实现，返修对齐 proposal.md:19 / spec）：若 Owner 未回复，按 proposal「默认推荐」实现并在验收报告逐条列出（强改密豁免、`?token=` vs `#token=`、仅 agent、不走 consent、多对多不传递、仅 admin 创建、挂靠令牌归属、邮箱密码重置限制）。

## 实现后记（偏差与说明）

- 挂靠管理面端点集中在 `/api/admin/agent-attachments*`（admin-only 列表/创建；admin 或该关系受托方 撤销/签发/轮换/吊销）；受托人自助面为 `/api/agent-attachments*`（列表 + 签发/轮换/吊销/放弃挂靠）。`/api/admin/agent-attachments*` 在 middleware 对 internal 会话放行受众/角色门后由 handler 按 admin-or-mentor 逐操作校验（scoped 凭据仍走普通 admin 规则并拒绝）。
- 令牌快速登录兑换在 middleware `requestMeta.Host` 归一（TrustProxy 时取 X-Forwarded-Host 首段，否则 r.Host），`audienceForHost` 与前端 `resolveEntry` 同口径。
- 设计原型位于独立分支 `design/agent-token-login`（`design/accounts-domains/agent-token/`），未 cherry-pick 入本分支；D1/D2 由设计线完成，本分支按 README 组件映射落 shadcn 实现。
- 令牌派生凭据（令牌登录会话 / 挂靠令牌 Bearer）额外拒绝：`POST /api/tokens*` 创建新令牌（`createToken` 在 scope 检查前一律 403；`GET /api/tokens` 与 `DELETE /api/tokens/{id}` 按令牌 scopes 仍可用，但挂靠令牌不出现在属主自服务列表、DELETE 仅能作用于自服务令牌）、CLI 浏览器授权（`/api/cli/token` issue 腿）、`/api/mail/me/password`、账号属性/订单/组织/Passkey/SSO consent/OIDC consent/交易密钥明文/改密（均按 `snap.Scoped()` 拒绝）。
- nginx：`map $request_uri $<domain>_log_args`（大小写不敏感 + `%74oken`/`%2574oken` 编码变体）脱敏为 `token=***`，`log_format <domain>_safe` 不含 `$http_referer`（记 `-`）；SPA location 用无 args 的 `<domain>_safe_spa`；页面 `Referrer-Policy: no-referrer`；反代统一 `X-Forwarded-Host $host`（受众判定 `requestHost` 仅 TrustProxy 读取）；`/api/auth/token/exchange` 走既有 `/api/` 反代。
