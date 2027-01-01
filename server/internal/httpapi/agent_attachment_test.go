package httpapi_test

import (
	"context"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// ---------------------------------------------------------------------------
// helpers
// ---------------------------------------------------------------------------

// doHost sends an authenticated request whose Host header (and optional
// X-Forwarded-Host) is overridden: the httptest URL host is 127.0.0.1, so the
// URL-token host audience tests set req.Host explicitly (Go ignores a
// "Host" entry in req.Header). The jar is keyed by the URL host, so cookies
// still travel with the request as usual.
func (e *testEnv) doHost(t *testing.T, host, method, path, body string, headers map[string]string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build host request: %v", err)
	}
	req.Host = host
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	for k, v := range headers {
		req.Header.Set(k, v)
	}
	if e.urlToken != "" && req.Header.Get("X-Hive-Token") == "" {
		req.Header.Set("X-Hive-Token", e.urlToken)
	}
	resp, err := e.client.Do(req)
	if err != nil {
		t.Fatalf("%s %s (host %s): %v", method, path, host, err)
	}
	defer resp.Body.Close()
	data, err := io.ReadAll(resp.Body)
	if err != nil {
		t.Fatalf("read response: %v", err)
	}
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

// loginAccountsNoJar logs in on a fresh cookie jar and returns the accounts
// cookie value (for setting up a different host's jar state).
func accountsSessionToken(t *testing.T, env *testEnv, username, password string) string {
	t.Helper()
	res := env.login(t, username, password)
	if res.status != http.StatusOK {
		t.Fatalf("login %s status = %d, body %s", username, res.status, res.body)
	}
	token := ""
	for _, c := range env.client.Jar.Cookies(serverURL(t, env)) {
		if c.Name == session.CookieName {
			token = c.Value
		}
	}
	if token == "" {
		t.Fatalf("no session cookie after login %s", username)
	}
	return token
}

// useSessionToken installs a raw hive_session cookie on the env's jar.
func useSessionToken(t *testing.T, env *testEnv, token string) {
	t.Helper()
	u := serverURL(t, env)
	env.client.Jar.SetCookies(u, []*http.Cookie{{Name: session.CookieName, Value: token, Path: "/"}})
}

// useURLToken makes every subsequent do/doHost request from env carry the
// URL token as X-Hive-Token (no cookie/session is created or touched).
func useURLToken(env *testEnv, token string) {
	env.urlToken = token
}

// urlTokenHeaders builds request headers carrying the URL-token credential.
func urlTokenHeaders(token string) map[string]string {
	return map[string]string{"X-Hive-Token": token}
}

// doURLTokenHost sends a request authenticated with X-Hive-Token (URL-token
// identity resolved per request; no DB session or cookie is created).
func (e *testEnv) doURLTokenHost(t *testing.T, host, method, path, body, token string) httpResult {
	t.Helper()
	headers := map[string]string{"X-Hive-Token": token}
	if host != "" {
		return e.doHost(t, host, method, path, body, headers)
	}
	return e.do(t, method, path, body, headers)
}

// validateURLToken calls the anonymous validation endpoint with X-Hive-Token.
func validateURLToken(t *testing.T, env *testEnv, host, token string) httpResult {
	t.Helper()
	return env.doHost(t, host, http.MethodGet, "/api/auth/token/validate", "", urlTokenHeaders(token))
}

func sessionTokenFromSetCookie(t *testing.T, res httpResult) string {
	t.Helper()
	for _, c := range res.header.Values("Set-Cookie") {
		m := setCookieValuePattern.FindStringSubmatch(c)
		if len(m) == 2 {
			return m[1]
		}
	}
	return ""
}

func (e *testEnv) doTokenHost(t *testing.T, host, method, path, body, token string) httpResult {
	t.Helper()
	var reader io.Reader
	if body != "" {
		reader = strings.NewReader(body)
	}
	req, err := http.NewRequest(method, e.server.URL+path, reader)
	if err != nil {
		t.Fatalf("build token host request: %v", err)
	}
	if host != "" {
		req.Host = host
	}
	if body != "" {
		req.Header.Set("Content-Type", "application/json")
	}
	req.Header.Set("Authorization", "Bearer "+token)
	resp, err := (&http.Client{Timeout: 15 * time.Second}).Do(req)
	if err != nil {
		t.Fatalf("%s %s: %v", method, path, err)
	}
	defer resp.Body.Close()
	data, _ := io.ReadAll(resp.Body)
	return httpResult{status: resp.StatusCode, header: resp.Header, body: data}
}

func mustFloat(t *testing.T, body map[string]any, key string) float64 {
	t.Helper()
	v, ok := body[key].(float64)
	if !ok {
		t.Fatalf("field %q is not a number: %v", key, body[key])
	}
	return v
}

func mustBool(t *testing.T, body map[string]any, key string) bool {
	t.Helper()
	v, ok := body[key].(bool)
	if !ok {
		t.Fatalf("field %q is not a bool: %v", key, body[key])
	}
	return v
}

// seedAdminAndAgent seeds an internal human admin and an internal AI employee
// (actor_kind=agent) with password credentials.
func seedAdminAndAgent(t *testing.T, pool *pgxpool.Pool, suffix, password string) (adminID, adminName, agentID, agentName string) {
	t.Helper()
	adminName = "adt" + suffix
	adminID = seedAdminAccount(t, pool, adminName, password)
	agentName = "agt" + suffix
	agentID = seedAccount(t, pool, accountSeed{Username: agentName, Password: password, Realm: "internal", ActorKind: "agent"})
	return adminID, adminName, agentID, agentName
}

// currentAttachmentTokenRaw fetches the plaintext-free token metadata for a
// freshly issued attachment token from the caller's attachment row.
func attachmentIDFromResponse(t *testing.T, body map[string]any) string {
	t.Helper()
	att := objectField(t, body, "attachment")
	return stringField(t, att, "id")
}

func issueTestAttachmentToken(t *testing.T, env *testEnv, attachmentID string, scopes []string) string {
	t.Helper()
	var res httpResult
	if scopes == nil {
		res = env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attachmentID+"/token", "{}", nil)
	} else {
		res = env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attachmentID+"/token",
			mustJSON(t, map[string]any{"scopes": scopes}), nil)
	}
	if res.status != http.StatusCreated {
		t.Fatalf("issue attachment token status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	tok := stringField(t, body, "token")
	if tok == "" {
		t.Fatalf("issue response missing plaintext: %s", res.body)
	}
	return tok
}

// ---------------------------------------------------------------------------
// Attachment CRUD + authorization
// ---------------------------------------------------------------------------

func TestAgentAttachmentCreateAndAuthorization(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "agent attach password 123"
	adminID, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	_ = adminID
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")

	// Create attachment.
	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	createdBody := decode(t, create.body)
	attID := attachmentIDFromResponse(t, createdBody)
	if attID == "" {
		t.Fatalf("create response missing id: %s", create.body)
	}
	att := objectField(t, createdBody, "attachment")
	if got := stringField(t, att, "status"); got != "active" {
		t.Errorf("attachment status = %q, want active", got)
	}
	if got := stringField(t, att, "agentAccountId"); got != agentID {
		t.Errorf("agentAccountId = %q, want %q", got, agentID)
	}
	if got := stringField(t, att, "mentorAccountId"); got != mentorID {
		t.Errorf("mentorAccountId = %q, want %q", got, mentorID)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.create' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("create attachment wrote no agent.attachment.create audit")
	}

	// Duplicate pair -> 409.
	dup := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if dup.status != http.StatusConflict {
		t.Errorf("duplicate attachment status = %d, want 409 (body %s)", dup.status, dup.body)
	}

	// Invalid: human as agent -> 400.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": mentorID, "mentorAccountId": agentID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("human agentAccountId status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Invalid: external as mentor -> 400.
	extName := "ext" + suffix
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: password, Realm: "external"})
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": extID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("external mentor status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Invalid: self attachment -> 400.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": agentID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("self attachment status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Invalid: banned agent -> 400.
	bannedAgentName := "bagt" + suffix
	bannedAgentID := seedAccount(t, pool, accountSeed{Username: bannedAgentName, Password: password, Realm: "internal", ActorKind: "agent", Status: "banned"})
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": bannedAgentID, "mentorAccountId": mentorID}), nil); got.status != http.StatusBadRequest {
		t.Errorf("banned agent status = %d, want 400 (body %s)", got.status, got.body)
	}

	// Non-admin browser session cannot create: 403 + failed audit.
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/users")
	if got := mentorEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": adminID}), nil); got.status != http.StatusForbidden {
		t.Errorf("non-admin create status = %d, want 403 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.create' AND result='failed' AND meta->>'reason'='not_admin'`); n == 0 {
		t.Error("non-admin create wrote no failed audit")
	}

	// External cannot even see the admin attachment surface -> 403.
	extEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, extEnv, extName, password)
	if got := extEnv.do(t, http.MethodGet, "/api/admin/agent-attachments", "", nil); got.status != http.StatusForbidden {
		t.Errorf("external list status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Admin list shows the relation with no plaintext fields.
	list := env.do(t, http.MethodGet, "/api/admin/agent-attachments?agentAccountId="+url.QueryEscape(agentID), "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("admin list status = %d, body %s", list.status, list.body)
	}
	listBody := decode(t, list.body)
	items, _ := listBody["items"].([]any)
	if len(items) != 1 {
		t.Fatalf("admin list items = %d, want 1 (%s)", len(items), list.body)
	}
	if strings.Contains(string(list.body), "token_hash") || strings.Contains(string(list.body), `"token":"`) {
		t.Errorf("admin list leaked token material: %s", list.body)
	}

	// Multi-to-many: another mentor can attach the same agent; a mentor can
	// attach another agent (B -> A and B -> D), never transitive control.
	mentor2Name := "mnt2" + suffix
	mentor2ID := seedAccount(t, pool, accountSeed{Username: mentor2Name, Password: password})
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentor2ID}), nil); got.status != http.StatusCreated {
		t.Errorf("second mentor create status = %d, want 201 (body %s)", got.status, got.body)
	}
	agentDName := "agtd" + suffix
	agentDID := seedAccount(t, pool, accountSeed{Username: agentDName, Password: password, Realm: "internal", ActorKind: "agent"})
	// Mentor (human) attaches agent D: B controls A and D.
	var attBtoD string
	r := mentorEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
	_ = r
	mentorCreate := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentDID, "mentorAccountId": mentor2ID}), nil)
	if mentorCreate.status != http.StatusCreated {
		t.Fatalf("mentor2 -> agentD status = %d (body %s)", mentorCreate.status, mentorCreate.body)
	}
	attBtoD = attachmentIDFromResponse(t, decode(t, mentorCreate.body))
	_ = attBtoD

	// Mentor self list only shows their own attachments (active & unexpired).
	var selfBody map[string]any
	for _, m := range []struct{ name, id string }{{mentorName, mentorID}, {mentor2Name, mentor2ID}} {
		mEnv := newTestEnv(t, pool, nil)
		loginAccountsSession(t, mEnv, m.name, password)
		exchangeHiveSession(t, mEnv, "/")
		res := mEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
		if res.status != http.StatusOK {
			t.Fatalf("mentor %s self list status = %d, body %s", m.name, res.status, res.body)
		}
		body := decode(t, res.body)
		items, _ := body["items"].([]any)
		if len(items) == 0 {
			t.Fatalf("mentor %s self list empty", m.name)
		}
		for _, raw := range items {
			item := raw.(map[string]any)
			if stringField(t, item, "mentorAccountId") != m.id {
				t.Errorf("mentor %s sees attachment of other mentor: %s", m.name, res.body)
			}
		}
		selfBody = body
	}
	_ = selfBody

	// Non-mentor cannot issue token for another mentor's attachment: 404.
	otherMentorName := "oth" + suffix
	seedAccount(t, pool, accountSeed{Username: otherMentorName, Password: password})
	otherEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, otherEnv, otherMentorName, password)
	exchangeHiveSession(t, otherEnv, "/")
	if got := otherEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("non-mentor issue status = %d, want 404 (body %s)", got.status, got.body)
	}

	// Revoke by admin: revokes attached tokens and audits.
	revoke := env.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID, "", nil)
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke status = %d, body %s", revoke.status, revoke.body)
	}
	if !mustBool(t, decode(t, revoke.body), "revoked") {
		t.Errorf("revoke response = %s", revoke.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.revoke' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("revoke wrote no agent.attachment.revoke audit")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM agent_attachments WHERE id=$1::uuid AND revoked_at IS NOT NULL`, attID); n != 1 {
		t.Error("revoked_at not set")
	}
}

func TestAgentAttachmentTokenLifecycleAndScopes(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "agent token password 123"
	_, adminName, agentID, agentName := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	// Agent holds mail.basic (and default module capabilities from seedAccount).
	grantCapability(t, pool, agentID, "mail.basic", nil)
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")

	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))

	// Scope beyond whitelist -> 400.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"nope:write"}}), nil); got.status != http.StatusBadRequest {
		t.Errorf("unknown scope status = %d, want 400 (body %s)", got.status, got.body)
	}
	// Scope the agent lacks a capability for -> 400 (mail.basic is granted;
	// pick an internal-only capability the agent does not hold: accounts:read).
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"accounts:read"}}), nil); got.status != http.StatusBadRequest {
		t.Errorf("missing capability scope status = %d, want 400 (body %s)", got.status, got.body)
	}

	// Issue with explicit scopes: plaintext once, metadata in list.
	issue := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read", "mail:write"}}), nil)
	if issue.status != http.StatusCreated {
		t.Fatalf("issue status = %d, body %s", issue.status, issue.body)
	}
	if issue.header.Get("Cache-Control") != "no-store" {
		t.Errorf("issue Cache-Control = %q, want no-store", issue.header.Get("Cache-Control"))
	}
	issueBody := decode(t, issue.body)
	plain := stringField(t, issueBody, "token")
	if plain == "" || !strings.HasPrefix(plain, "hive_") {
		t.Fatalf("issued token plaintext = %q", plain)
	}
	att := objectField(t, issueBody, "attachment")
	tokMeta := objectField(t, att, "token")
	tokenID := stringField(t, tokMeta, "id")
	prefix := stringField(t, tokMeta, "prefix")
	if prefix == "" || !strings.HasPrefix(plain, prefix) {
		t.Errorf("token prefix = %q, plain = %q", prefix, plain)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.issue' AND meta->>'attachmentId'=$1 AND meta->>'tokenId'=$2`, attID, tokenID); n == 0 {
		t.Error("issue wrote no agent.attachment.token.issue audit")
	}
	// Audit must never contain the plaintext or hash.
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, plain); n != 0 {
		t.Error("audit leaked attachment token plaintext")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, session.HashToken(plain)); n != 0 {
		t.Error("audit leaked attachment token hash")
	}

	// Second issue (no rotate) -> 409; rotate revokes the old one.
	if got := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusConflict {
		t.Errorf("second issue status = %d, want 409 (body %s)", got.status, got.body)
	}
	rotate := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token/rotate",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate status = %d, body %s", rotate.status, rotate.body)
	}
	rotatedBody := decode(t, rotate.body)
	plain2 := stringField(t, rotatedBody, "token")
	if plain2 == "" || plain2 == plain {
		t.Fatalf("rotated plaintext reuse: %q", plain2)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id=$1::uuid AND revoked_at IS NOT NULL`, tokenID); n != 1 {
		t.Error("rotate did not revoke old token")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.rotate' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("rotate wrote no audit")
	}

	// Attachment tokens never appear in the owner's /api/tokens list nor can
	// they be revoked via /api/tokens/{id}.
	grantCapability(t, pool, agentID, "tokens:read", nil)
	grantCapability(t, pool, agentID, "tokens:write", nil)
	agentEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, agentEnv, agentName, password)
	exchangeHiveSession(t, agentEnv, "/")
	list := agentEnv.do(t, http.MethodGet, "/api/tokens", "", nil)
	if list.status != http.StatusOK {
		t.Fatalf("agent /api/tokens status = %d, body %s", list.status, list.body)
	}
	if strings.Contains(string(list.body), prefix) || strings.Contains(string(list.body), "挂靠令牌") {
		t.Errorf("attachment token leaked into /api/tokens: %s", list.body)
	}
	if got := agentEnv.do(t, http.MethodDelete, "/api/tokens/"+tokenID, "", nil); got.status != http.StatusNotFound {
		t.Errorf("DELETE attachment token via /api/tokens status = %d, want 404 (body %s)", got.status, got.body)
	}

	// Attachment token (Bearer) cannot execute requireAdminConsole ops even
	// for an admin-owned agent account.
	seedPATWithIssuedVia(t, pool, agentID, "hive_pat_attach_admin_"+suffix, "{tokens:read}", "attachment")
	if got := env.doToken(t, http.MethodGet, "/api/admin/invite-registrations", "", "hive_pat_attach_admin_"+suffix); got.status != http.StatusForbidden {
		t.Errorf("attachment token admin console status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Revoke via attachment endpoint: token revoked; revoke again idempotent.
	revokeToken := env.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID+"/token", "", nil)
	if revokeToken.status != http.StatusOK {
		t.Fatalf("revoke token status = %d, body %s", revokeToken.status, revokeToken.body)
	}
	if !mustBool(t, decode(t, revokeToken.body), "revoked") {
		t.Errorf("revoke token response = %s", revokeToken.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.revoke' AND meta->>'attachmentId'=$1`, attID); n == 0 {
		t.Error("revoke token wrote no audit")
	}

	// Mentor self surface: rotate/issue/revoke/revoke attachment in browser.
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")
	mentorIssue := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
	if mentorIssue.status != http.StatusCreated {
		t.Fatalf("mentor issue status = %d, body %s", mentorIssue.status, mentorIssue.body)
	}
	mentorRotate := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token/rotate", "{}", nil)
	if mentorRotate.status != http.StatusOK {
		t.Fatalf("mentor rotate status = %d, body %s", mentorRotate.status, mentorRotate.body)
	}
	mentorRevoke := mentorEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID+"/token", "", nil)
	if mentorRevoke.status != http.StatusOK {
		t.Fatalf("mentor revoke token status = %d, body %s", mentorRevoke.status, mentorRevoke.body)
	}
	mentorRevokeAtt := mentorEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID, "", nil)
	if mentorRevokeAtt.status != http.StatusOK {
		t.Fatalf("mentor revoke attachment status = %d, body %s", mentorRevokeAtt.status, mentorRevokeAtt.body)
	}
	// After revoke the attachment is gone from the mentor's list and token ops 404.
	selfAfter := mentorEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
	if strings.Contains(string(selfAfter.body), attID) {
		t.Errorf("revoked attachment still listed: %s", selfAfter.body)
	}
	if got := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("revoked attachment issue status = %d, want 404", got.status)
	}
}

func TestAgentAttachmentExpiryAndNoTransitivity(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "agent expiry password 123"
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	grantCapability(t, pool, agentID, "mail.basic", nil)
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")

	// Create an attachment that already expired (write via API in the past is
	// rejected; force the expiry with SQL to simulate natural expiry).
	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	plain := issueTestAttachmentToken(t, env, attID, []string{"mail:read"})
	if _, err := pool.Exec(context.Background(), `UPDATE agent_attachments SET expires_at = now() - interval '1 hour' WHERE id = $1::uuid`, attID); err != nil {
		t.Fatalf("force expiry: %v", err)
	}

	// Expired attachment: token issue/rotate 404, list active-only excludes it.
	mentorEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, mentorEnv, mentorName, password)
	exchangeHiveSession(t, mentorEnv, "/")
	if got := mentorEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attID+"/token", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("expired attachment token issue status = %d, want 404", got.status)
	}
	selfList := mentorEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
	if strings.Contains(string(selfList.body), attID) {
		t.Errorf("expired attachment listed as active: %s", selfList.body)
	}

	// URL-token validate with the expired-attachment token is rejected 401.
	loginEnv := newTestEnv(t, pool, nil)
	res := validateURLToken(t, loginEnv, "hive.fde2e.com", plain)
	if res.status != http.StatusUnauthorized {
		t.Errorf("validate with expired attachment status = %d, want 401 (body %s)", res.status, res.body)
	}

	// Admin can still see the expired record (status expired).
	adminList := env.do(t, http.MethodGet, "/api/admin/agent-attachments?agentAccountId="+url.QueryEscape(agentID), "", nil)
	if !strings.Contains(string(adminList.body), `"status":"expired"`) {
		t.Errorf("admin list missing expired status: %s", adminList.body)
	}

	// Natural token expiry while the attachment stays active: the expired
	// token no longer counts as active, so a fresh POST .../token succeeds
	// (201) instead of 409 without needing rotate.
	freshAgentID := seedAccount(t, pool, accountSeed{Username: "agtexp" + suffix, Password: password, Realm: "internal", ActorKind: "agent"})
	freshMentorID := seedAccount(t, pool, accountSeed{Username: "mntexp" + suffix, Password: password})
	createFresh := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": freshAgentID, "mentorAccountId": freshMentorID}), nil)
	if createFresh.status != http.StatusCreated {
		t.Fatalf("fresh attachment create status = %d, body %s", createFresh.status, createFresh.body)
	}
	freshAttID := attachmentIDFromResponse(t, decode(t, createFresh.body))
	firstPlain := issueTestAttachmentToken(t, env, freshAttID, []string{"account:read"})
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() - interval '1 hour' WHERE attachment_id = $1::uuid AND revoked_at IS NULL`, freshAttID); err != nil {
		t.Fatalf("force token expiry: %v", err)
	}
	reissue := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+freshAttID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"account:read"}}), nil)
	if reissue.status != http.StatusCreated {
		t.Errorf("re-issue after natural token expiry status = %d, want 201 (body %s)", reissue.status, reissue.body)
	} else if stringField(t, decode(t, reissue.body), "token") == firstPlain {
		t.Error("re-issued token reused the expired plaintext")
	}

	// No transitivity: construct a real chain. AI employee A is attached to
	// mentor B (an AI employee account); B itself is attached to mentor C
	// (human). C is B's mentor but MUST NOT gain control over A's attachment.
	chainAID := seedAccount(t, pool, accountSeed{Username: "chaina" + suffix, Password: password, Realm: "internal", ActorKind: "agent"})
	chainName := "chainb" + suffix
	chainBID := seedAccount(t, pool, accountSeed{Username: chainName, Password: password, Realm: "internal", ActorKind: "agent"})
	chainCName := "chainc" + suffix
	chainCID := seedAccount(t, pool, accountSeed{Username: chainCName, Password: password})
	// A -> B
	createAToB := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": chainAID, "mentorAccountId": chainBID}), nil)
	if createAToB.status != http.StatusCreated {
		t.Fatalf("A->B create status = %d, body %s", createAToB.status, createAToB.body)
	}
	attAToB := attachmentIDFromResponse(t, decode(t, createAToB.body))
	// B -> C (B is an AI employee so it can be attached to C)
	createBToC := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": chainBID, "mentorAccountId": chainCID}), nil)
	if createBToC.status != http.StatusCreated {
		t.Fatalf("B->C create status = %d, body %s", createBToC.status, createBToC.body)
	}
	// C's self-service list shows only B's attachment (its own direct ward), not A's.
	cEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, cEnv, chainCName, password)
	exchangeHiveSession(t, cEnv, "/")
	cList := cEnv.do(t, http.MethodGet, "/api/agent-attachments", "", nil)
	if strings.Contains(string(cList.body), attAToB) {
		t.Errorf("transitive access: C sees A->B attachment in own list: %s", cList.body)
	}
	if !strings.Contains(string(cList.body), chainBID) {
		t.Errorf("C list missing its direct ward B: %s", cList.body)
	}
	// C cannot issue/revoke/inspect A's attachment (A->B): uniform 404.
	if got := cEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attAToB+"/token", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("transitive C token issue on A->B status = %d, want 404 (body %s)", got.status, got.body)
	}
	if got := cEnv.do(t, http.MethodPost, "/api/agent-attachments/"+attAToB+"/token/rotate", "{}", nil); got.status != http.StatusNotFound {
		t.Errorf("transitive C rotate on A->B status = %d, want 404 (body %s)", got.status, got.body)
	}
	if got := cEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attAToB, "", nil); got.status != http.StatusNotFound {
		t.Errorf("transitive C revoke on A->B status = %d, want 404 (body %s)", got.status, got.body)
	}
	// An arbitrary other mentor cannot touch the expired attachment either.
	mentor2Name := "mnt2" + suffix
	seedAccount(t, pool, accountSeed{Username: mentor2Name, Password: password})
	otherEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, otherEnv, mentor2Name, password)
	exchangeHiveSession(t, otherEnv, "/")
	if got := otherEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID+"/token", "", nil); got.status != http.StatusNotFound {
		t.Errorf("non-mentor token revoke status = %d, want 404", got.status)
	}
	if got := otherEnv.do(t, http.MethodDelete, "/api/agent-attachments/"+attID, "", nil); got.status != http.StatusNotFound {
		t.Errorf("non-mentor attachment revoke status = %d, want 404", got.status)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='agent.attachment.token.revoke' AND meta->>'attachmentId'=$1 AND result='failed'`, attID); n == 0 {
		t.Error("non-mentor revoke wrote no failed audit")
	}
}

// ---------------------------------------------------------------------------
// Token quick-login
// ---------------------------------------------------------------------------

// seedAgentWithAttachment creates an AI employee + mentor + attachment and
// issues a token via the admin API; returns agent account id, attachment id,
// token id, and the plaintext.
func seedAgentWithAttachment(t *testing.T, pool *pgxpool.Pool, suffix, password string, scopes []string, grantMail bool) (agentID, attID, tokenID, plain string, adminEnv *testEnv, mentorName string) {
	t.Helper()
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName = "mnt" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	if grantMail {
		grantCapability(t, pool, agentID, "mail.basic", nil)
	}
	env := newTestEnv(t, pool, nil)
	loginAccountsSession(t, env, adminName, password)
	exchangeHiveSession(t, env, "/users")
	create := env.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("seed agent attachment status = %d, body %s", create.status, create.body)
	}
	attID = attachmentIDFromResponse(t, decode(t, create.body))
	res := env.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": scopes}), nil)
	if res.status != http.StatusCreated {
		t.Fatalf("seed attachment token status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	plain = stringField(t, body, "token")
	att := objectField(t, body, "attachment")
	tokenID = stringField(t, objectField(t, att, "token"), "id")
	return agentID, attID, tokenID, plain, env, mentorName
}

// seedMailboxForAccount creates an active mailbox with mail.basic for account.
func seedMailboxForAccount(t *testing.T, pool *pgxpool.Pool, accountID, address string) {
	t.Helper()
	seedWebmailMailbox(t, pool, accountID, address, "active")
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'mail.basic', 'manual') ON CONFLICT DO NOTHING`, accountID); err != nil {
		t.Fatalf("grant mail.basic: %v", err)
	}
}

func TestURLTokenValidateHiveAndWebmail(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token login password 123"
	agentID, attID, tokenID, plain, adminEnv, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read", "mail:write"}, true)
	address := "ag" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	webEnv := newWebmailEnv(t, pool, fake)
	seedMailboxForAccount(t, pool, agentID, address)

	// Anonymous validate probes (Hive Host): bad token 401 + token.login.fail.
	anonEnv := newTestEnv(t, pool, nil)
	bad := validateURLToken(t, anonEnv, "hive.fde2e.com", "hive_not_a_real_token_1234567890")
	if bad.status != http.StatusUnauthorized {
		t.Fatalf("bogus token status = %d, want 401 (body %s)", bad.status, bad.body)
	}
	if bad.header.Get("Cache-Control") != "no-store" {
		t.Errorf("validate Cache-Control = %q, want no-store", bad.header.Get("Cache-Control"))
	}
	assertErrorCode(t, decode(t, bad.body), "E_INVALID_CREDENTIALS")
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND result='failed'`); n == 0 {
		t.Error("bogus validate wrote no token.login.fail audit")
	}
	if len(bad.header.Values("Set-Cookie")) != 0 {
		t.Errorf("validate emitted Set-Cookie: %v", bad.header.Values("Set-Cookie"))
	}

	// Human account token is rejected too (only internal active agents).
	humanName := "hum" + suffix
	humanID := seedAccount(t, pool, accountSeed{Username: humanName, Password: password})
	seedPAT(t, pool, humanID, "hive_pat_human_"+suffix, "{mail:read}")
	humanRes := validateURLToken(t, anonEnv, "hive.fde2e.com", "hive_pat_human_"+suffix)
	if humanRes.status != http.StatusUnauthorized {
		t.Errorf("human token validate status = %d, want 401 (body %s)", humanRes.status, humanRes.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND meta->>'reason'='token_owner_invalid'`); n == 0 {
		t.Error("human token rejection wrote no token_owner_invalid audit")
	}

	// Hive Host validate succeeds: no cookie, no sessions row, audience=hive.
	sessionsBefore := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id=$1::uuid`, agentID)
	loginEnv := newTestEnv(t, pool, nil)
	ok := validateURLToken(t, loginEnv, "hive.fde2e.com", plain)
	if ok.status != http.StatusOK {
		t.Fatalf("hive validate status = %d, body %s", ok.status, ok.body)
	}
	if ok.header.Get("Cache-Control") != "no-store" {
		t.Errorf("success Cache-Control = %q, want no-store", ok.header.Get("Cache-Control"))
	}
	if len(ok.header.Values("Set-Cookie")) != 0 {
		t.Errorf("validate emitted Set-Cookie: %v", ok.header.Values("Set-Cookie"))
	}
	if sessionsBefore != countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id=$1::uuid`, agentID) {
		t.Error("validate must not insert a sessions row")
	}
	okBody := decode(t, ok.body)
	if got := stringField(t, okBody, "audience"); got != session.AudienceHive {
		t.Errorf("validate audience = %q, want hive", got)
	}
	if !mustBool(t, okBody, "tokenLogin") {
		t.Errorf("validate tokenLogin=false: %s", ok.body)
	}
	if mustBool(t, okBody, "mustChangePassword") {
		t.Errorf("validate mustChangePassword=true: %s", ok.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login' AND meta->>'tokenId'=$1 AND meta->>'audience'='hive' AND meta->>'accountId'=$2`, tokenID, agentID); n == 0 {
		t.Error("hive token validate wrote no token.login audit with tokenId/audience/accountId")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta::text LIKE '%' || $1 || '%'`, plain); n != 0 {
		t.Error("audit leaked token plaintext")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id=$1::uuid AND last_used_at IS NOT NULL`, tokenID); n != 1 {
		t.Error("validate did not touch last_used_at")
	}

	// The URL token authenticates the AI employee on /api/auth/me via X-Hive-Token.
	me := assertStatus(t, loginEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me", "", plain), http.StatusOK)
	if !mustBool(t, me, "tokenLogin") {
		t.Errorf("url-token /api/auth/me tokenLogin = false: %v", me)
	}
	var meAccount map[string]any
	if rawAccount, ok := me["account"].(map[string]any); ok {
		meAccount = rawAccount
	}
	if got, _ := meAccount["username"].(string); got != "agt"+suffix {
		t.Errorf("url-token /api/auth/me username = %q, want agt%s", got, suffix)
	}

	// URL token reads its own mailbox via the Webmail BFF and GET /api/mail/me
	// (scoped mail:read + mail.basic).
	wsession := assertStatus(t, webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/webmail/session", "", plain), http.StatusOK)
	if got := stringField(t, wsession, "address"); got != address {
		t.Errorf("webmail session address = %q, want %q", got, address)
	}
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/webmail/emails?mailbox=inbox&limit=10", "", plain); got.status != http.StatusOK {
		t.Errorf("webmail emails status = %d, want 200 (body %s)", got.status, got.body)
	}
	mailMe := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/me", "", plain)
	if mailMe.status != http.StatusOK {
		t.Fatalf("url-token /api/mail/me status = %d, want 200 (body %s)", mailMe.status, mailMe.body)
	}
	if got := stringField(t, decode(t, mailMe.body), "address"); got != address {
		t.Errorf("/api/mail/me address = %q, want %q", got, address)
	}
	// URL-token identity cannot reset the mailbox password (needs browser login).
	pw := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodPost, "/api/mail/me/password",
		mustJSON(t, map[string]any{"currentPassword": password, "mode": "random"}), plain)
	if pw.status != http.StatusForbidden {
		t.Errorf("url-token mail password reset status = %d, want 403 (body %s)", pw.status, pw.body)
	}
	// Scope cap: mail:read+mail:write has no mail:send -> send denied.
	send := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodPost, "/api/mail/webmail/send",
		`{"to":[{"email":"bob@example.com"}],"subject":"hi","text":"hi"}`, plain)
	if send.status != http.StatusForbidden {
		t.Errorf("url-token send without mail:send status = %d, want 403 (body %s)", send.status, send.body)
	}
	// /api/admin/* stays forbidden for URL-token identities.
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/admin/accounts", "", plain); got.status != http.StatusForbidden {
		t.Errorf("url-token /api/admin/accounts status = %d, want 403 (body %s)", got.status, got.body)
	}
	// URL token on hive host for /api/me/* (accounts-only) -> 403.
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/me/apps", "", plain); got.status != http.StatusForbidden {
		t.Errorf("hive url-token /api/me/apps status = %d, want 403 (body %s)", got.status, got.body)
	}
	// Attachment self mutations refused for URL-token identities (no self-renewal).
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodPost, "/api/agent-attachments/"+attID+"/token/rotate", "{}", plain); got.status != http.StatusForbidden {
		t.Errorf("url-token self rotate status = %d, want 403 (body %s)", got.status, got.body)
	}

	// Accounts Host validate -> audience=accounts; the same token works there.
	acctEnv := newTestEnv(t, pool, nil)
	acctRes := validateURLToken(t, acctEnv, "account.fde2e.com", plain)
	if acctRes.status != http.StatusOK {
		t.Fatalf("accounts validate status = %d, body %s", acctRes.status, acctRes.body)
	}
	if got := stringField(t, decode(t, acctRes.body), "audience"); got != session.AudienceAccounts {
		t.Errorf("account-host validate audience = %q, want accounts", got)
	}
	if got := acctEnv.doURLTokenHost(t, "account.fde2e.com", http.MethodGet, "/api/me/apps", "", plain); got.status != http.StatusOK {
		t.Errorf("accounts url-token /api/me/apps status = %d, want 200 (body %s)", got.status, got.body)
	}
	if got := acctEnv.doURLTokenHost(t, "account.fde2e.com", http.MethodGet, "/api/admin/accounts", "", plain); got.status != http.StatusForbidden {
		t.Errorf("accounts url-token /api/admin status = %d, want 403 (body %s)", got.status, got.body)
	}

	// X-Forwarded-Host from the trusted edge is honoured when TrustProxy is on.
	proxyEnv := newTestEnv(t, pool, func(cfg *httpapi.Config) { cfg.TrustProxy = true })
	proxyRes := proxyEnv.doHost(t, "127.0.0.1:8804", http.MethodGet, "/api/auth/token/validate", "",
		map[string]string{"X-Hive-Token": plain, "X-Forwarded-Host": "account.fde2e.com"})
	if proxyRes.status != http.StatusOK {
		t.Fatalf("X-Forwarded-Host validate status = %d, body %s", proxyRes.status, proxyRes.body)
	}
	if got := stringField(t, decode(t, proxyRes.body), "audience"); got != session.AudienceAccounts {
		t.Errorf("X-Forwarded-Host audience = %q, want accounts", got)
	}

	// Token expiry takes effect on the very next request (no cached session).
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("force token expiry: %v", err)
	}
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me", "", plain); got.status != http.StatusUnauthorized {
		t.Errorf("expired url-token /api/auth/me status = %d, want 401 (body %s)", got.status, got.body)
	}
	// Reactivating the token restores access until the attachment is revoked.
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() + interval '1 hour' WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("re-activate token: %v", err)
	}
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me", "", plain); got.status != http.StatusOK {
		t.Errorf("re-activated url-token /api/auth/me status = %d, want 200 (body %s)", got.status, got.body)
	}
	// Revoking the attachment kills the token identity immediately.
	revoke := adminEnv.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID, "", nil)
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke attachment status = %d, body %s", revoke.status, revoke.body)
	}
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me", "", plain); got.status != http.StatusUnauthorized {
		t.Errorf("revoked attachment url-token /api/auth/me status = %d, want 401 (body %s)", got.status, got.body)
	}
}

func TestURLTokenMustChangeExemptAndNarrowScopes(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token narrow password 123"
	// AI employee still mustChangePassword=true: token login must work and be
	// exempt from the forced password-change gate.
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	if _, err := pool.Exec(context.Background(), `UPDATE accounts SET must_change_password = true WHERE id = $1::uuid`, agentID); err != nil {
		t.Fatalf("set must_change_password: %v", err)
	}
	mentorID := seedAccount(t, pool, accountSeed{Username: "mnt" + suffix, Password: password})
	if _, err := pool.Exec(context.Background(), `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'mail.basic', 'manual') ON CONFLICT DO NOTHING`, agentID); err != nil {
		t.Fatalf("grant mail.basic: %v", err)
	}
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	issue := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
	if issue.status != http.StatusCreated {
		t.Fatalf("issue narrow status = %d, body %s", issue.status, issue.body)
	}
	plain := stringField(t, decode(t, issue.body), "token")

	address := "nw" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	webEnv := newWebmailEnv(t, pool, fake)
	seedMailboxForAccount(t, pool, agentID, address)

	loginEnv := newTestEnv(t, pool, nil)
	res := validateURLToken(t, loginEnv, "hive.fde2e.com", plain)
	if res.status != http.StatusOK {
		t.Fatalf("mustChange url-token validate status = %d, body %s", res.status, res.body)
	}
	body := decode(t, res.body)
	if mustBool(t, body, "mustChangePassword") {
		t.Errorf("url-token validate reported mustChangePassword=true: %s", res.body)
	}
	if !mustBool(t, body, "tokenLogin") {
		t.Errorf("url-token validate tokenLogin=false: %s", res.body)
	}
	me := assertStatus(t, loginEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me", "", plain), http.StatusOK)
	if mustBool(t, me, "mustChangePassword") {
		t.Errorf("url-token /api/auth/me still mustChangePassword=true")
	}
	if !mustBool(t, me, "tokenLogin") {
		t.Errorf("url-token /api/auth/me tokenLogin=false")
	}
	// Exempt from the forced-change gate: a normal protected endpoint works.
	if got := loginEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/webmail/session", "", plain); got.status == http.StatusForbidden {
		t.Errorf("mustChange url-token blocked by forced-change gate: %s", got.body)
	}

	// Narrow scope: mail:read only -> reads pass, drafts (mail:write) and send
	// (mail:send) deny 403.
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/webmail/emails?mailbox=inbox&limit=10", "", plain); got.status != http.StatusOK {
		t.Errorf("narrow read status = %d, want 200 (body %s)", got.status, got.body)
	}
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodPost, "/api/mail/webmail/drafts", `{"subject":"x","text":"x"}`, plain); got.status != http.StatusForbidden {
		t.Errorf("narrow draft status = %d, want 403 (body %s)", got.status, got.body)
	}
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodPost, "/api/mail/webmail/send", `{"to":[{"email":"a@b.c"}],"subject":"x","text":"x"}`, plain); got.status != http.StatusForbidden {
		t.Errorf("narrow send status = %d, want 403 (body %s)", got.status, got.body)
	}
	// URL-token identity cannot impersonate another mailbox.
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/webmail/emails?mailboxId=other", "", plain); got.status == http.StatusOK {
		t.Errorf("url-token mailbox impersonation unexpectedly succeeded")
	}
	if got := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/webmail/emails?accountId=other", "", plain); got.status != http.StatusBadRequest {
		t.Errorf("url-token accountId status = %d, want 400 (body %s)", got.status, got.body)
	}

	// P2 mustChange gate: an attachment-issued machine Bearer token for the
	// must_change AI employee is exempt like its URL-token identity. A
	// webmail-enabled env answers the business endpoint 200 (not 503/403).
	bearerEnv := newWebmailEnv(t, pool, fake)
	if got := bearerEnv.doToken(t, http.MethodGet, "/api/mail/webmail/session", "", plain); got.status == http.StatusOK {
		if body := decode(t, got.body); stringField(t, body, "address") != address {
			t.Errorf("attachment Bearer /api/mail/webmail/session address = %q, want %q", stringField(t, body, "address"), address)
		}
	} else {
		t.Errorf("mustChange attachment Bearer blocked by forced-change gate: status = %d, body %s", got.status, got.body)
	}
	if got := bearerEnv.doToken(t, http.MethodGet, "/api/mail/webmail/emails?mailbox=inbox&limit=10", "", plain); got.status != http.StatusOK {
		t.Errorf("mustChange attachment Bearer emails status = %d, want 200 (body %s)", got.status, got.body)
	}
	// A self-service PAT of the SAME must_change AI employee stays gated.
	agentSelfPAT := "hive_self_service_mc_" + suffix
	seedPAT(t, pool, agentID, agentSelfPAT, "{mail:read}")
	if got := bearerEnv.doToken(t, http.MethodGet, "/api/mail/webmail/session", "", agentSelfPAT); got.status != http.StatusForbidden ||
		stringField(t, decode(t, got.body), "code") != "E_PASSWORD_CHANGE_REQUIRED" {
		t.Errorf("mustChange agent self-service PAT status = %d, want 403 E_PASSWORD_CHANGE_REQUIRED (body %s)", got.status, got.body)
	}
	// A must_change human's ordinary PAT is still gated too.
	humanName := "mch" + suffix
	humanID := seedAccount(t, pool, accountSeed{Username: humanName, Password: password, MustChangePassword: true})
	humanPAT := "hive_human_mc_" + suffix
	seedPAT(t, pool, humanID, humanPAT, "{account:read}")
	if got := bearerEnv.doToken(t, http.MethodGet, "/api/overview", "", humanPAT); got.status != http.StatusForbidden ||
		stringField(t, decode(t, got.body), "code") != "E_PASSWORD_CHANGE_REQUIRED" {
		t.Errorf("mustChange human PAT status = %d, want 403 E_PASSWORD_CHANGE_REQUIRED (body %s)", got.status, got.body)
	}
}

func TestURLTokenRejectionsAndRateLimit(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token reject password 123"
	agentID, _, tokenID, plain, adminEnv, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read"}, true)

	// External account token -> 401 (not internal).
	extName := "tlext" + suffix
	extID := seedAccount(t, pool, accountSeed{Username: extName, Password: password, Realm: "external", ActorKind: "agent"})
	extToken := "hive_pat_text_" + suffix
	seedPAT(t, pool, extID, extToken, "{mail:read}")
	env := newTestEnv(t, pool, nil)
	if got := validateURLToken(t, env, "hive.fde2e.com", extToken); got.status != http.StatusUnauthorized {
		t.Errorf("external agent token status = %d, want 401 (body %s)", got.status, got.body)
	}

	// Banned AI employee -> 401.
	bannedName := "tlb" + suffix
	bannedID := seedAccount(t, pool, accountSeed{Username: bannedName, Password: password, Realm: "internal", ActorKind: "agent", Status: "banned"})
	bannedToken := "hive_pat_tlb_" + suffix
	seedPAT(t, pool, bannedID, bannedToken, "{mail:read}")
	if got := validateURLToken(t, env, "hive.fde2e.com", bannedToken); got.status != http.StatusUnauthorized {
		t.Errorf("banned agent token status = %d, want 401 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND meta->>'reason'='token_banned'`); n == 0 {
		t.Error("banned token rejection wrote no token_banned audit")
	}

	// Revoked token -> 401.
	revokedToken := "hive_pat_tlr_" + suffix
	seedPAT(t, pool, agentID, revokedToken, "{mail:read}")
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET revoked_at = now() WHERE token_hash = $1`, session.HashToken(revokedToken)); err != nil {
		t.Fatalf("revoke seed token: %v", err)
	}
	if got := validateURLToken(t, env, "hive.fde2e.com", revokedToken); got.status != http.StatusUnauthorized {
		t.Errorf("revoked token status = %d, want 401 (body %s)", got.status, got.body)
	}

	// Expired token -> 401.
	expiredToken := "hive_pat_tle_" + suffix
	seedPAT(t, pool, agentID, expiredToken, "{mail:read}")
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET expires_at = now() - interval '1 hour' WHERE token_hash = $1`, session.HashToken(expiredToken)); err != nil {
		t.Fatalf("expire seed token: %v", err)
	}
	if got := validateURLToken(t, env, "hive.fde2e.com", expiredToken); got.status != http.StatusUnauthorized {
		t.Errorf("expired token status = %d, want 401 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND meta->>'reason'='token_expired'`); n == 0 {
		t.Error("expired token rejection wrote no token_expired audit")
	}

	// Malformed token (empty header -> 401 malformed audit, no lookup).
	malformedEnv := newTestEnv(t, pool, nil)
	if got := malformedEnv.doHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/token/validate", "", nil); got.status != http.StatusUnauthorized {
		t.Errorf("missing header validate status = %d, want 401 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND meta->>'reason'='malformed'`); n == 0 {
		t.Error("missing token wrote no malformed audit")
	}
	// Query token must NOT be accepted by the validate endpoint (header only).
	if got := malformedEnv.doHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/token/validate?token="+url.QueryEscape(plain), "", nil); got.status != http.StatusUnauthorized {
		t.Errorf("validate with query token status = %d, want 401 (header only)", got.status)
	}

	// Rotated token: the old plaintext is rejected after rotate.
	rotate := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attachmentIDForToken(t, pool, tokenID)+"/token/rotate", "{}", nil)
	if rotate.status != http.StatusOK {
		t.Fatalf("rotate status = %d, body %s", rotate.status, rotate.body)
	}
	if got := validateURLToken(t, env, "hive.fde2e.com", plain); got.status != http.StatusUnauthorized {
		t.Errorf("rotated old token status = %d, want 401 (body %s)", got.status, got.body)
	}
	// New rotated plaintext works.
	newPlain := stringField(t, decode(t, rotate.body), "token")
	if got := validateURLToken(t, env, "hive.fde2e.com", newPlain); got.status != http.StatusOK {
		t.Errorf("rotated new token status = %d, want 200 (body %s)", got.status, got.body)
	}

	// Rate limit: hammer with bogus tokens -> 429 + Retry-After.
	limitEnv := newTestEnv(t, pool, nil)
	saw429 := false
	for i := 0; i < 60; i++ {
		res := validateURLToken(t, limitEnv, "hive.fde2e.com", "hive_bogus_rate_"+suffix+"_"+strings.Repeat("x", i%5))
		if res.status == http.StatusTooManyRequests {
			saw429 = true
			if res.header.Get("Retry-After") == "" {
				t.Error("429 missing Retry-After header")
			}
			if got := stringField(t, decode(t, res.body), "code"); got != "E_RATE_LIMITED" {
				t.Errorf("429 code = %q, want E_RATE_LIMITED", got)
			}
			break
		}
	}
	if !saw429 {
		t.Error("token validate never rate limited after 60 bad attempts")
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='token.login.fail' AND meta->>'reason'='rate_limited'`); n == 0 {
		t.Error("rate limited validate wrote no rate_limited audit")
	}
}

// attachmentIDForToken resolves the attachment id that owns tokenID.
func attachmentIDForToken(t *testing.T, pool *pgxpool.Pool, tokenID string) string {
	t.Helper()
	var id string
	if err := pool.QueryRow(context.Background(), `SELECT attachment_id::text FROM api_tokens WHERE id = $1::uuid`, tokenID).Scan(&id); err != nil {
		t.Fatalf("load attachment id for token: %v", err)
	}
	return id
}

// P1-1/P1-2 regression: an attachment token bearing tokens:read/tokens:write
// (seeded directly with issued_via=attachment, bypassing scope validation to
// simulate a legacy/over-granted token) must not mint a self_service PAT via
// POST /api/tokens, and its URL-token identity (scope includes tokens:write)
// must not mint or revoke tokens either; a fresh attachment token issued via
// the API never includes tokens:* scopes.
func TestURLTokenCannotAuthorizeCLIOrManageTokens(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token cli password 123"
	agentID, attID, tokenID, plain, adminEnv, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read"}, true)

	// Default-scope issue must omit tokens:read / tokens:write even though the
	// agent holds tokens:* capabilities.
	grantCapability(t, pool, agentID, "tokens:read", nil)
	grantCapability(t, pool, agentID, "tokens:write", nil)
	// Grant tokens:* capabilities to a fresh agent + attachment + explicit
	// tokens:write request must be 400 (forbidden scope for attachment tokens).
	otherAgentID := seedAccount(t, pool, accountSeed{Username: "agtw" + suffix, Password: password, Realm: "internal", ActorKind: "agent"})
	grantCapability(t, pool, otherAgentID, "tokens:read", nil)
	grantCapability(t, pool, otherAgentID, "tokens:write", nil)
	mentorID := seedAccount(t, pool, accountSeed{Username: "mntw" + suffix, Password: password})
	createOther := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": otherAgentID, "mentorAccountId": mentorID}), nil)
	if createOther.status != http.StatusCreated {
		t.Fatalf("other attachment create status = %d, body %s", createOther.status, createOther.body)
	}
	otherAttID := attachmentIDFromResponse(t, decode(t, createOther.body))
	// explicit tokens:write -> 400
	if got := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+otherAttID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"tokens:write"}}), nil); got.status != http.StatusBadRequest {
		t.Errorf("explicit tokens:write attachment token status = %d, want 400 (body %s)", got.status, got.body)
	}
	// default scopes -> 201 and response scopes exclude tokens:*
	defaultIssue := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+otherAttID+"/token", "{}", nil)
	if defaultIssue.status != http.StatusCreated {
		t.Fatalf("default-scope attachment token status = %d, body %s", defaultIssue.status, defaultIssue.body)
	}
	defaultBody := decode(t, defaultIssue.body)
	attObj := objectField(t, defaultBody, "attachment")
	tokObj := objectField(t, attObj, "token")
	scopes, _ := tokObj["scopes"].([]any)
	for _, sc := range scopes {
		if sc == "tokens:read" || sc == "tokens:write" {
			t.Errorf("default attachment scopes included forbidden %v: %s", sc, defaultIssue.body)
		}
	}
	defaultPlain := stringField(t, defaultBody, "token")
	defaultTokenID := stringField(t, tokObj, "id")

	// Over-grant the attachment's live token (tokens:read+tokens:write) to prove
	// the runtime guard: attachment Bearer token and its URL-token identity
	// cannot create a new PAT.
	overToken := plain
	seedAttachmentPAT(t, pool, agentID, attID, overToken, "{tokens:read,tokens:write}")
	bearerEnv := newTestEnv(t, pool, nil)
	beforeCount := countRows(t, pool, "SELECT count(*) FROM api_tokens WHERE account_id=$1::uuid AND issued_via='self_service'", agentID)
	createRes := bearerEnv.doToken(t, http.MethodPost, "/api/tokens", mustJSON(t, map[string]any{"name": "escalate"}), overToken)
	if createRes.status != http.StatusForbidden {
		t.Errorf("attachment Bearer POST /api/tokens status = %d, want 403 (body %s)", createRes.status, createRes.body)
	}
	if createRes.header.Get("Cache-Control") != "no-store" && createRes.status >= 500 {
		t.Errorf("attachment Bearer POST /api/tokens returned 5xx: %s", createRes.body)
	}
	// DELETE /api/tokens/{id} on the caller's OWN attachment token must be 404
	// because the self-service revoke is filtered by attachment_id IS NULL
	// (owner matches, so this exercises the attachment filter rather than an
	// owner mismatch). The attachment token stays active afterwards.
	if got := bearerEnv.doToken(t, http.MethodDelete, "/api/tokens/"+tokenID, "", overToken); got.status != http.StatusNotFound {
		t.Errorf("attachment Bearer DELETE own attachment token via /api/tokens status = %d, want 404 (body %s)", got.status, got.body)
	}
	if got := bearerEnv.doToken(t, http.MethodDelete, "/api/tokens/"+defaultTokenID, "", overToken); got.status != http.StatusNotFound {
		t.Errorf("attachment Bearer DELETE foreign attachment token via /api/tokens status = %d, want 404 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id = $1::text::uuid AND revoked_at IS NULL`, tokenID); n != 1 {
		t.Errorf("own attachment token after DELETE attempt active rows = %d, want 1 (must stay active)", n)
	}

	// Token-login session from an over-granted attachment token (scopes include
	// tokens:write) must still be refused by POST /api/tokens.
	loginEnv := newTestEnv(t, pool, nil)
	useURLToken(loginEnv, overToken)
	if got := loginEnv.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/tokens", mustJSON(t, map[string]any{"name": "escalate"}), nil); got.status != http.StatusForbidden {
		t.Errorf("URL-token identity POST /api/tokens status = %d, want 403 (body %s)", got.status, got.body)
	}
	if got := loginEnv.do(t, http.MethodDelete, "/api/tokens/"+tokenID, "", nil); got.status != http.StatusNotFound {
		t.Errorf("URL-token identity DELETE own attachment token status = %d, want 404 (body %s)", got.status, got.body)
	}
	if got := loginEnv.do(t, http.MethodDelete, "/api/tokens/"+defaultTokenID, "", nil); got.status != http.StatusNotFound {
		t.Errorf("URL-token identity DELETE foreign attachment token status = %d, want 404 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM api_tokens WHERE id = $1::text::uuid AND revoked_at IS NULL`, tokenID); n != 1 {
		t.Errorf("own attachment token after token-login DELETE attempt active rows = %d, want 1", n)
	}
	if n := countRows(t, pool, "SELECT count(*) FROM api_tokens WHERE account_id=$1::uuid AND issued_via='self_service'", agentID); n != beforeCount {
		t.Errorf("self_service tokens created = %d, want %d (escalation guard must block)", n, beforeCount)
	}

	// Malformed body must not bypass the guard: Huma rejects a missing required
	// name with 422 before the handler, and a well-formed body gets the
	// handler's 403; neither path may mint a token.
	if got := loginEnv.do(t, http.MethodPost, "/api/tokens", "{}", nil); got.status != http.StatusForbidden && got.status != http.StatusUnprocessableEntity {
		t.Errorf("empty-name POST /api/tokens status = %d, want 403 or 422; body %s", got.status, got.body)
	}
	if n := countRows(t, pool, "SELECT count(*) FROM api_tokens WHERE account_id=$1::uuid AND issued_via='self_service'", agentID); n != beforeCount {
		t.Errorf("self_service tokens after malformed POST /api/tokens = %d, want %d", n, beforeCount)
	}

	cli := loginEnv.do(t, http.MethodPost, "/api/cli/token",
		mustJSON(t, map[string]any{
			"state":         "st-1234567890",
			"codeChallenge": strings.Repeat("a", 43),
			"method":        "S256",
			"redirectUri":   "http://127.0.0.1:53682/callback",
		}), nil)
	if cli.status != http.StatusForbidden {
		t.Errorf("URL-token identity /api/cli/token issue status = %d, want 403 (body %s)", cli.status, cli.body)
	}
	// GET /api/tokens: the over-granted URL-token identity carries tokens:read,
	// so the list is reachable, but it MUST NOT show attachment tokens (neither
	// the caller's own nor another agent's) and only lists self_service rows.
	listRes := loginEnv.do(t, http.MethodGet, "/api/tokens", "", nil)
	if listRes.status != http.StatusOK {
		t.Fatalf("URL-token identity GET /api/tokens status = %d, body %s", listRes.status, listRes.body)
	}
	listBody := decode(t, listRes.body)
	items := arrayField(t, listBody, "items")
	listTotal := int(numberField(t, listBody, "total"))
	if listTotal != beforeCount {
		t.Errorf("GET /api/tokens total = %d, want %d (self_service only)", listTotal, beforeCount)
	}
	for _, rawItem := range items {
		item, ok := rawItem.(map[string]any)
		if !ok {
			t.Fatalf("token list item is not an object: %v", rawItem)
		}
		if id := stringField(t, item, "id"); id == tokenID || id == defaultTokenID {
			t.Errorf("GET /api/tokens leaked attachment token %s: %s", id, listRes.body)
		}
	}
	for _, forbidden := range []string{tokenID, defaultTokenID, plain, defaultPlain} {
		if strings.Contains(string(listRes.body), forbidden) {
			t.Errorf("GET /api/tokens response contains attachment token material %q: %s", forbidden, listRes.body)
		}
	}
	_ = attID
}

// seedAttachmentPAT upgrades an existing attachment token (identified by its
// plaintext) to over-granted scopes (test-only; bypasses scope validation on
// purpose, simulating a legacy/misconfigured row). The partial unique index
// allows only one unrevoked attachment token per attachment, so the over-granted
// token must be the attachment's live token rather than an extra row.
func seedAttachmentPAT(t *testing.T, pool *pgxpool.Pool, accountID, attachmentID, token, scopes string) {
	t.Helper()
	tag, err := pool.Exec(context.Background(), `
		UPDATE api_tokens SET scopes = $3::text[]
		WHERE token_hash = $2 AND attachment_id = $4::text::uuid AND issued_via = 'attachment' AND account_id = $1::text::uuid`,
		accountID, session.HashToken(token), scopes, attachmentID)
	if err != nil {
		t.Fatalf("seed attachment PAT scopes: %v", err)
	}
	if tag.RowsAffected() != 1 {
		t.Fatalf("seed attachment PAT scopes: rows affected = %d, want 1", tag.RowsAffected())
	}
}

// TestAttachmentTokenRevokeTerminatesTokenAndURLIdentity asserts that after the
// attachment is revoked (admin DELETE), the attachment Bearer token and the
// URL-token identity built from it both return 401 and no new self_service
// PAT can be minted.
func TestAttachmentTokenRevokeTerminatesTokenAndURLIdentity(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "att revoke password 123"
	agentID, attID, _, plain, adminEnv, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read"}, true)
	// Also over-grant the attachment's live token to attempt escalation after revoke.
	overToken := plain
	seedAttachmentPAT(t, pool, agentID, attID, overToken, "{tokens:read,tokens:write}")

	loginEnv := newTestEnv(t, pool, nil)
	useURLToken(loginEnv, plain)
	// Identity alive before revoke.
	if got := loginEnv.doHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me", "", nil); got.status != http.StatusOK {
		t.Fatalf("pre-revoke /api/auth/me status = %d", got.status)
	}

	beforeCount := countRows(t, pool, "SELECT count(*) FROM api_tokens WHERE account_id=$1::uuid AND issued_via='self_service'", agentID)
	revoke := adminEnv.do(t, http.MethodDelete, "/api/admin/agent-attachments/"+attID, "", nil)
	if revoke.status != http.StatusOK {
		t.Fatalf("revoke attachment status = %d, body %s", revoke.status, revoke.body)
	}
	// Session is dead immediately.
	if got := loginEnv.do(t, http.MethodGet, "/api/auth/me", "", nil); got.status != http.StatusUnauthorized {
		t.Errorf("post-revoke URL-token identity /api/auth/me status = %d, want 401 (body %s)", got.status, got.body)
	}
	if got := loginEnv.do(t, http.MethodPost, "/api/tokens", mustJSON(t, map[string]any{"name": "afterrevoke"}), nil); got.status != http.StatusUnauthorized {
		t.Errorf("post-revoke URL-token identity POST /api/tokens status = %d, want 401 (body %s)", got.status, got.body)
	}
	// Original Bearer token is dead.
	bearerEnv := newTestEnv(t, pool, nil)
	if got := bearerEnv.doToken(t, http.MethodGet, "/api/auth/me", "", plain); got.status != http.StatusUnauthorized {
		t.Errorf("post-revoke attachment Bearer /api/auth/me status = %d, want 401 (body %s)", got.status, got.body)
	}
	if got := bearerEnv.doToken(t, http.MethodPost, "/api/tokens", mustJSON(t, map[string]any{"name": "afterrevoke"}), plain); got.status != http.StatusUnauthorized {
		t.Errorf("post-revoke attachment Bearer POST /api/tokens status = %d, want 401 (body %s)", got.status, got.body)
	}
	// Over-granted token was revoked too -> Bearer 401, no PAT created.
	if got := bearerEnv.doToken(t, http.MethodPost, "/api/tokens", mustJSON(t, map[string]any{"name": "afterrevoke2"}), overToken); got.status != http.StatusUnauthorized {
		t.Errorf("post-revoke over-granted Bearer POST /api/tokens status = %d, want 401 (body %s)", got.status, got.body)
	}
	if got := bearerEnv.doToken(t, http.MethodGet, "/api/auth/me", "", overToken); got.status != http.StatusUnauthorized {
		t.Errorf("post-revoke over-granted Bearer /api/auth/me status = %d, want 401 (body %s)", got.status, got.body)
	}
	if n := countRows(t, pool, "SELECT count(*) FROM api_tokens WHERE account_id=$1::uuid AND issued_via='self_service'", agentID); n != beforeCount {
		t.Errorf("self_service tokens after revoke = %d, want %d", n, beforeCount)
	}
}

// TestURLTokenDiveAndModelsDeviceFaceDenied proves that URL-token
// identities (Scoped() = true, OriginTokenID set) are treated as device-bound
// machine credentials on the Dive/Models device face: every deviceId/device
// route without the matching device secret returns 404, and the list without a
// deviceId only exposes shared profiles (device-private copies stay hidden).
// Supplying the matching secret restores access, proving the gate is the
// device credential check rather than a blanket block.
func TestURLTokenDiveAndModelsDeviceFaceDenied(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "token session device password 123"
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	for _, slug := range []string{"dive:read", "dive:write", "models:read", "models:write"} {
		grantCapability(t, pool, agentID, slug, nil)
	}
	mentorID := seedAccount(t, pool, accountSeed{Username: "mntd" + suffix, Password: password})
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("attachment create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	plain := issueTestAttachmentToken(t, adminEnv, attID, []string{"dive:read", "dive:write", "models:read", "models:write"})

	bearerEnv := modelsEnv(t, pool)
	device := "tokdev-" + suffix
	secret := "token-device-secret-" + suffix
	if res := bearerEnv.doToken(t, http.MethodPost, "/api/dive/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"tokdev","platform":"macOS","appVersion":"0.3.0","secretHash":%q}`, device, sha256HexOf(secret)), plain); res.status != http.StatusOK {
		t.Fatalf("register dive device status = %d, body %s", res.status, res.body)
	}
	if res := bearerEnv.doToken(t, http.MethodPost, "/api/models/devices/register",
		fmt.Sprintf(`{"deviceId":%q,"name":"tokdev","platform":"macOS","appVersion":"0.1.0","secretHash":%q}`, device, sha256HexOf(secret)), plain); res.status != http.StatusOK {
		t.Fatalf("register models device status = %d, body %s", res.status, res.body)
	}
	sharedDive := bearerEnv.doToken(t, http.MethodPost, "/api/dive/profiles",
		fmt.Sprintf(`{"name":"shared-dive-%s","config":{"provider":"openai:gpt-6-luna"}}`, suffix), plain)
	if sharedDive.status != http.StatusCreated {
		t.Fatalf("create dive shared profile status = %d, body %s", sharedDive.status, sharedDive.body)
	}
	diveSharedID := stringField(t, objectField(t, decode(t, sharedDive.body), "profile"), "id")
	sharedModels := bearerEnv.doToken(t, http.MethodPost, "/api/models/profiles",
		modelsDocBody("shared-models-"+suffix, "sk-tok-"+suffix, "a6api", "https://api.a6api.com/v1", "deepseek-v4.1-flash"), plain)
	if sharedModels.status != http.StatusCreated {
		t.Fatalf("create models shared profile status = %d, body %s", sharedModels.status, sharedModels.body)
	}
	modelsSharedID := stringField(t, objectField(t, decode(t, sharedModels.body), "profile"), "id")

	// Device-private copies created by the attachment Bearer token with secret.
	diveCopy := doBearerHeaders(t, bearerEnv, http.MethodPost, "/api/dive/profiles/"+diveSharedID+"/copy",
		fmt.Sprintf(`{"deviceId":%q,"name":"dive-private"}`, device), plain, map[string]string{"X-Dive-Device-Secret": secret})
	if diveCopy.status != http.StatusCreated {
		t.Fatalf("dive copy status = %d, body %s", diveCopy.status, diveCopy.body)
	}
	diveCopyID := stringField(t, objectField(t, decode(t, diveCopy.body), "profile"), "id")
	modelsCopy := doBearerHeaders(t, bearerEnv, http.MethodPost, "/api/models/profiles/"+modelsSharedID+"/copy",
		fmt.Sprintf(`{"deviceId":%q,"name":"models-private"}`, device), plain, map[string]string{"X-Model-Device-Secret": secret})
	if modelsCopy.status != http.StatusCreated {
		t.Fatalf("models copy status = %d, body %s", modelsCopy.status, modelsCopy.body)
	}
	modelsCopyID := stringField(t, objectField(t, decode(t, modelsCopy.body), "profile"), "id")

	// URL-token identity built from the attachment token (X-Hive-Token per request).
	loginEnv := modelsEnv(t, pool)
	useURLToken(loginEnv, plain)

	// Without deviceId the list is shared-only (device-private copies hidden).
	diveList := loginEnv.doHost(t, "hive.fde2e.com", http.MethodGet, "/api/dive/profiles", "", nil)
	if diveList.status != http.StatusOK {
		t.Fatalf("token-session dive list status = %d, body %s", diveList.status, diveList.body)
	}
	if !strings.Contains(string(diveList.body), diveSharedID) || strings.Contains(string(diveList.body), diveCopyID) {
		t.Errorf("token-session dive list without deviceId must show only shared profiles: %s", diveList.body)
	}
	modelsList := loginEnv.do(t, http.MethodGet, "/api/models/profiles", "", nil)
	if modelsList.status != http.StatusOK {
		t.Fatalf("token-session models list status = %d, body %s", modelsList.status, modelsList.body)
	}
	if !strings.Contains(string(modelsList.body), modelsSharedID) || strings.Contains(string(modelsList.body), modelsCopyID) {
		t.Errorf("token-session models list without deviceId must show only shared profiles: %s", modelsList.body)
	}

	// Every device-bearing route without the secret is denied (404).
	diveCases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/dive/profiles?deviceId=" + device, ""},
		{http.MethodGet, "/api/dive/profiles/" + diveCopyID + "?deviceId=" + device, ""},
		{http.MethodPut, "/api/dive/profiles/" + diveCopyID + "?deviceId=" + device, `{"name":"hijack"}`},
		{http.MethodDelete, "/api/dive/profiles/" + diveCopyID + "?deviceId=" + device, ""},
		{http.MethodPost, "/api/dive/profiles/" + diveSharedID + "/copy", fmt.Sprintf(`{"deviceId":%q,"name":"hijack"}`, device)},
		{http.MethodPost, "/api/dive/devices/" + device + "/active-profile", fmt.Sprintf(`{"profileId":%q}`, diveSharedID)},
		{http.MethodGet, "/api/dive/devices/" + device + "/sync?wait=0", ""},
		{http.MethodPost, "/api/dive/devices/" + device + "/heartbeat", ""},
		{http.MethodPost, "/api/dive/devices/" + device + "/offline", ""},
	}
	for _, tc := range diveCases {
		if res := loginEnv.do(t, tc.method, tc.path, tc.body, nil); res.status != http.StatusNotFound {
			t.Errorf("token-session dive %s %s without secret status = %d, want 404 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}
	modelsCases := []struct{ method, path, body string }{
		{http.MethodGet, "/api/models/profiles?deviceId=" + device, ""},
		{http.MethodGet, "/api/models/profiles/" + modelsCopyID + "?deviceId=" + device, ""},
		{http.MethodPut, "/api/models/profiles/" + modelsCopyID + "?deviceId=" + device, `{"name":"hijack"}`},
		{http.MethodDelete, "/api/models/profiles/" + modelsCopyID + "?deviceId=" + device, ""},
		{http.MethodPost, "/api/models/profiles/" + modelsSharedID + "/copy", fmt.Sprintf(`{"deviceId":%q,"name":"hijack"}`, device)},
		{http.MethodPost, "/api/models/devices/" + device + "/active-profile", fmt.Sprintf(`{"profileId":%q}`, modelsSharedID)},
		{http.MethodGet, "/api/models/devices/" + device + "/sync?wait=0", ""},
		{http.MethodPost, "/api/models/devices/" + device + "/heartbeat", ""},
		{http.MethodPost, "/api/models/devices/" + device + "/offline", ""},
	}
	for _, tc := range modelsCases {
		if res := loginEnv.do(t, tc.method, tc.path, tc.body, nil); res.status != http.StatusNotFound {
			t.Errorf("token-session models %s %s without secret status = %d, want 404 (body %s)", tc.method, tc.path, res.status, res.body)
		}
	}

	// Supplying the matching secret restores access (not a blanket block).
	if res := loginEnv.do(t, http.MethodGet, "/api/dive/profiles?deviceId="+device, "", map[string]string{"X-Dive-Device-Secret": secret}); res.status != http.StatusOK || !strings.Contains(string(res.body), diveCopyID) {
		t.Errorf("token-session dive list with secret status = %d, want 200 with private copy (body %s)", res.status, res.body)
	}
	if res := loginEnv.do(t, http.MethodGet, "/api/models/profiles?deviceId="+device, "", map[string]string{"X-Model-Device-Secret": secret}); res.status != http.StatusOK || !strings.Contains(string(res.body), modelsCopyID) {
		t.Errorf("token-session models list with secret status = %d, want 200 with private copy (body %s)", res.status, res.body)
	}
}
