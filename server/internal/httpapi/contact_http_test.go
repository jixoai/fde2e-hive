package httpapi_test

import (
	"context"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/contact"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

// TestContactHTTPFlow pins the browser contract end to end:
//
//	POST   /api/contact                          -> 201 {ok,id}
//	GET    /api/admin/contact/submissions        -> {items:[...payload object],total,page,pageSize}
//	PATCH  /api/admin/contact/submissions/{id}   -> {ok:true}
//	GET    /api/admin/contact/subscriptions      -> {items:[{id,email,active,createdAt}]}
//	POST   /api/admin/contact/subscriptions      -> 201 item
//	DELETE /api/admin/contact/subscriptions/{id} -> {ok:true}
//	GET    /api/admin/contact/export             -> 18-column CSV with BOM
func TestContactHTTPFlow(t *testing.T) {
	pool := requireDatabase(t)
	logger := slog.New(slog.NewTextHandler(io.Discard, nil))
	// The mail service is only used as an enabled control plane here: submit
	// and admin reads never touch Stalwart (no mailbox is provisioned).
	mailSvc := mail.New(pool, mail.Config{
		Enabled:   true,
		Domain:    "fde2e.com",
		EngineURL: "http://127.0.0.1:1",
	}, nil, logger)
	webmailSvc := webmail.New(pool, mailSvc, logger)
	contactSvc := contact.New(pool, mailSvc, webmailSvc, contact.Config{
		Enabled: true,
		Mailbox: "contact@fde2e.com",
	}, logger)
	env := newTestEnv(t, pool, func(cfg *httpapi.Config) {
		cfg.Mail = mailSvc
		cfg.Webmail = webmailSvc
		cfg.Contact = contactSvc
	})

	suffix := randomSuffix(t)
	company := "ACME flow " + suffix
	subscriber := "ops+" + suffix + "@example.com"
	var submissionID, subscriptionID string
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 15*time.Second)
		defer cancel()
		_, _ = pool.Exec(ctx, `DELETE FROM contact_submissions WHERE company = $1`, company)
		_, _ = pool.Exec(ctx, `DELETE FROM contact_subscriptions WHERE email = $1`, subscriber)
		targets := []string{submissionID, subscriptionID}
		_, _ = pool.Exec(ctx, `DELETE FROM audit_events WHERE target_id = ANY($1::text[])`, targets)
	})

	// Anonymous submit.
	submit := env.do(t, http.MethodPost, "/api/contact",
		`{"company":"`+company+`","industry":"制造业","contact":"flow@example.com","openA":"第一行\n第二行"}`, nil)
	if submit.status != http.StatusCreated {
		t.Fatalf("submit status = %d, body %s", submit.status, submit.body)
	}
	if got := submit.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("submit Cache-Control = %q, want no-store", got)
	}
	submitBody := decode(t, submit.body)
	if submitBody["ok"] != true {
		t.Errorf("submit ok = %v", submitBody["ok"])
	}
	submissionID, _ = submitBody["id"].(string)
	if submissionID == "" {
		t.Fatalf("submit id missing: %s", submit.body)
	}

	// Admin console (admins bypass capability checks).
	adminName := "contactadm" + suffix
	password := "contact flow password 123"
	adminID := seedAccount(t, pool, accountSeed{Username: adminName, Password: password})
	if _, err := pool.Exec(context.Background(),
		`UPDATE accounts SET role = 'admin' WHERE id = $1::uuid`, adminID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	loginOK(t, env, adminName, password)

	listRes := env.do(t, http.MethodGet,
		"/api/admin/contact/submissions?q="+suffix+"&page=1&pageSize=10", "", nil)
	listBody := assertStatus(t, listRes, http.StatusOK)
	if got := listRes.header.Get("Cache-Control"); got != "no-store" {
		t.Errorf("list Cache-Control = %q, want no-store", got)
	}
	items, ok := listBody["items"].([]any)
	if !ok || len(items) != 1 {
		t.Fatalf("list items = %v, want 1: %s", listBody["items"], listRes.body)
	}
	item := items[0].(map[string]any)
	if item["id"] != submissionID || item["company"] != company || item["status"] != "new" {
		t.Errorf("list item = %v", item)
	}
	payload, ok := item["payload"].(map[string]any)
	if !ok {
		t.Fatalf("payload is not an object: %v", item["payload"])
	}
	if payload["openA"] != "第一行\n第二行" {
		t.Errorf("payload.openA = %v", payload["openA"])
	}
	for _, key := range []string{"source", "industry", "contactName", "contact", "createdAt"} {
		if _, ok := item[key]; !ok {
			t.Errorf("list item missing %q: %v", key, item)
		}
	}
	for _, field := range []string{"total", "page", "pageSize"} {
		if _, ok := listBody[field]; !ok {
			t.Errorf("list body missing %s: %s", field, listRes.body)
		}
	}

	// PATCH status returns {ok:true} and the filter sees it.
	patch := env.do(t, http.MethodPatch, "/api/admin/contact/submissions/"+submissionID,
		`{"status":"reached"}`, nil)
	if patch.status != http.StatusOK {
		t.Fatalf("patch status = %d, body %s", patch.status, patch.body)
	}
	if decode(t, patch.body)["ok"] != true {
		t.Errorf("patch body = %s", patch.body)
	}
	reached := assertStatus(t, env.do(t, http.MethodGet,
		"/api/admin/contact/submissions?status=reached&q="+suffix, "", nil), http.StatusOK)
	if got := len(reached["items"].([]any)); got != 1 {
		t.Errorf("reached filter items = %d, want 1", got)
	}

	// Subscriptions: POST returns the item; GET wraps items; DELETE is soft.
	add := env.do(t, http.MethodPost, "/api/admin/contact/subscriptions",
		`{"email":"`+strings.ToUpper(subscriber)+`"}`, nil)
	if add.status != http.StatusCreated {
		t.Fatalf("add subscription status = %d, body %s", add.status, add.body)
	}
	added := decode(t, add.body)
	subscriptionID, _ = added["id"].(string)
	if subscriptionID == "" || added["email"] != subscriber || added["active"] != true {
		t.Fatalf("added subscription = %s, want item with lowercase email", add.body)
	}
	subs := assertStatus(t, env.do(t, http.MethodGet, "/api/admin/contact/subscriptions", "", nil), http.StatusOK)
	found := false
	for _, raw := range subs["items"].([]any) {
		entry := raw.(map[string]any)
		if entry["email"] == subscriber {
			found = true
			if _, hasCreated := entry["createdAt"]; !hasCreated {
				t.Errorf("subscription item missing createdAt: %v", entry)
			}
		}
	}
	if !found {
		t.Errorf("subscribed address missing from list: %v", subs)
	}
	remove := env.do(t, http.MethodDelete, "/api/admin/contact/subscriptions/"+subscriptionID, "", nil)
	if remove.status != http.StatusOK || decode(t, remove.body)["ok"] != true {
		t.Fatalf("remove subscription = %d %s", remove.status, remove.body)
	}
	subs = assertStatus(t, env.do(t, http.MethodGet, "/api/admin/contact/subscriptions", "", nil), http.StatusOK)
	for _, raw := range subs["items"].([]any) {
		entry := raw.(map[string]any)
		if entry["email"] == subscriber && entry["active"] != false {
			t.Errorf("removed subscription still active: %v", entry)
		}
	}

	// CSV export.
	export := env.do(t, http.MethodGet, "/api/admin/contact/export?q="+suffix, "", nil)
	if export.status != http.StatusOK {
		t.Fatalf("export status = %d, body %s", export.status, export.body)
	}
	if ct := export.header.Get("Content-Type"); !strings.HasPrefix(ct, "text/csv") {
		t.Errorf("export Content-Type = %q", ct)
	}
	if !strings.HasPrefix(string(export.body), "\ufeff") {
		t.Error("export missing UTF-8 BOM")
	}
	if !strings.Contains(string(export.body), company) {
		t.Error("export missing the submitted company")
	}
	if lines := strings.Count(string(export.body), "\n"); lines != 3 {
		t.Errorf("export lines = %d, want 3 (header + one row with an embedded newline)", lines)
	}

	// Multi-format export: each format carries its own content type and a dated
	// attachment filename; CSV stays byte-compatible with the legacy contract.
	formats := []struct {
		format        string
		contentType   string
		ext           string
		magic         string
		missingDetail []string
	}{
		{"csv", "text/csv", ".csv", "\ufeff", []string{company}},
		{"xlsx", "application/vnd.openxmlformats-officedocument.spreadsheetml.sheet", ".xlsx", "PK", []string{}},
		{"html", "text/html", ".html", "<!doctype html>", []string{company, "联系线索汇总"}},
		{"pdf", "application/pdf", ".pdf", "%PDF-", []string{}},
		{"png", "image/png", ".png", "\x89PNG\r\n\x1a\n", []string{}},
	}
	for _, tc := range formats {
		res := env.do(t, http.MethodGet, "/api/admin/contact/export?q="+suffix+"&format="+tc.format, "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("export format=%s status = %d, body %s", tc.format, res.status, res.body)
		}
		if got := res.header.Get("Cache-Control"); got != "no-store" {
			t.Errorf("export format=%s Cache-Control = %q, want no-store", tc.format, got)
		}
		if got := res.header.Get("Content-Type"); !strings.HasPrefix(got, tc.contentType) {
			t.Errorf("export format=%s Content-Type = %q, want prefix %q", tc.format, got, tc.contentType)
		}
		disposition := res.header.Get("Content-Disposition")
		if !strings.Contains(disposition, "attachment") || !strings.Contains(disposition, tc.ext) || !strings.Contains(disposition, "fde2e-leads-") {
			t.Errorf("export format=%s Content-Disposition = %q", tc.format, disposition)
		}
		if !strings.HasPrefix(string(res.body), tc.magic) {
			t.Errorf("export format=%s body magic mismatch: %q", tc.format, string(res.body[:min(len(res.body), 8)]))
		}
		for _, want := range tc.missingDetail {
			if !strings.Contains(string(res.body), want) {
				t.Errorf("export format=%s body missing %q", tc.format, want)
			}
		}
	}

	// Invalid format is a 400 E_VALIDATION error envelope, never a file.
	bad := env.do(t, http.MethodGet, "/api/admin/contact/export?format=docx", "", nil)
	if bad.status != http.StatusBadRequest {
		t.Fatalf("invalid format status = %d, want 400 (body %s)", bad.status, bad.body)
	}
	assertErrorCode(t, decode(t, bad.body), "E_VALIDATION")
}
