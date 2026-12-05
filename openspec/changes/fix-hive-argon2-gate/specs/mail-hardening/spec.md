# mail-hardening Specification

## MODIFIED Requirements

### Requirement: 运行时隔离与并发保护

Stalwart admin MUST 只对 API 内网可见；SnappyMail MUST NOT 访问 admin；**所有请求路径中的
argon2 哈希与校验**（登录、注册、浏览器改密、邮箱验证码重置、管理员建号/重置、创建子账号、
邮箱自助改密）SHALL 受同一个有界并发闸门限制，避免 48MiB API 容器 OOM。闸门容量 MUST
默认 1，等待 MUST 有界；超限 MUST 返回 429 `E_RATE_LIMITED` 并带 `Retry-After`。
`dummyPasswordHash` 的包初始化哈希属启动期单次操作，可不在请求闸门内，但 MUST 在调用点
审计中显式标注为例外。

#### Scenario: 并发密码校验

- **WHEN** 多个登录/重置请求同时到达
- **THEN** 密码校验并发不超过闸门容量；超出返回 429/排队，不 OOM

#### Scenario: 并发密码哈希

- **WHEN** 注册、改密或管理员建号等写路径同时到达
- **THEN** 所有 `HashPassword` 调用都先取得同一闸门；超出返回 429 `E_RATE_LIMITED` +
  `Retry-After`，不叠加 argon2 内存

#### Scenario: 调用点审计

- **WHEN** 对 `server/internal/httpapi` 做 `HashPassword`/`VerifyPassword` 调用点审计
- **THEN** 除启动期 dummy 与测试外，每个调用点都能追溯到 `api.hashPassword` /
  `api.verifyPassword` 或显式闸门；不存在绕过闸门的请求路径
