# Tasks: refactor-hive-aliyun-ram-generic

## S. 规格与契约

- [ ] S1 更新 `openspec/specs/aliyun-ram/spec.md`：通用凭据实体（无 region/endpoint）、STS
      GetCallerIdentity 自检、`usedBy`/`usageCount` 使用情况聚合、删除保护按全部服务绑定、权限/审计
- [ ] S2 更新 `openspec/specs/sms-service/spec.md`：通道自有 region/endpoint + 默认值 + SSRF 守卫；
      RAM 账户只提供凭据；停用 409、删除保护、绑定时校验 active；CLI `--region/--endpoint/--ram-account-id`
- [ ] S3 同步 README.md 与 docs/cli-parity.md（RAM 无区域/Endpoint；通道 `--region/--endpoint/--ram-account-id`；
      测试用 STS GetCallerIdentity；迁移号 0036 与 0038）

## M. 迁移与通用 RPC

- [ ] M1 迁移 `server/db/migrations/0038_aliyun_ram_generic.sql`：`sms_channels` 加回
      `region`（默认 `cn-hangzhou`）/`endpoint`（默认回填 `https://dysmsapi.aliyuncs.com/`），
      从 `aliyun_ram_accounts` 回填存量绑定通道；删除 RAM 账户 `region`/`endpoint`；提供 Down
- [ ] M2 新增 `server/internal/aliyunrpc/`：`PercentEncode`/`Sign`/`Call`/`GetCallerIdentity`（固定错误
      文案、10s 超时、不跟随重定向、可注入 SSRF transport）；单测已知向量、STS 成功/403/非 JSON/302
- [ ] M3 `server/internal/sms/aliyun.go` 改用 `aliyunrpc`（保留 `AliyunSign` 薄包装）；发送/状态同步/
      QuerySmsSignList 行为与错误映射不变

## H. 服务端 HTTP

- [ ] H1 `server/internal/httpapi/aliyun_ram.go`：DTO 去 region/endpoint/channelCount，加
      `usedBy`/`usageCount`；create/update body 去 region/endpoint；test 改调 STS 并返回
      `provider:"aliyun-sts"`；失败 502 `E_ALIYUN_PROVIDER`；删除保护聚合全部服务绑定
- [ ] H2 `server/internal/apierr` 新增 `CodeAliyunProvider = "E_ALIYUN_PROVIDER"`（并入 AllCodes）
- [ ] H3 `server/internal/httpapi/sms.go` + `server/internal/sms/store.go`：通道读写 `region`/`endpoint`，
      create 默认值与 update 空串保持原值，endpoint 走 `smsNormalizeEndpoint` SSRF 守卫；DTO 输出
      通道自有 region/endpoint 与绑定账户掩码/状态；停用/缺失凭据 409/503 不变

## C. CLI 与控制台

- [ ] C1 CLI `aliyunram.go` 去 `--region/--endpoint`，list 列改 ID/NAME/STATUS/ACCESSKEY/USAGE/
      CONFIGURED/LASTCHECK（USAGE 由 `usedBy` 拼 `sms:N`），test 输出响应中的 provider
- [ ] C2 CLI `sms.go` 通道 create/update 加回 `--region/--endpoint`，list/get 列加回 REGION/ENDPOINT
- [ ] C3 Web `aliyun-ram-api.ts`/`aliyun-ram-page.tsx` 去区域/Endpoint 字段与列，加「使用情况」列；
      `sms-api.ts`/`sms-page.tsx` 通道表单加回区域/Endpoint；测试与截图 mock 同步

## V. 验证

- [ ] V1 Go 测试（aliyunrpc、RAM HTTP、SMS HTTP、CLI 命令）全绿；`pnpm lint:cli` 与
      `hive gen --check` 绿
- [ ] V2 Web 测试（aliyun-ram-page / sms-page / capability）全绿；截图脚本可跑
- [ ] V3 `openspec validate refactor-hive-aliyun-ram-generic --strict` 通过；`openspec validate --specs`
      无新增 WARNING；归档与提交

## 审查门禁

- A 轴（规格/契约）：OpenAPI 与 CLI 生成表同步、lint-cli、CLI 覆盖测试无缺失/漂移。
- B 轴（安全/权限）：RAM 账户仍只写不读、审计不含密钥、STS 不跟随重定向且不回显上游原文、
  endpoint SSRF 守卫、删除保护覆盖全部服务、停用账户调用 409。
- C 轴（体验/一致性）：RAM 页面无 region/endpoint 且显示使用情况；短信通道显示自有区域/Endpoint；
  CLI 列与文档（README / cli-parity / cli README）一致。
