# sms-service Specification (delta: fix-hive-sms-provider-first-review)

## REMOVED Requirements

### Requirement: 短信分组（频道）与按组授权

(Reason: Owner 2026-12-30 — 短信权限只走独立能力 `sms:read|send|write|admin`，删除分组角色阶梯与分组成员表；访问不再按分组成员过滤。)
(Migration: 迁移 0052 删除 `sms_group_members`；新 Requirement「短信分组（频道）与能力授权」取代。)

## ADDED Requirements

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

## MODIFIED Requirements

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
- THEN 四个新操作均有 `hive sms signatures submit|sync`、`hive sms templates submit|sync` 映射且生成表无漂移；`hive sms templates sync-remote --group <id>` 与 `hive sms signatures sync-remote --group <id>` 映射新增列表拉取；`hive sms members` 与 `hive sms templates approve` 已删除；CLI help/plan 说明 rejected 重提走 Update、marketing 提示与签名解析顺序。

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
