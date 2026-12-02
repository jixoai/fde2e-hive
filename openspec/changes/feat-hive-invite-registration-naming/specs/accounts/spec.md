# accounts Specification

## MODIFIED Requirements

### Requirement: 管理面最小能力

系统 SHALL 提供管理员：代开内部账号、创建/吊销/列出邀请注册、列出/禁用/解禁账户、
重置初始密码、读写注册策略、分配/回收能力；全部管理动作 SHALL 落审计。

#### Scenario: 非管理员拒绝

- **WHEN** 非 admin 会话调用 `/api/admin/*`
- **THEN** 403，且记审计
