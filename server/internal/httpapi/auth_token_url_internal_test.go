package httpapi

import (
	"context"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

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
