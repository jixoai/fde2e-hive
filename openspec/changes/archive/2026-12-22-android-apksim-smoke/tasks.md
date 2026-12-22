# Tasks: android-apksim-smoke

## 0. 规格与基线

- [x] 0.1 proposal / specs 增量与验收口径对齐（每个 Requirement 至少一个 Scenario）
- [x] 0.2 受影响文件盘点：`cli/internal/cmd/android_tooling.go`、`private_service_signing.go`、`private_services.go`、
      `cli/README.md`；归档的 `android-cli-signing-tooling` 记录不改

## 1. apksim 能力探测与预热门禁

- [x] 1.1 在 `android_tooling.go` 新增 apksim 探测：从已探测 CLI 版本推 `<HOME>/.android/cli/packs/<版本>/apksim`
      （droidsim 只认 HOME，不认 ANDROID_USER_HOME），只读 stat，不执行启动器、不下载；返回可用性/路径/未预热原因
- [x] 1.2 fake-tool 单测：包存在 / 缺失 / 版本目录不匹配 / SDK 未初始化 四种情形；断言从未调用启动器

## 2. 签名产物冒烟接入

- [x] 2.1 `androidSmokeResult` 与退出码分类（0/124 通过，3 ANR 失败，2 安装失败但 `no-launcher-activity` 归不适用，1 崩溃失败，
      其他异常失败）；输出各限 256 KiB
- [x] 2.2 `runAndroidAPKSmoke`：`ANDROID_CLI_APKSIM=1` + allowlist env，`--headless --timeout --instance --audio null --renderer software`，
      平台门 darwin/arm64 + linux/amd64，结束尽力 `reset` 专用实例
- [x] 2.3 `signAndroidArtifact` 在指纹核验之后、`installSigningOutput` 之前调用冒烟；失败返回错误且不安装
- [x] 2.4 `hive service add --smoke-apksim`（仅 android-sign）写入本机服务定义 `SmokeAPK`，并透传到 `androidSigningBundle`

## 3. 诊断与文档

- [x] 3.1 `hive service doctor android` 增加 `apksim` 行与 `smokeApk` 能力（未预热给出手动预热命令）
- [x] 3.2 CLI README：显式启用方式、预热命令、平台限制、失败不发布、不下载组件包

## 4. 测试与验收

- [x] 4.1 分类矩阵单测（fake apksim 脚本固定各退出码）+ 未预热/平台门/清理单测
- [x] 4.2 安全单测：apksim argv/env 无 Hive token、设备 secret、keystore 口令；未验签 APK 不会进入冒烟
- [x] 4.3 真实环境验收：已预热 apksim 上跑「签名 → 冒烟 → 发布」与「冒烟失败不发布」两条路径（专用临时 key）
- [x] 4.4 `go test ./...`、`go vet ./...`、`gofmt -l` 绿；归档并写 verification.md

## Workflow follow-up

- Archive the change after implementation, review, and required tests pass.
