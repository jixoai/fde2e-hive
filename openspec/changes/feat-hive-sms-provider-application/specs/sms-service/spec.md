# sms-service Specification (delta: feat-hive-sms-provider-application)

## ADDED Requirements

### Requirement: 签名与模板上游申请及审核状态同步

Hive SHALL 提供签名/模板提交阿里云审核与状态同步操作，使「本地创建 → 申请 → 审核通过 → 发送」闭环可在
Hive/CLI 内完成。提交/同步 MUST 经分组内 active 通道绑定的 RAM 凭据调用 provider；错误 MUST 映射固定文案
且不回显/落库上游原文；写操作 MUST 写审计。

#### Scenario: 提交签名申请
- GIVEN 分组内 draft 签名与 active 通道
- WHEN 调用 `POST /api/sms/signatures/{id}/submit`，body 含 qualificationId、signSource 等
- THEN 调用阿里云 CreateSmsSign（SignName/SignSource/QualificationId/SignType/Remark），成功后签名状态为 submitted 并写审计；无 active 通道 409、绑定账户停用 409、缺凭据 503。

#### Scenario: 提交模板申请
- GIVEN draft 模板、已 approved 关联签名、active 通道
- WHEN 调用 `POST /api/sms/templates/{id}/submit`
- THEN 内容 `{{var}}` 转 `${var}` 并剥离 `【<关联签名>】` 前缀，按 category 映射 TemplateType，生成/接受 TemplateRule，调用 CreateSmsTemplate；成功后保存 templateCode 且状态为 submitted。

#### Scenario: 审核状态同步
- GIVEN 已提交的签名或模板
- WHEN 调用 `/sync`
- THEN 调用 GetSmsSign/GetSmsTemplate 并按 0→submitted、1→approved、2→rejected、10→disabled 更新本地状态并写审计；无 templateCode 的模板返回 409。

#### Scenario: 权限与不回显
- GIVEN 仅 sms:read 的账号或上游返回错误（含拒绝原因原文）
- WHEN 调用 submit/sync
- THEN 前者 403 且不调用上游；后者返回 502 `E_SMS_PROVIDER` 固定文案，响应与审计不含上游原始 Message/RejectInfo。

#### Scenario: 模板名与签名校验
- GIVEN 模板名超过 30 字或关联签名非 approved
- WHEN 提交模板
- THEN 返回 400/409，不调用上游。

#### Scenario: CLI 平价
- WHEN 运行 `hive spec lint-cli` 与 CLI 覆盖测试
- THEN 四个新操作均有 `hive sms signatures submit|sync`、`hive sms templates submit|sync` 映射且生成表无漂移。
