# sms-service Specification

## Purpose

Hive 自有标准短信领域：按分组（频道）与独立能力（sms:read/send/write/admin）授权、上游通道（首个阿里云适配器，通道自带
region/endpoint/默认签名并绑定通用阿里云 RAM 账户获取密钥）、标准 `{{var}}` 模板方言与厂商映射、
幂等发送与状态同步、只记客观数据的 append-only 计量；密钥/号码/正文/参数加密落库且只回掩码，
价格永不入 schema；OpenAPI、CLI 与控制台平价。

## Requirements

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
模板 MUST 仅在阿里云审核通过（本地状态 `approved`）且已有 `provider_refs.aliyun.templateCode`
时可发送；Hive MUST NOT 提供本地「审核通过」动作或接口（审核归阿里云）。编辑内容/分类/变量 MUST
递增 version、清空旧 templateCode（保留 signName）并重置为本地草稿 `draft`（待重新提交阿里云审核）。
凭证/号码/正文/参数 MUST 加密落库，接口只回掩码。

#### Scenario: 非法模板被拒
- GIVEN 模板含相邻变量 `{{a}}{{b}}` 或缺少校验码关键词的 OTP 模板
- WHEN 创建/修改模板
- THEN 返回 400 `E_VALIDATION`，不落库。

#### Scenario: 全局 sms:write 写入内容
- GIVEN 账号仅持有全局 `sms:write` 能力
- WHEN 创建/修改模板或签名、提交阿里云审核、从阿里云同步
- THEN 允许（与 OpenAPI/CLI 权限说明一致）；通道/分组管理仍需 `sms:admin` 或 admin。

#### Scenario: 全局能力蕴含关系
- GIVEN 账号持有全局 `sms:write`、`sms:send` 或 `sms:admin`
- WHEN 调用 `GET /api/auth/me`
- THEN `sms:admin` 蕴含 `sms:write`、`sms:send`、`sms:read`；`sms:write`/`sms:send` 仅蕴含 `sms:read`（`sms:write` 不蕴含发送）；派生的 `/me` 条目继承原授予的 `expiresAt`。

#### Scenario: 模板审批门
- GIVEN 模板状态不是 `approved`（draft/submitted/rejected/disabled）或缺少 templateCode
- WHEN 调用发送接口使用该模板
- THEN 返回 409，不调用 provider；本地 approve 接口不存在（404/405）。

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

Hive SHALL 暴露全部 `/api/sms/*` 操作到 CLI `hive sms ...`（groups/ram-accounts/channels/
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
- GIVEN 持有 `sms:admin` 或 admin 打开 `/sms` 新建通道
- WHEN 选择绑定账户并提交
- THEN 只能从 active 的 RAM 账户中选择；无账户时提示并链接 `/aliyun-ram`；
  通道列表显示区域、Endpoint、账户名、状态与掩码。

#### Scenario: 控制台从阿里云同步与提交审核
- GIVEN 持有 `sms:write` 或 admin 打开 `/sms` 模板/签名 tab
- WHEN 点击「从阿里云同步」或行内「提交审核」/「同步状态」
- THEN 分别调用 sync-remote、submit、sync 接口并显示结果（计数/状态）；不再出现本地「审核通过」「标记通过」与成员/角色界面。

### Requirement: 签名与模板上游申请及审核状态同步

Hive SHALL 提供签名/模板提交阿里云审核、单条状态同步与「从阿里云同步列表」操作，使「本地草稿 → 提交阿里云 → 审核状态同步 → 发送」闭环可在 Hive/CLI 内完成；审核结果只以阿里云为准，
Hive MUST NOT 接受本地手动设置签名/模板审核状态（`PUT /api/sms/signatures/{id}` 不再接受 `status`，模板 approve 接口删除）。提交/同步/拉取 MUST 经分组内 active 通道绑定的 RAM 凭据调用 provider；
错误 MUST 映射固定文案且不回显/落库上游原文；写操作 MUST 写审计。上游已接受申请/状态后，本地状态与审计写入 MUST 脱离客户端请求取消（`context.WithoutCancel` + 5s 超时）并失败重试一次。

#### Scenario: 提交签名申请
- GIVEN 分组内 draft 签名与 active 通道
- WHEN 调用 `POST /api/sms/signatures/{id}/submit`，body 含 qualificationId、signSource 等
- THEN 调用阿里云 CreateSmsSign（SignName/SignSource/QualificationId/SignType/Remark），成功后签名状态为 submitted 并写审计；分组停用/无 active 通道 409、绑定账户停用 409、缺凭据 503。签名名 MUST 满足 2–18 字且不含【】()[] 与空格（阿里云签名规范），否则 400 且不调用上游。

#### Scenario: 拒绝后重新提交（Update 而非 Create）
- GIVEN 状态为 rejected 的签名或模板（模板须保留 providerRefs.aliyun.templateCode）
- WHEN 调用 submit
- THEN 签名走 UpdateSmsSign、模板走 UpdateSmsTemplate（参数含已存 TemplateCode），响应校验同 Create（TemplateCode 或 RequestId），成功后状态置 submitted 并写审计（meta 标 `resubmit: true`）；rejected 模板缺 templateCode 返回 409（需新建模板），不调用上游。

#### Scenario: 提交模板申请
- GIVEN draft 模板、已 approved 关联签名、active 通道
- WHEN 调用 `POST /api/sms/templates/{id}/submit`
- THEN 内容 `{{var}}` 转 `${var}` 并剥离匹配关联签名的 `【<关联签名>】` 前缀，按 category 映射 TemplateType（otp=0/notification=1/marketing=2），生成/接受 TemplateRule，调用 CreateSmsTemplate；成功后保存 templateCode 且状态为 submitted。转换后内容仍含【】、字面 `${`、空 `${}` 或孤立 `}` MUST 返回 400；marketing 提交响应带 note 提示「推广短信仅企业认证账号可申请」（不阻断）。

#### Scenario: 审核状态同步与降级
- GIVEN 已提交/已审核的签名或模板
- WHEN 调用 `/sync`
- THEN 调用 GetSmsSign/GetSmsTemplate 并按 0→submitted、1→approved、2→rejected、10→disabled 更新本地状态并写审计；sync 以上游审核状态为准，MUST 可覆盖本地 approved（含降级为 rejected/disabled/submitted），降级后发送门拒绝直到重新 approved（上游仍为 approved 时保持不变）；draft 模板 sync 返回 409「模板未提交审核，无法同步审核状态」，缺 templateCode 的模板返回 409。

#### Scenario: 从阿里云同步模板/签名列表
- GIVEN 分组 active 通道绑定有效 RAM 凭据，阿里云侧已有若干模板（QuerySmsTemplateList）或签名（QuerySmsSignList）
- WHEN 调用 `POST /api/sms/groups/{groupId}/templates/sync-remote` 或 `POST /api/sms/groups/{groupId}/signatures/sync-remote`
- THEN 翻页拉取阿里云全量列表（PageIndex/PageSize≤50，上限保护），在事务内按 `TemplateCode` / `SignName` 对账：本地已存在同 code/同名记录 MUST 以阿里云审核状态更新（`AUDIT_STATE_INIT`→submitted、`AUDIT_STATE_PASS`→approved、`AUDIT_STATE_NOT_PASS`→rejected、`AUDIT_SATE_CANCEL`→disabled；未识别状态跳过）；本地不存在 MUST 自动导入为本地记录（模板带 `providerRefs.aliyun.templateCode`/`signName`、由 `OuterTemplateType` 映射 category（0=otp、1=notification、2=marketing）并把 `${var}` 转回 `{{var}}` 方言与推导 variables；签名带 SignName/状态）；本地 `draft` 草稿行不被列表导入覆盖或删除（同 code 无草稿关联时保留本地草稿）；本地有而阿里云无的记录 MUST NOT 自动删除。响应返回 `{imported, updated, unchanged, skipped, items[]}`（明细只含 code/name/status/action 等安全字段，不含上游拒绝原文）；写 `sms.template.sync_remote` / `sms.signature.sync_remote` 审计（meta 含计数）；需 `sms:write` 或 admin；分组停用/无 active 通道 409、绑定账户停用 409、缺凭据 503、上游失败 502 `E_SMS_PROVIDER`。

#### Scenario: 模板内容编辑清除旧模板码
- GIVEN 已 approved 且存有 providerRefs.aliyun.templateCode 的模板
- WHEN 更新 content/category/variables
- THEN version 递增、状态重置为 draft、旧 templateCode 被清空（signName 保留）；此后 `/sync` 409、`/send` 409，须重新 submit 获得新 code 后才可 sync/send。

#### Scenario: 权限与不回显
- GIVEN 仅 sms:read 的账号或上游返回错误（含拒绝原因原文）
- WHEN 调用 submit/sync/sync-remote
- THEN 前者 403 且不调用上游；后者返回 502 `E_SMS_PROVIDER` 固定文案，响应与审计不含上游原始 Message/RejectInfo。错误 hint/detail 中只允许出现已知映射白名单中的上游 Code，未知标识符 Code MUST 不出现在响应体。

#### Scenario: 模板名与签名校验
- GIVEN 模板名超过 30 字或关联签名非 approved
- WHEN 提交模板
- THEN 返回 400/409，不调用上游；409 文案 MUST 不回显调用方提供的签名名；body.signName ≤25 字（超长 422 且不回显输入）；关联签名解析顺序为 body.signName → providerRefs.aliyun.signName → 通道默认签名 → 分组最早 approved 签名。

#### Scenario: 固定错误文案
- WHEN 上游返回 `InvalidSignName.Duplicate`/`SignNameExist`、`TemplateNameExist`/`TemplateName.Duplicate`、`SmsContent.Illegal`/`TemplateContent.Illegal`、`InvalidSignName`/`SignName.Illegal`、`NoPermission`
- THEN 映射为固定中文文案（签名/模板名称已存在、内容/签名名不符合规范、AccessKey 权限不足），不回显上游原文。

#### Scenario: CLI 平价
- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 四个新操作均有 `hive sms signatures submit|sync`、`hive sms templates submit|sync` 映射且生成表无漂移；`hive sms templates sync-remote <groupId>` 与 `hive sms signatures sync-remote <groupId>` 映射新增列表拉取；`hive sms members` 与 `hive sms templates approve` 已删除；CLI help/plan 说明 rejected 重提走 Update、marketing 提示与签名解析顺序。

### Requirement: 用量的按天分桶时序

`GET /api/sms/usage` SHALL 支持可选查询参数 `bucket=day`，返回与汇总同口径的按 UTC 日分桶序列
`series`（`day` 为 `YYYY-MM-DD`，字段 `total/sent/delivered/failed/deliveryFailed/segments`）。
序列 MUST 由 `sms_usage_events` 聚合：每条消息（`COALESCE(message_id, id)`）只归属一个桶——窗口内最早
事件的 UTC 日——outcome 与分段取窗口内最新事件（与 `summary` 的 `ORDER BY created_at DESC, id DESC` 同口径）；
各桶求和 MUST 恒等于同窗口 `summary`。`summary`/`items`/`series` MUST 读自同一可重复读事务快照。
空桶 MUST 省略，数组按 `day` 升序；窗口无事件时仍 MUST 返回 `series: []`。

#### Scenario: 按天序列与汇总一致
- GIVEN 某分组窗口内有 3 条消息（2 条当日送达、1 条次日失败）以及 1 条跨天消息（首日发送、次日送达）
- WHEN 调用 `GET /api/sms/usage?groupId={id}&bucket=day&from=...&to=...`
- THEN 响应 `series` 含 2 个桶（有数据的两天）：跨天消息归属首日桶且按最终结果 delivered 归类；各桶 `total/sent/delivered/failed/deliveryFailed/segments` 之和等于同窗口 `summary` 对应字段；无数据的日子不出现在 `series` 中。

#### Scenario: 无 bucket 参数保持原响应
- WHEN 调用 `GET /api/sms/usage` 未带 `bucket`
- THEN 响应不含 `series` 字段，`summary` 与 `items` 语义不变。

#### Scenario: 空窗口仍返回 series 空数组
- GIVEN 分组在请求窗口内没有任何计量事件
- WHEN 调用 `GET /api/sms/usage?groupId={id}&bucket=day&from=...&to=...`
- THEN 响应含 `series: []`（非省略），`summary` 各计数为 0；前端据此渲染全 0 的 7 日窗口（不误判为「后端无时序」）。

#### Scenario: 快照一致性
- GIVEN 读取期间有并发发送提交了新计量事件
- WHEN 调用 `bucket=day`
- THEN `summary` 与 `series` 来自同一重复读快照：未提交/晚于快照的事件不出现在任一方，各桶求和恒等于 `summary`。

#### Scenario: 非法 bucket 与权限
- WHEN `bucket` 不是 `day`，或调用方无该分组读取权限
- THEN 分别返回 400 `E_VALIDATION` 与 403（同现有 usage 权限）；`bucket=day` 时 `from`/`to` 校验同现有 RFC3339 规则。

#### Scenario: 序列不含价格且不泄露明文
- WHEN 调用 `bucket=day`
- THEN 响应不出现 price/amount/cost/cents 字段，也不含号码/正文/参数等明文（仅聚合计数与分段）。

### Requirement: 发送记录状态筛选口径

`GET /api/sms/messages?status=failed` SHALL 同时匹配 `failed` 与 `delivery_failed`（与 KPI/用量的「失败」＝`failed + deliveryFailed` 同口径）；其余状态值（`sent`/`delivered`/`delivery_failed`）保持精确匹配。CLI `hive sms messages list --status` 与 OpenAPI 描述 MUST 同步该语义。

#### Scenario: 失败筛选覆盖送达失败
- GIVEN 分组内有一条 `failed` 记录、一条 `delivery_failed` 记录与一条 `delivered` 记录
- WHEN 调用 `GET /api/sms/messages?groupId={id}&status=failed`
- THEN 返回 `failed` 与 `delivery_failed` 两条，不含 `delivered`；`status=delivery_failed` 仍只返回送达失败那一条。

### Requirement: 短信分组（频道）与能力授权

Hive SHALL 提供短信分组（频道）模型；短信访问与动作 MUST 只由显式能力 `sms:read`（查看）、`sms:send`（发送与消息状态同步）、`sms:write`（配置模板/签名、提交阿里云审核、从阿里云同步）、`sms:admin`（创建/删除分组、管理通道、选择绑定 RAM 账户）与 admin 判定，MUST NOT 存在分组角色（viewer/operator/manager）或分组成员表。持有任一短信能力即可访问全部短信分组；分组管理操作 MUST 写审计。全局能力蕴含：`sms:admin` 蕴含 `sms:write`、`sms:send`、`sms:read`；`sms:write`、`sms:send` 各自仅蕴含 `sms:read`（`sms:write` 不蕴含发送）。

#### Scenario: 能力门隔离
- GIVEN 账号 A 仅持有 `sms:read`，账号 B 持有 `sms:write`
- WHEN A 尝试创建模板/发送，B 创建模板
- THEN A 返回 403 且不落库不调用上游；B 允许（与 OpenAPI/CLI 权限说明一致）；通道/分组管理仍需 `sms:admin` 或 admin。

#### Scenario: 能力蕴含在 /me 可见
- GIVEN 账号持有全局 `sms:send`、`sms:write` 或 `sms:admin`
- WHEN 调用 `GET /api/auth/me`
- THEN capabilities 含本能力与被蕴含的 `sms:read`（`sms:send`/`sms:write` 不互相蕴含），`sms:admin` 另含 `sms:write`、`sms:send`、`sms:read`；派生条继承原授予的 `expiresAt`；不再由分组成员角色派生任何 sms 能力。

#### Scenario: 分组成员表已删除
- WHEN 访问原 `/api/sms/groups/{id}/members` 或 `/api/sms/groups/{groupId}/members/{accountId}` 路由或旧 CLI `hive sms members`
- THEN 路由不存在（404），CLI 命令不存在；`sms_groups` DTO 不再含 `myRole`。
