package cmd

import (
	"net/http"
	"strings"
	"testing"
)

func TestTokenAPIMeWireAndOutputs(t *testing.T) {
	var seenMethod, seenPath, seenAuth string
	var body map[string]any
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod, seenPath = r.Method, r.URL.Path
		seenAuth = r.Header.Get("Authorization")
		body = readJSONBody(t, r)
		writeJSON(w, http.StatusOK, `{
			"name":"token-api-test","readOnly":false,"version":"v0.1.6972",
			"models":[{"id":"m1"},{"id":"m2"}],"limits":[{"window":"day"}],
			"usage":{"total":42},"topModels":[{"id":"m1"}]
		}`)
	}))

	code, stdout, stderr := runCLI(t, app, "", "token-api", "me", "--api-key", "sk-magpie-key-aaa-aaaaaa")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if seenMethod != http.MethodPost || seenPath != "/api/token-api/magpie/me" {
		t.Fatalf("wire = %s %s", seenMethod, seenPath)
	}
	if seenAuth != "Bearer api-test-value" {
		t.Fatalf("Authorization = %q", seenAuth)
	}
	if body["apiKey"] != "sk-magpie-key-aaa-aaaaaa" {
		t.Fatalf("body = %#v", body)
	}
	mustContain(t, stdout, "token-api-test", "stdout")
	mustContain(t, stdout, "v0.1.6972", "stdout")

	code, stdout, stderr = runCLI(t, app, "", "token-api", "me", "--api-key", "sk-magpie-key-aaa-aaaaaa", "-o", "json")
	if code != 0 {
		t.Fatalf("json exit = %d stderr=%s", code, stderr)
	}
	mustContain(t, stdout, `"version": "v0.1.6972"`, "json stdout")
}

func TestTokenAPIMeRequiresAPIKey(t *testing.T) {
	app, _ := apiTestApp(t, http.NotFoundHandler())
	code, _, stderr := runCLI(t, app, "", "token-api", "me")
	if code == 0 {
		t.Fatal("expected usage failure without --api-key")
	}
	if !strings.Contains(stderr, "api-key") {
		t.Fatalf("stderr should mention --api-key:\n%s", stderr)
	}
}

func TestTokenAPICodesRevealWire(t *testing.T) {
	var seenMethod, seenPath string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		seenMethod, seenPath = r.Method, r.URL.Path
		writeJSON(w, http.StatusOK, `{"plaintext":"TK-AAAA-BBBB-CCCC-DDDD"}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "token-api", "codes", "reveal", "code-1")
	if code != 0 {
		t.Fatalf("exit = %d stderr=%s", code, stderr)
	}
	if seenMethod != http.MethodPost || seenPath != "/api/token-api/codes/code-1/reveal" {
		t.Fatalf("wire = %s %s", seenMethod, seenPath)
	}
	mustContain(t, stdout, "TK-AAAA-BBBB-CCCC-DDDD", "stdout")
}
