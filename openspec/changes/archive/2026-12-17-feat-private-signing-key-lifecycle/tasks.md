## 1. 清单与授权

- [x] 1.1 增加仅含公开元数据的密钥表、提供端归属、有效期和 SHA-256 指纹校验。
- [x] 1.2 增加列出、登记、单项检查和撤销 API，校验服务管理 scope 与设备凭据。
- [x] 1.3 验证 API 响应、数据库、审计和 CLI 输出不含密钥材料、口令或本地路径。
- [x] 1.4 增加服务绑定的原 key ID 前置条件、完整 Android lineage 历史 key ID 和撤销保护。

## 2. 提供端密钥工作流

- [x] 2.1 增加 `hive service key` list、inspect、generate/import、verify、rotate 和 revoke 命令。
- [x] 2.2 Android 密钥库和口令保存在权限受限的本地目录；Apple 身份与公证 profile 从提供端 macOS 钥匙串解析。
- [x] 2.3 签名服务通过 key ID 解析提供端身份；签名前验证 Hive 状态、本地证书指纹、有效期、公证 profile 与撤销状态。
- [x] 2.4 保留旧密钥版本。Android 轮换要求 SDK 验证的 lineage 或明确新包身份，保留并校验 lineage 根密钥。

## 3. 契约、文档与验收

- [x] 3.1 更新 OpenAPI、CLI 操作投影、服务权限说明与提供端密钥运维文档。
- [x] 3.2 测试跨账号/分组拒绝、提供端归属、密钥类型、过期、撤销、服务引用和敏感数据不落 Hive。
- [x] 3.3 用 fake 隔离工具测试 Apple 钥匙串和公证 profile。用本机 JDK、Android SDK 实测 Android 密钥生成、签名和 lineage 延续。
- [x] 3.4 完成本 change 的全量 Go、CLI、Web、类型检查、跨平台、OpenAPI、OpenSpec 和 diff 验证，并记录结果。
