# 验收记录

## 通过

- `gofmt -l` 无未格式化文件；`go vet ./...` 通过；`go run . gen --check` OK。
- CLI `go test ./... -count=1` 全部包通过（cmd 123s）。
- 新增测试（`cli/internal/cmd/android_tooling_test.go`、`android_cli_e2e_test.go`）：

| 任务 | 测试 | 说明 |
|---|---|---|
| 1.1 | `TestAndroidAnalyzeGoldenFixtureDecodes` / `TestAndroidAnalyzeVersionAndInfoFixturesMatchProbes` | 真实 `android` 1.1.17205650（launcher 0.7.15232955）captured golden fixture 在 `cli/internal/cmd/testdata/android-cli-signing-tooling/` |
| 1.2 | `TestDoctorAndroidReportsFullToolchainAndNeverInstalls` / `TestDoctorAndroidReportsMissingToolsWithoutInstalling` / `TestDoctorAndroidReportsUnprovisionedLauncherWithoutInvokingIt` | fake PATH 全量 / 缺项 / 未初始化的启动器；断言启动器与安装/登录子命令从未被调用 |
| 1.3 | `TestServiceDoctorAndroidHelpDocumentsCapabilities` / `TestServiceDoctorAndroidCommandPrintsHumanAndJSON` | help 里能力区分（diagnose/apkMetadata/createKey/signApk/verifyApk）；human + `-o json` |
| 2.1 | `TestParseAndroidAnalyzeJSONFailsClosedOnUnexpectedInput` / `TestInspectAndroidPackageIDHandlesPathWithSpaces` / `TestInspectAndroidPackageIDRejectsOversizedAndroidCLIOutput` | 坏 JSON、未知字段、多结果、路径不符、无 appInfo、非法包名、尾部 JSON、2 MiB 输出、带空格路径 |
| 2.2 | `TestInspectAndroidPackageIDPrefersAndroidCLI` / `…FallsBackToApkanalyzerWhenCLIUnsupported` / `…FailsClosedWhenAnalyzersDisagree` / `…FailsClosedWhenNoAnalyzerAvailable` | CLI 优先、契约不符回退、双 analyzer 冲突 fail closed、双路径都失败 fail closed |
| 2.3 | `TestSignAndroidArtifactRejectsWrongPackageBeforeApksigner` / `TestSignAndroidArtifactAcceptsMatchingPackageThroughAndroidCLI` | 错包名在 `apksigner` 启动前被拒（marker 未生成）；合法包名仍签名并校验 signer SHA-256 与活动密钥指纹一致 |
| 3.1 | `TestAndroidCLIToolsReceiveNoSecrets` | android CLI 的 argv 与 env 均无 Hive token / 设备 secret / keystore 口令 |
| 3.3 | `TestInstalledAndroidCLIMetadataAndSigningFlow` | 真实 SDK：aapt2 构建 unsigned APK → Android CLI `analyze` metadata → `signAndroidArtifact`（临时专用测试 key）→ `android analyze` + `apksigner verify --print-certs` → signer SHA-256 = 活动密钥指纹 |

- 定向 `go test -race ./internal/cmd -run 'TestAndroid|TestParseAndroidAnalyzeJSON|TestInspectAndroidPackageID|TestSignAndroidArtifact|TestDoctorAndroid|TestServiceDoctorAndroid'` 通过。
- 已装 Android CLI 环境 smoke：`hive service doctor android` 全部 yes，`androidCli.executable=~/.android/bin/android-cli`（不调用 PATH 启动器），`service doctor android --help` 说明能力区分。
- 未装（未初始化）Android CLI 环境 smoke：doctor 报 `android no`，`apkMetadata: yes`（apkanalyzer 回退），`signApk: yes`，启动器未被调用（marker 未生成）。
- `openspec validate --strict`（归档前）与 `openspec validate --archived` 通过。

## 实现要点（超出 tasks 的发现）

- 路径上的 `android` 是自更新启动器：全新用户目录执行会从 dl.google.com 下载并解包；包体 `~/.android/bin/android-cli` 在全新用户目录
  首次运行也会 “Unpacking embedded installation”（约 20s）并写 `~/.android/cli/{bundles,tos_displayed,last_update_check}`。
  为满足“不改动安装/不触网”，适配器只在 `<ANDROID_USER_HOME|$HOME/.android>/bin/android-cli` 可执行且 `cli/bundles/<hash>` 已存在
  时执行 CLI 二进制，否则报“尚未初始化”并回退 `apkanalyzer`。见 design.md §2.1。
- `ANDROID_USER_HOME` 加入 `signingCommandEnvWithSecrets` allowlist（SDK 路径类变量），保证探测与子进程看到同一目录。
- 双 analyzer 都成功但包名不同 → fail closed（不择一放行）。

## 验证边界

- 本机（macOS 14/arm64）存在 JDK keytool、Android SDK build-tools 36.0.0（apksigner/aapt2）、cmdline-tools latest（apkanalyzer）、
  platform android-37.2，以及已初始化的 Android CLI；`TestInstalledAndroidCLIMetadataAndSigningFlow` 与
  `TestInstalledAndroidSDKSignsAPKWithPreservedLineage` 均未跳过，实际执行通过。CI（GitHub hosted runner）没有 Android SDK/CLI，这两条
  测试会按设计 `t.Skip`，不构成门禁。
- 未在本机验证 Linux 上的 Android CLI 安装布局；探测与执行只依赖 `ANDROID_USER_HOME|HOME` 下的 bundle 路径，与平台无关。
- 未新增服务端 API / 数据库迁移；服务端代码零改动。
