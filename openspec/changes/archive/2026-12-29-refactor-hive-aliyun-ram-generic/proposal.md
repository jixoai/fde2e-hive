# Proposal: refactor-hive-aliyun-ram-generic

## Why

上一轮把短信通道的阿里云凭据收拢到「阿里云 RAM 账户」集中托管，但把短信专属的
`region`、`endpoint` 也塞进了 RAM 账户，并用短信探针（QuerySmsSignList）做账户连通性自检。
这让 RAM 账户实际上变成了「短信上游配置」，无法被域名（AliDNS）等其它服务复用：
- 域名服务需要自己的 `alidns.aliyuncs.com` endpoint 与不同探针，但账户只能有一个短信 endpoint；
- RAM 管理页展示 region/endpoint 对纯凭据实体而言是错误抽象；连通性测试依赖短信权限，
  只需验证 AccessKey 本身是否有效。

Owner 反馈：RAM 账户应是**通用凭据实体**，不绑定任何云服务；各服务自己保存区域/端点等业务参数
并引用 `ramAccountId`。本轮据此返工，并借域名管理（AliDNS）验证通用分层。

## What Changes

1. **RAM 账户去耦合**：迁移 `0038_aliyun_ram_generic.sql` 从 `aliyun_ram_accounts` 移除 `region`/`endpoint`；
   `sms_channels` 加回自有 `region`/`endpoint` 并从存量账户回填（保留已有配置）。RAM 账户只保留
   name/description/AccessKeyId/AccessKeySecret 密文/status/最近校验结果。
2. **通用阿里云 RPC 包**：新增 `server/internal/aliyunrpc/`（PercentEncode、Sign、Call、GetCallerIdentity），
   供短信、RAM 测试与域名共用；短信适配器改用该包（保留 `AliyunSign` 薄包装，行为/错误映射不变）。
3. **通用凭据自检**：`POST /api/aliyun-ram/accounts/{id}/test` 改调阿里云 STS `GetCallerIdentity`
   （`https://sts.aliyuncs.com/`，Version `2015-04-01`，无 RegionId），返回 `provider:"aliyun-sts"`；
   失败 502 `E_ALIYUN_PROVIDER` 固定文案（新增错误码）。
4. **使用情况与删除保护**：RAM 账户响应移除 `region`/`endpoint`/`channelCount`，改为
   `usedBy:[{service,resource,count}]` + `usageCount`，聚合短信与域名等服务绑定；删除保护按
   全部绑定服务聚合（仍被任一服务绑定即 409，文案改为通用）。
5. **短信通道拿回自有参数**：`sms_channels.region/endpoint`（默认 `cn-hangzhou` /
   `https://dysmsapi.aliyuncs.com/`，SSRF 守卫规则不变）；通道请求/响应恢复 `region`/`endpoint`；
   密钥仍只由绑定的 RAM 账户提供。
6. **CLI/控制台/文档平价**：`hive aliyun-ram accounts create/update` 移除 `--region/--endpoint`，
   list 列为 ID/NAME/STATUS/ACCESSKEY/USAGE/CONFIGURED/LASTCHECK；短信通道 create/update 加回
   `--region/--endpoint` 并在 list/get 输出；`/aliyun-ram` 去区域/Endpoint 字段并加「使用情况」列，
   `/sms` 通道表单加回区域与 Endpoint；同步 README 与 docs/cli-parity。

## Impact

- 数据库：迁移 `0038_aliyun_ram_generic.sql`（RAM 账户删列、短信通道加列并回填，可回滚）。
- 后端：新增 `internal/aliyunrpc`；改造 `internal/httpapi/aliyun_ram.go`、`sms.go`、`internal/sms`。
- 前端：`/aliyun-ram` 与 `/sms` 页面、API 类型与测试同步。
- 规格：更新 `aliyun-ram`、`sms-service` 主 spec 与 delta。

## Non-Goals

- 不保留 RAM 账户 `region`/`endpoint` 字段兼容层（Alpha 零兼容）。
- 不改变短信发送/模板/幂等语义，不新增厂商适配器。
- 不在本 change 引入域名管理（另见 `feat-hive-domain-dns`）。
