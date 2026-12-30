# auth-worker Specification (delta: rename-accounts-host)

## MODIFIED Requirements

### Requirement: auth worker 面边界（引擎内嵌不变）

`auth.worker.fde2e.com` SHALL 只是 hive API 之上的**服务级身份核验面**：认证引擎
（better-auth）MUST 继续内嵌 `apps/api` 进程与同一数据库，本 change MUST NOT 抽取容器、
MUST NOT 提供登录/注册/改密/登出/会话签发等用户面端点；人类账号的登录域 MUST 变更为统一
登录中心 `account.fde2e.com`（Alpha 零兼容一次性切换，原「用户登录域必须仍只有
hive.fde2e.com」不再成立），`hive.fde2e.com` 仅作为内部管理端通过 accounts 登录换取
host-only 管理会话。

#### Scenario: 引擎仍在 hive 内

- **WHEN** 检查 auth worker 面实现
- **THEN** 会话解析由 `apps/api` 内的引擎实例完成（`auth.api.getSession`），
  无独立认证进程/镜像/数据库

#### Scenario: 非核验端点不存在

- **WHEN** 在 auth worker 面请求 `/api/*`（如 `/api/auth/me`）
- **THEN** 返回 404，不触达 hive 产品面路由
