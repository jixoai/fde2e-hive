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
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// CookieName is the browser cookie that carries the opaque session token.
const CookieName = "hive_session"

// AccountsCookieName is the browser cookie that carries the comma-separated
// list of mounted accounts session tokens (Google-style multi-account). The
// value holds only opaque tokens; account profile data is never stored here.
// It uses the same HttpOnly / SameSite=Lax / Path=/ / Secure attributes as
// CookieName.
const AccountsCookieName = "hive_accounts"

// MaxMountedAccounts bounds the mounted account list. When a new account is
// added beyond the limit the oldest entry (the tail of the list) is evicted.
const MaxMountedAccounts = 5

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

// InsertParamsForTokenLogin builds insert params for a session minted by
// POST /api/auth/token/exchange: the session records origin_token_id so every
// later request re-checks the token and caps scopes.
func InsertParamsForTokenLogin(p PreparedSession, accountID string, ip, userAgent *string, audience, originTokenID string) sqlcgen.InsertSessionParams {
	params := InsertParamsWithAudience(p, accountID, ip, userAgent, audience)
	if originTokenID != "" {
		id := originTokenID
		params.OriginTokenID = &id
	}
	return params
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
	// IssuedViaAttachment marks a token issued through an AI-employee
	// attachment (owner = the AI employee account, attachment_id set). It is
	// managed only through the attachment surface, never listed/revoked via
	// /api/tokens, and never admitted to requireAdminConsole.
	IssuedViaAttachment = "attachment"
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
	// (IssuedViaSelfService / IssuedViaCLI / IssuedViaAttachment). For a
	// token-login browser session it echoes the origin token's issuance source.
	TokenIssuedVia string
	// OriginTokenID is the api_tokens id behind a token-login browser session
	// (empty for password/SSO/Passkey sessions). The session is re-checked
	// against this token on every request and stays scope-capped.
	OriginTokenID string
}

// Machine reports whether the request authenticated with a personal access
// token rather than a browser session.
func (s Snapshot) Machine() bool { return s.AuthSource == AuthSourceToken }

// TokenSession reports whether the browser session was established by
// exchanging an API token (POST /api/auth/token/exchange).
func (s Snapshot) TokenSession() bool { return s.OriginTokenID != "" }

// Scoped reports whether the caller's authority is additionally capped by
// token scopes: machine credentials (Bearer/PAT/CLI) AND token-login browser
// sessions. Ordinary browser sessions always pass scope checks.
func (s Snapshot) Scoped() bool { return s.Machine() || s.TokenSession() }

// HasScope reports whether a scoped credential carries a scope. Browser
// password/SSO sessions always pass; their authority is checked by capability
// gates. Machine credentials and token-login sessions are scope-capped so a
// narrow token can never be amplified into a full browser session.
func (s Snapshot) HasScope(scope string) bool {
	if !s.Scoped() {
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
			ID:                 row.AccountID,
			Username:           row.Username,
			DisplayName:        row.DisplayName,
			Realm:              row.Realm,
			ActorKind:          row.ActorKind,
			Role:               row.Role,
			Status:             row.Status,
			MustChangePassword: row.MustChangePassword,
			// Token-login sessions are exempt from the forced password-change
			// gate: a token is not a password (Owner-decided default #1).
			InitialPasswordExpiresAt: timePtr(row.InitialPasswordExpiresAt),
			CreatedVia:               row.CreatedVia,
			CreatedAt:                row.AccountCreatedAt.Time,
		},
	}
	if row.OriginTokenID != "" {
		snap.OriginTokenID = row.OriginTokenID
		snap.TokenScopes = row.OriginTokenScopes
		if row.OriginTokenIssuedVia != nil {
			snap.TokenIssuedVia = *row.OriginTokenIssuedVia
		}
		if snap.Account.MustChangePassword {
			snap.Account.MustChangePassword = false
		}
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
	return m.cookie(CookieName, token, maxAge, expires)
}

// ClearCookie serializes a Set-Cookie value that removes the cookie.
func (m *Manager) ClearCookie() string {
	return m.cookie(CookieName, "", -1, time.Unix(1, 0))
}

// AccountsCookie serializes the hive_accounts Set-Cookie value carrying the
// mounted account token list. An empty list serializes a clearing cookie.
func (m *Manager) AccountsCookie(tokens []string, expires time.Time) string {
	encoded := EncodeAccountsCookie(tokens)
	if encoded == "" {
		return m.ClearAccountsCookie()
	}
	maxAge := int(time.Until(expires).Seconds())
	if maxAge < 1 {
		maxAge = 1
	}
	return m.cookie(AccountsCookieName, encoded, maxAge, expires)
}

// ClearAccountsCookie serializes a Set-Cookie value that removes hive_accounts.
func (m *Manager) ClearAccountsCookie() string {
	return m.cookie(AccountsCookieName, "", -1, time.Unix(1, 0))
}

func (m *Manager) cookie(name, value string, maxAge int, expires time.Time) string {
	c := &http.Cookie{
		Name:     name,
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

// --- Accounts cookie pure helpers (hive_accounts) ---------------------------
//
// The cookie value is a comma-separated list of opaque accounts session
// tokens ordered most-recently-active first. Characterization: it only ever
// contains tokens matching [A-Za-z0-9_-]; no account profile data is stored.

// validAccountToken reports whether a candidate token is safe to place in the
// comma-separated cookie value. Session tokens are base64url (unpadded
// 32-byte random), so only that alphabet plus the Lookup length bound is
// accepted.
func validAccountToken(token string) bool {
	if token == "" || len(token) > 128 {
		return false
	}
	for i := 0; i < len(token); i++ {
		c := token[i]
		switch {
		case c >= 'a' && c <= 'z', c >= 'A' && c <= 'Z', c >= '0' && c <= '9', c == '-', c == '_':
		default:
			return false
		}
	}
	return true
}

// ParseAccountsCookie splits a hive_accounts cookie value into tokens. Empty
// and malformed entries are ignored, duplicates are removed, and the result
// is capped at MaxMountedAccounts (the tail is the oldest mounted account).
func ParseAccountsCookie(raw string) []string {
	if strings.TrimSpace(raw) == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	seen := make(map[string]bool, len(parts))
	for _, part := range parts {
		token := strings.TrimSpace(part)
		if !validAccountToken(token) || seen[token] {
			continue
		}
		seen[token] = true
		out = append(out, token)
		if len(out) == MaxMountedAccounts {
			break
		}
	}
	return out
}

// EncodeAccountsCookie builds the hive_accounts cookie value from tokens. It
// normalizes the list (dedupe, sanitize, cap) so callers cannot write raw
// garbage into the cookie.
func EncodeAccountsCookie(tokens []string) string {
	if len(tokens) == 0 {
		return ""
	}
	return strings.Join(ParseAccountsCookie(strings.Join(tokens, ",")), ",")
}

// AppendAccountToken adds token at the front (most recently active) and
// returns the normalized list. Duplicates move to the front instead of being
// duplicated; adding beyond MaxMountedAccounts evicts the oldest tail entry.
func AppendAccountToken(tokens []string, token string) []string {
	if !validAccountToken(token) {
		return ParseAccountsCookie(strings.Join(tokens, ","))
	}
	cleaned := make([]string, 0, len(tokens)+1)
	cleaned = append(cleaned, token)
	for _, existing := range tokens {
		if existing == token || !validAccountToken(existing) {
			continue
		}
		cleaned = append(cleaned, existing)
	}
	if len(cleaned) > MaxMountedAccounts {
		cleaned = cleaned[:MaxMountedAccounts]
	}
	return cleaned
}

// RemoveAccountToken drops token from the mounted list, preserving the others.
func RemoveAccountToken(tokens []string, token string) []string {
	if len(tokens) == 0 {
		return nil
	}
	out := make([]string, 0, len(tokens))
	for _, existing := range ParseAccountsCookie(strings.Join(tokens, ",")) {
		if existing == token {
			continue
		}
		out = append(out, existing)
	}
	return out
}

// MoveToFront moves token to the front of the mounted list (adding it when
// absent), normalizing dedupe and the MaxMountedAccounts cap.
func MoveToFront(tokens []string, token string) []string {
	return AppendAccountToken(tokens, token)
}

func timePtr(t pgtype.Timestamptz) *time.Time {
	if !t.Valid {
		return nil
	}
	v := t.Time
	return &v
}
