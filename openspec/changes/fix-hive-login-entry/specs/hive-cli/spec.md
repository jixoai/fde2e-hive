# hive-cli Specification (delta: fix-hive-login-entry)

## MODIFIED Requirements

### Requirement: CLI 登录 origin 与账密流

`hive auth login` 的浏览器授权页与换票端点 MUST 走统一登录中心 `ACCOUNTS_ORIGIN`（默认
`https://account.fde2e.com`，可 env/flag 覆盖）：打开 `<ACCOUNTS_ORIGIN>/cli/authorize`，
交换 `POST <ACCOUNTS_ORIGIN>/api/cli/token`；换取 PAT 后所有 API 请求仍以 `origin`（默认
`https://hive.fde2e.com`）携带 `Authorization: Bearer`，不依赖跨域 cookie；`hive oauth
consents list` 走 hive host 的 `GET /api/oauth/consents`。交付二进制为 Go `cli/`。

#### Scenario: 授权页指向 accounts 域

- **WHEN** 未登录用户运行 `hive auth login` 且未覆盖 origin
- **THEN** 浏览器打开 `https://account.fde2e.com/cli/authorize?...`，回调换票请求发往 accounts 域
  `/api/cli/token`，后续管理命令请求发往 hive 域并携带 Bearer PAT

#### Scenario: hive 域不再提供密码登录

- **WHEN** 对 `https://hive.fde2e.com` 发起 `POST /api/auth/login` 等密码/通行密钥登录端点
- **THEN** 返回 404/405，不接受密码或通行密钥直输
- **WHEN** 浏览器访问 `GET https://hive.fde2e.com/login`
- **THEN** 返回 200，由 hive SPA 渲染 Hive 登录入口页（仅「使用 FDE2E 账户登录」入口跳 accounts 登录并保留 `redirectTo`，不采集密码/通行密钥）
