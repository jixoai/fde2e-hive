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

// TestInstalledAndroidAPKSimSmokePublishesOnlyRunnableArtifact is the task-4.3
// acceptance run on a machine with a provisioned apksim pack. It exercises the
// parts a real environment can assert deterministically: the smoke run really
// installs the verified artifact, and an APK without a launcher activity is
// classified as not-applicable and still published. (A crashing artifact cannot
// be built here without javac/d8, so that path is covered by the fake-tool
// tests, which pin the publish/no-publish ordering.)
func TestInstalledAndroidAPKSimSmokePublishesOnlyRunnableArtifact(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	if !androidSmokeSupportedPlatform(runtimeGOOS(), runtimeGOARCH()) {
		t.Skipf("apksim does not support %s/%s", runtimeGOOS(), runtimeGOARCH())
	}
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
	aapt2Candidates, _ := filepath.Glob(filepath.Join(androidHome, "build-tools", "*", "aapt2"))
	if len(aapt2Candidates) == 0 {
		t.Skip("Android SDK aapt2 is not installed")
	}
	platforms, _ := filepath.Glob(filepath.Join(androidHome, "platforms", "android-*", "android.jar"))
	if len(platforms) == 0 {
		t.Skip("Android SDK platform android.jar is not installed")
	}
	if _, err := os.Stat(filepath.Join(realHome, ".android", "bin", "android-cli")); err != nil {
		t.Skip("Android CLI is not provisioned")
	}
	if _, err := os.Stat(filepath.Join(realHome, ".android", "cli", "packs")); err != nil {
		t.Skip("apksim pack is not warmed up")
	}
	aapt2 := aapt2Candidates[len(aapt2Candidates)-1]
	// droidsim resolves its pack, instances and config from HOME, so the smoke run
	// must see the real HOME that owns the warmed pack. Only the signing work
	// directory is temporary.
	root := t.TempDir()
	t.Setenv("HOME", realHome)
	t.Setenv("ANDROID_HOME", androidHome)
	t.Setenv("ANDROID_SDK_ROOT", "")
	t.Setenv("PATH", filepath.Dir(apksigner)+string(os.PathListSeparator)+filepath.Dir(apkanalyzer)+string(os.PathListSeparator)+os.Getenv("PATH"))
	probe := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	if !probe.Supported {
		t.Skipf("Android CLI probe rejected the installed CLI: %s", probe.Problem)
	}
	if apkSim := probeAndroidAPKSim(probe, os.Getenv); !apkSim.Available {
		t.Skipf("apksim pack not usable: %s", apkSim.Problem)
	}
	bundle, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "android-signing"), "smoke-release")
	if err != nil {
		t.Fatalf("create Android signing bundle: %v", err)
	}
	certificate, err := inspectAndroidSigningBundle(context.Background(), bundle)
	if err != nil {
		t.Fatalf("inspect Android signing bundle: %v", err)
	}
	bundle.ExpectedFingerprint = certificateSHA256(certificate)
	bundle.SmokeAPK = true

	// An APK without a launcher activity is classified not-applicable by apksim
	// (verified against the real CLI) and must still be published, not failed.
	libraryManifest := `<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="org.example.smoketest" android:versionCode="1"><uses-sdk android:minSdkVersion="24" android:targetSdkVersion="35"/><application android:hasCode="false"/></manifest>`
	input, output := buildSmokeTestAPK(t, root, aapt2, platforms[len(platforms)-1], libraryManifest, "library")
	bundle.ExpectedPackageID = "org.example.smoketest"
	if err := signAndroidArtifact(context.Background(), input, output, bundle); err != nil {
		t.Fatalf("signing with apksim smoke must classify a UI-less APK as not applicable: %v", err)
	}
	if _, err := os.Stat(output); err != nil {
		t.Fatalf("not-applicable smoke must still publish the artifact: %v", err)
	}
	// The smoke run must use a private instance and empty it afterwards. `reset`
	// leaves the (now empty) directory, so assert every hive-smoke instance is
	// empty rather than absent.
	entries, err := os.ReadDir(filepath.Join(realHome, ".apksim", "run"))
	if err == nil {
		for _, entry := range entries {
			if !strings.HasPrefix(entry.Name(), "hive-smoke-") {
				continue
			}
			contents, readErr := os.ReadDir(filepath.Join(realHome, ".apksim", "run", entry.Name()))
			if readErr != nil {
				continue
			}
			for _, item := range contents {
				// reset leaves an empty directory and its .lock file.
				if item.Name() == ".lock" {
					continue
				}
				t.Fatalf("smoke instance %q was not reset after the run (left %q)", entry.Name(), item.Name())
			}
		}
	}

	// Direct check of the classifier against the real runner: a signed library APK
	// reports no-launcher-activity rather than a crash.
	probeAgain := probeAndroidCLI(context.Background(), androidSDKPaths(os.Getenv), os.Getenv)
	outcome, err := runAndroidAPKSmoke(context.Background(), probeAgain, probeAndroidAPKSim(probeAgain, os.Getenv), output, 5)
	if err != nil || outcome != androidSmokeNotApplicable {
		t.Fatalf("real apksim on a UI-less APK = %q, %v; want not_applicable", outcome, err)
	}
}

func buildSmokeTestAPK(t *testing.T, root, aapt2, platformJar, manifest, name string) (input, output string) {
	t.Helper()
	manifestPath := filepath.Join(root, name+"-AndroidManifest.xml")
	if err := os.WriteFile(manifestPath, []byte(manifest), 0o600); err != nil {
		t.Fatal(err)
	}
	input = filepath.Join(root, name+".apk")
	build := exec.Command(aapt2, "link", "-I", platformJar, "--manifest", manifestPath, "-o", input)
	build.Env = signingCommandEnvWithSecrets(nil)
	build.Stdout, build.Stderr = io.Discard, io.Discard
	if err := build.Run(); err != nil {
		t.Fatalf("aapt2 link %s APK: %v", name, err)
	}
	return input, filepath.Join(root, name+"-signed.apk")
}
