# nav-capability Specification (delta: feat-hive-cloud-ui)

## MODIFIED Requirements

### Requirement: 导航条目按能力显示

两入口各自使用同一导航表单源（`nav-items.ts`）：管理端（hive）侧栏与命令面板为 6 分组
（员工管理/客户管理/企业管理/应用/权限模板/系统）全部 admin-only；用户端（accounts）为扁平
一级导航（首页/我的应用/账号信息/登录与安全/关联的应用/我的组织 + 按能力显示的自助面
隧道/WebRTC/域名管理/工作邮箱/访问令牌）。每个非公开模块条目 MUST 声明 `capability`，
当非 admin 账号缺少该能力时 MUST 隐藏（admin 直通）。隧道（`tunnels:read`）、WebRTC
（`webrtc:read`）、域名管理（`domains:read`）、Dive（`dive:read`）、模型管理（`models:read`）、
Token API（`tokenapi:read`）、短信服务（`sms:read`）条目 MUST 按各自能力显隐（admin 直通）；
管理端「应用」组包含应用目录与域名管理（`domains:read`，admin 直通），且短信服务 → 阿里云 RAM
→ 域名管理相邻成组。

#### Scenario: 无能力时隐藏模块入口
- GIVEN 非 admin 账号无任何能力
- WHEN 渲染用户端侧栏或命令面板
- THEN 扁平导航仅保留首页/我的应用/账号信息/登录与安全/关联的应用等公开条目，隧道/WebRTC/
  域名管理/工作邮箱/访问令牌与其它能力门条目不可见；管理端 6 分组导航对非 admin 整组隐藏。

#### Scenario: 授予能力后可见
- GIVEN 非 admin 账号被授予 `tunnels:read`
- WHEN 渲染用户端侧栏
- THEN 「隧道」条目可见，其余未授权模块仍隐藏。

#### Scenario: 域名管理按 domains:read 显隐
- GIVEN 非 admin 账号被授予 `domains:read`
- WHEN 渲染账户用户端侧栏或命令面板
- THEN 显示「域名管理」条目（`/domains`，icon `NetworkIcon`，关键词含「域名 DNS 解析
  domain alidns」）；未授予时隐藏，持有 `domains:write` 时 `/me` 派生 `domains:read` 故可见（admin 直通）。
- GIVEN internal admin
- WHEN 渲染管理端侧栏（「应用」组）
- THEN 「域名管理」条目可见（admin 直通），且与短信服务、阿里云 RAM 相邻成组。
