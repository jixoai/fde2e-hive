# sms-service Specification

## Purpose

Hive 自有标准短信领域：按分组（频道）授权的成员角色、上游通道（首个阿里云适配器，通道自带
region/endpoint/默认签名并绑定通用阿里云 RAM 账户获取密钥）、标准 `{{var}}` 模板方言与厂商映射、
幂等发送与状态同步、只记客观数据的 append-only 计量；密钥/号码/正文/参数加密落库且只回掩码，
价格永不入 schema；OpenAPI、CLI 与控制台平价。

## Requirements

### Requirement: 短信分组（频道）与按组授权

Hive SHALL 提供短信分组（频道）模型与成员角色（viewer < operator < manager），授权可按组授予
不同账号。非 admin 账号 MUST 仅能查看自己所属分组，或持有全局 `sms:read|send|write|admin`
能力；`sms:admin`（或 admin）MUST 可创建/删除分组并管理全部组。分组管理操作 MUST 写审计。

#### Scenario: 按组授权隔离
- GIVEN 账号 A 是分组 g1 的 manager，账号 B 是分组 g2 的 viewer
- WHEN A 列出分组或读取 g2
- THEN A 只看到 g1，读取 g2 返回 403/404；B 可读 g2 但不能写。

#### Scenario: 分组成员在导航可见
- GIVEN 非 admin 账号是任一短信分组成员
- WHEN 调用 `GET /api/auth/me`
- THEN capabilities 含 `sms:read`（operator 另含 `sms:send`，manager 另含 `sms:write`），
  导航显示「短信服务」。

#### Scenario: 全局管理能力
- GIVEN 账号持有 `sms:admin` 能力
- WHEN 创建/删除分组、设置成员角色、管理通道
- THEN 允许执行并写入 `sms.*` 审计事实。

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
  避免把绑定 RAM 凭据与签名请求发往任意主机；调用时也会复验已存 endpoint（遗留非法行返回 409）；
  仅 `HIVE_ENV=development` 允许回环联调。

#### Scenario: 通道不接收自有密钥
- GIVEN 创建或更新通道的请求携带 AccessKey 字段
- WHEN 请求到达
- THEN 这些字段不存在（Alpha 零兼容），`--ram-account-id` 是唯一凭据引用方式。

#### Scenario: 被绑定账户不可删除
- GIVEN 某 RAM 账户仍被至少一个短信通道绑定
- WHEN 管理员删除该 RAM 账户
- THEN 返回 409 `E_CONFLICT`，账户与通道均不变。

### Requirement: 模板标准方言与厂商映射

Hive SHALL 以 `{{var}}` 作为标准模板方言并保存 `provider_refs`（如阿里云 templateCode/
signName）。模板校验 MUST 强制：变量名 `^[A-Za-z][A-Za-z0-9_]{0,34}$`、变量不重复、不相邻、
非全变量，OTP 模板 Must 含验证码/注册码/校验码/动态码，营销模板 MUST 以「拒收请回复R」结尾；
模板仅 `approved` 时可发送，编辑内容 MUST 递增 version 并重置为 draft。凭证/号码/正文/参数
MUST 加密落库，接口只回掩码。

#### Scenario: 非法模板被拒
- GIVEN 模板含相邻变量 `{{a}}{{b}}` 或缺少校验码关键词的 OTP 模板
- WHEN 创建/修改模板
- THEN 返回 400 `E_VALIDATION`，不落库。

#### Scenario: 全局 sms:write 写入内容
- GIVEN 账号仅持有全局 `sms:write` 能力（不是分组 manager）
- WHEN 创建/修改该分组模板或签名
- THEN 允许（与 OpenAPI/CLI 权限说明一致）；通道/成员/分组管理仍需分组 manager 或 `sms:admin`。

#### Scenario: 全局能力蕴含关系
- GIVEN 账号持有全局 `sms:write`、`sms:send` 或 `sms:admin`
- WHEN 调用 `GET /api/auth/me`
- THEN `sms:admin` 蕴含 `sms:write`、`sms:send`、`sms:read`；`sms:write`/`sms:send` 仅蕴含 `sms:read`（`sms:write` 不蕴含发送）；派生的 `/me` 条目继承原授予的 `expiresAt`。

#### Scenario: 模板审批门
- GIVEN 模板状态为 draft 或 disabled
- WHEN 调用发送接口使用该模板
- THEN 返回 409，不调用 provider。

### Requirement: 发送（幂等）与状态同步

`POST /api/sms/send` SHALL 校验号码、模板、参数、已审核签名与启用的通道，选择分组内启用通道
（按 priority 降序）调用 provider，把消息、尝试与计量事件落库并审计（不含明文）。带 `requestId`
时 MUST 在 `(group_id, request_id)` 上幂等：重复请求 MUST 在任何前置校验（模板状态/通道/签名）之前
解析并返回既有消息，且不重复调用 provider。号码 MUST 以部署密钥派生 HMAC-SHA256 哈希去重（MUST NOT
裸 sha256 与掩码并存可枚举）。消息状态 MUST 可经 provider 查询同步为 delivered/delivery_failed，
且状态转移 MUST 单调：仅 `sent` 可转 delivered/delivery_failed，delivered/failed 为终态，`sent`
不得覆盖既有状态或追加重复计量；送达不写入错误码/错误文案；上游错误文本 MUST NOT 原样回显或落库。

#### Scenario: 幂等重放
- GIVEN 同一请求携带相同 groupId 与 requestId 连发两次
- WHEN 第二次到达
- THEN 只调用一次 provider，返回既有消息（`duplicate:true`）。

#### Scenario: provider 拒绝记录失败
- GIVEN 阿里云返回 `isv.SMS_TEMPLATE_ILLEGAL`
- WHEN 发送
- THEN 消息状态为 failed、记录错误码与尝试行，返回 502 `E_SMS_PROVIDER`。

#### Scenario: 发送权限
- GIVEN 分组 viewer 角色（或仅 sms:read）
- WHEN 调用发送接口
- THEN 返回 403，不调用 provider。

### Requirement: 计量只记客观数据

`sms_usage_events` SHALL 为 append-only 计量事件（provider、segments、outcome），MUST NOT 存储
任何价格/金额字段。用量汇总 API MUST 只返回条数、分段数与成功/失败计数，且按消息去重只计其
最新生命周期状态（一条消息 sent→delivered 只计 1 条，不重复累计）。

#### Scenario: 用量汇总无价格
- GIVEN 已发送若干消息
- WHEN 调用 `GET /api/sms/usage`
- THEN 返回 total/sent/failed/segments 聚合，响应不含价格字段；每条消息只计一次当前结果。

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
