# aliyun-ram Specification

## Purpose

Hive 集中托管阿里云 RAM 账户凭据（AccessKeyId/AccessKeySecret 加密落库、只写不读、只回掩码），
为短信等服务提供单一的上游凭据与 SSRF 守卫入口；账户可测试连通性、可停用但被绑定通道不可删除。

## Requirements

### Requirement: 阿里云 RAM 账户登记与密钥托管

Hive SHALL 以迁移 `0036_aliyun_ram.sql` 创建 `aliyun_ram_accounts`（name/description/region/endpoint/
status、`status IN ('active','disabled')`、封存的 AccessKeyId/AccessKeySecret、`last_checked_at`/
`last_check_ok`、`created_by`）。create/update 的 AK/SK MUST 成对提供并以 AES-256-GCM 加密落库
（AAD 绑定 `aliyun-ram/<id>/access-key-id|secret`）；响应 MUST 只含 `accessKeyIdMask` 与
`secretsConfigured`，MUST NOT 回明文或密文。

#### Scenario: 创建账户只回掩码
- GIVEN 管理员以 name、AccessKeyId、AccessKeySecret 创建 RAM 账户
- WHEN 读取 `GET /api/aliyun-ram/accounts` 或 `GET /api/aliyun-ram/accounts/{id}`
- THEN 响应含 `accessKeyIdMask` 与 `secretsConfigured:true`，不含 AK/SK 明文与密文；
  审计记录 `aliyun.ram.account.create` 且不含明文。

#### Scenario: AK/SK 必须成对
- GIVEN 管理员在 create 或 update 只提交 AccessKeyId（或只提交 AccessKeySecret）
- WHEN 请求到达
- THEN 返回 400 `E_VALIDATION`，不落库；update 可只改 name/description/region/endpoint/status。

### Requirement: RAM 账户管理接口仅管理员可用

Hive SHALL 提供仅管理员可调用的 `/api/aliyun-ram/accounts` 管理接口（list/get/create/update/delete/test，
均 `Cache-Control: no-store`）：写操作 MUST 写审计 `aliyun.ram.account.create|update|delete|test`；
非 admin 账号或未获 CLI 授权的普通 API 令牌 MUST 返回 403 `E_FORBIDDEN`，不读取也不修改数据。

#### Scenario: 非管理员被拒
- GIVEN 非 admin 账号或未获 CLI 授权的普通 API 令牌
- WHEN 调用 `/api/aliyun-ram/accounts` 任意操作
- THEN 返回 403 `E_FORBIDDEN`，不读取也不修改账户数据。

### Requirement: 账户 endpoint 的 SSRF 守卫与连通性自检

Hive SHALL 对 RAM 账户的 `endpoint` 执行与短信通道相同的 SSRF 守卫：空值默认
`https://dysmsapi.aliyuncs.com/`；生产环境 MUST 仅允许 https 公网地址（回环/内网/保留 IP 在写入与
拨号双拒；仅 `HIVE_ENV=development` 允许回环联调）；出站调用 MUST 禁用环境代理、使用 netguard
拨号校验、不跟随重定向。`POST /api/aliyun-ram/accounts/{id}/test` MUST 用解密凭据调用阿里云只读
探针（QuerySmsSignList）并返回 `{ ok, provider, latencyMs, checkedAt }`；成功或失败都 MUST 持久化
`lastCheckedAt` 与 `lastCheckOk`；失败 MUST 返回 502 `E_SMS_PROVIDER` 固定文案，MUST NOT 回显
明文或上游原文。

#### Scenario: 内网 endpoint 被拒
- GIVEN 管理员提交 `endpoint=http://127.0.0.1:8080/` 或 `http://10.0.0.5/`
- WHEN 创建或更新账户（生产环境）
- THEN 返回 400 `E_VALIDATION`，不落库。

#### Scenario: 连通性测试成功持久化
- GIVEN 账户已保存有效 AK/SK 与默认 endpoint
- WHEN 管理员调用 `POST /api/aliyun-ram/accounts/{id}/test`
- THEN 返回 `{ ok:true, provider:"aliyun", latencyMs, checkedAt }`，账户 `lastCheckOk:true`
  且 `lastCheckedAt` 更新；审计记录 `aliyun.ram.account.test`。

#### Scenario: 连通性测试失败不回显上游
- GIVEN 账户凭据被阿里云拒绝
- WHEN 管理员调用测试接口
- THEN 返回 502 `E_SMS_PROVIDER` 固定文案，账户 `lastCheckOk:false` 且 `lastCheckedAt` 更新，
  响应不含 AccessKey 或上游原文。

### Requirement: 账户停用与删除保护

Hive SHALL 允许管理员将 RAM 账户置为 `disabled` 或删除；删除仍被短信通道绑定的账户 MUST 返回
409 `E_CONFLICT` 且不产生变更；账户响应 MUST 含 `channelCount` 反映绑定通道数。停用账户 MUST
被允许，但绑定它的短信通道在发送/测试/同步 MUST 返回 409 `E_CONFLICT`
（「绑定的阿里云 RAM 账户已停用」）；新建通道或切换绑定 MUST 校验账户存在且 `active`，
否则 400 `E_VALIDATION`；启用通道 MUST 要求绑定账户 `active`。

#### Scenario: 被绑定的账户不可删除
- GIVEN 某 RAM 账户被 1 个短信通道绑定（`channelCount:1`）
- WHEN 管理员调用 `DELETE /api/aliyun-ram/accounts/{id}`
- THEN 返回 409 `E_CONFLICT`，账户与通道均不变。

#### Scenario: 停用账户后通道发送 409
- GIVEN 短信通道绑定的 RAM 账户被置为 disabled
- WHEN 对该通道调用测试、发送或状态同步
- THEN 返回 409 `E_CONFLICT`（「绑定的阿里云 RAM 账户已停用」），不调用上游。

#### Scenario: 只能绑定 active 账户
- GIVEN 某 RAM 账户为 disabled
- WHEN 创建短信通道或把通道切换绑定到该账户
- THEN 返回 400 `E_VALIDATION`（「阿里云 RAM 账户不存在或已停用」）。

### Requirement: RAM 管理的 CLI 与控制台平价

Hive SHALL 将 `/api/aliyun-ram/accounts` 六个操作映射为
`hive aliyun-ram accounts <list|get|create|update|delete|test>`（admin audience；create/update/delete
为破坏性确认操作，需 `--yes`）；控制台 SHALL 在导航「应用」组提供 `/aliyun-ram` 管理页（AdminOnly，
lazy 路由），覆盖加载/空/错误/权限不足/成功五态与新建、编辑、测试、删除确认；密钥 MUST 只写不读，
列表只显示掩码。新建页无账户时 MUST 提示并链接到 `/aliyun-ram`。

#### Scenario: CLI 覆盖
- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 六个 `aliyun-ram-accounts-*` 操作均映射到 `hive aliyun-ram accounts ...`，无缺失/漂移。

#### Scenario: 控制台五态与密钥只读
- GIVEN 管理员打开 `/aliyun-ram`
- WHEN 尚无账户、加载中、加载失败或加载成功
- THEN 分别显示空态、骨架、错误重试与列表；列表只显示 AccessKeyId 掩码，
  不提供查看明文入口；非 admin 直接访问显示权限不足态。

#### Scenario: 导航条目
- GIVEN 管理员登录
- WHEN 渲染侧栏与命令面板
- THEN 「应用」组显示「阿里云 RAM」条目（`/aliyun-ram`，仅 admin 可见）。
