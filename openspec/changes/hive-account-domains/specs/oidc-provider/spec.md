# oidc-provider Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: 标准 OIDC Provider

Hive SHALL 在统一账户中心 issuer `https://accounts.fde2e.com` 提供服务（Alpha 零兼容下
从 `https://hive.fde2e.com` 迁移）；同一套 Provider 按 realm 与 client 注册隔离：
internal 业务 client（如 Echo）与 external 应用 client（Chat、TokenAPI 等）分别注册，
外部 client MUST 仅允许 `realm=external` 账号授权，内部 client 可允许 internal，
外部账号 MUST NOT 通过外部 client 取得 internal API 的会话。授权码 MUST 单次、5 分钟过期；
redirect URI MUST 精确匹配；public client MUST 使用 PKCE S256；confidential client 校验
secret hash。协议 MUST 由成熟库实现，不得手写签名/状态机。

#### Scenario: Authorization Code + PKCE

- **WHEN** 标准 client 以 `response_type=code`、合法 redirect、state/nonce、PKCE S256 发起授权并同意
- **THEN** 返回 code；client 以 code+verifier 换得 access/refresh/ID token；userinfo 返回 `sub/email/email_verified`
- **AND** code 再次兑换失败；错误 verifier 失败

#### Scenario: 外部账号与内部 client 隔离

- **WHEN** external 账号试图通过 internal 业务 client 授权
- **THEN** 拒绝并发错误，不发放 code/token；写审计

#### Scenario: 非法 redirect/state/nonce

- **WHEN** redirect URI 不在注册列表、state/nonce 不匹配或缺失
- **THEN** 请求被拒；不发放 code/token；写审计

### Requirement: 客户端管理与 CLI 平价

admin SHALL 能注册/查看/更新/停用/轮换 OIDC client；client secret 只显示一次。
client 管理操作 MUST 默认暴露 CLI（`hive oauth clients ...`）；authorize/consent 是
browser-only 例外并写 `hive-cli:ignore` 理由。client 注册 SHALL 声明允许 realm（internal/external），
`oidc_clients` 迁移新增 realm 列并回填存量 client；管理 API/CLI 校验 realm 与授权时账号 realm 的匹配。

#### Scenario: 注册 Echo client

- **WHEN** 管理员创建 public client `echo-web`，redirect 精确为 Echo callback，scopes `openid profile email`
- **THEN** 返回 client_id（public 无 secret）；CLI/API 均可管理；authorize 只接受该 redirect

#### Scenario: 外部 client 拒绝 internal 账号

- **WHEN** admin 为 external 应用注册 client 并选择 realm=external 后，internal 账号尝试授权
- **THEN** 授权被拒或不发放 token，写审计
