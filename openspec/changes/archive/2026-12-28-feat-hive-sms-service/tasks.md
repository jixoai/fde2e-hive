# Tasks

- [x] 1.1 迁移 `0033_sms_service.sql`：sms 能力组与定义、分组/成员/通道/签名/模板/消息/尝试/计量表
- [x] 1.2 `server/internal/sms`：Provider 接口、号码归一/掩码/哈希、模板方言校验与渲染
- [x] 1.3 `server/internal/sms`：阿里云 RPC 适配器（签名、SendSms、QuerySendDetails、凭据自检）与单测
- [x] 1.4 `server/internal/httpapi/sms.go`：分组/成员/通道/签名/模板/发送/消息/用量 API 与权限（按组角色 + sms:* 能力 + 令牌 scope）
- [x] 1.5 `/api/auth/me` 派生分组成员 sms 能力；apierr 新错误码；humanize 事件标签；审计脱敏
- [x] 1.6 `cli_operations.go` 投影全部 sms 操作；OpenAPI emit/check/lint-cli
- [x] 1.7 CLI `hive sms ...` 全量命令 + 单测 + `operations_generated.go` 重新生成
- [x] 1.8 控制台 `/sms` 页面 + API/hooks + 导航/路由 + 测试；能力目录/令牌 scope 同步
- [x] 1.9 文档更新（README / cli-parity / cli README）
- [x] 1.10 服务端/CLI/Web 测试与 lint；OpenSpec 归档；提交推送

## 审查门禁

- A 轴（规格/契约）：OpenAPI emit/check、lint-cli、gen --check、CLI 覆盖测试全绿。
- B 轴（安全/权限）：密钥/号码/参数/正文加密与掩码、审计无明文、按组授权隔离、令牌 scope。
- C 轴（体验/一致性）：`/sms` 五态、导航 `can()` 跟随权限、CLI/API/控制台字段一致。
