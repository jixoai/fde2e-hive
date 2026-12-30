# Tasks: feat-domain-scope-grants

## S. 规格

- [ ] S1 `domain-management` delta：新增 Requirement「域名范围授权（子树）」+ 修改「域名管理权限、能力与令牌 scope」补 internal-only realm 强制与范围入口强制
- [ ] S2 `account-realms` delta：能力可授予范围补 `domain_scope` 维度（不改 realm 矩阵）
- [ ] S3 `openspec validate feat-domain-scope-grants --strict --json` 通过（无新增 >500 字 WARNING）

## M. 迁移与纯函数

- [ ] M1 迁移 `server/db/migrations/0049_domain_scope_grants.sql`：`capability_grants.domain_scope` / `org_capability_grants.domain_scope`（text NULL、CHECK：≤253、合法点分标签小写域名、无 `*`/空白/路径；`domain_scope IS NOT NULL` 时 capability_slug 必须 `domains:*`），唯一性覆盖 `COALESCE(domain_scope,'')`，索引 `capability_grants(account_id, capability_slug)` 兼容；完整 Down
- [ ] M2 新增 `server/internal/domainscope`：`NormalizeScope`、`ScopeCovers(scope, fqdn)`、`ScopeContains(parent, child)`、`MatchAny(scopes, fqdn)` 纯函数 + 表驱动单测（大小写/尾点/标签边界 `evil-example.com` 不命中 `example.com`/`@`与`*.`/多级 `**.qaq.example.com` 覆盖 `x.y.qaq.example.com`/拒绝通配符输入/punycode ASCII）
- [ ] M3 `~/go/bin/sqlc generate`（v1.29.0）；迁移测试：0049 Up/Down 与 CHECK 负例、旧唯一键语义保持

## H. 服务端强制

- [ ] H1 `domains.go`：`domainsAccess` 加 realm 强制（`snap.Account.Realm != "internal"` → 403 `E_FORBIDDEN` + failed 审计 `capability.denied` `reason=realm_external`，在 `enforceAppGate` 之前）；保留 admin 直通与 app gate
- [ ] H2 范围授权解析：`domainScopeGrants(ctx, snap)` 查询直接 `capability_grants` + 组织继承 `org_capability_grants` 的 `domains:read|write|release` 范围（admin/无 scope 授权 → 全量模式）
- [ ] H3 `domainsList`：范围账号只返回命中范围的域名（分页与 total 与过滤口径一致；全量账号行为不变）
- [ ] H4 `domainRecordsList`/`domainRecordCreate`/`domainRecordUpdate`/`domainRecordDelete`：按 `domainName`（更新/删除从 `GetRecord` 取得的 `DomainName`）校验范围；范围外 403 `E_FORBIDDEN` + failed 审计 `reason=domain_scope_denied`（meta 含 domainName/rr 等，不含密钥/上游原文）
- [ ] H5 `/me` 能力条目（`CapabilityDTO`/`CapabilityTechnical`）新增可选 `domainScope`（无 scope 时不出现或 null），派生 implied read/write 继承同 scope 字段
- [ ] H6 admin 能力载荷（`AdminCapabilityDTO`/`effectiveCapabilityDTOs`/`directCapabilityDTOs`）能读回 `domainScope`（只读字段，不新增写入端点）；OpenAPI 重新生成（`go run ./cmd/hive spec emit`）且 `spec check`/`lint-cli` 绿
- [ ] H7 测试：范围匹配 HTTP 集成（含直接授权、组织继承、write 蕴含 read 继承 scope、外部 realm 一律 403 含 public_on 状态、旧无 scope 行为不变、审计 reason）；`cd server && TEST_DATABASE_URL=postgres://hive:hive@127.0.0.1:15432/hive_domain_scope go test ./internal/domainscope ./internal/config ./internal/httpapi -count=1`（隔离库，先建库）

## V. 复核与收尾

- [ ] V1 独立子代理复核（P0/P1 清零）
- [ ] V2 更新 `domain-management` 基线规格同步与 docs（README/cli-parity 如涉及），PR 合并 main + 归档 change + fde2e 指针
