# app-integrations Specification (delta: hive-app-integrations)

## ADDED Requirements

### Requirement: 导航按职责分层

控制台导航 SHALL 分为 总览 / 接入 / 应用 / 账户 / 管理 五组：`接入` 放对公网暴露与实时能力
（接入点、WebRTC）；`应用` 放内部工具（错误追踪、技能库）；`账户` 放「我是谁」（我的账户、子账号）；
`管理` 放对整个 Hive 的治理（账户管理、API 令牌、能力分配、邀请码、审计、设置），且仅管理员可见。
API 令牌 MUST 位于 `管理`，MUST NOT 位于 `账户`。

#### Scenario: 管理员看到完整分组

- **WHEN** 管理员登录并展开侧栏
- **THEN** 可见 总览/接入/应用/账户/管理；`管理` 内含 API 令牌与审计；`账户` 只含我的账户与子账号

#### Scenario: 普通账号看不到管理面

- **WHEN** 普通账号登录
- **THEN** `管理` 组不渲染；`应用` 仅显示其能力允许的条目；直接访问管理路径得到 403 页面

### Requirement: Bugsink 原生页面

系统 SHALL 在 Hive 内提供错误追踪应用：项目总览、issue 列表（按状态/项目/release 过滤）、
issue 详情（堆栈、事件、release/dist、处置与评论）、接入指引（DSN）。页面 MUST 使用 Hive 统一
壳层与设计系统；MUST NOT 要求用户跳转到独立站点才能完成 v1 范围内的任务。

#### Scenario: 排查一个 issue

- **WHEN** 用户从错误追踪总览进入某项目，打开一条 issue
- **THEN** 可见已回解的堆栈、发生次数与最近时间、release；可执行解决/忽略/评论，操作记入 Hive 审计

#### Scenario: Bugsink 不可用

- **WHEN** Bugsink API 超时或不可达
- **THEN** 页面显示「错误追踪暂不可用」+ 重试；Hive 其它页面不受影响

### Requirement: Skills 原生页面且不含 Agent 能力

系统 SHALL 在 Hive 内提供技能库：目录（搜索/分类/排序）、详情（版本/文件/安装/统计）、
治理（上架/同步/下架/账本）。Hive 内的技能库 MUST NOT 提供 Agent 对话、任务执行或 MCP 入口。

#### Scenario: 浏览与安装

- **WHEN** 用户打开技能库并进入某技能详情
- **THEN** 可见简介、版本历史与安装命令；页面无任何「与 Agent 对话/执行任务」入口

#### Scenario: 治理操作可审计

- **WHEN** 管理员下架一个技能
- **THEN** 状态立即在目录中反映；Hive 审计记录操作者、技能与原因

### Requirement: 外部应用凭据只存服务端

集成 MUST 由 Hive 服务端持有外部应用凭据（Bugsink token、Skills admin 凭据），
浏览器 MUST NOT 获得这些凭据；外部 origin MUST 来自配置，不得硬编码 fde2e 域名。

#### Scenario: 浏览器看不到凭据

- **WHEN** 浏览器请求 `/api/apps/bugsink/projects`
- **THEN** 响应只含业务数据；任何 token/密码不出现在响应、页面源码或前端 bundle

#### Scenario: 自部署更换 origin

- **WHEN** 运维把 Bugsink URL 配置为另一台主机
- **THEN** 集成随配置切换，无需改代码
