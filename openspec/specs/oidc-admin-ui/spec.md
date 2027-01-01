# oidc-admin-ui Specification

## Purpose
让管理员通过控制台治理第三方 OIDC 应用的注册、回调与凭据生命周期，并让账号本人查看、撤销自己的授权；同一能力提供 CLI 平价。

## Requirements

### Requirement: 管理员 OIDC 应用列表与注册

管理控制台 SHALL 在 hive.fde2e.com 管理端提供服务「OIDC 应用」页面，列出 `GET /api/admin/oauth/clients` 返回的客户端，展示名称、`client_id`、public/confidential、回调地址、scopes、`realm_scope`（internal/external/both）、启用状态与创建时间；支持搜索、类型/状态筛选和分页。页面 MUST 覆盖加载、空、错误、权限不足、正常五态。
管理员 SHALL 通过 `Steps` 组件（Dialog 内嵌形态）的两步工作流调用 `POST /api/admin/oauth/clients` 注册应用：填写 `client_id`、展示名、类型、回调地址、登出回调、后台登出通知、scopes 与 PKCE；public 客户端 MUST 强制 PKCE；confidential 客户端的一次性 secret MUST 只在创建成功响应中出现一次，关闭后不可再次查看。

#### Scenario: 注册 public 应用

- **WHEN** 管理员在步骤 1 填写 `clientId=echo-web`、类型 public、回调地址并提交
- **THEN** 列表出现该应用，类型为 public、无 secret；注册向导弹出一次性创建结果（CLI/配置可复制）

#### Scenario: 创建 confidential 应用只显示一次 secret

- **WHEN** 管理员创建 confidential 应用并关闭成功对话框
- **THEN** secret 不再出现在列表或详情中，只能通过轮换 secret 重新获取

### Requirement: 注册向导的 realm_scope 与 issuer 说明

`realm_scope` 缺省 MUST 拒绝或按创建者选择写入（不隐式给 both）；页面文案 MUST 说明 issuer 为 `https://account.fde2e.com`，internal 业务 client（如 Echo）选 internal、外部产品 client（Chat/Dive/TokenAPI）选 external 或 both。

#### Scenario: realm_scope 编辑与非法值拒绝

- **WHEN** 管理员编辑已有 client 把 `realm_scope` 从 internal 改为 external，或提交非法取值
- **THEN** 合法值保存并写审计；非法值返回 400 并就地报错，不修改 client

### Requirement: 管理员应用详情与危险操作

详情抽屉 SHALL 展示完整元信息、回调地址、scopes、创建者与状态，并调用现有 admin API 支持
停用/启用、轮换 secret；危险操作 MUST 二次确认。停用 MUST 说明新授权与换票被拒绝；
轮换 secret MUST 说明旧 secret 立即失效，并只在成功响应中展示一次新 secret。

#### Scenario: 停用应用

- **WHEN** 管理员在详情中确认停用
- **THEN** 列表状态变为已停用，新的 authorize/token 请求被服务端拒绝

### Requirement: 当前账号的已授权应用

account.fde2e.com 的「关联的应用」SHALL 展示当前账号的 active OIDC 授权列表（普通用户说法：
使用 FDE2E 账号登录过的应用），数据来自 `GET /api/oauth/consents`；每项包含应用名称、
`client_id`、scopes 与授权时间，按消费级账号门户呈现（可搜索；筛选项用白话）。用户 SHALL 能
移除单个应用的关联，移除 MUST 复用 `DELETE /api/oauth/consents/{clientId}` 并立即吊销该
client 下当前账号的 access/refresh token。页面 MUST 覆盖加载、空、错误、正常四态；
external 客户与 internal 员工均在此查看，不按 realm 隔离展示自己的授权；文案 MUST NOT 出现
「OIDC 授权 / 授权范围 / scope」等术语，标题为「关联的应用」、动作为「移除关联」；
该页面属于 accounts 用户端，不出现在 hive 管理端导航。

#### Scenario: 撤销 Echo 授权

- **WHEN** 用户在 accounts「关联的应用」中确认移除 `echo-web`
- **THEN** 该应用从列表消失，旧 access token 调 userinfo 返回 401

### Requirement: CLI 平价

新增 `GET /api/oauth/consents` MUST 在 OpenAPI 中声明 `x-hive-audience=user` 与
`x-hive-name=oauth consents list`，并生成 `hive oauth consents list` 命令；命令 MUST 输出
client_id、名称、scopes、授权时间，且默认表格/`--json` 均复用现有输出约定。新增操作
MUST 通过 `pnpm lint:cli` 与 CLI 覆盖测试。

#### Scenario: CLI 列出授权

- **WHEN** 已登录用户运行 `hive oauth consents list`
- **THEN** 输出自己的授权应用，不包含其他账号的数据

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
