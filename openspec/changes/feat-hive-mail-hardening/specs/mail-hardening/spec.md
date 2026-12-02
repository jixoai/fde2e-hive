# mail-hardening Specification

## ADDED Requirements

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
