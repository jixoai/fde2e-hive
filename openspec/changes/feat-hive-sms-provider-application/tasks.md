# Tasks

- [x] 1.1 `sms.Provider` 增加签名/模板提交、拒绝重提与状态查询方法；`AliyunProvider` 实现 `CreateSmsSign` / `UpdateSmsSign` / `GetSmsSign` / `CreateSmsTemplate` / `UpdateSmsTemplate` / `GetSmsTemplate` 并做响应形状校验（空/缺字段视为 invalid_response），`NoPermission`、`InvalidSignName.Duplicate`/`SignNameExist`、`TemplateNameExist`/`TemplateName.Duplicate`、`SmsContent.Illegal`/`TemplateContent.Illegal`、`InvalidSignName`/`SignName.Illegal` 映射固定文案；错误 hint 仅白名单 Code。
- [x] 1.2 迁移 `0050_sms_provider_application.sql`：`sms_templates.status` 允许 `submitted`、`rejected`。
- [x] 1.3 Store：签名/模板提交与状态同步写库（含审计 `sms.signature.submit|sync`、`sms.template.submit|sync`，rejected 重提 meta 标 `resubmit: true`）；模板提交保存 `providerRefs.aliyun.templateCode` 并置 `submitted`；内容编辑清空旧 `templateCode`（保留 signName）并重置 draft。
- [x] 1.4 模板方言转换与校验：`{{var}}`→`${var}`、剥离匹配关联签名的 `【<关联签名>】` 前缀（残留【】、字面 `${`/空 `${}`/孤立 `}` 拒绝）、TemplateType 映射（marketing 响应带企业认证 note）、TemplateRule 默认/覆盖、模板名 ≤30、关联签名必须已 approved、备注 ≤200、签名名 2–18 字且不含【】()[]/空格预检。
- [x] 1.5 HTTP：四个操作（submit/sync）注册、权限（sms:write/分组 manager/admin）、channel 配置解析（分组停用/无 active 通道/账户停用 409、缺凭据 503）、固定错误 502、审计；上游已接受后的本地落库/审计脱离请求取消并重试一次；draft 模板 sync 409、sync 可覆盖/降级本地 approved；更新 OpenAPI（`hive spec emit`）。
- [x] 1.6 `cli_operations.go` 与 CLI 命令：`hive sms signatures submit|sync`、`hive sms templates submit|sync`；`hive gen` 生成表；`spec lint-cli` 通过。
- [x] 1.7 测试：假阿里云 RPC 覆盖 6 action（参数、draft→Create / rejected→Update、状态映射、上游错误不回显、未知 Code 不反射、无权限、manager 正向权限、no-store、缺凭据 503、模板提交后发送链路、编辑清旧 code 回归）；CLI 覆盖测试；store 校验与 handler 断连测试。
- [x] 1.8 文档：README、docs/cli-parity、sms-service spec delta 更新；`openspec validate` 通过。

## 审查门禁

- A 轴（规格/契约）：OpenAPI emit/check、lint-cli、`hive gen --check`、CLI 覆盖测试全绿。
- B 轴（安全/权限）：写权限校验、密钥不经响应/审计泄漏、上游原文不回显/不落库、endpoint 守卫复用。
- C 轴（体验/一致性）：状态映射与枚举一致、错误文案固定、CLI/API 字段一致。
