# sms-service Specification (delta: refactor-hive-aliyun-ram-generic)

## MODIFIED Requirements

### Requirement: 上游通道（适配器实例）与密钥保护

Hive SHALL 以 `sms_channels` 管理上游适配器实例（首个 provider=aliyun）：通道自身保存
region（默认 `cn-hangzhou`）、endpoint（默认 `https://dysmsapi.aliyuncs.com/`，经 SSRF 守卫）与
`config.defaultSignName`，并以必填 `ram_account_id` 绑定已登记且 `active` 的通用阿里云 RAM 账户
（密钥归 RAM 账户集中管理并 AES-256-GCM 加密，通道 MUST NOT 自存 AccessKey）；响应只回账户名/状态、
掩码与 `secretsConfigured`，审计/日志 MUST NOT 含明文。

#### Scenario: 密钥不回显
- GIVEN 管理员创建绑定某 RAM 账户的阿里云通道
- WHEN 读取通道列表或详情
- THEN 响应含 `region`/`endpoint`/`secretsConfigured:true`/`accessKeyIdMask`（来自绑定账户）与
  `ramAccountId`/`ramAccountName`/`ramAccountStatus`，不含 SK 明文与密文。

#### Scenario: 通道测试
- GIVEN 通道绑定的 RAM 账户已保存有效凭据
- WHEN 调用通道测试接口
- THEN 服务端读取绑定账户解密凭据并用通道自身 region/endpoint 调用 provider 只读检查接口。

#### Scenario: 绑定账户停用后通道不可用
- GIVEN 通道绑定的 RAM 账户状态被置为 disabled
- WHEN 对该通道发送、测试或同步状态
- THEN 返回 409 `E_CONFLICT`（「绑定的阿里云 RAM 账户已停用」），不调用上游。

#### Scenario: 通道只能绑定 active 账户
- GIVEN 某 RAM 账户不存在或为 disabled
- WHEN 创建通道或把通道切换绑定到该账户
- THEN 返回 400 `E_VALIDATION`（「阿里云 RAM 账户不存在或已停用」）。

#### Scenario: 通道 region/endpoint 与默认值
- GIVEN 创建通道未提供 region/endpoint，或 update 提交空串
- WHEN 请求到达
- THEN create 取默认 `cn-hangzhou` / `https://dysmsapi.aliyuncs.com/`；update 空串视为未提供并保持原值
  （仅提交空串且无其他字段时返回 400 `E_VALIDATION`）；region 超 64 字返回 400 `E_VALIDATION`。

#### Scenario: endpoint SSRF 守卫
- GIVEN 提交回环/内网/保留 IP 的 endpoint，或非阿里云官方域名的公网 endpoint（生产环境）
- WHEN 创建或更新通道
- THEN 返回 400 `E_VALIDATION`，不落库；生产只接受 https 短信服务阿里云官方域名（`dysmsapi.*.aliyuncs.com`，如
  `dysmsapi.aliyuncs.com` / `dysmsapi.ap-southeast-1.aliyuncs.com`），拒绝其他公网域名与阿里云其它服务域名，
  避免把绑定 RAM 凭据与签名请求发往任意主机；仅 `HIVE_ENV=development` 允许回环联调。

#### Scenario: 通道不接收自有密钥
- GIVEN 创建或更新通道的请求携带 AccessKey 字段
- WHEN 请求到达
- THEN 这些字段不存在（Alpha 零兼容），`--ram-account-id` 是唯一凭据引用方式。

#### Scenario: 被绑定账户不可删除
- GIVEN 某 RAM 账户仍被至少一个短信通道绑定
- WHEN 管理员删除该 RAM 账户
- THEN 返回 409 `E_CONFLICT`，账户与通道均不变。


### Requirement: CLI 与控制台平价

Hive SHALL 暴露全部 `/api/sms/*` 操作到 CLI `hive sms ...`（groups/members/ram-accounts/channels/
signatures/templates/send/messages/usage）并保持 OpenAPI 投影与生成表一致；控制台 SHALL 提供
`/sms` 页面并覆盖加载/空/错误/权限不足/成功五态，通道面板 MUST 以 `/api/sms/ram-accounts` 下拉
选择绑定账户，并展示区域、Endpoint、账户名与掩码。

#### Scenario: CLI 覆盖
- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 所有 sms 操作均映射到 `hive sms ...` 命令（含 `hive sms ram-accounts list`），无缺失/漂移；
  通道 create 支持 `--region/--endpoint/--ram-account-id`，list/get 输出含 REGION/ENDPOINT。

#### Scenario: 控制台无权限态
- GIVEN 非 admin 且无任何 sms 能力
- WHEN 直接访问 `/sms`
- THEN 显示能力不足态（缺 `sms:read`）且不请求短信接口。

#### Scenario: 通道表单选择 RAM 账户
- GIVEN 分组 manager 或 `sms:admin` 打开 `/sms` 新建通道
- WHEN 选择绑定账户并提交
- THEN 只能从 active 的 RAM 账户中选择；无账户时提示并链接 `/aliyun-ram`；
  通道列表显示区域、Endpoint、账户名、状态与掩码。

