# app-catalog Specification

## Purpose
定义 Hive 应用目录与发布状态（内部可用、尝鲜名单、公开、停止服务），以及应用对权限模板和可授予能力的声明，形成开放/关闭应用的完整闭环。

## Requirements

### Requirement: 应用目录实体与分类

系统 SHALL 把应用建模为一等实体并持久化应用目录，至少包含三类：产品应用（Chat、TokenAPI、Dive 远程配置）、集成服务（Bugsink、Skills、Magpie 服务、模型管理）与业务模块（联系线索）。应用 SHALL 声明 key、名称、描述、入口路由、分类、默认权限模板、可授予能力白名单与可见 realm；应用目录 SHALL 同时持久化名单与授权：`app_state_subjects(app_id, subject_type account|org, subject_id)` 承载 beta 名单，`app_authorizations(id, app_id, account_id/org_id 二选一, status active|revoked, source admin|register|org, template_id, granted_by, created_at, revoked_at)` 承载「谁被授权某应用」。应用列表与入口 MUST 以应用目录为唯一事实源，MUST NOT 依赖硬编码页面列表。

#### Scenario: 目录列出应用与集成服务

- **WHEN** 管理员打开应用管理页
- **THEN** 可见产品应用（Chat、TokenAPI、Dive 远程配置）、集成服务（Bugsink、Skills、Magpie 服务、模型管理）与业务模块（联系线索）的分类视图，每项显示发布状态与默认模板

#### Scenario: 初始归类与状态

- **WHEN** 迁移完成并读取应用目录
- **THEN** Chat/TokenAPI 初始 `public_on`、Dive 初始 `internal_only`（后续由管理员开放）、Bugsink/Skills/Magpie/模型管理/联系线索/隧道/域名/WebRTC 初始 `internal_only`；存量外部 Chat 用户获得 active `app_authorizations` 与 `chat.basic`，迁移后仍可访问 Chat

### Requirement: 应用发布状态与范围

应用 SHALL 具有发布状态 `internal_only | beta | public_on | public_off`；状态 × realm 矩阵 MUST 为：`internal_only` internal 可用、external 隐藏且 403；`beta` internal 可用、external 仅名单内主体或所属 active org 可用；`public_on` internal 可用、external 按应用授权可用；`public_off`（停止对用户开放）external 隐藏入口、拒绝新授权与新开通、停止服务处置既有外部凭证，**internal 仍可管理与迭代使用**并保留数据与状态。可用 MUST 同时满足状态允许、active 应用授权或 public_on 下按能力授权规则确立的授权、以及具备对应能力；状态变更 MUST 立即生效并写审计。

#### Scenario: 公开应用停止服务

- **WHEN** 管理员将一个 public_on 应用置为 public_off
- **THEN** 外部客户的可见性立即隐藏，新授权被拒；既有外部凭证/会话按各应用契约失效并审计；internal 管理面仍可查看与迭代

#### Scenario: 尝鲜名单

- **WHEN** 应用状态为 beta 且名单包含指定主体或组织
- **THEN** 名单内客户可见并可用，名单外客户不可见且直接访问接口被拒（403）；组织名单命中以成员所属 active org 判定

#### Scenario: internal_only 对内部可用

- **WHEN** internal 员工访问 internal_only 应用（如 Dive 未公开时）且具备所需能力
- **THEN** 可按授权使用；external 访问同一入口被隐藏/403

### Requirement: 应用权限模板与可授予能力

每个应用 SHALL 绑定默认权限模板与允许授予该应用的能力白名单；向主体或组织授予应用时 MUST 建立/回收 `app_authorizations` 并只授予应用白名单内且目标 realm 可授予的能力（grant 记 `source='app'` 与 `app_key`，排除 internal-only）。应用授权与模板/组织授权分两层：回收应用只回收本应用 `source='app'` 的能力，MUST NOT 冲掉其它应用能力、模板基线或组织能力。应用状态、模板与白名单 MUST 在服务端强制，不得只做前端显隐。

#### Scenario: 套用应用默认模板

- **WHEN** 管理员为 external 客户开通 Chat 应用
- **THEN** 建立 active app_authorizations，仅授予 Chat 白名单内 external 可授予能力（source='app'），不授予 internal 能力，不影响该客户其它应用能力

#### Scenario: 回收应用不冲掉模板基线

- **WHEN** 管理员回收某客户 Chat 应用授权
- **THEN** app_authorizations 置 revoked 且仅回收 source='app' 的 Chat 能力；客户模板/组织授予的 chat.basic 仍在

### Requirement: 应用入口可见性与停止服务

accounts「我的应用」对 internal 账号 SHALL 把 hive 托管的控制台应用（pay/tunnels/webrtc/domains/mail/tokens/contact/bugsink/skills/magpie/models/dive/tokenapi 等）聚合为单一「Hive」入口（跳 `https://hive.fde2e.com/`，图标用字形兜底），外站产品应用（Chat 等）保留独立卡片；external 账号仍按发布状态×realm×授权只显示其可用的外站产品应用（不渲染「Hive」卡）。管理端/用户端 SHALL 按发布状态、可见矩阵、应用授权与账号 realm 渲染应用入口；停止服务或不可用时 MUST 展示可读的停止/不可用状态，不产生死链或 500。客户端应用（Chat、TokenAPI、Dive 等）直接调用接口时 MUST 返回明确可读的停止服务错误，并按各应用唯一契约执行凭证吊销/拒绝并审计。

#### Scenario: 已停止应用入口

- **WHEN** 外部用户打开已停止服务的应用入口
- **THEN** 显示应用已停止服务/不开放的说明，不继续请求业务接口

#### Scenario: 未授权与内部应用不出现在我的应用

- **WHEN** external 客户打开 accounts「我的应用」
- **THEN** 只列出该账号可用的应用；未授权（无 active app_authorizations 且未通过 public_on 授权规则）与 internal_only 应用 MUST NOT 渲染卡片，也不出现「联系管理员开通」引导

#### Scenario: internal 账号的我的应用为单一 Hive 应用

- **WHEN** internal 账号（admin 或普通员工）打开 accounts「我的应用」
- **THEN** 目录中的 hive 控制台应用聚合为一张「Hive」卡（名称 Hive，打开 `https://hive.fde2e.com/`），不逐条渲染 交易/隧道/WebRTC/域名/工作邮箱/应用目录 等卡片；Chat 等外站产品应用保留各自卡片；external 账号不显示「Hive」卡

### Requirement: 接入能力作为应用

隧道、域名自助、WebRTC 等自助接入能力 SHALL 登记为接入应用并沿用同一发布状态与授权模型；接入能力 MUST 默认对 external 关闭，需显式置为 public_on/beta 并授权后方可使用，并配置配额/审批策略。

#### Scenario: 自助接入默认不对客户开放

- **WHEN** 外部客户查看可用应用
- **THEN** 隧道/域名/WebRTC 自助入口默认不可见，除非管理员将其置为 public_on 或加入 beta 名单并授权

### Requirement: 应用图标展示与回退

accounts 用户端「我的应用」与首页快捷卡 MUST 为每个应用渲染图标 tile（40px）：图标源为官方图标库名称路由
`{centerOrigin}/icons/{appKey}/{size}.png`（`VITE_CENTER_ORIGIN` 可覆盖，默认 `https://center.fde2e.com`，
按 tile 逻辑尺寸选 2× 档，取 64/128 档）；图标加载失败或该 key 未在图标库收录时 MUST 回退为 lucide 单色字形
tile（不出现破图占位、不阻塞卡片渲染）。图标为装饰（`aria-hidden`），应用名称仍以文本呈现；
卡片 MUST NOT 以图标请求失败显示错误态或阻塞「打开」入口。

#### Scenario: 有母图应用渲染图标库图

- **WHEN** 外部客户打开 accounts「我的应用」，服务端返回 `chat`、`dive`、`tokenapi`
- **THEN** 对应卡片图标 tile 内为 `<img src="https://center.fde2e.com/icons/chat/64.png">`（dive/tokenapi 同构），
  图片 `aria-hidden`，卡片名称为可读文本

#### Scenario: 加载失败或无母图时回退字形

- **WHEN** `<img>` 触发 `error` 事件，或应用 key 不在图标库（如 `bugsink`、`magpie`、未知 key）
- **THEN** 同一 tile 内改渲染对应 lucide 字形（无图 key 用映射字形；未映射 key 用默认字形），不显示破图

#### Scenario: 图标库环境变量可覆盖

- **WHEN** 构建时设置 `VITE_CENTER_ORIGIN=https://alpha-center.fde2e.com`
- **THEN** `appIconUrl` 返回 `https://alpha-center.fde2e.com/icons/{key}/{size}.png`（去除重复尾斜杠）
