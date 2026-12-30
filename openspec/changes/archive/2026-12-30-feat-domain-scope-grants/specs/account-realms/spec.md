# account-realms Specification (delta: feat-domain-scope-grants)

## MODIFIED Requirements

### Requirement: 能力可授予范围

能力定义 SHALL 声明可授予 realm 范围（internal / external / both）。向 external 账号授予 internal-only 能力 MUST 被拒绝；所有管理 API 与资源 API SHALL 按 realm 与能力强制，不得只依赖前端隐藏。能力授权可附带 `domain_scope` 域名范围（见 domain-management）；范围不改变 realm 可授予性。迁移 0049 将 `domains:*` 的 `realm_scope` 回填为 internal 并清理 external 存量授权。

#### Scenario: 越界能力授予被拒

- **WHEN** 管理员向 external 账号授予 `accounts:write` 等 internal-only 能力
- **THEN** 返回 400 或 403，不写入 capability_grants，记审计失败

#### Scenario: 外部资源接口强制拒绝

- **WHEN** external 账号直接调用仅限内部资源的接口（如管理面、邮件与内部接入接口）
- **THEN** 后端按 realm/能力返回 403，不因前端未显示入口而放行

#### Scenario: 域名范围不改变 realm 规则

- **WHEN** 向 external 账号授予带 `domain_scope` 的 `domains:*` 能力（internal-only 能力）
- **THEN** 仍按 realm 可授予性被拒绝（400/403），`domain_scope` 不使能力跨 realm 可授予
