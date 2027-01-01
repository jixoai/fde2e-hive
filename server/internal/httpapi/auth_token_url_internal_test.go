package httpapi

import (
	"context"
	"net/http"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestReadURLTokenCredentialQueryOnlyGetHead pins the middleware-level query
// token method rule: X-Hive-Token header wins; query `token` only GET/HEAD;
// non-GET/HEAD query tokens are ignored. (chi/Huma GET-only routes answer 405
// to HEAD, so this unit check is the honest proof of the HEAD allowance.)
func TestReadURLTokenCredentialQueryOnlyGetHead(t *testing.T) {
	req := func(method, target, header string) *http.Request {
		r, err := http.NewRequest(method, target, nil)
		if err != nil {
			t.Fatalf("build request: %v", err)
		}
		if header != "" {
			r.Header.Set("X-Hive-Token", header)
		}
		return r
	}
	if raw, ok := readURLTokenCredential(req(http.MethodGet, "/api/auth/me?token=qtok", "")); !ok || raw != "qtok" {
		t.Errorf("GET query token = (%q, %v), want (qtok, true)", raw, ok)
	}
	if raw, ok := readURLTokenCredential(req(http.MethodHead, "/api/auth/me?token=qtok", "")); !ok || raw != "qtok" {
		t.Errorf("HEAD query token = (%q, %v), want (qtok, true)", raw, ok)
	}
	for _, method := range []string{http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete} {
		if raw, ok := readURLTokenCredential(req(method, "/api/auth/me?token=qtok", "")); ok {
			t.Errorf("%s query token = (%q, %v), want none", method, raw, ok)
		}
	}
	if raw, ok := readURLTokenCredential(req(http.MethodPost, "/api/auth/me?token=qtok", "htok")); !ok || raw != "htok" {
		t.Errorf("POST header token wins = (%q, %v), want (htok, true)", raw, ok)
	}
	if raw, ok := readURLTokenCredential(req(http.MethodGet, "/api/auth/me?token=qtok", "htok")); !ok || raw != "htok" {
		t.Errorf("GET header beats query = (%q, %v), want (htok, true)", raw, ok)
	}
}

func TestAppendURLTokenToMailResources(t *testing.T) {
	const token = "hive_secret/token+value"
	html := `<p><img src="/api/mail/webmail/images?url=https%3A%2F%2Ftracker.example%2Fp.gif" referrerpolicy="no-referrer">` +
		`<img src="/api/mail/webmail/attachments?blobId=blob-inline&amp;inline=1&amp;type=image%2Fpng&amp;name=logo.png">` +
		`<img src="/api/mail/webmail/images?mailboxId=mb-1&amp;url=https%3A%2F%2Fx.example%2Fa.png">` +
		`<a href="https://example.com/x">x</a></p>`

	got := appendURLTokenToMailResources(html, token)
	wantToken := "token=hive_secret%2Ftoken%2Bvalue"
	if !strings.Contains(got, `/api/mail/webmail/images?url=https%3A%2F%2Ftracker.example%2Fp.gif&amp;`+wantToken+`"`) {
		t.Errorf("image proxy URL missing token: %s", got)
	}
	if !strings.Contains(got, `/api/mail/webmail/attachments?blobId=blob-inline&amp;inline=1&amp;type=image%2Fpng&amp;name=logo.png&amp;`+wantToken+`"`) {
		t.Errorf("cid attachment URL missing token: %s", got)
	}
	if !strings.Contains(got, `/api/mail/webmail/images?mailboxId=mb-1&amp;url=https%3A%2F%2Fx.example%2Fa.png&amp;`+wantToken+`"`) {
		t.Errorf("mailbox-scoped image URL missing token: %s", got)
	}
	if strings.Contains(got, `href="https://example.com/x&amp;`) {
		t.Errorf("external href was rewritten: %s", got)
	}

	// Idempotent: an already-tokened URL is not appended twice.
	again := appendURLTokenToMailResources(got, token)
	if strings.Count(again, "token=") != strings.Count(got, "token=") {
		t.Errorf("token appended twice: %s", again)
	}
}

func TestTokenLoginFailureReasonClassification(t *testing.T) {
	// A valid-shaped candidate row needs no timestamps: zero values classify as
	// valid for active internal agents.
	candidate := sqlcgen.GetTokenLoginCandidateRow{
		Status: "active", Realm: "internal", ActorKind: "agent",
	}
	if got := tokenLoginFailureReason(candidate); got != "" {
		t.Errorf("valid candidate reason = %q, want empty", got)
	}
	candidate.RevokedAt.Valid = true
	if got := tokenLoginFailureReason(candidate); got != "token_not_found" {
		t.Errorf("revoked reason = %q, want token_not_found", got)
	}
}

// TestWebmailStreamStillValidURLToken pins the SSE recheck helper: URL-token
// identities re-validate against api_tokens (no session row exists), cookie
// sessions keep the sessions-table lookup.
func TestWebmailStreamStillValidURLToken(t *testing.T) {
	pool := requireGateTestDatabase(t)
	q := sqlcgen.New(pool)
	a := &api{pool: pool, queries: q}
	suffix := gateTestSuffix(t)
	var accountID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'agent', 'user', 'active', 'internal')
		RETURNING id::text`, "sse"+suffix).Scan(&accountID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1::uuid`, accountID) })
	raw := "hive_sse_url_token_" + suffix
	var tokenID string
	if err := pool.QueryRow(context.Background(), `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::text::uuid, 'sse token', 'hive_sse', $2, ARRAY['mail:read']::text[], 'self_service')
		RETURNING id::text`, accountID, session.HashToken(raw)).Scan(&tokenID); err != nil {
		t.Fatalf("insert token: %v", err)
	}

	snap, reason, _, _, err := a.resolveURLTokenLogin(context.Background(), raw, "hive.fde2e.com")
	if err != nil || reason != "" {
		t.Fatalf("resolveURLTokenLogin valid = (%s, %v)", reason, err)
	}
	if !snap.TokenSession() || snap.AuthSource != session.AuthSourceURLToken || snap.OriginTokenID != tokenID {
		t.Fatalf("snapshot not URL-token identity: %+v", snap)
	}
	if got := countRows(a, `SELECT count(*) FROM sessions WHERE account_id=$1::uuid`, accountID); got != 0 {
		t.Fatalf("url-token resolution created session rows: %d", got)
	}
	if !a.webmailStreamStillValid(context.Background(), snap) {
		t.Fatal("valid URL token reported invalid for SSE")
	}
	if _, err := pool.Exec(context.Background(), `UPDATE api_tokens SET revoked_at = now() WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	if a.webmailStreamStillValid(context.Background(), snap) {
		t.Fatal("revoked URL token still valid for SSE")
	}
}

func countRows(a *api, query string, args ...any) int {
	var n int
	if err := a.pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		return -1
	}
	return n
}

// TestPayStreamSessionAliveURLToken pins the pay SSE 30s recheck for URL-token
// identities: the token is re-validated against api_tokens (no sessions row
// exists), so a valid token keeps the stream alive and revocation/expiry closes
// it. Cookie sessions keep the sessions-table lookup path.
func TestPayStreamSessionAliveURLToken(t *testing.T) {
	pool := requireGateTestDatabase(t)
	q := sqlcgen.New(pool)
	a := &api{pool: pool, queries: q, sessions: session.NewManager(pool, session.Config{})}
	ctx := context.Background()
	suffix := gateTestSuffix(t)

	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'agent', 'user', 'active', 'internal')
		RETURNING id::text`, "paytok"+suffix).Scan(&accountID); err != nil {
		t.Fatalf("insert agent: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1::uuid`, accountID) })
	if _, err := pool.Exec(ctx, `
		INSERT INTO capability_grants (account_id, capability_slug, source)
		VALUES ($1::uuid, 'pay:read', 'manual') ON CONFLICT DO NOTHING`, accountID); err != nil {
		t.Fatalf("grant pay:read: %v", err)
	}

	rawToken := "hive_pay_url_token_" + suffix
	var tokenID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::text::uuid, 'pay sse', 'hive_pay', $2, ARRAY['pay:read']::text[], 'self_service')
		RETURNING id::text`, accountID, session.HashToken(rawToken)).Scan(&tokenID); err != nil {
		t.Fatalf("insert token: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM api_tokens WHERE id = $1::uuid`, tokenID) })

	snap, reason, _, _, err := a.resolveURLTokenLogin(ctx, rawToken, "accounts.fde2e.com")
	if err != nil || reason != "" {
		t.Fatalf("resolveURLTokenLogin = (%q, %v)", reason, err)
	}
	if !snap.TokenSession() || snap.OriginTokenID != tokenID {
		t.Fatalf("not a URL-token identity: %+v", snap)
	}
	if !a.payStreamSessionAlive(ctx, snap) {
		t.Fatal("valid URL token reported dead for pay SSE")
	}
	// Revoking the token closes the stream on the next recheck.
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	if a.payStreamSessionAlive(ctx, snap) {
		t.Fatal("revoked URL token still alive for pay SSE")
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = NULL, expires_at = now() - interval '1 minute' WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("expire token: %v", err)
	}
	if a.payStreamSessionAlive(ctx, snap) {
		t.Fatal("expired URL token still alive for pay SSE")
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET expires_at = NULL WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("clear expiry: %v", err)
	}

	// Cookie session path still uses the sessions-table lookup.
	rawCookie := "hive_pay_cookie_session_" + suffix
	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (token_hash, account_id, expires_at, audience)
		VALUES ($1, $2::text::uuid, now() + interval '1 hour', 'hive')`,
		session.HashToken(rawCookie), accountID); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	cookieSnap, err := a.sessions.Lookup(ctx, rawCookie)
	if err != nil {
		t.Fatalf("lookup cookie session: %v", err)
	}
	if cookieSnap.TokenSession() {
		t.Fatalf("cookie session reported TokenSession: %+v", cookieSnap)
	}
	if !a.payStreamSessionAlive(ctx, cookieSnap) {
		t.Fatal("valid cookie session reported dead for pay SSE")
	}
	if _, err := pool.Exec(ctx, `DELETE FROM sessions WHERE token_hash = $1`, session.HashToken(rawCookie)); err != nil {
		t.Fatalf("delete session: %v", err)
	}
	if a.payStreamSessionAlive(ctx, cookieSnap) {
		t.Fatal("deleted cookie session still alive for pay SSE")
	}
}

// TestContactSSERechecksURLTokenIdentity pins the shared contact SSE recheck
// helper: URL-token identities re-validate the token row, cookie sessions the
// sessions row.
func TestContactSSERechecksURLTokenIdentity(t *testing.T) {
	pool := requireGateTestDatabase(t)
	q := sqlcgen.New(pool)
	a := &api{pool: pool, queries: q, sessions: session.NewManager(pool, session.Config{})}
	ctx := context.Background()
	suffix := gateTestSuffix(t)

	var accountID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'agent', 'user', 'active', 'internal')
		RETURNING id::text`, "cttok"+suffix).Scan(&accountID); err != nil {
		t.Fatalf("insert account: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM accounts WHERE id = $1::uuid`, accountID) })

	rawToken := "hive_contact_url_token_" + suffix
	var tokenID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO api_tokens (account_id, name, prefix, token_hash, scopes, issued_via)
		VALUES ($1::text::uuid, 'contact sse', 'hive_ct', $2, ARRAY['contact:read']::text[], 'self_service')
		RETURNING id::text`, accountID, session.HashToken(rawToken)).Scan(&tokenID); err != nil {
		t.Fatalf("insert token: %v", err)
	}
	t.Cleanup(func() { _, _ = pool.Exec(context.Background(), `DELETE FROM api_tokens WHERE id = $1::uuid`, tokenID) })

	snap, reason, _, _, err := a.resolveURLTokenLogin(ctx, rawToken, "hive.fde2e.com")
	if err != nil || reason != "" {
		t.Fatalf("resolveURLTokenLogin = (%q, %v)", reason, err)
	}
	if !a.urlTokenIdentityStillValid(ctx, snap) {
		t.Fatal("valid URL token reported dead for contact SSE")
	}
	rawCookie := "hive_contact_cookie_" + suffix
	if _, err := pool.Exec(ctx, `
		INSERT INTO sessions (token_hash, account_id, expires_at, audience)
		VALUES ($1, $2::text::uuid, now() + interval '1 hour', 'hive')`,
		session.HashToken(rawCookie), accountID); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	cookieSnap, err := a.sessions.Lookup(ctx, rawCookie)
	if err != nil {
		t.Fatalf("lookup cookie session: %v", err)
	}
	if !a.urlTokenIdentityStillValid(ctx, cookieSnap) {
		t.Fatal("valid cookie session reported dead for contact SSE")
	}
	if _, err := pool.Exec(ctx, `UPDATE api_tokens SET revoked_at = now() WHERE id = $1::uuid`, tokenID); err != nil {
		t.Fatalf("revoke token: %v", err)
	}
	if a.urlTokenIdentityStillValid(ctx, snap) {
		t.Fatal("revoked URL token still alive for contact SSE")
	}
}
