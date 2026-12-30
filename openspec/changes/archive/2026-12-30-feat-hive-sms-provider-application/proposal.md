# Proposal: feat-hive-sms-provider-application

## Why

Hive 短信签名/模板目前只做本地登记与手工映射（原 0034 非目标：提交审核由厂商控制台完成），
导致控制台与 CLI 都无法真正「申请」签名/模板，也无法把阿里云审核结果同步回 Hive。
Owner 要求把「制作模板 → 提交申请 → 审核状态同步 → 发送测试」的闭环在 Hive 内完成。

## What Changes

1. **Provider 申请能力**：`sms.Provider` 增加签名/模板提交、拒绝重提与状态查询方法；阿里云适配器实现
   `CreateSmsSign` / `UpdateSmsSign` / `GetSmsSign` / `CreateSmsTemplate` / `UpdateSmsTemplate` /
   `GetSmsTemplate`（2017-05-25，复用 `aliyunrpc` 签名与 endpoint 守卫），状态映射
   0→submitted、1→approved、2→rejected、10→disabled；draft 提交走 Create、rejected 重提走 Update
   （同名 Create 会被上游判重）；错误 hint/detail 只允许已知白名单 Code。
2. **模板方言转换**：提交阿里云时将 `{{var}}` 转为 `${var}`，剥离匹配关联签名的开头 `【<关联签名>】`
   前缀（残留【】、字面 `${`/空 `${}`/孤立 `}` 拒绝），按 category 映射 TemplateType
   （otp=0/notification=1/marketing=2；marketing 仅企业认证账号可申请，响应带 note 提示），生成或接受
   `templateRule` 变量规则，并校验模板名 ≤30 字、关联签名已审核通过、签名名 2–18 字且不含【】()[]/空格。
   内容/分类/变量编辑会清空旧 templateCode（保留 signName）并重置 draft。
3. **HTTP API**：新增四个操作（均需分组 manager / `sms:write`+ / admin，使用分组 active 通道的
   绑定 RAM 凭据，`Cache-Control: no-store`）：
   - `POST /api/sms/signatures/{id}/submit`（body: qualificationId/signSource/signType/remark）
   - `POST /api/sms/signatures/{id}/sync`
   - `POST /api/sms/templates/{id}/submit`（body: signName/remark/templateRule）
   - `POST /api/sms/templates/{id}/sync`
   提交成功置 `submitted`（模板保存 templateCode）；失败 502 `E_SMS_PROVIDER` 固定文案，
   NOT 回显/落库上游原文；写审计 `sms.signature.submit|sync`、`sms.template.submit|sync`；
   上游已接受后的本地落库/审计脱离请求取消并重试一次；sync 以上游为准可降级本地 approved；
   draft 模板不可 sync（409）；分组停用 409。
4. **迁移 0051**：`sms_templates.status` CHECK 增加 `submitted`/`rejected`。
5. **CLI 平价**：新增 `hive sms signatures submit|sync`、`hive sms templates submit|sync`，
   更新 OpenAPI/`cli_operations.go`/生成表。
6. **测试与文档**：假阿里云 RPC 覆盖 6 个 action（Create/Update/Get × 签名/模板）的成功/失败/状态映射/不回显；README、
   docs/cli-parity、sms-service spec 同步。

## Impact

- 数据库：迁移 `0051_sms_provider_application.sql` 仅调整 `sms_templates` status 约束。
- 后端：`server/internal/sms/{provider,aliyun,store}.go`、`server/internal/httpapi/sms.go`、
  `cli_operations.go`、`server/api/openapi.json`。
- CLI：`cli/internal/cmd/sms.go`、`operations_generated.go`。
- 规格：`openspec/specs/sms-service/spec.md`（新增 Requirement）。

## Non-Goals

- 不代理短信资质（Qualification）申请/变更；`qualificationId` 由调用方从阿里云控制台/资质查询获得后传入。
- 不发送真实短信；发送测试走既有 `POST /api/sms/send`。
- 不修改模板/签名审核业务规则（仅同步状态），不存上游拒绝原因原文。
