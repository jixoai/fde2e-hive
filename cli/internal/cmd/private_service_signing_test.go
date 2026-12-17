package cmd

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
	"time"
)

func TestParseAPKSignerSHA256Fingerprints(t *testing.T) {
	current := strings.Repeat("a", 64)
	historical := strings.Repeat("b", 64)
	colonSeparated := strings.TrimSuffix(strings.Repeat("ab:", 31)+"ab", ":")
	cases := []struct {
		name   string
		output string
		want   []string
	}{
		{
			name:   "numbered signer output",
			output: "Signer #1 certificate SHA-256 digest: " + current,
			want:   []string{current},
		},
		{
			name: "versioned signer output",
			output: "V3.1 Signer: (minSdkVersion=33, maxSdkVersion=2147483647) certificate SHA-256 digest: " + current + "\n" +
				"V3.0 Signer: (minSdkVersion=24, maxSdkVersion=32) certificate SHA-256 digest: " + historical,
			want: []string{current, historical},
		},
		{
			name:   "colon-separated digest",
			output: "Signer (minSdkVersion=24, maxSdkVersion=2147483647) certificate SHA-256 digest: " + colonSeparated,
			want:   []string{strings.Repeat("ab", 32)},
		},
		{
			name:   "unrecognized output is ignored",
			output: "certificate SHA-256 digest: " + current,
			want:   nil,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			got := parseAPKSignerSHA256Fingerprints(tc.output)
			if len(got) != len(tc.want) {
				t.Fatalf("fingerprints = %v, want %v", got, tc.want)
			}
			for i := range tc.want {
				if got[i] != tc.want[i] {
					t.Fatalf("fingerprints = %v, want %v", got, tc.want)
				}
			}
		})
	}
}

func TestCreateAndroidSigningBundleUsesEnvSecretAndPrivateFiles(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(root, "keytool.args")
	secretSeen := filepath.Join(root, "keytool.secret-seen")
	writeSigningTool(t, toolDir, "keytool", `
printf '%s\n' "$@" > "$HOME/keytool.args"
if [ -z "$HIVE_ANDROID_SIGNING_PASSWORD" ]; then exit 20; fi
printf 'set' > "$HOME/keytool.secret-seen"
keystore=''
if [ "$2" = '-keystore' ]; then keystore="$3"; fi
if [ -z "$keystore" ]; then exit 21; fi
umask 077
printf 'fake-pkcs12-keystore' > "$keystore"
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)

	directory := filepath.Join(root, "private", "service")
	bundle, err := createAndroidSigningBundle(context.Background(), directory, "release-key")
	if err != nil {
		t.Fatalf("createAndroidSigningBundle: %v", err)
	}
	if bundle.Alias != "release-key" {
		t.Fatalf("alias = %q", bundle.Alias)
	}
	if err := requirePrivateRegularFile(bundle.KeystorePath); err != nil {
		t.Fatalf("keystore permissions: %v", err)
	}
	if err := requirePrivateRegularFile(bundle.PasswordPath); err != nil {
		t.Fatalf("password permissions: %v", err)
	}
	password, err := readPrivateSecretFile(bundle.PasswordPath)
	if err != nil || len(password) < 40 {
		t.Fatalf("generated password length = %d, error = %v", len(password), err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(args), string(password)) {
		t.Fatal("keytool password appeared in argv")
	}
	if !strings.Contains(string(args), "-storepass:env") || !strings.Contains(string(args), "-keypass:env") {
		t.Fatalf("keytool argv did not use env password references: %s", args)
	}
	if seen, err := os.ReadFile(secretSeen); err != nil || string(seen) != "set" {
		t.Fatalf("keytool did not receive password in its environment: %q, %v", seen, err)
	}
	info, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if info.Mode().Perm() != 0o700 {
		t.Fatalf("private directory mode = %v", info.Mode().Perm())
	}
}

func TestSigningToolsReceiveOnlyPlatformEnvironmentAndSigningSecret(t *testing.T) {
	t.Setenv("PATH", "/usr/bin")
	t.Setenv("HOME", "/Users/provider")
	t.Setenv("GITHUB_TOKEN", "github-secret")
	t.Setenv("DATABASE_URL", "postgres://internal-secret")
	got := strings.Join(signingCommandEnv(androidPasswordEnv, "local-signing-secret"), "\n")
	if !strings.Contains(got, "PATH=/usr/bin") || !strings.Contains(got, "HOME=/Users/provider") || !strings.Contains(got, androidPasswordEnv+"=local-signing-secret") {
		t.Fatalf("required signing environment missing: %s", got)
	}
	for _, secret := range []string{"GITHUB_TOKEN", "github-secret", "DATABASE_URL", "internal-secret"} {
		if strings.Contains(got, secret) {
			t.Errorf("unrelated credential %q reached a signing tool", secret)
		}
	}
}

func TestInstalledJDKKeytoolCreatesReadableLocalAndroidKeystore(t *testing.T) {
	keytool, err := exec.LookPath("keytool")
	if err != nil {
		t.Skip("JDK keytool is not installed")
	}
	root := t.TempDir()
	bundle, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "android-signing"), "release-key")
	if err != nil {
		t.Fatalf("create Android signing bundle with installed JDK: %v", err)
	}
	password, err := readPrivateSecretFile(bundle.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(password)
	command := exec.Command(keytool, "-list", "-keystore", bundle.KeystorePath, "-storetype", "PKCS12", "-alias", bundle.Alias, "-storepass:env", androidPasswordEnv)
	command.Env = signingCommandEnv(androidPasswordEnv, string(password))
	command.Stdout = io.Discard
	command.Stderr = io.Discard
	if err := command.Run(); err != nil {
		t.Fatalf("installed JDK could not read the generated keystore through environment reference: %v", err)
	}
}

func TestSignAndroidArtifactUsesSecretByEnvironmentAndVerifiesBeforeInstall(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	argsFile := filepath.Join(root, "apksigner.args")
	secretSeen := filepath.Join(root, "apksigner.secret-seen")
	wantFingerprint := strings.Repeat("a", 64)
	writeSigningTool(t, toolDir, "apksigner", `
printf '%s\n' "$@" >> "$HOME/apksigner.args"
if [ -z "$HIVE_ANDROID_SIGNING_PASSWORD" ]; then exit 30; fi
printf 'set' > "$HOME/apksigner.secret-seen"
if [ "$1" = sign ]; then
  shift
  output=''
  while [ "$#" -gt 0 ]; do
    if [ "$1" = '--out' ]; then shift; output="$1"; fi
    input="$1"
    shift
  done
  if [ -z "$output" ] || [ ! -f "$input" ]; then exit 31; fi
  cp "$input" "$output"
  exit $?
fi
if [ "$1" = verify ]; then
  for artifact do :; done
  [ -f "$artifact" ] || exit 32
  printf 'Signer (minSdkVersion=24, maxSdkVersion=2147483647) certificate SHA-256 digest: `+wantFingerprint+`\n'
  exit 0
fi
exit 33
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	keystore := filepath.Join(root, "android-signing.p12")
	passwordFile := filepath.Join(root, "android-signing.password")
	writePrivateTestFile(t, keystore, []byte("keystore"))
	writePrivateTestFile(t, passwordFile, []byte("a-strong-local-only-password-0123456789\n"))
	bundle := androidSigningBundle{KeystorePath: keystore, PasswordPath: passwordFile, Alias: "release", ExpectedFingerprint: wantFingerprint}
	input := filepath.Join(root, "input.apk")
	output := filepath.Join(root, "signed.apk")
	if err := os.WriteFile(input, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := signAndroidArtifact(context.Background(), input, output, bundle); err != nil {
		t.Fatalf("signAndroidArtifact: %v", err)
	}
	got, err := os.ReadFile(output)
	if err != nil || string(got) != "apk bytes" {
		t.Fatalf("signed output = %q, error = %v", got, err)
	}
	if err := requirePrivateRegularFile(output); err != nil {
		t.Fatalf("signed output permissions: %v", err)
	}
	args, err := os.ReadFile(argsFile)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(args), "a-strong-local-only-password-0123456789") {
		t.Fatal("Android password appeared in apksigner argv")
	}
	if !strings.Contains(string(args), "env:"+androidPasswordEnv) {
		t.Fatalf("apksigner argv did not use env password references: %s", args)
	}
	if seen, err := os.ReadFile(secretSeen); err != nil || string(seen) != "set" {
		t.Fatalf("apksigner did not receive password in environment: %q, %v", seen, err)
	}
}

func TestSignAndroidArtifactRejectsWrongActiveSigner(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSigningTool(t, toolDir, "apksigner", `
if [ "$1" = sign ]; then
  shift
  output=''
  while [ "$#" -gt 0 ]; do
    if [ "$1" = '--out' ]; then shift; output="$1"; else input="$1"; fi
    shift
  done
  cp "$input" "$output"
  exit $?
fi
if [ "$1" = verify ]; then printf 'Signer (minSdkVersion=24, maxSdkVersion=2147483647) certificate SHA-256 digest: `+strings.Repeat("b", 64)+`\\n'; exit 0; fi
exit 1
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	keystore := filepath.Join(root, "android-signing.p12")
	passwordPath := filepath.Join(root, "android-signing.password")
	writePrivateTestFile(t, keystore, []byte("keystore"))
	writePrivateTestFile(t, passwordPath, []byte("a-local-signing-password-for-tests"))
	input := filepath.Join(root, "input.apk")
	output := filepath.Join(root, "signed.apk")
	if err := os.WriteFile(input, []byte("apk bytes"), 0o600); err != nil {
		t.Fatal(err)
	}
	bundle := androidSigningBundle{KeystorePath: keystore, PasswordPath: passwordPath, Alias: "release", ExpectedFingerprint: strings.Repeat("a", 64)}
	if err := signAndroidArtifact(context.Background(), input, output, bundle); err == nil {
		t.Fatal("Android signing published output with a different active signer fingerprint")
	}
	if _, err := os.Lstat(output); !os.IsNotExist(err) {
		t.Fatalf("wrong-signer output was installed, stat error=%v", err)
	}
}

func TestSignAppleArtifactUsesKeychainReferencesAndVerifiesNotarization(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	oldGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = oldGOOS }()
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	callsFile := filepath.Join(root, "apple.calls")
	writeSigningTool(t, toolDir, "codesign", `
printf 'codesign %s\n' "$*" >> "$SIGNING_TEST_CALLS"
exit 0
`)
	writeSigningTool(t, toolDir, "xcrun", `
printf 'xcrun %s\n' "$*" >> "$SIGNING_TEST_CALLS"
if [ "$1" = notarytool ]; then printf '{"id":"submission-id","status":"Accepted"}'; fi
if [ "$1" = stapler ] && [ "$2" = staple ]; then printf 'ticket' >> "$3"; fi
exit 0
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SIGNING_TEST_CALLS", callsFile)
	input := filepath.Join(root, "artifact.dmg")
	output := filepath.Join(root, "signed.dmg")
	if err := os.WriteFile(input, []byte("disk image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := signAppleArtifact(context.Background(), input, output, "Developer ID Application: Example Corp", "hive-notary-profile"); err != nil {
		t.Fatalf("signAppleArtifact: %v", err)
	}
	got, err := os.ReadFile(output)
	if err != nil || string(got) != "disk imageticket" {
		t.Fatalf("Apple output = %q, error = %v", got, err)
	}
	if err := requirePrivateRegularFile(output); err != nil {
		t.Fatalf("Apple output permissions: %v", err)
	}
	calls, err := os.ReadFile(callsFile)
	if err != nil {
		t.Fatal(err)
	}
	text := string(calls)
	for _, want := range []string{"codesign --force", "--verify --deep --strict", "notarytool submit", "--keychain-profile hive-notary-profile", "stapler staple", "stapler validate"} {
		if !strings.Contains(text, want) {
			t.Errorf("Apple tool calls missing %q:\n%s", want, text)
		}
	}
	if strings.Contains(text, "not-a-test-secret") {
		t.Fatal("credential-like test secret appeared in Apple tool args")
	}
}

func TestSignAppleInstallerPackageUsesProductSignAndPkgutil(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	oldGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = oldGOOS }()
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(root, "calls")
	writeSigningTool(t, toolDir, "productsign", `printf 'productsign %s\\n' "$*" >> "$SIGNING_TEST_CALLS"; cat "$3" > "$4"`)
	writeSigningTool(t, toolDir, "pkgutil", `printf 'pkgutil %s\\n' "$*" >> "$SIGNING_TEST_CALLS"; test "$1" = --check-signature`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SIGNING_TEST_CALLS", calls)
	input := filepath.Join(root, "unsigned.pkg")
	output := filepath.Join(root, "signed.pkg")
	if err := os.WriteFile(input, []byte("installer package"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := signAppleArtifactOnly(context.Background(), input, output, "Developer ID Installer: Example"); err != nil {
		t.Fatalf("signAppleArtifactOnly package: %v", err)
	}
	got, err := os.ReadFile(output)
	if err != nil || string(got) != "installer package" {
		t.Fatalf("signed package = %q, error = %v", got, err)
	}
	if err := requirePrivateRegularFile(output); err != nil {
		t.Fatalf("signed package permissions: %v", err)
	}
	callText, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(string(callText), "productsign --sign Developer ID Installer: Example") || !strings.Contains(string(callText), "pkgutil --check-signature") || strings.Contains(string(callText), "codesign") {
		t.Fatalf("package signing did not use the installer signing and verification tools: %s", callText)
	}
}

func TestSignAppleArtifactResumablePersistsSubmissionAndStaplesAcceptedArtifact(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	oldGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = oldGOOS }()
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(root, "calls")
	writeSigningTool(t, toolDir, "codesign", "printf 'codesign %s\\n' \"$*\" >> \"$SIGNING_TEST_CALLS\"; exit 0")
	writeSigningTool(t, toolDir, "xcrun", `
printf 'xcrun %s\n' "$*" >> "$SIGNING_TEST_CALLS"
if [ "$1" = notarytool ] && [ "$2" = submit ]; then printf '{"id":"submission-12345678","status":"In Progress"}'; exit 0; fi
if [ "$1" = notarytool ] && [ "$2" = info ]; then printf '{"id":"submission-12345678","status":"Accepted"}'; exit 0; fi
if [ "$1" = stapler ] && [ "$2" = staple ]; then printf 'ticket' >> "$3"; exit 0; fi
if [ "$1" = stapler ] && [ "$2" = validate ]; then exit 0; fi
exit 41
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SIGNING_TEST_CALLS", calls)
	input := filepath.Join(root, "input.dmg")
	output := filepath.Join(root, "output.dmg")
	state := filepath.Join(root, "job.notary-state.json")
	if err := os.WriteFile(input, []byte("disk-image"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := signAppleArtifactResumable(context.Background(), input, output, state,
		"Developer ID Application: Example", "notary-profile"); err != nil {
		t.Fatalf("signAppleArtifactResumable: %v", err)
	}
	result, err := os.ReadFile(output)
	if err != nil || string(result) != "disk-imageticket" {
		t.Fatalf("notarized output = %q, error = %v", result, err)
	}
	stateInfo, err := os.Stat(state)
	if err != nil || stateInfo.Mode().Perm() != 0o600 {
		t.Fatalf("resumable state missing or permissions wrong: info=%v error=%v", stateInfo, err)
	}
	if _, err := os.Stat(state + ".artifact"); !os.IsNotExist(err) {
		t.Fatalf("staging artifact remained after install: %v", err)
	}
	if err := signAppleArtifactResumable(context.Background(), input, output, state,
		"Developer ID Application: Example", "notary-profile"); err != nil {
		t.Fatalf("resume after final artifact was installed: %v", err)
	}
	callsText, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(callsText), "notarytool submit") != 1 || !strings.Contains(string(callsText), "notarytool info") {
		t.Fatalf("notary submit/info calls missing: %s", callsText)
	}
}

func TestSignAppleArtifactResumableReusesSavedSubmissionWithoutResubmitting(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	oldGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = oldGOOS }()
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(root, "calls")
	writeSigningTool(t, toolDir, "codesign", "exit 0")
	writeSigningTool(t, toolDir, "xcrun", `
printf 'xcrun %s\n' "$*" >> "$SIGNING_TEST_CALLS"
if [ "$1" = notarytool ] && [ "$2" = submit ]; then exit 44; fi
if [ "$1" = notarytool ] && [ "$2" = info ]; then printf '{"id":"submission-12345678","status":"Accepted"}'; exit 0; fi
if [ "$1" = stapler ] && [ "$2" = staple ]; then printf 'ticket' >> "$3"; exit 0; fi
if [ "$1" = stapler ] && [ "$2" = validate ]; then exit 0; fi
exit 45
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SIGNING_TEST_CALLS", calls)
	input := filepath.Join(root, "input.dmg")
	output := filepath.Join(root, "output.dmg")
	statePath := filepath.Join(root, "job.notary-state.json")
	artifactPath := appleStagingArtifactPath(statePath, output)
	if err := os.WriteFile(input, []byte("ignored-original"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(artifactPath, []byte("previously-signed"), 0o600); err != nil {
		t.Fatal(err)
	}
	artifact, err := os.Open(artifactPath)
	if err != nil {
		t.Fatal(err)
	}
	_, digest, err := hashReader(artifact)
	_ = artifact.Close()
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(statePath, appleNotaryState{SubmissionID: "submission-12345678", ArtifactSHA: digest}); err != nil {
		t.Fatal(err)
	}
	if err := signAppleArtifactResumable(context.Background(), input, output, statePath,
		"Developer ID Application: Example", "notary-profile"); err != nil {
		t.Fatalf("resume notary submission: %v", err)
	}
	callsText, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(callsText), "notarytool submit") || !strings.Contains(string(callsText), "notarytool info submission-12345678") {
		t.Fatalf("resumed flow re-submitted or skipped info: %s", callsText)
	}
}

func TestSignAppleArtifactResumesAfterNotaryWaitTimeout(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	oldGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = oldGOOS }()
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	calls := filepath.Join(root, "calls")
	writeSigningTool(t, toolDir, "codesign", "exit 0")
	writeSigningTool(t, toolDir, "xcrun", `
printf 'xcrun %s\\n' "$*" >> "$SIGNING_TEST_CALLS"
if [ "$1" = notarytool ] && [ "$2" = submit ]; then printf '{"id":"submission-timeout-12345678","status":"In Progress"}'; exit 0; fi
if [ "$1" = notarytool ] && [ "$2" = info ]; then printf '{"status":"%s"}' "$NOTARY_STATUS"; exit 0; fi
if [ "$1" = stapler ] && [ "$2" = staple ]; then printf 'ticket' >> "$3"; exit 0; fi
if [ "$1" = stapler ] && [ "$2" = validate ]; then exit 0; fi
exit 41
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("SIGNING_TEST_CALLS", calls)
	t.Setenv("NOTARY_STATUS", "In Progress")
	input := filepath.Join(root, "input.dmg")
	output := filepath.Join(root, "output.dmg")
	statePath := filepath.Join(root, "job.notary-state.json")
	if err := os.WriteFile(input, []byte("disk image"), 0o600); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := signAppleArtifactResumable(ctx, input, output, statePath, "Developer ID Application: Example", "notary-profile"); err == nil {
		t.Fatal("notary wait unexpectedly completed")
	}
	state, err := readAppleNotaryState(statePath)
	if err != nil || state.SubmissionID != "submission-timeout-12345678" {
		t.Fatalf("timed-out state not retained for recovery: state=%+v error=%v", state, err)
	}
	if err := requirePrivateRegularFile(appleStagingArtifactPath(statePath, output)); err != nil {
		t.Fatalf("signed artifact not retained for recovery: %v", err)
	}
	if _, err := os.Stat(output); !os.IsNotExist(err) {
		t.Fatalf("timed-out artifact was published: %v", err)
	}
	t.Setenv("NOTARY_STATUS", "Accepted")
	if err := signAppleArtifactResumable(context.Background(), input, output, statePath, "Developer ID Application: Example", "notary-profile"); err != nil {
		t.Fatalf("resume after notary wait timeout: %v", err)
	}
	callText, err := os.ReadFile(calls)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Count(string(callText), "notarytool submit") != 1 || !strings.Contains(string(callText), "notarytool info submission-timeout-12345678") {
		t.Fatalf("resume lost the saved submission or created a duplicate: %s", callText)
	}
}

func TestSigningRejectsSymlinkInputsAndUnverifiedAppleResult(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	source := filepath.Join(root, "source.apk")
	linked := filepath.Join(root, "linked.apk")
	if err := os.WriteFile(source, []byte("artifact"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(source, linked); err != nil {
		t.Fatal(err)
	}
	if err := validateSigningInput(linked, filepath.Join(root, "out.apk")); err == nil {
		t.Fatal("symlink signing input accepted")
	}

	oldGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = oldGOOS }()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSigningTool(t, toolDir, "codesign", "exit 0\n")
	writeSigningTool(t, toolDir, "xcrun", `if [ "$1" = notarytool ]; then printf '{"id":"sub","status":"Invalid"}'; fi; exit 0`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	if err := signAppleArtifact(context.Background(), source, filepath.Join(root, "rejected.dmg"), "identity-reference", "profile-reference"); err == nil {
		t.Fatal("Apple notary result other than Accepted succeeded")
	}
}

func requirePOSIXSigningFixtures(t *testing.T) {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("fake executable fixtures use POSIX scripts")
	}
}

func writeSigningTool(t *testing.T, directory, name, script string) {
	t.Helper()
	path := filepath.Join(directory, name)
	content := "#!/bin/sh\nset -eu\n" + script + "\n"
	if err := os.WriteFile(path, []byte(content), 0o700); err != nil {
		t.Fatal(err)
	}
}

func writePrivateTestFile(t *testing.T, path string, contents []byte) {
	t.Helper()
	if err := os.WriteFile(path, contents, 0o600); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(path, 0o600); err != nil {
		t.Fatal(err)
	}
}
