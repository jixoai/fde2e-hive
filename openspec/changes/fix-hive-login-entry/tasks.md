# Tasks: fix-hive-login-entry

## S. 规格

- [x] S1 `account-realms` delta：MODIFIED「统一登录中心与双入口 Host 分流」（hive 自有登录页 + 消费级自助面口径）与「Hive 登录跳转与 SSO 换取会话」（Hive 登录页「使用 FDE2E 账户登录」跳 accounts `redirectTo`、nginx 不再强制 302、已登录带 redirectTo 自动回跳、非 admin 可读错误）
- [x] S2 `console-ux` delta：MODIFIED「统一全局壳层」「云服务导航归组」「用户端扁平一级导航」（accounts 6 消费级条目、hive 应用组恢复隧道/WebRTC/工作邮箱）
- [x] S3 `nav-capability` delta：MODIFIED「导航条目按能力显示」（hive 6 分组全部 admin-only，accounts 仅消费级条目）
- [x] S4 `domain-management` delta：MODIFIED「CLI 与控制台平价」（域名管理条目只在 hive 应用组）
- [x] S5 `webauthn` delta：MODIFIED「登录页与账户安全页的 Passkey UI」（hive 登录页仅入口跳转，Passkey 在 accounts）
- [x] S6 `hive-env` delta：MODIFIED「管理员登录可恢复」（登录 URL 可指向 hive 登录页或 accounts 带 redirectTo）
- [x] S7 `openspec validate fix-hive-login-entry --strict --json` 有效且零 issue；`git diff --check` 通过

## W. 前端与入口

- [ ] W1 nginx：hive vhost 页面请求不再 302 到 accounts，静态 SPA 直接服务 `/login`；`/api/auth/login` 等仍 404
- [ ] W2 hive 登录页：`/login` 渲染 Hive 管理端品牌页，主按钮「使用 FDE2E 账户登录」跳 `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`；未登录守卫改为跳 hive `/login` 而非 accounts
- [ ] W3 hive SSO 消费：回跳 `?sso_code=` 调 `POST /api/auth/sso/exchange` 换取 host-only 会话；失败（非 internal/非 admin/过期/重放）给出可读错误并清理 query
- [ ] W4 accounts 登录页/已登录分支：已登录带 `redirectTo` 访问时直接校验白名单并签发 `sso_code` 回跳；非 admin 显示「当前账号不能进入 Hive 管理端」并留在 accounts
- [ ] W5 accounts 账户菜单：internal admin 新增「Hive 管理端」入口（跳 hive 管理端）
- [ ] W6 导航表：hive 应用组新增 隧道（`tunnels:read`、`/tunnels`）、WebRTC（`webrtc:read`、`/webrtc`）、工作邮箱（`mail.basic`、`/mail`），排在 短信服务→阿里云 RAM→域名管理 之后；accounts 扁平导航移除 交易/隧道/WebRTC/域名管理/工作邮箱/访问令牌，仅保留 6 消费级条目（我的组织按成员/申请显隐）；命令面板同步
- [ ] W7 测试：hive 登录页入口链接与 redirectTo 编码、已登录 redirectTo 回跳、非 admin 错误、账户菜单入口、导航组顺序与能力门、accounts 6 项；`pnpm --filter @fde2e-hive/web test`、`pnpm typecheck`、`pnpm --filter @fde2e-hive/web build` 全绿

## V. 复核与收尾

- [ ] V1 独立子代理复核，P0/P1 清零
- [ ] V2 归档 change、PR 合并 main、fde2e 指针更新并部署验证（未登录 hive 显示自有登录页并经 accounts 回跳进入管理端；accounts 导航仅 6 消费级条目）
