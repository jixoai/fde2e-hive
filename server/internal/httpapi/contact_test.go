package httpapi

import (
	"encoding/json"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

func newContactTestHandler() http.Handler {
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// Contact/auth handlers reject before touching the pool, so nil is safe.
	return NewHandler(Config{
		Addr:              "127.0.0.1:0",
		ReadHeaderTimeout: time.Second,
		Version:           "test",
	}, nil, logger)
}

func contactRequest(t *testing.T, handler http.Handler, method, path, body string) *httptest.ResponseRecorder {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req := httptest.NewRequest(method, path, reader)
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	return rec
}

func errorCode(t *testing.T, rec *httptest.ResponseRecorder) string {
	t.Helper()
	var body struct {
		Code string `json:"code"`
	}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("decode error body %q: %v", rec.Body.String(), err)
	}
	return body.Code
}

func TestContactSubmitValidation(t *testing.T) {
	handler := newContactTestHandler()
	cases := []struct {
		name       string
		body       string
		wantStatus int
		wantCode   string
	}{
		{
			name:       "empty form",
			body:       `{}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "E_VALIDATION",
		},
		{
			name:       "personal incomplete",
			body:       `{"industry":"个人联系","company":"小明","contact":"wx: xm"}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "E_CONTACT_INCOMPLETE_PERSONAL",
		},
		{
			name:       "personal via openB",
			body:       `{"openB":"page=contact-personal;t=1","company":"小明","openA":"你好"}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "E_CONTACT_INCOMPLETE_PERSONAL",
		},
		{
			name:       "company too long",
			body:       `{"company":"` + strings.Repeat("x", 201) + `"}`,
			wantStatus: http.StatusUnprocessableEntity,
			wantCode:   "E_VALIDATION",
		},
		{
			name:       "valid but service disabled",
			body:       `{"company":"ACME","contact":"a@b.com","openA":"hi"}`,
			wantStatus: http.StatusServiceUnavailable,
			wantCode:   "E_UNAVAILABLE",
		},
	}
	for _, tc := range cases {
		rec := contactRequest(t, handler, http.MethodPost, "/api/contact", tc.body)
		if rec.Code != tc.wantStatus {
			t.Errorf("%s: status = %d, want %d (body %s)", tc.name, rec.Code, tc.wantStatus, rec.Body.String())
		}
		if code := errorCode(t, rec); code != tc.wantCode {
			t.Errorf("%s: code = %q, want %q", tc.name, code, tc.wantCode)
		}
		if got := rec.Header().Get("Cache-Control"); got != "no-store" {
			t.Errorf("%s: Cache-Control = %q, want no-store", tc.name, got)
		}
	}
}

func TestContactSubmitRateLimit(t *testing.T) {
	handler := newContactTestHandler()
	body := `{"company":"ACME","contact":"a@b.com","openA":"hi"}`
	for i := 0; i < contactSubmitBurst; i++ {
		rec := contactRequest(t, handler, http.MethodPost, "/api/contact", body)
		if rec.Code != http.StatusServiceUnavailable {
			t.Fatalf("request %d: status = %d, want 503 before the limit (body %s)", i+1, rec.Code, rec.Body.String())
		}
	}
	rec := contactRequest(t, handler, http.MethodPost, "/api/contact", body)
	if rec.Code != http.StatusTooManyRequests {
		t.Fatalf("request %d: status = %d, want 429", contactSubmitBurst+1, rec.Code)
	}
	if code := errorCode(t, rec); code != "E_RATE_LIMITED" {
		t.Errorf("code = %q, want E_RATE_LIMITED", code)
	}
	if got := rec.Header().Get("Cache-Control"); got != "no-store" {
		t.Errorf("Cache-Control = %q, want no-store", got)
	}
	if got := rec.Header().Get("Retry-After"); got == "" {
		t.Error("429 is missing Retry-After")
	}
}

func TestContactAdminEndpointsRequireSession(t *testing.T) {
	handler := newContactTestHandler()
	const id = "11111111-1111-4111-8111-111111111111"
	cases := []struct {
		method string
		path   string
		body   string
	}{
		{http.MethodGet, "/api/admin/contact/submissions", ""},
		{http.MethodPatch, "/api/admin/contact/submissions/" + id, `{"status":"reached"}`},
		{http.MethodGet, "/api/admin/contact/export", ""},
		{http.MethodGet, "/api/admin/contact/subscriptions", ""},
		{http.MethodGet, "/api/admin/contact/events", ""},
		{http.MethodPost, "/api/admin/contact/subscriptions", `{"email":"ops@example.com"}`},
		{http.MethodDelete, "/api/admin/contact/subscriptions/" + id, ""},
	}
	for _, tc := range cases {
		rec := contactRequest(t, handler, tc.method, tc.path, tc.body)
		if rec.Code != http.StatusUnauthorized {
			t.Errorf("%s %s: status = %d, want 401 (body %s)", tc.method, tc.path, rec.Code, rec.Body.String())
		}
		if code := errorCode(t, rec); code != "E_UNAUTHENTICATED" {
			t.Errorf("%s %s: code = %q, want E_UNAUTHENTICATED", tc.method, tc.path, code)
		}
		if strings.Contains(rec.Body.String(), "ACME") {
			t.Errorf("%s %s leaked lead data", tc.method, tc.path)
		}
	}
}

func TestContactAdminInvalidUUIDStillRequiresSession(t *testing.T) {
	// The UUID guard runs after the session gate, so this only proves the
	// ordering: an unauthenticated caller gets 401 before any id validation.
	handler := newContactTestHandler()
	rec := contactRequest(t, handler, http.MethodPatch, "/api/admin/contact/submissions/not-a-uuid", `{"status":"won"}`)
	if rec.Code != http.StatusUnauthorized {
		t.Errorf("status = %d, want 401", rec.Code)
	}
}

func TestCapabilityGranted(t *testing.T) {
	rows := []sqlcgen.ListEffectiveCapabilitiesRow{
		{Slug: "contact:read", GroupKey: "contact"},
		{Slug: "contact:write", GroupKey: "contact", Inherited: true},
	}
	for _, slug := range []string{"contact:read", "contact:write"} {
		if !capabilityGranted(rows, slug) {
			t.Errorf("capabilityGranted(%q) = false, want true", slug)
		}
	}
	for _, slug := range []string{"contact:manage", "domains:read", ""} {
		if capabilityGranted(rows, slug) {
			t.Errorf("capabilityGranted(%q) = true, want false", slug)
		}
	}
	if capabilityGranted(nil, "contact:read") {
		t.Error("nil rows granted a capability")
	}
}

func TestContactPathsArePublished(t *testing.T) {
	raw, err := OpenAPIDocument()
	if err != nil {
		t.Fatalf("OpenAPIDocument: %v", err)
	}
	var extensions struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(raw, &extensions); err != nil {
		t.Fatalf("decode OpenAPI: %v", err)
	}
	want := map[string]string{
		"post /api/contact":                            "contact-submit",
		"get /api/admin/contact/submissions":           "admin-contact-submissions-list",
		"patch /api/admin/contact/submissions/{id}":    "admin-contact-submission-update",
		"get /api/admin/contact/export":                "admin-contact-export",
		"get /api/admin/contact/subscriptions":         "admin-contact-subscriptions-list",
		"get /api/admin/contact/events":                "admin-contact-events",
		"post /api/admin/contact/subscriptions":        "admin-contact-subscription-add",
		"delete /api/admin/contact/subscriptions/{id}": "admin-contact-subscription-remove",
	}
	for key, operationID := range want {
		parts := strings.SplitN(key, " ", 2)
		op, ok := extensions.Paths[parts[1]][parts[0]]
		if !ok {
			t.Errorf("OpenAPI missing %s", key)
			continue
		}
		if op["operationId"] != operationID {
			t.Errorf("%s operationId = %v, want %s", key, op["operationId"], operationID)
		}
	}
	if !publicAPIPaths["/api/contact"] {
		t.Error("/api/contact is not in publicAPIPaths")
	}
}
