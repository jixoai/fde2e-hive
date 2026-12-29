# aliyun-ram Specification

## Purpose

Hive 集中托管阿里云 RAM 账户作为通用云凭据实体：AccessKeyId/AccessKeySecret 以 AES-256-GCM
加密落库、只写不读、只回掩码，账户本身不携带 region/endpoint 等服务参数（归各服务通道所有）；
账户用阿里云通用 STS GetCallerIdentity 校验凭据，按 `usedBy` 聚合短信/域名等服务的使用情况，
删除保护覆盖全部服务绑定，管理接口仅管理员可用且写审计。

## Requirements

### Requirement: 阿里云 RAM 通用凭据账户与密钥托管

Hive SHALL 以迁移 `0038_aliyun_ram_generic.sql` 维护通用 `aliyun_ram_accounts`：name、description、
封存的 AccessKeyId/AccessKeySecret、status active|disabled、`last_checked_at`/`last_check_ok`、
`created_by`，MUST NOT 保存 region/endpoint 等任何服务参数。create/update 的 AK/SK MUST 成对提供
并以 AES-256-GCM 加密落库（AAD 绑定 `aliyun-ram/<id>/access-key-id|secret`）；响应 MUST 只含
`accessKeyIdMask` 与 `secretsConfigured`，MUST NOT 回明文或密文。

#### Scenario: 创建账户只回掩码
- GIVEN 管理员以 name、AccessKeyId、AccessKeySecret 创建 RAM 账户
- WHEN 读取 `GET /api/aliyun-ram/accounts` 或 `GET /api/aliyun-ram/accounts/{id}`
- THEN 响应含 `accessKeyIdMask` 与 `secretsConfigured:true`，不含 region/endpoint、AK/SK 明文与密文；
  审计记录 `aliyun.ram.account.create` 且不含明文。

#### Scenario: AK/SK 必须成对
- GIVEN 管理员在 create 或 update 只提交 AccessKeyId（或只提交 AccessKeySecret）
- WHEN 请求到达
- THEN 返回 400 `E_VALIDATION`，不落库；update 可只改 name/description/status。

#### Scenario: 账户不带服务参数
- GIVEN 创建或更新请求携带 region 或 endpoint 字段
- WHEN 请求到达
- THEN 账户不持久化、响应与审计 meta 均不含 region/endpoint（Alpha 零兼容）。

### Requirement: RAM 账户管理接口仅管理员可用

Hive SHALL 提供仅管理员可调用的 `/api/aliyun-ram/accounts` 管理接口（list/get/create/update/delete/test，
均 `Cache-Control: no-store`）：写操作 MUST 写审计 `aliyun.ram.account.create|update|delete|test`；
非 admin 账号或未获 CLI 授权的普通 API 令牌 MUST 返回 403 `E_FORBIDDEN`，不读取也不修改数据。

#### Scenario: 非管理员被拒
- GIVEN 非 admin 账号或未获 CLI 授权的普通 API 令牌
- WHEN 调用 `/api/aliyun-ram/accounts` 任意操作
- THEN 返回 403 `E_FORBIDDEN`，不读取也不修改账户数据。

### Requirement: 账户凭据连通性自检（STS GetCallerIdentity）

Hive SHALL 以 `POST /api/aliyun-ram/accounts/{id}/test` 用解密凭据调用阿里云通用 STS
`GetCallerIdentity`（`https://sts.aliyuncs.com/`，RPC HMAC-SHA1 签名，Version `2015-04-01`，无
RegionId；禁用环境代理、netguard 拨号、不跟随重定向）验证 AccessKey 本身；成功/失败 MUST 都持久化
`lastCheckedAt`/`lastCheckOk`；成功返回 `{ ok, provider:"aliyun-sts", latencyMs, checkedAt }`；失败 MUST
返回 502 `E_ALIYUN_PROVIDER` 固定文案，MUST NOT 回显明文或上游原文。

#### Scenario: 连通性测试成功持久化
- GIVEN 账户已保存有效 AK/SK
- WHEN 管理员调用 `POST /api/aliyun-ram/accounts/{id}/test`
- THEN 调用 STS GetCallerIdentity，返回 `{ ok:true, provider:"aliyun-sts", latencyMs, checkedAt }`，
  账户 `lastCheckOk:true` 且 `lastCheckedAt` 更新；审计记录 `aliyun.ram.account.test`。

#### Scenario: 连通性测试失败不回显上游
- GIVEN 账户凭据被阿里云拒绝
- WHEN 管理员调用测试接口
- THEN 返回 502 `E_ALIYUN_PROVIDER` 固定文案，账户 `lastCheckOk:false` 且 `lastCheckedAt` 更新，
  响应不含 AccessKey 或上游原文。

#### Scenario: 重定向不跟随
- GIVEN STS 上游返回 302 跳转
- WHEN 测试凭据
- THEN 不跟随跳转，按失败处理并持久化 `lastCheckOk:false`。

### Requirement: 账户使用情况聚合与删除保护

Hive SHALL 在账户响应中返回 `usedBy`（`[{service, resource, count}]`，仅含 count>0 的绑定）与
`usageCount`（全部服务绑定总数），聚合短信通道、域名通道等服务的绑定；仍被任一服务绑定的账户删除
MUST 返回 409 `E_CONFLICT`（「仍有服务绑定该阿里云 RAM 账户，不能删除」）；停用账户 MUST 被允许，
但绑定它的各服务通道调用 MUST 返回 409 `E_CONFLICT`（服务侧细节见各服务规格）。

#### Scenario: 使用情况聚合
- GIVEN 某 RAM 账户被 2 个短信通道与 1 个域名通道绑定
- WHEN 读取账户列表或详情
- THEN `usedBy` 含 `{service:"sms", resource:"channel", count:2}` 与
  `{service:"domain", resource:"channel", count:1}`，`usageCount:3`；未绑定时 `usedBy:[]`、`usageCount:0`。

#### Scenario: 被任一服务绑定的账户不可删除
- GIVEN 某 RAM 账户被短信通道或域名通道绑定
- WHEN 管理员调用 `DELETE /api/aliyun-ram/accounts/{id}`
- THEN 返回 409 `E_CONFLICT`（「仍有服务绑定该阿里云 RAM 账户，不能删除」），账户与通道均不变。

#### Scenario: 停用账户后服务调用 409
- GIVEN RAM 账户被置为 disabled
- WHEN 绑定的短信通道发送/测试/同步或域名通道读写/测试
- THEN 返回 409 `E_CONFLICT`（「绑定的阿里云 RAM 账户已停用」），不调用上游。

#### Scenario: 只能绑定 active 账户
- GIVEN 某 RAM 账户为 disabled
- WHEN 创建或改绑短信/域名通道到该账户
- THEN 返回 400 `E_VALIDATION`（「阿里云 RAM 账户不存在或已停用」）。

### Requirement: RAM 管理的 CLI 与控制台平价

Hive SHALL 将 `/api/aliyun-ram/accounts` 六个操作映射为
`hive aliyun-ram accounts <list|get|create|update|delete|test>`（admin audience；create/update/delete
为破坏性确认操作，需 `--yes`）；控制台 SHALL 在导航「应用」组提供 `/aliyun-ram` 管理页（AdminOnly，
lazy 路由），覆盖加载/空/错误/权限不足/成功五态与新建、编辑、测试、删除确认；表单与列表 MUST NOT
含 region/endpoint 字段，列表 MUST 展示「使用情况」，密钥只写不读、只显示掩码。

#### Scenario: CLI 覆盖
- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 六个 `aliyun-ram-accounts-*` 操作均映射到 `hive aliyun-ram accounts ...`，无缺失/漂移；
  list 列含 USAGE 且不含 REGION/ENDPOINT，test 输出 PROVIDER 取响应值（如 `aliyun-sts`）。

#### Scenario: 控制台五态与密钥只读
- GIVEN 管理员打开 `/aliyun-ram`
- WHEN 尚无账户、加载中、加载失败或加载成功
- THEN 分别显示空态、骨架、错误重试与列表；列表只显示 AccessKeyId 掩码与使用情况，
  不提供查看明文入口；非 admin 直接访问显示权限不足态。

#### Scenario: 导航条目
- GIVEN 管理员登录
- WHEN 渲染侧栏与命令面板
- THEN 「应用」组显示「阿里云 RAM」条目（`/aliyun-ram`，仅 admin 可见）。
