# Proposal: feat-domain-scope-grants

## Why

域名管理保持**内部专用**（Owner 2026-12-30 裁决：外部账号不可用；「把部分子域名/域名开放给某些用户自定义」是后续需求）。但后续「把域名分配给其他人」需要权限技术上先有底座：授权要能表达**DNS 子树范围**——`**.xxx.com` 覆盖 `@`（即 `xxx.com`）与 `*.xxx.com`，并允许继续下钻 `**.qaq.xxx.com`、`**.omg.qaq.xxx.com` 再分配。现在的能力授权只有 slug（`domains:read|write|release`），无法表达「只给某账号/组织/应用某个域或子域范围」，也无法在读写路径上强制。本 change 先把**数据模型 + 匹配语义 + 入口强制 + 规格**埋好；**分配 API/UI 不在本 change**（Owner：等明确说「实现将域名分配给其它人」再做）。

同时收口上一轮复核登记的 P2-2 口径不一致：`domains` 应用 `visible_realms=['internal']` 但 `enforceAppGate` 在 `public_on` 下不校验 visible realm、对外部放行。按 Owner「保持内部使用」的决定，域名 API 入口加入 realm 强制：external 一律 403 + failed 审计（即使应用状态被误设为 `public_on/beta` 也不放行）。

## What Changes

1. **域名范围授权数据模型（迁移 0049）**：新增两张范围表 `capability_grant_domain_scopes(grant_id → capability_grants ON DELETE CASCADE, domain_scope)` 与 `org_capability_grant_domain_scopes(grant_id → org_capability_grants ON DELETE CASCADE, domain_scope)`，主键 `(grant_id, domain_scope)`。`domain_scope` 为 ISO 主机名小写、无通配符的**根/子树域**（如 `example.com`、`qaq.example.com`），CHECK 约束长度 ≤253、点分标签合法（每标签 1–63、LDH、不以连字符起止、至少 2 标签、小写、无 `*`/空白/路径）。触发器保证只有 `capability_slug LIKE 'domains:%'` 的授权行可挂范围；「无范围行」= 不限定（现有全部授权行为不变）；「≥1 条范围行」= 仅限所授子树并集。选独立表而非加列：不破坏既有 `UNIQUE (account_id, capability_slug)` 与几十处 `ON CONFLICT` 查询；同一能力可同时对多个根域授权；授权行删除（回收/模板整替/组织解散）自动级联清范围；未来分配 API 只需写 grant 行 + 范围行。
2. **能力语义**：`domains:read|write|release` 可携带 `domain_scope`。`domain_scope='example.com'` 在匹配时覆盖该根域本身及任意层级子域（`@`=`example.com`、`*.example.com`、`*.qaq.example.com` 等），即 `**.example.com` 的语义；匹配按**标签边界**做后缀匹配（`notexample.com` 不得命中 `example.com`）。无 scope 的授权沿用旧行为（全量域名）。范围授权不改变「write 蕴含 read、release 蕴含写读」的蕴含关系（蕴含对象继承该范围授权）。
3. **范围匹配纯函数**（`server/internal/domainscope` 或 httpapi 内）：`NormalizeScope`（小写、去尾点、拒绝通配符/非法形状）、`ScopeCovers(scope, domainName)`（标签后缀匹配）、`ScopeContains(parent, child)`（父范围覆盖子范围；后续分配时校验不能授出比自身更大的范围）。纯函数 + 表驱动单测（含 punycode/大小写/尾点/边界标签）。
4. **入口强制**：`/api/domains*` 记录操作（按 `domainName`）与域名列表均按账号有效范围授权过滤/校验：
   - 账号无任何 `domains:*` 范围授权（全部无 scope 或 admin）→ 全量（现有行为）；
   - 账号只有范围授权 → 列表只返回命中其范围的域名；对范围外域名的记录读写/删除一律 403 `E_FORBIDDEN` + failed 审计（`reason=domain_scope_denied`，meta 含 `domainName`、`capability`、`scopes` 摘要但不含密钥）；列表分页在过滤后仍返回真实 `total`（对 AliDNS 结果按范围过滤后再分页，或按页拉取后过滤——见 tasks 明确实现）。
   - 组织继承的 `org_capability_grants.domain_scope` 与直接授权同规则合并；分别评估（`ListEffectiveCapabilities` 的配套范围查询）。
   - **realm 强制（内部专用）**：`domainsAccess` 对 `realm != internal` 直接 403 `E_FORBIDDEN` + failed 审计（`event=capability.denied`，`reason=realm_external`），在 `requireModuleCapability` 之后，不依赖应用状态是否被改成 `public_on`。`enforceAppGate('domains')` 保留。
   - **通道/RAM 管理端点不放给范围账号**：`/api/domains/channels*` 与 `/api/domains/ram-accounts` 要求**无范围限制**的对应能力或 admin；仅有范围授权的账号调用一律 403 + failed 审计（`reason=domain_scope_channel_denied`）。范围账号可访问 `/api/domains`（按范围过滤）与 `/api/domains/{domainName}/records*`（范围内读写）。
5. **CLI/OpenAPI 操作集不变**（本 change 不加分配 API，也不改 `/api/domains*` 请求/响应形状；仅新增纯函数与内部强制；`domainScopes` 可选字段出现在 `/api/auth/me` 能力条目与 admin 能力载荷，供后续 UI 使用）。
6. **规格**：`domain-management` 新增 Requirement「域名范围授权（子树）」（含 `**.xxx.com` 语义、标签边界、层级下钻、范围不可授出更大范围、入口强制与审计）；改「域名管理权限、能力与令牌 scope」明确 internal-only realm（external 403）；`account-realms`「能力可授予范围」补 `domain_scope` 不改变 realm 规则。
7. **测试**：范围匹配纯函数表驱动；HTTP 集成：`domain_scope` 授权账号能读/写范围内域名及任意层级子域、范围外 403+审计、`*.` 与 `@` 覆盖、标签边界负例（`evil-example.com` 不命中）、组织范围继承、无 scope 旧行为不变、external 账号域名 API 一律 403（包括 `public_on` 状态）；迁移 0049 Up/Down（含 CHECK 负例）。

## Capabilities

### Modified Capabilities
- `domain-management`: 新增「域名范围授权（子树）」Requirement；「域名管理权限、能力与令牌 scope」补充 internal-only（external 403）与范围授权入口强制。
- `account-realms`: 能力可授予范围补充 `domain_scope` 维度（不改变 realm 规则）。

## Impact

- 数据库：迁移 `0049_domain_scope_grants.sql`（两表加列 + CHECK + 唯一性调整，可回滚 Down）。
- 后端：`server/internal/domainscope`（新纯函数包）+ `server/internal/httpapi/domains.go`（入口强制/过滤）、`auth.go`（/me 派生带 `domainScopes`）、`capabilities.sql` 新查询（有效范围授权联合）、`accounts_capabilities.go`（admin 能力载荷透出 `domainScopes`，只读）；sqlc 重新生成（`~/go/bin/sqlc` v1.29.0）。
- 前端：`apps/web/src/lib/api.ts` 的 `Capability` 类型加可选 `domainScopes?: string[]`（只读类型，不改 UI）。不新增页面/按钮。
- 规格：`domain-management`、`account-realms` delta。

## Non-Goals

- 不做分配 API/UI（`POST /api/admin/.../domain-grants` 等）——等 Owner 说「实现将域名分配给其它人」再加（会在本底座上加端点与校验：范围包含关系、记录授权/审计）。
- 不对外开放域名管理（保持 internal_only + realm 强制）。
- 不做 DNS 记录级（单条 rr）粒度授权；本 change 粒度是最小 `**.` 子树（含根域）。
- 不改写已归档的历史 change。
