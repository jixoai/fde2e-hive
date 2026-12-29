package cmd

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/cli/internal/config"
	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
)

// testApp builds an App whose config/credentials live in a temporary HOME and
// whose HTTP client talks to server. The credential store is always the 0600
// file backend so tests never touch the real OS keychain.
func testApp(t *testing.T, server *httptest.Server) *App {
	t.Helper()
	home := t.TempDir()
	configPath := config.DefaultPath(home)
	writeTestConfig(t, configPath, server.URL)

	httpClient := &http.Client{
		Transport: server.Client().Transport,
		CheckRedirect: func(*http.Request, []*http.Request) error {
			return http.ErrUseLastResponse
		},
	}
	return &App{
		Version:     "test",
		Commit:      "test-commit",
		BuildDate:   "2026-01-01T00:00:00Z",
		Out:         &bytes.Buffer{},
		Err:         &bytes.Buffer{},
		In:          strings.NewReader(""),
		Getenv:      func(string) string { return "" },
		HomeDir:     func() (string, error) { return home, nil },
		Ctx:         context.Background(),
		HTTPClient:  httpClient,
		OpenBrowser: func(string) error { return nil },
		CredStore:   credentials.NewFileStore(credentials.DefaultPath(home)),
		Now:         time.Now,
	}
}

func newNotFoundServer(t *testing.T) *httptest.Server {
	t.Helper()
	server := httptest.NewServer(http.NotFoundHandler())
	t.Cleanup(server.Close)
	return server
}

func writeTestConfig(t *testing.T, path, origin string) {
	t.Helper()
	// Test servers play both the Hive API and the unified login center by
	// default; tests that split the two origins set accounts_origin explicitly
	// (writeTestConfigOrigins).
	writeTestConfigOrigins(t, path, origin, origin)
}

func writeTestConfigOrigins(t *testing.T, path, origin, accountsOrigin string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
		t.Fatalf("mkdir config: %v", err)
	}
	content := fmt.Sprintf("default_profile = \"default\"\n\n[profiles.default]\norigin = %q\naccounts_origin = %q\n", origin, accountsOrigin)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

// runCLI executes one command with fresh output buffers and returns
// (exit code, stdout, stderr).
func runCLI(t *testing.T, app *App, stdin string, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut bytes.Buffer
	app.Out = &out
	app.Err = &errOut
	app.In = strings.NewReader(stdin)
	code := app.Run(args)
	return code, out.String(), errOut.String()
}

func seedCredential(t *testing.T, app *App, cred credentials.Credential) {
	t.Helper()
	if err := app.CredStore.Set("default", cred); err != nil {
		t.Fatalf("seed credential: %v", err)
	}
}

func seedProfileCredential(t *testing.T, app *App, profile string, cred credentials.Credential) {
	t.Helper()
	if err := app.CredStore.Set(profile, cred); err != nil {
		t.Fatalf("seed credential for %s: %v", profile, err)
	}
}

func (a *App) configPathForTest(t *testing.T) string {
	t.Helper()
	path, err := a.configPath()
	if err != nil {
		t.Fatalf("configPath: %v", err)
	}
	return path
}

func writeTwoProfiles(t *testing.T, path, defaultOrigin, acmeOrigin string) {
	t.Helper()
	content := fmt.Sprintf(`default_profile = "default"

[profiles.default]
origin = %q

[profiles.acme]
origin = %q
`, defaultOrigin, acmeOrigin)
	if err := os.WriteFile(path, []byte(content), 0o600); err != nil {
		t.Fatalf("write config: %v", err)
	}
}

func meJSON(username, role, realm string) string {
	return fmt.Sprintf(`{
  "account": {
    "id": "acct-1",
    "username": %q,
    "displayName": "Alice Example",
    "email": "alice@example.com",
    "role": %q,
    "roleLabel": "管理员",
    "realm": %q,
    "realmLabel": "内部员工",
    "actorKind": "human",
    "actorKindLabel": "人类",
    "status": "active",
    "statusLabel": "正常",
    "mustChangePassword": false,
    "createdAt": "2026-01-01T00:00:00Z",
    "technical": {}
  },
  "capabilities": [
    {"capability": "account:read", "slug": "account:read", "name": "账号信息", "description": "", "source": "manual", "inherited": false, "inheritedFromParent": false},
    {"capability": "tokens:read", "slug": "tokens:read", "name": "查看令牌", "description": "", "source": "manual", "inherited": false, "inheritedFromParent": false}
  ],
  "mustChangePassword": false
}`, username, role, realm)
}

func writeJSON(w http.ResponseWriter, status int, body string) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_, _ = w.Write([]byte(body))
}

func hiveError(w http.ResponseWriter, status int, code, message, hint, action string) {
	writeJSON(w, status, fmt.Sprintf(
		`{"code":%q,"message":%q,"hint":%q,"action":%q}`, code, message, hint, action))
}
