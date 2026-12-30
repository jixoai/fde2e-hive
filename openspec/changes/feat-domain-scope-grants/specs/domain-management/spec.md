# domain-management Specification (delta: feat-domain-scope-grants)

## MODIFIED Requirements

### Requirement: 域名管理权限、能力与令牌 scope

Hive SHALL 定义能力 `domains:read`/`domains:write`（write 蕴含 read，`domains:release` 蕴含两者；
admin 直通）与令牌 scope `domains:read|domains:write` 并加入白名单；每个 `/api/domains*` 操作
MUST 同时校验会话、令牌 scope 与模块能力（GET 用 read、写操作用 write），不满足 MUST 返回
403 `E_FORBIDDEN` 且不读取或修改数据。能力授权可携带域名范围（见「域名范围授权（子树）」）。迁移 0049 将 `domains:*` 的 `realm_scope` 回填为 internal 并清理 external 存量授权；`domains` 应用保持 internal-only：external 账号调用任意 `/api/domains*` MUST 在能力校验前被拒，返回 403 `E_FORBIDDEN` 并写 failed 审计 `reason=realm_external`，不依赖持有能力或应用发布状态。

#### Scenario: 能力蕴含与 /me
- GIVEN 非 admin 账号持有 `domains:write`
- WHEN 调用 `GET /api/auth/me`
- THEN capabilities 含 `domains:read`（派生条目继承原授予的 `expiresAt`），可读取域名与记录列表；
  仅持 `domains:release` 时派生 `domains:write` 与 `domains:read`。

#### Scenario: 无能力被拒
- GIVEN 非 admin 账号缺少 `domains:read`
- WHEN 调用 `/api/domains/channels` 或 `/api/domains`
- THEN 返回 403 `E_FORBIDDEN`，不调用 AliDNS。

#### Scenario: 令牌 scope 收窄
- GIVEN API 令牌仅含 `domains:read`
- WHEN 调用 `POST /api/domains/channels` 或解析记录写操作
- THEN 返回 403 `E_FORBIDDEN`；只读操作放行。

#### Scenario: admin 直通
- GIVEN admin 账号
- WHEN 访问 `/api/domains*` 任意操作
- THEN 能力与 scope 放行（令牌 scope 仍按其范围收窄）。

#### Scenario: external 账号一律被拒（internal-only realm 强制）
- GIVEN external 账号（无论是否持有 `domains:write`）且 `domains` 应用状态被设为 `public_on` 或 `beta`
- WHEN 调用任意 `/api/domains*` 端点（含列表、记录读写、通道与 RAM 账户管理）
- THEN 返回 403 `E_FORBIDDEN`，不调用 AliDNS，并写 failed 审计 `event=capability.denied`、`reason=realm_external`。

## ADDED Requirements

### Requirement: 域名范围授权（子树）

Hive SHALL 为 `domains:*` 能力授权提供可选域名范围：范围存于关联表 `capability_grant_domain_scopes`（按 `grant_id` 级联删除），值为小写 ISO 主机名点分标签子树根（如 `example.com`），按标签边界后缀匹配并覆盖根域与任意深度子域（`**.` 语义）；授权可附带 0..N 条范围行，无范围行表示不限，有范围行时仅限并集；子范围分配 MUST 校验父范围覆盖（`ScopeContains`）；写/读蕴含继承同一范围。`domains:*` 为 internal-only，组织授权被拒，故无组织范围表/继承。

#### Scenario: 子树匹配与标签边界
- GIVEN 范围 `example.com` 与范围 `qaq.example.com`
- WHEN 对域名做范围匹配
- THEN `example.com` 命中 `example.com`、`www.example.com`、`a.b.example.com`，不命中 `notexample.com`、`evil-example.com`；`qaq.example.com` 命中 `qaq.example.com` 与 `x.y.qaq.example.com`，不命中 `example.com` 与 `other.example.com`；单标签、前导/重复点、空白或非 punycode 输入不命中。

#### Scenario: 无范围授权行为不变与范围合并
- GIVEN 账号直接持有 `domains:write`（无范围行），或直接持有带范围行的 `domains:*` 授权
- WHEN 计算有效能力与 `domainScopes`
- THEN 任一有效直接授权行无范围行时视为不限范围（旧全量行为不变）；仅有范围行时为直接授权行的范围并集；写蕴含的读、发布蕴含的读写使用同一范围并集。

#### Scenario: 入口强制与范围外拒绝
- GIVEN 仅持范围授权（如 `example.com`）的 internal 账号
- WHEN 调用 `GET /api/domains` 或 `/api/domains/{domainName}/records*`
- THEN 列表仅返回命中其范围的域名，按范围过滤后分页且 `total` 为过滤后计数（单通道扫描上限 1000 域名，超出按上游分页顺序截断；超大 `page` 不溢出、返回空页）；范围外域名的列表/新增/更新/删除返回 403 `E_FORBIDDEN`，写审计 failed 且 `reason=domain_scope_denied`（meta 含 `domainName`、能力与范围摘要 `domainScopes`（前 20 条）+ `domainScopeCount`，不含密钥或上游原文）。

#### Scenario: 通道与 RAM 端点不放给范围账号
- GIVEN 账号仅有带范围的 `domains:*` 授权（无无范围授权且非 admin）
- WHEN 调用 `/api/domains/channels*` 或 `/api/domains/ram-accounts`
- THEN 返回 403 `E_FORBIDDEN`，不调用上游，并写 failed 审计 `reason=domain_scope_channel_denied`；admin 或无范围限制的对应能力直通。

#### Scenario: /me 透出 domainScopes
- GIVEN 账号持有带范围的 `domains:write`
- WHEN 调用 `GET /api/auth/me`
- THEN 能力条目带可选 `domainScopes`（派生 `domains:read` 继承 `domains:write` 的范围并集）；无范围授权时不出现该字段。

#### Scenario: 迁移 0049 约束与级联
- GIVEN 尝试写入范围行、删除授权行或变更授权能力
- WHEN 范围含通配符/大写/单标签，或授权行的 `capability_slug` 非 `domains:*`，或已有范围行的授权行被改为非 `domains:*`
- THEN CHECK 约束/触发器拒绝写入；删除 `capability_grants` 授权行时对应范围行级联清除；0049 同时把 `domains:*` 的 `realm_scope` 回填为 internal 并清理 external 存量授权，不创建组织范围表。

### Requirement: 域名范围授权的只读能力载荷

域名能力的只读载荷 SHALL 透出可选 `domainScopes`：`GET /api/auth/me` 能力条目与 admin 能力载荷在授权带范围时包含命中的范围并集（派生 read/write 继承目标授权的范围）；无范围授权时不出现该字段；本 change MUST NOT 提供范围分配写入 API 或 UI。

#### Scenario: 只读载荷字段
- GIVEN 配置了带范围授权的账号（直接授权）
- WHEN 读取 `/api/auth/me` 或查询 admin 能力载荷
- THEN 对应能力条目出现 `domainScopes` 数组（范围并集、小写点分标签）；无范围授权的账号不出现该字段，且不新增任何写入范围的端点。
