package httpapi

import (
	"encoding/json"
	"net/http"
	"strings"
	"testing"
)

// TestWebmailTokenScopeRules pins the per-operation scope table. Every
// registered Webmail route (except the browser-only SSE stream) must resolve to
// exactly one of the three self-service mail scopes; an unknown route must fail
// closed so a new endpoint cannot silently become token-accessible.
func TestWebmailTokenScopeRules(t *testing.T) {
	cases := []struct {
		method string
		path   string
		want   string
		known  bool
	}{
		{http.MethodGet, "/api/mail/webmail/session", mailScopeRead, true},
		{http.MethodGet, "/api/mail/webmail/mailboxes", mailScopeRead, true},
		{http.MethodPost, "/api/mail/webmail/mailboxes", mailScopeWrite, true},
		{http.MethodPatch, "/api/mail/webmail/mailboxes/a1", mailScopeWrite, true},
		{http.MethodDelete, "/api/mail/webmail/mailboxes/a1", mailScopeWrite, true},
		{http.MethodPost, "/api/mail/webmail/emails/e1/mailboxes", mailScopeWrite, true},
		{http.MethodGet, "/api/mail/webmail/emails", mailScopeRead, true},
		{http.MethodGet, "/api/mail/webmail/emails/e1", mailScopeRead, true},
		{http.MethodPost, "/api/mail/webmail/emails/e1/keywords", mailScopeWrite, true},
		{http.MethodPost, "/api/mail/webmail/emails/e1/move", mailScopeWrite, true},
		{http.MethodPost, "/api/mail/webmail/send", mailScopeSend, true},
		{http.MethodPost, "/api/mail/webmail/drafts", mailScopeWrite, true},
		{http.MethodDelete, "/api/mail/webmail/drafts/d1", mailScopeWrite, true},
		{http.MethodGet, "/api/mail/webmail/contacts", mailScopeRead, true},
		{http.MethodPost, "/api/mail/webmail/contacts", mailScopeWrite, true},
		{http.MethodDelete, "/api/mail/webmail/contacts/c1", mailScopeWrite, true},
		{http.MethodPost, "/api/mail/webmail/attachments", mailScopeWrite, true},
		{http.MethodGet, "/api/mail/webmail/attachments", mailScopeRead, true},
		{http.MethodGet, "/api/mail/webmail/images", mailScopeRead, true},
		{http.MethodGet, "/api/mail/webmail/identities", mailScopeRead, true},
		{http.MethodGet, "/api/mail/webmail/recipients", mailScopeRead, true},
		{http.MethodPatch, "/api/mail/webmail/identities/i1", mailScopeWrite, true},
		// SSE is browser-only: a token gets no stream equivalent.
		{http.MethodGet, "/api/mail/webmail/events", "", true},
		// Unknown route: fail closed.
		{http.MethodPost, "/api/mail/webmail/export", "", false},
		{http.MethodGet, "/api/mail/webmail/nope/deeper", "", false},
		// Wrong method on a known path is unknown, not inheriting another verb.
		{http.MethodDelete, "/api/mail/webmail/send", "", false},
	}
	for _, tc := range cases {
		scope, known := webmailTokenScope(tc.method, tc.path)
		if known != tc.known || scope != tc.want {
			t.Errorf("webmailTokenScope(%s %s) = (%q, %v), want (%q, %v)",
				tc.method, tc.path, scope, known, tc.want, tc.known)
		}
	}
}

// TestWebmailScopeRuleCoverage keeps the rule table in step with the huma
// registrations: every Webmail operation registered for the OpenAPI document
// must have a scope decision.
func TestWebmailScopeRuleCoverage(t *testing.T) {
	doc, err := OpenAPIDocument()
	if err != nil {
		t.Fatalf("OpenAPIDocument: %v", err)
	}
	var decoded struct {
		Paths map[string]map[string]map[string]any `json:"paths"`
	}
	if err := json.Unmarshal(doc, &decoded); err != nil {
		t.Fatalf("decode OpenAPI: %v", err)
	}
	checked := 0
	for path, item := range decoded.Paths {
		if !strings.HasPrefix(path, "/api/mail/webmail/") {
			continue
		}
		for method, op := range item {
			if op == nil {
				continue
			}
			checked++
			if _, known := webmailTokenScope(strings.ToUpper(method), path); !known {
				t.Errorf("%s %s has no token scope decision; add it to webmailScopeRules", strings.ToUpper(method), path)
			}
		}
	}
	if checked == 0 {
		t.Fatal("no Webmail operations found in the OpenAPI document")
	}
}
