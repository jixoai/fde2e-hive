# domain-management Specification (delta: fix-hive-domain-ttl)

## MODIFIED Requirements

### Requirement: AliDNS 实时读写（不落库）

域名与解析记录 MUST 实时经 AliDNS（2015-01-09 RPC，HMAC-SHA1 签名）读写，MUST NOT 落 Hive 数据库：
域名列表用 DescribeDomains，记录列表用 DescribeDomainRecords，新增/更新/删除用 AddDomainRecord、
UpdateDomainRecord、DeleteDomainRecord（更新/删除前经 DescribeDomainRecordInfo 读取记录身份）；
记录 TTL 取值 600–86400（缺省 600）、line `default`、priority 0，更新省略 ttl/priority/line 时保持原记录值；
上游错误 MUST 映射固定文案，MUST NOT 回显上游原文。

#### Scenario: 列出域名与解析记录
- GIVEN 已配置 active 域名通道
- WHEN 调用 `GET /api/domains` 与 `GET /api/domains/{domainName}/records`
- THEN 响应实时来自 AliDNS，返回分页 `{items,total,page,pageSize}`，`Cache-Control: no-store`，
  Hive 库中不新增域名或记录行。

#### Scenario: 解析记录增改删
- GIVEN 具有 `domains:write` 能力的账号
- WHEN 新增（`rr/type/value` 必填，显式 ttl 须 600–86400）、更新或删除解析记录
- THEN 上游调用成功后返回 `{record}` 或 `{ok:true}`；缺必填字段或 ttl 越界返回 400 `E_VALIDATION`
  （显式 ttl 越界在本地校验阶段即拒绝，先于通道解析与任何上游调用）；
  更新省略 `ttl`/`priority`/`line` 时沿用原记录值而不重置为默认。

#### Scenario: 上游错误固定文案
- GIVEN AliDNS 返回鉴权失败、TTL 不合规或域名不存在
- WHEN 执行域名或记录操作
- THEN 返回 502 `E_ALIYUN_PROVIDER` 固定文案（`QuotaExceeded.TTL`/`InvalidTTL` → 「TTL 取值不合法（600–86400 秒）」），
  响应不含上游原始 Message。
