// Package session implements opaque cookie sessions.
//
// Security invariants (accounts spec):
//   - the token is 32 cryptographically random bytes, encoded as base64url;
//   - PostgreSQL stores only the sha256 hex of the token, never the plaintext;
//   - the cookie is HttpOnly, SameSite=Lax, Path=/, and Secure outside local
//     development.
package session

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"net/http"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// CookieName is the browser cookie that carries the opaque session token.
const CookieName = "hive_session"

// TokenBytes is the entropy of a session token (256 bits).
const TokenBytes = 32

// ErrInvalidSession means the cookie does not map to a live session.
var ErrInvalidSession = errors.New("session: invalid or expired")

// Config controls session lifetime and cookie transport security.
type Config struct {
	TTL time.Duration
	// Secure sets the Secure cookie attribute. Local development runs over
	// plain http, so the server derives this from HIVE_ENV.
	Secure bool
}

// Manager issues, resolves and revokes sessions.
type Manager struct {
	q      *sqlcgen.Queries
	ttl    time.Duration
	secure bool
}

// NewManager builds a manager around the pool. A nil pool is only valid for
// OpenAPI generation, which never calls the database.
func NewManager(pool *pgxpool.Pool, cfg Config) *Manager {
	ttl := cfg.TTL
	if ttl <= 0 {
		ttl = 168 * time.Hour
	}
	var q *sqlcgen.Queries
	if pool != nil {
		q = sqlcgen.New(pool)
	}
	return &Manager{q: q, ttl: ttl, secure: cfg.Secure}
}

// Queries exposes the sqlc handle (pool-bound). Callers that need a
// transaction bind their own handle via sqlcgen.New(tx).
func (m *Manager) Queries() *sqlcgen.Queries { return m.q }

// TTL returns the absolute session lifetime.
func (m *Manager) TTL() time.Duration { return m.ttl }

// Secure reports whether issued cookies carry the Secure attribute.
func (m *Manager) Secure() bool { return m.secure }

// PreparedSession is a freshly minted token that has not been persisted yet.
type PreparedSession struct {
	Token     string
	Hash      string
	ExpiresAt time.Time
}

// Prepare mints a token and computes its storage hash and absolute expiry.
func (m *Manager) Prepare() (PreparedSession, error) {
	buf := make([]byte, TokenBytes)
	if _, err := rand.Read(buf); err != nil {
		return PreparedSession{}, fmt.Errorf("session: read random token: %w", err)
	}
	token := base64.RawURLEncoding.EncodeToString(buf)
	return PreparedSession{
		Token:     token,
		Hash:      HashToken(token),
		ExpiresAt: time.Now().Add(m.ttl),
	}, nil
}

// HashToken returns the lowercase sha256 hex stored in sessions.token_hash.
func HashToken(token string) string {
	sum := sha256.Sum256([]byte(token))
	return hex.EncodeToString(sum[:])
}

// InsertParams builds the sqlc parameters for persisting p.
func InsertParams(p PreparedSession, accountID string, ip, userAgent *string) sqlcgen.InsertSessionParams {
	return InsertParamsWithAudience(p, accountID, ip, userAgent, AudienceAccounts)
}

// InsertParamsWithAudience builds insert params for a session bound to one
// host audience (accounts vs hive). The accounts and hive hosts never accept
// each other's sessions.
func InsertParamsWithAudience(p PreparedSession, accountID string, ip, userAgent *string, audience string) sqlcgen.InsertSessionParams {
	if audience == "" {
		audience = AudienceAccounts
	}
	return sqlcgen.InsertSessionParams{
		TokenHash: p.Hash,
		AccountID: accountID,
		Ip:        ip,
		UserAgent: userAgent,
		ExpiresAt: pgtype.Timestamptz{Time: p.ExpiresAt, Valid: true},
		Audience:  audience,
	}
}

// Session audiences. A session minted on account.fde2e.com (audience=accounts)
// is rejected by hive management APIs and vice versa.
const (
	AudienceAccounts = "accounts"
	AudienceHive     = "hive"
)

// Account is the immutable account snapshot attached to a request.
type Account struct {
	ID                       string
	Username                 string
	DisplayName              string
	Realm                    string // internal | external
	ActorKind                string // human | agent
	ContactName              *string
	ContactEmail             *string
	ContactPhone             *string
	Role                     string
	Status                   string
	MustChangePassword       bool
	InitialPasswordExpiresAt *time.Time
	CreatedVia               string
	CreatedAt                time.Time
}

// Banned reports whether the account is disabled.
func (a Account) Banned() bool { return a.Status == "banned" }

// Auth sources recorded on a snapshot.
const (
	AuthSourceSession = "session"
	AuthSourceToken   = "token"
	// AuthSourceChat marks a snapshot resolved from the chat_sessions Bearer
	// token (chat.fde2e.com login state). It is NOT a machine credential:
	// Machine() stays false so host-audience and scope checks treat it like a
	// user session, and only the surfaces that explicitly allow chat Bearer
	// (/api/me/attributes, /api/chat/*) accept it.
	AuthSourceChat = "chat"
)

// Token issuance sources (api_tokens.issued_via). The value records how a
// machine credential came to exist: self-service creation versus the CLI
// browser-approval exchange. Console-only admin operations accept the latter
// for admin accounts (the browser approval is an explicit admin consent), but
// never a self-service PAT.
const (
	IssuedViaSelfService = "self_service"
	IssuedViaCLI         = "cli"
)

// Snapshot is the resolved session plus its account snapshot.
type Snapshot struct {
	SessionID string
	AccountID string
	TokenHash string
	ExpiresAt time.Time
	// CreatedAt is when the browser session was authenticated. OIDC uses it as
	// the auth_time claim and to enforce max_age.
	CreatedAt time.Time
	// Audience is the session host audience (accounts | hive). Machine
	// credentials (chat/API tokens) leave it empty.
	Audience string
	Account  Account

	// AuthSource is "session" for browser cookies and "token" for machine
	// credentials (Authorization: Bearer / x-api-key).
	AuthSource string
	// TokenScopes carries the token's authorized scopes. It is nil for cookie
	// sessions, which are governed by the capability model instead.
	TokenScopes []string
	// TokenIssuedVia records the machine credential's issuance source
	// (IssuedViaSelfService / IssuedViaCLI). It stays empty for browser
	// sessions.
	TokenIssuedVia string
}

// Machine reports whether the request authenticated with a personal access
// token rather than a browser session.
func (s Snapshot) Machine() bool { return s.AuthSource == AuthSourceToken }

// HasScope reports whether a machine credential carries a scope. Browser
// sessions always pass; their authority is checked by capability gates.
func (s Snapshot) HasScope(scope string) bool {
	if !s.Machine() {
		return true
	}
	for _, got := range s.TokenScopes {
		if got == scope {
			return true
		}
	}
	return false
}

// Lookup resolves a raw cookie token to a live session and its account.
// It returns ErrInvalidSession when the token is absent, unknown or expired.
func (m *Manager) Lookup(ctx context.Context, rawToken string) (Snapshot, error) {
	if rawToken == "" || len(rawToken) > 128 {
		return Snapshot{}, ErrInvalidSession
	}
	return m.LookupByHash(ctx, HashToken(rawToken))
}

// LookupByHash resolves an already-hashed session token. Long-lived streams
// (SSE) use it to re-check revocation/expiry without retaining the raw token.
func (m *Manager) LookupByHash(ctx context.Context, tokenHash string) (Snapshot, error) {
	if m.q == nil {
		return Snapshot{}, ErrInvalidSession
	}
	if len(tokenHash) != 64 {
		return Snapshot{}, ErrInvalidSession
	}
	row, err := m.q.GetSessionByTokenHash(ctx, tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return Snapshot{}, ErrInvalidSession
	}
	if err != nil {
		return Snapshot{}, fmt.Errorf("session: lookup: %w", err)
	}

	snap := Snapshot{
		SessionID: row.ID,
		AccountID: row.AccountID,
		TokenHash: row.TokenHash,
		ExpiresAt: row.ExpiresAt.Time,
		CreatedAt: row.CreatedAt.Time,
		Audience:  row.Audience,
		Account: Account{
			ID:                       row.AccountID,
			Username:                 row.Username,
			DisplayName:              row.DisplayName,
			Realm:                    row.Realm,
			ActorKind:                row.ActorKind,
			Role:                     row.Role,
			Status:                   row.Status,
			MustChangePassword:       row.MustChangePassword,
			InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
			CreatedVia:               row.CreatedVia,
			CreatedAt:                row.AccountCreatedAt.Time,
		},
	}
	return snap, nil
}

// DeleteByHash removes the session row. found=false is returned when the row
// was already gone (idempotent logout).
func (m *Manager) DeleteByHash(ctx context.Context, q *sqlcgen.Queries, tokenHash string) (accountID string, found bool, err error) {
	if tokenHash == "" {
		return "", false, nil
	}
	accountID, err = q.DeleteSessionByTokenHash(ctx, tokenHash)
	if errors.Is(err, pgx.ErrNoRows) {
		return "", false, nil
	}
	if err != nil {
		return "", false, fmt.Errorf("session: delete: %w", err)
	}
	return accountID, true, nil
}

// Cookie serializes the Set-Cookie value for a freshly issued session.
func (m *Manager) Cookie(token string, expires time.Time) string {
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	return m.cookie(token, maxAge, expires)
}

// ClearCookie serializes a Set-Cookie value that removes the cookie.
func (m *Manager) ClearCookie() string {
	return m.cookie("", -1, time.Unix(1, 0))
}

func (m *Manager) cookie(value string, maxAge int, expires time.Time) string {
	c := &http.Cookie{
		Name:     CookieName,
		Value:    value,
		Path:     "/",
		MaxAge:   maxAge,
		Expires:  expires,
		HttpOnly: true,
		Secure:   m.secure,
		SameSite: http.SameSiteLaxMode,
	}
	return c.String()
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}
