package cmd

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"runtime"
	"strings"
	"time"
)

// The optional apksim smoke run launches an already verified, signed APK as one
// process (`android apksim -- <args>`, gated by ANDROID_CLI_APKSIM=1). It only
// proves the artifact installs and starts; apksigner verification and the active
// certificate fingerprint stay the signing evidence. Every invocation reuses the
// signing environment allowlist plus that one non-secret opt-in flag.
const (
	androidAPKSimEnv          = "ANDROID_CLI_APKSIM"
	androidAPKSimTimeout      = 2 * time.Minute
	androidAPKSimOutputLimit  = 256 << 10
	androidAPKSimCleanTimeout = 30 * time.Second
	// androidSmokeDefaultSeconds is how long the app is allowed to run before
	// apksim returns 124, which counts as a pass (it started and stayed up).
	androidSmokeDefaultSeconds = 15
)

// androidSmokeOutcome classifies one smoke run.
type androidSmokeOutcome string

const (
	androidSmokePassed        androidSmokeOutcome = "passed"
	androidSmokeNotApplicable androidSmokeOutcome = "not_applicable"
	androidSmokeFailed        androidSmokeOutcome = "failed"
)

// classifyAndroidSmoke maps apksim's exit status and output to an outcome.
// 0 (app finished) and 124 (ran until --timeout) prove the APK installs and
// starts. 3 is ANR, 1 is a crash, 2 is install/start failure unless apksim says
// the APK simply has no launcher activity (libraries and service-only APKs).
func classifyAndroidSmoke(exitCode int, output string) (androidSmokeOutcome, string) {
	switch exitCode {
	case 0:
		return androidSmokePassed, ""
	case 124:
		return androidSmokePassed, ""
	case 2:
		lower := strings.ToLower(output)
		if strings.Contains(lower, "no-launcher-activity") || strings.Contains(lower, "no entry activity") {
			return androidSmokeNotApplicable, "APK 没有启动 Activity（库/仅服务/无界面应用）"
		}
		return androidSmokeFailed, "apksim 无法安装或启动该 APK"
	case 3:
		return androidSmokeFailed, "apksim 判定主线程无响应（ANR）"
	case 1:
		return androidSmokeFailed, "apksim 报告应用崩溃（未捕获异常或致命信号）"
	default:
		return androidSmokeFailed, fmt.Sprintf("apksim 以未分类状态 %d 退出", exitCode)
	}
}

// androidSmokeSupportedPlatform reports the platforms apksim (droidsim) ships
// for: macOS arm64 and Linux amd64.
func androidSmokeSupportedPlatform(goos, goarch string) bool {
	return (goos == "darwin" && goarch == "arm64") || (goos == "linux" && goarch == "amd64")
}

// runtimeGOARCH is split out so tests can exercise the platform gate.
var runtimeGOARCH = func() string { return runtime.GOARCH }

// runAndroidSmoke is the signing-time seam: it resolves the Android CLI/apksim
// probe and runs one bounded smoke pass. Tests replace it to exercise the
// publish/no-publish ordering without a real apksim pack.
var runAndroidSmoke = func(ctx context.Context, apkPath string) error {
	probe := probeAndroidCLI(ctx, androidSDKPaths(os.Getenv), os.Getenv)
	apkSim := probeAndroidAPKSim(probe, os.Getenv)
	_, err := runAndroidAPKSmoke(ctx, probe, apkSim, apkPath, androidSmokeDefaultSeconds)
	return err
}

func newAndroidSmokeInstance() (string, error) {
	random := make([]byte, 4)
	if _, err := rand.Read(random); err != nil {
		return "", fmt.Errorf("generate smoke instance name")
	}
	return "hive-smoke-" + hex.EncodeToString(random), nil
}

// androidSmokeEnvironment is the signing allowlist plus the apksim opt-in flag.
// The flag is not a secret; Hive tokens, device secrets and keystore passwords
// never reach this command.
func androidSmokeEnvironment() []string {
	env := signingCommandEnvWithSecrets(nil)
	return append(env, androidAPKSimEnv+"=1")
}

// runAndroidAPKSmoke runs one smoke pass for a signed APK and always tries to
// reset the private instance afterwards so no APK copy is left behind.
func runAndroidAPKSmoke(ctx context.Context, probe androidCLIProbe, apkSim androidAPKSimProbe, apkPath string, runtimeSeconds int) (androidSmokeOutcome, error) {
	if !androidSmokeSupportedPlatform(runtimeGOOS(), runtimeGOARCH()) {
		return androidSmokeFailed, fmt.Errorf("apksim 不支持当前平台（%s/%s），仅支持 macOS arm64 与 Linux amd64", runtimeGOOS(), runtimeGOARCH())
	}
	if !apkSim.Available || apkSim.PackPath == "" {
		reason := apkSim.Problem
		if reason == "" {
			reason = "apksim 组件包未预热"
		}
		return androidSmokeFailed, fmt.Errorf("%s；请先手动执行一次 `%s=1 android apksim -- --version`", reason, androidAPKSimEnv)
	}
	if probe.Path == "" || !probe.Supported {
		return androidSmokeFailed, fmt.Errorf("Android CLI 不可用，无法执行 apksim 冒烟")
	}
	if runtimeSeconds <= 0 {
		runtimeSeconds = 15
	}
	instance, err := newAndroidSmokeInstance()
	if err != nil {
		return androidSmokeFailed, err
	}
	defer resetAndroidSmokeInstance(probe, instance)

	commandCtx, cancel := context.WithTimeout(ctx, androidAPKSimTimeout+time.Duration(runtimeSeconds)*time.Second)
	defer cancel()
	command := exec.CommandContext(commandCtx, probe.Path, "apksim", "--",
		"--headless",
		"--timeout", fmt.Sprint(runtimeSeconds),
		"--instance", instance,
		"--audio", "null",
		"--renderer", "software",
		apkPath,
	)
	command.Env = androidSmokeEnvironment()
	var stdout, stderr limitedSigningBuffer
	stdout.limit = androidAPKSimOutputLimit
	stderr.limit = androidAPKSimOutputLimit
	command.Stdout = &stdout
	command.Stderr = &stderr
	runErr := command.Run()
	if stdout.exceeded || stderr.exceeded {
		return androidSmokeFailed, fmt.Errorf("apksim 输出超出上限，冒烟结果不可信")
	}
	output := stdout.String() + "\n" + stderr.String()
	if errors.Is(commandCtx.Err(), context.DeadlineExceeded) {
		return androidSmokeFailed, fmt.Errorf("apksim 冒烟超出总时限")
	}
	exitCode := 0
	var exitErr *exec.ExitError
	if runErr != nil {
		if !errors.As(runErr, &exitErr) {
			return androidSmokeFailed, fmt.Errorf("apksim 冒烟无法执行")
		}
		exitCode = exitErr.ExitCode()
	}
	outcome, reason := classifyAndroidSmoke(exitCode, output)
	if outcome == androidSmokeFailed {
		return outcome, fmt.Errorf("apksim 冒烟失败：%s", reason)
	}
	return outcome, nil
}

// resetAndroidSmokeInstance best-effort wipes the private instance we created.
// It never fails the signing job: the directory belongs to this run only.
func resetAndroidSmokeInstance(probe androidCLIProbe, instance string) {
	if probe.Path == "" {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), androidAPKSimCleanTimeout)
	defer cancel()
	command := exec.CommandContext(ctx, probe.Path, "apksim", "--", "reset", instance)
	command.Env = androidSmokeEnvironment()
	command.Stdout = nil
	command.Stderr = nil
	_ = command.Run()
}
