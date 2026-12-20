package cmd

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"math/big"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/coder/websocket"
	"github.com/jixoai/fde2e-hive/cli/internal/apiclient"
	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
	"github.com/pion/webrtc/v4"
)

const (
	serviceDeviceFixture  = "11111111-2222-3333-4444-555555555555"
	serviceIDFixture      = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"
	serviceKeyFixture     = "bbbbbbbb-cccc-dddd-eeee-ffffffffffff"
	lineageRootKeyFixture = "cccccccc-1111-2222-3333-444444444444"
	lineageNextKeyFixture = "dddddddd-1111-2222-3333-444444444444"
)

func TestDeviceBindStoresSecretWithoutPrintingIt(t *testing.T) {
	const secret = "one-time-device-secret-must-not-leak"
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		var body map[string]any
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode body: %v", err)
		}
		if body["name"] != "builder" || body["group"] != "default" {
			t.Errorf("body = %#v", body)
		}
		writeJSON(w, http.StatusOK, `{"device":{"id":"`+serviceDeviceFixture+`","name":"builder","group":"default"},"secret":"`+secret+`"}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "device", "bind", "--name", "builder")
	if code != 0 {
		t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, secret) {
		t.Fatal("one-time device credential leaked to command output")
	}
	if !strings.Contains(stdout, serviceDeviceFixture) || !strings.Contains(stdout, "credentialStored") && !strings.Contains(stdout, "stored locally") {
		t.Fatalf("successful bind output did not confirm safe storage:\n%s", stdout)
	}
	path, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(path)
	if err != nil {
		t.Fatalf("read stored credential: %v", err)
	}
	if device.Secret != secret || device.Origin == "" {
		t.Fatalf("stored device = %#v", device)
	}
	info, err := os.Stat(path)
	if err != nil {
		t.Fatal(err)
	}
	if !privateFileIsProtected(info, path) {
		t.Errorf("credential is not protected for the current user: %v", info.Mode())
	}
	if _, err := os.Stat(filepath.Dir(path)); err != nil {
		t.Fatal(err)
	}
}

func TestDeviceCredentialRotatePersistsNewSecretOnlyLocally(t *testing.T) {
	const oldSecret = "old-device-secret"
	const newSecret = "new-device-secret-not-for-output"
	var rotationKey string
	var requests int
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/devices/"+serviceDeviceFixture+"/rotate-secret" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if r.Header.Get("X-Hive-Device") != "" {
			t.Error("credential rotation must use the account session, not the expiring device secret")
		}
		key := r.Header.Get("Idempotency-Key")
		if key == "" || len(key) < 16 || len(key) > 128 {
			t.Errorf("credential rotation Idempotency-Key is invalid: %q", key)
		}
		if requests == 0 {
			rotationKey = key
		} else if key != rotationKey {
			t.Errorf("retry changed rotation key from %q to %q", rotationKey, key)
		}
		requests++
		if requests == 1 {
			writeJSON(w, http.StatusServiceUnavailable, `{"code":"E_UNAVAILABLE","message":"simulated lost response"}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"device":{"id":"`+serviceDeviceFixture+`","name":"provider","group":"default","secretExpiresAt":"2027-03-18T00:00:00Z","previousSecretExpiresAt":"2026-12-18T01:00:00Z"},"secret":"`+newSecret+`"}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{
		ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: oldSecret, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, app, "", "device", "rotate-credential", serviceDeviceFixture, "--yes")
	if code == 0 {
		t.Fatalf("first rotation should report uncertain network response: stdout=%s stderr=%s", stdout, stderr)
	}
	pending, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	if pending.Secret != oldSecret || pending.CredentialRotationKey == "" || pending.CredentialRotationKey != rotationKey {
		t.Fatalf("uncertain rotation did not persist only the retry key: %#v header=%q", pending, rotationKey)
	}
	code, stdout, stderr = runCLI(t, app, "", "device", "rotate-credential", serviceDeviceFixture, "--yes")
	if code != 0 {
		t.Fatalf("rotate credential exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if strings.Contains(stdout+stderr, newSecret) {
		t.Fatal("rotated device credential leaked to command output")
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	if device.Secret != newSecret || device.CredentialRotationKey != "" || requests != 2 {
		t.Fatalf("stored device secret=%q, want the rotated credential", device.Secret)
	}
	info, err := os.Stat(devicePath)
	if err != nil || !privateFileIsProtected(info, devicePath) {
		t.Fatalf("rotated credential file is not protected: %v, %v", info, err)
	}
}

func TestServiceAddKeepsCommandLocalAndUsesDeviceCredential(t *testing.T) {
	const deviceSecret = "device-secret-for-test"
	var requestBody map[string]any
	var requestDeviceSecret string
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/services" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		requestDeviceSecret = r.Header.Get("X-Hive-Device")
		if err := json.NewDecoder(r.Body).Decode(&requestBody); err != nil {
			t.Errorf("decode body: %v", err)
		}
		writeJSON(w, http.StatusOK, `{"id":"`+serviceIDFixture+`","name":"build","group":"default","providerId":"`+serviceDeviceFixture+`","preset":"command","online":false}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{
		ID: serviceDeviceFixture, Name: "builder", Group: "default", Secret: deviceSecret, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI(t, app, "", "service", "add", "build", "--group=default", "--allow-device", "22222222-3333-4444-5555-666666666666", `node "my server.js" --quiet`)
	if code != 0 {
		t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if requestDeviceSecret != deviceSecret {
		t.Fatalf("X-Hive-Device = %q", requestDeviceSecret)
	}
	if requestBody["name"] != "build" || requestBody["group"] != "default" || requestBody["preset"] != "command" {
		t.Errorf("request metadata = %#v", requestBody)
	}
	if _, exists := requestBody["command"]; exists {
		t.Fatal("local command was sent to Hive")
	}
	if _, exists := requestBody["argv"]; exists {
		t.Fatal("local argv was sent to Hive")
	}
	if strings.Contains(stdout+stderr, "my server.js") || strings.Contains(stdout+stderr, "--quiet") {
		t.Fatal("local command was printed")
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	data, err := os.ReadFile(servicePath)
	if err != nil {
		t.Fatal(err)
	}
	var definition localServiceDefinition
	if err := json.Unmarshal(data, &definition); err != nil {
		t.Fatal(err)
	}
	want := []string{"node", "my server.js", "--quiet"}
	if strings.Join(definition.Command, "\x00") != strings.Join(want, "\x00") {
		t.Errorf("stored argv = %#v, want %#v", definition.Command, want)
	}
	info, err := os.Stat(servicePath)
	if err != nil {
		t.Fatal(err)
	}
	if !privateFileIsProtected(info, servicePath) {
		t.Errorf("service definition is not protected for the current user: %v", info.Mode())
	}
}

func TestSigningServiceAddReferencesProviderLocalKeyID(t *testing.T) {
	const deviceSecret = "signing-device-secret"
	cert, certPEM := createSigningTestCertificate(t)
	for _, kind := range []string{"android", "apple"} {
		t.Run(kind, func(t *testing.T) {
			root := t.TempDir()
			toolDir := filepath.Join(root, "tools")
			if err := os.Mkdir(toolDir, 0o700); err != nil {
				t.Fatal(err)
			}
			certPath := filepath.Join(root, "public-cert.pem")
			if err := os.WriteFile(certPath, certPEM, 0o600); err != nil {
				t.Fatal(err)
			}
			if kind == "android" {
				writeSigningTool(t, toolDir, "keytool", `
if [ "$1" = '-J-Duser.language=en' ]; then printf 'Entry type: PrivateKeyEntry\n'; exit 0; fi
if [ "$1" = '-exportcert' ]; then cat "$HOME/public-cert.pem"; exit 0; fi
exit 2
`)
			} else {
				sha1Fingerprint := sha1.Sum(cert.Raw)
				writeSigningTool(t, toolDir, "security", `
if [ "$1" = find-identity ]; then
  printf '  1) `+hex.EncodeToString(sha1Fingerprint[:])+` "Developer ID Application: Example"\n'
  printf '  1 valid identities found\n'
  exit 0
fi
if [ "$1" = find-certificate ]; then cat "$HOME/public-cert.pem"; exit 0; fi
exit 2
`)
				oldGOOS := runtimeGOOS
				runtimeGOOS = func() string { return "darwin" }
				defer func() { runtimeGOOS = oldGOOS }()
			}
			t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
			t.Setenv("HOME", root)
			var request map[string]any
			localMetadata := signingKeyMetadata{
				ID: serviceKeyFixture, Name: "release-key", Group: "default", ProviderID: serviceDeviceFixture,
				Kind: kind, Fingerprint: certificateSHA256(cert), FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter),
			}
			remoteMetadata := localMetadata
			app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				switch {
				case r.Method == http.MethodGet && (r.URL.Path == "/api/service-keys" || r.URL.Path == "/api/service-keys/"+serviceKeyFixture):
					if r.Header.Get("X-Hive-Device") != deviceSecret {
						t.Errorf("X-Hive-Device = %q", r.Header.Get("X-Hive-Device"))
					}
					w.Header().Set("Content-Type", "application/json")
					if r.URL.Path == "/api/service-keys" {
						_ = json.NewEncoder(w).Encode(map[string]any{"items": []signingKeyMetadata{remoteMetadata}})
					} else {
						_ = json.NewEncoder(w).Encode(remoteMetadata)
					}
				case r.Method == http.MethodPost && r.URL.Path == "/api/services":
					if r.Header.Get("X-Hive-Device") != deviceSecret {
						t.Errorf("X-Hive-Device = %q", r.Header.Get("X-Hive-Device"))
					}
					if err := json.NewDecoder(r.Body).Decode(&request); err != nil {
						t.Errorf("decode request: %v", err)
					}
					writeJSON(w, http.StatusOK, `{"id":"`+serviceIDFixture+`","name":"sign","group":"default","providerId":"`+serviceDeviceFixture+`","preset":"`+kind+`-sign","online":false}`)
				default:
					t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
					http.NotFound(w, r)
				}
			}))
			devicePath, _ := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
			if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "builder", Group: "default", Secret: deviceSecret, Origin: server.URL}); err != nil {
				t.Fatal(err)
			}
			localKey := localSigningKey{
				ID: serviceKeyFixture, Name: localMetadata.Name, Group: localMetadata.Group, ProviderID: localMetadata.ProviderID,
				Kind: kind, Fingerprint: localMetadata.Fingerprint, FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter), Origin: server.URL,
			}
			keysRoot, err := privateServiceDir(app, "default", "keys")
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(keysRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(keysRoot, 0o700); err != nil {
				t.Fatal(err)
			}
			keyDir, err := privateSigningKeyDirectory(app, "default", serviceKeyFixture)
			if err != nil {
				t.Fatal(err)
			}
			if err := os.MkdirAll(keyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if err := os.Chmod(keyDir, 0o700); err != nil {
				t.Fatal(err)
			}
			if kind == "android" {
				if err := writePrivateJSON(filepath.Join(keyDir, "placeholder.json"), map[string]any{"unused": true}); err != nil {
					t.Fatal(err)
				}
				if err := os.Remove(filepath.Join(keyDir, "placeholder.json")); err != nil {
					t.Fatal(err)
				}
				writePrivateTestFile(t, filepath.Join(keyDir, androidKeystoreFile), []byte("local-pkcs12"))
				writePrivateTestFile(t, filepath.Join(keyDir, androidPasswordFile), []byte("local-keystore-{{SECRET_hgtiwmle}}-long-enough"))
				localKey.Android = &localAndroidSigningKey{KeystoreFile: androidKeystoreFile, PasswordFile: androidPasswordFile, Alias: "release"}
			} else {
				sha1Fingerprint := sha1.Sum(cert.Raw)
				localKey.Apple = &localAppleSigningKey{Identity: strings.ToUpper(hex.EncodeToString(sha1Fingerprint[:]))}
			}
			keyFile, _ := privateServiceFile(app, "default", "keys", serviceKeyFixture)
			if err := writePrivateJSON(keyFile, localKey); err != nil {
				t.Fatal(err)
			}
			serviceArgs := []string{"service", "add", "sign", "--preset", kind + "-sign", "--key-id", serviceKeyFixture,
				"--allow-device", "22222222-2222-3333-4444-555555555555"}
			if kind == "android" {
				missingPackageArgs := append(append([]string(nil), serviceArgs...), "--package-id", "")
				missingCode, _, missingErr := runCLI(t, app, "", missingPackageArgs...)
				if missingCode == 0 || !strings.Contains(missingErr, "--package-id") {
					t.Fatalf("Android service without package ID exit=%d stderr=%s", missingCode, missingErr)
				}
				serviceArgs = append(serviceArgs, "--package-id", "org.example.release")
			}
			code, stdout, stderr := runCLI(t, app, "", serviceArgs...)
			if code != 0 {
				t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
			}
			if request["signingKeyId"] != serviceKeyFixture || request["preset"] != kind+"-sign" {
				t.Fatalf("service request = %#v", request)
			}
			if kind == "android" && request["androidPackageId"] != "org.example.release" {
				t.Fatalf("Android service package ID request = %#v", request)
			}
			for _, secretField := range []string{"command", "argv", "alias", "keystore", "password", "passwordFile", "identity", "notaryProfile", "privateKey", "certificate", "localPath"} {
				if _, ok := request[secretField]; ok {
					t.Errorf("server request leaked local signing field %q: %#v", secretField, request)
				}
			}
			encodedRequest, _ := json.Marshal(request)
			if strings.Contains(string(encodedRequest), root) || strings.Contains(string(encodedRequest), "local-keystore") || strings.Contains(string(encodedRequest), "Developer ID Application") {
				t.Fatalf("server request leaked local key data: %s", encodedRequest)
			}
			servicePath, _ := privateServiceFile(app, "default", "services", serviceIDFixture)
			data, err := os.ReadFile(servicePath)
			if err != nil {
				t.Fatal(err)
			}
			var definition localServiceDefinition
			if err := json.Unmarshal(data, &definition); err != nil {
				t.Fatal(err)
			}
			if definition.Preset != kind+"-sign" || definition.SigningKeyID != serviceKeyFixture || definition.AndroidPackageID != map[bool]string{true: "org.example.release"}[kind == "android"] || definition.AndroidBundle != nil || definition.AppleIdentity != "" || definition.NotaryProfile != "" || len(definition.Command) != 0 {
				t.Fatalf("local service definition = %#v", definition)
			}
			if strings.Contains(string(data), root) || strings.Contains(string(data), "Developer ID Application") {
				t.Fatalf("service definition stored an identity name or filesystem path: %s", data)
			}
			revokedAt := time.Now().UTC()
			remoteMetadata.RevokedAt = &revokedAt
			code, _, _ = runCLI(t, app, "", "service", "key", "verify", serviceKeyFixture)
			if code == 0 {
				t.Fatal("key verification accepted a revoked Hive key")
			}
			remoteMetadata.RevokedAt = nil
			remoteMetadata.Fingerprint = strings.Repeat("0", 64)
			code, _, _ = runCLI(t, app, "", "service", "key", "verify", serviceKeyFixture)
			if code == 0 {
				t.Fatal("key verification accepted a Hive/local fingerprint mismatch")
			}
			remoteMetadata.Fingerprint = localMetadata.Fingerprint
			remoteMetadata.ValidUntil = timePointer(time.Now().Add(-time.Hour))
			code, _, _ = runCLI(t, app, "", "service", "key", "verify", serviceKeyFixture)
			if code == 0 {
				t.Fatal("key verification accepted an expired Hive key")
			}
		})
	}
}

func createSigningTestCertificate(t *testing.T) (*x509.Certificate, []byte) {
	t.Helper()
	key, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Second)
	template := &x509.Certificate{
		SerialNumber: big.NewInt(1234567), Subject: pkix.Name{CommonName: "Hive Signing Test"},
		NotBefore: now.Add(-time.Hour), NotAfter: now.AddDate(5, 0, 0),
		KeyUsage: x509.KeyUsageDigitalSignature, BasicConstraintsValid: true,
	}
	der, err := x509.CreateCertificate(rand.Reader, template, template, &key.PublicKey, key)
	if err != nil {
		t.Fatal(err)
	}
	cert, err := x509.ParseCertificate(der)
	if err != nil {
		t.Fatal(err)
	}
	return cert, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: der})
}

func TestServeAndroidSigningPresetDispatchesAndReportsVerifiedOutput(t *testing.T) {
	input := []byte("apk-input")
	inputHash := sha256.Sum256(input)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	cert, certPEM := createSigningTestCertificate(t)
	if err := os.WriteFile(filepath.Join(root, "public-cert.pem"), certPEM, 0o600); err != nil {
		t.Fatal(err)
	}
	writeSigningTool(t, toolDir, "keytool", `
if [ "$1" = '-J-Duser.language=en' ]; then printf 'Entry type: PrivateKeyEntry\n'; exit 0; fi
if [ "$1" = '-exportcert' ]; then
  [ -n "$HIVE_ANDROID_SIGNING_PASSWORD" ] || exit 19
  cat "$HOME/public-cert.pem"
  exit 0
fi
exit 22
`)
	writeSigningTool(t, toolDir, "apksigner", `
if [ "$1" = sign ]; then
  [ -n "$HIVE_ANDROID_SIGNING_PASSWORD" ] || exit 18
  shift
  output=''
  input=''
  while [ "$#" -gt 0 ]; do
    if [ "$1" = '--out' ]; then shift; output="$1"; else input="$1"; fi
    shift
  done
  [ -n "$output" ] && [ -f "$input" ] || exit 20
  cp "$input" "$output"
  exit $?
fi
if [ "$1" = verify ]; then printf 'Signer (minSdkVersion=24, maxSdkVersion=2147483647) certificate SHA-256 digest: `+certificateSHA256(cert)+`\n'; exit 0; fi
exit 21
`)
	writeSigningTool(t, toolDir, "apkanalyzer", `
if [ "$1" = manifest ] && [ "$2" = application-id ]; then printf 'org.example.hivetest\n'; exit 0; fi
exit 1
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	localMetadata := signingKeyMetadata{
		ID: serviceKeyFixture, Name: "release", Group: "default", ProviderID: serviceDeviceFixture,
		Kind: "android", Fingerprint: certificateSHA256(cert), FingerprintAlgorithm: "sha256", ValidUntil: timePointer(cert.NotAfter),
	}
	var reports []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-keys/"+serviceKeyFixture:
			w.Header().Set("Content-Type", "application/json")
			_ = json.NewEncoder(w).Encode(localMetadata)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-transfers/upload-sign":
			if r.URL.Query().Get("transport") == "p2p" {
				writeP2PFallback(t, w, r)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept upload websocket: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			if err := conn.Write(r.Context(), websocket.MessageBinary, input); err != nil {
				t.Errorf("write APK bytes: %v", err)
			}
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/service-jobs/") && strings.HasSuffix(r.URL.Path, "/report"):
			var report map[string]any
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
				t.Errorf("decode report: %v", err)
			}
			reports = append(reports, report)
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	devicePath, _ := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "signer", Group: "default", Secret: "sign-device", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	servicePath, _ := privateServiceFile(app, "default", "services", serviceIDFixture)
	keysRoot, err := privateServiceDir(app, "default", "keys")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(keysRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.Chmod(keysRoot, 0o700); err != nil {
		t.Fatal(err)
	}
	keyDir, err := privateSigningKeyDirectory(app, "default", serviceKeyFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.Mkdir(keyDir, 0o700); err != nil {
		t.Fatal(err)
	}
	keystorePath := filepath.Join(keyDir, androidKeystoreFile)
	passwordPath := filepath.Join(keyDir, androidPasswordFile)
	writePrivateTestFile(t, keystorePath, []byte("keystore"))
	writePrivateTestFile(t, passwordPath, []byte("correct horse battery staple"))
	keyRecord := localSigningKey{
		ID: serviceKeyFixture, Name: "release", Group: "default", ProviderID: serviceDeviceFixture,
		Kind: "android", Fingerprint: localMetadata.Fingerprint, FingerprintAlgorithm: "sha256", ValidUntil: localMetadata.ValidUntil, Origin: server.URL,
		Android: &localAndroidSigningKey{KeystoreFile: androidKeystoreFile, PasswordFile: androidPasswordFile, Alias: "release"},
	}
	keyPath, _ := privateServiceFile(app, "default", "keys", serviceKeyFixture)
	if err := writePrivateJSON(keyPath, keyRecord); err != nil {
		t.Fatal(err)
	}
	definition := localServiceDefinition{
		ID: serviceIDFixture, Name: "sign", Group: "default", Preset: "android-sign", DeviceID: serviceDeviceFixture,
		SigningKeyID: serviceKeyFixture, AndroidPackageID: "org.example.hivetest", Origin: server.URL,
	}
	if err := writePrivateJSON(servicePath, definition); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, _ := readLocalDevice(devicePath)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	localMetadata.RevokedAt = timePointer(time.Now())
	verificationErr := processPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		Type: "job", JobID: "bbbbbbbb-cccc-dddd-eeee-ffffffffffff", TransferID: "upload-sign", ServiceID: serviceIDFixture,
		Preset: "android-sign", AndroidPackageID: "org.example.hivetest", SigningKeyID: serviceKeyFixture, LeaseToken: "revoked-key-lease",
		InputPresent: true, InputBytes: int64(len(input)), InputSHA256: hex.EncodeToString(inputHash[:]), InputFormat: "apk",
	}, app)
	if verificationErr == nil {
		t.Fatal("provider accepted a signing job with a revoked Hive key")
	}
	if len(reports) != 1 || reports[0]["action"] != "failed" || reports[0]["failure"] != "signing_failed" {
		t.Fatalf("revoked signing key report = %#v, want terminal signing_failed", reports)
	}
	workDir, _ := privateServiceDir(app, "default", "jobs")
	if _, err := os.Lstat(filepath.Join(workDir, "bbbbbbbb-cccc-dddd-eeee-ffffffffffff.output")); !os.IsNotExist(err) {
		t.Fatalf("revoked-key job published or retained an output, stat error=%v", err)
	}
	reports = nil
	localMetadata.RevokedAt = nil
	err = processPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		Type: "job", JobID: serviceIDFixture, TransferID: "upload-sign", ServiceID: serviceIDFixture,
		Preset: "android-sign", AndroidPackageID: "org.example.hivetest", SigningKeyID: serviceKeyFixture,
		LeaseToken:   "sign-lease-token",
		InputPresent: true,
		InputBytes:   int64(len(input)), InputSHA256: hex.EncodeToString(inputHash[:]), InputFormat: "apk",
	}, app)
	if err != nil {
		t.Fatalf("process Android signing job: %v", err)
	}
	if len(reports) != 2 || reports[0]["action"] != "accepted" || reports[1]["action"] != "succeeded" {
		t.Fatalf("reports = %#v", reports)
	}
	outputPath := filepath.Join(workDir, serviceIDFixture+".output")
	output, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(output) != string(input) {
		t.Fatalf("signed output = %q, want copied test APK %q", output, input)
	}
}

func TestParseLocalCommandDoesNotExpandShellSyntax(t *testing.T) {
	got, err := parseLocalCommand([]string{`node "a b.js"; echo $HOME`})
	if err != nil {
		t.Fatal(err)
	}
	want := []string{"node", "a b.js;", "echo", "$HOME"}
	if strings.Join(got, "\x00") != strings.Join(want, "\x00") {
		t.Fatalf("argv = %#v, want %#v", got, want)
	}
}

func TestParsePrivateServiceUseArgsRejectsEmptyOptionValues(t *testing.T) {
	for _, args := range [][]string{
		{"build", "--input", ""},
		{"build", "--input="},
		{"build", "--device", ""},
		{"build", "--device="},
	} {
		t.Run(strings.Join(args, "_"), func(t *testing.T) {
			if _, _, _, _, err := parsePrivateServiceUseArgs(nil, args); err == nil {
				t.Fatalf("parsePrivateServiceUseArgs(%q) accepted an empty option value", args)
			}
		})
	}
}

func TestDeviceRevokeRemovesLocalCredentialAfterConfirmation(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/api/devices/"+serviceDeviceFixture {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: "secret", Origin: "http://example.test"}); err != nil {
		t.Fatal(err)
	}

	code, _, stderr := runCLI(t, app, "", "device", "revoke", serviceDeviceFixture, "--yes")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if _, err := os.Stat(devicePath); !os.IsNotExist(err) {
		t.Fatalf("credential file still exists (stat error %v)", err)
	}
	if strings.Contains(stderr, "secret") {
		t.Fatalf("credential leaked in stderr: %s", stderr)
	}
}

func TestDeviceAndServiceListAndServiceRemove(t *testing.T) {
	const deviceSecret = "device-secret-for-list-test"
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/devices":
			writeJSON(w, http.StatusOK, `{"items":[{"id":"`+serviceDeviceFixture+`","name":"builder","group":"default"}]}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/services":
			if got := r.Header.Get("X-Hive-Device"); got != deviceSecret {
				t.Errorf("X-Hive-Device = %q", got)
			}
			writeJSON(w, http.StatusOK, `{"items":[{"id":"`+serviceIDFixture+`","name":"build","group":"default","providerId":"`+serviceDeviceFixture+`","preset":"command","online":true}]}`)
		case r.Method == http.MethodDelete && r.URL.Path == "/api/services/"+serviceIDFixture:
			if got := r.Header.Get("X-Hive-Device"); got != deviceSecret {
				t.Errorf("X-Hive-Device = %q", got)
			}
			w.WriteHeader(http.StatusNoContent)
		default:
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{
		ID: serviceDeviceFixture, Name: "builder", Group: "default", Secret: deviceSecret, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Name: "build", Group: "default", Preset: "command", DeviceID: serviceDeviceFixture,
		Command: []string{"node", "build.js"}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI(t, app, "", "device", "list", "-o", "json")
	if code != 0 || !strings.Contains(stdout, serviceDeviceFixture) {
		t.Fatalf("device list exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr = runCLI(t, app, "", "service", "list", "--device", serviceDeviceFixture, "-o", "json")
	if code != 0 || !strings.Contains(stdout, serviceIDFixture) {
		t.Fatalf("service list exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	code, _, stderr = runCLI(t, app, "", "service", "remove", serviceIDFixture, "--device", serviceDeviceFixture, "--yes")
	if code != 0 {
		t.Fatalf("service remove exit = %d\nstderr=%s", code, stderr)
	}
	if _, err := os.Stat(servicePath); !os.IsNotExist(err) {
		t.Fatalf("local service definition still exists (stat error %v)", err)
	}
}

func TestServiceUseStreamsInputAndReturnsJobID(t *testing.T) {
	inputData := []byte("apk bytes over websocket")
	inputHash := sha256.Sum256(inputData)
	var uploaded []byte
	const idempotencyKey = "use-retry-0123456789"
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services":
			writeJSON(w, http.StatusOK, `{"items":[{"id":"`+serviceIDFixture+`","name":"sign","group":"default","providerId":"provider-1","preset":"command","online":true}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
			}
			if body["serviceId"] != serviceIDFixture || body["inputBytes"] != float64(len(inputData)) || body["inputSha256"] != hex.EncodeToString(inputHash[:]) {
				t.Errorf("job body = %#v", body)
			}
			if _, found := body["command"]; found {
				t.Error("local executable leaked in job request")
			}
			if body["idempotencyKey"] != idempotencyKey {
				t.Errorf("job idempotency key = %v, want %q", body["idempotencyKey"], idempotencyKey)
			}
			if got, ok := body["args"].([]any); !ok || len(got) != 2 || got[0] != "--profile=release" || got[1] != "literal $HOME; echo unsafe" {
				t.Errorf("job args = %#v", body["args"])
			}
			writeJSON(w, http.StatusCreated, `{"job":{"id":"`+serviceIDFixture+`","state":"uploading","serviceId":"`+serviceIDFixture+`"},"uploadTransferId":"upload-transfer-1"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-jobs/"+serviceIDFixture:
			if got := r.Header.Get("X-Hive-Device"); got == "" {
				t.Errorf("acceptance poll used the wrong device credential")
			}
			writeJSON(w, http.StatusOK, `{"id":"`+serviceIDFixture+`","state":"running"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-transfers/upload-transfer-1":
			if r.URL.Query().Get("transport") == "p2p" {
				writeP2PFallback(t, w, r)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept websocket: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			for {
				typ, frame, err := conn.Read(r.Context())
				if err != nil {
					if websocket.CloseStatus(err) != websocket.StatusNormalClosure {
						t.Errorf("read upload: %v", err)
					}
					break
				}
				if typ != websocket.MessageBinary {
					t.Errorf("upload frame type = %v", typ)
				}
				uploaded = append(uploaded, frame...)
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	path := filepath.Join(t.TempDir(), "input.apk")
	if err := os.WriteFile(path, inputData, 0o600); err != nil {
		t.Fatal(err)
	}
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "caller", Group: "default", Secret: "caller-device-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, app, "", "service", "use", "sign", "--input", path, "--device", serviceDeviceFixture,
		"--idempotency-key", idempotencyKey, "--", "--profile=release", `literal $HOME; echo unsafe`)
	if code != 0 {
		t.Fatalf("exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, serviceIDFixture) {
		t.Fatalf("job id missing from output: %s", stdout)
	}
	if string(uploaded) != string(inputData) {
		t.Fatalf("uploaded bytes = %q", uploaded)
	}
}

func TestServiceUseCommandWithoutInputCreatesJobWithoutTransfer(t *testing.T) {
	const deviceSecret = "no-input-caller-secret"
	emptyHash := sha256.Sum256(nil)
	var created int
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services":
			writeJSON(w, http.StatusOK, `{"items":[{"id":"`+serviceIDFixture+`","name":"echo","group":"default","providerId":"provider-1","preset":"command","online":true}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode body: %v", err)
			}
			if body["serviceId"] != serviceIDFixture || body["inputPresent"] != false || body["inputBytes"] != float64(0) || body["inputSha256"] != hex.EncodeToString(emptyHash[:]) || body["inputFormat"] != "bin" {
				t.Errorf("no-input job body = %#v", body)
			}
			got, ok := body["args"].([]any)
			if created == 0 && (!ok || len(got) != 3 || got[0] != "--some=release" || got[1] != "--label" || got[2] != "literal $HOME; echo unsafe") || created > 0 && ok && len(got) != 0 {
				t.Errorf("job args = %#v", body["args"])
			}
			created++
			writeJSON(w, http.StatusCreated, `{"job":{"id":"`+serviceIDFixture+`","state":"uploading","serviceId":"`+serviceIDFixture+`"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-jobs/"+serviceIDFixture:
			if got := r.Header.Get("X-Hive-Device"); got != deviceSecret {
				t.Errorf("acceptance poll X-Hive-Device = %q", got)
			}
			writeJSON(w, http.StatusOK, `{"id":"`+serviceIDFixture+`","state":"running"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI(t, app, "", "service", "use", "echo", "--device", serviceDeviceFixture, "-o", "json", "--some=release", "--label", `literal $HOME; echo unsafe`)
	if code != 0 || created != 1 || !strings.Contains(stdout, serviceIDFixture) {
		t.Fatalf("exit = %d created=%d\nstdout=%s\nstderr=%s", code, created, stdout, stderr)
	}
	code, stdout, stderr = runCLI(t, app, "", "service", "use", "echo", "--device", serviceDeviceFixture)
	if code != 0 || created != 2 || !strings.Contains(stdout, serviceIDFixture) {
		t.Fatalf("zero-argument use exit=%d created=%d stdout=%s stderr=%s", code, created, stdout, stderr)
	}
}

func TestServiceStatusUsesCallerDeviceCredential(t *testing.T) {
	const deviceSecret = "status-device-secret"
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/service-jobs/"+serviceIDFixture {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
		}
		if got := r.Header.Get("X-Hive-Device"); got != deviceSecret {
			t.Errorf("X-Hive-Device = %q", got)
		}
		writeJSON(w, http.StatusOK, `{"id":"`+serviceIDFixture+`","serviceName":"sign","state":"running","inputBytes":1,"inputSha256":"abc"}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	code, stdout, stderr := runCLI(t, app, "", "service", "status", serviceIDFixture, "--device", serviceDeviceFixture)
	if code != 0 || !strings.Contains(stdout, "running") {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

func TestServiceUseAcceptanceReturnsFailureForTerminalFailedJob(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/service-jobs/failed-job" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("X-Hive-Device"); got != "caller-device-secret" {
			t.Errorf("X-Hive-Device = %q", got)
		}
		writeJSON(w, http.StatusOK, `{"id":"failed-job","state":"failed","failure":"signing_failed"}`)
	}))
	defer server.Close()
	client := apiclient.New(server.URL, "cli-token", server.Client(), "test")
	state, err := waitPrivateServiceAcceptance(context.Background(), client, &localServiceDevice{Secret: "caller-device-secret"}, "failed-job")
	if err == nil || !strings.Contains(err.Error(), "signing_failed") || state != "" {
		t.Fatalf("terminal failed acceptance returned state=%q error=%v", state, err)
	}
}

func TestServiceUseTerminalFailureReturnsNonzeroExit(t *testing.T) {
	const deviceSecret = "failed-job-caller-secret"
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services":
			writeJSON(w, http.StatusOK, `{"items":[{"id":"`+serviceIDFixture+`","name":"echo","group":"default","providerId":"provider-1","preset":"command","online":true}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs":
			writeJSON(w, http.StatusCreated, `{"job":{"id":"failed-job","state":"uploading","serviceId":"`+serviceIDFixture+`"}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-jobs/failed-job":
			if got := r.Header.Get("X-Hive-Device"); got != deviceSecret {
				t.Errorf("acceptance poll X-Hive-Device = %q", got)
			}
			writeJSON(w, http.StatusOK, `{"id":"failed-job","state":"failed","failure":"signing_failed"}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI(t, app, "", "service", "use", "echo", "--device", serviceDeviceFixture)
	if code == 0 || !strings.Contains(stderr, "signing_failed") {
		t.Fatalf("terminal failed job exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
}

func TestRunServiceCommandWithOutputLimitKillsCommandTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test uses a POSIX command tree")
	}
	outputPath := filepath.Join(t.TempDir(), "oversized-output")
	command := exec.Command("/bin/sh", "-c", `yes 012345678901234567890123456789 > "$HIVE_TEST_OUTPUT" & wait`)
	command.Env = append(os.Environ(), "HIVE_TEST_OUTPUT="+outputPath)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	started := time.Now()
	err := runServiceCommandWithOutputLimit(ctx, command, outputPath, 1<<20)
	if err == nil || time.Since(started) > 3*time.Second {
		t.Fatalf("output limit error=%v elapsed=%s", err, time.Since(started))
	}
	info, statErr := os.Stat(outputPath)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if info.Size() > 32<<20 {
		t.Fatalf("output exceeded bounded kill overshoot: %d bytes", info.Size())
	}
}

func TestRunServiceCommandReapsChildrenWhenParentExits(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test uses a POSIX command tree")
	}
	outputPath := filepath.Join(t.TempDir(), "background-output")
	command := exec.Command("/bin/sh", "-c", `: > "$HIVE_TEST_OUTPUT"; (while :; do printf x >> "$HIVE_TEST_OUTPUT"; sleep 0.001; done) & exit 0`)
	command.Env = append(os.Environ(), "HIVE_TEST_OUTPUT="+outputPath)
	ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
	defer cancel()
	if err := runServiceCommandWithOutputLimit(ctx, command, outputPath, 1<<20); err != nil {
		t.Fatalf("command parent exited successfully: %v", err)
	}
	info, err := os.Stat(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	initial := info.Size()
	time.Sleep(30 * time.Millisecond)
	info, err = os.Stat(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if info.Size() != initial {
		t.Fatalf("background writer survived command completion: size %d -> %d", initial, info.Size())
	}
}

func TestServiceJobReconcilerBoundsResumeRetries(t *testing.T) {
	r := newServiceJobReconciler()
	r.baseDelay = time.Millisecond
	r.maxAttempts = 2
	event := serviceEventMessage{JobID: "job-1", Type: "job", ServiceID: "svc-1", LeaseToken: "lease"}
	now := time.Now()
	if !r.Schedule(event, nil, now) {
		t.Fatal("first transient failure was not scheduled")
	}
	due := r.Due(now.Add(time.Hour))
	if len(due) != 1 || due[0].Type != "resume_running" || due[0].LeaseToken != "lease" {
		t.Fatalf("reconcile due event = %#v, want one resume_running event", due)
	}
	if again := r.Due(now.Add(time.Hour)); len(again) != 0 {
		t.Fatalf("inflight reconcile event was returned twice: %#v", again)
	}
	if !r.Schedule(event, nil, now) {
		t.Fatal("second transient failure was not scheduled")
	}
	if r.Schedule(event, nil, now) {
		t.Fatal("reconciler exceeded its bounded attempts")
	}
}

func TestServiceJobReconcilerResumesAcceptanceFailuresAtInputReady(t *testing.T) {
	r := newServiceJobReconciler()
	r.baseDelay = time.Millisecond
	event := serviceEventMessage{JobID: "job-1", Type: "job", ServiceID: "svc-1", LeaseToken: "lease"}
	now := time.Now()
	cause := fmt.Errorf("%w: %w", errServiceAcceptancePending, errServiceTransientWorker)
	if !r.Schedule(event, cause, now) {
		t.Fatal("acceptance transient failure was not scheduled")
	}
	due := r.Due(now.Add(time.Hour))
	if len(due) != 1 || due[0].Type != "input_ready" {
		t.Fatalf("acceptance reconcile due event = %#v, want one input_ready event", due)
	}
}

func TestServiceServeTransientAcceptanceReportRunsCommandOnce(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test uses a POSIX command")
	}
	const (
		jobID     = "01960000-0000-7000-8000-000000000411"
		serviceID = "01960000-0000-7000-8000-000000000412"
	)
	sideEffectPath := filepath.Join(t.TempDir(), "command-side-effect")
	t.Setenv("HIVE_TEST_SIDE_EFFECT", sideEffectPath)
	var mu sync.Mutex
	var reports []map[string]any
	acceptedFailures := 0
	done := make(chan struct{})
	var doneOnce sync.Once
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/listen":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept provider connection: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "test complete")
			event := serviceEventMessage{
				Type: "job", JobID: jobID, ServiceID: serviceID, Preset: "command", LeaseToken: "accept-retry-lease",
				InputPresent: false, InputBytes: 0, InputSHA256: hex.EncodeToString(emptyServiceInputSHA256[:]), InputFormat: "bin",
			}
			encoded, err := json.Marshal(event)
			if err != nil {
				t.Errorf("encode job event: %v", err)
				return
			}
			if err := conn.Write(r.Context(), websocket.MessageText, encoded); err != nil {
				t.Errorf("send job event: %v", err)
				return
			}
			_, _, _ = conn.Read(r.Context())
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs/"+jobID+"/report":
			var report map[string]any
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
				t.Errorf("decode report: %v", err)
			}
			mu.Lock()
			reports = append(reports, report)
			fail := report["action"] == "accepted" && acceptedFailures == 0
			if fail {
				acceptedFailures++
			}
			mu.Unlock()
			if fail {
				writeJSON(w, http.StatusServiceUnavailable, `{"code":"E_UNAVAILABLE","message":"temporary"}`)
				return
			}
			if report["action"] == "succeeded" {
				doneOnce.Do(func() { close(done) })
			}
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
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: "{{SECRET_l6cgvczi}}", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceID)
	if err != nil {
		t.Fatal(err)
	}
	workingDir := t.TempDir()
	if resolved, resolveErr := filepath.EvalSymlinks(workingDir); resolveErr == nil {
		workingDir = resolved
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceID, Preset: "command", DeviceID: serviceDeviceFixture, WorkingDirectory: workingDir,
		Command: []string{"/bin/sh", "-c", `printf 'ok' > "$HIVE_SERVICE_OUTPUT_FILE"; printf x >> "$HIVE_TEST_SIDE_EFFECT"`}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() { serveDone <- servePrivateServices(ctx, auth, device, app) }()
	select {
	case <-done:
	case err := <-serveDone:
		t.Fatalf("serve exited before completing the job: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for job completion after acceptance retry")
	}
	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("serve stop: %v", err)
	}
	if data, err := os.ReadFile(sideEffectPath); err != nil || string(data) != "x" {
		t.Fatalf("command side effect = %q, err=%v, want exactly one execution", data, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reports) != 3 || reports[0]["action"] != "accepted" || reports[1]["action"] != "accepted" || reports[2]["action"] != "succeeded" {
		t.Fatalf("reports = %#v, want accepted + retried accepted + succeeded", reports)
	}
}

func TestTransientServiceWorkerErrorClassification(t *testing.T) {
	if isTransientServiceWorkerError(nil) {
		t.Fatal("nil error classified as transient")
	}
	if !isTransientServiceWorkerError(&apiclient.Error{Status: http.StatusServiceUnavailable}) ||
		!isTransientServiceWorkerError(&apiclient.Error{Status: http.StatusTooManyRequests}) ||
		!isTransientServiceWorkerError(context.DeadlineExceeded) ||
		!isTransientServiceWorkerError(errServiceTransientWorker) {
		t.Fatal("retryable worker error was classified as terminal")
	}
	if isTransientServiceWorkerError(&apiclient.Error{Status: http.StatusForbidden}) ||
		isTransientServiceWorkerError(fmt.Errorf("local validation failed")) {
		t.Fatal("terminal worker error was classified as transient")
	}
}

func TestRunServiceCommandWaitDelayFailsWhenBackgroundChildHoldsStdout(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test uses a POSIX command tree")
	}
	outputPath := filepath.Join(t.TempDir(), "pipe-holder-output")
	stdoutFile := filepath.Join(t.TempDir(), "pipe-holder-stdout")
	output, err := os.OpenFile(stdoutFile, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()

	// The direct shell exits immediately after printing; its background child
	// stays alive holding the inherited stdout pipe. Wait must not block past
	// WaitDelay, and the caller receives exec.ErrWaitDelay as a failure.
	command := exec.Command("/bin/sh", "-c", `sleep 30 & printf 'partial-output'`)
	command.Stdout = &boundedServiceWriter{writer: output, limit: 1 << 20}
	command.Stderr = io.Discard
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	started := time.Now()
	err = runServiceCommandWithOutputLimit(ctx, command, outputPath, 1<<20)
	if !errors.Is(err, exec.ErrWaitDelay) {
		t.Fatalf("background pipe holder error = %v, want exec.ErrWaitDelay", err)
	}
	if elapsed := time.Since(started); elapsed > 3*time.Second {
		t.Fatalf("WaitDelay did not bound pipe drain: elapsed=%s", elapsed)
	}
}

func TestRunServiceCommandWithBoundedStdoutKillsCommandTree(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test uses a POSIX command tree")
	}
	outputPath := filepath.Join(t.TempDir(), "bounded-stdout")
	heartbeatPath := filepath.Join(t.TempDir(), "descendant-heartbeat")
	output, err := os.OpenFile(outputPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		t.Fatal(err)
	}
	defer output.Close()

	command := exec.Command("/bin/sh", "-c", `trap '' PIPE; (trap '' PIPE; while :; do printf x >> "$HIVE_TEST_HEARTBEAT"; sleep 0.001; done) & while :; do printf x; done`)
	command.Env = append(os.Environ(), "HIVE_TEST_HEARTBEAT="+heartbeatPath)
	writer := &boundedServiceWriter{writer: output, limit: 1 << 20}
	command.Stdout = writer
	command.Stderr = io.Discard
	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	defer cancel()
	started := time.Now()
	err = runServiceCommandWithOutputLimit(ctx, command, outputPath, 1<<20)
	if err == nil || !strings.Contains(err.Error(), "超过 8 GiB") || time.Since(started) > 25*time.Second {
		t.Fatalf("bounded stdout error=%v elapsed=%s", err, time.Since(started))
	}
	if writer.wrote > writer.limit {
		t.Fatalf("bounded writer accepted %d bytes, limit %d", writer.wrote, writer.limit)
	}
	info, statErr := os.Stat(heartbeatPath)
	if statErr != nil {
		t.Fatal(statErr)
	}
	initialSize := info.Size()
	time.Sleep(30 * time.Millisecond)
	info, statErr = os.Stat(heartbeatPath)
	if statErr != nil {
		t.Fatal(statErr)
	}
	if info.Size() != initialSize {
		t.Fatalf("descendant kept running after output limit: heartbeat grew from %d to %d", initialSize, info.Size())
	}
}

func TestP2PSenderStopsWhenServerRequestsFallback(t *testing.T) {
	peer := &p2pPeer{
		readFrames: make(chan p2pSignalRead, 1),
		peerFailed: make(chan error, 1),
		dcClosed:   make(chan struct{}),
	}
	peer.readFrames <- p2pSignalRead{frame: p2pSignalFrame{Type: "p2p_fallback"}}
	if err := peer.sendChunk(context.Background(), nil, []byte("must not be sent")); err != errP2PFallback {
		t.Fatalf("sendChunk error = %v, want fallback", err)
	}
}

func TestP2PPeerClosedStateDoesNotOverrideTransferResult(t *testing.T) {
	peer := &p2pPeer{peerFailed: make(chan error, 1)}
	peer.handlePeerConnectionState(webrtc.PeerConnectionStateClosed)
	select {
	case err := <-peer.peerFailed:
		t.Fatalf("normal peer cleanup reported failure: %v", err)
	default:
	}
	peer.handlePeerConnectionState(webrtc.PeerConnectionStateFailed)
	select {
	case err := <-peer.peerFailed:
		if !strings.Contains(err.Error(), "P2P connection failed") {
			t.Fatalf("failed peer state error = %v", err)
		}
	default:
		t.Fatal("failed peer state did not trigger fallback error")
	}
}

func TestServiceFetchDownloadsAndVerifiesOutput(t *testing.T) {
	const deviceSecret = "fetch-device-secret"
	const idempotencyKey = "fetch-retry-0123456789"
	outputData := []byte("signed artifact")
	outputHash := sha256.Sum256(outputData)
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs/"+serviceIDFixture+"/downloads":
			if got := r.Header.Get("X-Hive-Device"); got != deviceSecret {
				t.Errorf("X-Hive-Device = %q", got)
			}
			if got := r.Header.Get("Idempotency-Key"); got != idempotencyKey {
				t.Errorf("Idempotency-Key = %q, want %q", got, idempotencyKey)
			}
			writeJSON(w, http.StatusOK, fmt.Sprintf(`{"downloadTransferId":"download-1","outputBytes":%d,"outputSha256":"%s"}`, len(outputData), hex.EncodeToString(outputHash[:])))
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-transfers/download-1":
			if r.URL.Query().Get("transport") == "p2p" {
				writeP2PFallback(t, w, r)
				return
			}
			if r.URL.Query().Get("side") != "caller" {
				t.Errorf("transfer side = %q", r.URL.Query().Get("side"))
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept websocket: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			if err := conn.Write(r.Context(), websocket.MessageBinary, outputData); err != nil {
				t.Errorf("write output: %v", err)
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	destination := filepath.Join(t.TempDir(), "artifact.apk")
	code, stdout, stderr := runCLI(t, app, "", "service", "fetch", serviceIDFixture, "--device", serviceDeviceFixture, "--out", destination, "--idempotency-key", idempotencyKey)
	if code != 0 {
		t.Fatalf("exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	data, err := os.ReadFile(destination)
	if err != nil {
		t.Fatal(err)
	}
	if string(data) != string(outputData) {
		t.Fatalf("output = %q", data)
	}
	info, err := os.Lstat(destination)
	if err != nil || !privateFileIsProtected(info, destination) {
		t.Fatalf("output mode/stat = %v / %v", info, err)
	}
}

func TestPrepareOutputFilePreservesExistingDirectoryPermissions(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("POSIX directory mode bits are not meaningful on Windows")
	}
	directory := t.TempDir()
	if err := os.Chmod(directory, 0o755); err != nil {
		t.Fatal(err)
	}
	before, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	prepared, err := prepareOutputFile(filepath.Join(directory, "artifact.apk"))
	if err != nil {
		t.Fatal(err)
	}
	prepared.cleanup()
	after, err := os.Stat(directory)
	if err != nil {
		t.Fatal(err)
	}
	if after.Mode().Perm() != before.Mode().Perm() {
		t.Fatalf("output directory permissions changed from %04o to %04o", before.Mode().Perm(), after.Mode().Perm())
	}
}

func TestServeJobReceivesVerifiesAndExecutesArgv(t *testing.T) {
	const deviceSecret = "serve-device-secret"
	const leaseToken = "command-lease-token"
	input := []byte("unsigned package")
	inputHash := sha256.Sum256(input)
	var reports []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-transfers/upload-serve":
			if got := r.Header.Get("X-Hive-Execution-Lease"); got != leaseToken {
				t.Errorf("X-Hive-Execution-Lease = %q", got)
			}
			if r.URL.Query().Get("transport") == "p2p" {
				writeP2PFallback(t, w, r)
				return
			}
			if r.URL.Query().Get("side") != "provider" {
				t.Errorf("side = %q", r.URL.Query().Get("side"))
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept websocket: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			if err := conn.Write(r.Context(), websocket.MessageBinary, input); err != nil {
				t.Errorf("write input: %v", err)
			}
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs/"+serviceIDFixture+"/report":
			var report map[string]any
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
				t.Errorf("decode report: %v", err)
			}
			reports = append(reports, report)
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
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	copyPath := filepath.Join(t.TempDir(), "capture-argv")
	script := "#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$HIVE_SERVICE_OUTPUT_FILE\"\n"
	if err := os.WriteFile(copyPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	definition := localServiceDefinition{
		ID: serviceIDFixture, Name: "capture", Group: "default", Preset: "command", DeviceID: serviceDeviceFixture,
		Command: []string{copyPath}, Origin: server.URL,
	}
	if err := writePrivateJSON(servicePath, definition); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = processPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		Type: "job", JobID: serviceIDFixture, TransferID: "upload-serve", ServiceID: serviceIDFixture,
		LeaseToken:   leaseToken,
		InputPresent: true,
		InputBytes:   int64(len(input)), InputSHA256: hex.EncodeToString(inputHash[:]), InputFormat: "bin",
		Args: []string{"--profile=release", `literal $HOME; echo unsafe`},
	}, app)
	if err != nil {
		t.Fatalf("process service job: %v", err)
	}
	workDir, err := privateServiceDir(app, "default", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(workDir, serviceIDFixture+".output")
	outputData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	lines := strings.Split(strings.TrimSpace(string(outputData)), "\n")
	if len(lines) != 4 || lines[0] != "--profile=release" || lines[1] != `literal $HOME; echo unsafe` || lines[2] != filepath.Join(workDir, serviceIDFixture+".input") {
		t.Fatalf("command argv output = %#v", lines)
	}
	if len(reports) != 2 || reports[0]["action"] != "accepted" || reports[1]["action"] != "succeeded" {
		t.Fatalf("reports = %#v", reports)
	}
	if reports[0]["leaseToken"] != leaseToken || reports[1]["leaseToken"] != leaseToken {
		t.Fatalf("lease token missing from reports: %#v", reports)
	}
	if reports[0]["inputSha256"] != hex.EncodeToString(inputHash[:]) {
		t.Errorf("accepted report hash = %#v", reports[0]["inputSha256"])
	}
	outputHash := sha256.Sum256(outputData)
	if reports[1]["outputSha256"] != hex.EncodeToString(outputHash[:]) || reports[1]["outputBytes"] != float64(len(outputData)) {
		t.Errorf("success report = %#v", reports[1])
	}
}

func TestServeJobWithoutInputRunsArgvAndCapturesStdout(t *testing.T) {
	const deviceSecret = "no-input-provider-secret"
	const leaseToken = "no-input-provider-lease"
	emptyHash := sha256.Sum256(nil)
	var reports []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-jobs/"+serviceIDFixture+"/report" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
			return
		}
		var report map[string]any
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			t.Errorf("decode report: %v", err)
		}
		reports = append(reports, report)
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(t.TempDir(), "capture-stdout")
	script := "#!/bin/sh\nprintf 'stdout:%s\\n' \"$1\"\nprintf 'stderr-must-not-be-artifact' >&2\n"
	if err := os.WriteFile(scriptPath, []byte(script), 0o700); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Preset: "command", DeviceID: serviceDeviceFixture,
		Command: []string{scriptPath}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = processPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		Type: "job", JobID: serviceIDFixture, ServiceID: serviceIDFixture,
		InputPresent: false, InputBytes: 0, InputSHA256: hex.EncodeToString(emptyHash[:]), InputFormat: "bin",
		LeaseToken: leaseToken, Args: []string{"literal $HOME; echo unsafe"},
	}, app)
	if err != nil {
		t.Fatalf("process no-input service job: %v", err)
	}
	workDir, err := privateServiceDir(app, "default", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	outputPath := filepath.Join(workDir, serviceIDFixture+".output")
	outputData, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if string(outputData) != "stdout:literal $HOME; echo unsafe\n" {
		t.Fatalf("artifact = %q; stderr must not be included", outputData)
	}
	if info, err := os.Lstat(outputPath); err != nil || !privateFileIsProtected(info, outputPath) {
		t.Fatalf("output mode/stat = %v / %v", info, err)
	}
	if len(reports) != 2 || reports[0]["action"] != "accepted" || reports[1]["action"] != "succeeded" {
		t.Fatalf("reports = %#v", reports)
	}
	for _, report := range reports {
		if report["leaseToken"] != leaseToken {
			t.Fatalf("report missing lease token: %#v", report)
		}
	}
	if reports[0]["inputBytes"] != float64(0) || reports[0]["inputSha256"] != hex.EncodeToString(emptyHash[:]) {
		t.Fatalf("accepted report input metadata = %#v", reports[0])
	}
}

func TestServeJobRejectsWrongInputDigestBeforeExecution(t *testing.T) {
	const deviceSecret = "bad-input-device-secret"
	input := []byte("tampered")
	var reports []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-transfers/bad-upload":
			if r.URL.Query().Get("transport") == "p2p" {
				writeP2PFallback(t, w, r)
				return
			}
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept websocket: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "done")
			_ = conn.Write(r.Context(), websocket.MessageBinary, input)
		case r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/report"):
			var report map[string]any
			_ = json.NewDecoder(r.Body).Decode(&report)
			reports = append(reports, report)
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		default:
			http.NotFound(w, r)
		}
	}))
	devicePath, _ := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	servicePath, _ := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err := writePrivateJSON(servicePath, localServiceDefinition{ID: serviceIDFixture, Preset: "command", DeviceID: serviceDeviceFixture, Command: []string{"does-not-run"}, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, _ := readLocalDevice(devicePath)
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = processPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		JobID: serviceIDFixture, TransferID: "bad-upload", ServiceID: serviceIDFixture,
		LeaseToken:   "bad-input-lease-token",
		InputPresent: true,
		InputBytes:   int64(len(input)), InputSHA256: strings.Repeat("0", 64), InputFormat: "bin",
	}, app)
	if err == nil {
		t.Fatal("expected digest mismatch")
	}
	if len(reports) != 1 || reports[0]["action"] != "failed" || reports[0]["failure"] != "invalid_input" {
		t.Fatalf("reports = %#v", reports)
	}
	workDir, _ := privateServiceDir(app, "default", "jobs")
	if _, err := os.Stat(filepath.Join(workDir, serviceIDFixture+".input")); !os.IsNotExist(err) {
		t.Fatalf("partial input remains (stat error %v)", err)
	}
}

func TestServeInputReadyRecoversVerifiedLocalFile(t *testing.T) {
	input := []byte("durable checkpoint")
	inputHash := sha256.Sum256(input)
	var reports []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-jobs/"+serviceIDFixture+"/report" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var report map[string]any
		_ = json.NewDecoder(r.Body).Decode(&report)
		reports = append(reports, report)
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: "recovery-device", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	workDir, err := privateServiceDir(app, "default", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	inputPath := filepath.Join(workDir, serviceIDFixture+".input")
	if err := os.WriteFile(inputPath, input, 0o600); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	scriptPath := filepath.Join(t.TempDir(), "recovery-command")
	if err := os.WriteFile(scriptPath, []byte("#!/bin/sh\nprintf '%s\\n' \"$@\" > \"$HIVE_SERVICE_OUTPUT_FILE\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Name: "recover", Group: "default", Preset: "command", DeviceID: serviceDeviceFixture,
		Command: []string{scriptPath}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = processPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		Type: "input_ready", JobID: serviceIDFixture, ServiceID: serviceIDFixture,
		LeaseToken:   "recovery-lease-token",
		InputPresent: true,
		InputBytes:   int64(len(input)), InputSHA256: hex.EncodeToString(inputHash[:]), InputFormat: "bin",
		Args: []string{"safe-arg"},
	}, app)
	if err != nil {
		t.Fatalf("recover input_ready job: %v", err)
	}
	if len(reports) != 2 || reports[0]["action"] != "accepted" || reports[1]["action"] != "succeeded" {
		t.Fatalf("reports = %#v", reports)
	}
	outputPath := filepath.Join(workDir, serviceIDFixture+".output")
	output, err := os.ReadFile(outputPath)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(string(output), "safe-arg\n"+inputPath+"\n") {
		t.Fatalf("recovery argv = %q", output)
	}
	if _, err := os.Stat(inputPath); !os.IsNotExist(err) {
		t.Fatalf("checkpoint not removed after completion (stat error %v)", err)
	}
}

func writeP2PFallback(t *testing.T, w http.ResponseWriter, r *http.Request) {
	t.Helper()
	conn, err := websocket.Accept(w, r, nil)
	if err != nil {
		t.Errorf("accept p2p websocket: %v", err)
		return
	}
	_ = conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"p2p_fallback","reason":"test_ws_only"}`))
	_ = conn.Close(websocket.StatusServiceRestart, "retry websocket relay")
}

func TestP2PDataChannelTransfersFileWithoutRelayingBytesThroughWebSocket(t *testing.T) {
	const transferID = "p2p-test-transfer"
	inputData := []byte(strings.Repeat("hive-data-channel-", 4096))
	digest := sha256.Sum256(inputData)
	pair := newTestP2PPair()
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/service-transfers/"+transferID || r.URL.Query().Get("transport") != "p2p" {
			t.Errorf("unexpected request: %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
			return
		}
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept P2P signaling: %v", err)
			return
		}
		if err := pair.add(r.URL.Query().Get("side"), conn); err != nil {
			t.Errorf("add P2P peer: %v", err)
			_ = conn.Close(websocket.StatusPolicyViolation, "duplicate peer")
			return
		}
		<-pair.done
	}))
	defer server.Close()
	client := server.Client()
	auth := &authContext{
		Resolved:   &resolved{Origin: server.URL},
		Credential: credentials.Credential{Token: "p2p-test-token"},
		Client:     &apiclient.Client{Origin: server.URL, Token: "p2p-test-token", HTTP: client, UserAgent: "test"},
	}
	device := &localServiceDevice{ID: serviceDeviceFixture, Secret: "p2p-device-secret", Origin: server.URL}
	inputPath := filepath.Join(t.TempDir(), "input.bin")
	if err := os.WriteFile(inputPath, inputData, 0o600); err != nil {
		t.Fatal(err)
	}
	inputFile, err := os.Open(inputPath)
	if err != nil {
		t.Fatal(err)
	}
	defer inputFile.Close()
	outputFile, err := os.CreateTemp(t.TempDir(), "p2p-output-*.bin")
	if err != nil {
		t.Fatal(err)
	}
	defer outputFile.Close()

	ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
	defer cancel()
	results := make(chan struct {
		side string
		ok   bool
		err  error
	}, 2)
	go func() {
		ok, err := tryP2PTransfer(ctx, auth, device, transferID, "caller", int64(len(inputData)), hex.EncodeToString(digest[:]), inputFile, nil, "")
		results <- struct {
			side string
			ok   bool
			err  error
		}{"caller", ok, err}
	}()
	go func() {
		ok, err := tryP2PTransfer(ctx, auth, device, transferID, "provider", int64(len(inputData)), hex.EncodeToString(digest[:]), nil, outputFile, "")
		results <- struct {
			side string
			ok   bool
			err  error
		}{"provider", ok, err}
	}()
	for range 2 {
		result := <-results
		if result.err != nil || !result.ok {
			t.Fatalf("%s P2P result: completed=%t err=%v", result.side, result.ok, result.err)
		}
	}
	if err := outputFile.Sync(); err != nil {
		t.Fatal(err)
	}
	if _, err := outputFile.Seek(0, 0); err != nil {
		t.Fatal(err)
	}
	outputData, err := os.ReadFile(outputFile.Name())
	if err != nil {
		t.Fatal(err)
	}
	if string(outputData) != string(inputData) {
		t.Fatalf("P2P output differs: got %d bytes, want %d", len(outputData), len(inputData))
	}
}

type testP2PPeer struct {
	side string
	conn *websocket.Conn
}

type testP2PPair struct {
	mu    sync.Mutex
	peers map[string]*websocket.Conn
	done  chan struct{}
	once  sync.Once
}

func newTestP2PPair() *testP2PPair {
	return &testP2PPair{peers: make(map[string]*websocket.Conn), done: make(chan struct{})}
}

func (p *testP2PPair) add(side string, conn *websocket.Conn) error {
	p.mu.Lock()
	if side != "caller" && side != "provider" {
		p.mu.Unlock()
		return fmt.Errorf("invalid peer side %q", side)
	}
	if p.peers[side] != nil {
		p.mu.Unlock()
		return fmt.Errorf("duplicate side %q", side)
	}
	p.peers[side] = conn
	ready := p.peers["caller"] != nil && p.peers["provider"] != nil
	if ready {
		caller, provider := p.peers["caller"], p.peers["provider"]
		p.mu.Unlock()
		go p.relay(caller, provider)
		return nil
	}
	p.mu.Unlock()
	return nil
}

func (p *testP2PPair) relay(caller, provider *websocket.Conn) {
	defer p.once.Do(func() { close(p.done) })
	config := []byte(`{"type":"p2p_config","iceServers":[]}`)
	if caller.Write(context.Background(), websocket.MessageText, config) != nil || provider.Write(context.Background(), websocket.MessageText, config) != nil {
		return
	}
	frames := make(chan testP2PFrame, 2)
	for side, conn := range map[string]*websocket.Conn{"caller": caller, "provider": provider} {
		go func(side string, conn *websocket.Conn) {
			for {
				typ, data, err := conn.Read(context.Background())
				frames <- testP2PFrame{side: side, typ: typ, data: data, err: err}
				if err != nil {
					return
				}
			}
		}(side, conn)
	}
	completed := map[string]bool{}
	peers := map[string]*websocket.Conn{"caller": caller, "provider": provider}
	for {
		frame := <-frames
		if frame.err != nil {
			return
		}
		if frame.typ != websocket.MessageText {
			return
		}
		var signal p2pSignalFrame
		if json.Unmarshal(frame.data, &signal) != nil {
			return
		}
		if signal.Type == "p2p_complete" {
			completed[frame.side] = true
			if completed["caller"] && completed["provider"] {
				committed := []byte(`{"type":"p2p_committed"}`)
				_ = caller.Write(context.Background(), websocket.MessageText, committed)
				_ = provider.Write(context.Background(), websocket.MessageText, committed)
				_ = caller.Close(websocket.StatusNormalClosure, "committed")
				_ = provider.Close(websocket.StatusNormalClosure, "committed")
				return
			}
			continue
		}
		destinationSide := "caller"
		if frame.side == "caller" {
			destinationSide = "provider"
		}
		destination := peers[destinationSide]
		if destination.Write(context.Background(), frame.typ, frame.data) != nil {
			return
		}
	}
}

type testP2PFrame struct {
	side string
	typ  websocket.MessageType
	data []byte
	err  error
}

func TestServiceServeReportsJobErrorFromReplayedEvent(t *testing.T) {
	reports := make(chan map[string]any, 1)
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/listen":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept provider connection: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "test complete")
			if err := conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"job_error","jobId":"`+serviceIDFixture+`","leaseToken":"job-error-test-lease","failure":"input_args_decrypt_failed"}`)); err != nil {
				t.Errorf("send replayed job error: %v", err)
				return
			}
			_, _, _ = conn.Read(r.Context())
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs/"+serviceIDFixture+"/report":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode job report: %v", err)
				return
			}
			reports <- body
			writeJSON(w, http.StatusOK, `{"ok":true}`)
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device := &localServiceDevice{ID: serviceDeviceFixture, Secret: "provider-device-secret", Origin: server.URL}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- servePrivateServices(ctx, auth, device, app) }()
	select {
	case report := <-reports:
		if report["action"] != "failed" || report["failure"] != "execution_failed" {
			t.Fatalf("job_error report = %#v", report)
		}
	case err := <-done:
		t.Fatalf("provider loop ended before reporting job_error: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for job_error report")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("provider loop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provider loop did not stop after cancellation")
	}
}

func TestRecoverRunningCustomCommandDoesNotRepeatWithoutDurableResult(t *testing.T) {
	const deviceSecret = "resume-device-secret"
	const leaseToken = "resume-lease-token"
	var reports []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-jobs/"+serviceIDFixture+"/report" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var report map[string]any
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			t.Errorf("decode job report: %v", err)
		}
		reports = append(reports, report)
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(t.TempDir(), "command-ran")
	commandPath := filepath.Join(t.TempDir(), "non-idempotent-command")
	if err := os.WriteFile(commandPath, []byte("#!/bin/sh\ntouch \""+sentinel+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	definition := localServiceDefinition{ID: serviceIDFixture, Name: "non-idempotent", Group: "default", Preset: "command", DeviceID: serviceDeviceFixture, Command: []string{commandPath}, Origin: server.URL}
	if err := writePrivateJSON(servicePath, definition); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = recoverPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		Type: "resume_running", JobID: serviceIDFixture, ServiceID: serviceIDFixture, LeaseToken: leaseToken,
		InputPresent: false, InputBytes: 0, InputSHA256: hex.EncodeToString(emptyServiceInputSHA256[:]), InputFormat: "bin",
	}, app)
	if err == nil || !strings.Contains(err.Error(), "避免重复外部操作") {
		t.Fatalf("ambiguous custom command recovery error = %v", err)
	}
	workDir, err := privateServiceDir(app, "default", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := os.Stat(filepath.Join(workDir, serviceIDFixture+".output")); !os.IsNotExist(err) {
		t.Fatalf("ambiguous custom command was invoked during recovery; output stat error=%v", err)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("ambiguous command side effect occurred during recovery: %v", err)
	}
	if len(reports) != 1 || reports[0]["action"] != "failed" || reports[0]["failure"] != "execution_failed" || reports[0]["leaseToken"] != leaseToken {
		t.Fatalf("recovery report = %#v", reports)
	}
}

func TestRecoverRunningCustomCommandReportsDurableManifestWithoutRerunning(t *testing.T) {
	const deviceSecret = "resume-manifest-device-secret"
	const leaseToken = "resume-manifest-lease-token"
	var reports []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-jobs/"+serviceIDFixture+"/report" {
			t.Errorf("request = %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		var report map[string]any
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			t.Errorf("decode job report: %v", err)
		}
		reports = append(reports, report)
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: deviceSecret, Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	sentinel := filepath.Join(t.TempDir(), "must-not-rerun")
	commandPath := filepath.Join(t.TempDir(), "non-idempotent-command")
	if err := os.WriteFile(commandPath, []byte("#!/bin/sh\ntouch \""+sentinel+"\"\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Name: "durable-output", Group: "default", Preset: "command", DeviceID: serviceDeviceFixture,
		Command: []string{commandPath}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	workDir, err := privateServiceDir(app, "default", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		t.Fatal(err)
	}
	output := []byte("already-finished-output")
	outputPath := filepath.Join(workDir, serviceIDFixture+".output")
	if err := os.WriteFile(outputPath, output, 0o600); err != nil {
		t.Fatal(err)
	}
	outputHash := sha256.Sum256(output)
	manifest := privateServiceOutputManifest{
		JobID: serviceIDFixture, ServiceID: serviceIDFixture, Preset: "command",
		InputPresent: false, InputBytes: 0, InputSHA256: hex.EncodeToString(emptyServiceInputSHA256[:]),
		OutputBytes: int64(len(output)), OutputSHA256: hex.EncodeToString(outputHash[:]),
	}
	if err := writePrivateJSON(privateServiceOutputManifestPath(workDir, serviceIDFixture), manifest); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	err = recoverPrivateServiceJob(ctx, auth, device, serviceEventMessage{
		Type: "resume_running", JobID: serviceIDFixture, ServiceID: serviceIDFixture, Preset: "command", LeaseToken: leaseToken,
		InputPresent: false, InputBytes: 0, InputSHA256: hex.EncodeToString(emptyServiceInputSHA256[:]), InputFormat: "bin",
	}, app)
	if err != nil {
		t.Fatalf("report durable custom command result: %v", err)
	}
	if len(reports) != 1 || reports[0]["action"] != "succeeded" || reports[0]["outputBytes"] != float64(len(output)) || reports[0]["outputSha256"] != hex.EncodeToString(outputHash[:]) {
		t.Fatalf("recovered result report = %#v", reports)
	}
	if _, err := os.Stat(sentinel); !os.IsNotExist(err) {
		t.Fatalf("durable custom command was rerun during recovery: %v", err)
	}
}

func TestServiceTaskControllerCancelsActiveAndQueuedJobs(t *testing.T) {
	controllers := newServiceTaskControllers()
	activeCtx, activeCancel, ok := controllers.start(context.Background(), "active-job")
	if !ok {
		t.Fatal("active job did not start")
	}
	controllers.cancel("active-job")
	select {
	case <-activeCtx.Done():
	default:
		t.Fatal("cancel did not stop the active task context")
	}
	controllers.finish("active-job")

	controllers.cancel("queued-job")
	if ctx, cancel, ok := controllers.start(context.Background(), "queued-job"); ok {
		cancel()
		t.Fatalf("queued job started after cancellation, context=%v", ctx)
	}
	activeCancel()
}

func TestServiceServeDisconnectCancelsRunningCommand(t *testing.T) {
	sleepPath, err := exec.LookPath("sleep")
	if err != nil {
		t.Skip("sleep executable unavailable")
	}
	const leaseToken = "disconnect-test-lease"
	firstListenerClose := make(chan struct{})
	secondListenerConnected := make(chan struct{}, 1)
	reports := make(chan map[string]any, 4)
	var closeOnce sync.Once
	var listenMu sync.Mutex
	listenCount := 0
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/listen":
			listenMu.Lock()
			listenCount++
			current := listenCount
			listenMu.Unlock()
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept provider connection: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "test complete")
			if current == 1 {
				if err := conn.Write(r.Context(), websocket.MessageText, []byte(`{"type":"job","jobId":"`+serviceIDFixture+`","serviceId":"`+serviceIDFixture+`","inputPresent":false,"inputBytes":0,"inputSha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","inputFormat":"bin","leaseToken":"`+leaseToken+`"}`)); err != nil {
					t.Errorf("send command event: %v", err)
					return
				}
				select {
				case <-firstListenerClose:
				case <-r.Context().Done():
				}
				return
			}
			if current == 2 {
				select {
				case secondListenerConnected <- struct{}{}:
				default:
				}
			}
			_, _, _ = conn.Read(r.Context())
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs/"+serviceIDFixture+"/report":
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode report: %v", err)
			}
			writeJSON(w, http.StatusOK, `{"ok":true}`)
			reports <- body
			if body["action"] == "accepted" {
				closeOnce.Do(func() { close(firstListenerClose) })
			}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	device := &localServiceDevice{ID: serviceDeviceFixture, Secret: "disconnect-test-device", Origin: server.URL}
	servicePath, err := privateServiceFile(app, "default", "services", serviceIDFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceIDFixture, Preset: "command", DeviceID: serviceDeviceFixture,
		Command: []string{sleepPath, "30"}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- servePrivateServices(ctx, auth, device, app) }()
	select {
	case report := <-reports:
		if report["action"] != "accepted" || report["leaseToken"] != leaseToken {
			t.Fatalf("accepted report = %#v", report)
		}
	case err := <-done:
		t.Fatalf("provider loop exited before acceptance: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for accepted report")
	}
	select {
	case <-secondListenerConnected:
	case err := <-done:
		t.Fatalf("provider loop exited before reconnecting: %v", err)
	case <-time.After(5 * time.Second):
		t.Fatal("provider did not reconnect after listener disconnect")
	}
	cancel()
	select {
	case err := <-done:
		if err != nil {
			t.Fatalf("provider loop: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("provider loop did not stop after cancellation")
	}
	for {
		select {
		case report := <-reports:
			if report["action"] != "accepted" {
				t.Fatalf("disconnect should leave job recoverable; got report %#v", report)
			}
		default:
			goto reportsDrained
		}
	}
reportsDrained:
	workDir, err := privateServiceDir(app, "default", "jobs")
	if err != nil {
		t.Fatal(err)
	}
	for _, suffix := range []string{".output", ".output.tmp"} {
		if _, err := os.Stat(filepath.Join(workDir, serviceIDFixture+suffix)); !os.IsNotExist(err) {
			t.Fatalf("interrupted output %s remains (stat error %v)", suffix, err)
		}
	}
}

func TestServiceCommandEnvironmentReplacesReservedKeys(t *testing.T) {
	t.Setenv("HIVE_SERVICE_INPUT_FILE", "stale")
	t.Setenv("HIVE_SERVICE_OUTPUT_FILE", "stale")
	t.Setenv("HIVE_ANDROID_SIGNING_PASSWORD", "local-signing-password")
	t.Setenv("HIVE_TOKEN", "hive-api-secret")
	t.Setenv("GH_TOKEN", "provider-gh-token")
	env := serviceCommandEnvironment("input", "output", "job")
	joined := strings.Join(env, "\n")
	if strings.Count(joined, "HIVE_SERVICE_INPUT_FILE=") != 1 || strings.Count(joined, "HIVE_SERVICE_OUTPUT_FILE=") != 1 {
		t.Fatal("reserved environment variables were duplicated")
	}
	for _, secret := range []string{"local-signing-password", "hive-api-secret"} {
		if strings.Contains(joined, secret) {
			t.Errorf("Hive signing/API credential %q reached the registered command", secret)
		}
	}
	if !strings.Contains(joined, "GH_TOKEN=provider-gh-token") {
		t.Fatalf("provider-local GitHub CLI credential was not inherited")
	}
}

func TestHashReaderEmptyFile(t *testing.T) {
	bytes, digest, err := hashReader(strings.NewReader(""))
	if err != nil || bytes != 0 || digest != "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855" {
		t.Fatalf("hashReader = %d, %s, %v", bytes, digest, err)
	}
}

func TestServiceServeReloadsDeviceCredentialBeforeReconnect(t *testing.T) {
	const deviceID = "01960000-0000-7000-8000-000000000301"
	deviceSecrets := make(chan string, 4)
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet || r.URL.Path != "/api/services/listen" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
			return
		}
		deviceSecrets <- r.Header.Get("X-Hive-Device")
		conn, err := websocket.Accept(w, r, nil)
		if err != nil {
			t.Errorf("accept provider connection: %v", err)
			return
		}
		_ = conn.Close(websocket.StatusNormalClosure, "test reconnect")
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", deviceID)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: deviceID, Name: "provider", Group: "default", Secret: "old-credential", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() {
		done <- servePrivateServices(ctx, auth, &localServiceDevice{ID: deviceID, Name: "provider", Group: "default", Secret: "old-credential", Origin: server.URL}, app)
	}()

	select {
	case got := <-deviceSecrets:
		if got != "old-credential" {
			t.Fatalf("first connection X-Hive-Device = %q", got)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("serve did not open its first provider connection")
	}
	// Rotate locally while serve is backing off before its next reconnect.
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: deviceID, Name: "provider", Group: "default", Secret: "new-credential", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	select {
	case got := <-deviceSecrets:
		if got != "new-credential" {
			t.Fatalf("reconnect reused stale X-Hive-Device = %q", got)
		}
	case <-time.After(4 * time.Second):
		t.Fatal("serve did not reconnect after the first connection closed")
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("serve stop: %v", err)
	}
}

func TestServiceServeTransientResultReportCanCompleteWithoutRerunningCommand(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test uses a POSIX command")
	}
	const (
		jobID     = "01960000-0000-7000-8000-000000000401"
		serviceID = "01960000-0000-7000-8000-000000000402"
	)
	sideEffectPath := filepath.Join(t.TempDir(), "command-side-effect")
	t.Setenv("HIVE_TEST_SIDE_EFFECT", sideEffectPath)
	var mu sync.Mutex
	var reports []map[string]any
	succeededFailures := 0
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/api/service-jobs/"+jobID+"/report" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
			return
		}
		var report map[string]any
		if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
			t.Errorf("decode report: %v", err)
		}
		mu.Lock()
		reports = append(reports, report)
		fail := report["action"] == "succeeded" && succeededFailures == 0
		if fail {
			succeededFailures++
		}
		mu.Unlock()
		if fail {
			writeJSON(w, http.StatusServiceUnavailable, `{"code":"E_UNAVAILABLE","message":"temporary"}`)
			return
		}
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: "report-retry-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceID)
	if err != nil {
		t.Fatal(err)
	}
	workingDir := t.TempDir()
	if resolved, resolveErr := filepath.EvalSymlinks(workingDir); resolveErr == nil {
		workingDir = resolved
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceID, Preset: "command", DeviceID: serviceDeviceFixture, WorkingDirectory: workingDir,
		Command: []string{"/bin/sh", "-c", `printf 'ok' > "$HIVE_SERVICE_OUTPUT_FILE"; printf x >> "$HIVE_TEST_SIDE_EFFECT"`}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	event := serviceEventMessage{
		Type: "job", JobID: jobID, ServiceID: serviceID, Preset: "command", LeaseToken: "report-retry-lease",
		InputPresent: false, InputBytes: 0, InputSHA256: hex.EncodeToString(emptyServiceInputSHA256[:]), InputFormat: "bin",
	}
	ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
	defer cancel()
	firstErr := processPrivateServiceJob(ctx, auth, device, event, app)
	if firstErr == nil || !isTransientServiceWorkerError(firstErr) {
		t.Fatalf("temporary report failure = %v, want a transient worker error", firstErr)
	}
	if data, err := os.ReadFile(sideEffectPath); err != nil || string(data) != "x" {
		t.Fatalf("command side effect after first attempt = %q, err=%v", data, err)
	}
	event.Type = "resume_running"
	if err := recoverPrivateServiceJob(ctx, auth, device, event, app); err != nil {
		t.Fatalf("resume result report: %v", err)
	}
	if data, err := os.ReadFile(sideEffectPath); err != nil || string(data) != "x" {
		t.Fatalf("command was rerun during report reconciliation: side effect=%q err=%v", data, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(reports) != 3 || reports[0]["action"] != "accepted" || reports[1]["action"] != "succeeded" || reports[2]["action"] != "succeeded" {
		t.Fatalf("reports = %#v, want accepted + failed succeeded + retried succeeded", reports)
	}
}

func TestServiceServeTransientAcceptanceReusesLocalInput(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("test uses a POSIX command")
	}
	const (
		jobID      = "01960000-0000-7000-8000-000000000421"
		serviceID  = "01960000-0000-7000-8000-000000000422"
		transferID = "01960000-0000-7000-8000-000000000423"
	)
	input := []byte("local input must be reused after acceptance retry")
	inputSum := sha256.Sum256(input)
	inputHash := hex.EncodeToString(inputSum[:])
	sideEffectPath := filepath.Join(t.TempDir(), "command-side-effect")
	t.Setenv("HIVE_TEST_SIDE_EFFECT", sideEffectPath)
	var mu sync.Mutex
	var reports []map[string]any
	acceptedFailures, succeededFailures := 0, 0
	transferDials := 0
	p2pDials := 0
	done := make(chan struct{})
	var doneOnce sync.Once
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/listen":
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept provider connection: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "test complete")
			event := serviceEventMessage{
				Type: "job", JobID: jobID, TransferID: transferID, ServiceID: serviceID, Preset: "command", LeaseToken: "accept-input-lease",
				InputPresent: true, InputBytes: int64(len(input)), InputSHA256: inputHash, InputFormat: "bin",
			}
			encoded, err := json.Marshal(event)
			if err != nil {
				t.Errorf("encode job event: %v", err)
				return
			}
			if err := conn.Write(r.Context(), websocket.MessageText, encoded); err != nil {
				t.Errorf("send job event: %v", err)
				return
			}
			_, _, _ = conn.Read(r.Context())
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-transfers/"+transferID:
			if r.URL.Query().Get("transport") == "p2p" {
				mu.Lock()
				p2pDials++
				mu.Unlock()
				http.NotFound(w, r)
				return
			}
			mu.Lock()
			transferDials++
			mu.Unlock()
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept transfer connection: %v", err)
				return
			}
			if err := conn.Write(r.Context(), websocket.MessageBinary, input); err != nil {
				t.Errorf("send transfer input: %v", err)
				return
			}
			_ = conn.Close(websocket.StatusNormalClosure, "input complete")
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs/"+jobID+"/report":
			var report map[string]any
			if err := json.NewDecoder(r.Body).Decode(&report); err != nil {
				t.Errorf("decode report: %v", err)
			}
			mu.Lock()
			reports = append(reports, report)
			fail := false
			if report["action"] == "accepted" && acceptedFailures == 0 {
				acceptedFailures++
				fail = true
			}
			if report["action"] == "succeeded" && succeededFailures == 0 {
				succeededFailures++
				fail = true
			}
			mu.Unlock()
			if fail {
				writeJSON(w, http.StatusServiceUnavailable, `{"code":"E_UNAVAILABLE","message":"temporary"}`)
				return
			}
			if report["action"] == "succeeded" {
				doneOnce.Do(func() { close(done) })
			}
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
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Secret: "input-reuse-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}
	servicePath, err := privateServiceFile(app, "default", "services", serviceID)
	if err != nil {
		t.Fatal(err)
	}
	workingDir := t.TempDir()
	if resolved, resolveErr := filepath.EvalSymlinks(workingDir); resolveErr == nil {
		workingDir = resolved
	}
	if err := writePrivateJSON(servicePath, localServiceDefinition{
		ID: serviceID, Preset: "command", DeviceID: serviceDeviceFixture, WorkingDirectory: workingDir,
		Command: []string{"/bin/sh", "-c", `printf x >> "$HIVE_TEST_SIDE_EFFECT"; cp "$HIVE_SERVICE_INPUT_FILE" "$HIVE_SERVICE_OUTPUT_FILE"`}, Origin: server.URL,
	}); err != nil {
		t.Fatal(err)
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	device, err := readLocalDevice(devicePath)
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	serveDone := make(chan error, 1)
	go func() { serveDone <- servePrivateServices(ctx, auth, device, app) }()
	select {
	case <-done:
	case err := <-serveDone:
		t.Fatalf("serve exited before completing the input job: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("timed out waiting for input job completion after acceptance retry")
	}
	cancel()
	if err := <-serveDone; err != nil {
		t.Fatalf("serve stop: %v", err)
	}
	if data, err := os.ReadFile(sideEffectPath); err != nil || string(data) != "x" {
		t.Fatalf("command side effect = %q, err=%v, want exactly one execution", data, err)
	}
	mu.Lock()
	defer mu.Unlock()
	if transferDials != 1 {
		t.Fatalf("input transfer connections=%d, want 1 (reuse local input)", transferDials)
	}
	if p2pDials != 1 {
		t.Fatalf("p2p transfer dials=%d, want 1 (fallback probe)", p2pDials)
	}
	if len(reports) != 4 || reports[0]["action"] != "accepted" || reports[1]["action"] != "accepted" || reports[2]["action"] != "succeeded" || reports[3]["action"] != "succeeded" {
		t.Fatalf("reports = %#v, want accepted + retried accepted + failed succeeded + retried succeeded", reports)
	}
	if reports[3]["outputBytes"] != float64(len(input)) || reports[3]["outputSha256"] != inputHash {
		t.Fatalf("succeeded report output = %#v, want copied input bytes", reports[3])
	}
}

func TestServiceServeSingleJobFailureDoesNotInterruptConcurrentJob(t *testing.T) {
	shPath, err := exec.LookPath("sh")
	if err != nil {
		t.Skip("sh executable unavailable")
	}
	const (
		failingServiceID = "01960000-0000-7000-8000-000000000101"
		slowServiceID    = "01960000-0000-7000-8000-000000000102"
		failingJobID     = "01960000-0000-7000-8000-000000000201"
		slowJobID        = "01960000-0000-7000-8000-000000000202"
		emptyHash        = "e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855"
	)
	var listenMu sync.Mutex
	listenCount := 0
	type jobReport struct {
		jobID  string
		action string
	}
	reports := make(chan jobReport, 16)
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services/listen":
			listenMu.Lock()
			listenCount++
			current := listenCount
			listenMu.Unlock()
			conn, err := websocket.Accept(w, r, nil)
			if err != nil {
				t.Errorf("accept provider connection: %v", err)
				return
			}
			defer conn.Close(websocket.StatusNormalClosure, "test complete")
			if current == 1 {
				for _, payload := range []string{
					`{"type":"job","jobId":"` + slowJobID + `","serviceId":"` + slowServiceID + `","preset":"command","inputPresent":false,"inputBytes":0,"inputSha256":"` + emptyHash + `","inputFormat":"bin","leaseToken":"lease-slow"}`,
					`{"type":"job","jobId":"` + failingJobID + `","serviceId":"` + failingServiceID + `","preset":"command","inputPresent":false,"inputBytes":0,"inputSha256":"` + emptyHash + `","inputFormat":"bin","leaseToken":"lease-fail"}`,
				} {
					if err := conn.Write(r.Context(), websocket.MessageText, []byte(payload)); err != nil {
						t.Errorf("send job event: %v", err)
						return
					}
				}
			}
			_, _, _ = conn.Read(r.Context())
		case r.Method == http.MethodPost && strings.HasPrefix(r.URL.Path, "/api/service-jobs/") && strings.HasSuffix(r.URL.Path, "/report"):
			jobID := strings.TrimSuffix(strings.TrimPrefix(r.URL.Path, "/api/service-jobs/"), "/report")
			var body map[string]any
			if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
				t.Errorf("decode report: %v", err)
			}
			writeJSON(w, http.StatusOK, `{"ok":true}`)
			action, _ := body["action"].(string)
			reports <- jobReport{jobID: jobID, action: action}
		default:
			t.Errorf("unexpected request %s %s", r.Method, r.URL.String())
			http.NotFound(w, r)
		}
	}))
	device := &localServiceDevice{ID: serviceDeviceFixture, Secret: "concurrent-provider-secret", Origin: server.URL}
	for id, argv := range map[string][]string{
		failingServiceID: {shPath, "-c", "sleep 0.05; exit 1"},
		slowServiceID:    {shPath, "-c", "sleep 0.25; printf 'slow-ok'"},
	} {
		servicePath, err := privateServiceFile(app, "default", "services", id)
		if err != nil {
			t.Fatal(err)
		}
		if err := writePrivateJSON(servicePath, localServiceDefinition{
			ID: id, Preset: "command", DeviceID: serviceDeviceFixture,
			Command: argv, Origin: server.URL,
		}); err != nil {
			t.Fatal(err)
		}
	}
	auth, err := app.requireAuth()
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan error, 1)
	go func() { done <- servePrivateServices(ctx, auth, device, app) }()

	failedSeen := false
	slowSucceeded := false
	deadline := time.After(5 * time.Second)
	for !failedSeen || !slowSucceeded {
		select {
		case rep := <-reports:
			if rep.jobID == failingJobID && rep.action == "failed" {
				failedSeen = true
			}
			if rep.jobID == slowJobID && rep.action == "succeeded" {
				slowSucceeded = true
			}
			if rep.jobID == slowJobID && rep.action == "failed" {
				t.Fatalf("slow concurrent job failed when sibling job errored")
			}
		case err := <-done:
			t.Fatalf("servePrivateServices exited early: %v", err)
		case <-deadline:
			t.Fatalf("timed out waiting for concurrent reports (failedSeen=%v slowSucceeded=%v)", failedSeen, slowSucceeded)
		}
	}
	listenMu.Lock()
	reconnects := listenCount
	listenMu.Unlock()
	if reconnects != 1 {
		t.Fatalf("provider listener reconnected %d times after single job failure, want 1 connection", reconnects)
	}
	cancel()
	if err := <-done; err != nil {
		t.Fatalf("servePrivateServices stop: %v", err)
	}
}

func TestServiceUseHelpDocumentsIdempotencyKeyFlag(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(http.ResponseWriter, *http.Request) {}))
	code, stdout, stderr := runCLI(t, app, "", "service", "use", "--help")
	if code != 0 {
		t.Fatalf("service use --help exit=%d stdout=%s stderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "--idempotency-key") {
		t.Fatalf("service use --help flags table omitted --idempotency-key:\n%s", stdout)
	}
}
