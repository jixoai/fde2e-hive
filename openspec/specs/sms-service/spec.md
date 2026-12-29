# sms-service Specification

## Purpose

Hive 自有标准短信领域：按分组（频道）授权的成员角色、上游通道（首个阿里云适配器）、
标准 `{{var}}` 模板方言与厂商映射、幂等发送与状态同步、只记客观数据的 append-only 计量；
密钥/号码/正文/参数加密落库且只回掩码，价格永不入 schema；OpenAPI、CLI 与控制台平价。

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

Hive SHALL 以 `sms_channels` 管理上游适配器实例（首个 provider=aliyun）：公开配置（endpoint、
默认签名等）存 `config`，AccessKeyId/AccessKeySecret 等敏感字段 MUST 以 AES-256-GCM 加密存
`sms_secrets_sealed`（AAD 绑定通道 id），响应 MUST 只回掩码/是否已配置，审计/日志 MUST NOT
含明文。通道 MUST 支持连通性自检（调用 provider 只读接口）。通道 endpoint 属运营者输入：
生产环境 MUST 仅允许 https 公网地址（回环/内网/保留 IP 在写入与拨号时双拒；仅 `HIVE_ENV=development`
允许回环联调），出站调用 MUST 禁用环境代理、使用 netguard 拨号校验、不跟随重定向。

#### Scenario: 密钥不回显
- GIVEN 管理员创建阿里云通道并提交 AK/SK
- WHEN 读取通道列表或详情
- THEN 响应只含 `secretsConfigured:true` 与 AccessKeyId 掩码，不含 SK 明文与密文。

#### Scenario: 通道测试
- GIVEN 通道已保存有效凭据
- WHEN 调用通道测试接口
- THEN 服务端用解密凭据调用 provider 只读检查接口并返回连通结果与耗时。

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

Hive SHALL 暴露全部 `/api/sms/*` 操作到 CLI `hive sms ...`（groups/members/channels/
signatures/templates/send/messages/usage）并保持 OpenAPI 投影与生成表一致；控制台 SHALL 提供
`/sms` 页面并覆盖加载/空/错误/权限不足/成功五态。

#### Scenario: CLI 覆盖
- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 所有 sms 操作均映射到 `hive sms ...` 命令，无缺失/漂移。

#### Scenario: 控制台无权限态
- GIVEN 非 admin 且无任何 sms 能力
- WHEN 直接访问 `/sms`
- THEN 显示能力不足态（缺 `sms:read`）且不请求短信接口。
