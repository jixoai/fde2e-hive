# Tasks: feat-accounts-hive-app

## S. 规格

- [x] S1 proposal + 4 capability delta（account-realms/console-ux/nav-capability/app-catalog）；`openspec validate feat-accounts-hive-app --strict --json` valid 0 issues

## B. 后端：hive 对 internal 开放 + /api/me/apps 聚合

- [x] B1 `auth_sso.go`：`ssoIssue` 允许 accounts 会话的 active 非 mustChangePassword 的 internal 账号（human 与 agent；admin 与非 admin 皆可）；`ssoExchange` 校验改 `realm=internal && status=active && !mustChangePassword`（human 与 agent 均可、不再要求 role=admin）；失败原因 `not_internal_human`/`account_inactive`/`password_change_required` 保持，非 admin 成功不再写失败审计；更新 `account_domains_test.go`（internal 员工 issue/exchange 成功并建 hive 会话；`/api/admin/*` 仍 403；external/banned/mustChangePassword 仍拒；internal agent（如 apple）可换取 hive 会话）
- [x] B2 `orgs_me.go` `myAppsList`：internal 账号（realm=internal，含 admin）把 hive 托管应用（pay/tunnels/webrtc/domains/mail/tokens/contact/bugsink/skills/magpie/models/dive/tokenapi 及任何 entry_route 指向 hive 控制台的 internal 应用）聚合为单个 `{key:"hive", name:"Hive", category:"module", state:"public_on", entryUrl:"/"}` 条目（仅当至少一个 hive 应用可用时返回），不再逐条返回这些 key；外站产品应用（chat 等 PRODUCT 类）保留各自条目；external 账号响应不变（不出现 hive）。更新/新增 `/api/me/apps` 测试（internal admin 与普通员工拿单 Hive + chat；external 不含 hive）
- [x] B4 `/api/mail/me*` 改双受众（从 `isAccountsAudiencePath` 移除 `/api/mail/me`，更新 middleware 注释枚举；保持 `requireInternalOnlyCapability(mail.basic)` 与机器凭据 `mail:read`/浏览器-only 重置门）；新增 `mail_audience_test.go`；`account-realms` 增「工作邮箱自助接口双受众」ADDED requirement
- [x] B3 若 DTO 字段/OpenAPI 变化：`go run ./cmd/hive spec emit` + `cd cli && go run . gen` + `go spec check`/`lint-cli`/`gen --check`；Go 测试 `TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_b_change go test ./internal/httpapi -run 'TestAppCatalog|TestSSO|TestMyApps' -count=1`（新库创建/DROP）

## W. 前端：Hive 单应用聚合 + hive 侧栏按能力 + accounts 域控制台清理

- [x] W1 `lib/app-entry.ts`：`resolveAppEntry(app, {entry, isInternalAdmin, isInternal})`：`key==="hive"` → `{kind:"hive", href: hiveOrigin() + "/"}`（始终跳 hive）；删除 `ACCOUNTS_ROUTES` 的 pay/tunnels/webrtc/domains/mail/tokens/tokenapi 等控制台键（仅保留非 hive 的 accounts 路由如 `apps/token-api` 如未来需要——按聚合后 internal 不看这些；external 的 tokenapi 仍可 `/apps/token-api`）；非 internal 不暴露 Hive；`ADMIN_ONLY_ENTRY_ROUTES` 保留给 internal admin 的 hive 入口；更新 `lib/app-entry.test.ts`
- [x] W2 `lib/app-icon.ts`：`APP_GLYPHS.hive = LayoutGridIcon`（或选定字形）；`ICON_LIBRARY_KEYS` 不含 hive（无母图，走字形）；测试更新
- [x] W3 `components/blocks/nav-items.ts`：`HIVE_NAV_GROUPS` 「应用」组条目加 `adminOnly?: boolean`（应用目录/联系线索/短信服务/阿里云 RAM/错误监控/技能库/Dive/模型管理/Token API/Chat 应用/Magpie/积分管理 为 true；交易/域名管理/隧道/WebRTC/工作邮箱 为 false=自助）；`visibleNavGroups`：非 admin 时组级 admin 隐藏管理组，条目级 `adminOnly` 隐藏，自助条目按 `capability`/`capabilityAny` 且 `can(x)` 控制；`AppSidebar` 传 `can`；`nav-capability` 场景测试更新（internal 员工有 tunnels:read → 只见隧道等）
- [x] W4 `routes/accounts/my-apps-page.tsx` 与 `routes/accounts/accounts-home-page.tsx`：用 `/api/me/apps` 聚合结果渲染（「Hive」卡 + 外站产品卡）；`AppEntryAction` 对 `kind=="hive"` 渲染外链 `https://hive.fde2e.com/`；无「打开」死链；`accounts-pages.test.tsx` 更新（internal → Hive 卡 + Chat；external → 仅可用产品，无 Hive）
- [x] W5（返修补丁：hive `/tokens` 改 `CapabilityGate(tokens:read)`；访问令牌卡加 `canAccessHive`；hive 账户菜单按 admin/`webrtc:read` 收敛；非 admin 回首页落 `/`、空态面包屑不露「员工管理」；`/api/mail/me*` 双受众见 B4） `router.tsx` `accountsRoutes()`：删除 `/pay/*`、`/tunnels`、`/webrtc`、`/domains`、`/mail`、`/mail/settings`、`/tokens` 路由（Alpha 零兼容；未知落 NotFound）；删除 `CapabilityGate` 相关截图/测试里的 accounts 路由期望；`routes/account-security-page.tsx` 的 `/tokens` 与 `/mail/settings` 链接改 hive 外链（`hiveOrigin() + "/tokens"`、`hiveOrigin() + "/mail"`，仅 internal 且有对应能力时展示）；`account-menu.tsx`「Hive 管理端」对 internal（非仅 admin）显示；`nav-items.ts` `ROUTE_META_BY_ENTRY.accounts` 删除 `/pay*` 等控制台元信息；`AppShell` 中 hive 入口账户菜单保持
- [x] W6（返修补丁：注释 internal 账号（human 与 agent）） `routes/sso-redirect-gate.tsx`/`sso-exchange-gate.tsx`/`login-form.tsx`/`hive-login-page.tsx` 文案更新：仅 external 才显示「当前账号不能进入 Hive 管理端」（internal 员工可进）；`RequireAdmin` 不变（管理组仍 admin）；测试更新
- [x] W7 测试：`pnpm --filter @fde2e-hive/web test`、`typecheck`、`build`、`pnpm exec vp lint --ignore-pattern 'attic/**'`（改动/新增 0 诊断）、`pnpm audit:contrast`、`git diff --check`；grep 确认 `apps/web/src` 内无 `account.fde2e.com/pay`/accounts 域控制台链接残留（`account.fde2e.com` 仅登录/回跳 origin）

## V. 复核与收尾

- [x] V1 独立子代理复核（安全红队：internal 员工不能进 admin API/管理组；external 仍拒；功能链路：Hive 卡/侧栏/清理；视觉：hive 侧栏非 admin 截图），P0/P1 清零
- [x] V2 归档、PR 合并、部署、线上验收（internal admin + 普通 internal 员工登录 → accounts 我的应用见 Hive 单卡 → 打开 hive → 侧栏仅自助条目；external 无 Hive 卡；accounts 域 /pay 404）、fde2e 指针

## 归档记录（2026-12-31）

- 实现：PR #53 merge commit `fc528445`（我的应用聚合单一 Hive 应用 + hive 对 internal human/agent 开放 + 清理 accounts 域控制台链接）；复核 NO-MERGE 返修 `b2354e7b`（P1 令牌门/邮箱双受众 + P2 菜单/卡片/回首页/面包屑）+ openapi 重生成 `aca1b370`；独立复核确认 MERGE（P0=0/P1=0）。
- 归档：`openspec archive feat-accounts-hive-app -y` CLI 合并 delta（account-realms +1 added、console-ux/account-realms/nav-capability/app-catalog/pay-platform 9 modified）→ `openspec/changes/archive/2026-12-31-feat-accounts-hive-app`；归档后把 3 条超 500 字 requirement 压缩至 ≤500（场景保留），`console-ux` Purpose 占位填充；`openspec validate <cap> --type spec --strict` 0 issue。
