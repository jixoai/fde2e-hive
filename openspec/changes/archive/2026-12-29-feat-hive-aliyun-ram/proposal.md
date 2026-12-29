# Proposal: feat-hive-aliyun-ram

## Why

短信通道目前把阿里云 AccessKey 存在通道行里：多个通道复用同一账号时要重复录入密钥，
换密钥要逐条改通道，停用或排查也就没有单一入口。参照 Magpie「统一托管上游」的做法，
Hive 应集中托管阿里云 RAM 账户，短信通道只绑定账户，密钥只在一处、只写不读、只回掩码。
Alpha 阶段零兼容：直接移除通道自存密钥的旧字段，不保留兼容层与迁移垫片。

## What Changes

1. **阿里云 RAM 账户管理**：迁移 `0036_aliyun_ram.sql` 新增 `aliyun_ram_accounts`
   （name/description/region/endpoint/status + AES-256-GCM 封存的 AccessKeyId/AccessKeySecret，
   AAD 绑定账户 id）与 `last_checked_at`/`last_check_ok`；`/api/aliyun-ram/accounts` 提供
   list/get/create/update/delete/test，admin-only，响应只回掩码与 `secretsConfigured`。
2. **短信通道绑定 RAM 账户**：`sms_channels` 移除 `secrets_sealed`/`region`，新增必填
   `ram_account_id`（`ON DELETE RESTRICT`）；通道响应改为 `ramAccountId`/`ramAccountName`/
   `ramAccountStatus` 与来自账户的 `accessKeyIdMask`/`secretsConfigured`；发送/测试/同步读取
   绑定账户并解密密钥，账户停用或缺失凭据返回 409/503；新建/切换绑定要求账户 active；
   删除被绑定账户返回 409。
3. **短信侧选项**：`GET /api/sms/ram-accounts` 供分组 manager / `sms:admin`
   选账户（不含 endpoint/密钥）。
4. **CLI 平价**：`hive aliyun-ram accounts <list|get|create|update|delete|test>`；
   `hive sms ram-accounts list`；通道命令改为 `--ram-account-id`，移除 region/endpoint/AK/SK 旧 flags。
5. **控制台**：导航「应用」组新增 `/aliyun-ram`（AdminOnly，五态 + 新建/编辑/测试/删除确认）；
   `/sms` 通道面板改为下拉选择 RAM 账户并显示账户名与掩码。

## Non-goals

- 不保存价格/账单，也不代理阿里云控制台的其它能力（只做 RAM AccessKey 托管与只读连通探针）。
- 不保留旧通道密钥字段的兼容层或向 RAM 账户的反向迁移（生产 0 通道，迁移直接清空旧行）。
- 不新增其它厂商的 RAM 账户类型（首个实现仅阿里云，接口按 provider 预留）。
