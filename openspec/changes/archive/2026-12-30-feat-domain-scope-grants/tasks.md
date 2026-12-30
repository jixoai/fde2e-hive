# Tasks: feat-domain-scope-grants

## S. 规格

- [x] S1 `domain-management` delta：新增 Requirement「域名范围授权（子树）」+ 修改「域名管理权限、能力与令牌 scope」补 internal-only realm 强制与范围入口强制
- [x] S2 `account-realms` delta：能力可授予范围补 `domain_scope` 维度（不改 realm 矩阵）
- [x] S3 `openspec validate feat-domain-scope-grants --strict --json` 通过（无新增 >500 字 WARNING）

## M. 迁移与纯函数

- [x] M1 迁移 `server/db/migrations/0049_domain_scope_grants.sql`：`domains:*` 的 `realm_scope` 回填 `'internal'` 并清理 external（及组织）存量 `domains:*` 授权；新表仅 `capability_grant_domain_scopes(grant_id→capability_grants ON DELETE CASCADE, domain_scope)`，PK `(grant_id, domain_scope)`，CHECK 合法点分标签小写域名（≤253、≥2 标签、无 `*`/空白/路径），触发器限制仅 `capability_slug LIKE 'domains:%'` 可挂范围，防御触发器禁止带范围行的授权改 `capability_slug` 为非 domains；不建组织范围表（`org_capability_grants_validate` 拒绝 internal-only）；完整 Down（恢复 realm_scope `'both'`、清触发器/函数/表、重建原组织范围表/触发器/函数以对称回滚）
- [x] M2 新增 `server/internal/domainscope`：`NormalizeScope`、`ScopeCovers(scope, fqdn)`、`ScopeContains(parent, child)`、`MatchAny(scopes, fqdn)` 纯函数 + 表驱动单测（大小写/尾点/标签边界 `evil-example.com` 不命中 `example.com`/`@`与`*.`/多级 `**.qaq.example.com` 覆盖 `x.y.qaq.example.com`/拒绝通配符输入/punycode ASCII；匹配加固：拒绝单标签、前导/重复点、空白标签、非 punycode 输入）
- [x] M3 sqlc v1.31.1 重新生成；测试：0049 CHECK/触发器负例（通配符/大写/单标签/非 domains 能力/改 slug 防御触发）、删除授权级联清范围、realm_scope 回填 internal（Down 回 `'both'`）、external 存量授权被清理、组织表缺席（Down 重建、再 Up 移除）、既有 `UNIQUE(account_id, capability_slug)` 语义不变

## H. 服务端强制

- [x] H1 `domains.go`：`domainsAccess` 在 `requireScope` 之后、`requireModuleCapability` 之前加 realm 强制（`snap.Account.Realm != "internal"` → 403 `E_FORBIDDEN` + failed 审计 `capability.denied` `reason=realm_external`，external 无论是否持有能力一律被拒）；保留 admin 直通与 app gate
- [x] H2 范围授权解析：`domainScopeGrants(ctx, snap, required)` 查询直接 `capability_grants` + `capability_grant_domain_scopes` 的 `domains:*` 授权（仅未过期、无组织继承；并集语义：任一有效授权行无范围行 → 全量；否则范围为全部范围行并集；admin 直通；无直接授权时 fail-closed 空范围）
- [x] H3 `domainsList`：范围账号只返回命中范围的域名（分页与 total 与过滤口径一致，单通道扫描上限 1000 域名；`page` 溢出守卫返回空页；无范围可命中时短路空页不调用上游）；`/api/domains/channels*` 与 `/api/domains/ram-accounts` 对仅有范围授权的账号 403 + failed 审计（`reason=domain_scope_channel_denied`）
- [x] H3b `domainRecordUpdate`/`domainRecordDelete` 在现有只读 `GetRecord` 后按 `existing.DomainName` 校验范围，范围外 403 且不调用上游写操作（代码注释说明只读前置查询原因）
- [x] H4 `domainRecordsList`/`domainRecordCreate`/`domainRecordUpdate`/`domainRecordDelete`：按 `domainName`（更新/删除从 `GetRecord` 取得的 `DomainName`）校验范围；范围外 403 `E_FORBIDDEN` + failed 审计 `reason=domain_scope_denied`（meta 含 `domainName`、能力、有界范围摘要 `domainScopes` 前 20 条与 `domainScopeCount`，不含密钥/上游原文）
- [x] H5 `/me` 能力条目（`CapabilityDTO`/`CapabilityTechnical`）新增可选 `domainScopes []string`（无范围时不出现；派生 implied read/write 按目标能力的并集范围计算），`apps/web/src/lib/api.ts` 类型同步可选字段
- [x] H6 admin 能力载荷（`AdminCapabilityDTO`/`effectiveCapabilityDTOs`/`directCapabilityDTOs`）能读回 `domainScopes`（只读字段，不新增写入端点）；OpenAPI 重新生成（`go run ./cmd/hive spec emit`）且 `spec check`/`lint-cli` 绿
- [x] H7 测试：范围匹配 HTTP 集成（含直接授权、write 蕴含 read 继承 scope、外部 realm 一律 403 含 public_on 状态与无能力 external 的 realm_external、admin 授予 external domains:* 400、旧无 scope 行为不变、审计 reason 与范围摘要、超大 page 溢出守卫、>100 域名多页扫描与关键字转发）、db 查询直接授权-only（own scoped 多范围/unscoped NULL 行/过期排除）；`cd server && TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_domain_scope go test ./internal/domainscope ./internal/db ./internal/config ./internal/httpapi -count=1`（隔离库，先建库）

## V. 复核与收尾

- [x] V1 独立子代理复核（P0/P1 清零）
- [x] V2 更新 `domain-management` 基线规格同步与 docs（README/cli-parity 如涉及），PR 合并 main + 归档 change + fde2e 指针

## 归档记录（2026-12-30）

- 最终 HEAD `79b499e`（rebase 到 main `481a714` 后含复核修复）+ 归档提交；基线 `481a714`。
- 复核：round1 独立对抗复核（`562b1ce2`，HEAD `83ab722`，基线 `0de98f2`）**NO-MERGE**（P0=0，P1×3）：
  - P1-1 `domains:*` 的 `realm_scope` 仍为 `both`，external 账号可被授予 `domains:*` 并在 `/me` 暴露，与 account-realms delta「internal-only」矛盾；
  - P1-2 `listScopedDomains` 的 `(page-1)*pageSize` 在超大 `page` 下溢出 panic；
  - P1-3 `enforceDomainScope` 审计 meta 缺范围摘要（规格要求 `domainScopes`/`domainScopeCount`）。
  - 修复 `97c83c1`（rebase 后 `79b499e`）：0049 回填 `realm_scope='internal'`、清理 external/组织存量 `domains:*` 授权、移除组织范围表（Down 重建对称）、新增带范围行授权改 `capability_slug` 防御触发器；`ListEffectiveDomainScopeRows` 改为直接授权单查询；`domainsAccess` realm 检查提前到 `requireModuleCapability` 之前（external 一律 `realm_external`）；`listScopedDomains` 溢出守卫 + 空范围短路不调用上游；审计 meta 加有界 `domainScopes`（前 20）+ `domainScopeCount`；`domainscope` 匹配硬化（拒绝单标签/前导重复点/空白/非 punycode）；测试修正 vacuous 断言并补超大 page、>100 域名多页、130 域名扫描、admin 授予 external `domains:*` 400、迁移回填/清理/触发器/Down 重建。
- delta 复核（`79b499e`，全新库 `hive_domain_scope_delta_review`）**VERDICT: MERGE**：P1×3 全部 Fixed；P2-1..P2-8 已修/已确认；仅留非阻塞注记（原始 SQL 直插 external `domains:*` 无 DB 层 realm 触发器、external 权限模板残留 `domains:*` 行运行时跳过、`listScopedDomains` 直接调用 `page<1` 依赖 handler `normalizePage`、范围 `domains:release` HTTP 路径无专项测试、注释小瑕疵）。
- 归档校验：`openspec archive feat-domain-scope-grants -y` → added 2（domain-management / account-realms 新增 Requirements）+ modified 2；`openspec validate --specs` 50/50 passed、22 warnings（基线逐项持平）；`validate domain-management/account-realms --type spec --strict` 均 0 issues。
- 门禁：server `internal/domainscope ./internal/db ./internal/config ./internal/httpapi`（隔离库 `hive_domain_scope_fix2`）全 ok；`spec check` OK；`spec lint-cli` OK；cli tests + `gen --check` OK；`openspec validate feat-domain-scope-grants --strict` valid 0 issues；`gofmt -l` 干净。
- 未验证：真实 AliDNS 实网调用（含 >1000 域名多页截断语义）；web 未跑 typecheck/test（仅类型文件 1 行新增）；不作分配 API/UI（Owner 明确等后续指令）。

