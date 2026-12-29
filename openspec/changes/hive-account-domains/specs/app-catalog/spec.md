# app-catalog Specification

## Purpose

定义 Hive 应用目录与发布状态（内部可用、尝鲜名单、公开、停止服务），以及应用对权限模板和可授予能力的声明，形成开放/关闭应用的完整闭环。

## ADDED Requirements

### Requirement: 应用目录实体与分类

系统 SHALL 把应用建模为一等实体并持久化应用目录，至少包含三类：产品应用（Chat、TokenAPI、Dive 远程配置）、集成服务（Bugsink、Skills、Magpie 服务、模型管理）与业务模块（联系线索）。应用 SHALL 声明 key、名称、描述、入口路由、分类、默认权限模板、可授予能力白名单与可见 realm；应用列表与入口 MUST 以应用目录为唯一事实源，MUST NOT 依赖硬编码页面列表。

#### Scenario: 目录列出应用与集成服务

- **WHEN** 管理员打开应用管理页
- **THEN** 可见产品应用（Chat、TokenAPI、Dive 远程配置）、集成服务（Bugsink、Skills、Magpie 服务、模型管理）与业务模块（联系线索）的分类视图，每项显示发布状态与默认模板

### Requirement: 应用发布状态与范围

应用 SHALL 具有发布状态 `internal_only | beta | public_on | public_off`；`beta` MUST 支持主体或组织（org）名单。可见与可授权矩阵 MUST 明确：`internal_only` 仅 internal 可见可授权；`beta` internal 可用、external 仅名单内主体或组织可见可授权；`public_on` internal 与 external 均可按能力授权；`public_off`（停止服务）对 external 隐藏入口、拒绝新授权，按应用凭证策略吊销或拒绝续期既有会话并审计，internal 管理面保留状态与数据。状态变更 MUST 记录审计并立即生效，MUST NOT 依赖重新部署。

#### Scenario: 公开应用停止服务

- **WHEN** 管理员将一个 public_on 应用置为 public_off
- **THEN** 外部客户的可见性立即隐藏，新的权限授予被拒；既有会话/凭证按既定应用凭证策略与各应用 spec 失效或降级并审计

#### Scenario: 尝鲜名单

- **WHEN** 应用状态为 beta 且名单包含指定主体或组织
- **THEN** 名单内客户可见并可用，名单外客户不可见且直接访问接口被拒（403）

### Requirement: 应用权限模板与可授予能力

每个应用 SHALL 绑定默认权限模板与允许授予该应用的能力白名单；向主体或组织授予应用时 MUST 只授予该应用白名单内且目标 realm 可授予的能力并排除 internal-only 项。应用授权与模板/组织授权分两层：开通应用只 additive 追加/回收本应用白名单能力，MUST NOT 冲掉其它应用能力、模板基线或组织能力。应用状态、模板与白名单 MUST 在服务端强制，不得只做前端显隐。

#### Scenario: 套用应用默认模板

- **WHEN** 管理员为 external 客户开通 Chat 应用
- **THEN** 仅授予该应用白名单内的 external 可授予能力，不授予 internal 能力，不影响该客户其它应用能力

### Requirement: 应用入口可见性与停止服务

管理端/用户端 SHALL 按发布状态、可见矩阵、应用授权与账号 realm 渲染应用入口；停止服务或不可用时 MUST 展示可读的停止/不可用状态，不产生死链或 500。客户端应用（Chat、TokenAPI、Dive 等）直接调用接口时 MUST 返回明确可读的停止服务错误，并按各自 spec 执行凭证吊销/拒绝续期与审计。

#### Scenario: 已停止应用入口

- **WHEN** 外部用户打开已停止服务的应用入口
- **THEN** 显示应用已停止服务/不开放的说明，不继续请求业务接口

### Requirement: 接入能力作为应用

隧道、域名自助、WebRTC 等自助接入能力 SHALL 登记为接入应用并沿用同一发布状态与授权模型；接入能力 MUST 默认对 external 关闭，需显式置为 public_on/beta 并授权后方可使用，并配置配额/审批策略。

#### Scenario: 自助接入默认不对客户开放

- **WHEN** 外部客户查看可用应用
- **THEN** 隧道/域名/WebRTC 自助入口默认不可见，除非管理员将其置为 public_on 或加入 beta 名单并授权
