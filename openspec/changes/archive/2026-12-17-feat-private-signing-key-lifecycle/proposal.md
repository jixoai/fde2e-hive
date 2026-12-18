## Why

Issue #11 要求 Hive 提供有组织的签名与公证密钥服务。当前 Android 密钥库和 Apple 钥匙串引用都留在提供端，但缺少统一清单、健康校验和显式轮换流程，签名服务还把密钥引用嵌在服务定义中。

## What Changes

- 建立按账号和分组隔离的签名密钥清单，只登记密钥类型、SHA-256 证书指纹、提供端设备、有效期、公证配置状态及生命周期状态。Hive 不接收私钥、密钥库口令、PKCS#12 文件、Apple 公证凭据或本地路径。
- 增加提供端本地 `hive service key` 命令，用于列出、检查、生成或导入、验证、轮换和撤销 Android 与 Apple 签名身份。
- 签名服务改为绑定稳定的 key ID。提供端执行时将 key ID 解析到本机密钥库或钥匙串身份。
- Apple 钥匙串与 `notarytool` profile 保持本地引用。Hive 只保存证书指纹、有效期和公证 profile 是否已配置。
- 轮换保留旧版本。Android 发布密钥轮换必须使用明确的签名 lineage，或明确指定新的应用包名。

## 能力范围

### 修改能力

- `private-device-services` 增加签名密钥清单、生命周期和服务密钥绑定要求。

## 影响

- 增加 PostgreSQL 签名密钥元数据和内部服务密钥引用。
- 增加需要设备凭据及 `services:manage` scope 的密钥 API、CLI 命令、审计事件、OpenAPI 投影和运维文档。
- Hive 不托管密钥材料。业务 callback 和 GitHub 凭据继续由提供端注册的本机程序负责。
