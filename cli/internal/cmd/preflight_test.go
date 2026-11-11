package cmd

import (
	"net/http"
	"path/filepath"
	"testing"
)

// A one-time secret destination that cannot be written must fail before the
// create/rotate call: otherwise the server-side resource exists but its
// plaintext is already lost.

func TestEndpointsConfigOutPreflight(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("a bad --config-out must not create an endpoint")
		return http.StatusCreated, `{}`
	})
	missing := filepath.Join(t.TempDir(), "missing-dir", "frpc.toml")
	code, _, stderr := runCLI(t, app, "", "endpoints", "create", "--mode", "tunnel",
		"--label", "tunnel-alice", "--config-out", missing, "--yes")
	if code != 2 {
		t.Fatalf("create exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "凭据输出目录不可用", "preflight")

	code, _, stderr = runCLI(t, app, "", "endpoints", "rotate-token", endpointIDFixture,
		"--config-out", missing, "--yes")
	if code != 2 {
		t.Fatalf("rotate exit = %d, want 2\nstderr=%s", code, stderr)
	}
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}

func TestTokensTokenOutPreflight(t *testing.T) {
	app, log := newCallLogApp(t, func(int, httpCall) (int, string) {
		t.Error("a bad --token-out must not create a token")
		return http.StatusOK, `{}`
	})
	missing := filepath.Join(t.TempDir(), "missing-dir", "token.txt")
	code, _, stderr := runCLI(t, app, "", "tokens", "create", "--name", "ci", "--token-out", missing)
	if code != 2 {
		t.Fatalf("exit = %d, want 2\nstderr=%s", code, stderr)
	}
	mustContain(t, stderr, "凭据输出目录不可用", "preflight")
	if log.count() != 0 {
		t.Fatalf("requests = %d", log.count())
	}
}
