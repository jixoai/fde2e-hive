package httpapi

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/attachmenttoken"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestAttachmentTokenDerivation pins the deterministic attachment-token
// derivation (change feat-agent-default-quick-access): same key + same token
// id always yields the same plaintext, different token ids yield distinct
// plaintexts, the result is "hive_" + 43 base64url chars (48 total), its
// tokenPrefixLength prefix matches, hashSecret(plaintext) != plaintext, and an
// absent/short AUTH_SECRET fails closed instead of deriving from an empty key.
func TestAttachmentTokenDerivation(t *testing.T) {
	secret := strings.Repeat("k", 32)
	key, err := endpointcrypto.DeriveAgentQuickTokenKey(secret)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	if len(key) != endpointcrypto.KeySize {
		t.Fatalf("key length = %d, want %d", len(key), endpointcrypto.KeySize)
	}
	idA := "11111111-1111-4111-8111-111111111111"
	idB := "22222222-2222-4222-8222-222222222222"

	a1 := attachmentTokenPlaintext(key, idA)
	a2 := attachmentTokenPlaintext(key, idA)
	b := attachmentTokenPlaintext(key, idB)
	if a1 != a2 {
		t.Errorf("derivation is not deterministic: %q vs %q", a1, a2)
	}
	if a1 == b {
		t.Errorf("different token ids produced the same plaintext: %q", a1)
	}
	if len(a1) != 48 || !strings.HasPrefix(a1, tokenPlaintextPrefix) {
		t.Errorf("plaintext = %q (len %d), want hive_ + 43 chars", a1, len(a1))
	}
	if !strings.HasPrefix(a1, tokenPlaintextPrefix) {
		t.Errorf("plaintext %q missing tokenPlaintextPrefix %q", a1, tokenPlaintextPrefix)
	}
	if got := a1[:tokenPrefixLength]; len(got) != tokenPrefixLength {
		t.Errorf("prefix length = %d, want %d", len(got), tokenPrefixLength)
	}
	// Independent expected-prefix assertion: the first 12 chars are "hive_" + the
	// first 7 base64url chars of the MAC, computed separately here.
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(attachmenttoken.DeriveLabel))
	mac.Write([]byte(idA))
	wantPrefix := tokenPlaintextPrefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:tokenPrefixLength-len(tokenPlaintextPrefix)]
	if got := a1[:tokenPrefixLength]; got != wantPrefix {
		t.Errorf("prefix = %q, want %q", got, wantPrefix)
	}
	if hashSecret(a1) == a1 || len(hashSecret(a1)) != 64 {
		t.Errorf("hashSecret output shape unexpected: %q", hashSecret(a1))
	}
	// A different AUTH_SECRET yields a different key/plaintext.
	otherKey, err := endpointcrypto.DeriveAgentQuickTokenKey(strings.Repeat("x", 32))
	if err != nil {
		t.Fatalf("derive other key: %v", err)
	}
	if attachmentTokenPlaintext(otherKey, idA) == a1 {
		t.Errorf("different AUTH_SECRET produced the same plaintext")
	}
	// Derived token key is isolated from the at-rest encryption keys.
	encKey, err := endpointcrypto.DeriveKey(secret)
	if err != nil {
		t.Fatalf("derive encryption key: %v", err)
	}
	if string(encKey) == string(key) {
		t.Errorf("agent quick token key equals the endpoint header key (labels not isolated)")
	}
	// Empty / short AUTH_SECRET fails closed at derivation.
	for _, bad := range []string{"", "short", strings.Repeat("a", endpointcrypto.MinSecretLength-1)} {
		if _, err := endpointcrypto.DeriveAgentQuickTokenKey(bad); err == nil {
			t.Errorf("DeriveAgentQuickTokenKey(%q) accepted a short/empty secret", bad)
		}
	}
	a := &api{cfg: Config{AuthSecret: ""}}
	if _, apiErr := a.agentQuickTokenKey(); apiErr == nil {
		t.Errorf("empty AUTH_SECRET must yield a readable configuration error")
	} else if apiErr.Status() != 503 {
		t.Errorf("empty AUTH_SECRET error status = %d, want 503", apiErr.Status())
	}
	// newUUIDv4 returns a lowercase v4 UUID.
	id, err := newUUIDv4()
	if err != nil {
		t.Fatalf("newUUIDv4: %v", err)
	}
	if len(id) != 36 || !uuidPattern.MatchString(id) || id[14] != '4' {
		t.Errorf("newUUIDv4 = %q, want v4 UUID", id)
	}
}

// TestAttachmentActiveAfterLockAndExpiryBoundary pins the pure Go-side
// post-lock skip branches used by GET /api/agent-quick-access (review P3-4):
// when an attachment expires between the list SQL read and the row lock, the
// list loop must skip that single row (not fall back to a whole-request 404).
// The boundary is exact: expires_at == now is already expired (not "after").
func TestAttachmentActiveAfterLockAndExpiryBoundary(t *testing.T) {
	now := time.Date(2027, 1, 1, 12, 0, 0, 0, time.UTC)
	ts := func(d time.Duration) pgtype.Timestamptz {
		return pgtype.Timestamptz{Time: now.Add(d), Valid: true}
	}
	cases := []struct {
		name      string
		expiresAt pgtype.Timestamptz
		revoked   bool
		want      bool
	}{
		{"no expiry", pgtype.Timestamptz{}, false, true},
		{"expires in the future", ts(time.Second), false, true},
		{"expires exactly now -> inactive", ts(0), false, false},
		{"expired one microsecond ago -> inactive", ts(-time.Microsecond), false, false},
		{"expired one hour ago -> inactive", ts(-time.Hour), false, false},
		{"revoked regardless of expiry", ts(time.Hour), true, false},
	}
	for _, tc := range cases {
		if got := attachmentActiveAfterLock(tc.expiresAt, tc.revoked, now); got != tc.want {
			t.Errorf("%s: attachmentActiveAfterLock = %v, want %v", tc.name, got, tc.want)
		}
	}

	// attachmentTokenExpiry: when the capped expiry is not after now (the
	// attachment expired before the lock), ok=false -> the list loop returns
	// errAttachmentSkipped (skip the row) instead of attachmentNotFound().
	if _, ok := attachmentTokenExpiry(now, defaultTokenExpiresDays, ts(0)); ok {
		t.Errorf("attachmentTokenExpiry with expires_at == now returned ok=true, want skip")
	}
	if _, ok := attachmentTokenExpiry(now, defaultTokenExpiresDays, ts(-time.Minute)); ok {
		t.Errorf("attachmentTokenExpiry with past expires_at returned ok=true, want skip")
	}
	if exp, ok := attachmentTokenExpiry(now, defaultTokenExpiresDays, ts(time.Hour)); !ok || !exp.Equal(now.Add(time.Hour)) {
		t.Errorf("attachmentTokenExpiry capped = %v/%v, want +1h/true", exp, ok)
	}
	// Sanity: the skip sentinel is distinct from the whole-request 404 error.
	if errAttachmentSkipped == nil || errAttachmentSkipped == attachmentNotFound() {
		t.Errorf("errAttachmentSkipped must be a distinct sentinel")
	}
	if apiErr := errAttachmentSkipped; apiErr != nil && apiErr.Error() == attachmentNotFound().Error() {
		t.Errorf("errAttachmentSkipped text equals attachmentNotFound")
	}
}

// TestEnsureDerivedSkipsPostLockExpiredRow drives ensureDerivedAttachmentTokenTx
// against a real DB row whose expires_at is already in the past at the supplied
// `now`: the function must return errAttachmentSkipped (never attachmentNotFound
// or a 404 error), which is exactly what the list loop `continue`s on. This
// fails if the implementation falls back to returning attachmentNotFound().
func TestEnsureDerivedSkipsPostLockExpiredRow(t *testing.T) {
	pool := requireGateTestDatabase(t)
	ctx := context.Background()
	suffix := strings.ReplaceAll(time.Now().Format("150405.000000000"), ".", "")
	// Minimal fixtures: an agent, a mentor and an attachment expiring in the past.
	var agentID, mentorID, attID string
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'agent', 'user', 'active', 'internal')
		RETURNING id::text`, "qskipag"+suffix).Scan(&agentID); err != nil {
		t.Fatalf("seed agent: %v", err)
	}
	if err := pool.QueryRow(ctx, `
		INSERT INTO accounts (username, display_name, realm, actor_kind, role, status, created_via)
		VALUES ($1, $1, 'internal', 'human', 'user', 'active', 'internal')
		RETURNING id::text`, "qskipme"+suffix).Scan(&mentorID); err != nil {
		t.Fatalf("seed mentor: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
		defer cancel()
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM audit_events WHERE meta->>'attachmentId'=$1 OR meta->>'agentAccountId'=$2`, attID, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM api_tokens WHERE account_id=$1::text::uuid`, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM agent_attachments WHERE agent_account_id=$1::text::uuid`, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id=$1::text::uuid`, agentID)
		_, _ = pool.Exec(cleanupCtx, `DELETE FROM accounts WHERE id=$1::text::uuid`, mentorID)
	})
	if err := pool.QueryRow(ctx, `
		INSERT INTO agent_attachments (agent_account_id, mentor_account_id, expires_at)
		VALUES ($1::text::uuid, $2::text::uuid, now() - interval '1 second')
		RETURNING id::text`, agentID, mentorID).Scan(&attID); err != nil {
		t.Fatalf("seed expired attachment: %v", err)
	}

	a := &api{cfg: Config{AuthSecret: strings.Repeat("k", 32)}}
	q := sqlcgen.New(pool)
	now := time.Now()
	row := sqlcgen.GetAgentAttachmentForUpdateRow{
		ID: attID, AgentAccountID: agentID, MentorAccountID: mentorID,
		ExpiresAt: pgtype.Timestamptz{Time: now.Add(-time.Second), Valid: true},
	}
	// Post-lock predicate must say inactive for this row.
	if attachmentActiveAfterLock(row.ExpiresAt, row.RevokedAt.Valid, now) {
		t.Fatalf("attachmentActiveAfterLock said active for an expired row")
	}
	snap := session.Snapshot{AccountID: mentorID, Account: session.Account{ID: mentorID, Username: "qskipme" + suffix}}
	key, apiErr := a.agentQuickTokenKey()
	if apiErr != nil {
		t.Fatalf("agentQuickTokenKey: %v", apiErr)
	}
	// Call the ensure path directly with a `now` after expiry: it must return
	// the skip sentinel, not attachmentNotFound (old behaviour) and no error.
	_, _, _, err := a.ensureDerivedAttachmentTokenTx(ctx, q, snap, key, row, agentID, now)
	if !errors.Is(err, errAttachmentSkipped) {
		t.Fatalf("ensureDerivedAttachmentTokenTx expired row error = %v, want errAttachmentSkipped", err)
	}
	// No token or audit row may be created for the skipped row.
	if n := countGateRows(t, pool, `SELECT count(*) FROM api_tokens WHERE attachment_id=$1::text::uuid`, attID); n != 0 {
		t.Errorf("skipped expired attachment got %d token rows, want 0", n)
	}
	if n := countGateRows(t, pool, `SELECT count(*) FROM audit_events WHERE meta->>'attachmentId'=$1`, attID); n != 0 {
		t.Errorf("skipped expired attachment wrote %d audit rows, want 0", n)
	}
}

func countGateRows(t *testing.T, pool *pgxpool.Pool, query string, args ...any) int {
	t.Helper()
	var n int
	if err := pool.QueryRow(context.Background(), query, args...).Scan(&n); err != nil {
		t.Fatalf("count %q: %v", query, err)
	}
	return n
}
