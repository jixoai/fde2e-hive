# Proposal: fix-hive-domain-ttl

## Why

真实 AliDNS 数据打磨发现：阿里云 AddDomainRecord/UpdateDomainRecord 只接受 TTL 600–86400，
当前 Hive 校验允许 1–86400，提交 120 秒会被上游拒绝且错误映射落到通用文案；UI 输入框也未约束下限。

## What Changes

1. 记录创建/更新显式 `ttl` 校验收紧为 600–86400（缺省仍 600；更新省略 ttl 保持原记录值），
   返回 400 `E_VALIDATION`（「ttl 须在 600–86400 秒」）。
2. AliDNS 错误映射新增 `QuotaExceeded.TTL` / `InvalidTTL` → 固定文案「TTL 取值不合法（600–86400 秒）」。
3. CLI `--ttl` flag 同步校验与帮助文案；OpenAPI 描述更新。
4. 更新测试（合法边界 600/86400、非法 599/86401、上游 QuotaExceeded.TTL 固定文案）与
   README / docs/cli-parity / domain-management spec。

## Impact

- 后端：`server/internal/httpapi/domains.go`、`server/internal/dns/alidns.go` 及测试。
- CLI：`cli/internal/cmd/domains.go`；契约：`server/api/openapi.json`。
- 文档/规格：README、docs/cli-parity、domain-management spec。

## Non-Goals

- 不改默认 TTL（仍 600）与 line/priority 语义；不缓存/落库记录。
