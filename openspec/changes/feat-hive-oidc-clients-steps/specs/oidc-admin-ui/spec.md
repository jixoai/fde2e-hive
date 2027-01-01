# oidc-admin-ui Specification (delta: feat-hive-oidc-clients-steps)

## MODIFIED Requirements

### Requirement: 管理员 OIDC 应用列表与注册

管理控制台 SHALL 在 hive.fde2e.com 管理端提供服务「OIDC 应用」页面，列出 `GET /api/admin/oauth/clients` 返回的客户端，展示名称、`client_id`、public/confidential、回调地址、scopes、`realm_scope`（internal/external/both）、启用状态与创建时间；支持搜索、类型/状态筛选和分页。页面 MUST 覆盖加载、空、错误、权限不足、正常五态。
管理员 SHALL 通过 `Steps` 组件（Dialog 内嵌形态）的两步工作流调用 `POST /api/admin/oauth/clients` 注册应用：填写 `client_id`、展示名、类型、回调地址、登出回调、后台登出通知、scopes 与 PKCE；public 客户端 MUST 强制 PKCE；confidential 客户端的一次性 secret MUST 只在创建成功响应中出现一次，关闭后不可再次查看。

#### Scenario: 注册 public 应用

- **WHEN** 管理员填写 `clientId=echo-web`、类型 public、`realm_scope=internal`、回调地址并提交
- **THEN** 列表出现该应用，类型为 public、无 secret，`realm_scope` 展示为内部，且详情里的 CLI 命令可复制

#### Scenario: 创建 confidential 应用只显示一次 secret

- **WHEN** 管理员创建 confidential 应用并关闭成功对话框
- **THEN** secret 不再出现在列表或详情中，只能通过轮换 secret 重新获取

## ADDED Requirements

### Requirement: 注册向导的 Steps 步骤语义

注册「OIDC 应用」对话框 SHALL 使用共享 `Steps` 组件（`variant="dialog"`）组织两步：步骤 1「填写应用标识」→ 步骤 2「配置回调与权限」。
对话框标题 MUST 固定为「注册 OIDC 应用」且 MUST NOT 出现「· {step}/2」或「第 N 步」式手写步数文案；步骤条 MUST 以 `ol`/`li` 呈现并带 `aria-current="step"` 与 `done`/`current`/`upcoming` 状态，当前步内容由该步标题命名；已完成步 SHALL 可经官方按钮回跳且保留草稿，回跳后焦点交给当前步标签；提交在途 MUST 禁回跳。

#### Scenario: 步骤语义与当前步

- **WHEN** 管理员从「OIDC 应用」页打开注册对话框
- **THEN** 步骤条呈现「填写应用标识」「配置回调与权限」两步（步骤 1 `aria-current="step"`、步骤 2 `upcoming`），对话框标题为「注册 OIDC 应用」且无「· 1/2」或「第一步」文案

#### Scenario: 前进、回退与已完成步回跳

- **WHEN** 管理员填写 client_id 与展示名后点「下一步」进入步骤 2，再点「上一步」或点击步骤条中已完成的步骤 1
- **THEN** 当前步随切换更新且 `aria-current="step"` 只落在当前步；已填的 client_id、展示名与回调地址保留；回跳后焦点落到当前步标签

#### Scenario: 提交在途不可回跳

- **WHEN** 在步骤 2 点击「注册应用」且请求仍在途
- **THEN** 已完成步骤降级为不可点击标签，上一步与注册应用按钮禁用，成功后 secret 只在一次性对话框展示

### Requirement: 注册向导的步骤校验与窄屏触控

步骤 1 SHALL 校验 client_id 格式与展示名非空，步骤 2 SHALL 校验至少一条回调地址；校验失败 MUST 驻留当前步、不发送 `POST /api/admin/oauth/clients` 并在当前步就地显示错误。
注册对话框 MUST 将内容区置于独立滚动区、页面与对话框均无横向溢出；窄屏（<md）步骤触发器与页脚按钮触控高度 MUST ≥44px，页脚包含取消/上一步与下一步/注册应用。

#### Scenario: 步骤校验拦截不前进不提交

- **WHEN** 步骤 1 的 client_id 格式非法或展示名为空时点「下一步」，或步骤 2 回调地址为空时点「注册应用」
- **THEN** 不切换步骤、不发 `POST /api/admin/oauth/clients`，当前步就地显示对应错误文案

#### Scenario: 窄屏步骤条与触控

- **WHEN** 390 宽度打开注册对话框
- **THEN** 对话框无横向溢出、内容区独立滚动，步骤触发器与页脚按钮高度 ≥44px
