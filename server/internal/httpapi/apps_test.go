package httpapi_test

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
)

// App integration BFF contract tests: a fake Bugsink / Skills upstream behind
// the real handler, the real Postgres capability/audit tables, and no network
// egress. Covers capability gates, normalisation, error mapping, audit
// redaction and streamed downloads (hive-app-integrations B2/B3/S2/V1).

const (
	fakeBugsinkToken   = "bugsink-service-token-not-for-logs"
	fakeBFFUser        = "hive-bff"
	fakeBFFPass        = "bff-secret-pass"
	fakeSkillsAdmin    = "skills-admin"
	fakeSkillsAdminPwd = "skills-admin-pass"

	issueUUID1 = "11111111-1111-1111-1111-111111111111"
	issueUUID2 = "22222222-2222-2222-2222-222222222222"
)

type capturedCall struct {
	method string
	path   string
	query  string
	auth   string
	body   []byte
}

type fakeBugsink struct {
	*httptest.Server
	mu     sync.Mutex
	calls  []capturedCall
	server *httptest.Server
}

func newFakeBugsink(t *testing.T) *fakeBugsink {
	t.Helper()
	fake := &fakeBugsink{}
	fake.server = httptest.NewServer(http.HandlerFunc(fake.handle))
	fake.Server = fake.server
	t.Cleanup(fake.server.Close)
	return fake
}

func (f *fakeBugsink) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	f.mu.Lock()
	f.calls = append(f.calls, capturedCall{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization"), body: body})
	f.mu.Unlock()

	if r.Header.Get("Authorization") != "Bearer "+fakeBugsinkToken {
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte(`{"detail":"Authentication credentials were not provided."}`))
		return
	}

	switch {
	case r.URL.Path == "/api/canonical/0/projects/" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"next": nil, "previous": nil,
			"results": []any{map[string]any{
				"id": 1, "slug": "omni-web", "name": "omni-web", "visibility": "team_members",
				"digested_event_count": 36, "stored_event_count": 36,
				"dsn": "https://public@bugsink.example/1",
			}},
		})
	case r.URL.Path == "/api/canonical/0/projects/1/" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"id": 1, "slug": "omni-web", "name": "omni-web", "visibility": "team_members",
			"digested_event_count": 36, "stored_event_count": 36,
			"dsn": "https://public@bugsink.example/1",
		})
	case r.URL.Path == "/api/canonical/0/issues/" && r.Method == http.MethodGet:
		switch r.URL.Query().Get("q") {
		case "ratelimit":
			w.Header().Set("Retry-After", "9")
			w.WriteHeader(http.StatusTooManyRequests)
			return
		case "forbidden":
			w.WriteHeader(http.StatusForbidden)
			return
		case "unavailable":
			w.WriteHeader(http.StatusBadGateway)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"next": nil, "previous": nil,
			"results": []any{fakeIssue(issueUUID1, "OMNI-WEB-8", 16), fakeIssue(issueUUID2, "OMNI-WEB-9", 3)},
		})
	case r.URL.Path == "/api/canonical/0/issues/OMNI-WEB-8/" && r.Method == http.MethodGet:
		// Simulate a deployment that does not resolve friendly ids directly so
		// the BFF's bounded list fallback is exercised.
		w.WriteHeader(http.StatusNotFound)
	case r.URL.Path == "/api/canonical/0/issues/"+issueUUID1+"/" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, fakeIssue(issueUUID1, "OMNI-WEB-8", 16))
	case r.URL.Path == "/api/canonical/0/issues/"+issueUUID2+"/" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, fakeIssue(issueUUID2, "OMNI-WEB-9", 3))
	case strings.HasPrefix(r.URL.Path, "/api/canonical/0/issues/") && strings.HasSuffix(r.URL.Path, "/tags/"):
		writeJSON(w, http.StatusOK, map[string]any{
			"next": nil, "previous": nil,
			"results": []any{
				map[string]any{"id": 1, "key": "environment", "value": "production", "count": 14},
				map[string]any{"id": 2, "key": "release", "value": "0.1.0", "count": 16},
			},
		})
	case r.URL.Path == "/api/canonical/0/events/" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"next": nil, "previous": nil,
			"results": []any{map[string]any{
				"id": "evt-1", "event_id": "sdk-evt-1", "issue": issueUUID1, "project": 1,
				"grouping": 8, "timestamp": "2026-11-11T12:34:49Z",
				"ingested_at": "2026-11-11T12:34:50Z", "digested_at": "2026-11-11T12:34:51Z",
				"digest_order": 16,
			}},
		})
	case r.URL.Path == "/api/canonical/0/events/evt-1/" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"id": "evt-1", "event_id": "sdk-evt-1", "issue": issueUUID1, "project": 1,
			"grouping": 8, "timestamp": "2026-11-11T12:34:49Z",
			"ingested_at": "2026-11-11T12:34:50Z", "digested_at": "2026-11-11T12:34:51Z",
			"digest_order":  16,
			"stacktrace_md": "## TypeError\nat navMemory.ts:30",
			"data": map[string]any{
				"remote_addr": "203.0.113.9",
				"request":     map[string]any{"url": "https://app.example/dashboard?session=secret"},
				"tags":        []any{map[string]any{"key": "environment", "value": "production"}},
				"exception":   map[string]any{"values": []any{map[string]any{"type": "TypeError"}}},
			},
		})
	case r.URL.Path == "/api/canonical/0/issue-history/" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"next": nil, "previous": nil,
			"results": []any{map[string]any{
				"id": 8, "issue": issueUUID1, "project": 1, "triggering_event": "evt-1",
				"user": nil, "user_display_name": nil, "timestamp": "2026-11-11T12:40:00Z",
				"kind": "manual_annotation", "comment": "[Hive/operator] looking",
				"metadata": map[string]any{},
			}},
		})
	case r.URL.Path == "/api/canonical/0/issue-comments/" && r.Method == http.MethodPost:
		writeJSON(w, http.StatusCreated, map[string]any{"id": 9, "issue": issueUUID1})
	case strings.HasPrefix(r.URL.Path, "/api/canonical/0/issues/") && r.Method == http.MethodPost:
		// resolve / resolve-next / resolve-latest / mute / mute-for / mute-until / unmute
		writeJSON(w, http.StatusOK, map[string]any{"ok": true})
	default:
		w.WriteHeader(http.StatusNotFound)
		_, _ = w.Write([]byte(`{"detail":"Unimplemented API endpoint"}`))
	}
}

func (f *fakeBugsink) lastCall(pathSuffix string) (capturedCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if strings.HasSuffix(f.calls[i].path, pathSuffix) {
			return f.calls[i], true
		}
	}
	return capturedCall{}, false
}

func fakeIssue(uuid, friendly string, count int) map[string]any {
	return map[string]any{
		"id": uuid, "friendly_id": friendly, "project": 1, "digest_order": count,
		"first_seen": "2026-11-02T08:55:27Z", "last_seen": "2026-11-11T12:34:49Z",
		"digested_event_count": count, "stored_event_count": count,
		"calculated_type": "TypeError", "calculated_value": "Failed to fetch dynamically imported module",
		"transaction": "route-loader", "is_resolved": false, "is_resolved_unconditionally": false,
		"is_resolved_by_next_release": false, "is_muted": false, "unmute_after": nil,
		"fixed_at": []any{}, "events_at": []any{"0.1.0", ""},
	}
}

type fakeSkills struct {
	*httptest.Server
	mu    sync.Mutex
	calls []capturedCall
}

func newFakeSkills(t *testing.T) *fakeSkills {
	t.Helper()
	fake := &fakeSkills{}
	server := httptest.NewServer(http.HandlerFunc(fake.handle))
	fake.Server = server
	t.Cleanup(server.Close)
	return fake
}

func (f *fakeSkills) handle(w http.ResponseWriter, r *http.Request) {
	body, _ := io.ReadAll(io.LimitReader(r.Body, 1<<20))
	f.mu.Lock()
	f.calls = append(f.calls, capturedCall{method: r.Method, path: r.URL.Path, query: r.URL.RawQuery, auth: r.Header.Get("Authorization"), body: body})
	f.mu.Unlock()

	switch {
	case r.URL.Path == "/api/skills" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"items": []any{fakeSkillCard()}, "total": 1, "page": 1, "page_size": 20,
		})
	case r.URL.Path == "/api/skills/a/b" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, fakeSkillCard())
	case r.URL.Path == "/api/skills/a/b/content" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"name": "a/b", "version": "1.0.0", "content": "# A/B\n\nUse me.", "content_hash": strings.Repeat("a", 64),
		})
	case r.URL.Path == "/api/skills/a/b/files" && r.Method == http.MethodGet:
		if r.Header.Get("Authorization") != basicAuthHeader(fakeBFFUser, fakeBFFPass) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"entries": []any{
				map[string]any{"path": "SKILL.md", "type": "file", "size": 12},
				map[string]any{"path": "references", "type": "directory", "size": 0},
				map[string]any{"path": "references/notes.md", "type": "file", "size": 5},
			},
		})
	case r.URL.Path == "/api/skills/a/b/download" && r.Method == http.MethodGet:
		if r.Header.Get("Authorization") != basicAuthHeader(fakeBFFUser, fakeBFFPass) {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		w.Header().Set("Content-Type", "application/gzip")
		w.Header().Set("Content-Disposition", `attachment; filename="a_b.tar.gz"`)
		_, _ = w.Write([]byte("fake-tar-gz-bytes"))
	case r.URL.Path == "/api/node-info" && r.Method == http.MethodGet:
		writeJSON(w, http.StatusOK, map[string]any{
			"ok": true, "service": "skills-platform-node", "origin_peer": "skills.fde2e.com",
			"public_key": "-----BEGIN PUBLIC KEY-----", "key_fingerprint": "SHA256:abc", "algorithm": "ed25519",
			"ts": "2026-11-11T00:00:00Z",
		})
	case r.URL.Path == "/admin/api/session" && r.Method == http.MethodPost:
		var payload struct {
			User string `json:"user"`
			Pass string `json:"pass"`
		}
		_ = json.Unmarshal(body, &payload)
		if payload.User != fakeSkillsAdmin || payload.Pass != fakeSkillsAdminPwd {
			w.WriteHeader(http.StatusUnauthorized)
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"token": "admin-session-token", "expires_at": time.Now().Add(time.Hour).UTC().Format(time.RFC3339), "ttl_hours": 12,
		})
	case strings.HasPrefix(r.URL.Path, "/admin/api/"):
		if r.Header.Get("Authorization") != "Bearer admin-session-token" {
			w.WriteHeader(http.StatusForbidden)
			return
		}
		switch {
		case r.URL.Path == "/admin/api/skills":
			card := fakeSkillCard()
			card["state"] = "scanned"
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{card}})
		case r.URL.Path == "/admin/api/feedback":
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{map[string]any{
				"id": 1, "status": "new", "kind": "bug", "message": "broken", "contact": nil,
				"skill_name": "a/b", "created_at": "2026-11-11T00:00:00Z",
			}}})
		case r.URL.Path == "/admin/api/ledger/miss":
			writeJSON(w, http.StatusOK, map[string]any{"window_days": 7, "items": []any{
				map[string]any{"domain": "example.com", "count": 4, "last_at": "2026-11-11T00:00:00Z"},
			}})
		case r.URL.Path == "/admin/api/ledger":
			items := []any{
				map[string]any{"id": 2, "ts": "2026-11-11T01:00:00Z", "event_type": "download", "skill_id": "a/b", "domain": nil, "content_hash": strings.Repeat("a", 64), "peer_key": "peerhash", "source": "webui", "count": nil, "detail": map[string]any{}},
				map[string]any{"id": 1, "ts": "2026-11-11T00:00:00Z", "event_type": "miss_signal", "skill_id": nil, "domain": "example.com", "content_hash": nil, "peer_key": nil, "source": nil, "count": 4, "detail": map[string]any{}},
			}
			if r.URL.Query().Get("type") != "" {
				items = items[:1]
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": items, "total": len(items), "page": 1, "page_size": 20})
		case r.URL.Path == "/admin/api/peers":
			writeJSON(w, http.StatusOK, map[string]any{"items": []any{map[string]any{
				"peer_key": "peer.example.com", "policy_configured": true, "last_seen_at": "2026-11-11T00:00:00Z",
			}}})
		default:
			w.WriteHeader(http.StatusNotFound)
		}
	default:
		w.WriteHeader(http.StatusNotFound)
	}
}

func (f *fakeSkills) lastCall(pathSuffix string) (capturedCall, bool) {
	f.mu.Lock()
	defer f.mu.Unlock()
	for i := len(f.calls) - 1; i >= 0; i-- {
		if strings.HasSuffix(f.calls[i].path, pathSuffix) {
			return f.calls[i], true
		}
	}
	return capturedCall{}, false
}

func fakeSkillCard() map[string]any {
	return map[string]any{
		"name": "a/b", "version": "1.0.0", "description": "does a thing",
		"delivery_class": "t1-push",
		"tags":           map[string]any{"domains": []any{"example.com"}, "app_ids": []any{}, "intents": []any{}},
		"license":        "MIT", "lineage": map[string]any{"origin_peer": "skills.fde2e.com"},
		"content_hash": strings.Repeat("a", 64),
		"exec":         map[string]any{"has_scripts": false, "scanned": map[string]any{"status": "pass"}},
		"state":        "published", "updated_at": "2026-11-11T00:00:00Z",
	}
}

func writeJSON(w http.ResponseWriter, status int, payload any) {
	w.Header().Set("Content-Type", "application/json")
	w.WriteHeader(status)
	_ = json.NewEncoder(w).Encode(payload)
}

func basicAuthHeader(user, pass string) string {
	return "Basic " + base64.StdEncoding.EncodeToString([]byte(user+":"+pass))
}

// ---------------------------------------------------------------------------
// test suite
// ---------------------------------------------------------------------------

func TestAppsBFFContract(t *testing.T) {
	pool := requireDatabase(t)
	bugsink := newFakeBugsink(t)
	skills := newFakeSkills(t)

	t.Setenv("HIVE_ENV", "test")
	t.Setenv("BUGSINK_URL", bugsink.URL)
	t.Setenv("BUGSINK_TOKEN", fakeBugsinkToken)
	t.Setenv("SKILLS_PUBLIC_URL", skills.URL)
	t.Setenv("SKILLS_ADMIN_URL", skills.URL)
	t.Setenv("SKILLS_BFF_USER", fakeBFFUser)
	t.Setenv("SKILLS_BFF_PASS", fakeBFFPass)
	t.Setenv("SKILLS_ADMIN_USER", fakeSkillsAdmin)
	t.Setenv("SKILLS_ADMIN_PASS", fakeSkillsAdminPwd)

	env := newTestEnv(t, pool, nil)
	suffix := randomSuffix(t)
	userPassword := "app bff user password 123"
	userID := seedAccount(t, pool, accountSeed{Username: "u" + suffix, Password: userPassword})
	grantCapability(t, pool, userID, "bugtracker:read", nil)
	grantCapability(t, pool, userID, "skills:read", nil)

	adminPassword := "app bff admin password 123"
	adminID := seedAdminAccount(t, pool, "adm"+suffix, adminPassword)
	for _, slug := range []string{"bugtracker:read", "bugtracker:triage", "bugtracker:manage", "skills:read", "skills:manage"} {
		grantCapability(t, pool, adminID, slug, nil)
	}

	t.Run("projects omit dsn and token", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		res := env.do(t, http.MethodGet, "/api/apps/bugsink/projects", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		body := string(res.body)
		if strings.Contains(body, "public@bugsink.example") || strings.Contains(body, fakeBugsinkToken) {
			t.Fatalf("projects leaked a credential: %s", body)
		}
		if got := res.header.Get("Cache-Control"); got != "private, max-age=3" {
			t.Fatalf("cache-control = %q", got)
		}
		payload := decode(t, res.body)
		items := payload["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["slug"] != "omni-web" {
			t.Fatalf("items = %v", items)
		}
	})

	t.Run("issues normalise and respect pageSize", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		res := env.do(t, http.MethodGet, "/api/apps/bugsink/issues?project=1&status=open&pageSize=1", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := decode(t, res.body)
		items := payload["items"].([]any)
		if len(items) != 1 {
			t.Fatalf("items = %v, want 1 due to pageSize", items)
		}
		issue := items[0].(map[string]any)
		if issue["friendlyId"] != "OMNI-WEB-8" || issue["type"] != "TypeError" {
			t.Fatalf("issue = %v", issue)
		}
		if issue["digestedEventCount"].(float64) != 16 {
			t.Fatalf("digestedEventCount = %v", issue["digestedEventCount"])
		}
		if payload["hasMore"] != true {
			t.Fatalf("hasMore = %v, want true (two upstream results, one returned)", payload["hasMore"])
		}
	})

	t.Run("issue detail resolves friendly id via bounded list scan", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		res := env.do(t, http.MethodGet, "/api/apps/bugsink/issues/OMNI-WEB-8", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := decode(t, res.body)
		issue := payload["issue"].(map[string]any)
		if issue["id"] != issueUUID1 || issue["friendlyId"] != "OMNI-WEB-8" {
			t.Fatalf("issue = %v", issue)
		}
		if tags := payload["tags"].([]any); len(tags) != 2 {
			t.Fatalf("tags = %v", tags)
		}
		if !strings.Contains(payload["stacktraceMd"].(string), "TypeError") {
			t.Fatalf("stacktraceMd = %v", payload["stacktraceMd"])
		}
	})

	t.Run("event detail redacts pii", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		res := env.do(t, http.MethodGet, "/api/apps/bugsink/events/evt-1", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := decode(t, res.body)
		data := payload["data"].(map[string]any)
		if data["remote_addr"] != "[redacted]" {
			t.Fatalf("remote_addr = %v, want redacted", data["remote_addr"])
		}
		request := data["request"].(map[string]any)
		if strings.Contains(request["url"].(string), "session=secret") {
			t.Fatalf("request.url still has a query string: %v", request["url"])
		}
	})

	t.Run("setup requires admin and manage capability", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		res := env.do(t, http.MethodGet, "/api/apps/bugsink/setup/1", "", nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("non-admin status = %d, want 403", res.status)
		}

		loginOK(t, env, "adm"+suffix, adminPassword)
		res = env.do(t, http.MethodGet, "/api/apps/bugsink/setup/1", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("admin status = %d, body %s", res.status, res.body)
		}
		payload := decode(t, res.body)
		if payload["slug"] != "omni-web" || !strings.Contains(payload["dsn"].(string), "bugsink.example") {
			t.Fatalf("setup = %v", payload)
		}
	})

	t.Run("comment is prefixed and audited without the body", func(t *testing.T) {
		loginOK(t, env, "adm"+suffix, adminPassword)
		res := env.do(t, http.MethodPost, "/api/apps/bugsink/issues/OMNI-WEB-8/comments",
			`{"comment":"investigating now"}`, nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		call, ok := bugsink.lastCall("/issue-comments/")
		if !ok {
			t.Fatal("upstream did not receive issue-comments")
		}
		var payload map[string]any
		if err := json.Unmarshal(call.body, &payload); err != nil {
			t.Fatalf("decode comment body: %v", err)
		}
		if payload["issue"] != issueUUID1 {
			t.Fatalf("comment issue = %v, want upstream uuid", payload["issue"])
		}
		if !strings.HasPrefix(payload["comment"].(string), "[Hive/adm"+suffix+"] ") {
			t.Fatalf("comment = %v, want Hive prefix", payload["comment"])
		}
		waitForAudit(t, pool, adminID, "bugtracker.issue.comment", 1)
		var meta string
		if err := pool.QueryRow(context.Background(),
			`SELECT meta::text FROM audit_events WHERE account_id=$1::uuid AND event_type='bugtracker.issue.comment' ORDER BY id DESC LIMIT 1`,
			adminID).Scan(&meta); err != nil {
			t.Fatalf("read audit meta: %v", err)
		}
		if strings.Contains(meta, "investigating now") {
			t.Fatalf("audit meta leaked the comment body: %s", meta)
		}
		if !strings.Contains(meta, "\"length\"") || !strings.Contains(meta, "\"sha256\"") {
			t.Fatalf("audit meta missing length/sha256: %s", meta)
		}
	})

	t.Run("resolve and mute actions are audited", func(t *testing.T) {
		loginOK(t, env, "adm"+suffix, adminPassword)
		res := env.do(t, http.MethodPost, "/api/apps/bugsink/issues/OMNI-WEB-8/actions/resolve", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("resolve status = %d, body %s", res.status, res.body)
		}
		if _, ok := bugsink.lastCall("/resolve/"); !ok {
			t.Fatal("upstream did not receive resolve")
		}
		waitForAudit(t, pool, adminID, "bugtracker.issue.resolve", 1)

		res = env.do(t, http.MethodPost, "/api/apps/bugsink/issues/OMNI-WEB-8/actions/mute-for",
			`{"periodName":"day","nrOfPeriods":3}`, nil)
		if res.status != http.StatusOK {
			t.Fatalf("mute-for status = %d, body %s", res.status, res.body)
		}
		call, ok := bugsink.lastCall("/mute-for/")
		if !ok {
			t.Fatal("upstream did not receive mute-for")
		}
		var body map[string]any
		_ = json.Unmarshal(call.body, &body)
		if body["period_name"] != "day" || body["nr_of_periods"].(float64) != 3 {
			t.Fatalf("mute-for body = %v", body)
		}
		waitForAudit(t, pool, adminID, "bugtracker.issue.mute", 1)
	})

	t.Run("batch returns per-item results and one audit", func(t *testing.T) {
		loginOK(t, env, "adm"+suffix, adminPassword)
		before := countRows(t, pool,
			`SELECT count(*) FROM audit_events WHERE account_id=$1::uuid AND event_type='bugtracker.issue.batch'`, adminID)
		res := env.do(t, http.MethodPost, "/api/apps/bugsink/issues/batch",
			`{"items":[{"issueId":"OMNI-WEB-8","action":"resolve"},{"issueId":"NOPE-404","action":"mute"}]}`, nil)
		if res.status != http.StatusOK {
			t.Fatalf("status = %d, body %s", res.status, res.body)
		}
		payload := decode(t, res.body)
		if payload["okCount"].(float64) != 1 || payload["failedCount"].(float64) != 1 {
			t.Fatalf("batch counts = %v", payload)
		}
		items := payload["items"].([]any)
		if items[0].(map[string]any)["ok"] != true || items[1].(map[string]any)["ok"] != false {
			t.Fatalf("batch items = %v", items)
		}
		waitForAudit(t, pool, adminID, "bugtracker.issue.batch", before+1)

		res = env.do(t, http.MethodPost, "/api/apps/bugsink/issues/batch",
			`{"items":[]}`, nil)
		if res.status != http.StatusBadRequest {
			t.Fatalf("empty batch status = %d, want 400", res.status)
		}
	})

	t.Run("capability gate rejects missing grant", func(t *testing.T) {
		noCapPassword := "no cap password 123"
		noCapID := seedAccount(t, pool, accountSeed{Username: "n" + suffix, Password: noCapPassword})
		_ = noCapID
		loginOK(t, env, "n"+suffix, noCapPassword)
		res := env.do(t, http.MethodGet, "/api/apps/bugsink/projects", "", nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("status = %d, want 403", res.status)
		}
		code := decode(t, res.body)["code"]
		if code != "E_FORBIDDEN" {
			t.Fatalf("code = %v", code)
		}
	})

	t.Run("upstream error mapping", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		cases := []struct {
			query  string
			status int
			code   string
			header string
		}{
			{"ratelimit", http.StatusTooManyRequests, "E_RATE_LIMITED", "9"},
			{"forbidden", http.StatusForbidden, "E_APP_UPSTREAM_DENIED", ""},
			{"unavailable", http.StatusServiceUnavailable, "E_APP_UNAVAILABLE", ""},
		}
		for _, tc := range cases {
			res := env.do(t, http.MethodGet, "/api/apps/bugsink/issues?q="+tc.query, "", nil)
			if res.status != tc.status {
				t.Fatalf("%s: status = %d, want %d (body %s)", tc.query, res.status, tc.status, res.body)
			}
			if got := decode(t, res.body)["code"]; got != tc.code {
				t.Fatalf("%s: code = %v, want %s", tc.query, got, tc.code)
			}
			if tc.header != "" && res.header.Get("Retry-After") != tc.header {
				t.Fatalf("%s: Retry-After = %q, want %q", tc.query, res.header.Get("Retry-After"), tc.header)
			}
		}
	})

	t.Run("skills catalog detail content and downloads", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		res := env.do(t, http.MethodGet, "/api/apps/skills/catalog?q=a&tag=example.com&page=1&page_size=20", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("catalog status = %d, body %s", res.status, res.body)
		}
		payload := decode(t, res.body)
		items := payload["items"].([]any)
		if len(items) != 1 || items[0].(map[string]any)["name"] != "a/b" {
			t.Fatalf("catalog items = %v", items)
		}
		call, ok := skills.lastCall("/api/skills")
		if !ok || !strings.Contains(call.query, "domain=example.com") {
			t.Fatalf("upstream catalog query = %q, want domain tag mapping", call.query)
		}

		// Raw multi-segment name (the console's natural form).
		res = env.do(t, http.MethodGet, "/api/apps/skills/skills/a/b", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("detail status = %d, body %s", res.status, res.body)
		}
		if decode(t, res.body)["contentHash"] != strings.Repeat("a", 64) {
			t.Fatalf("detail = %s", res.body)
		}

		// Encoded single-segment form must behave identically.
		res = env.do(t, http.MethodGet, "/api/apps/skills/skills/a%2Fb", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("encoded detail status = %d, body %s", res.status, res.body)
		}

		res = env.do(t, http.MethodGet, "/api/apps/skills/skills/a/b/content", "", nil)
		if res.status != http.StatusOK || !strings.Contains(string(res.body), "Use me.") {
			t.Fatalf("content status = %d, body %s", res.status, res.body)
		}

		res = env.do(t, http.MethodGet, "/api/apps/skills/skills/a/b/files", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("files status = %d, body %s", res.status, res.body)
		}
		entries := decode(t, res.body)["entries"].([]any)
		if len(entries) != 3 {
			t.Fatalf("entries = %v", entries)
		}

		res = env.do(t, http.MethodGet, "/api/apps/skills/skills/a/b/download", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("download status = %d, body %s", res.status, res.body)
		}
		if string(res.body) != "fake-tar-gz-bytes" {
			t.Fatalf("download body = %q", res.body)
		}
		if got := res.header.Get("Content-Disposition"); got != `attachment; filename="a_b.tar.gz"` {
			t.Fatalf("content-disposition = %q", got)
		}
		waitForAudit(t, pool, userID, "skills.download", 1)
		var meta string
		if err := pool.QueryRow(context.Background(),
			`SELECT meta::text FROM audit_events WHERE account_id=$1::uuid AND event_type='skills.download' ORDER BY id DESC LIMIT 1`,
			userID).Scan(&meta); err != nil {
			t.Fatalf("read download audit: %v", err)
		}
		if !strings.Contains(meta, "\"name\": \"a/b\"") || !strings.Contains(meta, "\"size\": 17") {
			t.Fatalf("download audit meta = %s", meta)
		}
	})

	t.Run("skills governance reads require admin plus manage", func(t *testing.T) {
		loginOK(t, env, "u"+suffix, userPassword)
		res := env.do(t, http.MethodGet, "/api/apps/skills/inbox", "", nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("non-admin inbox status = %d, want 403", res.status)
		}

		loginOK(t, env, "adm"+suffix, adminPassword)
		res = env.do(t, http.MethodGet, "/api/apps/skills/inbox", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("inbox status = %d, body %s", res.status, res.body)
		}
		payload := decode(t, res.body)
		if len(payload["pendingPublish"].([]any)) != 1 || len(payload["feedback"].([]any)) != 1 || len(payload["miss"].([]any)) != 1 {
			t.Fatalf("inbox = %v", payload)
		}
		waitForAudit(t, pool, adminID, "skills.inbox.view", 1)

		res = env.do(t, http.MethodGet, "/api/apps/skills/activity?skill=a/b", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("activity status = %d, body %s", res.status, res.body)
		}
		activity := decode(t, res.body)
		if activity["filtered"] != true || len(activity["items"].([]any)) != 1 {
			t.Fatalf("activity = %v", activity)
		}
		item := activity["items"].([]any)[0].(map[string]any)
		if item["actor"] != "system" {
			t.Fatalf("actor = %v, want system", item["actor"])
		}

		res = env.do(t, http.MethodGet, "/api/apps/skills/network", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("network status = %d, body %s", res.status, res.body)
		}
		network := decode(t, res.body)
		if network["node"].(map[string]any)["keyFingerprint"] != "SHA256:abc" {
			t.Fatalf("network = %v", network)
		}
		if len(network["peers"].([]any)) != 1 {
			t.Fatalf("peers = %v", network["peers"])
		}
	})

	t.Run("admin credential failure maps to upstream denied", func(t *testing.T) {
		t.Setenv("SKILLS_ADMIN_PASS", "definitely-wrong")
		deniedEnv := newTestEnv(t, pool, nil)
		loginOK(t, deniedEnv, "adm"+suffix, adminPassword)
		res := deniedEnv.do(t, http.MethodGet, "/api/apps/skills/inbox", "", nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body %s)", res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_APP_UPSTREAM_DENIED" {
			t.Fatalf("code = %v", code)
		}
	})

	t.Run("missing skills bff credentials returns not configured", func(t *testing.T) {
		t.Setenv("SKILLS_BFF_PASS", "")
		unconfigured := newTestEnv(t, pool, nil)
		loginOK(t, unconfigured, "u"+suffix, userPassword)
		res := unconfigured.do(t, http.MethodGet, "/api/apps/skills/skills/a/b/files", "", nil)
		if res.status != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503 (body %s)", res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_APP_NOT_CONFIGURED" {
			t.Fatalf("code = %v", code)
		}
	})

	t.Run("bad bff credentials map to upstream denied", func(t *testing.T) {
		t.Setenv("SKILLS_BFF_PASS", "wrong-bff-pass")
		deniedEnv := newTestEnv(t, pool, nil)
		loginOK(t, deniedEnv, "u"+suffix, userPassword)
		res := deniedEnv.do(t, http.MethodGet, "/api/apps/skills/skills/a/b/files", "", nil)
		if res.status != http.StatusForbidden {
			t.Fatalf("status = %d, want 403 (body %s)", res.status, res.body)
		}
		if code := decode(t, res.body)["code"]; code != "E_APP_UPSTREAM_DENIED" {
			t.Fatalf("code = %v", code)
		}
	})

	t.Run("missing configuration returns app not configured", func(t *testing.T) {
		t.Setenv("BUGSINK_URL", "")
		unconfigured := newTestEnv(t, pool, nil)
		loginOK(t, unconfigured, "u"+suffix, userPassword)
		res := unconfigured.do(t, http.MethodGet, "/api/apps/bugsink/projects", "", nil)
		if res.status != http.StatusServiceUnavailable {
			t.Fatalf("status = %d, want 503", res.status)
		}
		if code := decode(t, res.body)["code"]; code != "E_APP_NOT_CONFIGURED" {
			t.Fatalf("code = %v", code)
		}
	})
}

func waitForAudit(t *testing.T, pool *pgxpool.Pool, accountID, eventType string, want int) {
	t.Helper()
	deadline := time.Now().Add(3 * time.Second)
	var got int
	for time.Now().Before(deadline) {
		if err := pool.QueryRow(context.Background(),
			`SELECT count(*) FROM audit_events WHERE account_id=$1::uuid AND event_type=$2`,
			accountID, eventType).Scan(&got); err != nil {
			t.Fatalf("count audit: %v", err)
		}
		if got >= want {
			return
		}
		time.Sleep(20 * time.Millisecond)
	}
	t.Fatalf("audit %s count = %d, want at least %d", eventType, got, want)
}
