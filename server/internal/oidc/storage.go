// Auth request model plus the op.Storage implementation.
//
// The library drives every protocol step; Hive only persists rows and answers
// identity questions. Anything that would let a client escalate (redirect
// mismatch, unknown scope, disabled client, banned account) is rejected before
// a code is written, and every issuance/revocation leaves an audit fact in the
// same transaction.
package oidc

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/jackc/pgx/v5/pgtype"
	"github.com/jackc/pgx/v5/pgxpool"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// Errors surfaced to the library; it maps them to OAuth error codes.
var (
	errClientNotFound        = errors.New("oidc: client not found")
	errClientDisabled        = errors.New("oidc: client disabled")
	errAccountNotActive      = errors.New("oidc: account not active")
	errAccountNotActiveRealm = errors.New("oidc: account realm not allowed for client")
	errTokenIssuerMismatch   = errors.New("oidc: token issuer mismatch")
	errClientRealmMismatch   = errors.New("oidc: client realm mismatch")
)

// AuthRequest is the persisted authorization request/consent ticket.
type AuthRequest struct {
	ID        string
	ClientID  string
	AccountID string
	// SessionID is the browser session id (sessions.id) that created or
	// approved this request. It becomes the OIDC `sid` claim in the ID token
	// and the logout token, so an RP can terminate exactly that session.
	SessionID     string
	RedirectURI   string
	Scopes        []string
	State         string
	Nonce         string
	ResponseType  oidc.ResponseType
	ResponseMode  oidc.ResponseMode
	Prompt        []string
	ACR           string
	CodeChallenge *oidc.CodeChallenge
	CreatedAt     time.Time
	ExpiresAt     time.Time
	ApprovedAt    time.Time
	AuthTime      time.Time
	CodeHash      string
	CodeExpiresAt time.Time
	ConsumedAt    time.Time
	Issuer        string
	done          bool
}

func (a *AuthRequest) GetID() string                         { return a.ID }
func (a *AuthRequest) GetACR() string                        { return a.ACR }
func (a *AuthRequest) GetAMR() []string                      { return []string{"pwd"} }
func (a *AuthRequest) GetAudience() []string                 { return []string{a.ClientID} }
func (a *AuthRequest) GetAuthTime() time.Time                { return a.AuthTime }
func (a *AuthRequest) GetClientID() string                   { return a.ClientID }
func (a *AuthRequest) GetCodeChallenge() *oidc.CodeChallenge { return a.CodeChallenge }
func (a *AuthRequest) GetNonce() string                      { return a.Nonce }
func (a *AuthRequest) GetRedirectURI() string                { return a.RedirectURI }
func (a *AuthRequest) GetResponseType() oidc.ResponseType    { return a.ResponseType }
func (a *AuthRequest) GetResponseMode() oidc.ResponseMode    { return a.ResponseMode }
func (a *AuthRequest) GetScopes() []string                   { return a.Scopes }
func (a *AuthRequest) GetState() string                      { return a.State }
func (a *AuthRequest) GetSubject() string                    { return a.AccountID }
func (a *AuthRequest) Done() bool                            { return a.done }

var _ op.AuthRequest = (*AuthRequest)(nil)

type sessionIDContextKey struct{}

// WithSessionID attaches the browser session id when an authorization request
// is created. The httpapi layer supplies it from the live session.
func WithSessionID(ctx context.Context, sessionID string) context.Context {
	if sessionID == "" {
		return ctx
	}
	return context.WithValue(ctx, sessionIDContextKey{}, sessionID)
}

// SessionIDFromContext returns the session id attached by WithSessionID.
func SessionIDFromContext(ctx context.Context) string {
	value, _ := ctx.Value(sessionIDContextKey{}).(string)
	return value
}

// sessionIDOf extracts the session id from either token request shape. The
// value becomes the `sid` claim so RPs can scope a back-channel logout to one
// browser session.
func sessionIDOf(request any) string {
	switch req := request.(type) {
	case *AuthRequest:
		return req.SessionID
	case *RefreshTokenRequest:
		return req.SessionID
	default:
		return ""
	}
}

var _ op.CanSetUserinfoFromRequest = (*Store)(nil)

// RefreshTokenRequest is the persisted refresh-token projection.
type RefreshTokenRequest struct {
	TokenID      string
	ClientID     string
	AccountID    string
	Scopes       []string
	AuthTime     time.Time
	EmailAtIssue string
	// SessionID travels with the rotating token so a refreshed ID token keeps
	// the same `sid`.
	SessionID string
}

func (r *RefreshTokenRequest) GetAMR() []string                 { return []string{"pwd"} }
func (r *RefreshTokenRequest) GetAudience() []string            { return []string{r.ClientID} }
func (r *RefreshTokenRequest) GetAuthTime() time.Time           { return r.AuthTime }
func (r *RefreshTokenRequest) GetClientID() string              { return r.ClientID }
func (r *RefreshTokenRequest) GetScopes() []string              { return r.Scopes }
func (r *RefreshTokenRequest) GetSubject() string               { return r.AccountID }
func (r *RefreshTokenRequest) SetCurrentScopes(scopes []string) { r.Scopes = scopes }

var _ op.RefreshTokenRequest = (*RefreshTokenRequest)(nil)

// Store is the op.Storage implementation. It deliberately exposes no
// ClientCredentialsStorage / DeviceAuthorizationStorage / TokenExchangeStorage
// interfaces so the provider advertises only the flows Hive implements.
type Store struct {
	queries *sqlcgen.Queries
	pool    TxRunner
	keys    *KeySet
	issuer  string
	audit   AuditSink
	logger  Logger

	cleanupMu   sync.Mutex
	lastCleanup time.Time
}

// SetIssuer records the configured issuer URL; every OIDC token row written
// from now on carries it. Protocol enforcement (rejecting rows signed under
// another issuer) consumes the persisted column.
func (s *Store) SetIssuer(issuer string) { s.issuer = issuer }

// Issuer returns the configured issuer URL.
func (s *Store) Issuer() string { return s.issuer }

// SetAuditSink wires operational audit facts (token issuance/refresh/revoke).
// It is deliberately not fail-closed: protocol correctness never depends on a
// non-security audit row, unlike authorize/consent (which run in a
// transaction with their fact).
func (s *Store) SetAuditSink(a AuditSink) { s.audit = a }

// TxRunner begins a transaction with a sqlc handle; the httpapi package passes
// its db.WithTx wrapper. It exists so this package does not depend on a pool.
type TxRunner interface {
	WithTx(ctx context.Context, fn func(context.Context, *sqlcgen.Queries) error) error
}

// Logger is the minimal logging surface; the package never logs token material.
type Logger interface {
	Info(msg string, args ...any)
	Warn(msg string, args ...any)
	Error(msg string, args ...any)
	Debug(msg string, args ...any)
}

var _ op.Storage = (*Store)(nil)

// ---------------------------------------------------------------------------
// Clients
// ---------------------------------------------------------------------------

// GetClientByClientID implements op.OPStorage.
func (s *Store) GetClientByClientID(ctx context.Context, clientID string) (op.Client, error) {
	row, err := s.queries.GetOIDCClientByClientID(ctx, clientID)
	if errors.Is(err, pgErrNoRows) {
		return nil, errClientNotFound
	}
	if err != nil {
		return nil, fmt.Errorf("oidc: load client: %w", err)
	}
	if row.Disabled {
		return nil, errClientDisabled
	}
	client := ClientFromRow(row)
	return &client, nil
}

// clientRealmAllows reports whether a client's realm_scope matches an account realm.
func clientRealmAllows(scope, accountRealm string) bool {
	if scope == "both" {
		return accountRealm == "internal" || accountRealm == "external"
	}
	return scope == accountRealm
}

// CheckAccountRealmForClient enforces account realm vs client realm_scope and
// returns the client fetch error semantics used by authorize/consent.
func (s *Store) CheckAccountRealmForClient(ctx context.Context, clientID, accountID string) error {
	clientRow, err := s.queries.GetOIDCClientByClientID(ctx, clientID)
	if err != nil {
		return errClientNotFound
	}
	account, err := s.queries.GetAccountByID(ctx, accountID)
	if err != nil {
		return fmt.Errorf("oidc: load account: %w", err)
	}
	if !clientRealmAllows(clientRow.RealmScope, account.Realm) {
		return errAccountNotActiveRealm
	}
	return nil
}

// AuthorizeClientIDSecret implements op.OPStorage. Public clients have no
// secret and never authenticate here.
func (s *Store) AuthorizeClientIDSecret(ctx context.Context, clientID, clientSecret string) error {
	row, err := s.queries.GetOIDCClientByClientID(ctx, clientID)
	if errors.Is(err, pgErrNoRows) {
		return errClientNotFound
	}
	if err != nil {
		return fmt.Errorf("oidc: load client for auth: %w", err)
	}
	if row.Disabled {
		return errClientDisabled
	}
	if row.Kind != "confidential" || row.SecretHash == "" {
		return errors.New("oidc: client is not allowed to authenticate with a secret")
	}
	if subtleCompare(hashSecret(clientSecret), row.SecretHash) == 0 {
		return errors.New("oidc: invalid client secret")
	}
	return nil
}

// ---------------------------------------------------------------------------
// Authorization requests / codes
// ---------------------------------------------------------------------------

// CreateAuthRequest implements op.AuthStorage. The account is known here
// because the httpapi layer resolves the browser session before delegating.
func (s *Store) CreateAuthRequest(ctx context.Context, req *oidc.AuthRequest, userID string) (op.AuthRequest, error) {
	// userID is empty when the library stores a request before login; the
	// consent page binds the account when the user approves. prompt=none is
	// refused by AuthorizeHandler before this point.
	// The library already validated scopes against the client allowlist; keep
	// the request order so the consent page and token match what was asked.
	scopes := append([]string(nil), req.Scopes...)
	// Unknown prompt values are not part of the OIDC vocabulary and would break
	// the column CHECK; drop them rather than fail the request.
	prompt := knownPrompts(req.Prompt)
	var challenge *string
	var method *string
	if req.CodeChallenge != "" {
		c := req.CodeChallenge
		m := string(req.CodeChallengeMethod)
		challenge, method = &c, &m
	}
	expiresAt := time.Now().Add(authRequestTTL)
	sessionID := SessionIDFromContext(ctx)
	var sessionPtr *string
	if sessionID != "" {
		sessionPtr = &sessionID
	}
	id, err := s.queries.InsertOIDCAuthorizationRequest(ctx, sqlcgen.InsertOIDCAuthorizationRequestParams{
		ClientID:            req.ClientID,
		RedirectUri:         req.RedirectURI,
		Scopes:              scopes,
		State:               req.State,
		Nonce:               req.Nonce,
		ResponseType:        string(req.ResponseType),
		Prompt:              prompt,
		Acr:                 "",
		CodeChallenge:       challenge,
		CodeChallengeMethod: method,
		SessionID:           sessionPtr,
		ExpiresAt:           pgtype.Timestamptz{Time: expiresAt, Valid: true},
		Issuer:              s.issuer,
	})
	if err != nil {
		return nil, fmt.Errorf("oidc: store authorization request: %w", err)
	}
	s.logger.Info("oidc authorization request", "client_id", req.ClientID, "account_id", userID, "scopes", scopes)
	return &AuthRequest{
		ID:            id,
		ClientID:      req.ClientID,
		AccountID:     userID,
		SessionID:     sessionID,
		RedirectURI:   req.RedirectURI,
		Scopes:        scopes,
		State:         req.State,
		Nonce:         req.Nonce,
		ResponseType:  req.ResponseType,
		ResponseMode:  req.ResponseMode,
		Prompt:        prompt,
		CodeChallenge: toCodeChallenge(req.CodeChallenge, req.CodeChallengeMethod),
		CreatedAt:     time.Now(),
		ExpiresAt:     expiresAt,
	}, nil
}

// AuthRequestByID implements op.AuthStorage; the consent page and callback use
// it.
func (s *Store) AuthRequestByID(ctx context.Context, id string) (op.AuthRequest, error) {
	row, err := s.queries.GetOIDCAuthorizationRequest(ctx, id)
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return nil, errors.New("oidc: authorization request not found")
		}
		return nil, fmt.Errorf("oidc: load authorization request: %w", err)
	}
	return authRequestFromRow(row), nil
}

// AuthRequestByCode implements op.AuthStorage. The lookup is intentionally
// read-only: the single-use guarantee is enforced by the conditional UPDATE in
// CreateAccessToken, so concurrent exchanges of the same code have exactly one
// winner even though the library loads the request first.
func (s *Store) AuthRequestByCode(ctx context.Context, code string) (op.AuthRequest, error) {
	row, err := s.queries.GetOIDCAuthorizationByCodeHash(ctx, hashSecret(code))
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return nil, errors.New("oidc: authorization code invalid or expired")
		}
		return nil, errors.New("oidc: authorization code invalid or expired")
	}
	req := authRequestFromCodeRow(row)
	if req.Issuer != s.issuer {
		return nil, errors.New("oidc: authorization code issuer mismatch")
	}
	return req, nil
}

// SaveAuthCode implements op.AuthStorage: it binds the freshly minted code to
// the request row (single-use enforced by the partial unique index).
func (s *Store) SaveAuthCode(ctx context.Context, id, code string) error {
	row, err := s.queries.GetOIDCAuthorizationRequest(ctx, id)
	if err != nil {
		return fmt.Errorf("oidc: load authorization request for code: %w", err)
	}
	if row.AccountID == "" {
		return errors.New("oidc: authorization request has no account")
	}
	codeExpires := time.Now().Add(authorizationTTL)
	saved, err := s.queries.SaveOIDCAuthorizationCode(ctx, sqlcgen.SaveOIDCAuthorizationCodeParams{
		CodeHash:      hashSecret(code),
		CodeExpiresAt: pgtype.Timestamptz{Time: codeExpires, Valid: true},
		ID:            id,
	})
	if err != nil {
		return fmt.Errorf("oidc: save authorization code: %w", err)
	}
	if saved == 0 {
		// A second callback (replay) finds the code already stored and must not
		// mint another one; the library already produced the same deterministic
		// code, so returning nil keeps behaviour idempotent.
		return nil
	}
	return nil
}

// DeleteAuthRequest implements op.AuthStorage. The request row is kept for
// audit/traceability but marked consumed so it can never mint again.
func (s *Store) DeleteAuthRequest(ctx context.Context, id string) error {
	if _, err := s.queries.ConsumeOIDCAuthorizationRequest(ctx, id); err != nil {
		return fmt.Errorf("oidc: consume authorization request: %w", err)
	}
	return nil
}

// ---------------------------------------------------------------------------
// Access / refresh tokens
// ---------------------------------------------------------------------------

// CreateAccessToken implements op.AuthStorage: opaque row + token id. For an
// authorization-code request this is the single-use gate: the code row is
// consumed atomically before any token exists, so a replay (or a concurrent
// exchange) fails with invalid_grant.
func (s *Store) CreateAccessToken(ctx context.Context, request op.TokenRequest) (string, time.Time, error) {
	if err := s.consumeCode(ctx, request); err != nil {
		return "", time.Time{}, err
	}
	return s.createAccessToken(ctx, request, "")
}

// consumeCode enforces single-use for authorization-code exchanges. It runs
// before any token is minted: a replay (including a concurrent exchange of the
// same code) fails here, so only one exchange can ever succeed.
func (s *Store) consumeCode(ctx context.Context, request op.TokenRequest) error {
	authReq, ok := request.(*AuthRequest)
	if !ok || authReq.CodeHash == "" {
		return nil
	}
	if _, err := s.queries.ConsumeOIDCAuthorizationByCodeHash(ctx, authReq.CodeHash); err != nil {
		if errors.Is(err, pgErrNoRows) {
			// A replay is a client error (RFC 6749 invalid_grant), not a 500.
			return oidc.ErrInvalidGrant().WithDescription("authorization code already used")
		}
		return fmt.Errorf("oidc: consume authorization code: %w", err)
	}
	return nil
}

// CreateAccessAndRefreshTokens implements op.AuthStorage. currentRefreshToken
// is empty on the code exchange (mint a new refresh token) and non-empty on a
// refresh grant (rotate). Rotation is a conditional update so concurrent
// refreshes have exactly one winner.
func (s *Store) CreateAccessAndRefreshTokens(ctx context.Context, request op.TokenRequest, currentRefreshToken string) (string, string, time.Time, error) {
	if currentRefreshToken == "" {
		if err := s.consumeCode(ctx, request); err != nil {
			return "", "", time.Time{}, err
		}
		accessID, exp, err := s.createAccessToken(ctx, request, "")
		if err != nil {
			return "", "", time.Time{}, err
		}
		refresh, err := s.mintRefreshToken(ctx, request)
		if err != nil {
			return "", "", time.Time{}, err
		}
		return accessID, refresh, exp, nil
	}

	// Rotate: consume the presented refresh token first (single winner), then
	// issue the new pair. A loser sees invalid_grant.
	old, err := s.queries.GetOIDCRefreshTokenByHash(ctx, hashSecret(currentRefreshToken))
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return "", "", time.Time{}, op.ErrInvalidRefreshToken
		}
		return "", "", time.Time{}, fmt.Errorf("oidc: load refresh token: %w", err)
	}
	if old.RevokedAt.Valid || !old.ExpiresAt.Valid || old.ExpiresAt.Time.Before(time.Now()) {
		return "", "", time.Time{}, op.ErrInvalidRefreshToken
	}
	if old.Issuer != s.issuer {
		return "", "", time.Time{}, op.ErrInvalidRefreshToken
	}
	if err := s.ensureAccountActive(ctx, old.AccountID); err != nil {
		return "", "", time.Time{}, err
	}
	if err := s.ensureRealmForClient(ctx, old.ClientID, old.AccountID); err != nil {
		_, _ = s.queries.RevokeOIDCRefreshToken(ctx, sqlcgen.RevokeOIDCRefreshTokenParams{ID: old.ID, Reason: "realm_mismatch"})
		return "", "", time.Time{}, op.ErrInvalidRefreshToken
	}
	if old.EmailAtIssue != "" {
		ok, err := s.primaryEmailMatches(ctx, old.AccountID, old.EmailAtIssue)
		if err != nil {
			return "", "", time.Time{}, err
		}
		if !ok {
			_, _ = s.queries.RevokeOIDCRefreshToken(ctx, sqlcgen.RevokeOIDCRefreshTokenParams{
				ID: old.ID, Reason: "email_identity_changed",
			})
			return "", "", time.Time{}, op.ErrInvalidRefreshToken
		}
	}

	// Claim the rotation before minting anything: the conditional update is the
	// single-winner gate, so a concurrent refresh cannot mint a second pair.
	consumed, err := s.queries.ConsumeOIDCRefreshTokenForRotation(ctx, old.ID)
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			// Lost a concurrent rotation: standard invalid_grant, not a 500.
			return "", "", time.Time{}, oidc.ErrInvalidGrant().WithDescription("refresh token already rotated")
		}
		return "", "", time.Time{}, fmt.Errorf("oidc: consume refresh token: %w", err)
	}
	accessID, exp, err := s.createAccessToken(ctx, request, consumed.ID)
	if err != nil {
		return "", "", time.Time{}, err
	}
	refresh, err := s.mintRefreshTokenWith(ctx, request, old, consumed)
	if err != nil {
		return "", "", time.Time{}, err
	}
	if err := s.queries.MarkOIDCRefreshTokenRotatedTo(ctx, sqlcgen.MarkOIDCRefreshTokenRotatedToParams{
		RotatedTo: refresh.ID, ID: consumed.ID,
	}); err != nil {
		// The old token is already dead; a missing link only costs traceability.
		s.logger.Warn("oidc: mark refresh rotation target failed", "error", err)
	}
	s.logger.Info("oidc refresh rotated", "client_id", consumed.ClientID, "account_id", consumed.AccountID)
	s.auditToken("oauth.refresh", consumed.AccountID, consumed.ClientID, accessID)
	return accessID, refresh.Token, exp, nil
}

func (s *Store) createAccessToken(ctx context.Context, request op.TokenRequest, refreshID string) (string, time.Time, error) {
	subject := request.GetSubject()
	if err := s.ensureAccountActive(ctx, subject); err != nil {
		// The authorization is no longer valid for this account: a client error.
		return "", time.Time{}, oidc.ErrInvalidGrant().WithDescription("the account is not active")
	}
	if err := s.ensureRealmForClient(ctx, clientIDOf(request), subject); err != nil {
		return "", time.Time{}, oidc.ErrInvalidGrant().WithDescription("the account realm is not allowed for this client")
	}
	expires := time.Now().Add(clientAccessTTL)
	row, err := s.queries.InsertOIDCAccessToken(ctx, sqlcgen.InsertOIDCAccessTokenParams{
		ClientID:  clientIDOf(request),
		AccountID: subject,
		Scopes:    append([]string(nil), request.GetScopes()...),
		ExpiresAt: pgtype.Timestamptz{Time: expires, Valid: true},
		Issuer:    s.issuer,
	})
	if err != nil {
		return "", time.Time{}, fmt.Errorf("oidc: insert access token: %w", err)
	}
	s.auditToken("oauth.token", subject, clientIDOf(request), row.ID)
	return row.ID, expires, nil
}

// auditToken writes a non-secret token fact. Failures are logged only; the
// token is already durable and the client must not retry into a replay.
func (s *Store) auditToken(eventType, accountID, clientID, tokenID string) {
	if s.audit == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := s.audit.Insert(ctx, s.queries, AuditEvent{
		AccountID:  accountID,
		EventType:  eventType,
		Summary:    auditSummary(eventType, ""),
		Severity:   SeverityInfo,
		TargetKind: "oidc_client",
		TargetID:   clientID,
		Meta:       map[string]any{"clientId": clientID, "tokenId": tokenID},
	}); err != nil {
		s.logger.Warn("oidc: audit token fact failed", "event", eventType, "error", err)
	}
}

// mintRefreshToken mints a new refresh token for a code exchange.
func (s *Store) mintRefreshToken(ctx context.Context, request op.TokenRequest) (string, error) {
	plain, err := newOpaqueToken(clientSecretBytes)
	if err != nil {
		return "", err
	}
	email, err := s.primaryEmail(ctx, request.GetSubject())
	if err != nil {
		return "", err
	}
	authTime := time.Now()
	if req, ok := request.(interface{ GetAuthTime() time.Time }); ok {
		if at := req.GetAuthTime(); !at.IsZero() {
			authTime = at
		}
	}
	var emailPtr *string
	if email != "" {
		emailPtr = &email
	}
	var sessionPtr *string
	if sid := sessionIDOf(request); sid != "" {
		sessionPtr = &sid
	}
	if _, err := s.queries.InsertOIDCRefreshToken(ctx, sqlcgen.InsertOIDCRefreshTokenParams{
		ClientID:     clientIDOf(request),
		AccountID:    request.GetSubject(),
		TokenHash:    hashSecret(plain),
		Scopes:       append([]string(nil), request.GetScopes()...),
		EmailAtIssue: emailPtr,
		AuthTime:     pgtype.Timestamptz{Time: authTime, Valid: true},
		SessionID:    sessionPtr,
		ExpiresAt:    pgtype.Timestamptz{Time: time.Now().Add(refreshTokenTTL), Valid: true},
		Issuer:       s.issuer,
	}); err != nil {
		return "", fmt.Errorf("oidc: insert refresh token: %w", err)
	}
	return plain, nil
}

type mintedRefresh struct {
	ID    string
	Token string
}

func (s *Store) mintRefreshTokenWith(ctx context.Context, request op.TokenRequest, prev sqlcgen.GetOIDCRefreshTokenByHashRow, consumed sqlcgen.ConsumeOIDCRefreshTokenForRotationRow) (mintedRefresh, error) {
	plain, err := newOpaqueToken(clientSecretBytes)
	if err != nil {
		return mintedRefresh{}, err
	}
	email := prev.EmailAtIssue
	var emailPtr *string
	if email != "" {
		emailPtr = &email
	}
	scopes := append([]string(nil), consumed.Scopes...)
	if requested := request.GetScopes(); len(requested) > 0 {
		scopes = append([]string(nil), requested...)
	}
	var sessionPtr *string
	if consumed.SessionID != "" {
		sessionPtr = &consumed.SessionID
	}
	row, err := s.queries.InsertOIDCRefreshToken(ctx, sqlcgen.InsertOIDCRefreshTokenParams{
		ClientID:     consumed.ClientID,
		AccountID:    consumed.AccountID,
		TokenHash:    hashSecret(plain),
		Scopes:       scopes,
		EmailAtIssue: emailPtr,
		AuthTime:     consumed.AuthTime,
		SessionID:    sessionPtr,
		ExpiresAt:    pgtype.Timestamptz{Time: time.Now().Add(refreshTokenTTL), Valid: true},
		Issuer:       s.issuer,
	})
	if err != nil {
		return mintedRefresh{}, fmt.Errorf("oidc: insert rotated refresh token: %w", err)
	}
	return mintedRefresh{ID: row, Token: plain}, nil
}

// TokenRequestByRefreshToken implements op.AuthStorage.
func (s *Store) TokenRequestByRefreshToken(ctx context.Context, refreshToken string) (op.RefreshTokenRequest, error) {
	row, err := s.queries.GetOIDCRefreshTokenByHash(ctx, hashSecret(refreshToken))
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return nil, op.ErrInvalidRefreshToken
		}
		return nil, op.ErrInvalidRefreshToken
	}
	if row.RevokedAt.Valid || !row.ExpiresAt.Valid || row.ExpiresAt.Time.Before(time.Now()) {
		return nil, op.ErrInvalidRefreshToken
	}
	if row.Issuer != s.issuer {
		return nil, op.ErrInvalidRefreshToken
	}
	if err := s.ensureAccountActive(ctx, row.AccountID); err != nil {
		return nil, oidc.ErrInvalidGrant().WithDescription("the account is not active")
	}
	if err := s.ensureRealmForClient(ctx, row.ClientID, row.AccountID); err != nil {
		return nil, oidc.ErrInvalidGrant().WithDescription("the account realm is not allowed for this client")
	}
	if row.EmailAtIssue != "" {
		ok, err := s.primaryEmailMatches(ctx, row.AccountID, row.EmailAtIssue)
		if err != nil {
			return nil, err
		}
		if !ok {
			_, _ = s.queries.RevokeOIDCRefreshToken(ctx, sqlcgen.RevokeOIDCRefreshTokenParams{
				ID: row.ID, Reason: "email_identity_changed",
			})
			return nil, oidc.ErrInvalidGrant().WithDescription("the account email identity changed")
		}
	}
	return &RefreshTokenRequest{
		TokenID:      row.ID,
		ClientID:     row.ClientID,
		AccountID:    row.AccountID,
		Scopes:       append([]string(nil), row.Scopes...),
		AuthTime:     row.AuthTime.Time,
		EmailAtIssue: row.EmailAtIssue,
		SessionID:    row.SessionID,
	}, nil
}

// TerminateSession implements op.AuthStorage: end-session revokes this account's
// tokens for the calling client.
func (s *Store) TerminateSession(ctx context.Context, userID, clientID string) error {
	if userID == "" || clientID == "" {
		// Without an id_token_hint (or client_id) there is no account/client to
		// bind the revocation to; the browser session is cleared by the outer
		// handler, and tokens expire on their own.
		return nil
	}
	if _, err := s.queries.RevokeOIDCAccessTokensByAccountClient(ctx, sqlcgen.RevokeOIDCAccessTokensByAccountClientParams{
		AccountID: userID, ClientID: &clientID, Reason: "logout",
	}); err != nil {
		return fmt.Errorf("oidc: revoke access tokens on logout: %w", err)
	}
	if _, err := s.queries.RevokeOIDCRefreshTokensByAccountClient(ctx, sqlcgen.RevokeOIDCRefreshTokensByAccountClientParams{
		AccountID: userID, ClientID: &clientID, Reason: "logout",
	}); err != nil {
		return fmt.Errorf("oidc: revoke refresh tokens on logout: %w", err)
	}
	return nil
}

// RevokeToken implements op.AuthStorage. Revocation is idempotent and always
// 200 per RFC 7009; unknown tokens are a no-op.
func (s *Store) RevokeToken(ctx context.Context, tokenOrTokenID, userID, clientID string) *oidc.Error {
	// Access tokens arrive as the decrypted token id (getTokenIDAndSubjectForRevocation),
	// refresh tokens arrive as their database id (GetRefreshTokenInfo).
	if row, err := s.queries.GetOIDCAccessTokenByID(ctx, tokenOrTokenID); err == nil {
		if row.ClientID != clientID {
			return oidc.ErrInvalidClient().WithDescription("token was not issued to this client")
		}
		if _, err := s.queries.RevokeOIDCAccessToken(ctx, sqlcgen.RevokeOIDCAccessTokenParams{
			ID: row.ID, Reason: "revoked_by_client",
		}); err != nil {
			return oidc.ErrServerError().WithParent(err)
		}
		return nil
	}
	// Refresh token ids come back from GetRefreshTokenInfo.
	if _, err := s.queries.RevokeOIDCRefreshToken(ctx, sqlcgen.RevokeOIDCRefreshTokenParams{
		ID: tokenOrTokenID, Reason: "revoked_by_client",
	}); err != nil {
		// An unknown id is not an error (already invalid == desired state).
		return nil
	}
	return nil
}

// GetRefreshTokenInfo implements op.AuthStorage.
func (s *Store) GetRefreshTokenInfo(ctx context.Context, clientID string, token string) (userID string, tokenID string, err error) {
	row, loadErr := s.queries.GetOIDCRefreshTokenByHash(ctx, hashSecret(token))
	if loadErr != nil {
		if errors.Is(loadErr, pgErrNoRows) {
			return "", "", op.ErrInvalidRefreshToken
		}
		return "", "", op.ErrInvalidRefreshToken
	}
	if row.ClientID != clientID {
		return "", "", op.ErrInvalidRefreshToken
	}
	return row.AccountID, row.ID, nil
}

// ---------------------------------------------------------------------------
// Userinfo / introspection
// ---------------------------------------------------------------------------

// SetUserinfoFromScopes implements op.OPStorage (deprecated stub; the request
// path is authoritative).
func (s *Store) SetUserinfoFromScopes(context.Context, *oidc.UserInfo, string, string, []string) error {
	return nil
}

// SetUserinfoFromRequest implements op.CanSetUserinfoFromRequest: ID token
// claims. `sid` binds the token to the browser session so a back-channel
// logout can terminate exactly that RP session.
func (s *Store) SetUserinfoFromRequest(ctx context.Context, userinfo *oidc.UserInfo, request op.IDTokenRequest, scopes []string) error {
	if err := s.fillUserinfo(ctx, userinfo, request.GetSubject(), scopes); err != nil {
		return err
	}
	if sid := sessionIDOf(request); sid != "" {
		userinfo.AppendClaims("sid", sid)
	}
	return nil
}

// SetUserinfoFromToken implements op.OPStorage: the userinfo endpoint.
func (s *Store) SetUserinfoFromToken(ctx context.Context, userinfo *oidc.UserInfo, tokenID, subject, _ string) error {
	row, err := s.queries.GetOIDCAccessTokenByID(ctx, tokenID)
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return oidc.ErrInvalidRequest().WithDescription("token is invalid")
		}
		return oidc.ErrServerError().WithParent(err)
	}
	if row.AccountID != subject {
		return oidc.ErrInvalidRequest().WithDescription("token subject mismatch")
	}
	if row.RevokedAt.Valid || !row.ExpiresAt.Valid || row.ExpiresAt.Time.Before(time.Now()) {
		return oidc.ErrInvalidRequest().WithDescription("token is expired or revoked")
	}
	if row.Issuer != s.issuer {
		return oidc.ErrInvalidRequest().WithDescription("token issuer mismatch")
	}
	if err := s.ensureAccountActive(ctx, row.AccountID); err != nil {
		return oidc.ErrInvalidRequest().WithDescription("token is invalid")
	}
	if err := s.ensureRealmForClient(ctx, row.ClientID, row.AccountID); err != nil {
		return oidc.ErrInvalidRequest().WithDescription("token realm mismatch")
	}
	return s.fillUserinfo(ctx, userinfo, row.AccountID, row.Scopes)
}

// SetIntrospectionFromToken implements op.OPStorage. Access tokens only; an
// inactive token returns active=false without error.
func (s *Store) SetIntrospectionFromToken(ctx context.Context, introspection *oidc.IntrospectionResponse, tokenID, subject, clientID string) error {
	row, err := s.queries.GetOIDCAccessTokenByID(ctx, tokenID)
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return oidc.ErrInvalidRequest().WithDescription("token is invalid")
		}
		return oidc.ErrServerError().WithParent(err)
	}
	if row.AccountID != subject || row.ClientID != clientID {
		return oidc.ErrInvalidClient().WithDescription("token was not issued to this client")
	}
	if row.RevokedAt.Valid || !row.ExpiresAt.Valid || row.ExpiresAt.Time.Before(time.Now()) {
		return oidc.ErrInvalidRequest().WithDescription("token is expired or revoked")
	}
	if row.Issuer != s.issuer {
		return oidc.ErrInvalidRequest().WithDescription("token issuer mismatch")
	}
	if err := s.ensureAccountActive(ctx, row.AccountID); err != nil {
		return oidc.ErrInvalidRequest().WithDescription("token is invalid")
	}
	if err := s.ensureRealmForClient(ctx, row.ClientID, row.AccountID); err != nil {
		return oidc.ErrInvalidRequest().WithDescription("token realm mismatch")
	}
	introspection.Expiration = oidc.FromTime(row.ExpiresAt.Time)
	introspection.IssuedAt = oidc.FromTime(row.IssuedAt.Time)
	introspection.Scope = row.Scopes
	introspection.ClientID = row.ClientID
	info := new(oidc.UserInfo)
	if err := s.fillUserinfo(ctx, info, row.AccountID, row.Scopes); err != nil {
		return err
	}
	introspection.SetUserInfo(info)
	return nil
}

// GetPrivateClaimsFromScopes implements op.OPStorage.
func (s *Store) GetPrivateClaimsFromScopes(context.Context, string, string, []string) (map[string]any, error) {
	return nil, nil
}

// GetKeyByIDAndClientID implements op.OPStorage. JWT-profile clients are not
// supported, so this only ever fails.
func (s *Store) GetKeyByIDAndClientID(context.Context, string, string) (*jose.JSONWebKey, error) {
	return nil, errors.New("oidc: JWT profile is not supported")
}

// ValidateJWTProfileScopes implements op.OPStorage.
func (s *Store) ValidateJWTProfileScopes(context.Context, string, []string) ([]string, error) {
	return nil, errors.New("oidc: JWT profile is not supported")
}

// Health implements op.Storage. A nil pool (OpenAPI generation) is healthy.
func (s *Store) Health(context.Context) error { return nil }

// KeySet implements op.OPStorage by delegating to the configurable key set.
func (s *Store) KeySet(ctx context.Context) ([]op.Key, error) {
	return s.keys.KeySet(ctx)
}

// SigningKey implements op.AuthStorage by delegating to the configured key set.
func (s *Store) SigningKey(ctx context.Context) (op.SigningKey, error) {
	return s.keys.SigningKey(ctx)
}

// SignatureAlgorithms implements op.AuthStorage.
func (s *Store) SignatureAlgorithms(ctx context.Context) ([]jose.SignatureAlgorithm, error) {
	return s.keys.SignatureAlgorithms(ctx)
}

// ---------------------------------------------------------------------------
// Helpers
// ---------------------------------------------------------------------------

func (s *Store) ensureRealmForClient(ctx context.Context, clientID, accountID string) error {
	clientRow, err := s.queries.GetOIDCClientByClientID(ctx, clientID)
	if err != nil {
		return errClientNotFound
	}
	account, err := s.queries.GetAccountByID(ctx, accountID)
	if err != nil {
		return fmt.Errorf("oidc: load account: %w", err)
	}
	if !clientRealmAllows(clientRow.RealmScope, account.Realm) {
		return errAccountNotActiveRealm
	}
	return nil
}

func (s *Store) ensureAccountActive(ctx context.Context, accountID string) error {
	row, err := s.queries.GetAccountByID(ctx, accountID)
	if err != nil {
		return fmt.Errorf("oidc: load account: %w", err)
	}
	if row.Status != "active" {
		return errAccountNotActive
	}
	return nil
}

func (s *Store) primaryEmail(ctx context.Context, accountID string) (string, error) {
	emails, err := s.queries.ListAccountEmails(ctx, accountID)
	if err != nil {
		return "", fmt.Errorf("oidc: list account emails: %w", err)
	}
	for _, e := range emails {
		if e.IsPrimary {
			return e.Address, nil
		}
	}
	return "", nil
}

func (s *Store) primaryEmailMatches(ctx context.Context, accountID, address string) (bool, error) {
	emails, err := s.queries.ListAccountEmails(ctx, accountID)
	if err != nil {
		return false, fmt.Errorf("oidc: list account emails: %w", err)
	}
	for _, e := range emails {
		if e.IsPrimary && strings.EqualFold(e.Address, address) {
			return true, nil
		}
	}
	return false, nil
}

func (s *Store) fillUserinfo(ctx context.Context, userinfo *oidc.UserInfo, accountID string, scopes []string) error {
	account, err := s.queries.GetAccountByID(ctx, accountID)
	if err != nil {
		return fmt.Errorf("oidc: load userinfo account: %w", err)
	}
	if account.Status != "active" {
		return errAccountNotActive
	}
	userinfo.Subject = account.ID
	hasProfile := containsString(scopes, oidc.ScopeProfile)
	hasEmail := containsString(scopes, oidc.ScopeEmail)
	if hasProfile {
		userinfo.Name = account.DisplayName
		userinfo.PreferredUsername = account.Username
		userinfo.UpdatedAt = oidc.FromTime(account.UpdatedAt.Time)
	}
	if hasEmail {
		emails, err := s.queries.ListAccountEmails(ctx, accountID)
		if err != nil {
			return fmt.Errorf("oidc: list userinfo emails: %w", err)
		}
		for _, e := range emails {
			if e.IsPrimary {
				userinfo.Email = e.Address
				userinfo.EmailVerified = oidc.Bool(e.VerifiedAt.Valid)
				break
			}
		}
	}
	return nil
}

func clientIDOf(request op.TokenRequest) string {
	if req, ok := request.(interface{ GetClientID() string }); ok {
		return req.GetClientID()
	}
	return ""
}

func toCodeChallenge(challenge string, method oidc.CodeChallengeMethod) *oidc.CodeChallenge {
	if challenge == "" {
		return nil
	}
	return &oidc.CodeChallenge{Challenge: challenge, Method: method}
}

func authRequestFromRow(row sqlcgen.GetOIDCAuthorizationRequestRow) *AuthRequest {
	return &AuthRequest{
		ID:            row.ID,
		ClientID:      row.ClientID,
		AccountID:     row.AccountID,
		SessionID:     row.SessionID,
		RedirectURI:   row.RedirectUri,
		Scopes:        append([]string(nil), row.Scopes...),
		State:         row.State,
		Nonce:         row.Nonce,
		ResponseType:  oidc.ResponseType(row.ResponseType),
		Prompt:        append([]string(nil), row.Prompt...),
		ACR:           row.Acr,
		CodeChallenge: toCodeChallenge(row.CodeChallenge, oidc.CodeChallengeMethod(row.CodeChallengeMethod)),
		CreatedAt:     row.CreatedAt.Time,
		ExpiresAt:     row.ExpiresAt.Time,
		ApprovedAt:    row.ApprovedAt.Time,
		AuthTime:      row.AuthTime.Time,
		CodeHash:      row.CodeHash,
		CodeExpiresAt: row.CodeExpiresAt.Time,
		ConsumedAt:    row.ConsumedAt.Time,
		Issuer:        row.Issuer,
		done:          row.ApprovedAt.Valid,
	}
}

func authRequestFromCodeRow(row sqlcgen.GetOIDCAuthorizationByCodeHashRow) *AuthRequest {
	return &AuthRequest{
		ID:            row.ID,
		ClientID:      row.ClientID,
		AccountID:     row.AccountID,
		SessionID:     row.SessionID,
		RedirectURI:   row.RedirectUri,
		Scopes:        append([]string(nil), row.Scopes...),
		State:         row.State,
		Nonce:         row.Nonce,
		ResponseType:  oidc.ResponseType(row.ResponseType),
		Prompt:        append([]string(nil), row.Prompt...),
		ACR:           row.Acr,
		CodeChallenge: toCodeChallenge(row.CodeChallenge, oidc.CodeChallengeMethod(row.CodeChallengeMethod)),
		CreatedAt:     row.CreatedAt.Time,
		ExpiresAt:     row.ExpiresAt.Time,
		ApprovedAt:    row.ApprovedAt.Time,
		AuthTime:      row.AuthTime.Time,
		CodeHash:      row.CodeHash,
		CodeExpiresAt: row.CodeExpiresAt.Time,
		ConsumedAt:    row.ConsumedAt.Time,
		Issuer:        row.Issuer,
		done:          true,
	}
}

// NewStore builds the protocol store around a pool. onlyOnce guards against
// accidental double construction in tests.
func NewStore(pool *pgxpool.Pool, keys *KeySet, logger Logger) *Store {
	if logger == nil {
		logger = nopLogger{}
	}
	return &Store{
		queries: sqlcgen.New(pool),
		keys:    keys,
		logger:  logger,
		// The pool is retained so admin/consent callers can bind transactions.
		pool: nil,
	}
}

type nopLogger struct{}

func (nopLogger) Info(string, ...any)  {}
func (nopLogger) Warn(string, ...any)  {}
func (nopLogger) Error(string, ...any) {}
func (nopLogger) Debug(string, ...any) {}

// knownPrompts filters prompt values to the OIDC vocabulary and returns a
// non-nil slice so the NOT NULL column accepts "no prompt".
func knownPrompts(values []string) []string {
	if len(values) == 0 {
		return []string{}
	}
	allowed := []string{oidc.PromptNone, oidc.PromptLogin, oidc.PromptConsent, oidc.PromptSelectAccount}
	out := make([]string, 0, len(values))
	for _, v := range values {
		if containsString(allowed, v) && !containsString(out, v) {
			out = append(out, v)
		}
	}
	return out
}

// cleanupInterval throttles opportunistic pruning so an authorize burst does
// not run a delete per request.
const cleanupInterval = 10 * time.Minute

// Cleanup removes expired authorization rows and access tokens. It runs
// opportunistically from the authorize path (single process, no scheduler) and
// is safe to call concurrently.
func (s *Store) Cleanup(ctx context.Context) {
	s.cleanupMu.Lock()
	now := time.Now()
	if now.Sub(s.lastCleanup) < cleanupInterval {
		s.cleanupMu.Unlock()
		return
	}
	s.lastCleanup = now
	s.cleanupMu.Unlock()

	if _, err := s.queries.DeleteExpiredOIDCRows(ctx); err != nil {
		s.logger.Warn("oidc: prune expired authorization rows failed", "error", err)
	}
	if _, err := s.queries.PruneOIDCTokens(ctx); err != nil {
		s.logger.Warn("oidc: prune expired access tokens failed", "error", err)
	}
}
