## MODIFIED Requirements

### Requirement: Android 工具链诊断必须只读且可解释

Hive MUST 提供 Android 签名工具链诊断，分别报告 Android CLI、SDK、Build Tools、`keytool`、`apksigner`、APK analyzer 与
`apksim`（可选运行冒烟）的可用性和版本；诊断 MUST NOT 自动安装/更新工具、登录 Google 或改变签名材料。

#### Scenario: 完整工具链可用

- **WHEN** 提供端执行 Android 工具链诊断且所有必需工具可发现
- **THEN** 输出各工具路径/版本、签名服务可用性及适用的 Android CLI/APK analyzer 能力

#### Scenario: 部分工具缺失

- **WHEN** Android CLI 或某个 SDK 工具缺失、不可运行或版本不受支持
- **THEN** 诊断指出缺少的能力和可执行的本地修复步骤，不下载、安装或更新任何组件

#### Scenario: apksim 组件包状态

- **WHEN** Android CLI 可用但 apksim 组件包未预热
- **THEN** 诊断报告冒烟不可用并给出手动预热命令，仍 MUST NOT 触发下载
