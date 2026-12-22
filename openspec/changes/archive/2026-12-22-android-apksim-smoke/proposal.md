# Proposal: Android 签名产物 apksim 运行冒烟

## Why

Android CLI 内置未公开的 `apksim`（droidsim）：不解压系统、不起模拟器，直接把已签名 APK 跑成一个进程（实测 15s 后超时退出 124）。
`apksigner verify` 只能证明「签名有效」，证明不了「装得上、起得来」；apksim 正好补这一段，但首次使用会下载约 277 MB 组件包，
与「Hive 不自动安装/更新、不触网」冲突。因此需要一条显式、可预热、失败不发布的签名产物冒烟能力。

## What Changes

- 新能力 `android-apksim-smoke`：签名产物在发布前可选执行 apksim 冒烟；失败不发布。
- 显式启用：`hive service add <name> --preset android-sign --smoke-apksim`，仅保存到本机服务定义，不传给 Hive。
- 组件包门禁：只在 `cli/packs/<CLI 版本>/apksim` 已存在时执行；未预热时报错并给出手动预热命令，MUST NOT 下载。
- 平台门：仅 macOS arm64 / Linux amd64；其他平台明确失败并说明不支持。
- 结果分类：通过（运行到 `--timeout` 或正常退出）/ 不适用（APK 无启动 Activity）/ 失败（崩溃、ANR、安装失败、签名与安装不符）。
- `hive service doctor android` 增加 `apksim` 行与 `smokeApk` 能力（只读取 store 状态，不触发下载）。
- 每次冒烟使用独立实例并在结束后 `reset` 清理，避免上百 MB 磁盘泄漏。

## Capabilities

### New Capabilities
- `android-apksim-smoke`: 签名产物的可选运行冒烟、预热门禁、平台门与结果分类。

### Modified Capabilities
- `android-signing-tooling`: 「Android 工具链诊断必须只读且可解释」的检查矩阵增加 apksim 及其预热状态；不改变原有 read-only 约束。

## Impact

- 主要影响 `cli/internal/cmd/android_tooling.go`、`cli/internal/cmd/private_service_signing.go`（发布前冒烟）、
  `cli/internal/cmd/private_services.go`（`--smoke-apksim` 登记）、`cli/README.md`。
- 不新增服务端 API/数据库迁移；apksim 仅本机执行，客户端与服务端契约不变。
- 默认关闭；未启用时签名路径与已归档的 `android-cli-signing-tooling` 行为完全一致。

## Non-Goals

- 不把 apksim 当作签名验证替代品，也不替代 `apksigner verify` 与指纹核验。
- 不自动下载 apksim 组件包、不自动安装/升级 Android CLI。
- 不做 UI 截图/E2E 驱动（`ctl`/`screenshot`/`input` 不在本 change 范围）。
