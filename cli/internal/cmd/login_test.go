package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"regexp"
	"strings"
	"sync"
	"testing"

	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
)

const (
	testIssuedCredential = "issued-cli-credential-value"
	testCode             = "test-authorization-code"
)

func TestLoginLoopbackFlow(t *testing.T) {
	var mu sync.Mutex
	exchanged := map[string]string{}

	mux := http.NewServeMux()
	mux.HandleFunc("/api/cli/token", func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost {
			t.Errorf("exchange method = %s, want POST", r.Method)
		}
		var body map[string]string
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Errorf("decode exchange body: %v", err)
		}
		mu.Lock()
		exchanged = body
		mu.Unlock()
		if body["code"] != testCode {
			t.Errorf("exchange code = %q, want %q", body["code"], testCode)
		}
		if len(body["codeVerifier"]) != 43 {
			t.Errorf("verifier length = %d, want 43", len(body["codeVerifier"]))
		}
		writeJSON(w, http.StatusOK, `{
  "token": "`+testIssuedCredential+`",
  "tokenId": "tok-1",
  "name": "cli-test-device",
  "scopes": ["account:read", "tokens:read"],
  "expiresAt": "2030-01-01T00:00:00Z"
}`)
	})
	mux.HandleFunc("/api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		if got := r.Header.Get("Authorization"); got != "Bearer "+testIssuedCredential {
			t.Errorf("me Authorization = %q", got)
			hiveError(w, http.StatusUnauthorized, "E_UNAUTHENTICATED", "请先登录", "", "")
			return
		}
		writeJSON(w, http.StatusOK, meJSON("alice", "admin", "personal"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	app := testApp(t, server)
	params := make(chan url.Values, 1)
	app.OpenBrowser = func(raw string) error {
		parsed, err := url.Parse(raw)
		if err != nil {
			t.Errorf("authorize URL invalid: %v", err)
			return err
		}
		query := parsed.Query()
		params <- query
		go func() {
			callback := query.Get("redirect_uri")
			target := callback + "?code=" + url.QueryEscape(testCode) + "&state=" + url.QueryEscape(query.Get("state"))
			response, err := http.Get(target)
			if err == nil {
				_ = response.Body.Close()
			}
		}()
		return nil
	}

	code, stdout, stderr := runCLI(t, app, "", "auth", "login")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}

	select {
	case query := <-params:
		if !regexp.MustCompile(`^[0-9a-f]{32}$`).MatchString(query.Get("state")) {
			t.Errorf("state = %q", query.Get("state"))
		}
		if !regexp.MustCompile(`^[A-Za-z0-9_-]{43}$`).MatchString(query.Get("code_challenge")) {
			t.Errorf("code_challenge = %q", query.Get("code_challenge"))
		}
		if query.Get("method") != "S256" {
			t.Errorf("method = %q", query.Get("method"))
		}
		if !strings.HasPrefix(query.Get("redirect_uri"), "http://127.0.0.1:") ||
			!strings.HasSuffix(query.Get("redirect_uri"), "/callback") {
			t.Errorf("redirect_uri = %q", query.Get("redirect_uri"))
		}
		if query.Get("device_name") == "" {
			t.Error("device_name is empty")
		}
	default:
		t.Fatal("browser opener was not called")
	}

	mu.Lock()
	if exchanged["code"] != testCode {
		t.Errorf("exchange payload not captured: %#v", exchanged)
	}
	mu.Unlock()

	cred, found, err := app.CredStore.Get("default")
	if err != nil || !found {
		t.Fatalf("credential not saved: found=%v err=%v", found, err)
	}
	if cred.Token != testIssuedCredential || cred.TokenID != "tok-1" || cred.Origin != server.URL {
		t.Fatalf("stored credential = %#v", cred)
	}
	if !strings.Contains(stdout, "账号: alice") {
		t.Fatalf("stdout missing account:\n%s", stdout)
	}
	if !strings.Contains(stderr, "登录成功") {
		t.Fatalf("stderr missing success notice:\n%s", stderr)
	}
	if strings.Contains(stdout+stderr, testIssuedCredential) {
		t.Fatal("credential leaked into command output")
	}
}

func TestLoginStateMismatch(t *testing.T) {
	exchangeCalls := 0
	var mu sync.Mutex
	mux := http.NewServeMux()
	mux.HandleFunc("/api/cli/token", func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		exchangeCalls++
		mu.Unlock()
		writeJSON(w, http.StatusOK, `{"token":"unexpected","tokenId":"x"}`)
	})
	mux.HandleFunc("/api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, meJSON("alice", "admin", "personal"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	app := testApp(t, server)
	app.OpenBrowser = func(raw string) error {
		parsed, _ := url.Parse(raw)
		query := parsed.Query()
		go func() {
			target := query.Get("redirect_uri") + "?code=" + url.QueryEscape(testCode) + "&state=wrong-state"
			response, err := http.Get(target)
			if err == nil {
				_ = response.Body.Close()
			}
		}()
		return nil
	}

	code, _, stderr := runCLI(t, app, "", "auth", "login")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "state 校验失败") {
		t.Fatalf("stderr missing state error:\n%s", stderr)
	}
	mu.Lock()
	defer mu.Unlock()
	if exchangeCalls != 0 {
		t.Fatalf("exchange should not be called on state mismatch (calls=%d)", exchangeCalls)
	}
	if _, found, _ := app.CredStore.Get("default"); found {
		t.Fatal("credential must not be saved on state mismatch")
	}
}

func TestLoginTimeout(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	app.OpenBrowser = func(string) error { return nil }

	code, _, stderr := runCLI(t, app, "", "auth", "login", "--timeout", "150ms")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "超时") {
		t.Fatalf("stderr missing timeout message:\n%s", stderr)
	}
	if _, found, _ := app.CredStore.Get("default"); found {
		t.Fatal("credential must not be saved on timeout")
	}
}

func TestLoginAccessDenied(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	app.OpenBrowser = func(raw string) error {
		parsed, _ := url.Parse(raw)
		query := parsed.Query()
		go func() {
			target := query.Get("redirect_uri") + "?error=access_denied&state=" + url.QueryEscape(query.Get("state"))
			response, err := http.Get(target)
			if err == nil {
				_ = response.Body.Close()
			}
		}()
		return nil
	}

	code, _, stderr := runCLI(t, app, "", "auth", "login")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "access_denied") {
		t.Fatalf("stderr missing denial:\n%s", stderr)
	}
	if _, found, _ := app.CredStore.Get("default"); found {
		t.Fatal("credential must not be saved when access is denied")
	}
}

func TestLoginBrowserOpenFailureStillWaits(t *testing.T) {
	mux := http.NewServeMux()
	mux.HandleFunc("/api/cli/token", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, `{"token":"`+testIssuedCredential+`","tokenId":"tok-1","name":"cli","scopes":["account:read"],"expiresAt":"2030-01-01T00:00:00Z"}`)
	})
	mux.HandleFunc("/api/auth/me", func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, meJSON("alice", "admin", "personal"))
	})
	server := httptest.NewServer(mux)
	defer server.Close()

	app := testApp(t, server)
	app.OpenBrowser = func(raw string) error {
		parsed, _ := url.Parse(raw)
		query := parsed.Query()
		go func() {
			target := query.Get("redirect_uri") + "?code=" + url.QueryEscape(testCode) + "&state=" + url.QueryEscape(query.Get("state"))
			response, err := http.Get(target)
			if err == nil {
				_ = response.Body.Close()
			}
		}()
		return &openBrowserError{}
	}

	code, _, stderr := runCLI(t, app, "", "auth", "login")
	if code != 0 {
		t.Fatalf("exit code = %d, want 0 (browser failure must be non-fatal)\n%s", code, stderr)
	}
	if !strings.Contains(stderr, "无法自动打开浏览器") {
		t.Fatalf("stderr missing browser warning:\n%s", stderr)
	}
}

type openBrowserError struct{}

func (*openBrowserError) Error() string { return "no browser available" }

func TestLoginTokenStdin(t *testing.T) {
	const manualCredential = "manual-stdin-credential-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path == "/api/auth/me" {
			if got := r.Header.Get("Authorization"); got != "Bearer "+manualCredential {
				t.Errorf("Authorization = %q", got)
			}
			writeJSON(w, http.StatusOK, meJSON("alice", "admin", "personal"))
			return
		}
		t.Errorf("unexpected path %s", r.URL.Path)
		http.NotFound(w, r)
	}))
	defer server.Close()

	app := testApp(t, server)
	code, stdout, stderr := runCLI(t, app, manualCredential+"\n", "auth", "login", "--token-stdin")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	cred, found, _ := app.CredStore.Get("default")
	if !found || cred.Token != manualCredential {
		t.Fatalf("credential = %#v (found=%v)", cred, found)
	}
	if !strings.Contains(stderr, "没有令牌 id") {
		t.Fatalf("stderr missing manual-credential warning:\n%s", stderr)
	}
	if strings.Contains(stdout+stderr, manualCredential) {
		t.Fatal("credential leaked into command output")
	}
}

func TestLoginTokenStdinEmpty(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	code, _, stderr := runCLI(t, app, "\n", "auth", "login", "--token-stdin")
	if code != 2 {
		t.Fatalf("exit code = %d, want 2", code)
	}
	if !strings.Contains(stderr, "令牌为空") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestWhoamiJSON(t *testing.T) {
	const stored = "stored-cli-credential-value"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/me" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+stored {
			t.Errorf("Authorization = %q", got)
		}
		writeJSON(w, http.StatusOK, meJSON("alice", "admin", "personal"))
	}))
	defer server.Close()

	app := testApp(t, server)
	seedCredential(t, app, credentials.Credential{
		Token:     stored,
		TokenID:   "tok-1",
		Name:      "cli-device",
		Scopes:    []string{"account:read", "tokens:read"},
		ExpiresAt: "2030-01-01T00:00:00Z",
		Origin:    server.URL,
	})

	code, stdout, stderr := runCLI(t, app, "", "auth", "whoami", "-o", "json")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	var snapshot map[string]any
	if err := json.Unmarshal([]byte(stdout), &snapshot); err != nil {
		t.Fatalf("stdout is not JSON: %v\n%s", err, stdout)
	}
	account := snapshot["account"].(map[string]any)
	if account["username"] != "alice" || account["role"] != "admin" {
		t.Fatalf("account = %#v", account)
	}
	capabilities := snapshot["capabilities"].([]any)
	if len(capabilities) != 2 || capabilities[0] != "account:read" || capabilities[1] != "tokens:read" {
		t.Fatalf("capabilities = %#v", capabilities)
	}
	tokenMeta := snapshot["token"].(map[string]any)
	if tokenMeta["id"] != "tok-1" {
		t.Fatalf("token meta = %#v", tokenMeta)
	}
	if strings.Contains(stdout, stored) {
		t.Fatal("credential leaked into whoami output")
	}
}

func TestWhoamiTable(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		writeJSON(w, http.StatusOK, meJSON("alice", "admin", "personal"))
	}))
	defer server.Close()
	app := testApp(t, server)
	seedCredential(t, app, credentials.Credential{Token: "stored-value", TokenID: "tok-1", Origin: server.URL})

	code, stdout, stderr := runCLI(t, app, "", "auth", "whoami")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	for _, want := range []string{"账号: alice", "角色:", "能力: account:read", "Profile: default", "Origin: " + server.URL} {
		if !strings.Contains(stdout, want) {
			t.Errorf("stdout missing %q:\n%s", want, stdout)
		}
	}
}

func TestWhoamiNotLoggedIn(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	code, stdout, stderr := runCLI(t, app, "", "auth", "whoami")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if stdout != "" {
		t.Fatalf("stdout should be empty, got %q", stdout)
	}
	if !strings.Contains(stderr, "未登录") || !strings.Contains(stderr, "hive auth login") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestWhoamiRejectsOriginMismatch(t *testing.T) {
	server := httptest.NewServer(http.NotFoundHandler())
	defer server.Close()
	app := testApp(t, server)
	seedCredential(t, app, credentials.Credential{Token: "stored-value", Origin: "https://other.example.com"})

	code, _, stderr := runCLI(t, app, "", "auth", "whoami")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1", code)
	}
	if !strings.Contains(stderr, "不一致") {
		t.Fatalf("stderr = %s", stderr)
	}
}

func TestLogoutRevokesAndClears(t *testing.T) {
	var mu sync.Mutex
	revoked := ""
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodDelete || r.URL.Path != "/api/tokens/tok-1" {
			t.Errorf("unexpected request %s %s", r.Method, r.URL.Path)
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer stored-value" {
			t.Errorf("Authorization = %q", got)
		}
		mu.Lock()
		revoked = r.URL.Path
		mu.Unlock()
		writeJSON(w, http.StatusOK, `{"revoked":true}`)
	}))
	defer server.Close()

	app := testApp(t, server)
	seedCredential(t, app, credentials.Credential{Token: "stored-value", TokenID: "tok-1", Origin: server.URL})

	code, _, stderr := runCLI(t, app, "", "auth", "logout")
	if code != 0 {
		t.Fatalf("exit code = %d\nstderr=%s", code, stderr)
	}
	mu.Lock()
	gotRevoked := revoked
	mu.Unlock()
	if gotRevoked != "/api/tokens/tok-1" {
		t.Fatalf("revoke path = %q", gotRevoked)
	}
	if _, found, _ := app.CredStore.Get("default"); found {
		t.Fatal("local credential not cleared")
	}

	code, _, stderr = runCLI(t, app, "", "auth", "logout")
	if code != 0 {
		t.Fatalf("second logout exit = %d", code)
	}
	if !strings.Contains(stderr, "已是登出状态") {
		t.Fatalf("second logout stderr = %s", stderr)
	}
}

func TestLogoutManualCredentialOnlyClearsLocal(t *testing.T) {
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		t.Errorf("manual credential logout must not call the API, got %s %s", r.Method, r.URL.Path)
	}))
	defer server.Close()

	app := testApp(t, server)
	seedCredential(t, app, credentials.Credential{Token: "manual-value", Origin: server.URL})
	code, _, stderr := runCLI(t, app, "", "auth", "logout")
	if code != 0 {
		t.Fatalf("exit code = %d", code)
	}
	if !strings.Contains(stderr, "没有令牌 id") {
		t.Fatalf("stderr = %s", stderr)
	}
	if _, found, _ := app.CredStore.Get("default"); found {
		t.Fatal("local credential not cleared")
	}
}
