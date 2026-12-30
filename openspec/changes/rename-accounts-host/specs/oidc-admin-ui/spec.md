# oidc-admin-ui Specification (delta: rename-accounts-host)

## MODIFIED Requirements

### Requirement: 注册向导的 realm_scope 与 issuer 说明

`realm_scope` 缺省 MUST 拒绝或按创建者选择写入（不隐式给 both）；页面文案 MUST 说明 issuer 为 `https://account.fde2e.com`，internal 业务 client（如 Echo）选 internal、外部产品 client（Chat/Dive/TokenAPI）选 external 或 both。

#### Scenario: realm_scope 编辑与非法值拒绝

- **WHEN** 管理员编辑已有 client 把 `realm_scope` 从 internal 改为 external，或提交非法取值
- **THEN** 合法值保存并写审计；非法值返回 400 并就地报错，不修改 client

### Requirement: 当前账号的已授权应用

account.fde2e.com 的「关联的应用」SHALL 展示当前账号的 active OIDC 授权列表（普通用户说法：
使用 FDE2E 账号登录过的应用），数据来自 `GET /api/oauth/consents`；每项包含应用名称、
`client_id`、scopes 与授权时间，按消费级账号门户呈现（可搜索；筛选项用白话）。用户 SHALL 能
移除单个应用的关联，移除 MUST 复用 `DELETE /api/oauth/consents/{clientId}` 并立即吊销该
client 下当前账号的 access/refresh token。页面 MUST 覆盖加载、空、错误、正常四态；
external 客户与 internal 员工均在此查看，不按 realm 隔离展示自己的授权；文案 MUST NOT 出现
「OIDC 授权 / 授权范围 / scope」等术语，标题为「关联的应用」、动作为「移除关联」；
该页面属于 accounts 用户端，不出现在 hive 管理端导航。

#### Scenario: 撤销 Echo 授权

- **WHEN** 用户在 accounts「关联的应用」中确认移除 `echo-web`
- **THEN** 该应用从列表消失，旧 access token 调 userinfo 返回 401
