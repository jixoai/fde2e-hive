# mail-service Specification

## ADDED Requirements

### Requirement: 邮箱凭据用途说明

邮箱管理界面 SHALL 在设置/重置密码时说明凭据用途：`agent` 邮箱密码用于标准 IMAP/SMTP
邮件客户端，MUST NOT 被描述为可登录 Hive 控制台；界面 SHOULD 同时展示 IMAP/SMTP
host/port/secure 与登录名（完整邮箱地址）。

管理员邮箱列表 SHALL 返回客户端连接配置（不含任何密钥），用于重置对话框直接展示。

#### Scenario: AI 员工邮箱重置密码

- **WHEN** 管理员为 `owner_type=agent` 的邮箱生成随机密码或手动设置密码
- **THEN** 对话框展示 IMAP/SMTP 参数和「用于邮件客户端、不能登录 Hive 控制台」说明；
  一次性密码仍只展示一次

#### Scenario: 账号邮箱不受影响

- **WHEN** 管理员为 `owner_type=account` 的邮箱重置密码
- **THEN** 既有「与 Hive 密码同步/独立邮箱密码」语义保持不变
