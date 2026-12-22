# Design: Android 签名产物 apksim 运行冒烟

## Context

`android-cli-signing-tooling` 已把 Android CLI 限定为只读诊断/APK 元数据适配器，并只执行已完成初始化的 CLI bundle。
本 change 想用同一个 CLI 的 `apksim` 能力做签名产物运行冒烟。本机实测（`android` 1.1.17205650 / droidsim 0.1.0-bazel，
framework android-17.0.0_r1 / API 37）：

- 入口是 `android apksim -- <args>`，且必须 `ANDROID_CLI_APKSIM=1`；未设或为 `0` 时报 `'apksim' is not a valid command`。
- 首次执行会 `Downloading apksim pack... 277.5 MB`，落在 `~/.android/cli/packs/<CLI 版本>/apksim`（实测 599 MB）。
- 有 `--headless`、`--timeout SEC`、`--instance NAME`、`--audio null`、`--renderer software`。
- 运行需要已签名 APK：未签名时报 `INSTALL_PARSE_FAILED_NO_CERTIFICATES`。
- 退出码经 wrapper 透传：应用跑到超时 =124；安装/启动失败 =2；崩溃 =1；ANR =3；正常结束 =0。
- 每个实例目录 `~/.apksim/run/<instance>` 会写入安装后的 APK + 数据（实测 369 MB）；`droidsim reset <instance>` 可清空。
- 仅 macOS arm64 / Linux x86_64 可用；API 固定 37，无 Play 服务/相机。

参见 `proposal.md`、`specs/android-apksim-smoke/spec.md` 与
`specs/android-signing-tooling/spec.md`。

## Goals / Non-Goals

**Goals:**
- 给已签名 APK 一个「装得上、起得来」的本机证据，默认关闭、显式启用。
- 与现有信任边界一致：不触网安装、不向子进程传密钥材料、失败不发布。

**Non-Goals:**
- 不取代 `apksigner verify` / 指纹核验；不用 apksim 替代模拟器做截图或 UI E2E。
- 不自动下载组件包，不把 apksim 设为签名服务必需依赖。

## Decisions

### 1. 冒烟放在「验签通过」与「原子安装」之间

`signAndroidArtifact` 的现有顺序是：签名 → `apksigner verify --print-certs` 校验指纹/lineage → `installSigningOutput`。冒烟插入到
指纹核验之后、安装之前：这样冒烟失败直接返回错误，输出不会落到目标路径（与现有「不发布」语义一致），也不需事后清理已发布文件。

替代方案（安装后再冒烟、失败再删）会短暂暴露未验证产物，且删除自身输出有竞态，否决。

### 2. 组件包预热是硬门禁，不触发下载

和其它可选工具一样做 capability probe：只在
`<ANDROID_USER_HOME|$HOME/.android>/cli/packs/<探測到的 CLI 版本>/apksim` 存在时执行，否则返回
「apksim 未预热」错误并提示手动执行一次 `ANDROID_CLI_APKSIM=1 android apksim -- --version`。
不得用 PATH 上的启动器（它会下载）。版本目录必须与本次探测到的 CLI 版本一致，避免升级后误用旧包而触发重下。

替代方案（首次使用时让 Hive 代下）直接违反「不自动安装」约束，否决。

### 2.1 实测修正：droidsim 只认 HOME

实测发现：把 `ANDROID_USER_HOME` 指向已预热目录、`HOME` 指向临时目录时，droidsim 仍在 `$HOME/.android/cli` 找组件包并自行解包
（在临时 HOME 里生成 `.android/cli` 与 `.apksim`），即触发与“不下载/不安装”相违的行为。因此：

- 组件包探测固定按 `HOME`（`$HOME/.android/cli/packs/<CLI 版本>/apksim`）解析，不再接受 `ANDROID_USER_HOME` 下的包；
- 冒烟子进程 env 沿用签名 allowlist（其中含 `HOME`），探测与执行看到同一个 HOME；
- 真实环境测试也把 `HOME` 保持在预热包所在目录，只把签名工作目录放临时目录。

### 3. 显式启用与平台门

新增 `--smoke-apksim` 只对 `android-sign` 预设有效，写入 `localServiceDefinition.SmokeAPK`（仅本机、`json:"smokeApk,omitempty"`）。
冒烟只在 `darwin/arm64` 与 `linux/amd64` 执行；其他平台返回明确错误，不静默跳过（用户已显式开启）。

### 4. 结果分类而不是原始日志

子进程 stdout/stderr 各限 256 KiB（超过即判输出异常），不回落原始日志；按退出码分类：

| 退出码 | 分类 | 处理 |
|---|---|---|
| 0 | 通过（应用正常结束/窗口关闭） | 继续发布 |
| 124 | 通过（跑满 `--timeout`，说明能起） | 继续发布 |
| 3 | 失败（ANR） | 不发布 |
| 2 | 失败（安装/启动失败）；若输出含 `no-launcher-activity` / `no entry activity` 则为「不适用」 | 不适用则继续发布 |
| 1 | 失败（应用崩溃） | 不发布 |
| 其他/超时 | 失败（未分类异常） | 不发布 |

「不适用」是真实需求：库、仅服务、无 UI 的 APK 本来就没有启动 Activity，不能因此阻止签名发布。

### 5. 实例隔离与清理

每次冒烟用 `--instance hive-smoke-<随机 8 hex>`，结束后（成功或失败）尽力执行 `droidsim reset <instance>`，并限定 30s；
清理失败只记 warning（不影响签名结果），因为实例目录是我们刚创建的。不清理会按字节级保留 APK，实测单个实例可达 369 MB。

### 6. 环境与秘密边界

子进程沿用 `signingCommandEnvWithSecrets` 的 allowlist，只额外显式注入 `ANDROID_CLI_APKSIM=1`（非秘密）；
Hive token、设备 secret、keystore 口令一律不传。冒烟只在 `apksigner verify` 通过后才启动，所以未签或错签 APK 不会被执行。

## Risks / Trade-offs

- [apksim 是未公开功能，接口/退出码可能变] → 只依赖 `--headless/--timeout/--instance/--audio/--renderer` 与退出码；
  遇到未知退出码归类为失败并报「未分类异常」，不静默放过；契约用 fake 工具单测固定。
- [每次冒烟可能写入数百 MB] → 独立实例 + 结束后 `reset`；清理失败 warning。
- [droidsim 只支持 arm64 macOS / amd64 Linux] → 平台门 + 明确错误；文档只在这些平台给示例。
- [API 固定 37，targetSdk 更高的 APK 可能装不上] → 归类为失败，提示这是 apksim 限制而不是签名问题。

## Migration Plan

1. 先实现 marketplace-独立的能力探测（CLI 版本目录 + 预热包）与 fake-tool 测试，不动签名路径。
2. 接入 `signAndroidArtifact` 发布前冒烟（默认关闭），并用真实 SDK + 已预热 apksim 跑通一次。
3. 补 `doctor` 行与 README；未启用冒烟的服务行为不变，无需迁移。

回滚：删 `--smoke-apksim` 登记或删去调用点即可，不涉及数据迁移（服务定义多一个可选布尔字段）。

## Open Questions

- droidsim 未公开，最低可用版本由实测包决定（本机 0.1.0-bazel）；不对版本号设硬阈值，只做「包存在 + 退出码」契约。
