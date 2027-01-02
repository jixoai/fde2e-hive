# cloud-resource Specification (delta: feat-cloud-resource-ucloud)

## Purpose

定义 Hive 的云资源（provider-neutral 盘点 + 非破坏性生命周期）V1 契约：UCloud（ULightHost 轻量应用云主机
与标准 UHost）跨地域只读盘点、`start`/`stop`/`reboot` 管理员确认动作与审计、签名/端点安全边界、配置缺省
禁用与五态指引；V1 不含 create/delete/reinstall/reset/Resize/EIP/防火墙写入等破坏性操作。

## ADDED Requirements

### Requirement: provider-neutral 云资源盘点

Hive SHALL 以 provider-neutral 的 `Provider` 接口（`ID`/`Name`/`Configured`/`Regions`/`ListInstances`/`Act`）
承载云资源，V1 仅实现 `ucloud`。`GET /api/cloud/providers` SHALL 返回
`{providers:[{id:"ucloud",name:"UCloud",configured,regions}]}`；`GET /api/cloud/instances` SHALL 返回
`{items,scannedRegions,errors:[{region,code}]}`，响应 MUST `Cache-Control: no-store`。

#### Scenario: 实例 DTO 形态

- GIVEN 盘点返回实例
- WHEN 解码 `items[]`
- THEN 每项为 `{id,name,provider,kind,region,zone,state,privateIps:[],publicIps:[],specs:{cpu,memoryGb,diskGb,diskType},createdAt}`；
  `kind ∈ {ulighthost,uhost}`，`state ∈ {running,stopped,starting,stopping,unknown}`，空 IP 为 `[]` 而非 null

#### Scenario: 跨地域盘点聚合

- GIVEN 管理员会话且 UCloud 已配置
- WHEN 调用 `GET /api/cloud/instances`
- THEN 聚合全部可扫描地域（`GetRegion` 发现或 `UCLOUD_REGIONS` 覆盖），`ulighthost` 与 `uhost` 按 `kind` 区分；
  状态归一化（Running→running、Stopped→stopped、Starting/Rebooting→starting、Stopping→stopping、其余→unknown）；
  无 IP 时 `privateIps`/`publicIps` 为空数组（不是 null）

#### Scenario: 响应形状数组/对象兼容

- GIVEN 上游 `ULHostInstanceSets` / `UHostSet` 为 JSON 数组或单个对象
- WHEN 解析响应
- THEN 两种形态都归一为实例列表；空列表返回 `items:[]`

### Requirement: 跨地域有界并发与单地域失败隔离

盘点 SHALL 以有界并发（默认 5）分地域请求；单地域失败 MUST 只记入 `errors[]`（`{region,code}`）而 MUST NOT
拖垮整体。`errors[].code` MUST 为稳定错误码（如 `retcode_240`/`timeout`/`http_429`/`provider_error`），
MUST NOT 回显上游 `Message`。公网/私网 IP 仅回管理员页面，MUST NOT 写入审计或日志。

#### Scenario: 单地域失败不拖垮整体

- GIVEN 某地域 Describe 返回非零 `RetCode` 或 HTTP 5xx
- WHEN 调用 `GET /api/cloud/instances`
- THEN 其它地域的结果照常返回，`errors[]` 含该地域的 `{region,code}`，`scannedRegions` 仍为覆盖地域数；
  响应体不含上游 `Message` 原文

### Requirement: 60 秒服务端缓存与刷新

`GET /api/cloud/instances` SHALL 使用 60 秒进程内缓存（按 provider 维度），普通请求命中缓存不重扫上游；
`refresh=1`（或 `true`）MUST 绕过缓存并刷新。生命周期动作成功后 MUST 使该 provider 缓存失效；
`refresh` 取值非法 MUST 返回 400 `E_VALIDATION`。

#### Scenario: 缓存命中与 refresh 绕过

- GIVEN 已成功盘点一次
- WHEN 再次调用不带 `refresh` 的 `GET /api/cloud/instances`
- THEN 不产生新的上游 Describe 请求；带 `refresh=1` 时产生新请求并更新缓存

### Requirement: UCloud 签名与端点安全边界

`server/internal/ucloudrpc` SHALL 使用固定生产端点 `https://api.ucloud.cn`（生产拒绝覆盖，仅 development 允许
`UCLOUD_API_BASE_URL` 测试桩）并启用 SSRF-guarded 拨号。签名 MUST 为全部参数（含 `PublicKey` 本身）按名升序
拼 `key+value` 并追加 AccessKey Secret，取 SHA1 小写 hex；bool 用 `true/false`，浮点整数去 `.0`。

#### Scenario: 官方签名向量

- WHEN 以 PublicKey `ucloudsomeone@example.com1296235120854146120`、PrivateKey `46f09bb9fab4f12dfc160dae12273d5332b5debe` 签名 `Action=DescribeUHostInstance, Region=cn-bj2, Limit=10`
- THEN 签名等于 `cba5cf5ec4d4233d206b1b54951e3787350a642f`

#### Scenario: 签名不走 URL 查询

- WHEN 发起任一 UCloud 调用
- THEN 以 `application/x-www-form-urlencoded` POST 发送，`PublicKey` 与 `Signature` 在表单体中，
  URL 查询为空；`PrivateKey` 绝不出现在请求参数中

### Requirement: Action 白名单、超时与只读重试

`ucloudrpc` MUST 仅允许 V1 Action 白名单（`GetRegion`、`DescribeULHostInstance`、`DescribeUHostInstance`、
`Start|Stop|RebootULHostInstance`、`Start|Stop|RebootUHostInstance`）；破坏性操作 MUST 在发起网络调用前拒绝
（`action_not_allowed`）。客户端 MUST 30s 超时、不跟随重定向、响应上限 1MiB；只对幂等 `Describe*`/`GetRegion`
在 429/5xx/网络错误时做最多 2 次指数退避重试，生命周期写 MUST NOT 重试。`RetCode != 0` MUST 归一为稳定码
`retcode_<n>` + 固定中文文案，MUST NOT 回显上游 `Message`；日志/错误不含密钥。

#### Scenario: 破坏性 Action 被拒绝

- WHEN 调用不在白名单的 Action（如 `TerminateULHostInstance`/`CreateULHostInstance`/`ReinstallULHostInstance`）
- THEN 客户端在发起网络请求前返回 `action_not_allowed`，上游零请求

#### Scenario: 重定向与超限响应被拒绝

- WHEN 上游返回 3xx 重定向或响应体超过 1 MiB
- THEN 不跟随重定向并返回 `http_<status>`/`response_too_large` 错误，不泄露上游正文

#### Scenario: RetCode 映射固定文案

- WHEN 上游返回 `RetCode:171` 且 `Message` 含敏感文本
- THEN 错误码为 `retcode_171`，文案为固定中文，错误字符串不含上游 `Message`

### Requirement: 配置缺省禁用与配置指引

UCloud 凭据（`UCLOUD_ACCESS_KEY_ID`/`UCLOUD_ACCESS_KEY_SECRET`）SHALL 成对配置：两者都缺视为未配置，
Hive 仍正常启动，`GET /api/cloud/providers` 返回 `configured=false` 且 `regions=[]`，盘点与动作 MUST 返回 503
`E_UNAVAILABLE` 并带配置指引；仅配置一半 MUST 在配置加载时启动报错。`UCLOUD_PROJECT_ID`/`UCLOUD_REGIONS` 可选。

#### Scenario: 未配置时显示配置指引

- GIVEN 服务端未设置 UCloud 两个凭据
- WHEN 管理员调用 `GET /api/cloud/providers` 与 `GET /api/cloud/instances`
- THEN providers 中 `configured=false`、`regions=[]`；instances 返回 503 `E_UNAVAILABLE`，
  message/hint 指向 `UCLOUD_ACCESS_KEY_ID`/`UCLOUD_ACCESS_KEY_SECRET`

#### Scenario: 半配置启动失败

- GIVEN 只设置 `UCLOUD_ACCESS_KEY_ID`（或只设置 `UCLOUD_ACCESS_KEY_SECRET`）
- WHEN 加载配置
- THEN 报错并点名 `UCLOUD_ACCESS_KEY_ID` 与 `UCLOUD_ACCESS_KEY_SECRET` 必须成对配置

### Requirement: 非破坏性生命周期动作（管理员确认 + 审计）

`POST /api/cloud/instances/{kind}/{id}/actions` SHALL 接受 `{provider:"ucloud",region,action,confirm}` 并返回
`{ok:true,action}`。`kind ∈ ulighthost|uhost`，`provider` MUST 为 `ucloud`，`action` MUST 为 `start`/`stop`/`reboot`
（其它值 400 `E_VALIDATION`），`confirm` MUST 为 `true`（缺失或 false 400 且不调用上游）。V1 MUST NOT 提供
create/delete/reinstall/reset/Resize/EIP/防火墙写入。

#### Scenario: 无确认被拒

- WHEN 请求体缺少 `confirm` 或 `confirm:false`
- THEN 返回 400 `E_VALIDATION`，不产生任何上游调用与状态变更

#### Scenario: 危险动作被拒

- WHEN `action` 为 `delete`/`reinstall`/`reset`/`resize` 或 `kind`/`provider` 不在允许集合
- THEN 返回 400 `E_VALIDATION`，不产生上游调用

### Requirement: 生命周期 Action 映射与审计

生命周期 Action 名 MUST 映射为：ULightHost `Start|Stop|RebootULHostInstance`（参数 `ULHostId`）、UHost
`Start|Stop|RebootUHostInstance`（参数 `UHostId`），均带 `Region` 与可选 `ProjectId`。成功 MUST 写审计
`cloud.instance.start|stop|reboot`（`target_kind=cloud_instance`，`target_id=<实例 id>`，meta：
`provider`/`kind`/`region`/`instanceId`/`action`）；失败 MUST 写 `result=failed` 审计并返回 502
`E_CLOUD_PROVIDER` 固定文案（含稳定 provider code，绝不含上游 `Message` 或密钥）。

#### Scenario: 成功动作写审计

- WHEN 管理员以 `confirm:true` 执行 `action:"start"` 的 ULightHost
- THEN 上游收到 `StartULHostInstance`（`ULHostId`/`Region`），响应 `{ok:true,action:"start"}`，
  审计出现 `cloud.instance.start` 且 meta 含 `provider/kind/region/instanceId/action`（无公网 IP、无密钥）

#### Scenario: 上游失败不泄漏原文

- WHEN 上游对动作返回非零 `RetCode`
- THEN 返回 502 `E_CLOUD_PROVIDER` 固定文案，写 `result=failed` 审计（`reason` 为稳定码），
  响应与审计均不含上游 `Message`

### Requirement: 云资源盘点与动作的权限边界

`/api/cloud/*` SHALL 仅对管理员浏览器会话开放：经过 `requireAdminConsole` 并拒绝全部机器凭据（PAT、self-service
与 CLI token、URL 令牌一律 403 `E_FORBIDDEN`），并校验模块能力 `cloud:read`（盘点）或 `cloud:operate`
（动作，蕴含 `cloud:read`）；admin 直通。三条操作 MUST 在 CLI 投影中标为 browser-only 并附 `hive-cli:ignore`
理由。全部响应 MUST `no-store`。

#### Scenario: 非管理员被拒

- WHEN 非 admin 账号调用 `/api/cloud/providers`、`/api/cloud/instances` 或动作端点
- THEN 返回 403 `E_FORBIDDEN`，不读取或修改云资源数据

#### Scenario: 机器凭据被拒

- WHEN 持有 `cloud:read`/`cloud:operate` scope 的 API 令牌（含 CLI 签发）调用上述端点
- THEN 返回 403 `E_FORBIDDEN`，仅浏览器管理员会话可操作

#### Scenario: 能力目录条目

- WHEN 读取能力目录
- THEN 存在 `cloud:read`（read/internal）与 `cloud:operate`（write/internal），属于 `cloud`（云资源）分组；
  未授予任何非 admin 账号默认 grant，admin 直通
