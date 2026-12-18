package cmd

import (
	"context"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"encoding/pem"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

func TestServiceUseCallbackFlagsAndStatusDisplay(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	secretFile := filepath.Join(root, "cb.secret")
	authHeaderFile := filepath.Join(root, "gh-auth.header")
	writePrivateTestFile(t, secretFile, []byte("super-webhook-signing-secret-12345\n"))
	writePrivateTestFile(t, authHeaderFile, []byte("Bearer ghp_callback_test_token\n"))

	const tunnelUUID = "11111111-2222-3333-4444-555555555555"
	const jobUUID = "aaaaaaaa-bbbb-cccc-dddd-eeeeeeeeeeee"

	var postedJob map[string]any
	var postedJobs []map[string]any
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodGet && r.URL.Path == "/api/services":
			writeJSON(w, http.StatusOK, `{"items":[{"id":"`+serviceIDFixture+`","name":"mac-notary","preset":"command"}]}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-jobs":
			postedJob = nil
			if err := json.NewDecoder(r.Body).Decode(&postedJob); err != nil {
				t.Errorf("decode job post: %v", err)
			}
			postedJobs = append(postedJobs, postedJob)
			writeJSON(w, http.StatusOK, `{"job":{"id":"`+jobUUID+`","serviceId":"`+serviceIDFixture+`","serviceName":"mac-notary","state":"running","callback":{"configured":true,"kind":"webhook","urlHost":"api.github.com","eventType":"mac-notary-done","status":"armed","attempts":0}}}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-jobs/"+jobUUID:
			writeJSON(w, http.StatusOK, `{"id":"`+jobUUID+`","serviceId":"`+serviceIDFixture+`","serviceName":"mac-notary","state":"succeeded","inputBytes":0,"inputSha256":"e3b0c44298fc1c149afbf4c8996fb92427ae41e4649b934ca495991b7852b855","outputBytes":10,"outputSha256":"aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa","callback":{"configured":true,"kind":"webhook","urlHost":"api.github.com","eventType":"mac-notary-done","status":"delivered","attempts":1,"lastStatus":204}}`)
		default:
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "caller", Group: "default", Secret: "caller-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}

	// Verify --help advertises all callback flags.
	code, helpOut, stderr := runCLI(t, app, "", "service", "use", "--help")
	if code != 0 {
		t.Fatalf("help exit=%d stderr=%s", code, stderr)
	}
	for _, flag := range []string{"--callback-url", "--callback-tunnel", "--callback-event-type", "--callback-secret-file", "--callback-header"} {
		if !strings.Contains(helpOut, flag) {
			t.Fatalf("service use --help omitted %s:\n%s", flag, helpOut)
		}
	}

	// Execute service use with GitHub dispatch callback + secret file + header file + tunnel UUID validation.
	code, stdout, stderr := runCLI(t, app, "", "service", "use", "mac-notary",
		"--device", serviceDeviceFixture,
		"--callback-url", "https://api.github.com/repos/org/repo/dispatches",
		"--callback-event-type", "mac-notary-done",
		"--callback-secret-file", secretFile,
		"--callback-header", "Accept: application/vnd.github+json",
		"--callback-header", "Authorization: @"+authHeaderFile,
		"--", "--custom-arg", "value")
	if code != 0 {
		t.Fatalf("service use exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if postedJob["callbackUrl"] != "https://api.github.com/repos/org/repo/dispatches" ||
		postedJob["callbackEventType"] != "mac-notary-done" ||
		postedJob["callbackSecret"] != "super-webhook-signing-secret-12345" {
		t.Fatalf("unexpected callback payload: %#v", postedJob)
	}
	headers, _ := postedJob["callbackHeaders"].(map[string]any)
	if headers["Accept"] != "application/vnd.github+json" || headers["Authorization"] != "Bearer ghp_callback_test_token" {
		t.Fatalf("unexpected callbackHeaders: %#v", headers)
	}
	if !strings.Contains(stdout, "CALLBACK") || !strings.Contains(stdout, "api.github.com") {
		t.Fatalf("service use table omitted CALLBACK summary:\n%s", stdout)
	}
	if strings.Contains(stdout+stderr, "ghp_callback_test_token") || strings.Contains(stdout+stderr, "super-webhook-signing-secret-12345") {
		t.Fatalf("CLI output leaked callback secrets")
	}
	code, stdout, stderr = runCLI(t, app, "", "service", "use", "mac-notary", "--device", serviceDeviceFixture, "--callback-tunnel", tunnelUUID)
	if code != 0 {
		t.Fatalf("service use with callback tunnel exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if len(postedJobs) != 2 || postedJob["callbackTunnelId"] != tunnelUUID || postedJob["callbackUrl"] != nil {
		t.Fatalf("callback tunnel request = %#v", postedJob)
	}

	// Verify parsePrivateServiceUseOptions supports --callback-tunnel and rejects dangling headers without target.
	opts, err := parsePrivateServiceUseOptions(nil, []string{"mac-notary", "--callback-tunnel", tunnelUUID})
	if err != nil || opts.CallbackTunnelID != tunnelUUID {
		t.Fatalf("parse tunnel opts = %#v err=%v", opts, err)
	}
	if _, err := parsePrivateServiceUseOptions(nil, []string{"mac-notary", "--callback-header", "X-A: 1"}); err == nil {
		t.Fatal("expected usage error when --callback-header passed without target")
	}

	// Verify service status displays CALLBACK delivery state.
	code, statusOut, stderr := runCLI(t, app, "", "service", "status", jobUUID, "--device", serviceDeviceFixture)
	if code != 0 {
		t.Fatalf("service status exit=%d stderr=%s", code, stderr)
	}
	if !strings.Contains(statusOut, "CALLBACK") || !strings.Contains(statusOut, "delivered") || !strings.Contains(statusOut, "http=204") {
		t.Fatalf("service status omitted callback summary:\n%s", statusOut)
	}
}

func TestServiceKeyAndroidDefaultCustodyUploadAndPullRecovery(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	keytoolPath, err := exec.LookPath("keytool")
	if err != nil {
		t.Skip("keytool is unavailable")
	}
	_ = keytoolPath

	var registered map[string]any
	var custodyUpload map[string]any
	var storedCustodySHA string
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-keys":
			if err := json.NewDecoder(r.Body).Decode(&registered); err != nil {
				t.Errorf("decode register: %v", err)
			}
			writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"android-rel","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"android","fingerprint":"`+registered["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+registered["validUntil"].(string)+`","notarizationConfigured":false,"custodyMode":"local_only"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-keys/"+serviceKeyFixture+"/custody":
			if err := json.NewDecoder(r.Body).Decode(&custodyUpload); err != nil {
				t.Errorf("decode custody upload: %v", err)
			}
			raw, decErr := base64.StdEncoding.DecodeString(custodyUpload["pkcs12Base64"].(string))
			if decErr != nil {
				t.Errorf("decode p12 base64: %v", decErr)
			}
			sum := sha256.Sum256(raw)
			storedCustodySHA = hex.EncodeToString(sum[:])
			writeJSON(w, http.StatusOK, `{"keyId":"`+serviceKeyFixture+`","custodyMode":"hive_encrypted","custodySha256":"`+storedCustodySHA+`","custodyUpdatedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-keys/"+serviceKeyFixture:
			writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"android-rel","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"android","fingerprint":"`+registered["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+registered["validUntil"].(string)+`","notarizationConfigured":false,"custodyMode":"hive_encrypted"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-keys/"+serviceKeyFixture+"/custody":
			resp := map[string]any{
				"key": map[string]any{
					"id": serviceKeyFixture, "name": "android-rel", "group": "default", "providerId": serviceDeviceFixture,
					"kind": "android", "fingerprint": registered["fingerprint"], "fingerprintAlgorithm": "sha256",
					"validUntil": registered["validUntil"], "notarizationConfigured": false, "custodyMode": "hive_encrypted",
				},
				"pkcs12Base64":  custodyUpload["pkcs12Base64"],
				"password":      custodyUpload["password"],
				"alias":         custodyUpload["alias"],
				"custodySha256": storedCustodySHA,
			}
			raw, _ := json.Marshal(resp)
			writeJSON(w, http.StatusOK, string(raw))
		default:
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "prov-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}

	// Default generate uploads encrypted custody automatically.
	code, stdout, stderr := runCLI(t, app, "", "service", "key", "generate", "android", "android-rel", "--alias", "release")
	if code != 0 {
		t.Fatalf("generate android exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if custodyUpload == nil || custodyUpload["alias"] != "release" || custodyUpload["pkcs12Base64"] == "" || custodyUpload["password"] == "" {
		t.Fatalf("generate did not upload custody: %#v", custodyUpload)
	}
	if !strings.Contains(stdout, "hive_encrypted") {
		t.Fatalf("generate output omitted custody mode:\n%s", stdout)
	}

	// Explicit `service key upload` also works.
	code, stdout, stderr = runCLI(t, app, "", "service", "key", "upload", serviceKeyFixture)
	if code != 0 {
		t.Fatalf("service key upload exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}

	// Simulate disaster recovery: wipe local key files and pull from Hive custody.
	keyDir, _ := privateSigningKeyDirectory(app, "default", serviceKeyFixture)
	keyJSON, _ := privateServiceFile(app, "default", "keys", serviceKeyFixture)
	_ = os.RemoveAll(keyDir)
	_ = os.Remove(keyJSON)

	code, stdout, stderr = runCLI(t, app, "", "service", "key", "pull", serviceKeyFixture)
	if code != 0 {
		t.Fatalf("service key pull exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stdout, "pulled and verified") {
		t.Fatalf("pull output unexpected:\n%s", stdout)
	}

	// Verify pulled Android keystore matches Hive metadata and passes keytool inspection.
	code, stdout, stderr = runCLI(t, app, "", "service", "key", "verify", serviceKeyFixture)
	if code != 0 {
		t.Fatalf("service key verify after pull exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
}

func TestServiceKeyApplePKCS12ImportCustodyPullAndFingerprintReject(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	opensslPath, err := exec.LookPath("openssl")
	if err != nil {
		t.Skip("openssl is unavailable")
	}
	root := t.TempDir()
	keyPEM := filepath.Join(root, "key.pem")
	certPEM := filepath.Join(root, "cert.pem")
	p12Path := filepath.Join(root, "apple-dev.p12")
	passPath := filepath.Join(root, "apple-dev.password")
	const p12Pass = "{{SECRET_02096v7n}}"
	writePrivateTestFile(t, passPath, []byte(p12Pass+"\n"))

	genReq := exec.Command(opensslPath, "req", "-x509", "-newkey", "rsa:2048", "-nodes",
		"-keyout", keyPEM, "-out", certPEM, "-days", "30", "-subj", "/CN=Developer ID Application: Example")
	if out, err := genReq.CombinedOutput(); err != nil {
		t.Fatalf("openssl req failed: %v\n%s", err, out)
	}
	exportP12 := exec.Command(opensslPath, "pkcs12", "-export", "-inkey", keyPEM, "-in", certPEM,
		"-out", p12Path, "-passout", "env:TEST_P12_PASS")
	exportP12.Env = append(os.Environ(), "TEST_P12_PASS="+p12Pass)
	if out, err := exportP12.CombinedOutput(); err != nil {
		t.Fatalf("openssl pkcs12 export failed: %v\n%s", err, out)
	}
	if err := os.Chmod(p12Path, 0o600); err != nil {
		t.Fatal(err)
	}

	var registered map[string]any
	var custodyUpload map[string]any
	var storedSHA string
	tamperFingerprint := false
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-keys":
			_ = json.NewDecoder(r.Body).Decode(&registered)
			writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"apple-dev","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"apple","fingerprint":"`+registered["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+registered["validUntil"].(string)+`","notarizationConfigured":false,"custodyMode":"local_only"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-keys/"+serviceKeyFixture+"/custody":
			_ = json.NewDecoder(r.Body).Decode(&custodyUpload)
			raw, _ := base64.StdEncoding.DecodeString(custodyUpload["pkcs12Base64"].(string))
			sum := sha256.Sum256(raw)
			storedSHA = hex.EncodeToString(sum[:])
			writeJSON(w, http.StatusOK, `{"keyId":"`+serviceKeyFixture+`","custodyMode":"hive_encrypted","custodySha256":"`+storedSHA+`","custodyUpdatedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-keys/"+serviceKeyFixture:
			writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"apple-dev","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"apple","fingerprint":"`+registered["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+registered["validUntil"].(string)+`","notarizationConfigured":false,"custodyMode":"hive_encrypted"}`)
		case r.Method == http.MethodGet && r.URL.Path == "/api/service-keys/"+serviceKeyFixture+"/custody":
			fp := registered["fingerprint"].(string)
			if tamperFingerprint {
				fp = strings.Repeat("0", 64)
			}
			resp := map[string]any{
				"key": map[string]any{
					"id": serviceKeyFixture, "name": "apple-dev", "group": "default", "providerId": serviceDeviceFixture,
					"kind": "apple", "fingerprint": fp, "fingerprintAlgorithm": "sha256",
					"validUntil": registered["validUntil"], "notarizationConfigured": false, "custodyMode": "hive_encrypted",
				},
				"pkcs12Base64":  custodyUpload["pkcs12Base64"],
				"password":      custodyUpload["password"],
				"custodySha256": storedSHA,
			}
			raw, _ := json.Marshal(resp)
			writeJSON(w, http.StatusOK, string(raw))
		default:
			http.NotFound(w, r)
		}
	}))
	devicePath, _ := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	_ = writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "mac-prov", Group: "default", Secret: "mac-secret", Origin: server.URL})

	code, stdout, stderr := runCLI(t, app, "", "service", "key", "import", "apple", "apple-dev",
		"--p12", p12Path, "--p12-password-file", passPath)
	if code != 0 {
		t.Fatalf("import apple --p12 exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if custodyUpload == nil || custodyUpload["password"] != p12Pass {
		t.Fatalf("apple p12 custody upload unexpected: %#v", custodyUpload)
	}

	// Remove local key material; verify tampered fingerprint is rejected before writing to disk.
	keyDir, _ := privateSigningKeyDirectory(app, "default", serviceKeyFixture)
	keyJSON, _ := privateServiceFile(app, "default", "keys", serviceKeyFixture)
	_ = os.RemoveAll(keyDir)
	_ = os.Remove(keyJSON)

	tamperFingerprint = true
	code, _, stderr = runCLI(t, app, "", "service", "key", "pull", serviceKeyFixture)
	if code == 0 || !strings.Contains(stderr, "指纹") {
		t.Fatalf("tampered fingerprint pull should have failed, exit=%d stderr=%s", code, stderr)
	}
	if _, err := os.Lstat(keyJSON); err == nil {
		t.Fatalf("rejected pull still wrote local key file")
	}

	// Valid pull succeeds and passes `service key verify`.
	tamperFingerprint = false
	code, stdout, stderr = runCLI(t, app, "", "service", "key", "pull", serviceKeyFixture)
	if code != 0 {
		t.Fatalf("apple key pull exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	code, stdout, stderr = runCLI(t, app, "", "service", "key", "verify", serviceKeyFixture)
	if code != 0 {
		t.Fatalf("apple key verify after pull exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
}

func TestServiceKeyImportAndroidDefaultsToEncryptedCustody(t *testing.T) {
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
  [ "$HIVE_ANDROID_SIGNING_PASSWORD" = 'import password value' ] || exit 30
  cat "$HOME/public-cert.pem"
  exit 0
fi
if [ "$1" = '-J-Duser.language=en' ]; then
  printf 'Entry type: PrivateKeyEntry\n'
  exit 0
fi
exit 31
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	keystorePath := filepath.Join(root, "android.p12")
	passwordPath := filepath.Join(root, "android.pass")
	keystore := []byte("imported-android-pkcs12")
	writePrivateTestFile(t, keystorePath, keystore)
	writePrivateTestFile(t, passwordPath, []byte("import password value\n"))
	var registration, custody map[string]any
	var custodyDigest string
	app, server := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		switch {
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-keys":
			if err := json.NewDecoder(r.Body).Decode(&registration); err != nil {
				t.Errorf("decode key registration: %v", err)
			}
			writeJSON(w, http.StatusOK, `{"id":"`+serviceKeyFixture+`","name":"android-import","group":"default","providerId":"`+serviceDeviceFixture+`","kind":"android","fingerprint":"`+registration["fingerprint"].(string)+`","fingerprintAlgorithm":"sha256","validUntil":"`+registration["validUntil"].(string)+`","notarizationConfigured":false,"custodyMode":"local_only"}`)
		case r.Method == http.MethodPost && r.URL.Path == "/api/service-keys/"+serviceKeyFixture+"/custody":
			if err := json.NewDecoder(r.Body).Decode(&custody); err != nil {
				t.Errorf("decode custody upload: %v", err)
			}
			raw, err := base64.StdEncoding.DecodeString(custody["pkcs12Base64"].(string))
			if err != nil {
				t.Errorf("decode uploaded PKCS#12: %v", err)
			}
			digest := sha256.Sum256(raw)
			custodyDigest = hex.EncodeToString(digest[:])
			writeJSON(w, http.StatusOK, `{"keyId":"`+serviceKeyFixture+`","custodyMode":"hive_encrypted","custodySha256":"`+custodyDigest+`","custodyUpdatedAt":"`+time.Now().UTC().Format(time.RFC3339)+`"}`)
		default:
			http.NotFound(w, r)
		}
	}))
	devicePath, err := privateServiceFile(app, "default", "devices", serviceDeviceFixture)
	if err != nil {
		t.Fatal(err)
	}
	if err := writePrivateJSON(devicePath, localServiceDevice{ID: serviceDeviceFixture, Name: "provider", Group: "default", Secret: "import-device-secret", Origin: server.URL}); err != nil {
		t.Fatal(err)
	}

	code, stdout, stderr := runCLI(t, app, "", "service", "key", "import", "android", "android-import",
		"--keystore", keystorePath, "--alias", "release", "--password-file", passwordPath)
	if code != 0 {
		t.Fatalf("Android import exit=%d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	expectedDigest := sha256.Sum256(keystore)
	if registration == nil || custody == nil || custody["password"] != "import password value" ||
		custody["alias"] != "release" || custodyDigest != hex.EncodeToString(expectedDigest[:]) {
		t.Fatalf("Android import did not complete encrypted custody upload: registration=%#v custody=%#v digest=%q", registration, custody, custodyDigest)
	}
	if !strings.Contains(stdout, "hive_encrypted") {
		t.Fatalf("Android import output omitted custody mode:\n%s", stdout)
	}
}

func TestInspectApplePKCS12RejectsMismatchedPrivateKey(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	privateKey, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	privateDER, err := x509.MarshalPKCS8PrivateKey(privateKey)
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(root, "private.pem"), pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: privateDER}), 0o600); err != nil {
		t.Fatal(err)
	}
	_, certificatePEM := createSigningTestCertificate(t)
	if err := os.WriteFile(filepath.Join(root, "certificate.pem"), certificatePEM, 0o600); err != nil {
		t.Fatal(err)
	}
	writeSigningTool(t, toolDir, "openssl", `
case " $* " in
  *" -nocerts "*) cat "$HOME/private.pem" ;;
  *) cat "$HOME/certificate.pem" ;;
esac
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	p12Path := filepath.Join(root, "mismatched.p12")
	passwordPath := filepath.Join(root, "mismatched.pass")
	writePrivateTestFile(t, p12Path, []byte("fake protected PKCS#12"))
	writePrivateTestFile(t, passwordPath, []byte("correct horse battery staple\n"))
	if _, err := inspectApplePKCS12Bundle(context.Background(), p12Path, passwordPath, false); err == nil || !strings.Contains(err.Error(), "不匹配") {
		t.Fatalf("mismatched PKCS#12 key/certificate accepted, err=%v", err)
	}
}

func TestImportApplePKCS12ToKeychainKeepsPasswordOutOfArgv(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	root := t.TempDir()
	toolDir := filepath.Join(root, "tools")
	if err := os.Mkdir(toolDir, 0o700); err != nil {
		t.Fatal(err)
	}
	writeSigningTool(t, toolDir, "security", `
printf '%s\n' "$@" > "$HOME/security.args"
cat > "$HOME/security.stdin"
`)
	t.Setenv("PATH", toolDir+string(os.PathListSeparator)+os.Getenv("PATH"))
	t.Setenv("HOME", root)
	p12Path := filepath.Join(root, "developer-id.p12")
	passwordPath := filepath.Join(root, "developer-id.pass")
	writePrivateTestFile(t, p12Path, []byte("protected PKCS#12"))
	writePrivateTestFile(t, passwordPath, []byte("{{SECRET_g2j2ybvi}}"))
	previousGOOS := runtimeGOOS
	runtimeGOOS = func() string { return "darwin" }
	defer func() { runtimeGOOS = previousGOOS }()
	if err := importApplePKCS12ToKeychain(context.Background(), p12Path, passwordPath); err != nil {
		t.Fatalf("importApplePKCS12ToKeychain: %v", err)
	}
	args, err := os.ReadFile(filepath.Join(root, "security.args"))
	if err != nil {
		t.Fatal(err)
	}
	stdin, err := os.ReadFile(filepath.Join(root, "security.stdin"))
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(args), "{{SECRET_g2j2ybvi}}") || strings.TrimSpace(string(args)) != "-i" || !strings.Contains(string(stdin), "{{SECRET_g2j2ybvi}}") {
		t.Fatalf("security import leaked its password into argv or omitted stdin: args=%q stdin=%q", args, stdin)
	}
}

func TestSigningKeyCustodyPreflightRejectsOversizedPKCS12(t *testing.T) {
	requirePOSIXSigningFixtures(t)
	stage := t.TempDir()
	writePrivateTestFile(t, filepath.Join(stage, androidKeystoreFile), make([]byte, maxCustodyPKCS12Bytes+1))
	writePrivateTestFile(t, filepath.Join(stage, androidPasswordFile), []byte("secure passphrase\n"))
	local := &localSigningKey{Kind: "android", Android: &localAndroidSigningKey{
		KeystoreFile: androidKeystoreFile, PasswordFile: androidPasswordFile, Alias: "release",
	}}
	if err := preflightSigningKeyCustodySize(stage, local); err == nil || !strings.Contains(err.Error(), "512 KiB") {
		t.Fatalf("oversized PKCS#12 passed custody preflight, err=%v", err)
	}
}
