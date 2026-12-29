# domain-management Specification

## Purpose

Hive 域名管理（AliDNS）领域：以域名上游通道绑定通用阿里云 RAM 账户，域名列表与解析记录
实时经 AliDNS 读写且不落 Hive 数据库；以 `domains:read`/`domains:write` 能力与令牌 scope
控制访问，写操作与测试写审计且不泄漏密钥或上游原文；CLI `hive domains ...` 与控制台
`/domains` 页面平价。

## Requirements

### Requirement: 域名通道绑定通用阿里云 RAM 账户

Hive SHALL 以迁移 `0039_domain_dns.sql` 创建 `domain_channels`（name、`provider='aliyun'`、必填
`ram_account_id` REFERENCES `aliyun_ram_accounts` ON DELETE RESTRICT、endpoint、status active|disabled、
priority、`last_checked_at`/`last_check_ok`）；通道 MUST 绑定存在且 `active` 的通用 RAM 账户，
endpoint 缺省 `https://alidns.aliyuncs.com/` 并走 SSRF 守卫，响应只回账户名/状态、掩码与
`secretsConfigured`；`channels test` MUST 以 DescribeDomains 探针并持久化结果。

#### Scenario: 创建通道只回掩码
- GIVEN 具有 `domains:write` 能力的管理员提交 name 与 active 的 `ramAccountId`
- WHEN 创建域名通道并读取列表或详情
- THEN 响应含 `ramAccountId`/`ramAccountName`/`ramAccountStatus`、`endpoint`、
  `accessKeyIdMask` 与 `secretsConfigured`，不含 SK 明文与密文；审计记 `domain.channel.create`。

#### Scenario: endpoint SSRF 守卫
- GIVEN 提交 `http://127.0.0.1:8080/`、`http://10.0.0.5/` 等回环/内网 endpoint，或非阿里云官方域名的公网
  endpoint（如 `https://attacker.example.com/`）（生产环境）
- WHEN 创建或更新域名通道
- THEN 返回 400 `E_VALIDATION`，不落库；生产只接受 https 域名服务阿里云官方域名（`alidns.*.aliyuncs.com`，如
  `alidns.aliyuncs.com` / `alidns.ap-southeast-1.aliyuncs.com`），拒绝其他公网域名与阿里云其它服务域名，
  端点空串视为未提供保持原值；调用时也会复验已存 endpoint（遗留非法行返回 409）；仅 `HIVE_ENV=development` 允许回环联调。

#### Scenario: 只能绑定 active 账户
- GIVEN 某 RAM 账户不存在或为 disabled
- WHEN 创建域名通道或改绑到该账户
- THEN 返回 400 `E_VALIDATION`（「阿里云 RAM 账户不存在或已停用」）。

#### Scenario: 通道测试成功持久化
- GIVEN 通道绑定的 RAM 账户已保存有效凭据
- WHEN 调用 `POST /api/domains/channels/{id}/test`
- THEN 返回 `{ ok:true, provider:"aliyun-dns", latencyMs, checkedAt }`，持久化
  `lastCheckOk`/`lastCheckedAt`，审计记 `domain.channel.test`。

#### Scenario: 通道测试失败不回显上游
- GIVEN 凭据被阿里云拒绝或上游返回异常
- WHEN 调用测试接口
- THEN 返回 502 `E_ALIYUN_PROVIDER` 固定文案，`lastCheckOk:false` 且 `lastCheckedAt` 更新，
  响应不含 AccessKey 或上游原文。

### Requirement: AliDNS 实时读写（不落库）

域名与解析记录 MUST 实时经 AliDNS（2015-01-09 RPC，HMAC-SHA1 签名）读写，MUST NOT 落 Hive 数据库：
域名列表用 DescribeDomains，记录列表用 DescribeDomainRecords，新增/更新/删除用 AddDomainRecord、
UpdateDomainRecord、DeleteDomainRecord（更新/删除前经 DescribeDomainRecordInfo 读取记录身份）；
记录默认 TTL 600、line `default`、priority 0，更新省略 ttl/priority/line 时保持原记录值；
上游错误 MUST 映射固定文案，MUST NOT 回显上游原文。

#### Scenario: 列出域名与解析记录
- GIVEN 已配置 active 域名通道
- WHEN 调用 `GET /api/domains` 与 `GET /api/domains/{domainName}/records`
- THEN 响应实时来自 AliDNS，返回分页 `{items,total,page,pageSize}`，`Cache-Control: no-store`，
  Hive 库中不新增域名或记录行。

#### Scenario: 解析记录增改删
- GIVEN 具有 `domains:write` 能力的账号
- WHEN 新增（`rr/type/value` 必填）、更新或删除解析记录
- THEN 上游调用成功后返回 `{record}` 或 `{ok:true}`；缺必填字段返回 400 `E_VALIDATION`；
  更新省略 `ttl`/`priority`/`line` 时沿用原记录值而不重置为默认。

#### Scenario: 上游错误固定文案
- GIVEN AliDNS 返回鉴权失败或域名不存在
- WHEN 执行域名或记录操作
- THEN 返回 502 `E_ALIYUN_PROVIDER` 固定文案，响应不含上游原始 Message。

### Requirement: 域名管理权限、能力与令牌 scope

Hive SHALL 定义能力 `domains:read`/`domains:write`（write 蕴含 read，`domains:release` 蕴含两者；
admin 直通）与令牌 scope `domains:read|domains:write` 并加入白名单；每个 `/api/domains*` 操作
MUST 同时校验会话、令牌 scope 与模块能力（GET 用 read、写操作用 write），不满足 MUST 返回
403 `E_FORBIDDEN` 且不读取或修改数据。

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

### Requirement: 通道/账户不可用与无通道冲突

Hive SHALL 为域名/记录操作解析域名通道：显式 `channelId` 须存在且 `active`，否则 404/409；
缺省取最高优先级 active 通道，无可用通道 MUST 返回 409 `E_CONFLICT`。绑定 RAM 账户为 disabled 时
读写与测试 MUST 返回 409 `E_CONFLICT`（「绑定的阿里云 RAM 账户已停用」）；凭据缺失 MUST 返回 503。

#### Scenario: 无可用通道
- GIVEN 不存在 active 的域名通道
- WHEN 调用 `GET /api/domains` 或记录操作
- THEN 返回 409 `E_CONFLICT`（「没有可用的域名通道」），不创建通道也不调用上游。

#### Scenario: 显式通道停用
- GIVEN `channelId` 指向 disabled 的域名通道
- WHEN 调用域名或记录操作
- THEN 返回 409 `E_CONFLICT`（「域名通道已停用」）。

#### Scenario: 绑定账户停用
- GIVEN 域名通道绑定的 RAM 账户被置为 disabled
- WHEN 对该通道执行域名/记录操作或测试
- THEN 返回 409 `E_CONFLICT`（「绑定的阿里云 RAM 账户已停用」），不调用上游。

#### Scenario: 通道启用要求账户 active
- GIVEN 域名通道绑定的 RAM 账户为 disabled
- WHEN 通过 update 把通道状态改为 active
- THEN 返回 400 `E_VALIDATION`，通道状态不变。

#### Scenario: 凭据缺失
- GIVEN 绑定账户缺失封存凭据
- WHEN 执行域名/记录操作
- THEN 返回 503 `E_UNAVAILABLE` 固定文案，不调用上游。

### Requirement: 域名操作审计

域名通道与解析记录操作 MUST 写审计事实：`domain.channel.create|update|delete|test` 与
`domain.record.create|update|delete`；meta MUST 只含 domainName/rr/type/channelId 等事实字段，
MUST NOT 含 AccessKey/Secret 明文或上游原文。

#### Scenario: 记录写操作审计
- GIVEN 账号新增、更新或删除解析记录
- WHEN 操作成功
- THEN 审计写入 `domain.record.create|update|delete`，meta 含 domainName/rr/type/channelId 且无密钥。

#### Scenario: 通道操作审计
- GIVEN 管理员创建、更新、删除或测试域名通道
- WHEN 操作完成
- THEN 审计写入对应的 `domain.channel.*` 事件，meta 不含 AccessKey/Secret。

### Requirement: CLI 与控制台平价

Hive SHALL 将 12 个 `/api/domains*` 操作映射为 `hive domains channels list|get|create|update|delete|test`、
`hive domains ram-accounts list`、`hive domains list`、`hive domains records list|create|update|delete`
（create/update/delete 需 `--yes`）；控制台 SHALL 提供 `/domains` 页面（通道、域名、解析记录），
覆盖五态并用 `can("domains:read")`/`can("domains:write")` 能力门，禁 accountType 枚举；管理端
（hive）「应用」组与用户端（accounts）扁平导航均提供「域名管理」条目，旧 `/admin/domains` 收敛到 `/domains`。

#### Scenario: CLI 覆盖
- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 12 个 `domains-*` 操作均映射到 `hive domains ...`，无缺失/漂移；通道/记录写操作需 `--yes`。

#### Scenario: 控制台五态与能力门
- GIVEN 非 admin 账号无 `domains:read`
- WHEN 直接访问 `/domains`
- THEN 显示权限不足态且不请求域名接口；有权限时覆盖加载/空/错误/成功态与通道、域名、记录操作。

#### Scenario: 导航条目
- GIVEN 账号持有 `domains:read`（或 admin）
- WHEN 渲染侧栏与命令面板
- THEN 管理端「应用」组与用户端扁平导航显示「域名管理」条目（`/domains`，缺能力隐藏、admin 直通）。
