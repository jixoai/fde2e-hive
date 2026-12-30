# Proposal: fix-hive-login-entry

## Why

Owner 2026-12-30 反馈三处登录/导航退化：

- `hive.fde2e.com` 未登录被 nginx 直接 302 到 accounts 登录，Hive 管理端没有自己的登录入口页，
  看起来像「没有 Hive 站」；owner 要求 Hive 保留自有登录页（Hive 管理端品牌 +「使用 FDE2E
  账户登录」主按钮，Sign-in-with-Google 风格），点击后才跳到 accounts。
- accounts 的 `?redirectTo=` 仅在刚完成登录时生效，已登录账号带 `redirectTo` 访问不会自动回跳；
  accounts 账户菜单也缺少 internal admin 的「Hive 管理端」入口。
- 会话统一到 accounts 时，原属 Hive 管理端的内部控制台条目（隧道、WebRTC、工作邮箱）被搬到
  accounts 用户端扁平导航，而 accounts 用户端应是纯消费级门户；这些控制台条目必须回到 hive
  管理端「应用」组，accounts 扁平导航恢复 6 个消费级条目。

## What Changes

1. **Hive 自有登录页**：未登录访问 hive 页面不再由 nginx 302 到 accounts；hive SPA 渲染 Hive
   管理端品牌登录页，主按钮「使用 FDE2E 账户登录」跳转
   `https://account.fde2e.com/login?redirectTo=<当前 hive URL 编码>`。hive 仍不采集密码/通行
   密钥，`/api/auth/login` 等仍 404。
2. **redirectTo 全链路**：accounts 登录页（含 Passkey）登录成功或已登录访问带 `redirectTo` 的
   地址时，均按 hive origin 白名单校验并签发一次性 `sso_code`，302 回
   `<redirectTo>?sso_code=<code>`；hive SPA 以 `POST /api/auth/sso/exchange` 换取 host-only
   管理会话。非 internal 或非 admin 账号得到可读错误「当前账号不能进入 Hive 管理端」并留在
   accounts。
3. **accounts 账户菜单**：internal admin 的账户菜单新增「Hive 管理端」入口。
4. **控制台条目回归 hive**：hive 侧栏「应用」组新增 隧道（`tunnels:read`，`/tunnels`）、
   WebRTC（`webrtc:read`，`/webrtc`）、工作邮箱（`mail.basic`，`/mail`），排在域名管理之后，
   保持 短信服务 → 阿里云 RAM → 域名管理 三连相邻；accounts 用户端扁平导航恢复
   首页 / 我的应用 / 账号信息 / 登录与安全 / 关联的应用 / 我的组织 6 项（交易/隧道/WebRTC/
   域名管理/工作邮箱/访问令牌 等 top-level 项移除；相关页面仍可经 我的应用 卡片、登录与安全
   卡片、`/pay` 双入口到达；`pay-platform` 的导航场景同步为「hive 应用组保留交易条目，accounts 经我的应用卡片/直达 `/pay` 进入」）。
5. **OpenSpec**：更新 `account-realms`、`console-ux`、`nav-capability`、`domain-management`、
   `webauthn`（两条）、`hive-env`、`hive-cli`、`webauthn`、`tunnel-ui`、`webrtc-turn-selfservice`、
   `pay-platform` 共 10 个 capability 的 MODIFIED delta。

## Impact

- 前端：hive 登录入口页（新路由 `/login`）、hive 登录守卫与 SSO 消费、accounts 登录页
  redirectTo 已登录分支、accounts 账户菜单、hive/accounts 导航表与命令面板（`nav-items.ts`）。
- 后端：`/api/auth/sso/issue` 与 `/api/auth/sso/exchange` 复用；accounts 已登录签发前校验
  redirectTo 白名单，非 admin 返回可读错误；无新增管理端点。
- 部署：nginx hive vhost 去除未登录页面请求到 accounts 的 302（静态 SPA 直接服务 `/login`）；
  `pnpm hive:login` 输出保持 accounts 登录 URL 或指向 hive 登录入口页。
- 规格：10 个 capability 的 MODIFIED delta（含 `hive-cli`、`tunnel-ui`、`webrtc-turn-selfservice`、`pay-platform` 的导航场景对齐）。

## Non-Goals

- 不恢复 hive 域密码/通行密钥直登，不新增 hive 认证端点。
- 不改变 SSO code 的签发/换取协议与白名单机制。
- 不改变 accounts 路由可达性（`/tunnels`、`/domains`、`/pay` 等仍按能力门可达），仅调整
  导航层级。
- 不删除 accounts 用户端消费级卡片入口（我的应用 / 登录与安全）。
