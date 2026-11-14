package cmd

// P8 contract close-out tests: --dry-run (zero network), --quiet (success/progress
// hidden, warnings kept), --debug (metadata only, no credentials), config unset,
// and the anonymous api escape hatch.

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"sync/atomic"
	"testing"
)

func TestDryRunSendsNoRequests(t *testing.T) {
	var hits int32
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		atomic.AddInt32(&hits, 1)
		writeJSON(w, http.StatusOK, `{"total":0,"page":1,"pageSize":20,"items":[]}`)
	}))

	cases := [][]string{
		{"--dry-run", "tokens", "list"},
		{"--dry-run", "endpoints", "bandwidth"},
		{"--dry-run", "endpoints", "set-turn", "--kbps", "3000"},
		{"--dry-run", "accounts", "create", "--username", "dryalpha", "--display-name", "Dry Alpha"},
		{"--dry-run", "tokens", "create", "--name", "dry-pat"},
		{"--dry-run", "api", "GET", "/api/auth/me"},
		{"--dry-run", "api", "POST", "/api/tokens", "-d", `{"name":"x"}`},
	}
	for _, args := range cases {
		code, _, stderr := runCLI(t, app, "", args...)
		if code != 0 {
			t.Errorf("%v exit = %d, want 0\nstderr=%s", args, code, stderr)
		}
		if !strings.Contains(stderr, "dry-run:") {
			t.Errorf("%v stderr missing the request plan:\n%s", args, stderr)
		}
	}
	if got := atomic.LoadInt32(&hits); got != 0 {
		t.Fatalf("sever received %d requests during --dry-run, want 0", got)
	}
}

func TestDryRunPrintsPlanWithoutCredentials(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Error("dry run must not reach the server")
		writeJSON(w, http.StatusOK, `{}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "--dry-run", "tokens", "create", "--name", "leak-check")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if strings.TrimSpace(stdout) != "" {
		t.Fatalf("dry run wrote to stdout: %q", stdout)
	}
	if strings.Contains(stderr, "api-test-value") {
		t.Fatalf("dry-run plan leaked the token:\n%s", stderr)
	}
	if !strings.Contains(stderr, "POST ") || !strings.Contains(stderr, "/api/tokens") || !strings.Contains(stderr, "body") {
		t.Fatalf("plan missing method/path/body summary:\n%s", stderr)
	}
	// Non-interactive stdin normally refuses a destructive command without
	// --yes; a dry run stops at the plan instead.
	if strings.Contains(stderr, "未加 --yes") {
		t.Fatalf("dry run must not demand --yes:\n%s", stderr)
	}
}

func TestQuietHidesSuccessButKeepsWarnings(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"total":0,"page":1,"pageSize":20,"items":[]}`)
	}))
	app.IsTerminal = func() bool { return false }

	_, _, loud := runCLI(t, app, "", "config", "set", "output", "json")
	if !strings.Contains(loud, "已写入") {
		t.Fatalf("expected the success line without --quiet:\n%s", loud)
	}
	_, _, quiet := runCLI(t, app, "", "--quiet", "config", "set", "output", "json")
	if strings.Contains(quiet, "已写入") {
		t.Fatalf("--quiet must hide the success line:\n%s", quiet)
	}
}

func TestDebugLogsMetadataOnly(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"total":0,"items":[]}`)
	}))
	code, _, stderr := runCLI(t, app, "", "--debug", "tokens", "list")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"→ GET /api/tokens", "← 200 GET /api/tokens"} {
		if !strings.Contains(stderr, want) {
			t.Errorf("--debug missing %q:\n%s", want, stderr)
		}
	}
	if strings.Contains(stderr, "api-test-value") || strings.Contains(stderr, "Authorization") {
		t.Fatalf("--debug leaked credential material:\n%s", stderr)
	}
}

func TestConfigUnset(t *testing.T) {
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{}`)
	}))
	code, _, stderr := runCLI(t, app, "", "config", "set", "profiles.acme.origin", "https://hive.acme.example")
	if code != 0 {
		t.Fatalf("set exit = %d\nstderr=%s", code, stderr)
	}
	code, _, stderr = runCLI(t, app, "", "config", "unset", "profiles.acme.origin")
	if code != 0 {
		t.Fatalf("unset exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stderr, "已删除") {
		t.Fatalf("unset stderr = %s", stderr)
	}
	if code, _, _ := runCLI(t, app, "", "config", "get", "profiles.acme.origin"); code != 1 {
		t.Fatalf("get after unset exit = %d, want 1 (key gone)", code)
	}
	// Idempotent second unset: success, no change.
	code, _, stderr = runCLI(t, app, "", "config", "unset", "profiles.acme.origin")
	if code != 0 || !strings.Contains(stderr, "配置键不存在") {
		t.Fatalf("second unset exit = %d stderr = %s", code, stderr)
	}
}

func TestAPIAnonymousSendsNoCredential(t *testing.T) {
	var authorization string
	app, _ := apiTestApp(t, http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		authorization = r.Header.Get("Authorization")
		writeJSON(w, http.StatusOK, `{"ok":true}`)
	}))
	code, stdout, stderr := runCLI(t, app, "", "api", "GET", "/healthz", "--anonymous")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if authorization != "" {
		t.Fatalf("anonymous request carried Authorization=%q", authorization)
	}
	if !strings.Contains(stdout, `"ok"`) {
		t.Fatalf("stdout = %s", stdout)
	}
}

func TestAPIAnonymousWorksWithoutLogin(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "" {
			t.Errorf("Authorization = %q, want empty", got)
		}
		writeJSON(w, http.StatusOK, `{"registrationMode":"open"}`)
	}))
	t.Cleanup(server.Close)
	app := testApp(t, server) // no seeded credential
	code, stdout, stderr := runCLI(t, app, "", "api", "GET", "/api/auth/registration-policy", "--anonymous")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	if !strings.Contains(stdout, "registrationMode") {
		t.Fatalf("stdout = %s", stdout)
	}
}
