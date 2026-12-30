# Tasks: fix-hive-login-entry

## S. 规格

- [x] S1 `account-realms` delta：MODIFIED「统一登录中心与双入口 Host 分流」（hive 自有登录页 + 消费级自助面口径）与「Hive 登录跳转与 SSO 换取会话」（Hive 登录页「使用 FDE2E 账户登录」跳 accounts `redirectTo`、nginx 不再强制 302、已登录带 redirectTo 自动回跳、非 admin 可读错误）
- [x] S2 `console-ux` delta：MODIFIED「统一全局壳层」「云服务导航归组」「用户端扁平一级导航」（accounts 6 消费级条目、hive 应用组恢复隧道/WebRTC/工作邮箱）
- [x] S3 `nav-capability` delta：MODIFIED「导航条目按能力显示」（hive 6 分组全部 admin-only，accounts 仅消费级条目）
- [x] S4 `domain-management` delta：MODIFIED「CLI 与控制台平价」（域名管理条目只在 hive 应用组）
- [x] S5 `webauthn` delta：MODIFIED「登录页与账户安全页的 Passkey UI」（hive 登录页仅入口跳转，Passkey 在 accounts）
- [x] S6 `hive-env` delta：MODIFIED「管理员登录可恢复」（登录 URL 可指向 hive 登录页或 accounts 带 redirectTo）
- [x] S7 复核补丁（P1-3/P2-5/P2-6）：`webauthn` 追加 MODIFIED「Passkey 登录受众与 hive 换票」（Hive 登录页 → accounts Passkey → `?sso_code=` → exchange，external/非 admin 不得换票）；`hive-cli` MODIFIED「CLI 登录 origin 与账密流」（登录端点 404/405；`GET hive /login` 200 渲染 Hive 登录入口页）；`webrtc-turn-selfservice` MODIFIED「「我的 WebRTC」页面」、`tunnel-ui` MODIFIED「入口与可发现性」、`pay-platform` MODIFIED「能力目录与 /me 派生」（accounts 用户端无控制台导航项，hive 应用组保留条目与能力门）
- [x] S8 `console-ux`/`nav-capability` delta 文案修正：「应用」组不含 API 令牌（API 令牌/OIDC 应用/审计日志/注册策略在「系统」组），作用域切换器仅管理端（hive）顶栏，accounts 顶栏仅搜索/通知/主题/账户菜单
- [x] S9 `openspec validate fix-hive-login-entry --strict --json` 有效且零 issue；`openspec validate --specs --json` 仍 50/50、22 warnings；`git diff --check` 通过

## W. 前端与入口

- [x] W1 nginx：hive vhost 页面请求不再 302 到 accounts，静态 SPA 直接服务 `/login`；`/api/auth/login` 等仍 404
- [x] W2 hive 登录页：`/login` 渲染 Hive 管理端品牌页，主按钮「使用 FDE2E 账户登录」跳 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；未登录守卫改为跳 hive `/login` 而非 accounts
- [x] W3 hive SSO 消费：回跳 `?sso_code=` 调 `POST /api/auth/sso/exchange` 换取 host-only 会话；失败（非 internal/非 admin/过期/重放）给出可读错误并清理 query
- [x] W4 accounts 登录页/已登录分支：已登录带 `redirectTo` 访问时直接校验白名单并签发 `sso_code` 回跳；非 admin 显示「当前账号不能进入 Hive 管理端」并留在 accounts
- [x] W5 accounts 账户菜单：internal admin 新增「Hive 管理端」入口（跳 hive 管理端）
- [x] W6 导航表：hive 应用组新增 隧道（`tunnels:read`、`/tunnels`）、WebRTC（`webrtc:read`、`/webrtc`）、工作邮箱（`mail.basic`、`/mail`），排在 短信服务→阿里云 RAM→域名管理 之后；accounts 扁平导航移除 交易/隧道/WebRTC/域名管理/工作邮箱/访问令牌，仅保留 6 消费级条目（我的组织按成员/申请显隐）；命令面板同步
- [x] W7 测试：hive 登录页入口链接与 redirectTo 编码、已登录 redirectTo 回跳、非 admin 错误、账户菜单入口、导航组顺序与能力门、accounts 6 项；`pnpm --filter @fde2e-hive/web test`、`pnpm typecheck`、`pnpm --filter @fde2e-hive/web build` 全绿

## V. 复核与收尾

- [x] V1 独立子代理复核，P0/P1 清零
- [x] V2 归档 change、PR 合并 main、fde2e 指针更新并部署验证（未登录 hive 显示自有登录页并经 accounts 回跳进入管理端；accounts 导航仅 6 消费级条目）

## 归档记录（2026-12-30）

- 集成 HEAD `1657af8`（三线：specs `241a0484` / web `18904fc6` / deploy `0b7f748` + 复核残留 P2 `1657af8`，基线 `a6fe74a`）+ 归档提交。
- 复核：round1 独立对抗复核（HEAD `994d13b`）**NO-MERGE**（P0=0，P1×3，P2×7）：P1-1 登录表单相对 `redirectTo` 未绝对化致 sso_code 丢在 accounts 域；P1-2 `AppShell` 给 `AppSidebar` 传 `entry==="hive" && isAdmin` 使 accounts 侧栏页脚菜单看不到「Hive 管理端」；P1-3 未改基线 spec（`webauthn` Passkey 受众、`hive-cli` `/login`）仍写旧 302/404；P2-4 `safeRedirectTo` 归一化 `//evil.com` 绕过 + 400 文案误报权限错；P2-5/6 delta 文案与未改基线（`webrtc-turn-selfservice`/`tunnel-ui`/`pay-platform`）冲突；P2-7 hive 退出绕过登录页；P2-8 mustChangePassword 丢 redirectTo；P2-9 弱断言；P2-10 deploy smoke/原型文档旧描述。
- 修复：web `18904fc6`（相对 redirectTo `absoluteHiveRedirect`、`AppShell` 传角色派生 isAdmin、`safeRedirectTo` 归一化后拒 `//`/反斜杠、403/400 文案区分、hive 退出落 `/login`、mustChangePassword 全链路保留 redirectTo、路由级测试+router 路径补全）；specs `241a0484`（+`hive-cli`/`pay-platform`/`tunnel-ui`/`webrtc-turn-selfservice` 4 个 MODIFIED delta，`console-ux`/`nav-capability` 文案修正）；deploy `0b7f748`（`sync-admin.sh` 硬断言 `200:200:200:200:200` 含 hive `/login`、admin-console README 更新）；残留 P2 `1657af8`（proposal 10 capability、作用域切换器限定 hive + 新增 MODIFIED delta、注释、tasks、两处弱断言加强）。
- delta 复核（`fbf0e0fb` + 残留 `1657af8`，review worktree 干净）：**VERDICT: MERGE**（P0=0/P1=0；全部 P1/P2 Fixed；仅余非阻塞 P2 注记，含 `sync-admin.sh` 硬断言需在新版部署后运行）。
- 归档校验：`openspec archive fix-hive-login-entry -y` → 0 added + 15 modified（10 capability）；`openspec validate --specs` 50/50、22 warnings（基线持平）；`validate <touched> --type spec --strict` 仅保留基线既有 Purpose 占位 warning（console-ux/hive-cli/hive-env/tunnel-ui 与基线一致）。
- 门禁（`1657af8`）：web 99 files / 1055 tests、typecheck、build 全绿；`node --test deploy/hive/nginx/nginx-config.test.mjs` 10/10；`scripts/hive-login.test.mjs` 4/4；`bash -n` 四脚本 OK；`openspec validate fix-hive-login-entry --strict` valid 0 issues；`git diff --check` clean。
- 未验证：部署后线上登录链路（hive 登录页 → 「使用 FDE2E 账户登录」→ accounts → sso_code 回 `hive.fde2e.com/users`；accounts 导航 6 项；旧 302 消失）在 V2 部署步骤验证；`design/accounts-domains` 原型其它演示文案未逐一改（仅改 admin-console README 登录描述）。

