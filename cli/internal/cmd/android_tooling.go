package cmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strings"
	"time"
)

// The optional Android CLI ("android") is adapted as a read-only diagnostics
// and APK metadata tool. It never receives Hive credentials, device secrets,
// keystore password or private key material: every invocation reuses the
// signing environment allowlist and passes only non-secret argv. keytool still
// owns the keystore and apksigner still signs and verifies; this file only
// adapts discovery, capability reporting and the application-ID check.
const (
	androidCLIProbeTimeout   = 15 * time.Second
	androidCLIAnalyzeTimeout = 30 * time.Second
	androidCLIVersionLimit   = 256
	androidCLIInfoReadLimit  = 4 << 10
	androidCLIOutputLimit    = 1 << 20
)

// androidSDKPaths derives likely SDK locations from the environment without
// touching the network or installing anything. ANDROID_HOME/ANDROID_SDK_ROOT
// win over the platform defaults.
func androidSDKPaths(getenv func(string) string) []string {
	paths := make([]string, 0, 4)
	for _, key := range []string{"ANDROID_HOME", "ANDROID_SDK_ROOT"} {
		if value := strings.TrimSpace(getenv(key)); value != "" {
			paths = append(paths, filepath.Clean(value))
		}
	}
	if home, err := os.UserHomeDir(); err == nil && home != "" {
		paths = append(paths, filepath.Join(home, "Library", "Android", "sdk"), filepath.Join(home, "Android", "Sdk"))
	}
	seen := make(map[string]bool, len(paths))
	unique := make([]string, 0, len(paths))
	for _, path := range paths {
		if path == "" || seen[path] {
			continue
		}
		seen[path] = true
		unique = append(unique, path)
	}
	return unique
}

// androidToolCandidate finds a tool on PATH first, then inside the official SDK
// layout declared by subdirs (parent directories of the tool binary). The
// newest matching version wins so build-tools 36.0.0 beats 35.0.1. It never
// downloads or installs anything.
func androidToolCandidate(name string, sdkPaths, subdirs []string) (string, error) {
	if tool, err := exec.LookPath(name); err == nil {
		return tool, nil
	}
	for _, sdk := range sdkPaths {
		for _, subdir := range subdirs {
			matches, err := filepath.Glob(filepath.Join(sdk, subdir, name))
			if err != nil {
				continue
			}
			sort.Strings(matches)
			for i := len(matches) - 1; i >= 0; i-- {
				if info, statErr := os.Stat(matches[i]); statErr == nil && info.Mode().IsRegular() && info.Mode()&0o111 != 0 {
					return matches[i], nil
				}
			}
		}
	}
	return "", fmt.Errorf("%s is not installed", name)
}

// runReadOnlyAndroidTool runs a bounded, read-only tool with the signing
// environment allowlist. stderr is captured only to bound it; it is never
// echoed because tools may print absolute local paths. No secret entry is
// added: the Android CLI and apkanalyzer never need the keystore password.
func runReadOnlyAndroidTool(ctx context.Context, tool string, limit int64, timeout time.Duration, args ...string) (string, error) {
	commandCtx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	command := exec.CommandContext(commandCtx, tool, args...)
	command.Env = signingCommandEnvWithSecrets(nil)
	var stdout, stderr limitedSigningBuffer
	stdout.limit = int(limit)
	stderr.limit = int(limit)
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("%s timed out", filepath.Base(tool))
		}
		return "", fmt.Errorf("%s exited with an error", filepath.Base(tool))
	}
	if stdout.exceeded || stderr.exceeded {
		return "", fmt.Errorf("%s output exceeded the size limit", filepath.Base(tool))
	}
	return stdout.String(), nil
}

// androidCLIProbe is the result of checking the optional Android CLI contract:
// a parseable `android --version` and an `android info` SDK field. Anything
// unexpected leaves Supported false so package identity falls back to the SDK
// apkanalyzer instead of trusting an unverified tool.
type androidCLIProbe struct {
	// Path is the CLI binary Hive may execute. It is only set once the
	// launcher-provisioned bundle exists; see androidCLIBundle.
	Path string
	// Launcher is the `android` command on PATH, kept for diagnostics.
	Launcher  string
	Version   string
	SDKPath   string
	Supported bool
	Problem   string
}

// androidAPKSimProbe reports whether the optional apksim runner can be used.
// apksim is a hidden Android CLI command gated by ANDROID_CLI_APKSIM: the CLI
// downloads its ~277 MB pack on first use, so Hive only uses an already
// provisioned pack under the detected CLI version and never triggers a
// download.
type androidAPKSimProbe struct {
	Available bool
	PackPath  string
	Version   string
	Problem   string
}

// androidAPKSimPack resolves `<home>/.android/cli/packs/<cli version>/apksim`.
//
// apksim (droidsim) resolves its sysroot, instance store (`~/.apksim/run`) and
// config (`~/.config/droidsim`) from HOME, *not* from ANDROID_USER_HOME: measured
// on this CLI, setting ANDROID_USER_HOME while HOME points at a fresh directory
// makes droidsim look under $HOME/.android/cli and re-run its unpack. The probe
// therefore only accepts a pack under the same HOME the smoke child receives.
// It is read-only: a missing pack is reported, never downloaded.
func androidAPKSimPack(getenv func(string) string, cliVersion string) (string, error) {
	if strings.TrimSpace(cliVersion) == "" {
		return "", fmt.Errorf("Android CLI 版本未知，无法定位 apksim 组件包")
	}
	home := strings.TrimSpace(getenv("HOME"))
	if home == "" {
		if resolved, err := os.UserHomeDir(); err == nil {
			home = resolved
		}
	}
	if home == "" {
		return "", fmt.Errorf("无法确定用户主目录，找不到 apksim 组件包")
	}
	pack := filepath.Join(home, ".android", "cli", "packs", cliVersion, "apksim")
	info, err := os.Stat(filepath.Join(pack, "bin"))
	if err != nil || !info.IsDir() {
		return "", fmt.Errorf("apksim 组件包未预热（缺少 %s）；Hive 不会下载它", pack)
	}
	return pack, nil
}

// probeAndroidAPKSim derives apksim availability from the Android CLI probe and
// the provisioned pack. It never executes the launcher or the smoke runner.
func probeAndroidAPKSim(probe androidCLIProbe, getenv func(string) string) androidAPKSimProbe {
	var result androidAPKSimProbe
	if !probe.Supported {
		result.Problem = "Android CLI 不可用，apksim 也不可用"
		return result
	}
	pack, err := androidAPKSimPack(getenv, probe.Version)
	if err != nil {
		result.Problem = err.Error()
		return result
	}
	result.Available = true
	result.PackPath = pack
	result.Version = probe.Version
	return result
}

// androidCLIBundle resolves the already-provisioned Android CLI binary.
//
// The `android` command on PATH is a self-updating launcher: on a fresh user home
// it downloads and unpacks the CLI from dl.google.com. The CLI binary itself
// also unpacks an embedded installation on its first run in a fresh user home.
// Hive must never trigger either (no auto-install/update, no network), so it
// only executes a CLI whose state already exists under the Android user home
// and refuses otherwise.
func androidCLIBundle(getenv func(string) string) (string, error) {
	base := strings.TrimSpace(getenv("ANDROID_USER_HOME"))
	if base == "" {
		home := strings.TrimSpace(getenv("HOME"))
		if home == "" {
			if resolved, err := os.UserHomeDir(); err == nil {
				home = resolved
			}
		}
		if home == "" {
			return "", fmt.Errorf("无法确定用户主目录，找不到 Android CLI bundle")
		}
		base = filepath.Join(home, ".android")
	}
	candidate := filepath.Join(base, "bin", "android-cli")
	info, err := os.Stat(candidate)
	if err != nil || !info.Mode().IsRegular() || info.Mode()&0o111 == 0 {
		return "", fmt.Errorf("Android CLI 启动器尚未初始化；Hive 不会下载或安装它")
	}
	// The CLI state directory is created by the CLI itself when it unpacks its
	// embedded installation. Without it the next invocation would bootstrap
	// (possibly over the network), which Hive must not cause.
	bundles, err := os.ReadDir(filepath.Join(base, "cli", "bundles"))
	if err != nil || !hasAndroidCLIBundleEntry(bundles) {
		return "", fmt.Errorf("Android CLI 尚未完成本机初始化（首次运行会解包安装）；Hive 不会触发它，请先手动运行一次 `android --version` 或改用 apkanalyzer")
	}
	return candidate, nil
}

func hasAndroidCLIBundleEntry(entries []os.DirEntry) bool {
	for _, entry := range entries {
		if entry.IsDir() {
			return true
		}
	}
	return false
}

func probeAndroidCLI(ctx context.Context, sdkPaths []string, getenv func(string) string) androidCLIProbe {
	var probe androidCLIProbe
	launcher, err := androidToolCandidate("android", sdkPaths, nil)
	if err != nil {
		probe.Problem = "未安装 Android CLI（android）"
		return probe
	}
	probe.Launcher = launcher
	cli, bundleErr := androidCLIBundle(getenv)
	if bundleErr != nil {
		probe.Problem = bundleErr.Error()
		return probe
	}
	probe.Path = cli
	versionOut, err := runReadOnlyAndroidTool(ctx, cli, androidCLIVersionLimit, androidCLIProbeTimeout, "--version")
	if err != nil {
		probe.Problem = "Android CLI 未报告版本"
		return probe
	}
	version := strings.TrimSpace(versionOut)
	if !validAndroidCLIVersion(version) {
		probe.Problem = "Android CLI 版本不受支持"
		return probe
	}
	probe.Version = version
	infoOut, err := runReadOnlyAndroidTool(ctx, cli, androidCLIInfoReadLimit, androidCLIProbeTimeout, "info")
	if err != nil {
		probe.Problem = "Android CLI info 执行失败"
		return probe
	}
	sdkPath := ""
	for _, line := range strings.Split(infoOut, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if !found || strings.TrimSpace(key) != "sdk" {
			continue
		}
		sdkPath = strings.TrimSpace(value)
	}
	if sdkPath == "" || strings.ContainsAny(sdkPath, "\n\x00") {
		probe.Problem = "Android CLI info 未报告可用的 SDK 路径"
		return probe
	}
	probe.SDKPath = sdkPath
	probe.Supported = true
	return probe
}

// validAndroidCLIVersion accepts dotted numeric versions such as "1.1.17205650".
func validAndroidCLIVersion(version string) bool {
	if version == "" || len(version) > 64 {
		return false
	}
	parts := strings.Split(version, ".")
	if len(parts) < 2 {
		return false
	}
	for _, part := range parts {
		if part == "" {
			return false
		}
		for _, r := range part {
			if r < '0' || r > '9' {
				return false
			}
		}
	}
	return true
}

// androidAnalyzeDocument models the only `android analyze --analysis=basic
// --format=json` shape the adapter accepts. The caller decodes with
// DisallowUnknownFields, so any extra field, a missing packageName, zero or
// several results, or an artifactPath that is not the input file all fail
// closed and let the caller fall back to apkanalyzer.
type androidAnalyzeDocument struct {
	Results []struct {
		ArtifactPath string `json:"artifactPath"`
		Basic        *struct {
			AppInfo *struct {
				PackageName string `json:"packageName"`
				VersionCode string `json:"versionCode"`
			} `json:"appInfo"`
		} `json:"basic"`
	} `json:"results"`
}

// analyzeAndroidPackageWithCLI invokes `android analyze --analysis=basic
// --format=json <apk>` and returns a strictly validated application ID. Every
// failure is an error: no partial output is ever trusted.
func analyzeAndroidPackageWithCLI(ctx context.Context, probe androidCLIProbe, absAPK string) (string, error) {
	if probe.Path == "" || !probe.Supported {
		return "", fmt.Errorf("Android CLI is unavailable or unsupported")
	}
	commandCtx, cancel := context.WithTimeout(ctx, androidCLIAnalyzeTimeout)
	defer cancel()
	command := exec.CommandContext(commandCtx, probe.Path, "analyze", "--analysis=basic", "--format=json", absAPK)
	command.Env = signingCommandEnvWithSecrets(nil)
	var stdout, stderr limitedSigningBuffer
	stdout.limit = androidCLIOutputLimit
	stderr.limit = androidCLIOutputLimit
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("Android CLI analyze timed out")
		}
		return "", fmt.Errorf("Android CLI analyze failed")
	}
	if stdout.exceeded || stderr.exceeded {
		return "", fmt.Errorf("Android CLI analyze output exceeded the size limit")
	}
	return parseAndroidAnalyzeJSON(absAPK, stdout.Bytes())
}

// parseAndroidAnalyzeJSON validates the JSON document against the golden
// fixture shape captured in the change's testdata.
func parseAndroidAnalyzeJSON(absAPK string, payload []byte) (string, error) {
	if len(strings.TrimSpace(string(payload))) == 0 {
		return "", fmt.Errorf("Android CLI analyze returned no output")
	}
	decoder := json.NewDecoder(strings.NewReader(string(payload)))
	decoder.DisallowUnknownFields()
	var document androidAnalyzeDocument
	if err := decoder.Decode(&document); err != nil {
		return "", fmt.Errorf("Android CLI analyze output is not a recognized JSON document")
	}
	var trailing any
	if err := decoder.Decode(&trailing); err == nil {
		return "", fmt.Errorf("Android CLI analyze output has trailing JSON data")
	}
	if len(document.Results) != 1 {
		return "", fmt.Errorf("Android CLI analyze returned %d results, want exactly one", len(document.Results))
	}
	result := document.Results[0]
	if filepath.Clean(result.ArtifactPath) != filepath.Clean(absAPK) {
		return "", fmt.Errorf("Android CLI analyze artifact path does not match the input APK")
	}
	if result.Basic == nil || result.Basic.AppInfo == nil {
		return "", fmt.Errorf("Android CLI analyze output has no appInfo")
	}
	packageID := strings.TrimSpace(result.Basic.AppInfo.PackageName)
	if !androidPackageIDPattern.MatchString(packageID) {
		return "", fmt.Errorf("Android CLI analyze application ID is invalid")
	}
	return packageID, nil
}

// analyzeAndroidPackageWithSDKTools is the compatible
// `apkanalyzer manifest application-id <apk>` path.
func analyzeAndroidPackageWithSDKTools(ctx context.Context, tool, absAPK string) (string, error) {
	commandCtx, cancel := context.WithTimeout(ctx, 20*time.Second)
	defer cancel()
	command := exec.CommandContext(commandCtx, tool, "manifest", "application-id", absAPK)
	command.Env = signingCommandEnvWithSecrets(nil)
	var stdout limitedBuffer
	stdout.limit = 1024
	var stderr limitedBuffer
	stderr.limit = 1024
	command.Stdout = &stdout
	command.Stderr = &stderr
	if err := command.Run(); err != nil {
		if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
			return "", fmt.Errorf("apkanalyzer timed out")
		}
		return "", fmt.Errorf("could not read APK application ID")
	}
	packageID := strings.TrimSpace(stdout.String())
	if !androidPackageIDPattern.MatchString(packageID) {
		return "", fmt.Errorf("APK application ID is invalid")
	}
	return packageID, nil
}

// inspectAndroidPackageID resolves the APK application ID through the
// capability-gated Android CLI adapter and falls back to the SDK apkanalyzer.
// Both analyzers share the signing environment allowlist. When both succeed
// with different IDs, the conflict fails closed instead of picking one; when
// neither confirms the ID, signing is refused with both failure reasons.
func inspectAndroidPackageID(ctx context.Context, apkPath string) (string, error) {
	absAPK, err := filepath.Abs(apkPath)
	if err != nil {
		return "", fmt.Errorf("resolve APK path")
	}
	sdkPaths := androidSDKPaths(os.Getenv)
	probe := probeAndroidCLI(ctx, sdkPaths, os.Getenv)
	var cliPackageID string
	var cliErr error
	if probe.Supported {
		cliPackageID, cliErr = analyzeAndroidPackageWithCLI(ctx, probe, absAPK)
	} else {
		cliErr = errors.New(probe.Problem)
	}
	if cliErr == nil {
		// Cross-check with the SDK analyzer when it is installed: a disagreement
		// means the artifact is not trustworthy enough to sign.
		if sdkPackageID, sdkErr := analyzeAndroidPackageWithSDK(ctx, sdkPaths, absAPK); sdkErr == nil && !strings.EqualFold(cliPackageID, sdkPackageID) {
			return "", fmt.Errorf("APK analyzers disagreed on the application ID (%s vs %s); refusing to sign", cliPackageID, sdkPackageID)
		}
		return cliPackageID, nil
	}
	sdkPackageID, sdkErr := analyzeAndroidPackageWithSDK(ctx, sdkPaths, absAPK)
	if sdkErr == nil {
		return sdkPackageID, nil
	}
	return "", fmt.Errorf("could not confirm the APK application ID: Android CLI: %v; apkanalyzer: %v", cliErr, sdkErr)
}

func analyzeAndroidPackageWithSDK(ctx context.Context, sdkPaths []string, absAPK string) (string, error) {
	analyzer, err := androidToolCandidate("apkanalyzer", sdkPaths, aknAnalyzerSubdirs)
	if err != nil {
		return "", fmt.Errorf("apkanalyzer from Android SDK command-line tools is unavailable")
	}
	return analyzeAndroidPackageWithSDKTools(ctx, analyzer, absAPK)
}

// Subdirectory patterns below SDK roots (parents of the tool binary).
var apksignerSubdirs = []string{filepath.Join("build-tools", "*")}
var aknAnalyzerSubdirs = []string{filepath.Join("cmdline-tools", "latest", "bin"), filepath.Join("cmdline-tools", "*", "bin"), filepath.Join("tools", "bin")}

// androidToolReport is one row of the doctor capability matrix.
type androidToolReport struct {
	Name       string `json:"name"`
	Role       string `json:"role"`
	Path       string `json:"path,omitempty"`
	Executable string `json:"executable,omitempty"`
	Version    string `json:"version,omitempty"`
	Available  bool   `json:"available"`
	Problem    string `json:"problem,omitempty"`
	Fix        string `json:"fix,omitempty"`
}

// androidDoctorReport is the local, read-only capability matrix printed by
// `hive service doctor android`. It never touches the network, never installs or
// updates SDK components and never logs secret material or file contents.
type androidDoctorReport struct {
	AndroidCLI   androidToolReport `json:"androidCli"`
	SDK          androidToolReport `json:"sdk"`
	Keytool      androidToolReport `json:"keytool"`
	Apksigner    androidToolReport `json:"apksigner"`
	ApkAnalyzer  androidToolReport `json:"apkanalyzer"`
	APKSim       androidToolReport `json:"apksim"`
	Capabilities map[string]bool   `json:"capabilities"`
	Missing      []string          `json:"missing"`
}

// doctorAndroidReport builds the capability matrix behind
// `hive service doctor android`. Every probe is local and read-only.
func doctorAndroidReport(ctx context.Context, getenv func(string) string) androidDoctorReport {
	sdkPaths := androidSDKPaths(getenv)
	probe := probeAndroidCLI(ctx, sdkPaths, getenv)
	report := androidDoctorReport{
		AndroidCLI:  androidToolReport{Name: "android", Role: "android-cli", Path: probe.Launcher, Version: probe.Version, Available: probe.Supported},
		SDK:         doctorAndroidSDK(sdkPaths, probe),
		Keytool:     doctorTool(ctx, sdkPaths, "keytool", nil, "key generation", []string{"-version"}),
		Apksigner:   doctorTool(ctx, sdkPaths, "apksigner", apksignerSubdirs, "apk signing", []string{"--version"}),
		ApkAnalyzer: doctorTool(ctx, sdkPaths, "apkanalyzer", aknAnalyzerSubdirs, "apk metadata", nil),
		APKSim:      doctorAndroidAPKSim(probe, getenv),
	}
	if probe.Supported && probe.Path != "" && probe.Path != probe.Launcher {
		// The launcher on PATH is not executed: Hive runs the provisioned CLI
		// binary directly so no update check or download happens.
		report.AndroidCLI.Executable = probe.Path
	}
	if probe.Problem != "" {
		report.AndroidCLI.Problem = probe.Problem
		report.AndroidCLI.Fix = "Android CLI 是可选的：缺失时使用 apkanalyzer；Hive 不会自动下载或安装启动器"
	}
	capabilities := map[string]bool{
		"diagnose":       true,
		"apkMetadata":    report.AndroidCLI.Available || report.ApkAnalyzer.Available,
		"apkMetadataCLI": report.AndroidCLI.Available,
		"createKey":      report.Keytool.Available,
		"signApk":        report.Apksigner.Available && report.Keytool.Available && (report.AndroidCLI.Available || report.ApkAnalyzer.Available),
		"verifyApk":      report.Apksigner.Available,
		"smokeApk":       report.APKSim.Available,
	}
	missing := make([]string, 0, 4)
	if !report.Keytool.Available {
		missing = append(missing, "keytool (JDK)")
	}
	if !report.Apksigner.Available {
		missing = append(missing, "apksigner (Android SDK build-tools)")
	}
	if !report.AndroidCLI.Available && !report.ApkAnalyzer.Available {
		missing = append(missing, "apkanalyzer (Android SDK cmdline-tools) or Android CLI")
	}
	if !report.SDK.Available {
		missing = append(missing, "Android SDK directory (ANDROID_HOME/ANDROID_SDK_ROOT)")
	}
	report.Capabilities = capabilities
	report.Missing = missing
	return report
}

// doctorAndroidAPKSim reports apksim availability for `hive service doctor
// android`. It never downloads the pack; it only inspects the CLI version
// directory the CLI writes when it unpacks.
func doctorAndroidAPKSim(probe androidCLIProbe, getenv func(string) string) androidToolReport {
	report := androidToolReport{Name: "apksim", Role: "run smoke"}
	apkSim := probeAndroidAPKSim(probe, getenv)
	if apkSim.Available {
		report.Available = true
		report.Path = apkSim.PackPath
		return report
	}
	report.Problem = apkSim.Problem
	report.Fix = "手动运行一次 `" + androidAPKSimEnv + "=1 android apksim -- --version` 预热组件包（Hive 不会自动下载）"
	return report
}

func doctorAndroidSDK(sdkPaths []string, probe androidCLIProbe) androidToolReport {
	report := androidToolReport{Name: "Android SDK", Role: "sdk"}
	candidates := make([]string, 0, len(sdkPaths)+1)
	if probe.SDKPath != "" {
		candidates = append(candidates, probe.SDKPath)
	}
	candidates = append(candidates, sdkPaths...)
	for _, candidate := range candidates {
		if info, err := os.Stat(candidate); err == nil && info.IsDir() {
			report.Path = candidate
			report.Available = true
			return report
		}
	}
	report.Problem = "未找到 Android SDK 目录"
	report.Fix = "把 ANDROID_HOME 或 ANDROID_SDK_ROOT 指向已安装的 Android SDK"
	return report
}

// doctorTool probes one SDK/JDK tool: PATH first, then the given SDK
// subdirectory patterns (nil means PATH only).
func doctorTool(ctx context.Context, sdkPaths []string, name string, subdirs []string, role string, versionArgs []string) androidToolReport {
	report := androidToolReport{Name: name, Role: role}
	path, err := androidToolCandidate(name, sdkPaths, subdirs)
	if err != nil {
		report.Problem = "未安装 " + name
		report.Fix = "安装提供 " + name + " 的 JDK 或 Android SDK 组件（Hive 不会自动安装）"
		return report
	}
	report.Path = path
	report.Available = true
	if len(versionArgs) > 0 {
		if out, versionErr := runReadOnlyAndroidTool(ctx, path, androidCLIVersionLimit, androidCLIProbeTimeout, versionArgs...); versionErr == nil {
			report.Version = strings.TrimSpace(out)
			if len(report.Version) > 128 {
				report.Version = report.Version[:128]
			}
		}
	}
	return report
}
