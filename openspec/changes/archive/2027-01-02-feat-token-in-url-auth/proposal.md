# Proposal: feat-token-in-url-auth —— URL 令牌常驻凭证（不写库、不建会话、多标签并行）

## Why

Owner 2026-12-31 原话：

> 「2. 使用带token的链接登录，我当初的设计目的是这token一直在URL中，而不是写入到DB中，也就意味着我可以同时在一个浏览器打开多个AI员工的链接而不冲突。」

现状（feat-agent-attachment-token-login 的旧设计）：SPA 首屏 `history.replaceState` 剥离 `?token=`，随后
`POST /api/auth/token/exchange {token}` 在 DB 写 `sessions` 行（`sessions.origin_token_id` 记录来源令牌）
并签 host-only `hive_session` Cookie。该实现与本意冲突：

- 令牌被「兑换」成 DB 会话，等于把凭据写入 DB（会话行 + 来源令牌列）；
- 同一浏览器只能持有一个 `hive_session` Cookie，打开第二个 AI 员工链接会覆盖第一个，多标签并行登录不成立；
- `?token=` 一旦剥离，刷新/复制/书签即丢失身份，与「token 一直在 URL 中」相悖。

## What Changes

1. **移除 DB 会话式令牌登录**：删除 `POST /api/auth/token/exchange`、`sessions.origin_token_id`（迁移 0062，
   Alpha 零兼容）、前端 `tokenExchange`/`useTokenExchange`。
2. **新增匿名校验端点 `GET /api/auth/token/validate`**（no-store、按 IP 与令牌前缀限流、仅读 `X-Hive-Token` 头）：
   校验规则与旧 exchange 一致（存在/未吊销/未过期/挂靠有效/属主 internal active `actor_kind=agent`），
   成功返回 `{account, mustChangePassword:false, tokenLogin:true, audience}`，写 `token.login` 审计并
   best-effort 更新 `last_used_at`；**不写 sessions 行、不发 Set-Cookie、不写 hive_accounts**。失败统一 401
   `E_INVALID_CREDENTIALS`「登录链接已失效或已过期」并写 `token.login.fail`（reason 可读）；限流 429 + `Retry-After`。
3. **每请求 URL 令牌鉴权（`sessionMiddleware`）**：受保护/可选 `/api/*` 请求先解析 URL 令牌凭证——请求头
   `X-Hive-Token`；缺席且方法为 GET/HEAD 时可取查询参数 `token`（供 `<img src>`、SSE、附件下载等无法设头的通道）。
   非 GET/HEAD 请求的查询参数 `token` MUST NOT 鉴权。`X-Hive-Token` 优先于 Cookie（同浏览器已有 cookie 时令牌标签页
   仍以 AI 员工身份行事）；显式携带但无效的 URL 令牌 MUST 失败关闭 401（不回落 Cookie）。解析出的快照
   `AuthSource=url_token`、`OriginTokenID=candidate.ID`（`TokenSession()` 保持 `OriginTokenID != ""`，既有全部守卫
   继续生效）、`TokenScopes`/`TokenIssuedVia` 来自令牌行、`Audience=audienceForHost(host)`、不写 `last_used_at`、
   不按请求写失败审计、`mustChangePassword=false`（豁免强改密门）。
4. **HTML 重写与 SSE 复查**：`webmailEmail` 对 URL 令牌请求把原始令牌追加到同源图片/附件 URL（与服务端既有
   `mailboxId` 重写可叠加），响应 `no-store`；`webmailEvents` 对令牌快照改按 URL 令牌重新校验（不查会话表）。
5. **登出**：URL 令牌身份调用 `POST /api/auth/logout` 时不删任何 sessions 行、不发任何 Set-Cookie、不触发
   backchannel logout，写 `logout` 审计（actored 令牌属主/令牌 ID），返回 `{ok:true}`。浏览器属主 Cookie 会话不受影响。
6. **Web 前端：令牌留在 URL**：新增 `lib/url-token.ts`（模块级内存，仅当前标签页 JS 域，绝不写 storage/cookie）；
   `TokenLoginGate` 首渲染读取 `?token=`/`#token=` 并 `setActiveUrlToken`，不再剥离 URL、不再 POST exchange，
   改为 `GET /api/auth/token/validate`（头 `X-Hive-Token`）；校验通过后 SPA 内导航/重定向由 effect 用
   `history.replaceState` 把 `?token=` 补回地址栏（保留其它 query/hash，令牌不进 history state）；退出时清本标签
   令牌并整页回登录页，不触碰浏览器属主 cookie。所有无法设头的通道（头像、webmail 附件/SSE、支付/联系 SSE、
   原始 fetch）经 `withUrlTokenQuery`/`urlTokenHeaders` 携带令牌。文案更新为「令牌保留在地址栏中」。
7. **模型 WS 独立鉴权**：`modelsWSAuthenticate` 接受 `X-Hive-Token`（与 GET query `token`），与中间件一致。

## Impact

- 迁移：`server/db/migrations/0062_token_in_url_no_session.sql`（Up 删除 `origin_token_id` 非空会话行、
  删索引、删列；Down 还原列与索引）。
- 规格：`token-browser-login` 全量重写；`agent-attachment` 局部修改（仅令牌登录相关措辞/行为）。
- API：删除 `POST /api/auth/token/exchange`；新增 `GET /api/auth/token/validate`；`/api/auth/logout` 令牌身份语义。
- CLI/OpenAPI：重新生成 `cli/internal/cmd/operations_generated.go`、`server/api/openapi.json`。
- 安全边界：令牌明文/哈希/前缀不落审计与日志；URL 查询令牌沿用 nginx 无 query 安全日志与 `Referrer-Policy`。
