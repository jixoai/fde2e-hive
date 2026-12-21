package cmd

import (
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// androidFixtureRoot points at the golden fixtures captured from a real
// Android CLI (version 1.1.17205650). The adapter's decode contract is pinned
// against these files.
const androidFixtureRoot = "testdata/android-cli-signing-tooling"

func readAndroidFixture(t *testing.T, name string) string {
	t.Helper()
	data, err := os.ReadFile(filepath.Join(androidFixtureRoot, name))
	if err != nil {
		t.Fatalf("read Android fixture %s: %v", name, err)
	}
	return string(data)
}

// androidFakeToolEnv restricts PATH to the fake tool directory, sets HOME to a
// dedicated root (where a provisioned ~/.android/bin/android-cli can live) and
// clears host SDK discovery so tests exercise only the scripts they write.
func androidFakeToolEnv(t *testing.T, root, toolDir string) {
	t.Helper()
	t.Setenv("HOME", root)
	t.Setenv("ANDROID_USER_HOME", "")
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+"/usr/bin:/bin")
}

// androidIsolatedToolEnv builds a PATH that contains only the fake tool
// directory plus symlinks to the POSIX utilities the fake scripts use.
func androidIsolatedToolEnv(t *testing.T, root, toolDir string) {
	t.Helper()
	t.Setenv("HOME", root)
	t.Setenv("ANDROID_USER_HOME", "")
	t.Setenv("ANDROID_HOME", "")
	t.Setenv("ANDROID_SDK_ROOT", "")
	binDir := filepath.Join(root, "bin")
	if err := os.Mkdir(binDir, 0o700); err != nil {
		t.Fatal(err)
	}
	for _, name := range []string{"env", "sort", "cat"} {
		source, err := exec.LookPath(name)
		if err != nil {
			t.Fatalf("lookup %s: %v", name, err)
		}
		if err := os.Symlink(source, filepath.Join(binDir, name)); err != nil {
			t.Fatal(err)
		}
	}
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+binDir)
}

func TestAndroidAnalyzeGoldenFixtureDecodes(t *testing.T) {
	absAPK := "/tmp/hive-apk-probe/base.apk"
	fixture := strings.ReplaceAll(readAndroidFixture(t, "android-analyze-basic.json"), "<APK>", absAPK)
	packageID, err := parseAndroidAnalyzeJSON(absAPK, []byte(fixture))
	if err != nil {
		t.Fatalf("parse golden Android analyze fixture: %v", err)
	}
	if packageID != "org.example.hivetest" {
		t.Fatalf("package ID = %q, want org.example.hivetest", packageID)
	}
}

func TestAndroidAnalyzeVersionAndInfoFixturesMatchProbes(t *testing.T) {
	version := strings.TrimSpace(readAndroidFixture(t, "android-version.txt"))
	if !validAndroidCLIVersion(version) {
		t.Fatalf("golden android version %q was rejected by the probe", version)
	}
	info := readAndroidFixture(t, "android-info.txt")
	sdkPath := ""
	for _, line := range strings.Split(info, "\n") {
		key, value, found := strings.Cut(strings.TrimSpace(line), ":")
		if found && strings.TrimSpace(key) == "sdk" {
			sdkPath = strings.TrimSpace(value)
		}
	}
	if sdkPath == "" {
		t.Fatal("golden android info fixture has no sdk field")
	}
}

func TestParseAndroidAnalyzeJSONFailsClosedOnUnexpectedInput(t *testing.T) {
	absAPK := "/tmp/hive-apk-probe/base.apk"
	cases := []struct {
		name    string
		payload string
	}{
		{name: "empty", payload: ""},
		{name: "not json", payload: "error: File not found at /tmp/nope.apk"},
		{name: "not an object", payload: `[]`},
		{name: "no results", payload: `{"results":[]}`},
		{name: "two results", payload: `{"results":[{"artifactPath":"` + absAPK + `","basic":{"appInfo":{"packageName":"org.example.a","versionCode":"1"}}},{"artifactPath":"` + absAPK + `","basic":{"appInfo":{"packageName":"org.example.a","versionCode":"1"}}}]}`},
		{name: "unknown top-level field", payload: `{"results":[{"artifactPath":"` + absAPK + `","basic":{"appInfo":{"packageName":"org.example.a","versionCode":"1"}}}],"warnings":[]}`},
		{name: "unknown nested field", payload: `{"results":[{"artifactPath":"` + absAPK + `","basic":{"appInfo":{"packageName":"org.example.a","versionCode":"1","debuggable":true}}}]}`},
		{name: "missing appInfo", payload: `{"results":[{"artifactPath":"` + absAPK + `","basic":{}}]}`},
		{name: "missing basic", payload: `{"results":[{"artifactPath":"` + absAPK + `"}]}`},
		{name: "missing artifactPath", payload: `{"results":[{"basic":{"appInfo":{"packageName":"org.example.a"}}}]}`},
		{name: "another artifact", payload: `{"results":[{"artifactPath":"/tmp/other.apk","basic":{"appInfo":{"packageName":"org.example.a"}}}]}`},
		{name: "invalid package id", payload: `{"results":[{"artifactPath":"` + absAPK + `","basic":{"appInfo":{"packageName":"nodots"}}}]}`},
		{name: "empty package id", payload: `{"results":[{"artifactPath":"` + absAPK + `","basic":{"appInfo":{"packageName":""}}}]}`},
		{name: "trailing json", payload: `{"results":[{"artifactPath":"` + absAPK + `","basic":{"appInfo":{"packageName":"org.example.a"}}}]}{"results":[]}`},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			if packageID, err := parseAndroidAnalyzeJSON(absAPK, []byte(tc.payload)); err == nil {
				t.Fatalf("parseAndroidAnalyzeJSON accepted unexpected input %q as %q", tc.payload, packageID)
			}
		})
	}
}

// writeAndroidAnalyzeTool writes a fake `android` script that reports the golden
// version/info contract and serves the given analyze JSON on stdout. The script
// records its argv and the environment names it saw so tests can assert that
// no secret reaches it.
// writeAndroidAnalyzeTool provisions a fake Android CLI bundle under
// <home>/.android/bin/android-cli (the path the real launcher unpacks to) and
// installs a launcher stub on PATH that fails the test if it is ever executed:
// Hive must run the provisioned binary directly, never the self-updating
// launcher.
func writeAndroidAnalyzeTool(t *testing.T, home, toolDir, analyzePayload string) string {
	t.Helper()
	bundleDir := filepath.Join(home, ".android", "bin")
	if err := os.MkdirAll(bundleDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// The CLI state directory the real CLI creates when it unpacks its embedded
	// installation; without it Hive refuses to run the CLI.
	if err := os.MkdirAll(filepath.Join(home, ".android", "cli", "bundles", "test-bundle"), 0o700); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(toolDir, "android.argv")
	envFile := filepath.Join(toolDir, "android.env")
	writeSigningTool(t, bundleDir, "android-cli", `
printf '%s\n' "$*" >> '`+argsFile+`'
env | sort > '`+envFile+`'
case "$1" in
  --version) printf '%s\n' '1.1.17205650'; exit 0 ;;
  info) printf 'sdk: /tmp/fake-sdk\nversion: 1.1.17205650\nlauncher_version: 0.7.15232955\n'; exit 0 ;;
  analyze)
    shift
    if [ "$1" != '--analysis=basic' ] || [ "$2" != '--format=json' ]; then exit 64; fi
    cat '`+analyzePayload+`'
    exit 0 ;;
  *)
    echo "unexpected android invocation: $*" >&2
    exit 65 ;;
esac
`)
	writeSigningTool(t, toolDir, "android", `
printf 'launcher called\n' >> '`+filepath.Join(toolDir, "android-launcher-called")+`'
exit 99
`)
	return argsFile
}

func assertAndroidLauncherWasNotCalled(t *testing.T, toolDir string) {
	t.Helper()
	if _, err := os.Stat(filepath.Join(toolDir, "android-launcher-called")); err == nil {
		t.Fatal("Hive executed the self-updating android launcher instead of the provisioned CLI binary")
	}
}

func writeApkanalyzerTool(t *testing.T, toolDir, packageID string) string {
	t.Helper()
	argsFile := filepath.Join(toolDir, "apkanalyzer.argv")
	writeSigningTool(t, toolDir, "apkanalyzer", `
printf '%s\n' "$*" >> '`+argsFile+`'
if [ "$1" = manifest ] && [ "$2" = application-id ]; then
  printf '%s\n' '`+packageID+`'
  exit 0
fi
exit 1
`)
	return argsFile
}

func writeAnalyzePayload(t *testing.T, dir, artifactPath, packageID string) string {
	t.Helper()
	payload := strings.ReplaceAll(readAndroidFixture(t, "android-analyze-basic.json"), "<APK>", artifactPath)
	payload = strings.Replace(payload, "org.example.hivetest", packageID, 1)
	path := filepath.Join(dir, "analyze.json")
	if err := os.WriteFile(path, []byte(payload), 0o600); err != nil {
		t.Fatal(err)
	}
	return path
}

func TestInspectAndroidPackageIDPrefersAndroidCLI(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "app.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload := writeAnalyzePayload(t, root, apkPath, "org.example.hivetest")
	androidArgs := writeAndroidAnalyzeTool(t, root, toolDir, payload)
	analyzerArgs := writeApkanalyzerTool(t, toolDir, "org.example.hivetest")
	androidFakeToolEnv(t, root, toolDir)
	packageID, err := inspectAndroidPackageID(context.Background(), apkPath)
	if err != nil {
		t.Fatalf("inspectAndroidPackageID: %v", err)
	}
	if packageID != "org.example.hivetest" {
		t.Fatalf("package ID = %q, want org.example.hivetest", packageID)
	}
	androidArgv, err := os.ReadFile(androidArgs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(androidArgv), "--analysis=basic --format=json "+apkPath) {
		t.Fatalf("android analyze argv = %q, want --analysis=basic --format=json <apk>", androidArgv)
	}
	analyzerArgv, err := os.ReadFile(analyzerArgs)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(analyzerArgv), "manifest application-id "+apkPath) {
		t.Fatalf("apkanalyzer argv = %q, want manifest application-id <apk>", analyzerArgv)
	}
}

func TestInspectAndroidPackageIDFallsBackToApkanalyzerWhenCLIUnsupported(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "app.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	// The Android CLI rejects the analyze shape (unknown field); the adapter
	// must fall back and still confirm the package via apkanalyzer.
	payload := filepath.Join(root, "bad-analyze.json")
	if err := os.WriteFile(payload, []byte(`{"results":[{"artifactPath":"`+apkPath+`","basic":{"appInfo":{"packageName":"org.example.fallback"}},"extra":true}]}`), 0o600); err != nil {
		t.Fatal(err)
	}
	writeAndroidAnalyzeTool(t, root, toolDir, payload)
	analyzerArgs := writeApkanalyzerTool(t, toolDir, "org.example.fallback")
	androidFakeToolEnv(t, root, toolDir)
	packageID, err := inspectAndroidPackageID(context.Background(), apkPath)
	if err != nil {
		t.Fatalf("inspectAndroidPackageID fallback: %v", err)
	}
	if packageID != "org.example.fallback" {
		t.Fatalf("package ID = %q, want org.example.fallback", packageID)
	}
	if _, err := os.Stat(analyzerArgs); err != nil {
		t.Fatalf("apkanalyzer fallback was not invoked: %v", err)
	}
}

func TestInspectAndroidPackageIDFailsClosedWhenAnalyzersDisagree(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "app.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload := writeAnalyzePayload(t, root, apkPath, "org.example.hivetest")
	writeAndroidAnalyzeTool(t, root, toolDir, payload)
	writeApkanalyzerTool(t, toolDir, "org.example.someother")
	androidFakeToolEnv(t, root, toolDir)
	if _, err := inspectAndroidPackageID(context.Background(), apkPath); err == nil {
		t.Fatal("inspectAndroidPackageID accepted conflicting analyzer results")
	}
}

func TestInspectAndroidPackageIDFailsClosedWhenNoAnalyzerAvailable(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o701); err != nil { // empty, no tools
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "app.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	androidFakeToolEnv(t, root, toolDir)
	if _, err := inspectAndroidPackageID(context.Background(), apkPath); err == nil {
		t.Fatal("inspectAndroidPackageID succeeded without any analyzer")
	}
}

func TestInspectAndroidPackageIDRejectsOversizedAndroidCLIOutput(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "app.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Oversized stdout must be rejected by the bounded buffer, not parsed.
	huge := filepath.Join(root, "huge.json")
	if err := os.WriteFile(huge, []byte(strings.Repeat("A", 2<<20)), 0o600); err != nil {
		t.Fatal(err)
	}
	writeAndroidAnalyzeTool(t, root, toolDir, huge)
	writeApkanalyzerTool(t, toolDir, "org.example.hivetest")
	androidFakeToolEnv(t, root, toolDir)
	packageID, err := inspectAndroidPackageID(context.Background(), apkPath)
	if err != nil {
		t.Fatalf("oversized CLI output must fall back, got error %v", err)
	}
	if packageID != "org.example.hivetest" {
		t.Fatalf("fallback package ID = %q, want org.example.hivetest", packageID)
	}
}

func TestInspectAndroidPackageIDHandlesPathWithSpaces(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkDir := filepath.Join(root, "dir with space")
	if err := os.Mkdir(apkDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(apkDir, "app copy.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload := writeAnalyzePayload(t, root, apkPath, "org.example.spaces")
	writeAndroidAnalyzeTool(t, root, toolDir, payload)
	writeApkanalyzerTool(t, toolDir, "org.example.spaces")
	androidFakeToolEnv(t, root, toolDir)
	packageID, err := inspectAndroidPackageID(context.Background(), apkPath)
	if err != nil {
		t.Fatalf("inspectAndroidPackageID with space path: %v", err)
	}
	if packageID != "org.example.spaces" {
		t.Fatalf("package ID = %q, want org.example.spaces", packageID)
	}
}

func TestAndroidCLIToolsReceiveNoSecrets(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "app.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload := writeAnalyzePayload(t, root, apkPath, "org.example.hivetest")
	androidArgs := writeAndroidAnalyzeTool(t, root, toolDir, payload)
	writeApkanalyzerTool(t, toolDir, "org.example.hivetest")
	androidFakeToolEnv(t, root, toolDir)
	t.Setenv("HIVE_TOKEN", "hive-token-secret")
	t.Setenv("HIVE_DEVICE_SECRET", "device-secret-value")
	t.Setenv("HIVE_ANDROID_SIGNING_PASSWORD", "keystore-password-value")
	if _, err := inspectAndroidPackageID(context.Background(), apkPath); err != nil {
		t.Fatalf("inspectAndroidPackageID: %v", err)
	}
	args, err := os.ReadFile(androidArgs)
	if err != nil {
		t.Fatal(err)
	}
	envData, err := os.ReadFile(filepath.Join(toolDir, "android.env"))
	if err != nil {
		t.Fatal(err)
	}
	for _, secret := range []string{"hive-token-secret", "device-secret-value", "keystore-password-value", "HIVE_TOKEN", "HIVE_DEVICE_SECRET", "HIVE_ANDROID_SIGNING_PASSWORD"} {
		if strings.Contains(string(args), secret) {
			t.Fatalf("secret %q leaked into Android CLI argv: %s", secret, args)
		}
		if strings.Contains(string(envData), secret) {
			t.Fatalf("secret %q leaked into Android CLI environment", secret)
		}
	}
	if !strings.Contains(string(envData), "PATH=") {
		t.Fatal("Android CLI did not receive the allowlisted PATH")
	}
}

func TestSignAndroidArtifactRejectsWrongPackageBeforeApksigner(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "input.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(root, "signed.apk")
	payload := writeAnalyzePayload(t, root, apkPath, "org.example.other")
	writeAndroidAnalyzeTool(t, root, toolDir, payload)
	writeApkanalyzerTool(t, toolDir, "org.example.other")
	// apksigner must never be reached; if it is, the test fails via this marker.
	marker := filepath.Join(root, "apksigner-was-called")
	writeSigningTool(t, toolDir, "apksigner", `
printf 'called\n' > '`+marker+`'
exit 90
`)
	androidFakeToolEnv(t, root, toolDir)
	keystore := filepath.Join(root, "android-signing.p12")
	passwordPath := filepath.Join(root, "android-signing.password")
	writePrivateTestFile(t, keystore, []byte("keystore"))
	writePrivateTestFile(t, passwordPath, []byte("a-local-signing-password-for-tests"))
	bundle := androidSigningBundle{KeystorePath: keystore, PasswordPath: passwordPath, Alias: "release", ExpectedFingerprint: strings.Repeat("a", 64), ExpectedPackageID: "org.example.hivetest"}
	if err := signAndroidArtifact(context.Background(), apkPath, outputPath, bundle); err == nil {
		t.Fatal("signAndroidArtifact signed an APK whose application ID did not match")
	}
	if _, err := os.Stat(marker); err == nil {
		t.Fatal("apksigner was invoked after the package guard rejected the input")
	}
	if _, err := os.Stat(outputPath); err == nil {
		t.Fatal("rejected input produced a signed output")
	}
}

func TestSignAndroidArtifactAcceptsMatchingPackageThroughAndroidCLI(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	apkPath := filepath.Join(root, "input.apk")
	if err := os.WriteFile(apkPath, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	payload := writeAnalyzePayload(t, root, apkPath, "org.example.hivetest")
	writeAndroidAnalyzeTool(t, root, toolDir, payload)
	writeApkanalyzerTool(t, toolDir, "org.example.hivetest")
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
  exit $?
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
	outputPath := filepath.Join(root, "signed.apk")
	bundle := androidSigningBundle{KeystorePath: keystore, PasswordPath: passwordPath, Alias: "release", ExpectedFingerprint: wantFingerprint, ExpectedPackageID: "org.example.hivetest"}
	if err := signAndroidArtifact(context.Background(), apkPath, outputPath, bundle); err != nil {
		t.Fatalf("signAndroidArtifact with matching package: %v", err)
	}
	if _, err := os.Stat(outputPath); err != nil {
		t.Fatalf("signed output missing: %v", err)
	}
}

func TestDoctorAndroidReportsFullToolchainAndNeverInstalls(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	sdkDir := filepath.Join(root, "sdk")
	if err := os.MkdirAll(filepath.Join(sdkDir, "build-tools", "35.0.1"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(sdkDir, "cmdline-tools", "latest", "bin"), 0o700); err != nil {
		t.Fatal(err)
	}
	installMarker := filepath.Join(root, "install-was-called")
	writeSigningTool(t, filepath.Join(sdkDir, "build-tools", "35.0.1"), "apksigner", `printf '0.9\n'`)
	writeSigningTool(t, filepath.Join(sdkDir, "cmdline-tools", "latest", "bin"), "apkanalyzer", `exit 0`)
	writeAndroidAnalyzeTool(t, root, toolDir, "/dev/null")
	writeSigningTool(t, toolDir, "keytool", `printf 'keytool 21.0.8\n'`)
	androidFakeToolEnv(t, root, toolDir)
	t.Setenv("ANDROID_HOME", sdkDir)
	report := doctorAndroidReport(context.Background(), os.Getenv)
	if !report.AndroidCLI.Available || report.AndroidCLI.Version != "1.1.17205650" {
		t.Fatalf("Android CLI report = %+v", report.AndroidCLI)
	}
	if report.AndroidCLI.Executable != filepath.Join(root, ".android", "bin", "android-cli") {
		t.Fatalf("Android CLI executable = %q, want the provisioned bundle", report.AndroidCLI.Executable)
	}
	if !report.SDK.Available || report.SDK.Path != sdkDir {
		t.Fatalf("SDK report = %+v", report.SDK)
	}
	if !report.Keytool.Available || !report.Apksigner.Available || !report.ApkAnalyzer.Available {
		t.Fatalf("tool reports = keytool=%+v apksigner=%+v apkanalyzer=%+v", report.Keytool, report.Apksigner, report.ApkAnalyzer)
	}
	for _, capability := range []string{"diagnose", "apkMetadata", "apkMetadataCLI", "createKey", "signApk", "verifyApk"} {
		if !report.Capabilities[capability] {
			t.Fatalf("capability %q = false in %+v", capability, report.Capabilities)
		}
	}
	if len(report.Missing) != 0 {
		t.Fatalf("missing = %v, want none", report.Missing)
	}
	if _, err := os.Stat(installMarker); err == nil {
		t.Fatal("doctor invoked an android install/login subcommand")
	}
	assertAndroidLauncherWasNotCalled(t, toolDir)
}

func TestDoctorAndroidReportsUnprovisionedLauncherWithoutInvokingIt(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	// Only the self-updating launcher is on PATH; no ~/.android bundle exists.
	writeSigningTool(t, toolDir, "android", `
printf 'launcher called\n' >> '`+filepath.Join(toolDir, "android-launcher-called")+`'
exit 99
`)
	androidFakeToolEnv(t, root, toolDir)
	report := doctorAndroidReport(context.Background(), func(string) string { return "" })
	if report.AndroidCLI.Available {
		t.Fatalf("unprovisioned launcher reported as available: %+v", report.AndroidCLI)
	}
	if !strings.Contains(report.AndroidCLI.Problem, "尚未初始化") {
		t.Fatalf("Android CLI problem = %q, want an unprovisioned launcher explanation", report.AndroidCLI.Problem)
	}
	assertAndroidLauncherWasNotCalled(t, toolDir)
}
func TestDoctorAndroidReportsMissingToolsWithoutInstalling(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	androidIsolatedToolEnv(t, root, toolDir)
	report := doctorAndroidReport(context.Background(), func(string) string { return "" })
	if report.AndroidCLI.Available || report.Apksigner.Available || report.ApkAnalyzer.Available || report.Keytool.Available {
		t.Fatalf("empty PATH reported tools as available: %+v", report)
	}
	if report.Capabilities["signApk"] || report.Capabilities["apkMetadata"] {
		t.Fatalf("capabilities with no tools = %+v", report.Capabilities)
	}
	if len(report.Missing) != 4 {
		t.Fatalf("missing = %v, want four missing components", report.Missing)
	}
	for _, tool := range []androidToolReport{report.AndroidCLI, report.Keytool, report.Apksigner, report.ApkAnalyzer} {
		if tool.Problem == "" {
			t.Fatalf("missing tool %s has no problem explanation", tool.Name)
		}
	}
	if report.AndroidCLI.Fix == "" {
		t.Fatal("Android CLI missing entry offers no local next step")
	}
}

func TestServiceDoctorAndroidCommandPrintsHumanAndJSON(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeAndroidAnalyzeTool(t, root, toolDir, "/dev/null")
	writeSigningTool(t, toolDir, "keytool", `printf 'keytool 21.0.8\n'`)
	androidFakeToolEnv(t, root, toolDir)
	app := testApp(t, newNotFoundServer(t))
	code, stdout, stderr := runCLI(t, app, "", "service", "doctor", "android")
	if code != 0 {
		t.Fatalf("doctor android exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	for _, want := range []string{"android", "keytool", "apksigner", "apkanalyzer", "diagnose", "signApk"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("doctor android output missing %q: %s", want, stdout)
		}
	}
	code, stdout, stderr = runCLI(t, app, "", "service", "doctor", "android", "-o", "json")
	if code != 0 {
		t.Fatalf("doctor android -o json exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	for _, want := range []string{"\"androidCli\"", "\"capabilities\"", "\"available\""} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("doctor android JSON missing %q: %s", want, stdout)
		}
	}
	assertAndroidLauncherWasNotCalled(t, toolDir)
}

func TestServiceDoctorAndroidHelpDocumentsCapabilities(t *testing.T) {
	app := testApp(t, newNotFoundServer(t))
	code, stdout, stderr := runCLI(t, app, "", "service", "doctor", "android", "--help")
	if code != 0 {
		t.Fatalf("doctor android --help exit=%d stderr=%s", code, stderr)
	}
	for _, want := range []string{"diagnose", "apkMetadata", "createKey", "signApk", "verifyApk", "apksigner", "不登录"} {
		if !strings.Contains(stdout, want) {
			t.Fatalf("doctor android --help missing %q: %s", want, stdout)
		}
	}
}
