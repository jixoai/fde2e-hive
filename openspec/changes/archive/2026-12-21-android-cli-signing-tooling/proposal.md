# Proposal: Android CLI 与 Hive 签名工具链

## Why

Hive Android 签名预设目前直接探测 `keytool`、`apksigner` 与 `apkanalyzer`，对 Android SDK 路径、版本和失败原因的诊断有限；新 Android CLI 可统一检查 SDK 并分析 APK，但不能安全地假设它替代了密钥生成或密码学签名工具。需要在不破坏现有 SDK/CI 环境的前提下接入 Android CLI，提供结构化诊断与 APK 检查，并对缺失或不兼容版本安全回退。

## What Changes

- 为提供端增加只读的 Android 工具链诊断，展示 Android CLI、SDK、Build Tools、`keytool`、`apksigner` 与 APK analyzer 的可用性/版本及可执行动作；不自动安装、更新 SDK 或发起 Google 登录。
- Android CLI 可用且经版本/输出契约探测通过时，用其 `android analyze --format json` 解析 APK application ID/basic metadata；验证结构和字段后再作包名策略判断。
- Android CLI 不可用、不支持结构化输出或分析失败时，保留现有 `apkanalyzer manifest application-id` 兼容路径；任何路径都 fail-closed，不能在无法确认包名时继续受限包名签名。
- 继续由 `keytool` 生成/检查密钥库、由 Android SDK `apksigner` 执行与验签；不将 Hive 令牌、设备密钥、keystore password 或其他密钥材料传给 Android CLI。
- 为 docs、自动化 fixture 和版本兼容矩阵补充 Android CLI 运行示例；`android build/create` 仅用于测试 fixture/开发流程，不取代 Hive 的签名执行引擎。

## Capabilities

### New Capabilities
- `android-signing-tooling`: Android CLI 与 SDK 工具链的本地诊断、APK 元数据检查及安全回退行为。

### Modified Capabilities
- 无。现有 `private-device-services` 的签名与包名安全要求保持不变；新增能力只定义工具适配行为。

## Impact

- 主要影响 `cli/internal/cmd/private_service_keys.go`、Android 签名工具发现/执行代码、`hive service` 诊断命令、CLI README 与 Go 测试。
- 不新增 Hive 服务端 API/数据库迁移；Android CLI 是可选的本机开发工具，不作为 Hive 或 CI 的强制依赖。
- 默认不触网、不安装依赖；不改变 `keytool`/`apksigner` 所负责的密码学边界。
