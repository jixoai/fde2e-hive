package httpapi_test

import (
	"context"
	"encoding/base64"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
)

func TestServiceSigningCustodyRotationFailsClosedAndReencrypts(t *testing.T) {
	pool := requireSecurityDatabase(t)
	ctx := context.Background()
	suffix := randomSuffix(t)
	password := "custody rotation " + suffix + " 123"
	username := "custrot" + suffix
	accountID := seedAccount(t, pool, accountSeed{Username: username, Password: password})
	_ = accountID

	keyA := strings.Repeat("a", 40)
	keyB := strings.Repeat("b", 40)
	keyC := strings.Repeat("c", 40)
	newEnv := func(cfgKey string, previous ...string) *testEnv {
		env, _ := newServerTestEnv(t, pool, func(cfg *httpapi.Config) {
			cfg.ServiceSigningCustodyKey = cfgKey
			cfg.ServiceSigningCustodyPreviousKeys = previous
		})
		loginOK(t, env, username, password)
		return env
	}
	bind := func(env *testEnv, name string) string {
		res := env.do(t, http.MethodPost, "/api/devices", mustJSON(t, map[string]any{"name": name, "group": "default"}), nil)
		if res.status != http.StatusOK {
			t.Fatalf("bind device: %d %s", res.status, res.body)
		}
		return decode(t, res.body)["secret"].(string)
	}

	envA := newEnv(keyA)
	provASecret := bind(envA, "prov-"+suffix)
	validUntil := time.Now().Add(365 * 24 * time.Hour).UTC().Truncate(time.Second)
	keyRes := envA.do(t, http.MethodPost, "/api/service-keys", mustJSON(t, map[string]any{
		"name": "rot-" + suffix, "kind": "android", "fingerprint": sha256HexOf("rot-" + suffix),
		"fingerprintAlgorithm": "sha256", "validUntil": validUntil,
	}), map[string]string{"X-Hive-Device": provASecret})
	if keyRes.status != http.StatusOK {
		t.Fatalf("add custody key: %d %s", keyRes.status, keyRes.body)
	}
	keyID := decode(t, keyRes.body)["id"].(string)
	rawP12 := []byte("ROTATED-PKCS12-" + suffix)
	uploadRes := envA.do(t, http.MethodPost, "/api/service-keys/"+keyID+"/custody", mustJSON(t, map[string]any{
		"pkcs12Base64": base64.StdEncoding.EncodeToString(rawP12), "password": "p12-" + suffix, "alias": "release",
	}), map[string]string{"X-Hive-Device": provASecret})
	if uploadRes.status != http.StatusOK {
		t.Fatalf("upload custody: %d %s", uploadRes.status, uploadRes.body)
	}
	var before []byte
	if err := pool.QueryRow(ctx, `SELECT custody_blob_enc FROM service_signing_keys WHERE id=$1`, keyID).Scan(&before); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(string(before), "ROTATED-PKCS12") {
		t.Fatal("custody ciphertext leaked plaintext")
	}

	// A different active key without the previous key must fail closed (503),
	// not silently fall back to another configured key.
	envB := newEnv(keyB)
	provBSecret := bind(envB, "provb-"+suffix)
	mismatch := envB.do(t, http.MethodGet, "/api/service-keys/"+keyID+"/custody", "", map[string]string{"X-Hive-Device": provBSecret})
	if mismatch.status != http.StatusServiceUnavailable {
		t.Fatalf("key mismatch status=%d body=%s, want 503", mismatch.status, mismatch.body)
	}

	// Retaining the old key decrypts the existing blob and re-encrypts it with
	// the new active key in the same audited pull.
	envC := newEnv(keyC, keyA)
	provCSecret := bind(envC, "provc-"+suffix)
	pulled := envC.do(t, http.MethodGet, "/api/service-keys/"+keyID+"/custody", "", map[string]string{"X-Hive-Device": provCSecret})
	if pulled.status != http.StatusOK {
		t.Fatalf("rotation pull with previous key: %d %s", pulled.status, pulled.body)
	}
	body := decode(t, pulled.body)
	if body["pkcs12Base64"] != base64.StdEncoding.EncodeToString(rawP12) {
		t.Fatalf("rotated pull payload mismatch: %s", pulled.body)
	}
	var after []byte
	if err := pool.QueryRow(ctx, `SELECT custody_blob_enc FROM service_signing_keys WHERE id=$1`, keyID).Scan(&after); err != nil {
		t.Fatal(err)
	}
	if len(after) == 0 || string(after) == string(before) {
		t.Fatal("pull with previous key did not re-encrypt custody ciphertext")
	}
	// The old active key can no longer decrypt after re-encryption.
	retryA := envA.do(t, http.MethodGet, "/api/service-keys/"+keyID+"/custody", "", map[string]string{"X-Hive-Device": provASecret})
	if retryA.status != http.StatusServiceUnavailable {
		t.Fatalf("old active key status=%d body=%s, want 503 after re-encryption", retryA.status, retryA.body)
	}
	// And a server configured with only the new key can now decrypt it.
	envD := newEnv(keyC)
	provDSecret := bind(envD, "provd-"+suffix)
	final := envD.do(t, http.MethodGet, "/api/service-keys/"+keyID+"/custody", "", map[string]string{"X-Hive-Device": provDSecret})
	if final.status != http.StatusOK {
		t.Fatalf("new key cannot decrypt re-encrypted custody: %d %s", final.status, final.body)
	}
}
