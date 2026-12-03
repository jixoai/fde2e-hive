# oidc-provider Specification

## ADDED Requirements

### Requirement: Back-Channel Logout

Hive SHALL 在 discovery 声明 `backchannel_logout_supported=true` 与
`backchannel_logout_session_supported=true`；管理员 SHALL 能为 client 配置精确的 HTTPS
`backchannel_logout_uri`。账号登出、停用、改密或撤销授权时，Hive MUST 向该账号已授权且配置了
URI 的 client 异步 POST 签名 `logout_token`。Token MUST 含 `iss`、`aud`、`iat`、唯一 `jti`、
`sub`、标准 backchannel-logout `events`，有会话时含 `sid`，MUST NOT 含 `nonce`。
投递 MUST 5 秒超时、最多重试 3 次、4xx 不重试；MUST NOT 记录 token 明文；失败 MUST NOT 回滚
主事务。

#### Scenario: 停用账号通知 RP

- **WHEN** 管理员停用一个已授权 Echo 的账号
- **THEN** Echo 的 backchannel URI 收到含该 `sub` 的 logout_token，Echo 终止本地会话

#### Scenario: 登出携带 sid

- **WHEN** 用户在浏览器登出 Hive
- **THEN** 通知含当前会话 `sid`，RP 只终止该会话

#### Scenario: 非法 URI 不投递

- **WHEN** client 未配置 URI 或 URI 非 HTTPS
- **THEN** 不发起投递，主流程不受影响
