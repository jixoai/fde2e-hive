package cmd

import (
	"net/http"
	"testing"
)

func TestOAuthConsentsList(t *testing.T) {
	app, log := newCallLogApp(t, func(_ int, call httpCall) (int, string) {
		if call.Method != http.MethodGet || call.Path != "/api/oauth/consents" {
			t.Fatalf("unexpected request %s %s", call.Method, call.Path)
		}
		return http.StatusOK, `{"items":[{"clientId":"echo-web","clientName":"Echo Web","scopes":["openid","profile","email"],"grantedAt":"2026-12-03T03:38:52Z","updatedAt":"2026-12-03T03:38:52Z"}]}`
	})
	code, stdout, stderr := runCLI(t, app, "", "oauth", "consents", "list")
	if code != 0 {
		t.Fatalf("exit = %d\nstderr=%s", code, stderr)
	}
	mustContain(t, stdout, "echo-web", "consent client id")
	mustContain(t, stdout, "Echo Web", "consent client name")
	mustContain(t, stdout, "openid profile email", "consent scopes")
	if calls := len(log.snapshot()); calls != 1 {
		t.Fatalf("calls = %d, want 1", calls)
	}
}
