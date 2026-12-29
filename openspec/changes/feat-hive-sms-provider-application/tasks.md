# Tasks

- [x] 1.1 `sms.Provider` 增加签名/模板提交与状态查询方法；`AliyunProvider` 实现 `CreateSmsSign` / `GetSmsSign` / `CreateSmsTemplate` / `GetSmsTemplate` 并做响应形状校验（空/缺字段视为 invalid_response），`NoPermission` 映射固定文案。
- [x] 1.2 迁移 `0040_sms_provider_application.sql`：`sms_templates.status` 允许 `submitted`、`rejected`。
- [x] 1.3 Store：签名/模板提交与状态同步写库（含审计 `sms.signature.submit|sync`、`sms.template.submit|sync`）；模板提交保存 `providerRefs.aliyun.templateCode` 并置 `submitted`。
- [x] 1.4 模板方言转换与校验：`{{var}}`→`${var}`、剥离 `【<关联签名>】` 前缀、TemplateType 映射、TemplateRule 默认/覆盖、模板名 ≤30、关联签名必须已 approved、备注 ≤200。
- [x] 1.5 HTTP：四个操作（submit/sync）注册、权限（sms:write/分组 manager/admin）、channel 配置解析（409/503 语义）、固定错误 502、审计；更新 OpenAPI（`hive spec emit`）。
- [x] 1.6 `cli_operations.go` 与 CLI 命令：`hive sms signatures submit|sync`、`hive sms templates submit|sync`；`hive gen` 生成表；`spec lint-cli` 通过。
- [x] 1.7 测试：假阿里云 RPC 覆盖 4 action（参数、状态映射、上游错误不回显、无权限、模板提交后发送链路）；CLI 覆盖测试。
- [x] 1.8 文档：README、docs/cli-parity、sms-service spec delta 更新；`openspec validate` 通过。

## 审查门禁

- A 轴（规格/契约）：OpenAPI emit/check、lint-cli、`hive gen --check`、CLI 覆盖测试全绿。
- B 轴（安全/权限）：写权限校验、密钥不经响应/审计泄漏、上游原文不回显/不落库、endpoint 守卫复用。
- C 轴（体验/一致性）：状态映射与枚举一致、错误文案固定、CLI/API 字段一致。
