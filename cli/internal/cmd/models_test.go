package cmd

import (
	"net/http"
	"os"
	"strings"
	"testing"
)

func TestModelsDevicesSyncWireAndDeviceSecretHeader(t *testing.T) {
	var seenMethod, seenPath, seenAuth, seenSecret string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod, seenPath = r.Method, r.URL.Path
		seenAuth = r.Header.Get("Authorization")
		seenSecret = r.Header.Get("X-Model-Device-Secret")
		writeJSON(w, http.StatusOK, `{
			"revision":7,"changed":true,
			"activeProfile":{"id":"p-1","config":{"schemaVersion":2,"routes":{"vision":"a6api/deepseek-v4.1-flash"}}}
		}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "models", "devices", "sync", "mac-device-01",
		"--device-secret", "plain-secret", "--revision", "7", "--wait", "5", "-o", "json")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if seenMethod != http.MethodGet || seenPath != "/api/models/devices/mac-device-01/sync" {
		t.Fatalf("wire = %s %s", seenMethod, seenPath)
	}
	if seenAuth != "Bearer api-test-value" {
		t.Fatalf("Authorization = %q", seenAuth)
	}
	if seenSecret != "plain-secret" {
		t.Fatalf("X-Model-Device-Secret = %q", seenSecret)
	}
	mustContain(t, stdout, `"revision": 7`, "stdout")
}

func TestModelsProfilesCreateReadsConfigFile(t *testing.T) {
	var body map[string]any
	var seenPath string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.Path
		body = readJSONBody(t, r)
		writeJSON(w, http.StatusCreated, `{"profile":{"id":"p-new","name":"主模型","scope":"shared","version":1,"config":{}}}`)
	}))
	configFile := t.TempDir() + "/modeldoc.json"
	if err := os.WriteFile(configFile, []byte(`{"schemaVersion":2,"providers":[],"models":[]}`), 0o600); err != nil {
		t.Fatalf("write config file: %v", err)
	}
	code, stdout, stderr := runCLI(t, app, "", "models", "profiles", "create",
		"--name", "主模型", "--config", configFile, "--yes")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if seenPath != "/api/models/profiles" {
		t.Fatalf("path = %s", seenPath)
	}
	if body["name"] != "主模型" {
		t.Fatalf("body = %#v", body)
	}
	config, ok := body["config"].(map[string]any)
	if !ok || config["schemaVersion"] != float64(2) {
		t.Fatalf("config = %#v", body["config"])
	}
	mustContain(t, stdout, "p-new", "stdout")
}

func TestModelsDevicesRegisterHashesSecretLocally(t *testing.T) {
	var body map[string]any
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body = readJSONBody(t, r)
		writeJSON(w, http.StatusOK, `{"device":{"deviceId":"mac-device-01","name":"Mac","platform":"macOS","online":true}}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "models", "devices", "register",
		"--device-id", "mac-device-01", "--name", "Mac", "--platform", "macOS", "--secret", "plain-secret")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	hash, _ := body["secretHash"].(string)
	if len(hash) != 64 || strings.Contains(hash, "plain-secret") {
		t.Fatalf("secretHash = %q", hash)
	}
	if hash != sha256HexCLI("plain-secret") {
		t.Fatalf("secretHash = %q, want sha256(plain-secret)", hash)
	}
	if strings.Contains(stdout+stderr, "plain-secret") {
		t.Fatal("plain secret leaked to output")
	}
	mustContain(t, stdout, "mac-device-01", "stdout")
}

func TestModelsProfilesListWire(t *testing.T) {
	var seenPath string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenPath = r.URL.RequestURI()
		writeJSON(w, http.StatusOK, `{"items":[{"id":"p-1","name":"默认","scope":"shared","version":2,"updatedAt":"2026-12-21T00:00:00Z"}]}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "models", "profiles", "list")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if seenPath != "/api/models/profiles" {
		t.Fatalf("path = %s", seenPath)
	}
	mustContain(t, stdout, "默认", "stdout")
	mustContain(t, stdout, "shared", "stdout")
}
