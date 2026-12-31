# app-catalog Specification (delta: feat-accounts-hive-app)

## MODIFIED Requirements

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

