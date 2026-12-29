# Proposal: feat-hive-domain-dns

## Why

RAM 账户去耦合（`refactor-hive-aliyun-ram-generic`）后，RAM 账户成为不绑定任何服务的通用凭据实体，
需要有一个真实服务验证通用分层：域名管理（AliDNS）。目前 Hive 控制台的 `/domains` 只是重定向到
隧道代理页，没有真正的域名与解析记录管理；运营需要在 Hive 内查看托管域名、检索/增改删解析记录，
并用同一份 RAM 凭据与既有能力/令牌体系控制访问。

## What Changes

1. **域名通道**：迁移 `0039_domain_dns.sql` 新建 `domain_channels`（name、provider=aliyun、
   ram_account_id REFERENCES `aliyun_ram_accounts` ON DELETE RESTRICT、endpoint、status、
   priority、last_checked_at/last_check_ok）；`server/internal/dns` 提供 Provider 接口与 AliDNS 适配器
   （DescribeDomains / DescribeDomainRecords / AddDomainRecord / UpdateDomainRecord /
   DeleteDomainRecord，Version `2015-01-09`，复用 `server/internal/aliyunrpc`）。
2. **实时读写不落库**：域名列表与解析记录实时经 AliDNS 读写，不写入 Hive 数据库；支持关键字、
   分页与记录默认值（TTL 600、line default、priority 0）；上游错误固定文案不回显原文。
3. **HTTP API**：新增 `/api/domains/ram-accounts`、`/api/domains/channels`（list/get/create/update/
   delete/test，test 用 DescribeDomains 探针并持久化结果）、`/api/domains`（域名列表）、
   `/api/domains/{domainName}/records`、`/api/domains/records/{recordId}`；全部 `Cache-Control: no-store`。
   新增错误码 `E_ALIYUN_PROVIDER`；无可用通道/通道停用/账户停用 409，凭据缺失 503。
4. **权限与审计**：能力 `domains:read|domains:write`（write 蕴含 read，release 蕴含两者，admin 直通）
   与令牌 scope `domains:read|domains:write` 加入白名单；操作写审计
   `domain.channel.create|update|delete|test` 与 `domain.record.create|update|delete`（meta 不含密钥）。
5. **CLI 与控制台平价**：12 个操作投影为 `hive domains channels|ram-accounts|list|records ...`；
   控制台新增 `/domains` 页面（通道区域 + 域名列表 + 解析记录表，五态、移动端卡片化、能力门
   `can("domains:read")`/`can("domains:write")`）；导航「接入」组新增「域名管理」（`domains:read`）。
6. **文档**：README、docs/cli-parity 同步（迁移号 0038/0039）。

## Impact

- 数据库：迁移 `0039_domain_dns.sql` 新表 `domain_channels`（不影响既有表）。
- 后端：新增 `server/internal/dns`、`server/internal/httpapi/domains.go`；`cli_operations.go` 新增 12 个投影；
  `security.go` 令牌 scope 21→23；`apierr` 新增 `E_ALIYUN_PROVIDER`。
- 前端：新增 `/domains` 路由/页面/API hooks；导航与 token scope 字典同步。
- 规格：新增 `domain-management` capability；`nav-capability` 补充域名管理条目与权限门。

## Non-Goals

- 不把域名/解析记录落 Hive 数据库，不做本地缓存。
- 不接入阿里云之外的 DNS 厂商（Provider 接口预留扩展点，当前仅 aliyun）。
- 不提供域名注册/过户或 DNS 账单/价格字段。
- 不实现 `/api/domains` 旧租户域名申请/释放模型（已被隧道模型替代）。
