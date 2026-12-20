package cmd

import (
	"context"
	"crypto/sha1"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestInstalledAndroidSDKSignsAPKWithPreservedLineage(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	if _, err := exec.LookPath("keytool"); err != nil {
		t.Skip("JDK keytool is not installed")
	}
	tool, err := findInstalledApksigner()
	if err != nil {
		t.Skip("Android SDK apksigner is not installed")
	}
	apkanalyzer, err := findInstalledApkanalyzer()
	if err != nil {
		t.Skip("Android SDK apkanalyzer is not installed")
	}
	t.Setenv("PATH", filepath.Dir(tool)+string(os.PathListSeparator)+filepath.Dir(apkanalyzer)+string(os.PathListSeparator)+os.Getenv("PATH"))
	aapt2, err := exec.LookPath("aapt2")
	if err != nil {
		t.Skip("Android SDK aapt2 is not installed")
	}
	androidHome := os.Getenv("ANDROID_HOME")
	if androidHome == "" {
		home, homeErr := os.UserHomeDir()
		if homeErr != nil {
			t.Fatal(homeErr)
		}
		androidHome = filepath.Join(home, "Library", "Android", "sdk")
	}
	platforms, err := filepath.Glob(filepath.Join(androidHome, "platforms", "android-*", "android.jar"))
	if err != nil || len(platforms) == 0 {
		t.Skip("Android SDK platform android.jar is not installed")
	}
	rootSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "root-key"), "root")
	if err != nil {
		t.Fatalf("create lineage root key: %v", err)
	}
	currentSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "current-key"), "current")
	if err != nil {
		t.Fatalf("create current key: %v", err)
	}
	nextSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "next-key"), "next")
	if err != nil {
		t.Fatalf("create next key: %v", err)
	}
	rootPassword, err := readPrivateSecretFile(rootSigner.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(rootPassword)
	currentPassword, err := readPrivateSecretFile(currentSigner.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(currentPassword)
	nextPassword, err := readPrivateSecretFile(nextSigner.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(nextPassword)
	lineagePath := filepath.Join(root, "release-lineage.bin")
	rotateCtx, cancel := context.WithTimeout(context.Background(), androidSigningTimeout)
	defer cancel()
	rotate := exec.CommandContext(rotateCtx, tool, "rotate", "--out", lineagePath,
		"--old-signer", "--ks", rootSigner.KeystorePath, "--ks-pass", "env:HIVE_ANDROID_ROOT_PASSWORD", "--key-pass", "env:HIVE_ANDROID_ROOT_PASSWORD",
		"--new-signer", "--ks", currentSigner.KeystorePath, "--ks-pass", "env:HIVE_ANDROID_CURRENT_PASSWORD", "--key-pass", "env:HIVE_ANDROID_CURRENT_PASSWORD")
	rotate.Env = signingCommandEnvWithSecrets(map[string]string{
		"HIVE_ANDROID_ROOT_PASSWORD": string(rootPassword), "HIVE_ANDROID_CURRENT_PASSWORD": string(currentPassword),
	})
	rotate.Stdout, rotate.Stderr = io.Discard, io.Discard
	if err := rotate.Run(); err != nil {
		t.Fatalf("apksigner rotate: %v", err)
	}
	if err := chmodRegularFile(lineagePath, 0o600); err != nil {
		t.Fatal(err)
	}
	extendedLineagePath := filepath.Join(root, "release-lineage-extended.bin")
	extend := exec.CommandContext(rotateCtx, tool, "rotate", "--in", lineagePath, "--out", extendedLineagePath,
		"--old-signer", "--ks", currentSigner.KeystorePath, "--ks-pass", "env:HIVE_ANDROID_CURRENT_PASSWORD", "--key-pass", "env:HIVE_ANDROID_CURRENT_PASSWORD",
		"--new-signer", "--ks", nextSigner.KeystorePath, "--ks-pass", "env:HIVE_ANDROID_NEXT_PASSWORD", "--key-pass", "env:HIVE_ANDROID_NEXT_PASSWORD")
	extend.Env = signingCommandEnvWithSecrets(map[string]string{
		"HIVE_ANDROID_CURRENT_PASSWORD": string(currentPassword), "HIVE_ANDROID_NEXT_PASSWORD": string(nextPassword),
	})
	extend.Stdout, extend.Stderr = io.Discard, io.Discard
	if err := extend.Run(); err != nil {
		t.Fatalf("apksigner extend lineage: %v", err)
	}
	if err := chmodRegularFile(extendedLineagePath, 0o600); err != nil {
		t.Fatal(err)
	}
	keyMetadata := make(map[string]signingKeyMetadata)
	var rotationRequest map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-keys":
			items := make([]signingKeyMetadata, 0, len(keyMetadata))
			for _, metadata := range keyMetadata {
				items = append(items, metadata)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/service-keys/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/service-keys/")
			metadata, ok := keyMetadata[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(metadata)
		case r.Method == http.MethodPost && r.URL.Path == "/api/services/"+serviceIDFixture+"/signing-key":
			if err := json.NewDecoder(r.Body).Decode(&rotationRequest); err != nil {
				t.Errorf("decode signing key rotation: %v", err)
			}
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	t.Setenv("HOME", root)
	t.Setenv("PATH", filepath.Dir(tool)+string(os.PathListSeparator)+filepath.Dir(apkanalyzer)+string(os.PathListSeparator)+os.Getenv("PATH"))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "android-signer", Group: "default", Secret: "provider-device-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	rootMetadata := storeAndroidTestSigningKey(t, app, lineageRootKeyFixture, rootSigner, serviceDeviceFixture, "default", server.URL)
	currentMetadata := storeAndroidTestSigningKey(t, app, serviceKeyFixture, currentSigner, serviceDeviceFixture, "default", server.URL)
	nextMetadata := storeAndroidTestSigningKey(t, app, lineageNextKeyFixture, nextSigner, serviceDeviceFixture, "default", server.URL)
	keyMetadata[rootMetadata.ID], keyMetadata[currentMetadata.ID], keyMetadata[nextMetadata.ID] = rootMetadata, currentMetadata, nextMetadata
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	serviceDir := filepath.Join(filepath.Dir(servicePath), serviceIDFixture)
	if _, err := ensurePrivateSigningDirectory(serviceDir); err != nil {
		t.Fatal(err)
	}
	previousLineageFile := "android-lineage-before-rotation.bin"
	if err := copyImportedKeystore(lineagePath, filepath.Join(serviceDir, previousLineageFile)); err != nil {
		t.Fatal(err)
	}
	initialDefinition := localServiceDefinition{
		ID: serviceIDFixture, Name: "android-release", Group: "default", Preset: "android-sign", DeviceID: serviceDeviceFixture,
		SigningKeyID: serviceKeyFixture, AndroidPackageID: "org.example.hivetest", AndroidLineageFile: previousLineageFile,
		AndroidLineageRootID: lineageRootKeyFixture, AndroidLineageKeyIDs: []string{lineageRootKeyFixture}, Origin: server.URL,
	}
	if err := writePrivateJSON(servicePath, initialDefinition); err != nil {
		t.Fatal(err)
	}
	provider, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, app, "", "service", "key", "rotate", serviceIDFixture, lineageNextKeyFixture,
		"--device", serviceDeviceFixture, "--lineage", extendedLineagePath, "--yes")
	if code != 0 {
		t.Fatalf("CLI Android lineage rotation exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	lineageIDs, ok := rotationRequest["androidLineageKeyIds"].([]any)
	if rotationRequest["previousKeyId"] != serviceKeyFixture || rotationRequest["signingKeyId"] != lineageNextKeyFixture ||
		rotationRequest["androidRotationMode"] != "lineage" || !ok || len(lineageIDs) != 2 || lineageIDs[0] != lineageRootKeyFixture || lineageIDs[1] != serviceKeyFixture {
		t.Fatalf("CLI rotation request did not preserve the full registered lineage: %#v", rotationRequest)
	}
	auth, err = app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	definition, err := readLocalServiceDefinition(app, auth, serviceIDFixture)
	if err != nil {
		t.Fatalf("read rotated service definition: %v", err)
	}
	if definition.SigningKeyID != lineageNextKeyFixture || definition.AndroidLineageRootID != lineageRootKeyFixture || !equalCaseInsensitiveStrings(definition.AndroidLineageKeyIDs, []string{lineageRootKeyFixture, serviceKeyFixture}) || definition.SigningKeyRotationPending {
		t.Fatalf("rotated local service definition = %#v", definition)
	}
	storedDefinition, err := os.ReadFile(servicePath)
	if err != nil {
		t.Fatal(err)
	}
	for _, legacyField := range []string{"androidBundle", "appleIdentity", "notaryProfile"} {
		if strings.Contains(string(storedDefinition), `"`+legacyField+`"`) {
			t.Fatalf("rotated service definition persisted runtime-only field %q: %s", legacyField, storedDefinition)
		}
	}
	event := serviceEventMessage{
		Preset: "android-sign", AndroidPackageID: "org.example.hivetest", SigningKeyID: lineageNextKeyFixture, LineageRootID: lineageRootKeyFixture,
		LineageKeyIDs: []string{lineageRootKeyFixture, serviceKeyFixture},
	}
	if err := verifyServiceDefinitionSigningKey(context.Background(), app, auth, provider, event, definition); err != nil {
		t.Fatalf("verify rotated service lineage from Hive and local keystores: %v", err)
	}
	if definition.AndroidBundle == nil {
		t.Fatal("rotated Android service did not resolve its provider-local bundle")
	}
	inputPath := filepath.Join(root, "input.apk")
	manifestPath := filepath.Join(root, "AndroidManifest.xml")
	if err := os.WriteFile(manifestPath, []byte(`<manifest xmlns:android="http://schemas.android.com/apk/res/android" package="org.example.hivetest" android:versionCode="1"><uses-sdk android:minSdkVersion="24" android:targetSdkVersion="35"/><application android:hasCode="false"/></manifest>`), 0o600); err != nil {
		t.Fatal(err)
	}
	build := exec.Command(aapt2, "link", "-I", platforms[len(platforms)-1], "--manifest", manifestPath, "-o", inputPath)
	build.Env = signingCommandEnv(androidPasswordEnv, "")
	build.Stdout, build.Stderr = io.Discard, io.Discard
	if err := build.Run(); err != nil {
		t.Fatalf("aapt2 link test APK: %v", err)
	}
	outputPath := filepath.Join(root, "signed.apk")
	if err := signAndroidArtifact(context.Background(), inputPath, outputPath, *definition.AndroidBundle); err != nil {
		t.Fatalf("signAndroidArtifact with rotated local service bundle: %v", err)
	}
	if err := requirePrivateRegularFile(outputPath); err != nil {
		t.Fatalf("signed APK permissions: %v", err)
	}
	if err := verifyAndroidSigningLineage(context.Background(), extendedLineagePath, outputPath); err != nil {
		t.Fatalf("signed APK lineage: %v", err)
	}
	chain, err := readAndroidSigningLineage(context.Background(), outputPath)
	if err != nil || len(chain) != 3 {
		t.Fatalf("signed APK lineage chain length=%d error=%v, want root plus two registered historical/current keys", len(chain), err)
	}
}

func TestSigningKeyAvailableToDeviceAllowsHostedCustody(t *testing.T) {
	if !signingKeyAvailableToDevice(signingKeyMetadata{ProviderID: serviceDeviceFixture}, serviceDeviceFixture) {
		t.Fatal("provider-owned key was rejected")
	}
	if signingKeyAvailableToDevice(signingKeyMetadata{ProviderID: "other-device"}, serviceDeviceFixture) {
		t.Fatal("local_only key from another provider was accepted")
	}
	if !signingKeyAvailableToDevice(signingKeyMetadata{ProviderID: "other-device", CustodyMode: "hive_encrypted"}, serviceDeviceFixture) {
		t.Fatal("same-group hosted custody key was rejected")
	}
}

func TestExpiredSigningCertificateIsAllowedOnlyForLineageHistory(t *testing.T) {
	now := time.Date(2026, 12, 18, 0, 0, 0, 0, time.UTC)
	expired := now.Add(-time.Second)
	active := now.Add(time.Hour)
	if !rejectExpiredSigningCertificate(expired, now, false) {
		t.Fatal("expired active signing certificate was accepted")
	}
	if rejectExpiredSigningCertificate(expired, now, true) {
		t.Fatal("expired historical lineage certificate was rejected")
	}
	if rejectExpiredSigningCertificate(active, now, false) || rejectExpiredSigningCertificate(active, now, true) {
		t.Fatal("unexpired signing certificate was rejected")
	}
}

func TestServiceKeyListExposesDeviceSelectionFlag(t *testing.T) {
	command := newServiceKeyListCommand(&App{})
	if command.Flags().Lookup("device") == nil {
		t.Fatal("service key list command does not expose --device")
	}
}

func TestServiceKeyRevokeUsesHiveReferenceCheck(t *testing.T) {
	var method, path string
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		method, path = r.Method, r.URL.Path
		if r.Method != http.MethodDelete || r.URL.Path != "/api/service-keys/"+serviceKeyFixture {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{
		ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "revoke-device-secret", Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	servicesDir, err := privateServiceDir(app, "default", "services")
	if err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateDirectory(servicesDir); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(servicesDir, "damaged-local-service.json"), []byte("{broken"), 0o600); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI(t, app, "", "service", "key", "revoke", serviceKeyFixture, "--device", serviceDeviceFixture, "--yes")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, stderr)
	}
	if method != http.MethodDelete || path != "/api/service-keys/"+serviceKeyFixture {
		t.Fatalf("Hive reference check request = %s %s", method, path)
	}
}

func findInstalledApksigner() (string, error) {
	if tool, err := exec.LookPath("apksigner"); err == nil {
		return tool, nil
	}
	androidHome := os.Getenv("ANDROID_HOME")
	if androidHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		androidHome = filepath.Join(home, "Library", "Android", "sdk")
	}
	paths, err := filepath.Glob(filepath.Join(androidHome, "build-tools", "*", "apksigner"))
	if err != nil || len(paths) == 0 {
		return "", fmt.Errorf("apksigner not found")
	}
	return paths[len(paths)-1], nil
}

func findInstalledApkanalyzer() (string, error) {
	if tool, err := exec.LookPath("apkanalyzer"); err == nil {
		return tool, nil
	}
	androidHome := os.Getenv("ANDROID_HOME")
	if androidHome == "" {
		home, err := os.UserHomeDir()
		if err != nil {
			return "", err
		}
		androidHome = filepath.Join(home, "Library", "Android", "sdk")
	}
	paths, err := filepath.Glob(filepath.Join(androidHome, "cmdline-tools", "*", "bin", "apkanalyzer"))
	if err != nil || len(paths) == 0 {
		return "", fmt.Errorf("apkanalyzer not found")
	}
	return paths[len(paths)-1], nil
}

func storeAndroidTestSigningKey(t *testing.T, app *App, id string, bundle androidSigningBundle, providerID, group, origin string) signingKeyMetadata {
	t.Helper()
	return storeAndroidTestSigningKeyWithExpiry(t, app, id, bundle, providerID, group, origin, false)
}

func storeAndroidTestSigningKeyWithExpiry(t *testing.T, app *App, id string, bundle androidSigningBundle, providerID, group, origin string, allowExpired bool) signingKeyMetadata {
	t.Helper()
	cert, err := inspectAndroidSigningBundleWithExpiredCertificate(context.Background(), bundle, allowExpired)
	if err != nil {
		t.Fatalf("inspect test Android signing key %s: %v", id, err)
	}
	metadata := signingKeyMetadata{
		ID: id, Name: "release-" + strings.ToLower(id[:8]), Group: group, ProviderID: providerID,
		Kind: "android", Fingerprint: certificateSHA256(cert), FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter),
	}
	if app == nil {
		return metadata
	}
	keyRoot, err := privateServiceDir(app, "default", "keys")
	if err != nil {
		t.Fatal(err)
	}
	if err := ensurePrivateDirectory(keyRoot); err != nil {
		t.Fatal(err)
	}
	keyDir, err := privateSigningKeyDirectory(app, "default", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := protectPrivateDirectoryACL(keyDir); err != nil {
		t.Fatal(err)
	}
	if err := copyImportedKeystore(bundle.KeystorePath, filepath.Join(keyDir, androidKeystoreFile)); err != nil {
		t.Fatal(err)
	}
	password, err := readPrivateSecretFile(bundle.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(password)
	if err := writeSigningSecretFile(filepath.Join(keyDir, androidPasswordFile), string(password)); err != nil {
		t.Fatal(err)
	}
	local := localSigningKey{
		ID: id, Name: metadata.Name, Group: group, ProviderID: providerID, Kind: "android",
		Fingerprint: metadata.Fingerprint, FingerprintAlgorithm: metadata.FingerprintAlgorithm,
		ValidUntil: metadata.ValidUntil, Origin: origin,
		Android: &localAndroidSigningKey{KeystoreFile: androidKeystoreFile, PasswordFile: androidPasswordFile, Alias: bundle.Alias},
	}
	path, err := privateServiceFile(app, "default", "keys", id)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(path, local); err != nil {
		t.Fatal(err)
	}
	return metadata
}

func TestServiceKeyGenerateAndroidRegistersOnlyPublicMetadata(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, certPEM := createSigningTestCertificate(t)
	if err := os.WriteFile(filepath.Join(root, "public-cert.pem"), certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	writeSigningTool(t, toolDir, "keytool", `
if [ "$1" = '-genkeypair' ]; then
  [ -n "$HIVE_ANDROID_SIGNING_PASSWORD" ] || exit 20
  printf '%s\n' "$@" > "$HOME/keytool.args"
  keystore=''
  while [ "$#" -gt 0 ]; do
    if [ "$1" = '-keystore' ]; then shift; keystore="$1"; fi
    shift
  done
  [ -n "$keystore" ] || exit 21
  umask 077
  printf 'fake-pkcs12-private-key' > "$keystore"
  printf 'seen' > "$HOME/keytool-generation-seen"
  exit 0
fi
if [ "$1" = '-exportcert' ]; then
  [ -n "$HIVE_ANDROID_SIGNING_PASSWORD" ] || exit 22
  cat "$HOME/public-cert.pem"
  exit 0
fi
if [ "$1" = '-J-Duser.language=en' ]; then
  printf 'Entry type: PrivateKeyEntry\n'
  exit 0
fi
exit 23
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	var request map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-keys" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode key registration: %v", err)
		}
		if r.Header.Get("X-Hive-Device") != "generate-device-secret" {
			t.Errorf("X-Hive-Device = %q", r.Header.Get("X-Hive-Device"))
		}
		writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"android-release","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"android","fingerprint":"`+request["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+request["validUntil"].(string)+`","notarizationConfigured":false}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "generate-device-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, app, "", "service", "key", "generate", "android", "android-release", "--alias", "release", "--local-only")
	if code != 0 {
		t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	for _, field := range []string{"name", "kind", "fingerprint", "fingerprintAlgorithm", "validUntil", "notarizationConfigured"} {
		if _, ok := request[field]; !ok {
			t.Errorf("registration omitted %q: %#v", field, request)
		}
	}
	for _, field := range []string{"privateKey", "keystore", "alias", "password", "passwordFile", "identity", "notaryProfile", "localPath"} {
		if _, ok := request[field]; ok {
			t.Errorf("registration leaked provider-local field %q: %#v", field, request)
		}
	}
	encoded, _ := json.Marshal(request)
	if strings.Contains(string(encoded), root) || strings.Contains(stdout+stderr, root) {
		t.Fatalf("local filesystem path appeared in API data or output: body=%s stdout=%s stderr=%s", encoded, stdout, stderr)
	}
	seen, err := os.ReadFile(filepath.Join(root, "keytool-generation-seen"))
	if err != nil || string(seen) != "seen" {
		t.Fatalf("keytool did not receive a local password through its environment: %q %v", seen, err)
	}
	args, err := os.ReadFile(filepath.Join(root, "keytool.args"))
	if err != nil || !strings.Contains(string(args), "-storepass:env") || strings.Contains(string(args), "HIVE_ANDROID_SIGNING_PASSWORD=") {
		t.Fatalf("keytool arguments exposed a password or omitted env reference: %q %v", args, err)
	}
	key, err := readLocalSigningKey(app, "default", serviceKeyFixture)
	if err != nil || key.Kind != "android" || key.Android == nil || key.Android.Alias != "release" {
		t.Fatalf("stored Android key = %#v, error = %v", key, err)
	}
	keyDir, err := privateSigningKeyDirectory(app, "default", serviceKeyFixture)
	if err != nil {
		t.Fatal(err)
	}
	for _, path := range []string{filepath.Join(keyDir, androidKeystoreFile), filepath.Join(keyDir, androidPasswordFile)} {
		if err := requirePrivateRegularFile(path); err != nil {
			t.Fatalf("local key file %q: %v", path, err)
		}
	}
	dirInfo, err := os.Lstat(keyDir)
	if err != nil || !privateDirectoryIsProtected(dirInfo, keyDir) {
		t.Fatalf("private key directory ACL/mode is not protected: info=%v error=%v", dirInfo, err)
	}
}

func TestServiceKeyImportAndroidCopiesKeystoreAndKeepsPasswordLocal(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	_, certPEM := createSigningTestCertificate(t)
	if err := os.WriteFile(filepath.Join(root, "public-cert.pem"), certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	writeSigningTool(t, toolDir, "keytool", `
if [ "$1" = '-exportcert' ]; then
  [ "$HIVE_ANDROID_SIGNING_PASSWORD" = 'correct horse battery staple' ] || exit 24
  printf 'seen' > "$HOME/import-password-seen"
  cat "$HOME/public-cert.pem"
  exit 0
fi
if [ "$1" = '-J-Duser.language=en' ]; then
  [ "$HIVE_ANDROID_SIGNING_PASSWORD" = 'correct horse battery staple' ] || exit 26
  printf 'Entry type: PrivateKeyEntry\n'
  exit 0
fi
exit 25
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	keystoreSource := filepath.Join(root, "existing-release.p12")
	passwordSource := filepath.Join(root, "existing-release.password")
	writePrivateTestFile(t, keystoreSource, []byte("existing-pkcs12-key-material"))
	writePrivateTestFile(t, passwordSource, []byte("correct horse battery staple\n"))
	var request map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-keys" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode key registration: %v", err)
		}
		writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"imported-release","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"android","fingerprint":"`+request["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+request["validUntil"].(string)+`","notarizationConfigured":false}`)
	}))
	devicePath, _ := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "import-device-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, app, "", "service", "key", "import", "android", "imported-release",
		"--keystore", keystoreSource, "--alias", "release", "--password-file", passwordSource, "--local-only")
	if code != 0 {
		t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	encoded, _ := json.Marshal(request)
	for _, localValue := range []string{root, "correct horse battery staple", keystoreSource, passwordSource} {
		if strings.Contains(string(encoded), localValue) || strings.Contains(stdout+stderr, localValue) {
			t.Fatalf("local import value %q leaked: body=%s stdout=%s stderr=%s", localValue, encoded, stdout, stderr)
		}
	}
	if _, exists := request["notarizationConfigured"]; !exists {
		t.Fatalf("registration omitted notarization status: %#v", request)
	}
	seen, err := os.ReadFile(filepath.Join(root, "import-password-seen"))
	if err != nil || string(seen) != "seen" {
		t.Fatalf("keytool did not receive the imported password locally: %q %v", seen, err)
	}
	keyDir, err := privateSigningKeyDirectory(app, "default", serviceKeyFixture)
	if err != nil {
		t.Fatal(err)
	}
	keystore, err := os.ReadFile(filepath.Join(keyDir, androidKeystoreFile))
	if err != nil || string(keystore) != "existing-pkcs12-key-material" {
		t.Fatalf("local imported keystore = %q, error = %v", keystore, err)
	}
	password, err := readPrivateSecretFile(filepath.Join(keyDir, androidPasswordFile))
	if err != nil || string(password) != "correct horse battery staple" {
		t.Fatalf("local imported password = %q, error = %v", password, err)
	}
}

func TestServiceKeyImportRejectsSharedPasswordFile(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("password permission validation made an API request %s %s", r.Method, r.URL.Path)
		http.NotFound(w, r)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "import-device-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	root := t.TempDir()
	keystore := filepath.Join(root, "release.p12")
	passwordFile := filepath.Join(root, "release.password")
	writePrivateTestFile(t, keystore, []byte("fake-key-store"))
	if err := os.WriteFile(passwordFile, []byte("shared-secret"), 0o644); err != nil {
		t.Fatal(err)
	}
	code, _, stderr := runCLI(t, app, "", "service", "key", "import", "android", "release",
		"--keystore", keystore, "--alias", "release", "--password-file", passwordFile)
	if code == 0 || !strings.Contains(stderr, "权限受限") {
		t.Fatalf("shared password file was accepted, exit=%d stderr=%s", code, stderr)
	}
}

func TestServiceKeyImportAppleUsesKeychainAndRecordsOnlyFingerprint(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cert, certPEM := createSigningTestCertificate(t)
	certPath := filepath.Join(root, "public-cert.pem")
	if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	sha1Fingerprint := sha1.Sum(cert.Raw)
	identitySHA1 := strings.ToUpper(fmt.Sprintf("%x", sha1Fingerprint[:]))
	writeSigningTool(t, toolDir, "security", `
if [ "$1" = find-identity ]; then
  printf '  1) `+identitySHA1+` "Developer ID Application: Example"\n'
  printf '  1 valid identities found\n'
  exit 0
fi
if [ "$1" = find-certificate ]; then cat "$HOME/public-cert.pem"; exit 0; fi
exit 26
`)
	writeSigningTool(t, toolDir, "xcrun", `
if [ "$1" = notarytool ] && [ "$2" = history ] && [ "$3" = --keychain-profile ] && [ "$4" = hive-profile ]; then
  for argument do [ "$argument" = --limit ] && exit 27; done
  printf 'called' > "$HOME/notary-history-called"
  printf '{"history":[]}'
  exit 0
fi
exit 28
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	oldGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = oldGOOS }()
	var request map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-keys" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
			t.Errorf("decode key registration: %v", err)
		}
		writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"apple-release","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"apple","fingerprint":"`+request["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+request["validUntil"].(string)+`","notarizationConfigured":true}`)
	}))
	devicePath, _ := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "apple-device-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, app, "", "service", "key", "import", "apple", "apple-release",
		"--identity", "Developer ID Application: Example", "--notary-profile", "hive-profile")
	if code != 0 {
		t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	encoded, _ := json.Marshal(request)
	for _, localValue := range []string{root, "Developer ID Application: Example", identitySHA1, "hive-profile", certPath} {
		if strings.Contains(string(encoded), localValue) || strings.Contains(stdout+stderr, localValue) {
			t.Fatalf("Apple identity data %q leaked: body=%s stdout=%s stderr=%s", localValue, encoded, stdout, stderr)
		}
	}
	if request["notarizationConfigured"] != true || request["fingerprintAlgorithm"] != "sha256" {
		t.Fatalf("Apple public metadata = %#v", request)
	}
	local, err := readLocalSigningKey(app, "default", serviceKeyFixture)
	if err != nil || local.Apple == nil || local.Apple.NotaryProfile != "hive-profile" || local.Apple.Identity != identitySHA1 {
		t.Fatalf("provider-local Apple identity = %#v, error = %v", local, err)
	}
	if _, err := os.Stat(filepath.Join(root, "notary-history-called")); err != nil {
		t.Fatalf("notarytool profile was not verified in the provider environment: %v", err)
	}
}

func TestServiceSigningWorkerWaitsForRotationCommit(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	path, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	definition := localServiceDefinition{
		ID: serviceIDFixture, Name: "local-command", Group: "default", Preset: "command",
		DeviceID: serviceDeviceFixture, Command: []string{"echo", "stable"}, SigningKeyRotationPending: true,
		Origin: auth.Resolved.Origin,
	}
	if err := writePrivateJSON(path, definition); err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), time.Second)
	defer cancel()
	go func() {
		time.Sleep(150 * time.Millisecond)
		definition.SigningKeyRotationPending = false
		_ = writePrivateJSON(path, definition)
	}()
	started := time.Now()
	got, err := readStableLocalServiceDefinition(ctx, app, auth, serviceIDFixture)
	if err != nil {
		t.Fatalf("readStableLocalServiceDefinition: %v", err)
	}
	if got.SigningKeyRotationPending || got.Preset != "command" {
		t.Fatalf("committed service definition = %#v", got)
	}
	if elapsed := time.Since(started); elapsed < 100*time.Millisecond || elapsed >= time.Second {
		t.Fatalf("rotation wait duration = %s, want a short commit wait", elapsed)
	}
}

func TestServiceKeyRotateAcceptsSameGroupHostedKeyFromAnotherProvider(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	oldSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "old-key"), "old")
	if err != nil {
		t.Fatalf("create old Android key: %v", err)
	}
	hostedSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "hosted-key"), "hosted")
	if err != nil {
		t.Fatalf("create hosted Android key: %v", err)
	}
	const originalProviderID = "01960000-0000-7000-8000-000000000999"
	var keyMetadata map[string]signingKeyMetadata
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && r.URL.Path == "/api/service-keys/"+lineageNextKeyFixture {
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(keyMetadata[lineageNextKeyFixture])
			return
		}
		t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
		http.NotFound(w, r)
	}))
	t.Setenv("HOME", root)
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "provider-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	oldMetadata := storeAndroidTestSigningKey(t, app, serviceKeyFixture, oldSigner, serviceDeviceFixture, "default", server.URL)
	hostedMetadata := storeAndroidTestSigningKey(t, app, lineageNextKeyFixture, hostedSigner, serviceDeviceFixture, "default", server.URL)
	hostedMetadata.ProviderID = originalProviderID
	hostedMetadata.CustodyMode = "hive_encrypted"
	keyMetadata = map[string]signingKeyMetadata{
		serviceKeyFixture:     oldMetadata,
		lineageNextKeyFixture: hostedMetadata,
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, _, err := app.selectServiceDevice(auth, serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	verified, err := verifyLocalSigningKey(context.Background(), app, auth, device, lineageNextKeyFixture)
	if err != nil {
		t.Fatalf("same-group hosted key from another provider was rejected: %v", err)
	}
	if verified.ProviderID != originalProviderID || verified.CustodyMode != "hive_encrypted" {
		t.Fatalf("verified hosted key metadata = %#v", verified)
	}
}

func TestServiceKeyRotateReconcilesPendingRotationAfterInterruption(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	keytoolPath, err := exec.LookPath("keytool")
	if err != nil {
		t.Skip("JDK keytool is not installed")
	}
	_ = keytoolPath
	oldSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "old-key"), "old")
	if err != nil {
		t.Fatalf("create old Android key: %v", err)
	}
	newSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "new-key"), "new")
	if err != nil {
		t.Fatalf("create new Android key: %v", err)
	}

	remoteBinding := map[string]any{
		"id":               serviceIDFixture,
		"name":             "android-release",
		"group":            "default",
		"preset":           "android-sign",
		"signingKeyId":     lineageNextKeyFixture,
		"androidPackageId": "org.example.nextapp",
	}
	postCalls := 0
	var keyMetadata map[string]signingKeyMetadata
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services":
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": []any{remoteBinding}})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/service-keys/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/service-keys/")
			metadata, ok := keyMetadata[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(metadata)
		case r.Method == http.MethodPost && r.URL.Path == "/api/services/"+serviceIDFixture+"/signing-key":
			postCalls++
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode rotate request: %v", err)
			}
			remoteBinding["signingKeyId"] = body["signingKeyId"]
			remoteBinding["androidPackageId"] = body["androidPackageId"]
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{
		ID: serviceDeviceFixture, Name: "android-signer", Group: "default", Secret: "provider-device-secret", Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	keyMetadata = map[string]signingKeyMetadata{
		serviceKeyFixture:     storeAndroidTestSigningKey(t, app, serviceKeyFixture, oldSigner, serviceDeviceFixture, "default", server.URL),
		lineageNextKeyFixture: storeAndroidTestSigningKey(t, app, lineageNextKeyFixture, newSigner, serviceDeviceFixture, "default", server.URL),
	}

	// Case A: Hive already committed the new key, but local file stayed SigningKeyRotationPending=true.
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Name: "android-release", Group: "default", Preset: "android-sign", DeviceID: serviceDeviceFixture,
		SigningKeyID: lineageNextKeyFixture, AndroidPackageID: "org.example.nextapp", SigningKeyRotationPending: true,
		PendingPreviousBinding: &localServiceSigningBinding{
			SigningKeyID: serviceKeyFixture, AndroidPackageID: "org.example.oldapp",
		},
		Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	// Execution reader must still refuse pending definition before reconcile.
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := readLocalServiceDefinition(app, auth, serviceIDFixture); err == nil {
		t.Fatal("readLocalServiceDefinition unexpectedly accepted a pending rotation definition")
	}

	code, stdout, stderr := runCLI(t, app, "", "service", "key", "rotate", serviceIDFixture, lineageNextKeyFixture,
		"--device", serviceDeviceFixture, "--new-package-id", "org.example.nextapp", "--yes")
	if code != 0 {
		t.Fatalf("pending reconcile rotate failed: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if postCalls != 0 {
		t.Fatalf("reconciling an already-committed rotation made %d redundant POST calls", postCalls)
	}
	reconciled, err := readLocalServiceDefinition(app, auth, serviceIDFixture)
	if err != nil {
		t.Fatalf("read reconciled service definition: %v", err)
	}
	if reconciled.SigningKeyRotationPending || reconciled.PendingPreviousBinding != nil || reconciled.SigningKeyID != lineageNextKeyFixture || reconciled.AndroidPackageID != "org.example.nextapp" {
		t.Fatalf("reconciled definition = %#v", reconciled)
	}

	// Case B: Hive still holds the old binding while local file is stuck in pending; retrying rotate restores old binding and completes rotation cleanly.
	remoteBinding["signingKeyId"] = serviceKeyFixture
	remoteBinding["androidPackageId"] = "org.example.oldapp"
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Name: "android-release", Group: "default", Preset: "android-sign", DeviceID: serviceDeviceFixture,
		SigningKeyID: lineageNextKeyFixture, AndroidPackageID: "org.example.nextapp", SigningKeyRotationPending: true,
		PendingPreviousBinding: &localServiceSigningBinding{
			SigningKeyID: serviceKeyFixture, AndroidPackageID: "org.example.oldapp",
		},
		Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr = runCLI(t, app, "", "service", "key", "rotate", serviceIDFixture, lineageNextKeyFixture,
		"--device", serviceDeviceFixture, "--new-package-id", "org.example.nextapp", "--yes")
	if code != 0 {
		t.Fatalf("pending rollback-and-retry rotate failed: exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if postCalls != 1 {
		t.Fatalf("expected 1 POST rotate call after restoring old binding, got %d", postCalls)
	}
	reconciled, err = readLocalServiceDefinition(app, auth, serviceIDFixture)
	if err != nil {
		t.Fatalf("read rotated service definition: %v", err)
	}
	if reconciled.SigningKeyRotationPending || reconciled.PendingPreviousBinding != nil || reconciled.SigningKeyID != lineageNextKeyFixture || reconciled.AndroidPackageID != "org.example.nextapp" {
		t.Fatalf("post-retry definition = %#v", reconciled)
	}
}

// createExpiredAndroidSigningBundle generates a real Android keystore whose
// self-signed certificate already expired, mirroring a long-lived lineage
// root whose validity has passed.
func createExpiredAndroidSigningBundle(t *testing.T, ctx context.Context, directory, alias string) androidSigningBundle {
	t.Helper()
	bundle, err := createAndroidSigningBundle(ctx, directory, alias)
	if err != nil {
		t.Fatalf("create Android bundle: %v", err)
	}
	password, err := readPrivateSecretFile(bundle.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(password)
	keytool, err := exec.LookPath("keytool")
	if err != nil {
		t.Skip("JDK keytool is not installed")
	}
	if err := os.Remove(bundle.KeystorePath); err != nil {
		t.Fatal(err)
	}
	cmdCtx, cancel := context.WithTimeout(ctx, androidSigningTimeout)
	defer cancel()
	command := exec.CommandContext(cmdCtx, keytool,
		"-genkeypair",
		"-keystore", bundle.KeystorePath,
		"-storetype", "PKCS12",
		"-alias", alias,
		"-keyalg", "RSA",
		"-keysize", "2048",
		"-validity", "1",
		"-startdate", "2020/01/01 00:00:00",
		"-dname", "CN=FDE2E Hive Expired Signing",
		"-storepass:env", androidPasswordEnv,
		"-keypass:env", androidPasswordEnv,
		"-noprompt",
	)
	command.Env = signingCommandEnv(androidPasswordEnv, string(password))
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if err := command.Run(); err != nil {
		t.Fatalf("keytool failed to generate an expired Android keystore: %v", err)
	}
	if err := chmodRegularFile(bundle.KeystorePath, 0o600); err != nil {
		t.Fatal(err)
	}
	if _, err := inspectAndroidSigningBundle(ctx, bundle); err == nil {
		t.Fatal("expired test Android keystore unexpectedly passed active certificate validation")
	}
	return bundle
}

func extendAndroidLineage(t *testing.T, tool, previousPath, outPath string, oldSigner, newSigner androidSigningBundle) {
	t.Helper()
	oldPassword, err := readPrivateSecretFile(oldSigner.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(oldPassword)
	newPassword, err := readPrivateSecretFile(newSigner.PasswordPath)
	if err != nil {
		t.Fatal(err)
	}
	defer zeroSigningSecret(newPassword)
	ctx, cancel := context.WithTimeout(context.Background(), androidSigningTimeout)
	defer cancel()
	args := []string{"rotate"}
	if previousPath != "" {
		args = append(args, "--in", previousPath)
	}
	args = append(args, "--out", outPath,
		"--old-signer", "--ks", oldSigner.KeystorePath, "--ks-pass", "env:HIVE_ANDROID_OLD_PASSWORD", "--key-pass", "env:HIVE_ANDROID_OLD_PASSWORD",
		"--new-signer", "--ks", newSigner.KeystorePath, "--ks-pass", "env:HIVE_ANDROID_NEW_PASSWORD", "--key-pass", "env:HIVE_ANDROID_NEW_PASSWORD",
	)
	command := exec.CommandContext(ctx, tool, args...)
	command.Env = signingCommandEnvWithSecrets(map[string]string{
		"HIVE_ANDROID_OLD_PASSWORD": string(oldPassword),
		"HIVE_ANDROID_NEW_PASSWORD": string(newPassword),
	})
	command.Stdout, command.Stderr = io.Discard, io.Discard
	if err := command.Run(); err != nil {
		t.Fatalf("apksigner rotate: %v", err)
	}
	if err := chmodRegularFile(outPath, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestServiceKeyRotateLineageAcceptsExpiredHostedHistoricalKey(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	if _, err := exec.LookPath("keytool"); err != nil {
		t.Skip("JDK keytool is not installed")
	}
	tool, err := findInstalledApksigner()
	if err != nil {
		t.Skip("Android SDK apksigner is not installed")
	}
	t.Setenv("PATH", filepath.Dir(tool)+string(os.PathListSeparator)+os.Getenv("PATH"))

	rootSigner := createExpiredAndroidSigningBundle(t, context.Background(), filepath.Join(root, "root-key"), "root")
	currentSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "current-key"), "current")
	if err != nil {
		t.Fatalf("create current Android key: %v", err)
	}
	nextSigner, err := createAndroidSigningBundle(context.Background(), filepath.Join(root, "next-key"), "next")
	if err != nil {
		t.Fatalf("create next Android key: %v", err)
	}
	previousLineage := filepath.Join(root, "release-lineage.bin")
	extendAndroidLineage(t, tool, "", previousLineage, rootSigner, currentSigner)
	extendedLineage := filepath.Join(root, "release-lineage-extended.bin")
	extendAndroidLineage(t, tool, previousLineage, extendedLineage, currentSigner, nextSigner)

	keyMetadata := make(map[string]signingKeyMetadata)
	var rotationRequest map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-keys":
			items := make([]signingKeyMetadata, 0, len(keyMetadata))
			for _, metadata := range keyMetadata {
				items = append(items, metadata)
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(map[string]any{"items": items})
		case r.Method == http.MethodGet && strings.HasPrefix(r.URL.Path, "/api/service-keys/"):
			id := strings.TrimPrefix(r.URL.Path, "/api/service-keys/")
			metadata, ok := keyMetadata[id]
			if !ok {
				http.NotFound(w, r)
				return
			}
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(metadata)
		case r.Method == http.MethodPost && r.URL.Path == "/api/services/"+serviceIDFixture+"/signing-key":
			if err := json.NewDecoder(r.Body).Decode(&rotationRequest); err != nil {
				t.Errorf("decode signing key rotation: %v", err)
			}
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	t.Setenv("HOME", root)
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{
		ID: serviceDeviceFixture, Name: "android-signer", Group: "default", Secret: "provider-device-secret", Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}

	// The lineage root was registered by another provider, pulled through
	// Hive encrypted custody (local record carries this device), and its
	// certificate is already expired.
	expiredRootMetadata := storeAndroidTestSigningKeyWithExpiry(t, app, lineageRootKeyFixture, rootSigner, serviceDeviceFixture, "default", server.URL, true)
	expiredRootMetadata.ProviderID = "01960000-0000-7000-8000-000000000999"
	expiredRootMetadata.CustodyMode = "hive_encrypted"
	keyMetadata[lineageRootKeyFixture] = expiredRootMetadata
	keyMetadata[serviceKeyFixture] = storeAndroidTestSigningKey(t, app, serviceKeyFixture, currentSigner, serviceDeviceFixture, "default", server.URL)
	// The rotation target is also a same-group hosted key originally registered
	// by another provider, mirroring `service key pull` on the new provider.
	nextMetadata := storeAndroidTestSigningKey(t, app, lineageNextKeyFixture, nextSigner, serviceDeviceFixture, "default", server.URL)
	nextMetadata.ProviderID = "01960000-0000-7000-8000-000000000998"
	nextMetadata.CustodyMode = "hive_encrypted"
	keyMetadata[lineageNextKeyFixture] = nextMetadata
	if expiredRootMetadata.ValidUntil == nil || !expiredRootMetadata.ValidUntil.Before(time.Now()) {
		t.Fatalf("historical fixture key is not expired: %#v", expiredRootMetadata)
	}
	if expiredRootMetadata.ProviderID == serviceDeviceFixture || expiredRootMetadata.CustodyMode != "hive_encrypted" {
		t.Fatalf("historical fixture key is not hosted custody: %#v", expiredRootMetadata)
	}

	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	serviceDir := filepath.Join(filepath.Dir(servicePath), serviceIDFixture)
	if _, err := ensurePrivateSigningDirectory(serviceDir); err != nil {
		t.Fatal(err)
	}
	previousLineageFile := "android-lineage-before-rotation.bin"
	if err := copyImportedKeystore(previousLineage, filepath.Join(serviceDir, previousLineageFile)); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Name: "android-release", Group: "default", Preset: "android-sign", DeviceID: serviceDeviceFixture,
		SigningKeyID: serviceKeyFixture, AndroidPackageID: "org.example.hivetest", AndroidLineageFile: previousLineageFile,
		AndroidLineageRootID: lineageRootKeyFixture, AndroidLineageKeyIDs: []string{lineageRootKeyFixture}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI(t, app, "", "service", "key", "rotate", serviceIDFixture, lineageNextKeyFixture,
		"--device", serviceDeviceFixture, "--lineage", extendedLineage, "--yes")
	if code != 0 {
		t.Fatalf("CLI lineage rotation with expired hosted history exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	lineageIDs, ok := rotationRequest["androidLineageKeyIds"].([]any)
	if rotationRequest["previousKeyId"] != serviceKeyFixture || rotationRequest["signingKeyId"] != lineageNextKeyFixture ||
		rotationRequest["androidRotationMode"] != "lineage" || !ok || len(lineageIDs) != 2 ||
		lineageIDs[0] != lineageRootKeyFixture || lineageIDs[1] != serviceKeyFixture {
		t.Fatalf("CLI lineage rotation request = %#v", rotationRequest)
	}
}
