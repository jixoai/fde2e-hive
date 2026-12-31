# Proposal: feat-agent-attachment-token-login —— AI 员工挂靠（受托方获得其 API 令牌）+ 令牌快速登录（`?token=`）+ `/api/mail/me` host 修复

## Why

Owner 2026-12-31 原话：
1.「我刚才申请了一个 apple 的 AI员工账号。结果跟我说无法进入 hive？？」→ 查实：线上 `POST /api/auth/sso/issue` 仍只允许 internal admin（审计 `sso.issue.fail reason=not_internal_admin`）；在飞 B 线 `feat-accounts-hive-app` 已放宽为 internal（human/agent）active 非 mustChange，但尚未合并部署。另 `hive.fde2e.com/mail/settings` 工作邮箱页调用 `GET /api/mail/me` 被 `isAccountsAudiencePath` 判为 accounts 专属，hive 会话得 403「该接口只接受 accounts 用户端会话」。
2.「我要能快速地免登录地以 AI 员工地身份访问站点，具体类似 `account.fde2e.com?token=xxx`，因为 AI员工本身支持使用 API Token 访问所有能力。同理 `hive.fde2e.com?token=xxx` 同理，这样来实现邮箱的访问更方便」。
3.「前提就是『权限』。我们一切都需要以权限为核心」。
4.「你先把 AI 员工能登录 hive 解决了。然后再来解决快速登录 AI 员工的问题」。
5.「AI 员工最大特性是缺少人权，可将某个 AI 员工挂靠给另一个员工（AI 或人类）来使用。这种挂靠本质是获得这个 AI 员工的 API-Token，实现对这个 AI 员工的控制。…有矛盾提出来和我说」。

本 change 负责 E 线：挂靠模型、令牌快速登录、hive 域 `/api/mail/me` 修复；「AI 员工登录 hive」现状治理仍在 B 线（`feat-accounts-hive-app`），consent 授权确认在 D 线（`feat-accounts-multi-session-consent`）。

## What Changes

1. **AI 员工挂靠（`agent_attachments`）**：
   - 模型：委托方＝被挂靠 AI 员工账号（`actor_kind=agent`、realm=internal、active），受托方（mentor）＝另一个 internal active 账号（human 或 agent）；关系多对多、同一 (agent, mentor) 仅一条 active、可选到期、可撤销、**不可传递**（mentor 的 mentor 不自动获得控制）。
   - 权限语义：**挂靠关系本身就是受托人控制该 AI 员工的唯一授权**——受托人可凭该关系为该 AI 员工签发/轮换/吊销一枚真实 `api_tokens`（owner＝AI 员工账号，`issued_via=attachment`，`attachment_id` 指向挂靠记录），明文仅一次返回；作用域为白名单子集且逐请求与 AI 员工当前有效能力取交集（令牌作用域封顶）；撤销挂靠即吊销其令牌并使其快速登录会话立即失效。
   - 挂靠令牌不进 AI 员工自服务 `/api/tokens` 列表；仅经挂靠接口（`/api/admin/agent-attachments*` 管理面 + `/api/agent-attachments*` 受托人自助）管理，全部落审计。受托人自助签发/轮换/撤销/解除挂靠要求浏览器会话；令牌快速登录会话只读挂靠列表，不可签发/轮换/撤销/解除挂靠（防令牌续命）。
   - UI：hive 员工详情/「AI 员工挂靠」管理面（admin）与受托人自己的挂靠列表；一次性令牌展示 + 复制快速登录链接（`?token=`）；五态。

2. **令牌快速登录（`POST /api/auth/token/exchange`）**：
   - 匿名 POST（JSON body `{token}`，no-store，限流），用有效未吊销未过期、属于 internal active **AI 员工**（`actor_kind=agent`）的 API 令牌换取 host-only 浏览器会话；受众由请求 Host 决定：`account.fde2e.com`→`accounts`，`hive.fde2e.com`→`hive`，绝不跨受众；只有 agent 令牌允许（人类账号暂不允许，避免把窄作用域令牌放大成浏览器全会话）。
   - 会话记录 `sessions.origin_token_id`，到期不晚于令牌到期；每次请求复查令牌仍有效（吊销/轮换/过期立即 401），会话作用域按令牌 scopes 逐请求封顶（`Scoped()`），不因登录而提权；令牌会话豁免首登强改密门（mustChangePassword）；不写 D 线多账户挂载列表、不走 `/authorize` consent。
   - 入口：`account.fde2e.com?token=xxx` / `hive.fde2e.com?token=xxx`（及 `/mail?token=`）；SPA 在**任何 API 请求前**读取 `?token=` 或 `#token=` 并立即 `history.replaceState` 剥离；令牌只进 POST body，绝不进请求 URL、日志、审计、Referer、localStorage；落地页加载/成功/错误五态可读；建立后显示「令牌登录」身份标识并可退出。
   - 以 Apple 等 AI 员工令牌在 hive 域打开 `/mail`：Webmail BFF 按会话账号 `Resolve(accountID)` 解析其自己的邮箱，无需管理员代读 `mailboxId`；`mail:read/write/send` 令牌作用域与 `mail.basic` 能力共同生效。

3. **`/api/mail/me` host 修复（单一做法：双受众 API）**：
   - 将 `/api/mail/me` 与 `/api/mail/me/password` 从 accounts 专属（`isAccountsAudiencePath`）移入双受众（accounts 或 hive 浏览器会话均可），仍按 `mail.basic` 能力与令牌作用域强制，浏览器会话才可重置密码（仍校验当前 FDE2E 密码）。
   - 不选「前端跳 accounts 设置页」：B 线已删除 accounts 域 `/mail` 与 `/mail/settings` 路由，工作邮箱设置页保留在 hive 域 `/mail/settings`；`/api/mail/webmail/*` 本就是双受众，`/api/mail/me` 是唯一错位点，改 API 是单一事实源。
   - 同步 `/api/mail/me` 的 403 审计与测试（`account_domains_audit_test.go` 的 mail me 双受众用例）。

4. **审计 / CLI / OpenAPI / 迁移**：
   - 迁移 `0059_`（合并前核对最新迁移号：迁移 0057 空缺、0058 被 account-attributes 占用）：`agent_attachments` 表；`api_tokens.attachment_id` + `issued_via` 扩展 `attachment`；`sessions.origin_token_id`。
   - 新审计：`token.login`、`token.login.fail`、`agent.attachment.create`、`agent.attachment.revoke`、`agent.attachment.token.issue`、`agent.attachment.token.rotate`、`agent.attachment.token.revoke`；`audit.Summary` + `auditMetaReadAllowlist`（attachmentId/agentAccountId/mentorAccountId/tokenId/scopes/expiresAt/host/audience/reason 等，绝无令牌明文/哈希）。
   - `cli_operations.go`：`auth-token-exchange` browser(reason)；admin 挂靠操作 admin CLI；受托人自助操作 browser(reason)（签发/轮换/撤销为浏览器安全面）。`go run ./cmd/hive spec emit` + `cd cli && go run . gen`。
   - `/api/auth/me` 增回显 `tokenLogin`（当前会话是否令牌快速登录），供壳层身份标识。

## 根因证据（查实）

- 生产审计 `sso.issue.fail`：`reason=not_internal_admin`，时间 2026-12-31T07:17Z（Owner 刚创建的 Apple AI 员工账号，internal/agent）。代码：`server/internal/httpapi/auth_sso.go` 的 `ssoIssue` 调用 `isInternalAdminSnapshot`，`ssoExchange` 又要求 `ActorKind == "human" && Role == "admin"`。B 线已改为 internal human/agent active 非 mustChange，但未合并 → 本 change 不改 SSO 规则，只声明依赖并建议 B→D→E。
- `/api/mail/me` 403：`server/internal/httpapi/middleware.go` 的 `isAccountsAudiencePath` 含前缀 `/api/mail/me`，`enforceSessionAudience` 对 hive 受众会话返回 403「该接口只接受 accounts 用户端会话」。调用方：`apps/web/src/routes/mail-settings-page.tsx`（`useMailMe` → `GET /api/mail/me`）挂在 `apps/web/src/router.tsx` 的 hive 域 `/mail/settings`；入口链接来自 `mailbox-nav.tsx`、`webmail-states.tsx`（空态/错误态）、`account-security-page.tsx`（工作邮箱卡「查看工作邮箱设置」）。hive 域 `/mail`（Webmail BFF `/api/mail/webmail/*`）不受此限制，仅设置页断链。
- 现有 `api_tokens`：owner=account_id、scopes 白名单、revoked_at/expires_at、`issued_via ∈ {self_service, cli}`；`DELETE /api/tokens/:id` 仅属主可吊销；浏览器会话不受 scopes 约束（`HasScope` 对非 machine 恒 true）→ 令牌换会话必须显式引入作用域封顶，否则窄令牌会提权。

## Capabilities

### Added Capabilities
- `agent-attachment`: AI 员工挂靠关系模型与约束、挂靠令牌签发/轮换/撤销、挂靠管理 UI 与审计。
- `token-browser-login`: 令牌快速登录兑换端点与受众、URL/日志/Referer 安全入口、令牌会话访问 hive/Webmail 自助且作用域封顶。

### Modified Capabilities
- `account-realms`: 统一登录中心与双入口 Host 分流（新增令牌快速登录入口与 mustChange 豁免）；跨域会话与受众隔离（`/api/mail/me*` 改为双受众；令牌会话受众/来源/封顶）。
- `api-tokens`: 令牌鉴权与授权（令牌会话按 scopes 封顶；挂靠令牌不入自服务列表）；令牌签发来源标记（`issued_via` 增 `attachment` 及其管理/console 规则）。
- `mail-service`: 自助邮箱设置（hive 受众会话与令牌受限会话可读/条件写；`/api/mail/me` 双受众）。

## Impact

- 后端：`server/db/migrations/0059_*`；`server/internal/db/queries/*`（agent_attachments、sessions、tokens）+ sqlc 生成；`server/internal/session/session.go`（Snapshot 字段 `OriginTokenID`/`TokenSession`/`Scoped()`/`HasScope`、Lookup SQL 合并 origin token 有效性/作用域/mustChange 豁免）；`server/internal/httpapi/middleware.go`（`isAccountsAudiencePath` 移除 `/api/mail/me`；请求 meta 增 Host 或等效 host 判定；`mustChangeGate` 豁免令牌会话）；`mail.go`、`webmail.go`、`models_ws.go`、`dive.go`、`pay_common.go` 等所有 `snap.Machine() && !snap.HasScope` 改为 `snap.Scoped()`；新 `agent_attachments.go`、`auth_token_login.go`（或并入 auth 切片）；`auth.go`/`account.go`（`/api/auth/me` 回显 `tokenLogin`）；`security.go`（令牌创建/吊销与 attachment 渠道）；`security_audit.go`/`audit.go`；`cli_operations.go`；`server/api/openapi.json`。
- 前端：新 `routes/token-login-gate.tsx`（挂两入口根）、`lib/entry.ts`（quickLoginUrl / readTokenLoginToken / stripTokenParam）、`lib/api.ts`/`lib/hooks.ts`（tokenExchange、attachment APIs、`me.tokenLogin`）、`routes/agent-attachments-page.tsx`（admin/受托人）、`routes/admin/accounts-page.tsx` 员工详情「挂靠」区、`routes/mail-settings-page.tsx`/Webmail 链接（hive 域）、`components/blocks/tokens-page.tsx`/一次性令牌对话框（复制快速登录链接）、`app-shell.tsx`（令牌登录身份标识）、`router.tsx`、`nav-items.ts`、相关测试。
- 部署：nginx `account.fde2e.com.conf`/`hive.fde2e.com.conf` 对 `?token=` 的访问日志脱敏（自定义 `log_format`/`map` 或对该入口关闭 query 记录）+ `Referrer-Policy` 收紧；`deploy/hive/nginx/nginx-config.test.mjs` 补断言；无需改路由反代路径（`/api/auth/token/exchange` 走既有 `/api/`）。
- 规格：ADDED `agent-attachment`(2 req) + `token-browser-login`(3 req)，MODIFIED `account-realms`(2) + `api-tokens`(2) + `mail-service`(1)，共 10 deltas（≤ openspec 单 change 10 deltas 上限）。

## 与在飞 change 的关系与合并顺序

- **依赖 B 线 `feat-accounts-hive-app`**：Apple AI 员工经正常 SSO 登录 hive 的前置＝B 线（internal human/agent active 非 mustChange 可 issue/exchange）。本 change **不改** `sso/issue|exchange` 规则，也不恢复被 D 线删除的 `sso/issue`。
- **与 D 线 `feat-accounts-multi-session-consent` 语义对齐**：D 线把所有带 `redirectTo` 的 accounts→hive 登录改为账户选择 + `/authorize` 硬性授权确认、新增 `hive_accounts` 多账户 Cookie、删除 `sso/issue`。本 change 的令牌快速登录**不上 `/authorize`、不写 `hive_accounts`**（令牌持有即授权，Owner「免登录」）；D 线合并后本 change 的令牌会话仍只是普通 host-only `hive_session`（accounts 或 hive 受众），不与多账户列表混合。
- **`account-realms` 冲突点**：B 与 D 都 MODIFIED「统一登录中心与双入口 Host 分流」和「跨域会话与受众隔离」，本 change 也改同名 requirement。**合并顺序建议 B → D → E**（本 change 最后 rebase 到 B+D 之后，文字以 B+D 的最终版为底再叠加本 change 的令牌登录与 `/api/mail/me` 双受众条款；若 E 需先合，须 rebase 后按最终基线重写该 delta）。
- E 线的挂靠模型/令牌兑换端点/`/api/mail/me` 双受众可独立于 B/D 先行实现与测试（令牌兑换直接按 internal active agent 建会话，不依赖 admin/SSO）；但 Apple 经 SSO 正常登入 hive 必须等 B 合并，线上验收在 B+D+E 均部署后进行。

## Non-Goals

- 不修改 B 线的 SSO issue/exchange 权限口径；不恢复 `sso/issue`；不改 D 线 consent/deny 流程与多账户切换。
- 不做 human 账号的令牌快速登录（默认仅 AI 员工；见待确认项）。
- 不做挂靠传递继承（mentor 的 mentor 不自动获得控制）。
- 不做「以管理员身份代读 AI 员工邮箱」的改造（既有 `mailboxId` 代读与令牌拒绝规则不变）。
- 不做真实多会话并发；不做 token 一次性消费（令牌是持久凭据，可多次换取会话，每次审计）。
- 不新增 capability slug 或权限模板；挂靠权限由「admin 管理 + 关系本身授权受托人」承载。
- 不改 `/api/tokens` 自服务令牌的创建/吊销既有语义（只排除 attachment 来源的展示与管理）。
- 不做设计 HTML（另由 design 子代理按 design skill 产出）。

## 矛盾与待 Owner 确认

| # | 矛盾/决策点 | 默认推荐（可直接实现） | 若不采纳的影响 |
|---|---|---|---|
| 1 | **Apple AI 员工可能仍是 `mustChangePassword=true`**：管理员创建的 AI 员工默认一次性初始密码 + 强改密（`accounts.go`/迁移 0044 同样），而 B/D 线 SSO/consent 要求 `!mustChangePassword`；若 Apple 尚未改密，B 合并后仍会 `password_change_required` 被拒，到不了 hive。 | 令牌快速登录会话**豁免 mustChange 门**（令牌不是密码，会话快照按 `origin_token_id != NULL` 置 mustChange=false 且不被 `mustChangeGate` 拦）。另外建议 B 线后续（或 E 线实现时向 Owner 报备）对 `actor_kind=agent` 的初始强改密放宽：AI 员工由管理员设立、可无密码/仅令牌。 | 不豁免则「AI 员工能用令牌快速登录」可用但「AI 员工经 SSO 正常登入 hive」仍可能被强改密卡住，需先改密或再开 change。 |
| 2 | **`?token=` 在 query 会进 nginx access log 与同源资源 Referer**（SPA 还没来得及 `replaceState`，HTML 与其子资源请求已发出；`/mail?token=` 同理）。Owner 原话是 `?token=xxx`。 | **两种形式都接受**：SPA 读 `?token=` 与 `#token=` 并在任何 API 请求前立即 `replaceState`；API 只接 POST body。**默认生成的复制链接沿用 `?token=`**（符合 Owner 原话），同时部署任务强制：nginx 对该参数脱敏（自定义 `map`/`log_format` 或入口不记 query）、页面 `Referrer-Policy: no-referrer`；并把 `#token=`（不进服务端/日志/Referer）作为安全推荐文档化。若 Owner 同意，建议把 UI 默认复制链接改为 `#token=`。 | 若只用 query 且不做 nginx 脱敏，token 可能残留在边缘日志/代理日志中（泄露面）；请 Owner 明确是否接受默认用 `#token=`。 |
| 3 | **令牌快速登录是否仅限 AI 员工**：任意账号令牌换浏览器会话会把窄作用域令牌变成浏览器会话（历史上浏览器会话不受 scopes 约束），存在提权面；管理员/人类账号还可能触达管理面。 | **仅允许 `actor_kind=agent` 的 internal active 账号令牌**；同时实现令牌会话的 scopes 逐请求封顶（不依赖「仅 agent」单一防线）。人类账号令牌不经 `?token=` 登录。 | 若 Owner 要人类账号也可快速登录：需要为人类会话同样按令牌 scope 封顶，并额外评估 admin 令牌/console-only 豁免；复杂度与安全面上升，建议二期。 |
| 4 | **令牌登录与 D 线 `/authorize` 授权确认**：D 线要求所有 `redirectTo` 登录必须经账户选择 + 授权确认；Owner 要求「免登录地以 AI 员工身份访问」。 | 令牌兑换**直接建立目标 host 受众会话，不走 `/authorize`、不写 `hive_accounts`**；令牌持有本身视为授权，写 `token.login` 审计；UI 明确显示「令牌登录」身份与退出；不产生跨 host 跳转。 | 若要求 token 登录也过 consent，则无法满足「免登录」；若要 token 登录写入多账户挂载列表，需要另行设计（默认不写，避免与人类账号切换混淆）。 |
| 5 | **挂靠基数与传递性**：Owner 说「某个 AI 员工挂靠给另外某个员工」，未说能否多受托人、能否链式。 | **多对多**（一个 AI 员工可挂靠多个 mentor；一个 mentor 可挂靠多个 AI 员工），同一对唯一 active；**不可传递**（受托人只能控制直接挂靠的 AI 员工，不能控制「我的 mentor 挂靠的 AI 员工」）。 | 若 Owner 希望链式（A→B→C 传递控制）需要额外规则与循环检测，权限爆炸面更大，不建议；请确认默认不传递。 |
| 6 | **谁能创建/撤销挂靠**：Owner 未说是否只有管理员或 agent 可自助挂靠。 | **仅 internal human admin**（`requireAdminConsole`）可创建挂靠关系；撤销可由 admin 或该关系受托人（放弃挂靠）执行；受托人不能自行新增挂靠关系。 | 若允许 agent 自挂靠或受托人自行绑定，需要额外授权链（会削弱「admin 设立委托」权限核心）；请确认是否需要。 |
| 7 | **挂靠令牌归谁管**：令牌 owner 是 AI 员工账号，但控制权在受托人。 | 令牌 owner＝AI 员工（`api_tokens.account_id`），`issued_via=attachment` + `attachment_id` 标识；**AI 员工自服务 `/api/tokens` 列表/吊销不可见 attachment 令牌**，只经挂靠接口/管理面签发、轮换、吊销；撤销挂靠即吊销其全部挂靠令牌与令牌会话。 | 若允许 AI 员工自己吊销挂靠令牌，AI 员工可单方面挣脱受托人控制（与「缺人权、由人挂靠管理」直觉相悖）；请确认默认归属。 |
| 8 | **AI 员工在令牌会话中重置邮箱密码**：重置需要校验当前 FDE2E 密码（浏览器操作）；AI 员工可能没有/忘了改后的密码。 | 保持现状：读取邮箱设置与 `GET /api/mail/me` 在令牌会话可用；`POST /api/mail/me/password` 仍要求当前 FDE2E 密码（令牌会话若知道初始密码可改，否则管理员重置）。 | 若 Owner 希望令牌会话免当前密码重置邮箱密码：需评估「令牌可改变邮箱凭据」的权限面，建议单独权衡。 |
| 9 | **`/api/mail/me` 修复做法**：前端跳 accounts 设置页 vs API 双受众。 | **API 双受众**（单一事实源）：B 线已删 accounts 域 `/mail/settings` 路由，hive 域 `/mail/settings` 保留；`/api/mail/webmail/*` 已是双受众，只把 `/api/mail/me*` 移出 `isAccountsAudiencePath`。 | 若前端跳 accounts，B 合并后无页面可达（会被 NotFound），且增加跨域跳转复杂度；故默认 API 双受众。 |
