# Tasks: feat-hive-domain-dns

## S. 规格与契约

- [ ] S1 新增 `openspec/specs/domain-management/spec.md`（Purpose + 域名通道/AliDNS 实时读写/权限 scope/
      409 冲突/审计/CLI 与控制台平价）
- [ ] S2 更新 `openspec/specs/nav-capability/spec.md`：接入组「域名管理」条目（`domains:read`）、
      路由与 API 同源权限门
- [ ] S3 同步 README.md 与 docs/cli-parity.md（迁移号 0039、`hive domains ...`、scope `domains:read|write`）

## M. 迁移与标准层

- [ ] M1 迁移 `server/db/migrations/0039_domain_dns.sql`：`domain_channels` 表、索引与
      `ON DELETE RESTRICT` 外键；提供 Down
- [ ] M2 新增 `server/internal/dns`：`Provider` 接口、`alidns.go` 适配器（Version `2015-01-09`，
      默认 `https://alidns.aliyuncs.com/`，复用 `aliyunrpc`）、`store.go`（`domain_channels` CRUD、
      `RecordCheck`、`CountByRamAccount`、JOIN RAM 账户取名/状态/掩码）；上游错误固定文案、不跟随重定向
- [ ] M3 域名单测：httptest 伪 AliDNS 验证签名/参数/解析/错误/302 不跟随

## H. 服务端 HTTP 与权限

- [ ] H1 `server/internal/httpapi/domains.go`：`domains-ram-accounts-list`、`domains-channels-*`、
      `domains-list`、`domains-records-*` 共 12 个操作（`Cache-Control: no-store`），调用
      `domainsAccess`（会话 + scope + 模块能力）
- [ ] H2 权限与错误码：`nav_capability.go` 加 `domains:read|write` 常量与蕴含；`security.go`
      `tokenScopeOrder` 加 `domains:read|write`（21→23）；`apierr` 加 `E_ALIYUN_PROVIDER`；
      无可用通道/通道停用/绑定账户停用 409，凭据缺失 503
- [ ] H3 `channels test` = DescribeDomains 探针并持久化 `last_checked_at`/`last_check_ok`，返回
      `provider:"aliyun-dns"`；审计 `domain.channel.*` 与 `domain.record.*`（meta 不含密钥/上游原文）
- [ ] H4 `cli_operations.go` 投影 12 个 `domains-*` 操作；OpenAPI emit/check/lint-cli

## C. CLI 与控制台

- [ ] C1 CLI `hive domains channels list|get|create|update|delete|test`、`ram-accounts list`、
      `list`、`records list|create|update|delete`（create/update/delete 需 `--yes`）；单测
- [ ] C2 Web `domains-api.ts` / `domains-hooks.ts`（query keys `["domains", ...]`）；`/domains` 页面
      （通道、域名列表、解析记录表；五态、移动端卡片化、`can("domains:read")`/`can("domains:write")`）
- [ ] C3 路由 `/domains`、导航「接入」组「域名管理」条目、token-scopes 字典与测试；截图脚本

## V. 验证

- [ ] V1 Go 测试（dns、domains HTTP、CLI 命令）全绿；`pnpm lint:cli` 与 `hive gen --check` 绿
- [ ] V2 Web 测试（domains-page / nav-items / token-scopes / capability）全绿；截图可跑
- [ ] V3 `openspec validate feat-hive-domain-dns --strict` 通过；`openspec validate --specs` 无新增
      WARNING；归档与提交

## 审查门禁

- A 轴（规格/契约）：12 个操作 OpenAPI 与 CLI 投影一致、lint-cli 与 CLI 覆盖测试无缺失/漂移。
- B 轴（安全/权限）：scope + 能力双门（admin 直通、write 蕴含 read）、endpoint SSRF 守卫、
  上游错误不回显原文/不跟随重定向、审计不含密钥、账户停用 409。
- C 轴（体验/一致性）：`/domains` 五态、能力门、移动端卡片化、CLI/API/控制台字段与 README 一致。
