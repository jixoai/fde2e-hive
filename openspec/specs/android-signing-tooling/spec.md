# android-signing-tooling Specification

## Purpose

定义 Hive Android 签名提供端如何发现和诊断 Android CLI/SDK 工具，并安全检查 APK 身份，同时保持现有签名密钥和密码学操作的信任边界。

## Requirements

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

### Requirement: APK 包身份检查必须验证解析结果并向后兼容

Android 签名服务 MUST 在签名前解析并验证输入 APK 的 application ID。Android CLI 的结构化分析结果只有通过 schema/字段校验后才可作为身份来源；Android CLI 不可用或输出不兼容时，可使用受支持的 SDK analyzer 回退，所有路径均 MUST 在身份未知或不匹配时拒绝签名。

#### Scenario: Android CLI 返回有效 APK 身份

- **WHEN** Android CLI 对合法 APK 返回可识别的结构化分析结果
- **THEN** Hive 提取 application ID 并与服务绑定的包名比较，匹配才允许继续签名

#### Scenario: Android CLI 不可用或输出变化

- **WHEN** Android CLI 不存在、超时、返回非零或结构化结果无法验证
- **THEN** Hive 尝试受支持的本地 APK analyzer 兼容路径；若仍不能确认 application ID，则任务失败且不产生签名结果

#### Scenario: 输入 APK 包名不匹配

- **WHEN** 已解析的 application ID 与服务注册包名不一致
- **THEN** Hive 在调用签名工具之前拒绝任务，并将失败作为可诊断的任务结果报告

### Requirement: Android CLI 不得代替签名密钥的密码学边界

Android CLI 的发现、诊断或分析 MUST NOT 接收 Hive 凭据、设备凭据、Android keystore password 或私钥材料。Android keystore 创建/导入、签名和独立验签 MUST 继续通过明确验证的本地密码学工具执行，且 Hive MUST 保留活动证书指纹核验。

#### Scenario: Android CLI 仅分析制品

- **WHEN** Hive 用 Android CLI 检查 APK 或 SDK 环境
- **THEN** 子进程只接收无秘密的诊断/制品参数，签名 keystore 与口令仍由受限本地签名流程使用

#### Scenario: 签名输出由密码学工具独立验证

- **WHEN** Android 签名进程生成输出 APK
- **THEN** Hive 用受支持的签名工具验证输出并确认 signer 证书指纹匹配活动 Hive key；仅 Android CLI 分析成功不得视作签名成功
