package httpapi

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// maxTokenCredentialLength is the cheap gate before hashing/looking up a
// machine credential (a real key is a short prefix plus 64 hex chars).
const maxTokenCredentialLength = 512

var errInvalidToken = errors.New("invalid token credential")

// readTokenCredential mirrors the Node edge contract: Authorization wins when
// present, and a non-Bearer Authorization is never overridden by x-api-key
// (no credential-source confusion). The caller is responsible for never
// logging the returned value.
func readTokenCredential(h http.Header) (string, bool) {
	if authorization := h.Get("Authorization"); authorization != "" {
		parts := strings.Fields(authorization)
		if len(parts) == 2 && strings.EqualFold(parts[0], "bearer") {
			return parts[1], true
		}
		return "", false
	}
	if key := strings.TrimSpace(h.Get("x-api-key")); key != "" {
		return key, true
	}
	return "", false
}

// tokenPrincipal is the machine-credential side of a request: the token row
// identity plus the scopes it was issued with.
type tokenPrincipal struct {
	TokenID    string
	AccountID  string
	Scopes     []string
	LastUsedAt *time.Time
}

// resolveToken looks up a live personal access token and the owning account.
// Revoked and expired tokens are indistinguishable from unknown ones.
func (a *api) resolveToken(ctx context.Context, raw string) (session.Snapshot, tokenPrincipal, error) {
	var snap session.Snapshot
	var principal tokenPrincipal
	if raw == "" || len(raw) > maxTokenCredentialLength || a.pool == nil {
		return snap, principal, errInvalidToken
	}

	// TODO(sqlc): fold into internal/db/queries/tokens_api.sql once the token
	// slice lands; kept inline here so the auth path is testable first.
	const query = `
SELECT t.id::text, t.account_id::text, t.scopes, t.last_used_at, t.issued_via,
       a.username, a.display_name, a.kind, COALESCE(a.parent_id::text, ''),
       a.role, a.status, a.must_change_password, a.initial_password_expires_at,
       a.created_via, a.created_at
FROM api_tokens t
JOIN accounts a ON a.id = t.account_id
WHERE t.token_hash = $1
  AND t.revoked_at IS NULL
  AND (t.expires_at IS NULL OR t.expires_at > now())`

	var parentID string
	var createdAt time.Time
	err := a.pool.QueryRow(ctx, query, session.HashToken(raw)).Scan(
		&principal.TokenID, &principal.AccountID, &principal.Scopes, &principal.LastUsedAt,
		&snap.TokenIssuedVia,
		&snap.Account.Username, &snap.Account.DisplayName, &snap.Account.Kind, &parentID,
		&snap.Account.Role, &snap.Account.Status, &snap.Account.MustChangePassword,
		&snap.Account.InitialPasswordExpiresAt, &snap.Account.CreatedVia, &createdAt,
	)
	if errors.Is(err, pgx.ErrNoRows) {
		return snap, principal, errInvalidToken
	}
	if err != nil {
		return snap, principal, fmt.Errorf("token: lookup: %w", err)
	}

	snap.AccountID = principal.AccountID
	snap.TokenID = principal.TokenID
	snap.TokenHash = session.HashToken(raw)
	snap.Account.ID = principal.AccountID
	snap.Account.ParentAccountID = parentID
	snap.Account.CreatedAt = createdAt
	snap.AuthSource = session.AuthSourceToken
	snap.TokenScopes = principal.Scopes

	// Best-effort activity timestamp: a failed touch must not fail the request.
	if _, err := a.pool.Exec(ctx, `UPDATE api_tokens SET last_used_at = now() WHERE id = $1`, principal.TokenID); err != nil {
		a.logger.Warn("touch token last_used_at failed", "token_id", principal.TokenID, "error", err)
	}
	return snap, principal, nil
}
