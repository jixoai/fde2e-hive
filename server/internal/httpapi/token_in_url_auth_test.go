package httpapi_test

import (
	"bufio"
	"context"
	"io"
	"net/http"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestURLTokenMultiTabAndHeaderPrecedence proves one browser (one cookie jar)
// can run multiple AI employee URL-token tabs in parallel while the owner's
// cookie session stays intact: X-Hive-Token wins over the cookie, tokens map
// to their own AI employee, and an invalid token fails closed (no cookie
// fallback).
func TestURLTokenMultiTabAndHeaderPrecedence(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "multi tab password 123"
	_, adminName, agentAID, _ := seedAdminAndAgent(t, pool, suffix, password)
	mentorName := "owner" + suffix
	mentorID := seedAccount(t, pool, accountSeed{Username: mentorName, Password: password})
	grantCapability(t, pool, agentAID, "mail.basic", nil)

	// Second AI employee + attachment token.
	agentBID := seedAccount(t, pool, accountSeed{Username: "agb" + suffix, Password: password, Realm: "internal", ActorKind: "agent"})
	grantCapability(t, pool, agentBID, "mail.basic", nil)

	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")

	makeToken := func(agentID string) string {
		create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
			mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
		if create.status != http.StatusCreated {
			t.Fatalf("create attachment status = %d, body %s", create.status, create.body)
		}
		attID := attachmentIDFromResponse(t, decode(t, create.body))
		res := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
			mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
		if res.status != http.StatusCreated {
			t.Fatalf("issue token status = %d, body %s", res.status, res.body)
		}
		return stringField(t, decode(t, res.body), "token")
	}
	tokenA := makeToken(agentAID)
	tokenB := makeToken(agentBID)

	// One browser: owner cookie session (hive audience) in the jar.
	browser := newTestEnv(t, pool, nil)
	loginAccountsSession(t, browser, mentorName, password)
	exchangeHiveSession(t, browser, "/")
	ownerSessionRows := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id=$1::uuid`, mentorID)
	if ownerSessionRows == 0 {
		t.Fatalf("owner session rows = %d, want >0", ownerSessionRows)
	}

	// meFor sends /api/auth/me with the owner's cookie always attached (Go's
	// cookie jar keys on the URL host, so overriding Host needs explicit
	// cookies; a real browser always sends them). Optional X-Hive-Token wins.
	meFor := func(headers map[string]string) (int, string, bool, []byte) {
		req, err := http.NewRequest(http.MethodGet, browser.server.URL+"/api/auth/me", nil)
		if err != nil {
			t.Fatalf("build me request: %v", err)
		}
		req.Host = "hive.fde2e.com"
		for k, v := range headers {
			req.Header.Set(k, v)
		}
		for _, c := range browser.client.Jar.Cookies(serverURL(t, browser)) {
			if c.Name == session.CookieName {
				req.AddCookie(c)
			}
		}
		resp, err := browser.client.Do(req)
		if err != nil {
			t.Fatalf("me request: %v", err)
		}
		defer resp.Body.Close()
		data, _ := io.ReadAll(resp.Body)
		if resp.StatusCode != http.StatusOK {
			return resp.StatusCode, "", false, data
		}
		body := decode(t, data)
		account, _ := body["account"].(map[string]any)
		username, _ := account["username"].(string)
		login, _ := body["tokenLogin"].(bool)
		return resp.StatusCode, username, login, data
	}

	// No header -> owner cookie identity.
	if status, username, login, data := meFor(nil); status != http.StatusOK || username != mentorName || login {
		t.Fatalf("owner cookie identity = (%d, %q, tokenLogin=%v) body=%s, want (200, %q, false)", status, username, login, data, mentorName)
	}
	// Token A tab -> AI employee A despite the owner cookie in the same jar.
	if status, username, login, _ := meFor(urlTokenHeaders(tokenA)); status != http.StatusOK || username != "agt"+suffix || !login {
		t.Fatalf("token A identity = (%d, %q, tokenLogin=%v), want (200, agt%s, true)", status, username, login, suffix)
	}
	// Token B tab -> AI employee B; alternating requests do not conflict.
	if status, username, login, _ := meFor(urlTokenHeaders(tokenB)); status != http.StatusOK || username != "agb"+suffix || !login {
		t.Fatalf("token B identity = (%d, %q, tokenLogin=%v), want (200, agb%s, true)", status, username, login, suffix)
	}
	if status, username, _, _ := meFor(urlTokenHeaders(tokenA)); status != http.StatusOK || username != "agt"+suffix {
		t.Fatalf("token A identity after B = (%d, %q), want agt%s", status, username, suffix)
	}

	// Invalid token fails closed even though a valid owner cookie is present.
	if status, _, _, data := meFor(urlTokenHeaders("hive_invalid_url_token")); status != http.StatusUnauthorized {
		t.Fatalf("invalid token with owner cookie status = %d, want 401 (body %s)", status, data)
	} else {
		assertErrorCode(t, decode(t, data), "E_INVALID_CREDENTIALS")
		if !strings.Contains(string(data), "登录链接已失效或已过期") {
			t.Errorf("invalid token body = %s, want readable expiry message", data)
		}
	}

	// No session rows were created for the token tabs.
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id IN ($1::uuid, $2::uuid)`, agentAID, agentBID); n != 0 {
		t.Errorf("sessions rows for token AI employees = %d, want 0", n)
	}

	// Logout with a token identity: no Set-Cookie, no session deletion, owner
	// cookie session survives and still resolves afterwards.
	logoutReq, _ := http.NewRequest(http.MethodPost, browser.server.URL+"/api/auth/logout", nil)
	logoutReq.Host = "hive.fde2e.com"
	logoutReq.Header.Set("X-Hive-Token", tokenA)
	for _, c := range browser.client.Jar.Cookies(serverURL(t, browser)) {
		if c.Name == session.CookieName {
			logoutReq.AddCookie(c)
		}
	}
	logoutResp, logoutErr := browser.client.Do(logoutReq)
	if logoutErr != nil {
		t.Fatalf("token logout request: %v", logoutErr)
	}
	logoutData, _ := io.ReadAll(logoutResp.Body)
	logoutResp.Body.Close()
	logout := httpResult{status: logoutResp.StatusCode, header: logoutResp.Header, body: logoutData}
	if logout.status != http.StatusOK {
		t.Fatalf("token logout status = %d, body %s", logout.status, logout.body)
	}
	if len(logout.header.Values("Set-Cookie")) != 0 {
		t.Errorf("token logout emitted Set-Cookie: %v", logout.header.Values("Set-Cookie"))
	}
	if n := countRows(t, pool, `SELECT count(*) FROM sessions WHERE account_id=$1::uuid`, mentorID); n != ownerSessionRows {
		t.Errorf("owner session rows after token logout = %d, want %d", n, ownerSessionRows)
	}
	if status, username, login, data := meFor(nil); status != http.StatusOK || username != mentorName || login {
		t.Fatalf("owner cookie after token logout = (%d, %q, login=%v) body=%s, want (200, %q, false)", status, username, login, data, mentorName)
	}
	if n := countRows(t, pool, `SELECT count(*) FROM audit_events WHERE event_type='logout' AND meta->>'tokenLogin'='true' AND meta->>'tokenId'<>''`); n == 0 {
		t.Error("token logout wrote no logout audit with tokenLogin/tokenId")
	}

	// Audit read surface: the owner's admin session reads its own logout fact
	// with tokenLogin=true preserved through the read-side allowlist.
	auditEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, auditEnv, adminName, password)
	auditRes := auditEnv.do(t, http.MethodGet, "/api/audit?type=logout&pageSize=50&all=1", "", nil)
	if auditRes.status != http.StatusOK {
		t.Fatalf("audit list status = %d, body %s", auditRes.status, auditRes.body)
	}
	if !strings.Contains(string(auditRes.body), `"tokenLogin":true`) {
		t.Errorf("audit read dropped tokenLogin=true: %s", auditRes.body)
	}
}

// TestURLTokenQueryOnlyGetHead proves the query token param authenticates only
// GET/HEAD resource channels (attachments, SSE) and never non-GET/HEAD methods.
func TestURLTokenQueryOnlyGetHead(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "query token password 123"
	agentID, _, _, plain, _, _ := seedAgentWithAttachment(t, pool, suffix, password, []string{"mail:read"}, true)
	address := "qt" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	webEnv := newWebmailEnv(t, pool, fake)
	seedMailboxForAccount(t, pool, agentID, address)
	fake.addEmail(&fakeEmail{
		ID: "q1", MailboxID: "inbox", Keywords: map[string]bool{},
		Subject: "inline image", HTML: `<p><img src="https://tracker.example/p.gif"><img src="cid:logo@x"></p>`,
		Attachments: []fakeAttachment{
			{PartID: "1", BlobID: "blob-inline", Name: "logo.png", Type: "image/png", Size: 4, Disposition: "inline", CID: "logo@x"},
		},
	})
	fake.mu.Lock()
	fake.blobs["blob-inline"] = &fakeBlob{ID: "blob-inline", Type: "image/png", Data: []byte("PNG!")}
	fake.mu.Unlock()

	// GET detail with the header: same-origin resource URLs gain token=.
	detail := webEnv.doURLTokenHost(t, "hive.fde2e.com", http.MethodGet, "/api/mail/webmail/emails/q1?remoteImages=1", "", plain)
	if detail.status != http.StatusOK {
		t.Fatalf("detail status = %d, body %s", detail.status, detail.body)
	}
	if detail.header.Get("Cache-Control") != "no-store" {
		t.Errorf("detail Cache-Control = %q, want no-store", detail.header.Get("Cache-Control"))
	}
	html, _ := decode(t, detail.body)["html"].(string)
	wantToken := "token=" + url.QueryEscape(plain)
	if !strings.Contains(html, "/api/mail/webmail/images?url=") || !strings.Contains(html, "&amp;"+wantToken) {
		t.Errorf("detail HTML missing token query on image proxy URL: %s", html)
	}
	if !strings.Contains(html, "/api/mail/webmail/attachments?") || !strings.Contains(html, "&amp;"+wantToken) {
		t.Errorf("detail HTML missing token query on cid attachment URL: %s", html)
	}

	// Anonymous GET with ?token= (no cookie, no header) authenticates: the
	// attachment stream resource channel used by <img src> / <a href>.
	anon := newWebmailEnv(t, pool, fake)
	attachPath := "/api/mail/webmail/attachments?blobId=blob-inline&inline=1&type=image%2Fpng&name=logo.png&token=" + url.QueryEscape(plain)
	if got := anon.doHost(t, "hive.fde2e.com", http.MethodGet, attachPath, "", nil); got.status != http.StatusOK {
		t.Errorf("GET attachment with query token status = %d, want 200 (body %s)", got.status, got.body)
	}
	// GET /api/auth/me with query token (no header) works too.
	if got := anon.doHost(t, "hive.fde2e.com", http.MethodGet, "/api/auth/me?token="+url.QueryEscape(plain), "", nil); got.status != http.StatusOK {
		t.Errorf("GET /api/auth/me with query token status = %d, want 200 (body %s)", got.status, got.body)
	}

	// POST with only ?token= (no header, no cookie) must NOT authenticate.
	post := anon.doHost(t, "hive.fde2e.com", http.MethodPost, "/api/mail/webmail/emails/q1/keywords?token="+url.QueryEscape(plain),
		mustJSON(t, map[string]any{"keywords": map[string]bool{"$seen": true}}), nil)
	if post.status != http.StatusUnauthorized {
		t.Errorf("POST with query token status = %d, want 401 (body %s)", post.status, post.body)
	}
	// DELETE with only ?token= (no header, no cookie) must NOT authenticate.
	del := anon.doHost(t, "hive.fde2e.com", http.MethodDelete, "/api/mail/webmail/drafts/q1?token="+url.QueryEscape(plain), "", nil)
	if del.status != http.StatusUnauthorized {
		t.Errorf("DELETE with query token status = %d, want 401 (body %s)", del.status, del.body)
	}
	// HEAD + query token: sessionMiddleware accepts HEAD as a query-token method
	// (readHeader), but chi/Huma GET-only routes do not auto-register HEAD, so
	// the router answers 405 (not 401). Accept either 405 (route has no HEAD)
	// or 200 (route serves HEAD), never 401 (credential rejected). The token is
	// also still valid when sent via the header on GET.
	head := anon.doHost(t, "hive.fde2e.com", http.MethodHead, "/api/auth/me?token="+url.QueryEscape(plain), "", nil)
	if head.status == http.StatusUnauthorized {
		t.Errorf("HEAD with query token status = 401, want 405 (no HEAD route) or 200")
	}
	if head.status != http.StatusMethodNotAllowed && head.status != http.StatusOK {
		t.Errorf("HEAD with query token status = %d, want 405 or 200 (body %s)", head.status, head.body)
	}
}

// TestWebmailSSEURLTokenRecheck proves a URL-token Webmail SSE stream stays
// open while the token is valid (rechecking the token, not a session row) and
// closes once the token is revoked.
func TestWebmailSSEURLTokenRecheck(t *testing.T) {
	pool := requireDatabase(t)
	suffix := randomSuffix(t)
	password := "sse token password 123"
	_, adminName, agentID, _ := seedAdminAndAgent(t, pool, suffix, password)
	grantCapability(t, pool, agentID, "mail.basic", nil)
	mentorID := seedAccount(t, pool, accountSeed{Username: "sseowner" + suffix, Password: password})
	adminEnv := newTestEnv(t, pool, nil)
	loginAccountsSession(t, adminEnv, adminName, password)
	exchangeHiveSession(t, adminEnv, "/users")
	create := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments",
		mustJSON(t, map[string]any{"agentAccountId": agentID, "mentorAccountId": mentorID}), nil)
	if create.status != http.StatusCreated {
		t.Fatalf("attachment create status = %d, body %s", create.status, create.body)
	}
	attID := attachmentIDFromResponse(t, decode(t, create.body))
	issue := adminEnv.do(t, http.MethodPost, "/api/admin/agent-attachments/"+attID+"/token",
		mustJSON(t, map[string]any{"scopes": []string{"mail:read"}}), nil)
	if issue.status != http.StatusCreated {
		t.Fatalf("token issue status = %d, body %s", issue.status, issue.body)
	}
	issueBody := decode(t, issue.body)
	plain := stringField(t, issueBody, "token")
	tokenID := stringField(t, objectField(t, objectField(t, issueBody, "attachment"), "token"), "id")

	address := "sse" + suffix + "@fde2e.com"
	fake := newFakeJMAP(t, address)
	env := newWebmailEnv(t, pool, fake)
	seedMailboxForAccount(t, pool, agentID, address)
	fake.addEmail(&fakeEmail{ID: "e1", MailboxID: "inbox", Subject: "SSE fixture", FromEmail: "a@example.com"})

	prev := httpapi.SetWebmailEventsRecheckInterval(100 * time.Millisecond)
	t.Cleanup(func() { httpapi.SetWebmailEventsRecheckInterval(prev) })

	// Anonymous EventSource-style GET with ?token= (no cookie, no header).
	req, err := http.NewRequest(http.MethodGet,
		env.server.URL+"/api/mail/webmail/events?token="+url.QueryEscape(plain), nil)
	if err != nil {
		t.Fatalf("build sse request: %v", err)
	}
	client := &http.Client{Timeout: 10 * time.Second}
	resp, err := client.Do(req)
	if err != nil {
		t.Fatalf("open sse: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		body, _ := io.ReadAll(resp.Body)
		t.Fatalf("sse status = %d, body %s", resp.StatusCode, body)
	}
	reader := bufio.NewReader(resp.Body)
	line, err := reader.ReadString('\n')
	if err != nil || !strings.HasPrefix(line, "retry:") {
		t.Fatalf("first sse line = %q (%v), want retry", line, err)
	}

	// Stream stays open across multiple recheck ticks while the token is valid.
	time.Sleep(350 * time.Millisecond)

	// Revoke the token: the next recheck closes the stream (EOF).
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET revoked_at = now() WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	closed := make(chan error, 1)
	go func() {
		_, readErr := io.ReadAll(reader)
		closed <- readErr
	}()
	select {
	case readErr := <-closed:
		if readErr != nil {
			t.Fatalf("sse closed with error %v, want clean EOF", readErr)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("sse stream stayed open after token revoked")
	}
}
