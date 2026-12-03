# oidc-admin-ui Specification

## Purpose
TBD - created by archiving change feat-hive-oidc-admin-ui. Update Purpose after archive.

## Requirements

### Requirement: 管理员 OIDC 应用列表与注册

管理控制台 SHALL 提供服务「OIDC 应用」页面，列出 `GET /api/admin/oauth/clients` 返回的客户端，
展示名称、`client_id`、public/confidential、回调地址、scopes、启用状态与创建时间；支持搜索、
类型/状态筛选和分页。页面 MUST 覆盖加载、空、错误、权限不足、正常五态。

管理员 SHALL 能通过两步向导调用 `POST /api/admin/oauth/clients` 注册应用：填写 `client_id`、
展示名、类型、回调地址、登出回调、scopes 与 PKCE；public 客户端 MUST 强制 PKCE。confidential
客户端的一次性 secret MUST 只在创建成功响应中出现一次，关闭后不可再次查看。

#### Scenario: 注册 public 应用

- **WHEN** 管理员填写 `clientId=echo-web`、类型 public、回调地址并提交
- **THEN** 列表出现该应用，类型为 public、无 secret，且详情里的 CLI 命令可复制

#### Scenario: 创建 confidential 应用只显示一次 secret

- **WHEN** 管理员创建 confidential 应用并关闭成功对话框
- **THEN** secret 不再出现在列表或详情中，只能通过轮换 secret 重新获取

### Requirement: 管理员应用详情与危险操作

详情抽屉 SHALL 展示完整元信息、回调地址、scopes、创建者与状态，并调用现有 admin API 支持
停用/启用、轮换 secret；危险操作 MUST 二次确认。停用 MUST 说明新授权与换票被拒绝；
轮换 secret MUST 说明旧 secret 立即失效，并只在成功响应中展示一次新 secret。

#### Scenario: 停用应用

- **WHEN** 管理员在详情中确认停用
- **THEN** 列表状态变为已停用，新的 authorize/token 请求被服务端拒绝

### Requirement: 当前账号的已授权应用

账户中心 SHALL 展示当前账号的 active OIDC 授权列表，数据来自新增
`GET /api/oauth/consents`；每项包含客户端名称、`client_id`、scopes 与授权时间。用户 SHALL 能
撤销单个应用的授权，撤销 MUST 复用 `DELETE /api/oauth/consents/{clientId}` 并立即吊销该
client 下当前账号的 access/refresh token。页面 MUST 覆盖加载、空、错误、正常四态。

#### Scenario: 撤销 Echo 授权

- **WHEN** 用户在「已授权应用」中确认撤销 `echo-web`
- **THEN** 该应用从列表消失，旧 access token 调 userinfo 返回 401

### Requirement: CLI 平价

新增 `GET /api/oauth/consents` MUST 在 OpenAPI 中声明 `x-hive-audience=user` 与
`x-hive-name=oauth consents list`，并生成 `hive oauth consents list` 命令；命令 MUST 输出
client_id、名称、scopes、授权时间，且默认表格/`--json` 均复用现有输出约定。新增操作
MUST 通过 `pnpm lint:cli` 与 CLI 覆盖测试。

#### Scenario: CLI 列出授权

- **WHEN** 已登录用户运行 `hive oauth consents list`
- **THEN** 输出自己的授权应用，不包含其他账号的数据
