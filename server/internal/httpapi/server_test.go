package httpapi

import (
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

func newTestServer() *Server {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// The liveness route never touches the pool, so nil is safe here.
	return New(Config{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second, Version: "test"}, nil, logger)
}

func TestHealthz(t *testing.T) {
	srv := newTestServer()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/healthz", nil)
	srv.srv.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusOK {
		t.Fatalf("status = %d, want 200 (body %q)", rec.Code, rec.Body.String())
	}
	if got := strings.TrimSpace(rec.Body.String()); got != `{"ok":true}` {
		t.Errorf("body = %q, want {\"ok\":true}", got)
	}
}

func TestUnknownPathIs404(t *testing.T) {
	srv := newTestServer()
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodGet, "/api/nope", nil)
	srv.srv.Handler.ServeHTTP(rec, req)

	if rec.Code != http.StatusNotFound {
		t.Errorf("status = %d, want 404", rec.Code)
	}
}

func TestIsUnsafeAPIPath(t *testing.T) {
	// path is the decoded URL path, rawPath is the raw one (empty when Go can
	// represent the path without escaping).
	cases := []struct {
		name    string
		path    string
		rawPath string
		unsafe  bool
	}{
		{"normal api path", "/api/me/attributes/trade_password", "", false},
		{"root not api", "/oauth/token", "", false},
		{"encoded slash raw", "/api/me/attributes/../orgs", "/api/me/attributes/..%2forgs", true},
		{"encoded backslash", "/api/me/attributes/\\orgs", "/api/me/attributes/..%5corgs", true},
		{"dot-dot decoded", "/api/me/attributes/../orgs", "", true},
		{"encoded dot segment", "/api/me/attributes/../orgs", "/api/me/attributes/%2e%2e/orgs", true},
		{"double encoded dot", "/api/me/attributes/%2e%2e/orgs", "", true},
		{"skills encoded slash exception", "/api/apps/skills/skills/a/b", "/api/apps/skills/skills/a%2Fb", false},
		{"skills dot segment still rejected", "/api/apps/skills/skills/../orgs", "/api/apps/skills/skills/..%2forgs", true},
		{"skills encoded dot inside name", "/api/apps/skills/skills/a/../b", "/api/apps/skills/skills/a%2F..%2Fb", true},
		{"encoded slash outside skills", "/api/me/org/../x", "/api/me/org/%2F/x", true},
		{"double encoded slash-dot", "/api/me/attributes/..%2forgs", "/api/me/attributes/..%252forgs", true},
		{"mixed encoded dot", "/api/me/attributes/../orgs", "/api/me/attributes/.%2e/orgs", true},
	}
	for _, tc := range cases {
		if got := isUnsafeAPIPath(tc.path, tc.rawPath); got != tc.unsafe {
			t.Errorf("%s: isUnsafeAPIPath(%q, %q) = %v, want %v", tc.name, tc.path, tc.rawPath, got, tc.unsafe)
		}
	}
}
