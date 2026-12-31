# Proposal: feat-accounts-hive-app —— 「我的应用」聚合为单一 Hive 应用 + 清理 accounts 域控制台残留链接 + hive 对所有 internal 开放自助页

## Why

Owner 2026-12-31：
1.「我的应用这里，很多是 hive 的页面，这里应该简化成『Hive』一个应用。同时这里还有很多残留的
   account.fde2e.com/pay 这种链接，这种理论上 hive 应用里面有吧？」
2. Owner 2026-12-31 裁决（AskUserQuestion）：把 hive 页面聚合为单一「Hive」应用后，「打开」对
   internal 账号统一跳 `hive.fde2e.com`，即 **hive 管理端对所有 internal 账号（human 与 agent）开放**（此前 `sso/exchange` 只允许
   internal admin，普通 internal 员工与 AI 员工被迫在 accounts 域用 `/tunnels`、`/webrtc`、
   `/domains`、`/mail`、`/tokens`、`/pay` 等控制台页面）。2026-12-31 追加：Owner 刚创建的 Apple
   AI 员工账号（internal / agent）登录 hive 也被拒（审计 `sso.issue.fail not_internal_admin`），
   故规则为 internal human 与 internal agent 均可换取 hive 会话并进入能力允许的自助页；管理组
   与 `/api/admin/*` 仍仅 internal human admin。

现状：`apps/web/src/lib/app-entry.ts` 的 `ACCOUNTS_ROUTES` 把 tokens/tunnels/domains/webrtc/mail/
tokenapi/pay 映射到 accounts 域的 `/tunnels`、`/pay` 等路由；`router.tsx` 的 `accountsRoutes()` 仍
保留 `/pay/*`、`/tunnels`、`/webrtc`、`/domains`、`/mail`、`/mail/settings`、`/tokens` 等整套控制台
页面（`account-security-page.tsx` 还链到 `/tokens`、`/mail/settings`）；`/api/me/apps` 对 internal
账号返回 12 张应用卡（含 pay/tunnels/webrtc/domains/mail 等 hive 页面）；`sso/issue` 与
`sso/exchange` 拒绝非 admin 的 internal 员工；hive 侧栏 `visibleNavGroups` 对非 admin 全隐藏
（`nav-capability` 基线要求非 admin 整组隐藏）。

## What Changes

1. **hive 对所有 internal 账号（human 与 agent）开放（复用既有 SSO 协议，不新增认证端点）**：
   - `POST /api/auth/sso/issue`：内部 admin 之外，active 且非 mustChangePassword 的 internal 账号（human 与 agent）亦可签发（audience=accounts 会话）；external / banned / mustChangePassword 仍拒绝并写 `sso.issue.fail`。
   - `POST /api/auth/sso/exchange`：校验改为 `realm=internal && status=active && !mustChangePassword`（human 与 agent 均可；不再要求 `actor_kind=human` 或 `role=admin`）→ 建立 audience=hive 会话；`/api/admin/*` 仍由既有 `isInternalAdminSnapshot` 门只放 admin（hive audience + admin + internal human），管理组页面 `RequireAdmin` 不变。
   - Web：`RequireAdmin` 的权限不足态文案保持「需要管理员权限」；hive 壳层对非 admin 渲染侧栏时显示「应用」组中能力门通过的条目（见 2）。
2. **hive 侧栏对普通 internal 员工按能力显示应用自助条目**：
   - `nav-items.ts`：`HIVE_NAV_GROUPS` 的「应用」组拆分「管理性条目（admin-only：应用目录、联系线索、短信服务、阿里云 RAM、错误监控、技能库、Dive、模型管理、Token API、Chat 应用、Magpie、积分管理）」与「自助条目（admin 直通、非 admin 按 `capability`/`capabilityAny`：交易 `/pay`、域名管理 `/domains`、隧道 `/tunnels`、WebRTC `/webrtc`、工作邮箱 `/mail`）」；新增 `item.adminOnly`（或复用组级 admin 语义只作用于管理条目）与 `visibleNavGroups` 逻辑：非 admin 时管理组（员工管理/客户管理/企业管理/权限模板/系统）与管理条目隐藏，自助条目按 `can(x)` 显示；命令面板同源；`AppSidebar` 传入 `can`。
   - 非 admin 的 hive 顶栏作用域切换器保持既有口径（全站仅 admin；非 admin 只见「我的资产」或静态）。
   - hive `/` index 对非 admin 落到第一个可见自助条目（无可见条目时显示无可用应用的权限不足态 / 不做空白页）。
3. **accounts「我的应用」与首页聚合为单一「Hive」应用**：
   - `lib/app-entry.ts`：internal 入口不再把 pay/tunnels/webrtc/domains/mail/tokens/tokenapi/contact/bugsink/skills/magpie/models/dive 等 hive 托管应用映射到 accounts 路由；新增聚合：internal 账号（`resolveAppEntry` 新增 `isInternal` 选项）看到统一 `{ kind: "hive", href: hiveOrigin() + "/" }` 的「Hive」应用（Icon 用 `APP_GLYPHS.hive` lucide 字形兜底——图标库无 hive 母图；名称「Hive」）；Chat 等外站产品仍按产品入口；external 账号行为不变（仅其可用产品应用，不出现 Hive 卡）。
   - `/api/me/apps`：对 internal 账号在返回列表中把 hive 控制台应用折叠为单个 `key: "hive"`、`name: "Hive"`、`category: "module"`、`entryUrl: "/"` 条目（服务端聚合，保留真实 hive 页面可见性判断：至少一个 hive 应用可用才返回该卡）；external 账号响应不变。admin 账号同样看到聚合后的「Hive」卡（管理端各页在 hive 内）。
   - 前端 `my-apps-page.tsx` / `accounts-home-page.tsx`：用聚合结果渲染（`Hive` 卡 + 外站产品卡）；`AppIcon` 增加 `hive` 字形（如 `LayoutGridIcon`/`HouseIcon` 待定，无母图不走图标库）。
4. **清理 accounts 域控制台残留**：
   - `router.tsx` `accountsRoutes()`：删除 `/pay/*`、`/tunnels`、`/webrtc`、`/domains`、`/mail`、`/mail/settings`、`/tokens` 路由（Alpha 零兼容）；旧链接（书签/外链/`pay-help-dialog` 文案里的 `account.fde2e.com` 登录说明）一律指向 hive；accounts 域访问这些路径 → NotFound（或重定向到 hive 对应路径并带 `redirectTo` 提示登录——选取：NotFound 并给出「请从 Hive 管理端打开」）。
   - `account-security-page.tsx`：`/tokens` 链接改为 hive 管理端 `/tokens` 外链（仅 internal 且有 tokens:read 时仍显示卡片）；`/mail/settings` 链接改为 hive `/mail`（或按工作邮箱卡片只展示地址 + 跳 hive）；`account-menu.tsx` hive 入口的 `AccountMenuContent` 对 `entry === "accounts"` 的「我的应用/账号信息/关联的应用/我的组织」保持；`Menu` 中 hive 侧「我的 WebRTC」等文案不变。
   - `lib/app-entry.ts` `ACCOUNTS_ROUTES` 删除控制台键；`orgs-pages.tsx` 的应用候选列表（`api.myApps()`）继续基于新 `/api/me/apps`（聚合后 external 组织可用应用仍为外站产品）。
   - `apps/web` 残留 `account.fde2e.com/pay` 类文案检查：`pay-help-dialog.tsx` 文案「先在 account.fde2e.com 登录再回跳 hive」保留（登录入口在 account 域，非控制台页）；无 `account.fde2e.com/pay` 字样；`deploy`/`docs` 同步检查。
5. **规格 delta**：`account-realms`（统一登录中心与双入口 Host 分流 + Hive 登录跳转与 SSO 换取会话）、`console-ux`（统一全局壳层 + 用户端边界与内部术语排他 + 用户端应用卡片与首页版式）、`nav-capability`（导航条目按能力显示）、`app-catalog`（应用入口可见性与停止服务）。

## Capabilities

### Added Capabilities
- （无新增 capability）

### Modified Capabilities
- `account-realms`：hive 对 internal 账号（human 与 agent）开放会话（自助页按能力）；external 仍禁止。
- `console-ux`：hive 壳层非 admin 显示能力通过的应用自助条目；accounts「我的应用」/首页聚合单一「Hive」卡；accounts 域控制台路由移除。
- `nav-capability`：hive 导航非 admin 显示自助条目、隐藏管理组/管理条目。
- `app-catalog`：internal 账号「我的应用」单一「Hive」聚合入口。

## Impact

- 后端：`server/internal/httpapi/auth_sso.go`（issue/exchange 权限条件 + 测试）、`orgs_me.go`（`/api/me/apps` 聚合）、`account_domains_test.go`（SSO 非 admin 用例改为允许 internal 员工 / 仍拒 external+agent）、`orgs_me` 相关测试、`server/api/openapi.json` 若响应形状变化（myAppDTO 不变，仅聚合）；审计 `sso.issue/sso.exchange` 失败分支更新。
- 前端：`lib/app-entry.ts`（聚合 + 删 ACCOUNTS_ROUTES 控制台键 + `isInternal` 选项）、`components/blocks/nav-items.ts`（`adminOnly`/自助条目 + `visibleNavGroups` + `AppSidebar` 传 `can`）、`routes/accounts/my-apps-page.tsx`、`routes/accounts/accounts-home-page.tsx`、`components/blocks/app-sidebar.tsx`、`routes/router.tsx`（accounts 路由删控制台页）、`routes/account-security-page.tsx`、`routes/accounts/app-entry-action.tsx`、`lib/app-icon.ts`（`hive` 字形 + 不在 `ICON_LIBRARY_KEYS`）、`routes/guard`/`hive-login` 文案（非 admin 允许提示）、相关 tests（`app-entry.test.ts`、`accounts-pages.test.tsx`、`nav-items.test.ts`、`account-menu.test.tsx`、`account-security-page.test.tsx`、`router.test.ts`、`sso-redirect-gate.test.tsx`/`sso-exchange-gate.test.tsx`）。
- 部署/文档：无 nginx 变化；`pay-help-dialog.tsx` 文案检查；OpenSpec delta 4 个 capability。

## Non-Goals

- 不给 external 账号开放 hive 管理端或 hive 自助页（external 仅外站产品应用）。
- 不改 hive 管理组权限（员工/客户/企业/应用目录/权限模板/系统仍 admin-only）。
- 不删除 hive 管理端既有页面与路由；不删除 `pay.fde2e.com` 网关。
- 不新增/重做 hive 管理端视觉设计；不做「我的应用」卡片新视觉（沿用 #48 卡片形态）。
- 不保留 accounts 域 `/pay` 等旧路由的兼容重定向（Alpha 零兼容；直接 NotFound）。
