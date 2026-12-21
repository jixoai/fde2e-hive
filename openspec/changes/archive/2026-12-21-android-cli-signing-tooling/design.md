# Design: Android CLI 与 Hive 签名工具链

## Context

当前 CLI 的 Android 路径通过 PATH 查找 `keytool`、`apksigner`、`apkanalyzer`；`inspectAndroidPackageID` 用 `apkanalyzer manifest application-id` 强制校验包名，实际签名和证书指纹仍由 `apksigner` 与本地 key bundle 处理。Android CLI 可用 `android info` 与 `android analyze --format json` 提供环境/制品元数据，但其版本可独立更新。参见 `proposal.md` 与 `specs/android-signing-tooling/spec.md`。

## Goals / Non-Goals

**Goals:**
- 让用户用一个 Hive 命令看清 Android CLI 与签名所需 SDK 工具的缺项。
- 在 Android CLI 输出可确认时复用其 APK metadata；保留旧 analyzer 兼容。
- 保证未知包名、未知输出结构、路径/参数异常或工具故障不绕过 Android 包名守卫。

**Non-Goals:**
- 不自动安装/升级 Android CLI、SDK、Build Tools 或 platform packages。
- 不以 Android CLI 替代 `keytool`、`apksigner`、lineage 验证或 Hive 的签名密钥托管。
- 不要求 GitHub Actions、客户机器或自托管服务一定安装 Android CLI。

## Decisions

### 1. Android CLI 是可选分析/诊断适配器，非签名执行后端

通过 `exec.LookPath("android")` 做能力探测；新增本地只读命令 `hive service doctor android` 输出 human/JSON 报告。检查 Android CLI 自身、SDK home、`keytool`、Android Build Tools `apksigner`、`apkanalyzer` 的可用性与版本；以分项结果区分“能诊断”“能检查 APK”“能签名”。不自动运行 `android sdk install`，也不尝试 `android auth login`。替代方案是让 Android CLI 接管签名，但目前该 CLI 并不提供与 Hive bundle/lineage/本地密钥边界相匹配的签名原语；继续用成熟 `apksigner` 风险更低。

### 2. APK metadata 解析必须是 capability-gated 并有兼容 fallback

新增单一 analyzer adapter：优先执行 `android analyze --analysis=basic --format=json <apk>`，对输出字节上限、JSON shape、application ID pattern 与单一包名结果做验证；只接受明确支持版本/shape。若 Android CLI 缺失或不满足契约，回退现有 `apkanalyzer manifest application-id <apk>`；二者都失败则拒绝签名。对 fallback/优先级用单测固定，错误信息区分缺 CLI、坏 JSON、无 application ID、包名不匹配。替代方案是只在文档推荐 Android CLI、运行时仍强制 `apkanalyzer`；那不会兑现统一 APK 诊断和 Android CLI adapter 的功能。

### 2.1 Android CLI 的实际形态：自更新启动器 + 首次运行解包

实现时用真实 CLI（`android` 1.1.17205650，launcher 0.7.15232955）核实：PATH 上的 `android` 是启动器，会在全新用户目录
（`ANDROID_USER_HOME` 或 `~/.android`）里从 `dl.google.com` 下载并解包 CLI；包体二进制 `~/.android/bin/android-cli` 在全新用户
目录首次运行也会“Unpacking embedded installation”（约 20s）并写 `~/.android/cli/{bundles,tos_displayed,last_update_check}`。
这与“诊断 MUST NOT 自动安装/更新工具”冲突，所以适配器不直接执行 PATH 上的 `android`：

- 只在 `<ANDROID_USER_HOME|$HOME/.android>/bin/android-cli` 可执行且 `cli/bundles/<hash>` 已存在（CLI 已初始化）时才执行它；
- 未初始化时报告“Android CLI 启动器尚未初始化；Hive 不会下载或安装它”，并回退 `apkanalyzer`；
- `ANDROID_USER_HOME` 加入 `signingCommandEnvWithSecrets` allowlist（SDK 路径类变量，无秘密），保证子进程与探测看到同一目录；
- 探测超时 15s、analyze 超时 30s，输出上限 1 MiB，环境变量沿用签名工具 allowlist 且不注入任何秘密项。

替代方案（直接运行 PATH 上的 `android`）会触发首次下载/解包和周期性更新检查，否决。

### 3. Process execution 复用受限环境和无 shell 执行

所有工具都通过 executable + argv 直接调用，有 context timeout、输出长度上限、stderr 脱敏；沿用签名工具的环境 allowlist，仅传 PATH/HOME/ANDROID_HOME/ANDROID_SDK_ROOT 等必要项。分析输入必须是普通 APK 文件；package ID 进入本地策略校验，不上传到新的 Hive endpoint。Android CLI 及 `apkanalyzer` 均不接触 Hive token 或签名口令。

### 4. 诊断与签名执行的工具要求分层

`doctor` 返回 capability matrix：Android CLI 分析可用不代表签名可用；Android CLI 缺失而 `apkanalyzer` + `apksigner` + `keytool` 可用时，现有签名路径仍可工作并标注 fallback。密钥创建/导入要求 `keytool`，APK 签名/验签要求 `apksigner`，新包身份/兼容 analyzer 检查要求至少一条受支持的 application-ID 分析路径。

## Risks / Trade-offs

- [Android CLI JSON shape/版本变化] → 只支持经 fixture 验证的 schema，未知 shape 自动走 `apkanalyzer`，并有契约测试。
- [Android CLI 在少数平台尚未安装或在 PATH 外] → 可由 `ANDROID_HOME`/`ANDROID_SDK_ROOT` 推导官方 SDK tools 路径；仍不可用时清楚报告，不触网安装。
- [双 analyzer 可能对异常 APK 得到不同结果] → 仅使用第一条成功且严格匹配格式的结果；遇到冲突时 fail closed，不择一放行。
- [诊断报告泄露本机路径] → JSON 报告只在本地输出，日志不打印 keystore/pass 文件内容；文档截图需脱敏绝对路径。

## Migration Plan

1. 先实现 Android CLI capability probe 与 fixture golden contract，确认实际支持的 Android CLI 输出字段；不删除任何原有 analyzer。
2. 实现 `hive service doctor android` 与双 analyzer 适配，在默认配置下无需新增配置即可兼容。
3. 运行 fake-tool 单测覆盖缺失/超时/坏 JSON/错包名，再用装有 Android CLI 和仅 SDK tools 的两种环境验证。
4. 文档说明 Android CLI 可选、签名需要 `apksigner`、不自动安装。若发布后 Android CLI 不兼容，可临时禁用 adapter 并使用原 `apkanalyzer`，无需数据迁移。

## Open Questions

- 第一版 Android CLI 支持的最低版本由真实安装包的 `android --version` 与 JSON golden fixture 确定；具体版本门槛不改变能力和
  fallback 契约。当前 fixture 来自 `android` 1.1.17205650（launcher 0.7.15232955）；探测只要求点分数字版本（>= 2 段）。
