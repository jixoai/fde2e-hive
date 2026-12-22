# android-apksim-smoke Specification

## Purpose

定义 Hive Android 签名提供端如何用 Android CLI 的 `apksim` 对已签名 APK 做可选运行冒烟，同时保持「不自动安装/下载」与密钥边界。

## Requirements

### Requirement: 签名产物运行冒烟必须显式启用且不触发下载

Android 签名服务 MUST 仅在服务显式登记后对已验签产物执行 apksim 运行冒烟；冒烟 MUST 使用已预热的 apksim 组件包，
MUST NOT 下载/安装/更新 apksim 组件包、Android CLI 或任何 SDK 组件。

#### Scenario: 未启用冒烟

- **GIVEN** Android 签名服务未登记冒烟
- **WHEN** 提供端完成签名并验签
- **THEN** 直接发布产物，不启动 apksim，行为与未引入本能力前一致

#### Scenario: 已启用但组件包未预热

- **GIVEN** 服务登记了冒烟，但本机 `~/.android/cli/packs/<CLI 版本>/apksim` 不存在
- **WHEN** 提供端对已验签产物执行冒烟
- **THEN** 任务失败且不发布产物，错误信息给出手动预热命令，不发生下载

### Requirement: 冒烟失败不得发布产物

冒烟 MUST 在 `apksigner` 验签与活动证书指纹核验之后、原子安装之前执行。崩溃、ANR、安装失败或未分类异常 MUST 使任务失败且
MUST NOT 安装产物；只有冒烟通过或判定为不适用时才继续发布。

#### Scenario: 产物崩溃

- **WHEN** apksim 因应用未捕获异常或致命信号以状态 1 退出
- **THEN** 任务以签名失败结束，目标路径不出现签名产物

#### Scenario: 产物跑满冒烟时长

- **WHEN** apksim 在 `--timeout` 内未退出并以状态 124 结束
- **THEN** 视为应用能启动并运行，继续发布

### Requirement: 无启动界面的 APK 归类为不适用

对声明了零个启动 Activity 的 APK（库、仅服务、无 UI 应用），冒烟 MUST 判定为不适用并继续发布，而非报错。

#### Scenario: APK 无启动 Activity

- **WHEN** apksim 因 `no-launcher-activity` / `no entry activity` 以状态 2 结束
- **THEN** 冒烟记录为不适用，签名产物照常发布

### Requirement: 冒烟平台与实例隔离

冒烟 MUST 只在 apksim 支持的平台（macOS arm64、Linux amd64）执行，其他平台 MUST 明确报错而不静默跳过。
每次冒烟 MUST 使用独立实例并在结束后尽力清理该实例目录，MUST NOT 影响用户已有实例。

#### Scenario: 不支持的平台

- **WHEN** 已登记冒烟的 Android 签名服务在不支持的平台执行签名
- **THEN** 任务失败并说明 apksim 不支持当前平台

#### Scenario: 冒烟结束后清理实例

- **WHEN** 一次冒烟结束（通过/不适用/失败）
- **THEN** 提供端对该次专用实例执行 reset，不留下 APK 安装副本

### Requirement: apksim 不接收 Hive 凭据或密钥材料

apksim 子进程 MUST 只收到无秘密参数与 allowlist 环境变量，以及显式的非秘密开关 `ANDROID_CLI_APKSIM=1`；
MUST NOT 收到 Hive 令牌、设备凭据、keystore 口令或私钥材料，且 MUST NOT 被当作签名验签的替代证据。

#### Scenario: 冒烟不泄露秘密

- **WHEN** 提供端执行已登记冒烟
- **THEN** apksim 的参数与环境不包含 Hive 令牌、设备凭据或 keystore 口令

#### Scenario: 冒烟通过不等于签名有效

- **WHEN** 冒烟返回通过
- **THEN** 结论仍以 `apksigner` 验签与活动证书指纹核验为准，冒烟只提供“能装能起”的额外证据
