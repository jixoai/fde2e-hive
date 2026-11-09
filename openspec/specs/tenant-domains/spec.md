# tenant-domains Specification

## Purpose
TBD - created by archiving change tenant-domains-and-site-worker. Update Purpose after archive.

## Requirements

### Requirement: 域名申请

系统 SHALL 提供 `POST /api/domains` 为当前登录账号申请
`<service>-<username>.site.fde2e.com` 域名：service slug MUST 来自固定白名单、
username MUST 符合账号规则、完整 host MUST 未命中保留 host，目标 MUST 是合法
`http(s)://` 地址（`target_kind ∈ channel|upstream`）。申请成功 SHALL 写
`domain.apply` 审计（无价格字段）。

#### Scenario: 合法申请

- **WHEN** 用户提交白名单服务与合法目标
- **THEN** 域名以 `status='active'` 落库，返回完整 fqdn 与访问 URL，并写 `domain.apply` 审计

#### Scenario: 非法服务或目标

- **WHEN** service slug 不在白名单、或 target 非 http(s)/含 userinfo/非法 URL
- **THEN** 返回 400 `E_VALIDATION`，不落库，写 `domain.reject` 审计（带 reason）

### Requirement: 域名唯一性与冷却

系统 SHALL 保证 active 域名 fqdn 全库唯一；同一用户同一 service 同时只能有一个 active 域名。
域名释放后保留历史行；同一 fqdn 在 `DOMAIN_COOLDOWN_DAYS` 冷却期内 MUST NOT 被任何人再次申请
（返回 409 `E_DOMAIN_COOLDOWN`＋可申请时间），冷却期满可重新申请。

#### Scenario: 重复申请冲突

- **WHEN** 同一 fqdn 已有 active 域名时再次申请
- **THEN** 409 `E_DOMAIN_CONFLICT`，不产生第二条 active 行

#### Scenario: 冷却期防抢注

- **WHEN** 域名释放后冷却期未满，原主或他人再次申请同一 fqdn
- **THEN** 409 `E_DOMAIN_COOLDOWN`，响应含 `availableAt`；冷却期满后申请成功

### Requirement: 域名列表与释放

系统 SHALL 提供 `GET /api/domains`（普通账号仅自己的域名；admin 可查看全库并按用户过滤）与
`POST /api/domains/:id/release`（仅拥有者或 admin）。释放 SHALL 记录
`released_at`/`released_by` 并写 `domain.release` 审计；已释放域名再次释放 SHALL 返回冲突。

#### Scenario: 释放权限

- **WHEN** 非拥有者且非 admin 的用户请求释放
- **THEN** 403，域名保持 active

#### Scenario: 释放成功

- **WHEN** 拥有者释放 active 域名
- **THEN** 状态变为 released、记录释放时间与操作者、写 `domain.release` 审计

### Requirement: 域名与网关同步（fail-closed）

域名申请 SHALL 同步在 site-worker 建立路由；释放 SHALL 同步吊销路由。任一步同步失败时，
系统 MUST 补偿回滚（申请失败删除域名行；释放失败恢复 active 并尽力重建路由）并返回 5xx，
不得留下「hive 已注册/已释放而网关状态不一致」的持久中间态。

#### Scenario: 网关不可用时申请失败

- **WHEN** site-worker 不可达或拒绝建立路由
- **THEN** 域名行被撤销，返回 503 `E_UNAVAILABLE`，不写成功审计

#### Scenario: 同步配置缺失

- **WHEN** 未配置 `SERVICE_SECRET`
- **THEN** 域名申请/释放返回 503，提示服务互联未配置

### Requirement: 域名选项单一信源

系统 SHALL 提供 `GET /api/domains/options` 返回站点根域、服务白名单、目标类型、冷却天数与
username 规则，供 UI 生成选项与 fqdn 预览，前端 MUST NOT 硬编码这些规则。

#### Scenario: 选项回显

- **WHEN** 已登录用户请求 options
- **THEN** 返回与 shared 常量一致的 service 列表、target 类型与冷却配置
