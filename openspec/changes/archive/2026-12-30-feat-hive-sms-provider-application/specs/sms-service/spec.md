# sms-service Specification (delta: feat-hive-sms-provider-application)

## ADDED Requirements

### Requirement: 签名与模板上游申请及审核状态同步

Hive SHALL 提供签名/模板提交阿里云审核与状态同步操作，使「本地创建 → 申请 → 审核通过 → 发送」闭环可在
Hive/CLI 内完成。提交/同步 MUST 经分组内 active 通道绑定的 RAM 凭据调用 provider；错误 MUST 映射固定文案
且不回显/落库上游原文；写操作 MUST 写审计。上游已接受申请/状态后，本地状态与审计写入 MUST 脱离客户端请求
取消（`context.WithoutCancel` + 5s 超时）并失败重试一次，客户端断开不得丢失本地状态/审计事实。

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

#### Scenario: 模板内容编辑清除旧模板码
- GIVEN 已 approved 且存有 providerRefs.aliyun.templateCode 的模板
- WHEN 更新 content/category/variables
- THEN version 递增、状态重置为 draft、旧 templateCode 被清空（signName 保留）；此后 `/sync` 409、`/send` 409，须重新 submit 获得新 code 后才可 sync/send。

#### Scenario: 权限与不回显
- GIVEN 仅 sms:read 的账号或上游返回错误（含拒绝原因原文）
- WHEN 调用 submit/sync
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
- THEN 四个新操作均有 `hive sms signatures submit|sync`、`hive sms templates submit|sync` 映射且生成表无漂移；CLI help/plan 说明 rejected 重提走 Update、marketing 提示与签名解析顺序。
