# Tasks

- [x] 1.1 迁移 `0036_aliyun_ram.sql`：`aliyun_ram_accounts` 表与索引；`sms_channels` 删 `secrets_sealed`/`region`、清空旧行、加 NOT NULL `ram_account_id`（`ON DELETE RESTRICT`）
- [x] 1.2 服务端 RAM 账户领域：AES-256-GCM 封存/解密（AAD `aliyun-ram/<id>/access-key-id|secret`）、只回掩码、审计 `aliyun.ram.account.create|update|delete|test`
- [x] 1.3 `/api/aliyun-ram/accounts` list/get/create/update/delete/test（admin-only，`Cache-Control: no-store`）；endpoint 走 `smsNormalizeEndpoint` SSRF 守卫；test 走 `sms.New("aliyun").Check` 并持久化 last_checked_at/last_check_ok
- [x] 1.4 `/api/sms/ram-accounts`（`sms-ram-accounts-list`，`smsScopeRead` + admin/`sms:admin`/分组 manager）；`sms_channels` 读写改造为 `ramAccountId` 绑定与账户校验
- [x] 1.5 发送/测试/同步读取绑定账户解密密钥；账户停用/缺失凭据返回 409 `E_CONFLICT`/503；删除被绑定账户 409
- [x] 1.6 `cli_operations.go` 投影 `aliyun-ram-accounts-*` 与 `sms-ram-accounts-list`；OpenAPI emit/check/lint-cli
- [x] 1.7 CLI `hive aliyun-ram accounts ...` + `hive sms ram-accounts list` + 通道 `--ram-account-id` 改造 + 单测
- [x] 1.8 控制台 `/aliyun-ram` 页面 + hooks/API + 导航「应用」组；`/sms` 通道面板改选 RAM 账户；截图脚本 mock 对齐
- [x] 1.9 文档更新（README 短信小节、docs/cli-parity、cli README）
- [x] 1.10 服务端/CLI/Web 测试与 lint；OpenSpec 校验与归档；提交推送

## 审查门禁

- A 轴（规格/契约）：OpenAPI emit/check、lint-cli、gen --check、CLI 覆盖测试全绿。
- B 轴（安全/权限）：RAM 账户密钥加密与掩码、审计无明文、admin-only 与短信侧选项权限、SSRF 守卫、
  被绑定账户不可删、停用账户发送 409。
- C 轴（体验/一致性）：`/aliyun-ram` 五态、`/sms` 通道选账户、CLI/API/控制台字段一致、无旧字段残留。
