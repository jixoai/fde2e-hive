# Tasks

## A. 双模式账号与登录（Lane auth-core）

- [x] A1 迁移 0033：`accounts.kind` 扩 `personal|sub|user`、`chat-web` 公共客户端 seed、`webauthn_credentials`/`webauthn_ceremonies` 表
- [x] A2 `POST /api/auth/login` 必填 `loginType`（`user|enterprise`）；kind 不匹配统一 401 `invalid_credentials` 防枚举；Go 测试 helper 与调用点全部更新
- [x] A3 普通用户（`kind=user`）无邮箱：open/invite 注册建 `kind=user` 且不写 `account_emails`；邮箱验证码登录/找回/管理员加邮箱对其拒绝（防枚举）；`/api/auth/me` 返回 `primaryEmail:null`、空 `emails`
- [x] A4 管理端 `/api/admin/accounts` 只列/只建企业账号（personal/sub）；`ListAccountsBrief` 仍含普通用户
- [x] A5 `/oauth/token`、`/.well-known/openid-configuration`、`/oauth/userinfo`、`/oauth/revoke` 的 chat origins CORS + OPTIONS；`originGuard` 对 `/oauth/*` POST 放行 chat origins
- [x] A6 新增匿名 `POST /api/chat/auth/oidc/exchange`：校验 OIDC access token（`chat-web`/未撤销/未过期/openid scope/账号 active 非 banned 非 mustChangePassword）→ 签发 chat_sessions Bearer 30d；响应 `{token, account:{id,username,displayName}, expiresAt}`；审计 `chat.login.ok`（`via:"oidc"`,`clientId:"chat-web"`）/`chat.login.fail`
- [x] A7 删除 `POST /api/chat/auth/login`（handler/DTO/publicAPIPaths/CLI 投影/测试旧调用全部清理）；保留 me/logout/config/key-ensure chat Bearer 行为
- [x] A8 Web `/login` 双模式：默认「用户登录」Tab（密码，无邮箱验证码/忘记密码），可切「企业账号登录」（保留邮箱验证码与忘记密码）；`api.ts`/hooks/测试更新
- [x] A9 OpenAPI `spec emit`、`cli gen`、`spec check`、`lint-cli` 通过

## B. WebAuthn / Passkeys（Lane webauthn）

- [x] B1 RP 配置：默认启用并由 OIDC issuer 派生（`WEBAUTHN_RP_ID`/`WEBAUTHN_RP_ORIGINS` 可覆盖；开发支持 localhost；`env.example` 补可选键）；`WEBAUTHN_ENABLED=false` 或 RP 未配置时接口返回可读 503
- [x] B2 匿名 `POST /api/auth/webauthn/login/begin|finish`：identifier/ discoverable、一次性 ceremony（哈希入库+加密 SessionData+5min）、signCount 回退拒绝、账号 active 校验、防枚举、成功建 Hive 会话 + `login.webauthn.ok` 审计（fail-closed）
- [x] B3 需会话凭据管理：`GET /api/auth/webauthn/credentials`、`POST /api/auth/webauthn/register/begin|finish`、`POST .../credentials/{id}/rename`、`DELETE .../credentials/{id}`；归属校验、命名/最后使用/备份状态/删除、写审计
- [x] B4 browser-only CLI 投影条目与 OpenAPI 重生成（`spec emit`/`cli gen`/`spec check`/`lint-cli` 通过）
- [x] B5 Web：`/login` 支持时显示「使用通行密钥（Passkey）登录」、不支持明确原因；`/account` 新增「通行密钥」PasskeyManager 卡（加载/空/错/不支持/成功五态、添加/重命名/删除/备份徽标）
- [x] B6 Go 测试（register→login 端到端、signCount 回退、ceremony 重放、跨账号 404、personal/user 两类）与 Web vitest 全绿

## C. 验证与交付

- [x] C1 `go test ./...`（`TEST_DATABASE_URL=.../hive_go_dev_auth`）全绿；`pnpm --filter @fde2e-hive/web typecheck` + `test -- --run` 全绿
- [x] C2 分支合并（Lane auth-core + Lane webauthn → `feat/phase2-auth`）、push Hive origin/main（rebase/squash，禁 merge commit）、告知 Chat 主会话新 SHA（5f9ca72）
- [x] C3 部署准备：migration 0033（生产已应用 schema 33）、env（OIDC 已配置；新增可选 WEBAUTHN_*，默认由 OIDC_ISSUER 派生）、生产 chat 配置迁移到 `magpieServiceId` 并同步所有用户 Key off-key（go-202612282353）

## 审查门禁（三轴独立子代理，P0/P1 清零才可勾完成）

- [x] D1 A 安全红队：OIDC exchange 校验/防枚举/CORS/originGuard、loginType 防枚举、普通用户无邮箱隔离、WebAuthn ceremony 重放/signCount 回退/凭据归属/认证器伪造
- [x] D2 B 功能与链路红队：loginType 双模式、chat-web authorize→token→exchange→me/config/key-ensure 全链路、Passkey 注册登录与凭据管理、OpenAPI/CLI 投影一致
- [x] D3 C 视觉与设备红队：`/login` 双 Tab + Passkey 按钮、`/account` 通行密钥卡（五态、移动端）、E2E 每步截图 + 脚本生成 HTML 报告

> 证据路径：`.agents/reports/` 或 `evidence/`（归档前补齐）；审查禁用 Codex，只用独立子代理。
