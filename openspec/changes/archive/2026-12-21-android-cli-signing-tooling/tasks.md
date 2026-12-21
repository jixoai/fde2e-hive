# Tasks

## 1. Android 工具链探测与本地诊断

- [x] 1.1 确定并固定受支持 Android CLI `android info` / `android --version` 输出和最低能力探测规则；用已安装 CLI 的 golden fixture 验证版本、SDK 路径解析与输出字段。
- [x] 1.2 增加只读 `hive service doctor android` 人类/JSON 输出，分别报告 Android CLI、SDK、`keytool`、`apksigner`、`apkanalyzer` 能力；用 fake PATH 测试全量/缺项/错误退出，确认诊断不调用安装/登录子命令。
- [x] 1.3 记录诊断命令与签名服务必要工具矩阵；运行 `hive service doctor android --help` 和文档示例检查验证用户可分辨诊断能力与签名能力。

## 2. APK 分析适配与安全回退

- [x] 2.1 建立 Android CLI `analyze --analysis=basic --format=json` 适配器，限制进程环境、超时、stdout/stderr 大小并严格解析 application ID；用正常/坏 JSON/缺字段/大输出/路径带空格 fixture 测试。
- [x] 2.2 将包名校验接入 Android 签名前置检查，并为未安装/不兼容 Android CLI 回退到 `apkanalyzer`；用双工具矩阵测试 CLI 优先、fallback、冲突结果和两条路径均失败时 fail-closed。
- [x] 2.3 验证错误包名在 `apksigner` 启动前被拒绝、合法包名仍能签名且输出 signer SHA-256 与活动 Hive key 指纹匹配；运行 Android signing package tests。

## 3. 回归、工具安全与验收文档

- [x] 3.1 增加 security tests 验证 Android CLI/analyzer 子进程参数及环境中无 Hive token、设备 secret、keystore 口令；执行定向 Go tests 并扫描 debug/error 输出。
- [x] 3.2 更新 CLI README，说明可选 Android CLI、PATH/SDK 检查、兼容 fallback、`apksigner` 仍是签名必需工具且不自动安装 SDK；按 README 命令在 Android CLI 已装与未装环境各做一次 smoke test。
- [x] 3.3 在拥有 Android SDK 的 macOS/Linux 环境构建 unsigned fixture，验证 Android CLI metadata → Hive remote signing → `android analyze`/`apksigner verify` → certificate fingerprint 的完整流程；无真实密钥时用临时专用测试 key，不用生产证书。

## Workflow follow-up

- Archive the change after implementation, review, and required tests pass.
