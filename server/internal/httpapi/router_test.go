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

func TestMatchPattern(t *testing.T) {
	cases := []struct {
		pattern string
		path    string
		want    bool
	}{
		{"/api/overview", "/api/overview", true},
		{"/api/overview", "/api/overviews", false},
		{"/api/tunnels/{id}", "/api/tunnels/e_123", true},
		{"/api/tunnels/{id}", "/api/tunnels", false},
		{"/api/tunnels/{id}", "/api/tunnels/a/b", false},
		{"/api/accounts/{id}/capabilities/{capability}", "/api/accounts/a1/capabilities/console.audit.read", true},
	}
	for _, tc := range cases {
		if got := matchPattern(tc.pattern, tc.path); got != tc.want {
			t.Errorf("matchPattern(%q, %q) = %v, want %v", tc.pattern, tc.path, got, tc.want)
		}
	}
}

// A registered protected operation must reject an anonymous caller, while an
// unregistered /api path stays a 404 (not a 401).
func TestSessionPolicy(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewHandler(Config{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second, Version: "test"}, nil, logger)

	cases := []struct {
		path string
		want int
	}{
		{"/api/overview", http.StatusUnauthorized},
		// A path that is genuinely not registered must stay a 404 even now that
		// later slices contribute /api/tunnels and TURN.
		{"/api/not-a-registered-route", http.StatusNotFound},
		{"/api/auth/me", http.StatusUnauthorized},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(http.MethodGet, tc.path, nil)
		handler.ServeHTTP(rec, req)
		if rec.Code != tc.want {
			t.Errorf("%s status = %d, want %d (body %s)", tc.path, rec.Code, tc.want, rec.Body.String())
		}
	}
}

// The machine-credential header contract: Authorization wins when present and
// a non-Bearer Authorization never falls back to x-api-key.
func TestReadTokenCredential(t *testing.T) {
	cases := []struct {
		name   string
		header http.Header
		want   string
		ok     bool
	}{
		{"bearer", http.Header{"Authorization": {"Bearer hive_abc"}}, "hive_abc", true},
		{"bearer lower", http.Header{"Authorization": {"bearer   hive_abc"}}, "hive_abc", true},
		{"api key", http.Header{"X-Api-Key": {" hive_key "}}, "hive_key", true},
		{"authorization wins", http.Header{"Authorization": {"Bearer hive_a"}, "X-Api-Key": {"hive_b"}}, "hive_a", true},
		{"basic does not fall back", http.Header{"Authorization": {"Basic abc"}, "X-Api-Key": {"hive_b"}}, "", false},
		{"empty", http.Header{}, "", false},
	}
	for _, tc := range cases {
		got, ok := readTokenCredential(tc.header)
		if got != tc.want || ok != tc.ok {
			t.Errorf("%s: readTokenCredential = (%q, %v), want (%q, %v)", tc.name, got, ok, tc.want, tc.ok)
		}
	}
}

// The CSRF origin guard only inspects state-changing methods, accepts same-Host
// requests, and rejects explicit cross-origin values.
func TestOriginGuard(t *testing.T) {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	handler := NewHandler(Config{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
		Version:           "test",
		WebOrigins:        []string{"http://localhost:15434"},
	}, nil, logger)

	cases := []struct {
		name          string
		method        string
		origin        string
		wantForbidden bool
	}{
		{"cross origin post", http.MethodPost, "https://evil.example", true},
		{"allowlisted origin post", http.MethodPost, "http://localhost:15434", false},
		{"same host post", http.MethodPost, "http://hive.test", false},
		{"same host wrong scheme", http.MethodPost, "https://hive.test", true},
		{"cross origin get", http.MethodGet, "https://evil.example", false},
		{"no origin post", http.MethodPost, "", false},
	}
	for _, tc := range cases {
		rec := httptest.NewRecorder()
		req := httptest.NewRequest(tc.method, "http://hive.test/api/auth/login", strings.NewReader("{}"))
		if tc.origin != "" {
			req.Header.Set("Origin", tc.origin)
		}
		handler.ServeHTTP(rec, req)
		// A passing request reaches the nil-pool login handler, so only the
		// origin verdict is asserted here (not the handler's status).
		if gotForbidden := rec.Code == http.StatusForbidden; gotForbidden != tc.wantForbidden {
			t.Errorf("%s: status = %d (forbidden=%v), want forbidden=%v", tc.name, rec.Code, gotForbidden, tc.wantForbidden)
		}
	}

	// Behind the trusted TLS-terminating proxy the API sees plain HTTP; the
	// forwarded proto must make https same-host origins pass.
	trusted := NewHandler(Config{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
		Version:           "test",
		WebOrigins:        []string{"https://hive.fde2e.com"},
		TrustProxy:        true,
	}, nil, logger)
	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, "http://hive.test/api/auth/login", strings.NewReader("{}"))
	req.Header.Set("Origin", "https://hive.test")
	req.Header.Set("X-Forwarded-Proto", "https")
	trusted.ServeHTTP(rec, req)
	if rec.Code == http.StatusForbidden {
		t.Errorf("trusted https proxy origin was rejected: %s", rec.Body.String())
	}
}

func TestPublicAndOptionalPathsAreNotProtected(t *testing.T) {
	if !publicAPIPaths["/api/auth/login"] {
		t.Fatal("login must stay public")
	}
	if !optionalSessionPaths["/api/auth/logout"] {
		t.Fatal("logout must resolve the session optionally, not require it")
	}

	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	_ = NewHandler(Config{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second, Version: "test"}, nil, logger)
}
