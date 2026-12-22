# 验收记录

## 通过

- `gofmt -l` 无输出；`go vet ./...` 通过；`go run . gen --check` 通过。
- CLI `go test ./... -count=1` 全部包通过（cmd 89.6s）。
- `openspec validate android-apksim-smoke --strict` 通过（归档前）；归档后 `--archived` 本项通过。
- 新增/相关测试：

| 任务 | 测试 | 说明 |
|---|---|---|
| 1.2 | `TestProbeAndroidAPKSimRequiresProvisionedPack`、`TestProbeAndroidAPKSimUsesTheSameHomeAsTheChild` | 包存在 / 缺失 / 版本目录不匹配 / 无 CLI；包只在 `ANDROID_USER_HOME` 下时**不**接受 |
| 2.1 | `TestClassifyAndroidSmokeExitCodes` | 0/124 通过、1 崩溃、3 ANR、2 安装失败、2+no-launcher-activity/no entry activity→不适用、未知码失败且有可读原因 |
| 2.2 | `TestAndroidSmokeSupportedPlatform`、`TestRunAndroidAPKSmokeClassifiesRealToolExit`、`TestRunAndroidAPKSmokeFailsOnCrashAndCleansInstance`、`TestRunAndroidAPKSmokeNotApplicableWithoutLauncher`、`TestRunAndroidAPKSmokeRejectsMissingPackWithoutRunning`、`TestRunAndroidAPKSmokeRejectsUnsupportedPlatform` | 平台门、退出码分类、实例 `reset`、未预热则不调用 apksim（不触发下载） |
| 2.3 | `TestSignAndroidArtifactSmokeRunsBeforePublish` | 冒烟失败 → 不发布 + 冒烟看到的是暂存产物；冒烟通过 → 发布；未启用 → 不调用冒烟 seam |
| 2.4 | `TestServiceAddSmokeAPKFlagValidatesPresetAndPack` | `--smoke-apksim` 只接 `android-sign`；未预热给出 `ANDROID_CLI_APKSIM=1` 预热命令 |
| 3.1 | `TestDoctorAndroidReportsAPKSimAvailability` | doctor `apksim` 行与 `smokeApk` 能力；未预热给出手动预热建议且不下载 |
| 4.2 | `TestAndroidSmokeSendsNoSecretsAndSetsOptInFlag` | argv/env 无 Hive token、设备 secret、keystore 口令；env 含 `ANDROID_CLI_APKSIM=1`；argv 含 `--headless --audio null --instance hive-smoke-*` 与制品路径 |
| 4.3 | `TestInstalledAndroidAPKSimSmokePublishesOnlyRunnableArtifact` | 真实 apksim：已签 UI-less APK → 不适用并发布；实例运行后被 `reset` 清空；真实 `runAndroidAPKSmoke` 判定 `not_applicable` |

- 真实环境 smoke（macOS arm64，Android CLI 1.1.17205650，droidsim 0.1.0-bazel）：
  - `hive service doctor android` → `apksim run smoke yes` + `smokeApk: yes`；
  - 真实 `android apksim -- --headless --timeout 10 <signed.apk>`：可运行 APK → 124；无启动 Activity → 2 + `no-launcher-activity`；
    未签名 → 2（`INSTALL_PARSE_FAILED_NO_CERTIFICATES`）；缺少 `android:exported` → 2（`MANIFEST_MALFORMED`）；Activity 类不存在 →
    1（`DROIDSIM-RUN crash`）；
  - `droidsim reset <instance>` 清空实例（目录保留、仅 `.lock` 与空目录）。

## 实现要点 / 实测发现

- **droidsim 只认 `HOME`，不认 `ANDROID_USER_HOME`**：把 `ANDROID_USER_HOME` 指向已预热目录、`HOME` 指向临时目录时，droidsim 仍在
  `$HOME/.android/cli` 找包并自行解包（`/tmp` 下生成 `.android/cli` 与 `.apksim`）。因此 `androidAPKSimPack` 固定按 `HOME` 解析，
  且冒烟子进程的 env 就是签名 allowlist（含 `HOME`），不会出现“探测一个 HOME、执行另一个 HOME”的偏差。此发现已写进 design.md §2。
- 冒烟插在 `signAndroidArtifact` 的「指纹/lineage 核验通过」与 `installSigningOutput` 之间，失败直接返回，产物不会落到目标路径。
- `signAndroidArtifact` 通过 `runAndroidSmoke` 变量调用（测试注入），默认实现探测 CLI + apksim 后调用 `runAndroidAPKSmoke`。
- 冒烟子进程 env = `signingCommandEnvWithSecrets(nil)` + `ANDROID_CLI_APKSIM=1`；不向 apksim 传 Hive token / 设备 secret /
  keystore 口令；`reset` 用同样的 env 且带 30s 超时，失败不影响签名结果。
- 服务定义新增可选布尔 `androidSmokeApk`（`omitempty`），仅本机保存，不上报服务端；`androidSigningBundle.SmokeAPK` 默认 false。
- `--smoke-apksim` 在 `service add` 时即校验：仅 `android-sign`、平台受支持、apksim 包已预热，避免登记“注定失败”的冒烟。

## 验证边界

- 真实环境里**未**构造出「已签名且可运行」的独立小 APK（本机无 javac/d8，`hasCode=false` 且声明 Activity 会在启动时
  `RuntimeException` → 退出 1）。因此「崩溃/ANR/安装失败 → 不发布」由 fake-tool 单测固定（`TestSignAndroidArtifactSmokeRunsBeforePublish`
  与 `TestClassifyAndroidSmokeExitCodes`），真实环境只断言了「不适用 → 发布」「实例被清理」「真实退出码分类与手工实测一致」。
- CI（GitHub hosted runner）没有 Android CLI / apksim 组件包，`TestInstalledAndroidAPKSimSmokePublishesOnlyRunnableArtifact`
  按设计 `t.Skip`，不影响门禁。
- Linux amd64 上未实测（实测只在 macOS arm64）；平台门与参数与平台无关。
- 未做独立子代理三轴审查（本轮未获授权委派子代理），上述证据为实现方自测 + 真实环境实测。
