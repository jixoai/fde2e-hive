# Tasks: feat-token-in-url-auth

## 1. 规格与后端授权面

- [x] 1.1 重写 `token-browser-login` delta（移除 exchange/剥离契约，新增 URL 令牌契约）并补充 `agent-attachment` 微调
- [x] 1.2 删除 `POST /api/auth/token/exchange`，新增 `GET /api/auth/token/validate`（匿名、no-store、限流、仅 `X-Hive-Token`、审计、不写会话不发 Cookie）
- [x] 1.3 `sessionMiddleware` 支持 URL 令牌：头 `X-Hive-Token` 优先、GET/HEAD 查询参数 `token`、无效显式令牌失败关闭、`AuthSource=url_token`、`TokenSession()` 语义保持
- [x] 1.4 `enforceSessionAudience`/`mustChangeExempt`/所有 TokenSession 守卫回归（createToken、CLI auth、attachment mutation、密码修改/重置、mail、webmail 作用域与代读拒绝、`/api/admin/*`、`/api/me/*` 受众）
- [x] 1.5 `webmailEmail` HTML 同源资源 URL 追加令牌（可与 `mailboxId` 叠加），`webmailEvents` SSE 改按 URL 令牌复查
- [x] 1.6 `logout` 令牌身份：不删会话、不发 Set-Cookie、不触发 backchannel，写审计并返回 `{ok:true}`
- [x] 1.7 `modelsWSAuthenticate` 接受 `X-Hive-Token`/query `token`

## 2. 数据库迁移与生成物

- [x] 2.1 新增 `0062_token_in_url_no_session.sql`（Up 删令牌会话行 + 索引 + 列；Down 还原）及迁移测试
- [x] 2.2 更新 `sessions.sql` 查询、`sqlc generate`、`session.go`（删 `InsertParamsForTokenLogin`，保留 `OriginTokenID`/`TokenSession()` 供 URL 令牌快照使用）
- [x] 2.3 重新生成 OpenAPI 与 CLI operations；清理文档/注释中 exchange 与 `origin_token_id` 引用

## 3. Web 前端

- [x] 3.1 `lib/url-token.ts`（active token 内存态、头注入、query 追加、测试复位）+ 单测
- [x] 3.2 `lib/api.ts` 移除 `tokenExchange`/`useTokenExchange`，新增 `tokenValidate()`；`apiFetch` 注入 `X-Hive-Token`
- [x] 3.3 `lib/entry.ts` 移除 `stripTokenParam`，保留 `readTokenLoginToken`/`quickLoginUrl`/`quickLoginLinks`
- [x] 3.4 重写 `token-login-gate.tsx`（不剥离、GET validate、错误/限流态、导航保留 `?token=`）
- [x] 3.5 资源/SSE/附件/头像通道 `withUrlTokenQuery`；`contact-api.ts` 注入头
- [x] 3.6 `account-menu.tsx` 令牌登出只清本标签令牌并回登录页；更新挂靠页文案与测试

## 4. 验证

- [x] 4.1 新测试库跑 `gofmt`/`go vet`/`go build`/`go test ./...`（含新 URL 令牌、多令牌并行、受众、使能、审计、SSE、登出测试）
- [x] 4.2 `hive spec emit/check/lint-cli`，`cli gen --check` 与 CLI 全量测试
- [x] 4.3 Web `vitest` + `tsc --noEmit` + 对比度/nginx 配置测试
- [x] 4.4 提交、推送、开 PR；清理测试库

## 5. 独立复核修复（PR #69 复核 NO-MERGE → 修复）

- [x] 5.1 共享 `urlTokenIdentityStillValid`/`revalidatedStreamIdentity`：Pay SSE、Contact SSE、Webmail SSE 对 URL 令牌身份改按令牌候选复查（不再查会话表），并补单测
- [x] 5.2 原生下载/外链锚点带 token：`payOrdersExportUrl`、`skillsApi.downloadUrl`、`account-security-page`/`hive-index-redirect`/`guards`/`domains`/`sms`/`app-entry` 的 hive/accounts 外链；同源 `/`、`/audit` 改 SPA `Link`
- [x] 5.3 Models WS：URL 令牌身份同样要求 accounts 受众（hive host 403 + 审计），并加 30s 周期凭证复查（`modelsWSRecheckInterval` 可测）
- [x] 5.4 审计读侧 allowlist 补 `tokenLogin`，补 `GET /api/audit` 读取断言与写侧键核对
- [x] 5.5 `readURLTokenCredential` 的 HEAD 语义注释 + 中间件层单测，避免 chi 405 假绿；`TestURLTokenQueryOnlyGetHead` 改为诚实断言
- [x] 5.6 `useLogout`/审计页 `TokenScopeRelogin` 清本标签活动令牌，补测试
- [x] 5.7 `#token=` 链接不再补双份 query（`urlHasTokenParam` 识别 hash token），补门组件测试
- [x] 5.8 规格核对：`token-browser-login` delta REMOVED 3 旧 + ADDED 4 新；补 `account-realms`/`api-tokens`/`mail-service`/`console-ux`/`agent-attachment` delta 并本地试归档确认无旧契约残留；nginx 注释与错误文案「令牌登录会话/令牌会话」改「URL 令牌身份/令牌登录身份」
