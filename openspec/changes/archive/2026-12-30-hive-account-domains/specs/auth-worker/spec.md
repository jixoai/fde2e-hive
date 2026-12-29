# auth-worker Specification (delta: hive-account-domains)

## MODIFIED Requirements

### Requirement: auth worker 面边界（引擎内嵌不变）

`auth.worker.fde2e.com` SHALL 只是 hive API 之上的**服务级身份核验面**：认证引擎
（better-auth）MUST 继续内嵌 `apps/api` 进程与同一数据库，本 change MUST NOT 抽取容器、
MUST NOT 提供登录/注册/改密/登出/会话签发等用户面端点；人类账号的登录域 MUST 变更为统一
登录中心 `accounts.fde2e.com`（Alpha 零兼容一次性切换，原「用户登录域必须仍只有
hive.fde2e.com」不再成立），`hive.fde2e.com` 仅作为内部管理端通过 accounts 登录换取
host-only 管理会话。

#### Scenario: 引擎仍在 hive 内

- **WHEN** 检查 auth worker 面实现
- **THEN** 会话解析由 `apps/api` 内的引擎实例完成（`auth.api.getSession`），
  无独立认证进程/镜像/数据库

#### Scenario: 非核验端点不存在

- **WHEN** 在 auth worker 面请求 `/api/*`（如 `/api/auth/me`）
- **THEN** 返回 404，不触达 hive 产品面路由

### Requirement: 账号快照字段

核验成功时响应 SHALL 含 `{ok:true, account, session:{expiresAt}}`：
`account.id/username/displayName/realm/actorKind/createdVia/mustChangePassword`
取自 `user` 表（旧 `kind`/`parentAccountId` 字段 MUST 删除，不再返回）；
`account.capabilities` 为**有效能力集**（自身未过期直接 grants ∪ 所属 active 组织未过期
`org_capability_grants`，同 slug 以自身未过期行优先、多组织取并集），并 MUST 标注每项/
继承能力是否来自组织继承（如能力项携带来源标注或 `inheritedCapabilities` 列表，供消费方
区分直接与组织继承；来源 `capability_grants` / `org_capability_grants`）；
`account.status` 为派生值（`banned` 为真 → `"banned"`，否则 `"active"`）；
`session.expiresAt` 为会话绝对到期时间。

#### Scenario: 字段完整

- **WHEN** 有效会话核验成功
- **THEN** `account` 含 id/username/displayName/realm/actorKind/status/banned/
  mustChangePassword/createdVia/capabilities（含组织继承标注）；`session.expiresAt`
  可解析为时间；不出现旧 `kind`/`parentAccountId`

#### Scenario: 能力继承

- **WHEN** 组织成员会话核验（成员自身无某能力，所属 active 组织持有该未过期能力）
- **THEN** `capabilities` 含自身有效能力与所属 active 组织有效能力的并集（同名以自身未过期为准），
  组织来源能力标注为组织继承；非 active 组织或已过期 grants 不计入
