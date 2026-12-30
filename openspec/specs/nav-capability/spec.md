# nav-capability Specification

## Purpose

让 Hive 左侧导航、命令面板、页面能力门与服务端 API 使用同一套能力标识：每个模块条目声明
`capability`，无能力隐藏/拒绝，admin 直通的判定在导航、页面与 API 三处一致。

## Requirements

### Requirement: 导航条目按能力显示

两入口各自使用同一导航表单源（`nav-items.ts`）：管理端（hive）侧栏与命令面板为 6 分组（员工管理/客户管理/企业管理/应用/权限模板/系统），全部 admin-only，其中「应用」组含应用目录、短信服务、阿里云 RAM、域名管理、隧道、WebRTC、工作邮箱、交易等（能力门 `tunnels:read`/`webrtc:read`/`domains:read`/`mail.basic` 等，admin 直通），「系统」组含 OIDC 应用、API 令牌、审计日志、注册策略；用户端（accounts）扁平导航仅消费级条目（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织，我的组织按成员/申请显隐），MUST NOT 出现隧道/WebRTC/域名管理/工作邮箱/访问令牌/交易等控制台导航项（相关页面仍可经 登录与安全 卡片、我的应用 卡片或 `/pay` 双入口路由到达）。每个非公开模块条目 MUST 声明 `capability`，非 admin 缺能力时 MUST 隐藏。

#### Scenario: 无能力时隐藏模块入口

- GIVEN 非 admin 账号无任何能力
- WHEN 渲染用户端侧栏或命令面板
- THEN 扁平导航仅保留首页/我的应用/账号信息/登录与安全/关联的应用等公开条目，隧道/WebRTC/域名管理/工作邮箱/访问令牌与其它能力门条目不可见；管理端 6 分组导航对非 admin 整组隐藏。

#### Scenario: 授予能力后可见

- GIVEN 非 admin 账号被授予 `tunnels:read`
- WHEN 渲染用户端侧栏并直接访问 `/tunnels`
- THEN 用户端扁平导航不出现「隧道」等控制台条目（控制台条目只在管理端「应用」组展示），该账号直接访问 `/tunnels` 按 `tunnels:read` 能力门放行。

#### Scenario: 域名管理按 domains:read 显隐

- GIVEN 非 admin 账号被授予 `domains:read`
- WHEN 渲染账户用户端侧栏或命令面板
- THEN 用户端导航不显示「域名管理」条目（accounts 仅消费级条目）；直接访问 `/domains` 仍按 `domains:read` 能力门放行（持有 `domains:write` 时 `/me` 派生 `domains:read` 故可见，admin 直通）。
- GIVEN internal admin
- WHEN 渲染管理端侧栏（「应用」组）
- THEN 「域名管理」条目可见（admin 直通），且与短信服务、阿里云 RAM 相邻成组，其后依次为隧道、WebRTC、工作邮箱。

#### Scenario: 管理端应用组条目齐全

- GIVEN internal admin
- WHEN 渲染管理端侧栏与命令面板（「应用」组与「系统」组）
- THEN 「应用」组含应用目录、短信服务、阿里云 RAM、域名管理、隧道（`/tunnels`）、WebRTC（`/webrtc`）、工作邮箱（`/mail`）、聊天/机器人类应用与交易等；「系统」组含 OIDC 应用、API 令牌（`/tokens`）、审计日志、注册策略；短信服务 → 阿里云 RAM → 域名管理 保持三连相邻，API 令牌不在「应用」组。

### Requirement: 路由与 API 同源权限门

上述模块路由 SHALL 以 `CapabilityGate` 兜底直接访问（缺能力显示权限不足态），服务端相应 API
SHALL 在令牌 scope 之外校验账号能力（admin 直通，`write` 蕴含 `read`），使导航、页面与 API
对权限的判定一致。

#### Scenario: 直接访问被拒
- GIVEN 非 admin 账号无 `dive:read`
- WHEN 直接访问 `/apps/dive` 或调用 `/api/dive/profiles`
- THEN 页面显示缺 `dive:read` 的权限不足态，API 返回 403 `E_FORBIDDEN`。

#### Scenario: 域名管理路由与 API 同源权限门
- GIVEN 非 admin 账号无 `domains:read`
- WHEN 直接访问 `/domains` 或调用 `/api/domains/channels`
- THEN 页面显示缺 `domains:read` 的权限不足态且不请求域名接口，API 返回 403 `E_FORBIDDEN`；
  持有 `domains:read` 时页面与 API 放行（`domains:write` 蕴含 `read`）。

#### Scenario: admin 直通
- GIVEN admin 账号
- WHEN 访问上述任意模块
- THEN 导航全部可见且 API 放行。

### Requirement: 能力目录与作用域口径一致

迁移 0035 SHALL 为 Dive/模型管理/Token API 补齐能力定义；Web 能力目录 MUST 与之一致
（含新增 `dive|models|tokenapi` 组）并保持风险分级/预设派生测试同步。

#### Scenario: 目录完整
- WHEN 读取能力目录或打开能力分配页
- THEN 可看到 `dive:*`、`models:*`、`tokenapi:*` 并可按组授予。

#### Scenario: 高阶能力蕴含低阶能力出现在 /me
- GIVEN 非 admin 账号持有全局 `sms:admin`（或 `sms:write`/`sms:send`）能力
- WHEN 调用 `GET /api/auth/me`
- THEN capabilities 同时含被蕴含的条目（`sms:admin` ⇒ `sms:write`+`sms:send`+`sms:read`；
  `sms:write`/`sms:send` ⇒ `sms:read`，不发布 `sms:send` 给 `sms:write`），且派生条目继承原授予
  的 `expiresAt`，使控制台 `can(x)` 与服务端排序一致。
