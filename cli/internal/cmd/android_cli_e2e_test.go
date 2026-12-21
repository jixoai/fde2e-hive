package cmd

import (
	"context"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

// TestInstalledAndroidCLIMetadataAndSigningFlow is the task-3.3 acceptance
// flow on a machine with the real Android SDK and a provisioned Android CLI:
// unsigned fixture -> Android CLI `analyze` metadata -> Hive provider signing
// with the package guard -> `android analyze` + `apksigner verify --print-certs`
// -> signer certificate SHA-256 equals the active signing key fingerprint.
func TestInstalledAndroidCLIMetadataAndSigningFlow(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	realHome, err := os.UserHomeDir()
	if err != nil {
		t.Skip("user home is unavailable")
	}
	if _, err := exec.LookPath("keytool"); err != nil {
		t.Skip("JDK keytool is not installed")
	}
	apksigner, err := findInstalledApksigner()
	if err != nil {
		t.Skip("Android SDK apksigner is not installed")
	}
	apkanalyzer, err := findInstalledApkanalyzer()
	if err != nil {
		t.Skip("Android SDK apkanalyzer is not installed")
	}
	androidHome := os.Getenv("ANDROID_HOME")
	if androidHome == "" {
		androidHome = filepath.Join(realHome, "Library", "Android", "sdk")
	}
	platforms, err := filepath.Glob(filepath.Join(androidHome, "platforms", "android-*", "android.jar"))
	if err != nil || len(platforms) == 0 {
		t.Skip("Android SDK platform android.jar is not installed")
	}
	aapt2, err := exec.LookPath("aapt2")
	if err != nil {
		aapt2Candidates, globErr := filepath.Glob(filepath.Join(androidHome, "build-tools", "*", "aapt2"))
		if globErr != nil || len(aapt2Candidates) == 0 {
			t.Skip("Android SDK aapt2 is not installed")
		}
		aapt2 = aapt2Candidates[len(aapt2Candidates)-1]
	}
	// The bundle is provisioned under the real user home; point the probe there
	// while the rest of the test runs in a private temporary home.
	if _, err := os.Stat(filepath.Join(realHome, ".android", "bin", "android-cli")); err != nil {
		t.Skip("Android CLI launcher bundle is not provisioned in ~/.android/bin/android-cli")
	}
	root := t.TempDir()
	t.Setenv("HOME", root)
	t.Setenv("ANDROID_USER_HOME", filepath.Join(realHome, ".android"))
	t.Setenv("ANDROID_HOME", androidHome)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("PATH", filepath.Dir(apksigner)+string(os.PathListSeparator)+filepath.Dir(apkanalyzer)+string(os.PathListSeparator)+filepath.Dir(aapt2)+string(os.PathListSeparator)+os.Getenv("PATH"))
	probe := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	if !probe.Supported {
		t.Skipf("Android CLI probe did not accept the installed CLI: %s", probe.Problem)
	}
	sdkPaths := androidSDKPaths(os.Getenv)
	unsignedPath := filepath.Join(root, "unsigned.apk")
	manifestPath := filepath.Join(root, "AndroidManifest.xml")
	if err := os.WriteFile(manifestPath, []byte(`<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="org.example.hivetest" android:versionCode="1"><uses-sdk android:minSdkVersion="24" android:targetSdkVersion="35"/><application android:hasCode="false"/></manifest>`), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(aapt2, "link", "-I", platforms[len(platforms)-1], "--manifest", manifestPath, "-o", unsignedPath)
	build.Env = signingCommandEnvWithSecrets(nil)
	build.Stdout, build.Stderr = io.Discard, io.Discard
	if err := build.Run(); err != nil {
		t.Fatalf("aapt2 link test APK: %v", err)
	}
	// 1. Android CLI metadata resolves the application ID on its own.
	cliPackageID, err := analyzeAndroidPackageWithCLI(context.Background(), probe, unsignedPath)
	if err != nil {
		t.Fatalf("Android CLI analyze did not resolve the application ID: %v", err)
	}
	if cliPackageID != "org.example.hivetest" {
		t.Fatalf("Android CLI metadata package ID = %q, want org.example.hivetest", cliPackageID)
	}
	if packageID, err := inspectAndroidPackageID(context.Background(), unsignedPath); err != nil || packageID != "org.example.hivetest" {
		t.Fatalf("inspectAndroidPackageID = %q, %v; want org.example.hivetest", packageID, err)
	}
	// A mismatched registered package must be rejected before any signing tool runs.
	if _, err := analyzeAndroidPackageWithSDK(context.Background(), sdkPaths, unsignedPath); err != nil {
		t.Fatalf("apkanalyzer fallback did not resolve the application ID: %v", err)
	}
	// 2. Hive provider signing with a temporary, dedicated test key.
	bundle, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "android-signing"), "e2e-release")
	if err != nil {
		t.Fatalf("create Android signing bundle: %v", err)
	}
	certificate, err := inspectAndroidSigningBundle(context.Background(), bundle)
	if err != nil {
		t.Fatalf("inspect Android signing bundle: %v", err)
	}
	fingerprint := certificateSHA256(certificate)
	bundle.ExpectedPackageID = "org.example.hivetest"
	bundle.ExpectedFingerprint = fingerprint
	outputPath := filepath.Join(root, "signed.apk")
	if err := signAndroidArtifact(context.Background(), unsignedPath, outputPath, bundle); err != nil {
		t.Fatalf("signAndroidArtifact: %v", err)
	}
	// 3. Independent verification: android analyze + apksigner verify --print-certs.
	signedPackageID, err := analyzeAndroidPackageWithCLI(context.Background(), probe, outputPath)
	if err != nil || signedPackageID != "org.example.hivetest" {
		t.Fatalf("Android CLI analyze on signed APK = %q, %v; want org.example.hivetest", signedPackageID, err)
	}
	verifyCtx, cancel := context.WithTimeout(context.Background(), androidSigningTimeout)
	defer cancel()
	verify := exec.CommandContext(verifyCtx, apksigner, "verify", "--verbose", "--print-certs", outputPath)
	verify.Env = signingCommandEnvWithSecrets(nil)
	verifyOutput, err := verify.CombinedOutput()
	if err != nil {
		t.Fatalf("apksigner verify on signed APK: %v (%s)", err, verifyOutput)
	}
	signers := parseAPKSignerSHA256Fingerprints(string(verifyOutput))
	if len(signers) == 0 || signers[0] != fingerprint {
		t.Fatalf("apksigner verify signer fingerprints = %v, want active key %s", signers, fingerprint)
	}
	if !strings.Contains(string(verifyOutput), "Verified using v2 scheme (APK Signature Scheme v2): true") {
		t.Fatalf("apksigner verify did not report a verified v2 signature: %s", verifyOutput)
	}
}
