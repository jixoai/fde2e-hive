package cmd

import (
	"context"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func TestClassifyAndroidSmokeExitCodes(t *testing.T) {
	cases := []struct {
		name     string
		exitCode int
		output   string
		want     androidSmokeOutcome
		wantFail bool
	}{
		{name: "app finished", exitCode: 0, want: androidSmokePassed},
		{name: "ran to timeout", exitCode: 124, want: androidSmokePassed},
		{name: "crash", exitCode: 1, want: androidSmokeFailed, wantFail: true},
		{name: "anr", exitCode: 3, want: androidSmokeFailed, wantFail: true},
		{name: "install failure", exitCode: 2, output: "Failure [INSTALL_FAILED_TEST_ONLY]", want: androidSmokeFailed, wantFail: true},
		{name: "no launcher activity", exitCode: 2, output: "DROIDSIM-RUN no-launcher-activity pkg=org.example.lib", want: androidSmokeNotApplicable},
		{name: "no entry activity", exitCode: 2, output: "org.example.lib has no entry activity: no <activity> with action MAIN", want: androidSmokeNotApplicable},
		{name: "unknown status", exitCode: 7, want: androidSmokeFailed, wantFail: true},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			outcome, reason := classifyAndroidSmoke(tc.exitCode, tc.output)
			if outcome != tc.want {
				t.Fatalf("classifyAndroidSmoke(%d) = %q (%s), want %q", tc.exitCode, outcome, reason, tc.want)
			}
			if tc.wantFail && reason == "" {
				t.Fatalf("failed classification %q has no diagnosable reason", tc.name)
			}
		})
	}
}

func TestAndroidSmokeSupportedPlatform(t *testing.T) {
	if !androidSmokeSupportedPlatform("darwin", "arm64") || !androidSmokeSupportedPlatform("linux", "amd64") {
		t.Fatal("apksim's documented platforms must be supported")
	}
	for _, unsupported := range [][2]string{{"darwin", "amd64"}, {"linux", "arm64"}, {"windows", "amd64"}, {"freebsd", "amd64"}} {
		if androidSmokeSupportedPlatform(unsupported[0], unsupported[1]) {
			t.Fatalf("platform %s/%s reported as supported", unsupported[0], unsupported[1])
		}
	}
}

func TestProbeAndroidAPKSimRequiresProvisionedPack(t *testing.T) {
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("ANDROID_USER_HOME", "")
	probe := androidCLIProbe{Path: "/fake/android-cli", Version: "1.1.17205650", Supported: true}
	if result := probeAndroidAPKSim(probe, os.Getenv); result.Available {
		t.Fatalf("probe reported apksim available without a pack: %+v", result)
	}
	pack := filepath.Join(root, ".android", "cli", "packs", "1.1.17205650", "apksim", "bin")
	if err := os.MkdirAll(pack, 0o700); err != nil {
		t.Fatal(err)
	}
	result := probeAndroidAPKSim(probe, os.Getenv)
	if !result.Available || result.PackPath != filepath.Dir(pack) {
		t.Fatalf("provisioned pack not detected: %+v", result)
	}
	// A different CLI version must not reuse an older pack: that is exactly how
	// the launcher would be pushed into downloading.
	if other := probeAndroidAPKSim(androidCLIProbe{Version: "9.9.9", Supported: true}, os.Getenv); other.Available {
		t.Fatalf("pack for another CLI version reported available: %+v", other)
	}
	if none := probeAndroidAPKSim(androidCLIProbe{Problem: "未安装 Android CLI（android）"}, os.Getenv); none.Available {
		t.Fatalf("apksim reported available without Android CLI: %+v", none)
	}
}

// TestProbeAndroidAPKSimUsesTheSameHomeAsTheChild pins the measured behaviour:
// droidsim resolves its pack under HOME, so a pack that only exists under
// ANDROID_USER_HOME must not be accepted (doing so made droidsim unpack into a
// fresh HOME instead).
func TestProbeAndroidAPKSimUsesTheSameHomeAsTheChild(t *testing.T) {
	root := t.TempDir()
	userHome := filepath.Join(root, "android-user-home")
	pack := filepath.Join(userHome, "cli", "packs", "1.1.17205650", "apksim", "bin")
	if err := os.MkdirAll(pack, 0o700); err != nil {
		t.Fatal(err)
	}
	t.Setenv("ANDROID_USER_HOME", userHome)
	t.Setenv("HOME", filepath.Join(root, "fresh-home"))
	if result := probeAndroidAPKSim(androidCLIProbe{Version: "1.1.17205650", Supported: true}, os.Getenv); result.Available {
		t.Fatalf("pack under ANDROID_USER_HOME only was accepted: %+v", result)
	}
	homePack := filepath.Join(root, "fresh-home", ".android", "cli", "packs", "1.1.17205650", "apksim", "bin")
	if err := os.MkdirAll(homePack, 0o700); err != nil {
		t.Fatal(err)
	}
	result := probeAndroidAPKSim(androidCLIProbe{Version: "1.1.17205650", Supported: true}, os.Getenv)
	if !result.Available || result.PackPath != filepath.Dir(homePack) {
		t.Fatalf("HOME pack not detected: %+v", result)
	}
}

// writeFakeAPKSimCLI provisions a fake Android CLI whose apksim subcommand emits
// a fixed exit code, records argv and the environment it received, and refuses
// to run when ANDROID_CLI_APKSIM is not exactly "1".
func writeFakeAPKSimCLI(t *testing.T, home, toolDir, body string) (argsFile, envFile string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Join(home, ".android", "cli", "bundles", "test-bundle"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".android", "cli", "packs", "1.1.17205650", "apksim", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(home, ".android", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	argsFile = filepath.Join(toolDir, "apksim.argv")
	envFile = filepath.Join(toolDir, "apksim.env")
	writeSigningTool(t, filepath.Join(home, ".android", "bin"), "android-cli", `
case "$1" in
  --version) printf '1.1.17205650\n'; exit 0 ;;
  info) printf 'sdk: /tmp/fake-sdk\nversion: 1.1.17205650\n'; exit 0 ;;
  apksim)
    [ "$ANDROID_CLI_APKSIM" = "1" ] || { echo 'apksim gate not set' >&2; exit 66; }
    env | sort > '`+envFile+`'
    printf '%s\n' "$*" >> '`+argsFile+`'
`+body+` ;;
  *) exit 67 ;;
esac
`)
	writeSigningTool(t, toolDir, "android", `
exit 99
`)
	return argsFile, envFile
}

func TestRunAndroidAPKSmokeClassifiesRealToolExit(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "signed.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFakeAPKSimCLI(t, root, toolDir, `    if [ "$1" = "apksim" ] && [ "$2" = "--" ] && [ "$3" = reset ]; then exit 0; fi
    exit 124`)
	androidFakeToolEnv(t, root, toolDir)
	probe := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	if !probe.Supported {
		t.Fatalf("fake CLI not accepted: %s", probe.Problem)
	}
	apkSim := probeAndroidAPKSim(probe, os.Getenv)
	if !apkSim.Available {
		t.Fatalf("fake pack not detected: %s", apkSim.Problem)
	}
	outcome, err := runAndroidAPKSmoke(context.Background(), probe, apkSim, apkPath, 5)
	if err != nil || outcome != androidSmokePassed {
		t.Fatalf("timeout run = %q, %v; want passed", outcome, err)
	}
}

func TestRunAndroidAPKSmokeFailsOnCrashAndCleansInstance(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "signed.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	resetMarker := filepath.Join(toolDir, "reset-called")
	writeFakeAPKSimCLI(t, root, toolDir, `    if [ "$1" = "apksim" ] && [ "$2" = "--" ] && [ "$3" = reset ]; then printf 'reset %s\n' "$4" >> '`+resetMarker+`'; exit 0; fi
    echo 'FATAL EXCEPTION: main' >&2
    exit 1`)
	androidFakeToolEnv(t, root, toolDir)
	probe := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	apkSim := probeAndroidAPKSim(probe, os.Getenv)
	outcome, err := runAndroidAPKSmoke(context.Background(), probe, apkSim, apkPath, 5)
	if err == nil || outcome != androidSmokeFailed {
		t.Fatalf("crash run = %q, %v; want failed with error", outcome, err)
	}
	reset, readErr := os.ReadFile(resetMarker)
	if readErr != nil || !strings.HasPrefix(string(reset), "reset hive-smoke-") {
		t.Fatalf("smoke instance was not reset: %q, %v", reset, readErr)
	}
}

func TestRunAndroidAPKSmokeNotApplicableWithoutLauncher(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "lib.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	writeFakeAPKSimCLI(t, root, toolDir, `    if [ "$1" = "apksim" ] && [ "$2" = "--" ] && [ "$3" = reset ]; then exit 0; fi
    echo 'DROIDSIM-RUN no-launcher-activity pkg=org.example.lib' >&2
    exit 2`)
	androidFakeToolEnv(t, root, toolDir)
	probe := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	outcome, err := runAndroidAPKSmoke(context.Background(), probe, probeAndroidAPKSim(probe, os.Getenv), apkPath, 5)
	if err != nil || outcome != androidSmokeNotApplicable {
		t.Fatalf("no-launcher run = %q, %v; want not_applicable", outcome, err)
	}
}

func TestRunAndroidAPKSmokeRejectsMissingPackWithoutRunning(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	argsFile, _ := writeFakeAPKSimCLI(t, root, toolDir, `    exit 124`)
	if err := os.RemoveAll(filepath.Join(root, ".android", "cli", "packs")); err != nil {
		t.Fatal(err)
	}
	androidFakeToolEnv(t, root, toolDir)
	probe := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	apkSim := probeAndroidAPKSim(probe, os.Getenv)
	if apkSim.Available {
		t.Fatal("missing pack reported available")
	}
	_, err := runAndroidAPKSmoke(context.Background(), probe, apkSim, filepath.Join(root, "signed.apk"), 5)
	if err == nil || !strings.Contains(err.Error(), "apksim") {
		t.Fatalf("missing pack run = %v, want an actionable error", err)
	}
	if _, statErr := os.Stat(argsFile); statErr == nil {
		t.Fatal("apksim was executed although the pack is missing (would trigger a download)")
	}
}

func TestAndroidSmokeSendsNoSecretsAndSetsOptInFlag(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "signed.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	argsFile, envFile := writeFakeAPKSimCLI(t, root, toolDir, `    if [ "$1" = "apksim" ] && [ "$2" = "--" ] && [ "$3" = reset ]; then exit 0; fi
    exit 124`)
	androidFakeToolEnv(t, root, toolDir)
	t.Setenv("HIVE_TOKEN", "hive-token-secret")
	t.Setenv("HIVE_DEVICE_SECRET", "device-secret-value")
	t.Setenv(androidPasswordEnv, "keystore-password-value")
	probe := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	if _, err := runAndroidAPKSmoke(context.Background(), probe, probeAndroidAPKSim(probe, os.Getenv), apkPath, 5); err != nil {
		t.Fatalf("smoke run: %v", err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	envData, err := os.ReadFile(envFile)
	if err != nil {
		t.Fatal(err)
	}
	argv := string(args)
	if !strings.Contains(argv, "--headless") || !strings.Contains(argv, "--audio null") || !strings.Contains(argv, "--instance hive-smoke-") {
		t.Fatalf("apksim argv = %q, want a bounded headless run on a private instance", argv)
	}
	if !strings.Contains(argv, apkPath) {
		t.Fatalf("apksim argv = %q, want the verified artifact path", argv)
	}
	env := string(envData)
	if !strings.Contains(env, "ANDROID_CLI_APKSIM=1") {
		t.Fatalf("apksim environment missing the opt-in flag: %s", env)
	}
	for _, secret := range []string{"hive-token-secret", "device-secret-value", "keystore-password-value", "HIVE_TOKEN=", "HIVE_DEVICE_SECRET="} {
		if strings.Contains(argv, secret) || strings.Contains(env, secret) {
			t.Fatalf("secret %q leaked into the apksim smoke run", secret)
		}
	}
}

func TestDoctorAndroidReportsAPKSimAvailability(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeFakeAPKSimCLI(t, root, toolDir, `    exit 124`)
	androidFakeToolEnv(t, root, toolDir)
	report := doctorAndroidReport(context.Background(), os.Getenv)
	if !report.APKSim.Available || report.APKSim.Role != "run smoke" {
		t.Fatalf("apksim report = %+v", report.APKSim)
	}
	if !report.Capabilities["smokeApk"] {
		t.Fatalf("smokeApk capability = false in %+v", report.Capabilities)
	}
	if err := os.RemoveAll(filepath.Join(root, ".android", "cli", "packs")); err != nil {
		t.Fatal(err)
	}
	report = doctorAndroidReport(context.Background(), os.Getenv)
	if report.APKSim.Available || report.Capabilities["smokeApk"] {
		t.Fatalf("unprovisioned apksim reported available: %+v", report.APKSim)
	}
	if !strings.Contains(report.APKSim.Problem, "未预热") || !strings.Contains(report.APKSim.Fix, "ANDROID_CLI_APKSIM=1") {
		t.Fatalf("unprovisioned apksim needs a manual warm-up hint: %+v", report.APKSim)
	}
	if !report.Capabilities["apkMetadata"] {
		t.Fatalf("missing smoke support must not disable the metadata path: %+v", report.Capabilities)
	}
}

func TestSignAndroidArtifactSmokeRunsBeforePublish(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	wantFingerprint := strings.Repeat("a", 64)
	writeSigningTool(t, toolDir, "apksigner", `
if [ "$1" = sign ]; then
  shift
  output=''; input=''
  while [ "$#" -gt 0 ]; do
    if [ "$1" = '--out' ]; then shift; output="$1"; else input="$1"; fi
    shift
  done
  [ -n "$output" ] && [ -f "$input" ] || exit 31
  cp "$input" "$output"
  exit 0
fi
if [ "$1" = verify ]; then
  printf 'Signer (minSdkVersion=24, maxSdkVersion=2147483647) certificate SHA-256 digest: `+wantFingerprint+`\n'
  exit 0
fi
exit 33
`)
	androidFakeToolEnv(t, root, toolDir)
	keystore := filepath.Join(root, "android-signing.p12")
	passwordPath := filepath.Join(root, "android-signing.password")
	writePrivateTestFile(t, keystore, []byte("keystore"))
	writePrivateTestFile(t, passwordPath, []byte("a-local-signing-password-for-tests"))
	input := filepath.Join(root, "input.apk")
	if err := os.WriteFile(input, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := androidSigningBundle{KeystorePath: keystore, PasswordPath: passwordPath, Alias: "release", ExpectedFingerprint: wantFingerprint, SmokeAPK: true}

	// A failing smoke run must keep the artifact off the target path.
	previous := runAndroidSmoke
	t.Cleanup(func() { runAndroidSmoke = previous })
	smokeInputs := 0
	runAndroidSmoke = func(_ context.Context, apkPath string) error {
		smokeInputs++
		if _, err := os.Stat(apkPath); err != nil {
			t.Errorf("smoke ran without a staged artifact: %v", err)
		}
		return fmt.Errorf("apksim 冒烟失败：应用崩溃")
	}
	failedOutput := filepath.Join(root, "signed-failed.apk")
	if err := signAndroidArtifact(context.Background(), input, failedOutput, bundle); err == nil {
		t.Fatal("signAndroidArtifact published an artifact whose smoke run failed")
	}
	if smokeInputs != 1 {
		t.Fatalf("smoke ran %d times, want exactly once", smokeInputs)
	}
	if _, err := os.Stat(failedOutput); !os.IsNotExist(err) {
		t.Fatalf("failed smoke left a published artifact, stat error=%v", err)
	}

	// A passing smoke run publishes as before.
	runAndroidSmoke = func(context.Context, string) error { return nil }
	signedOutput := filepath.Join(root, "signed.apk")
	if err := signAndroidArtifact(context.Background(), input, signedOutput, bundle); err != nil {
		t.Fatalf("signAndroidArtifact with passing smoke: %v", err)
	}
	if _, err := os.Stat(signedOutput); err != nil {
		t.Fatalf("passing smoke did not publish the artifact: %v", err)
	}

	// Smoke is off by default: no seam invocation at all.
	runAndroidSmoke = func(context.Context, string) error {
		t.Fatal("smoke ran although the service did not enable it")
		return nil
	}
	bundle.SmokeAPK = false
	unconfigured := filepath.Join(root, "signed-no-smoke.apk")
	if err := signAndroidArtifact(context.Background(), input, unconfigured, bundle); err != nil {
		t.Fatalf("signAndroidArtifact without smoke: %v", err)
	}
}

func TestRunAndroidAPKSmokeRejectsUnsupportedPlatform(t *testing.T) {
	previousGOOS, previousGOARCH := runtimeGOOS, runtimeGOARCH
	t.Cleanup(func() { runtimeGOOS, runtimeGOARCH = previousGOOS, previousGOARCH })
	runtimeGOOS = func() string { return "windows" }
	runtimeGOARCH = func() string { return "amd64" }
	_, err := runAndroidAPKSmoke(context.Background(), androidCLIProbe{Path: "/x", Supported: true}, androidAPKSimProbe{Available: true, PackPath: "/p"}, "/tmp/a.apk", 5)
	if err == nil || !strings.Contains(err.Error(), "不支持当前平台") {
		t.Fatalf("unsupported platform = %v, want an explicit platform error", err)
	}
}

func TestServiceAddSmokeAPKFlagValidatesPresetAndPack(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	androidFakeToolEnv(t, root, toolDir)
	app := testApp(t, newNotFoundServer(t))
	code, _, stderr := runCLI(t, app, "", "service", "add", "apk", "--preset", "command", "--smoke-apksim",
		"--allow-device", serviceDeviceFixture, "node", "server.js")
	if code == 0 || !strings.Contains(stderr, "--smoke-apksim 只适用于 android-sign 预设") {
		t.Fatalf("command preset with --smoke-apksim exit=%d stderr=%s", code, stderr)
	}
	code, _, stderr = runCLI(t, app, "", "service", "add", "apk", "--preset", "android-sign", "--smoke-apksim",
		"--key-id", serviceKeyFixture, "--package-id", "org.example.app", "--allow-device", serviceDeviceFixture)
	if code == 0 || !strings.Contains(stderr, "apksim") {
		t.Fatalf("android-sign with --smoke-apksim and no pack exit=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(stderr, "ANDROID_CLI_APKSIM=1") {
		t.Fatalf("missing pack error must give the manual warm-up command: %s", stderr)
	}
}
