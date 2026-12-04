# mail-hardening Specification

## Purpose
TBD - created by archiving change feat-hive-mail-hardening. Update Purpose after archive.

## Requirements

### Requirement: 出站配额

系统 SHALL 按邮箱限制每日出站邮件数（默认 200，env 可调）；超过限额的提交 MUST 被拒绝并
写审计；健康/自助页 SHALL 展示剩余额度。限额 MUST 可配置、可回滚，不影响入站/读信。

#### Scenario: 超限拒绝

- **WHEN** 某邮箱当日出站达到限额后再次提交
- **THEN** 返回可读错误；邮件不进入队列；审计记录邮箱/原因；次日恢复

### Requirement: 邮件管理授权 scope

管理面与 Webmail BFF 的邮件操作 SHALL 校验 API Token scope（`mail:read` / `mail:admin`）；
仅 admin 角色不足以让窄 scope 的机器令牌执行邮件管理。Browser session SHALL 继续使用
`mail.basic`/admin 能力门。

#### Scenario: 窄 scope token 被拒

- **WHEN** 持有非邮件 scope 的 API Token 调用邮箱管理/BFF 写操作
- **THEN** 返回 403；不产生数据变化

### Requirement: 管理端邮件写操作限流范围与预算

系统 SHALL 对以下三个管理端邮件写操作按管理员账号与客户端 IP 分桶限流：
`POST /api/admin/mailboxes`（`admin-mailboxes-create`）、
`POST /api/admin/mail-aliases`（`admin-mail-aliases-create`）、
`POST /api/admin/mailboxes/{id}/reset-password`（`admin-mailboxes-password-reset`）。
读接口 MUST NOT 受该限流影响。创建邮箱与新增别名共享 30 次/60 秒（burst 30），密码重置独立
10 次/60 秒（burst 10），窗口 60 秒；阈值当前为实现常量，后续可配置。

#### Scenario: 不同管理员或 IP 互不影响

- **WHEN** 管理员 A 在 IP1 达到限额后，管理员 B 从 IP1 或管理员 A 从 IP2 发起同一操作
- **THEN** 各自使用独立额度，不被 A 在 IP1 的超限影响

### Requirement: 管理端邮件写操作限流拒绝与授权顺序

管理员角色与 API Token scope 校验 MUST 先于额度扣减，未授权请求 MUST NOT 消耗任何管理员额度。
超限 MUST 返回 429 与 `E_RATE_LIMITED`，并携带 `Retry-After`（至少 1 秒）；请求 MUST NOT
产生邮箱/别名/凭据/审计等业务写入，或进入 mail domain/engine 写路径（认证中间件更新
`api_tokens.last_used_at` 等通用访问记录不在此范围）。

#### Scenario: 管理端写操作超限拒绝

- **WHEN** 同一管理员从同一 IP 在窗口内超过创建/别名或密码重置的限额
- **THEN** 返回 429 `E_RATE_LIMITED` 与 `Retry-After`；请求不产生邮箱/别名/凭据/审计等
  业务写入，也不进入 mail domain/engine 写路径

#### Scenario: 未授权请求不消耗额度

- **WHEN** 非管理员账号，或缺少 `mail:admin` scope 的 API Token 调用上述三个管理端写操作
- **THEN** 返回 403，且不扣减任何管理员额度

### Requirement: 运行时隔离与并发保护

Stalwart admin MUST 只对 API 内网可见；SnappyMail MUST NOT 访问 admin；登录与自助重置的
argon2 校验 SHALL 受全局并发闸门限制，避免 48MiB API 容器 OOM。

#### Scenario: 并发密码校验

- **WHEN** 多个登录/重置请求同时到达
- **THEN** 密码校验并发不超过配置值；超出返回 429/排队，不 OOM

### Requirement: 健康、备份与证书

健康接口 SHALL 报告内存提示与 failed job；备份 SHALL 可加密或分离 admin secret，并有恢复
演练；`mail.fde2e.com` SHALL 使用专用证书，续期后自动重启 Stalwart。

#### Scenario: 恢复演练

- **WHEN** 运维用最新备份解包到临时目录并启动临时 Stalwart
- **THEN** `/healthz/ready` 200；原始服务不受影响；记录归档
