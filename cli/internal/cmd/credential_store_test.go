package cmd

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"runtime"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/cli/internal/credentials"
)

// fileStoreApp returns a test App whose credential store is resolved from the
// environment (CredStore nil) with HIVE_CREDENTIAL_STORE pinned to envValue.
func fileStoreApp(t *testing.T, server *httptest.Server, envValue string) *App {
	t.Helper()
	app := testApp(t, server)
	app.CredStore = nil
	app.Getenv = func(key string) string {
		if key == credentials.EnvStore {
			return envValue
		}
		return ""
	}
	return app
}

func TestCredentialStoreHonorsFileEnv(t *testing.T) {
	app := fileStoreApp(t, newNotFoundServer(t), "file")
	home, err := app.HomeDir()
	if err != nil {
		t.Fatalf("HomeDir: %v", err)
	}

	store, err := app.credentialStore()
	if err != nil {
		t.Fatalf("credentialStore: %v", err)
	}
	file, ok := store.(*credentials.FileStore)
	if !ok {
		t.Fatalf("store type = %T, want *credentials.FileStore", store)
	}
	if file.Path != credentials.DefaultPath(home) {
		t.Fatalf("file path = %q, want %q", file.Path, credentials.DefaultPath(home))
	}
}

func TestCredentialStoreRejectsUnknownEnv(t *testing.T) {
	app := fileStoreApp(t, newNotFoundServer(t), "keyring")
	if _, err := app.credentialStore(); err == nil {
		t.Fatal("unknown HIVE_CREDENTIAL_STORE value must fail")
	} else if !strings.Contains(err.Error(), credentials.EnvStore) {
		t.Fatalf("error = %v, want the variable name", err)
	}
}

func TestUnknownCredentialStoreEnvFailsCommand(t *testing.T) {
	app := fileStoreApp(t, newNotFoundServer(t), "keyring")
	code, stdout, stderr := runCLI(t, app, "", "auth", "logout")
	if code != 1 {
		t.Fatalf("exit code = %d, want 1\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if !strings.Contains(stderr, credentials.EnvStore) || !strings.Contains(stderr, "keyring") {
		t.Fatalf("stderr should name the variable and the rejected value:\n%s", stderr)
	}
	if stdout != "" {
		t.Fatalf("stdout should stay empty, got %q", stdout)
	}
}

// TestFileStoreAuthFlow drives login → whoami → logout with
// HIVE_CREDENTIAL_STORE=file and no injected store, asserting that the whole
// auth surface works off the 0600 file alone (CI / no Keychain prompt path).
func TestFileStoreAuthFlow(t *testing.T) {
	const token = "file-store-stdin-credential"
	server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/api/auth/me" {
			http.NotFound(w, r)
			return
		}
		if got := r.Header.Get("Authorization"); got != "Bearer "+token {
			t.Errorf("Authorization = %q", got)
		}
		writeJSON(w, http.StatusOK, meJSON("alice", "admin", "personal"))
	}))
	defer server.Close()

	app := fileStoreApp(t, server, "file")
	home, err := app.HomeDir()
	if err != nil {
		t.Fatalf("HomeDir: %v", err)
	}
	credentialPath := credentials.DefaultPath(home)

	code, stdout, stderr := runCLI(t, app, token+"\n", "auth", "login", "--token-stdin")
	if code != 0 {
		t.Fatalf("login exit = %d\nstdout=%s\nstderr=%s", code, stdout, stderr)
	}
	if _, ok := app.CredStore.(*credentials.FileStore); !ok {
		t.Fatalf("credential store = %T, want *credentials.FileStore", app.CredStore)
	}
	if strings.Contains(stdout+stderr, token) {
		t.Fatal("credential leaked into command output")
	}

	cred, found, err := credentials.NewFileStore(credentialPath).Get("default")
	if err != nil || !found || cred.Token != token {
		t.Fatalf("credential file = (%#v, %v, %v)", cred, found, err)
	}
	if runtime.GOOS != "windows" {
		info, err := os.Stat(credentialPath)
		if err != nil {
			t.Fatalf("stat credential file: %v", err)
		}
		if mode := info.Mode().Perm(); mode != 0o600 {
			t.Fatalf("credential file mode = %o, want 600", mode)
		}
	}

	code, stdout, stderr = runCLI(t, app, "", "auth", "whoami", "-o", "json")
	if code != 0 {
		t.Fatalf("whoami exit = %d\nstderr=%s", code, stderr)
	}
	var snapshot struct {
		Profile string `json:"profile"`
		Account struct {
			Username string `json:"username"`
		} `json:"account"`
	}
	if err := json.Unmarshal([]byte(stdout), &snapshot); err != nil {
		t.Fatalf("whoami json: %v\n%s", err, stdout)
	}
	if snapshot.Profile != "default" || snapshot.Account.Username != "alice" {
		t.Fatalf("whoami snapshot = %#v", snapshot)
	}

	code, _, stderr = runCLI(t, app, "", "auth", "logout")
	if code != 0 {
		t.Fatalf("logout exit = %d\nstderr=%s", code, stderr)
	}
	if _, err := os.Stat(credentialPath); !os.IsNotExist(err) {
		t.Fatalf("credential file should be gone after logout, stat err=%v", err)
	}
}
