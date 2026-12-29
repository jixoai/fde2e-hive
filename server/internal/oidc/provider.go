// Provider wiring: the Hive OIDC provider (library-backed) plus the consent
// surface and admin-facing helpers around it.
package oidc

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/url"
	"strings"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	"github.com/jackc/pgx/v5/pgtype"
	httphelper "github.com/zitadel/oidc/v3/pkg/http"
	"github.com/zitadel/oidc/v3/pkg/oidc"
	"github.com/zitadel/oidc/v3/pkg/op"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// Config assembles a Provider.
type Config struct {
	// Issuer is the absolute issuer URL; it must equal the issuer clients
	// discover and appears in every token's `iss`.
	Issuer string
	// Insecure permits a plain-http issuer (local development only).
	Insecure bool
	// Keys is the signing material.
	Keys *KeySet
	// CryptoKey encrypts opaque access tokens (32 bytes).
	CryptoKey []byte
	// CryptoKeyID is a non-secret identifier for CryptoKey.
	CryptoKeyID string
	// Storage persists protocol state.
	Storage *Store
	// Audit records protocol facts; nil disables auditing (tests only).
	Audit AuditSink
	// Runner wraps a transaction around business writes and their audit facts.
	Runner TxRunner
	// Logger receives operational events; never token material.
	Logger Logger
	// BackchannelHTTPClient overrides the logout delivery client. Production
	// leaves it nil (safe dialer, no redirects, 5s timeout); tests inject a
	// client that trusts their loopback TLS endpoint.
	BackchannelHTTPClient *http.Client
}

// AuditSink writes an audit fact inside the caller's transaction.
type AuditSink interface {
	Insert(ctx context.Context, q *sqlcgen.Queries, event AuditEvent) error
}

// AuditEvent is the provider's audit vocabulary. No token, code or secret ever
// appears in Meta.
type AuditEvent struct {
	AccountID  string
	ActorName  string
	EventType  string
	Summary    string
	Severity   string
	TargetKind string
	TargetID   string
	Meta       map[string]any
}

// Severity constants mirror the audit package so this package stays free of
// an audit dependency.
const (
	SeverityInfo     = "info"
	SeverityWarning  = "warning"
	SeverityCritical = "critical"
)

// Provider is the Hive OpenID Provider. The embedded library provider owns all
// protocol state transitions; Hive owns the outer handlers so it can inject the
// browser session, enforce consent and audit facts.
type Provider struct {
	*op.Provider
	storage *Store
	issuer  string
	keys    *KeySet
	audit   AuditSink
	runner  TxRunner
	logger  Logger

	backchannel *backchannelNotifier
}

// NewProvider builds the library provider with the exact endpoint layout Hive
// publishes. It intentionally does not use the library's CreateRouter: that
// router advertises implicit flow and JWT-bearer grants Hive does not support.
func NewProvider(cfg Config) (*Provider, error) {
	if cfg.Issuer == "" {
		return nil, errors.New("oidc: issuer is required")
	}
	if len(cfg.CryptoKey) != 32 {
		return nil, fmt.Errorf("oidc: crypto key must be 32 bytes, got %d", len(cfg.CryptoKey))
	}
	if cfg.Keys == nil {
		return nil, errors.New("oidc: signing keys are required")
	}
	if cfg.Storage == nil {
		return nil, errors.New("oidc: storage is required")
	}
	var cryptoKey [32]byte
	copy(cryptoKey[:], cfg.CryptoKey)

	libConfig := &op.Config{
		CryptoKey:   cryptoKey,
		CryptoKeyId: cfg.CryptoKeyID,
		// PKCE S256 plus client_secret_post are the only extra methods Hive
		// supports beyond HTTP Basic.
		CodeMethodS256:          true,
		AuthMethodPost:          true,
		AuthMethodPrivateKeyJWT: false,
		GrantTypeRefreshToken:   true,
		RequestObjectSupported:  false,
		SupportedScopes:         append([]string(nil), SupportedScopes...),
		SupportedClaims: []string{
			"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce",
			"name", "preferred_username", "email", "email_verified", "updated_at",
		},
		// DefaultLogoutRedirectURI is Hive's own home: a logout request without a
		// verifiable post_logout_redirect_uri lands there instead of the client.
		DefaultLogoutRedirectURI: "/",
	}

	libOptions := []op.Option{
		op.WithCustomEndpoints(
			op.NewEndpoint("oauth/authorize"),
			op.NewEndpoint("oauth/token"),
			op.NewEndpoint("oauth/userinfo"),
			op.NewEndpoint("oauth/revoke"),
			op.NewEndpoint("oauth/logout"),
			op.NewEndpoint(".well-known/jwks.json"),
		),
		op.WithCustomIntrospectionEndpoint(op.NewEndpoint("oauth/introspect")),
	}
	if cfg.Insecure {
		libOptions = append(libOptions, op.WithAllowInsecure())
	}
	libProvider, err := op.NewProvider(libConfig, cfg.Storage, op.StaticIssuer(cfg.Issuer), libOptions...)
	if err != nil {
		return nil, fmt.Errorf("oidc: build provider: %w", err)
	}
	cfg.Storage.SetIssuer(cfg.Issuer)
	logger := cfg.Logger
	if logger == nil {
		logger = nopLogger{}
	}
	return &Provider{
		Provider:    libProvider,
		storage:     cfg.Storage,
		issuer:      cfg.Issuer,
		keys:        cfg.Keys,
		audit:       cfg.Audit,
		runner:      cfg.Runner,
		logger:      logger,
		backchannel: newBackchannelNotifier(cfg.Storage, cfg.Issuer, cfg.Keys, cfg.Audit, cfg.Runner, logger, cfg.Insecure, cfg.BackchannelHTTPClient),
	}, nil
}

// Issuer returns the fixed issuer string.
func (p *Provider) Issuer() string { return p.issuer }

// HiveStorage exposes the store for admin handlers.
func (p *Provider) HiveStorage() *Store { return p.storage }

// Discovery renders the OpenID Connect discovery document. Only capabilities
// Hive actually implements are advertised; clients use this as the contract.
func (p *Provider) Discovery() *oidc.DiscoveryConfiguration {
	issuer := p.issuer
	claims := []string{
		"sub", "iss", "aud", "exp", "iat", "auth_time", "nonce",
		"name", "preferred_username", "email", "email_verified", "updated_at",
	}
	return &oidc.DiscoveryConfiguration{
		Issuer:                                    issuer,
		AuthorizationEndpoint:                     issuer + "/oauth/authorize",
		TokenEndpoint:                             issuer + "/oauth/token",
		IntrospectionEndpoint:                     issuer + "/oauth/introspect",
		UserinfoEndpoint:                          issuer + "/oauth/userinfo",
		RevocationEndpoint:                        issuer + "/oauth/revoke",
		EndSessionEndpoint:                        issuer + "/oauth/logout",
		JwksURI:                                   issuer + "/.well-known/jwks.json",
		ScopesSupported:                           append([]string(nil), SupportedScopes...),
		ResponseTypesSupported:                    []string{string(oidc.ResponseTypeCode)},
		ResponseModesSupported:                    []string{string(oidc.ResponseModeQuery)},
		GrantTypesSupported:                       []oidc.GrantType{oidc.GrantTypeCode, oidc.GrantTypeRefreshToken},
		SubjectTypesSupported:                     []string{"public"},
		IDTokenSigningAlgValuesSupported:          []string{string(jose.RS256), string(jose.ES256)},
		TokenEndpointAuthMethodsSupported:         []oidc.AuthMethod{oidc.AuthMethodNone, oidc.AuthMethodBasic, oidc.AuthMethodPost},
		IntrospectionEndpointAuthMethodsSupported: []oidc.AuthMethod{oidc.AuthMethodBasic, oidc.AuthMethodPost},
		RevocationEndpointAuthMethodsSupported:    []oidc.AuthMethod{oidc.AuthMethodBasic, oidc.AuthMethodPost},
		ClaimsSupported:                           claims,
		CodeChallengeMethodsSupported:             []oidc.CodeChallengeMethod{oidc.CodeChallengeMethodS256},
		RequestParameterSupported:                 false,
		ClaimsParameterSupported:                  false,
		// Back-channel logout (OpenID Connect Back-Channel Logout 1.0): Hive
		// notifies RPs with a signed logout_token. Session support means the ID
		// token and the logout token carry the same `sid`.
		BackChannelLogoutSupported:        true,
		BackChannelLogoutSessionSupported: true,
	}
}

// AuthorizeHandler serves /oauth/authorize. Behaviour matrix:
//
//   - invalid request            → OAuth error (redirect only for a registered
//     redirect_uri; otherwise a 400 JSON body)
//   - no Hive session            → library stores the request and 302s to the
//     consent route; the SPA sends the user to /login?next=... and returns
//   - session + prompt=login or  → 302 to /login?next=<authorize URL without
//     max_age exceeded              prompt/max_age> so the user authenticates
//     again, then the request resumes
//   - session, prompt=none, no   → interaction_required
//     covering consent
//   - session + covering consent → silent code issuance (no page flash)
//   - session, needs consent     → 302 to the consent page
func (p *Provider) AuthorizeHandler(w http.ResponseWriter, r *http.Request, sessionAccountID, sessionID string, sessionAuthTime time.Time) {
	ctx := r.Context()
	authReq, err := op.ParseAuthorizeRequest(r, p.Decoder())
	if err != nil {
		op.AuthRequestError(w, r, nil, err, p)
		return
	}
	if authReq.ClientID == "" || authReq.RedirectURI == "" {
		op.AuthRequestError(w, r, nil, oidc.ErrInvalidRequest().WithDescription("client_id and redirect_uri are required"), p)
		return
	}
	client, err := p.Storage().GetClientByClientID(ctx, authReq.ClientID)
	if err != nil {
		// The client is unknown or disabled: without a trustworthy redirect the
		// error must be a plain 400, never a redirect.
		op.AuthRequestError(w, r, nil, oidc.ErrInvalidRequestRedirectURI().WithDescription("unknown or disabled client").WithParent(err), p)
		return
	}
	if _, err := op.ValidateAuthRequestClient(ctx, authReq, client, p.IDTokenHintVerifier(ctx)); err != nil {
		op.AuthRequestError(w, r, authReq, err, p)
		return
	}
	// PKCE is mandatory for public clients; the client model forces it, and an
	// authorization request without a challenge must not be stored.
	if hc, ok := client.(*Client); ok && hc.RequirePKCE && authReq.CodeChallenge == "" {
		op.AuthRequestError(w, r, authReq, oidc.ErrInvalidRequest().WithDescription("PKCE code_challenge is required for this client"), p)
		return
	}
	// Only S256 is published in discovery; `plain` would downgrade PKCE and the
	// library accepts it by default (RFC 7636 defaults an empty method to plain).
	if authReq.CodeChallenge != "" && authReq.CodeChallengeMethod != oidc.CodeChallengeMethodS256 {
		op.AuthRequestError(w, r, authReq, oidc.ErrInvalidRequest().WithDescription("only PKCE S256 is supported"), p)
		return
	}
	// realm_scope enforcement: authorization must match account realm.
	if sessionAccountID != "" {
		if hc, ok := client.(*Client); ok {
			accountRow, accErr := p.storage.queries.GetAccountByID(ctx, sessionAccountID)
			if accErr != nil {
				op.AuthRequestError(w, r, authReq, oidc.ErrServerError().WithParent(accErr), p)
				return
			}
			if !clientRealmAllows(hc.RealmScope, accountRow.Realm) {
				p.recordRealmDenied(ctx, authReq.ClientID, sessionAccountID, accountRow.Realm, hc.RealmScope, "authorize")
				op.AuthRequestError(w, r, authReq, oidc.ErrAccessDenied().WithDescription("the account realm is not allowed for this client"), p)
				return
			}
		}
	}
	requestedScopes := stringSlice(authReq.Scopes)
	// The library only rejects unknown scopes; standard scopes (profile/email/
	// offline_access) bypass the per-client allowlist. Enforce the client's
	// registered scopes explicitly and reject any request for an ungranted one.
	if hc, ok := client.(*Client); ok {
		filtered := FilterScopes(requestedScopes, hc.Scopes)
		if len(filtered) != len(requestedScopes) {
			op.AuthRequestError(w, r, authReq, oidc.ErrInvalidScope().WithDescription("one or more requested scopes are not allowed for this client"), p)
			return
		}
		authReq.Scopes = filtered
	}
	if !containsString(requestedScopes, oidc.ScopeOpenID) {
		op.AuthRequestError(w, r, authReq, oidc.ErrInvalidScope().WithDescription("the openid scope is required"), p)
		return
	}

	promptNone := len(authReq.Prompt) == 1 && authReq.Prompt[0] == oidc.PromptNone
	promptLogin := hasPrompt(authReq.Prompt, oidc.PromptLogin)
	promptConsent := hasPrompt(authReq.Prompt, oidc.PromptConsent)

	if sessionAccountID != "" {
		// A live browser session does not satisfy prompt=login, nor a max_age
		// older than the session: the user must authenticate again. The library
		// turns prompt=login into max_age=0, so both cases share one check.
		reauth := promptLogin
		if !reauth && authReq.MaxAge != nil {
			reauth = sessionAuthTime.IsZero() ||
				time.Since(sessionAuthTime) >= time.Duration(*authReq.MaxAge)*time.Second
		}
		if reauth {
			if promptNone {
				// prompt=none forbids interaction, so an expired authentication
				// must surface as login_required instead of a login redirect.
				op.AuthRequestError(w, r, authReq, oidc.ErrLoginRequired(), p)
				return
			}
			p.redirectToLogin(w, r)
			return
		}
	}

	if sessionAccountID == "" {
		if promptNone {
			op.AuthRequestError(w, r, authReq, oidc.ErrLoginRequired(), p)
			return
		}
		// Library-driven: validates again, stores the request (unbound) and
		// redirects to LoginURL (the consent route), which requires login.
		op.Authorize(w, r, p)
		return
	}

	request, err := p.storage.CreateAuthRequest(WithSessionID(ctx, sessionID), authReq, sessionAccountID)
	if err != nil {
		op.AuthRequestError(w, r, authReq, oidc.ErrServerError().WithParent(err), p)
		return
	}

	if promptNone || !promptConsent {
		covered, covErr := p.storage.ConsentCovers(ctx, sessionAccountID, authReq.ClientID, requestedScopes)
		if covErr != nil {
			op.AuthRequestError(w, r, authReq, oidc.ErrServerError().WithParent(covErr), p)
			return
		}
		switch {
		case promptNone && !covered:
			_ = p.storage.DeleteAuthRequest(ctx, request.GetID())
			op.AuthRequestError(w, r, authReq, oidc.ErrInteractionRequired(), p)
			return
		case covered:
			redirect, issueErr := p.bindAndIssue(ctx, request.GetID(), sessionAccountID, sessionID, sessionAuthTime)
			if issueErr != nil {
				op.AuthRequestError(w, r, authReq, oidc.ErrServerError().WithParent(issueErr), p)
				return
			}
			http.Redirect(w, r, redirect, http.StatusFound)
			return
		}
	}
	http.Redirect(w, r, "/oauth/authorize/consent?request="+url.QueryEscape(request.GetID()), http.StatusFound)
}

// redirectToLogin sends the browser to the SPA login page and comes back to
// the same authorize request afterwards. prompt and max_age are dropped so the
// request cannot loop: once the user authenticates, a fresh session satisfies
// both conditions and the authorize proceeds with all other parameters intact.
func (p *Provider) redirectToLogin(w http.ResponseWriter, r *http.Request) {
	if r.Form == nil {
		r.Form = r.URL.Query()
	}
	values := make(url.Values, len(r.Form))
	for key, list := range r.Form {
		values[key] = append([]string(nil), list...)
	}
	values.Del("prompt")
	values.Del("max_age")
	target := r.URL.Path
	if encoded := values.Encode(); encoded != "" {
		target += "?" + encoded
	}
	http.Redirect(w, r, "/login?next="+url.QueryEscape(target), http.StatusFound)
}

// bindAndIssue binds the request to the account, mints the one-time code and
// records the authorization fact in one transaction.
func (p *Provider) bindAndIssue(ctx context.Context, requestID, accountID, sessionID string, authTime time.Time) (string, error) {
	if err := p.storage.BindRequest(ctx, requestID, accountID, sessionID, authTime); err != nil {
		return "", err
	}
	return p.issueCodeForRequest(ctx, requestID, accountID, "oauth.authorize")
}

// issueCodeForRequest builds and persists the code (hash only) and returns the
// callback URL.
func (p *Provider) issueCodeForRequest(ctx context.Context, requestID, accountID, eventType string) (string, error) {
	var redirect string
	run := func(ctx context.Context, q *sqlcgen.Queries) error {
		row, err := p.storage.requestByID(ctx, q, requestID)
		if err != nil {
			return err
		}
		code, err := p.Crypto().Encrypt(row.ID)
		if err != nil {
			return fmt.Errorf("oidc: encrypt authorization code: %w", err)
		}
		saved, err := q.SaveOIDCAuthorizationCode(ctx, sqlcgen.SaveOIDCAuthorizationCodeParams{
			CodeHash:      hashSecret(code),
			CodeExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(authorizationTTL), Valid: true},
			ID:            row.ID,
		})
		if err != nil {
			return fmt.Errorf("oidc: save authorization code: %w", err)
		}
		if saved == 0 {
			return errors.New("oidc: authorization code already issued")
		}
		redirect, err = op.AuthResponseURL(row.RedirectUri, oidc.ResponseTypeCode, oidc.ResponseModeQuery,
			op.CodeResponseType{Code: code, State: row.State}, p.Encoder())
		if err != nil {
			return err
		}
		return p.auditFact(ctx, q, AuditEvent{
			AccountID:  accountID,
			EventType:  eventType,
			Summary:    auditSummary(eventType, ""),
			Severity:   SeverityInfo,
			TargetKind: "oidc_client",
			TargetID:   row.ClientID,
			Meta:       map[string]any{"clientId": row.ClientID, "scopes": row.Scopes, "redirectUri": row.RedirectUri},
		})
	}
	if err := p.runTx(ctx, run); err != nil {
		return "", err
	}
	return redirect, nil
}

// ApproveConsent records consent and issues the code. authTime is the browser
// session's authentication instant and becomes the ID token auth_time.
func (p *Provider) ApproveConsent(ctx context.Context, requestID, accountID, sessionID string, authTime time.Time) (string, error) {
	row, err := p.storage.GetRequest(ctx, requestID)
	if err != nil {
		return "", err
	}
	if err := validatePendingRequest(row, accountID); err != nil {
		return "", err
	}
	if err := p.assertRedirectStillRegistered(ctx, row); err != nil {
		return "", err
	}
	if err := p.storage.CheckAccountRealmForClient(ctx, row.ClientID, accountID); err != nil {
		p.recordRealmDenied(ctx, row.ClientID, accountID, "", "", "consent")
		return "", errors.New("oidc: account realm is not allowed for this client")
	}
	if authTime.IsZero() {
		authTime = time.Now()
	}
	var redirect string
	run := func(ctx context.Context, q *sqlcgen.Queries) error {
		var sessionPtr *string
		if sessionID != "" {
			sessionPtr = &sessionID
		}
		if _, err := q.BindOIDCAuthorizationRequest(ctx, sqlcgen.BindOIDCAuthorizationRequestParams{
			AccountID: accountID, ID: requestID,
			AuthTime:  pgtype.Timestamptz{Time: authTime, Valid: true},
			SessionID: sessionPtr,
		}); err != nil {
			if errors.Is(err, pgErrNoRows) {
				return errors.New("oidc: authorization request is no longer pending")
			}
			return fmt.Errorf("oidc: bind authorization request: %w", err)
		}
		code, err := p.Crypto().Encrypt(requestID)
		if err != nil {
			return fmt.Errorf("oidc: encrypt authorization code: %w", err)
		}
		saved, err := q.SaveOIDCAuthorizationCode(ctx, sqlcgen.SaveOIDCAuthorizationCodeParams{
			CodeHash:      hashSecret(code),
			CodeExpiresAt: pgtype.Timestamptz{Time: time.Now().Add(authorizationTTL), Valid: true},
			ID:            requestID,
		})
		if err != nil {
			return fmt.Errorf("oidc: save authorization code: %w", err)
		}
		if saved == 0 {
			return errors.New("oidc: authorization code already issued")
		}
		if err := q.UpsertOIDCConsent(ctx, sqlcgen.UpsertOIDCConsentParams{
			AccountID: accountID, ClientID: row.ClientID, Scopes: row.Scopes,
		}); err != nil {
			return fmt.Errorf("oidc: store consent: %w", err)
		}
		redirect, err = op.AuthResponseURL(row.RedirectUri, oidc.ResponseTypeCode, oidc.ResponseModeQuery,
			op.CodeResponseType{Code: code, State: row.State}, p.Encoder())
		if err != nil {
			return err
		}
		return p.auditFact(ctx, q, AuditEvent{
			AccountID:  accountID,
			EventType:  "oauth.consent.approve",
			Summary:    auditSummary("oauth.consent.approve", ""),
			Severity:   SeverityInfo,
			TargetKind: "oidc_client",
			TargetID:   row.ClientID,
			Meta:       map[string]any{"clientId": row.ClientID, "scopes": row.Scopes},
		})
	}
	if err := p.runTx(ctx, run); err != nil {
		return "", err
	}
	return redirect, nil
}

// recordRealmDenied writes a non-fail-closed audit fact for a realm_scope rejection.
func (p *Provider) recordRealmDenied(ctx context.Context, clientID, accountID, accountRealm, clientScope, stage string) {
	if p.runner == nil || p.audit == nil {
		return
	}
	_ = p.runner.WithTx(ctx, func(ctx context.Context, q *sqlcgen.Queries) error {
		return p.audit.Insert(ctx, q, AuditEvent{
			AccountID: accountID, EventType: "oauth.authorize.realm_denied",
			Summary: "OIDC 授权被拒：账号 realm 与 client realm_scope 不匹配", Severity: SeverityWarning,
			TargetKind: "oidc_client", TargetID: clientID,
			Meta: map[string]any{"clientId": clientID, "accountId": accountID, "realm": accountRealm, "realmScope": clientScope, "stage": stage, "reason": "realm_mismatch"},
		})
	})
}

// DenyConsent audits the refusal and returns the access_denied redirect. The
// ticket stays usable until expiry (a user may retry after a misclick).
func (p *Provider) DenyConsent(ctx context.Context, requestID, accountID string) (string, error) {
	row, err := p.storage.GetRequest(ctx, requestID)
	if err != nil {
		return "", err
	}
	if err := validatePendingRequest(row, accountID); err != nil {
		return "", err
	}
	if err := p.assertRedirectStillRegistered(ctx, row); err != nil {
		return "", err
	}
	// RFC 6749 4.1.2.1: the error response echoes the request state.
	denial := oidc.ErrAccessDenied()
	denial.State = row.State
	redirect, err := op.AuthResponseURL(row.RedirectUri, oidc.ResponseTypeCode, oidc.ResponseModeQuery, denial, p.Encoder())
	if err != nil {
		return "", err
	}
	run := func(ctx context.Context, q *sqlcgen.Queries) error {
		return p.auditFact(ctx, q, AuditEvent{
			AccountID:  accountID,
			EventType:  "oauth.authorize.deny",
			Summary:    auditSummary("oauth.authorize.deny", "access_denied"),
			Severity:   SeverityWarning,
			TargetKind: "oidc_client",
			TargetID:   row.ClientID,
			Meta:       map[string]any{"clientId": row.ClientID, "scopes": row.Scopes, "reason": "access_denied"},
		})
	}
	if err := p.runTx(ctx, run); err != nil {
		return "", err
	}
	return redirect, nil
}

// RevokeConsent removes the remembered consent and revokes the tokens issued
// for that account/client pair.
func (p *Provider) RevokeConsent(ctx context.Context, accountID, clientID string) (int64, error) {
	var revoked int64
	run := func(ctx context.Context, q *sqlcgen.Queries) error {
		n, err := q.RevokeOIDCConsent(ctx, sqlcgen.RevokeOIDCConsentParams{AccountID: accountID, ClientID: clientID})
		if err != nil {
			return fmt.Errorf("oidc: revoke consent: %w", err)
		}
		access, err := q.RevokeOIDCAccessTokensByAccountClient(ctx, sqlcgen.RevokeOIDCAccessTokensByAccountClientParams{
			AccountID: accountID, ClientID: &clientID, Reason: "consent_revoked",
		})
		if err != nil {
			return fmt.Errorf("oidc: revoke access tokens for consent: %w", err)
		}
		refresh, err := q.RevokeOIDCRefreshTokensByAccountClient(ctx, sqlcgen.RevokeOIDCRefreshTokensByAccountClientParams{
			AccountID: accountID, ClientID: &clientID, Reason: "consent_revoked",
		})
		if err != nil {
			return fmt.Errorf("oidc: revoke refresh tokens for consent: %w", err)
		}
		revoked = n + access + refresh
		return p.auditFact(ctx, q, AuditEvent{
			AccountID:  accountID,
			EventType:  "oauth.consent.revoke",
			Summary:    auditSummary("oauth.consent.revoke", ""),
			Severity:   SeverityInfo,
			TargetKind: "oidc_client",
			TargetID:   clientID,
			Meta:       map[string]any{"clientId": clientID, "revokedTokens": revoked},
		})
	}
	if err := p.runTx(ctx, run); err != nil {
		return 0, err
	}
	return revoked, nil
}

// TokenHandler serves /oauth/token.
func (p *Provider) TokenHandler(w http.ResponseWriter, r *http.Request) { op.Exchange(w, r, p) }

// UserinfoHandler serves /oauth/userinfo.
//
// It mirrors the library flow (parse bearer, decrypt the opaque token, ask the
// storage to fill claims) but maps every rejection to the RFC 6750 answer: 401
// with a WWW-Authenticate: Bearer error="invalid_token" header.
func (p *Provider) UserinfoHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Content-Type", "application/json")
	accessToken, err := op.ParseUserinfoRequest(r, p.Decoder())
	if err != nil {
		writeBearerError(w, "invalid_request", "an access token is required")
		return
	}
	tokenIDSubject, err := p.Crypto().Decrypt(accessToken)
	if err != nil {
		writeBearerError(w, "invalid_token", "the access token is invalid")
		return
	}
	parts := strings.SplitN(tokenIDSubject, ":", 2)
	if len(parts) != 2 || parts[0] == "" || parts[1] == "" {
		writeBearerError(w, "invalid_token", "the access token is invalid")
		return
	}
	info := new(oidc.UserInfo)
	if err := p.Storage().SetUserinfoFromToken(r.Context(), info, parts[0], parts[1], r.Header.Get("Origin")); err != nil {
		writeBearerError(w, "invalid_token", "the access token is invalid or expired")
		return
	}
	httphelper.MarshalJSON(w, info)
}

// writeBearerError renders the RFC 6750 error response.
func writeBearerError(w http.ResponseWriter, code, description string) {
	w.Header().Set("WWW-Authenticate", `Bearer error="`+code+`", error_description="`+description+`"`)
	w.WriteHeader(http.StatusUnauthorized)
	_ = json.NewEncoder(w).Encode(map[string]string{"error": code, "error_description": description})
}

// RevokeHandler serves /oauth/revoke.
func (p *Provider) RevokeHandler(w http.ResponseWriter, r *http.Request) { op.Revoke(w, r, p) }

// IntrospectHandler serves /oauth/introspect.
func (p *Provider) IntrospectHandler(w http.ResponseWriter, r *http.Request) { op.Introspect(w, r, p) }

// LogoutHandler serves /oauth/logout (RP-initiated logout). The caller clears
// the Hive session cookie first when present; the library then validates
// id_token_hint/state/post_logout_redirect_uri and redirects.
func (p *Provider) LogoutHandler(w http.ResponseWriter, r *http.Request) { op.EndSession(w, r, p) }

// KeysHandler serves /.well-known/jwks.json.
func (p *Provider) KeysHandler(w http.ResponseWriter, r *http.Request) { op.Keys(w, r, p.storage) }

// ---------------------------------------------------------------------------
// Consent view and shared store helpers
// ---------------------------------------------------------------------------

// ConsentView is what the consent page needs; it never contains tokens.
type ConsentView struct {
	RequestID   string    `json:"requestId"`
	ClientID    string    `json:"clientId"`
	ClientName  string    `json:"clientName"`
	RedirectURI string    `json:"redirectUri"`
	Scopes      []string  `json:"scopes"`
	ExpiresAt   time.Time `json:"expiresAt"`
}

// GetRequest loads one authorization request row from the pool-bound handle.
func (s *Store) GetRequest(ctx context.Context, requestID string) (sqlcgen.GetOIDCAuthorizationRequestRow, error) {
	return s.requestByID(ctx, s.queries, requestID)
}

func (s *Store) requestByID(ctx context.Context, q *sqlcgen.Queries, requestID string) (sqlcgen.GetOIDCAuthorizationRequestRow, error) {
	row, err := q.GetOIDCAuthorizationRequest(ctx, requestID)
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return row, errors.New("oidc: authorization request not found")
		}
		return row, fmt.Errorf("oidc: load authorization request: %w", err)
	}
	return row, nil
}

// LoadConsentView resolves a pending request for the consent page.
func (p *Provider) LoadConsentView(ctx context.Context, requestID, accountID string) (ConsentView, error) {
	row, err := p.storage.GetRequest(ctx, requestID)
	if err != nil {
		return ConsentView{}, err
	}
	if row.ApprovedAt.Valid || time.Now().After(row.ExpiresAt.Time) {
		return ConsentView{}, errors.New("oidc: authorization request is no longer pending")
	}
	if row.AccountID != "" && row.AccountID != accountID {
		return ConsentView{}, errors.New("oidc: authorization request belongs to another account")
	}
	client, err := p.Storage().GetClientByClientID(ctx, row.ClientID)
	if err != nil {
		return ConsentView{}, err
	}
	name := client.GetID()
	if hc, ok := client.(*Client); ok {
		name = hc.Name
	}
	return ConsentView{
		RequestID:   row.ID,
		ClientID:    row.ClientID,
		ClientName:  name,
		RedirectURI: row.RedirectUri,
		Scopes:      append([]string(nil), row.Scopes...),
		ExpiresAt:   row.ExpiresAt.Time,
	}, nil
}

// ConsentCovers reports whether a live consent record includes every scope.
func (s *Store) ConsentCovers(ctx context.Context, accountID, clientID string, scopes []string) (bool, error) {
	granted, err := s.queries.GetActiveOIDCConsent(ctx, sqlcgen.GetActiveOIDCConsentParams{
		AccountID: accountID, ClientID: clientID,
	})
	if err != nil {
		if errors.Is(err, pgErrNoRows) {
			return false, nil
		}
		return false, err
	}
	for _, scope := range scopes {
		if !containsString(granted, scope) {
			return false, nil
		}
	}
	return true, nil
}

// BindRequest binds an unbound request to the session account. authTime is the
// browser session's authentication instant and becomes the ID token auth_time.
func (s *Store) BindRequest(ctx context.Context, requestID, accountID, sessionID string, authTime time.Time) error {
	if requestID == "" || accountID == "" {
		return errors.New("oidc: bind requires request and account")
	}
	if authTime.IsZero() {
		authTime = time.Now()
	}
	var sessionPtr *string
	if sessionID != "" {
		sessionPtr = &sessionID
	}
	if _, err := s.queries.BindOIDCAuthorizationRequest(ctx, sqlcgen.BindOIDCAuthorizationRequestParams{
		AccountID: accountID, ID: requestID,
		AuthTime:  pgtype.Timestamptz{Time: authTime, Valid: true},
		SessionID: sessionPtr,
	}); err != nil {
		if errors.Is(err, pgErrNoRows) {
			return errors.New("oidc: authorization request is no longer pending")
		}
		return fmt.Errorf("oidc: bind authorization request: %w", err)
	}
	return nil
}

// RevokeAccountTokens revokes every access and refresh token of an account.
// Callers run it inside their own transaction so revocation and the audit fact
// commit together (password change, ban, email identity change).
func RevokeAccountTokens(ctx context.Context, q *sqlcgen.Queries, accountID, reason string) (int64, error) {
	access, err := q.RevokeOIDCAccessTokensByAccount(ctx, sqlcgen.RevokeOIDCAccessTokensByAccountParams{
		AccountID: accountID, Reason: reason,
	})
	if err != nil {
		return 0, err
	}
	refresh, err := q.RevokeOIDCRefreshTokensByAccount(ctx, sqlcgen.RevokeOIDCRefreshTokensByAccountParams{
		AccountID: accountID, Reason: reason,
	})
	if err != nil {
		return 0, err
	}
	return access + refresh, nil
}

// ---------------------------------------------------------------------------
// Internal helpers
// ---------------------------------------------------------------------------

func (p *Provider) runTx(ctx context.Context, fn func(context.Context, *sqlcgen.Queries) error) error {
	if p.runner == nil {
		return errors.New("oidc: no transaction runner configured")
	}
	return p.runner.WithTx(ctx, fn)
}

func (p *Provider) auditFact(ctx context.Context, q *sqlcgen.Queries, ev AuditEvent) error {
	if p.audit == nil {
		return nil
	}
	if ev.ActorName == "" {
		ev.ActorName = "oidc"
	}
	return p.audit.Insert(ctx, q, ev)
}

// assertRedirectStillRegistered re-checks the stored redirect against the
// client's current registration. A request opened before an admin narrowed the
// redirect list must not be completed with a now-unregistered URI.
func (p *Provider) assertRedirectStillRegistered(ctx context.Context, row sqlcgen.GetOIDCAuthorizationRequestRow) error {
	client, err := p.Storage().GetClientByClientID(ctx, row.ClientID)
	if err != nil {
		return errors.New("oidc: client is no longer available")
	}
	for _, uri := range client.RedirectURIs() {
		if uri == row.RedirectUri {
			return nil
		}
	}
	// Native clients may pick a free loopback port at runtime (RFC 8252
	// §7.3); the library accepts that on the first pass, so the consent-time
	// recheck must match the same rule instead of exact strings.
	if client.ApplicationType() == op.ApplicationTypeNative {
		if requested, ok := op.HTTPLoopbackOrLocalhost(row.RedirectUri); ok {
			for _, uri := range client.RedirectURIs() {
				registered, ok := op.HTTPLoopbackOrLocalhost(uri)
				if ok && registered.Path == requested.Path && registered.RawQuery == requested.RawQuery {
					return nil
				}
			}
		}
	}
	return errors.New("oidc: redirect_uri is no longer registered for this client")
}

func validatePendingRequest(row sqlcgen.GetOIDCAuthorizationRequestRow, accountID string) error {
	if row.ApprovedAt.Valid || row.CodeHash != "" {
		return errors.New("oidc: authorization request already used")
	}
	if time.Now().After(row.ExpiresAt.Time) {
		return errors.New("oidc: authorization request expired")
	}
	if row.AccountID != "" && row.AccountID != accountID {
		return errors.New("oidc: authorization request belongs to another account")
	}
	return nil
}

func hasPrompt(prompts []string, value string) bool {
	for _, p := range prompts {
		if p == value {
			return true
		}
	}
	return false
}

func stringSlice(values []string) []string { return append([]string(nil), values...) }

// IsSupportedAlgorithm reports whether Hive can sign with alg.
func IsSupportedAlgorithm(alg jose.SignatureAlgorithm) bool {
	return alg == jose.RS256 || alg == jose.ES256
}

// auditSummary is duplicated from internal/audit to keep the package acyclic.
func auditSummary(eventType, reason string) string {
	switch eventType {
	case "oauth.authorize":
		return "OIDC 授权成功"
	case "oauth.authorize.deny":
		return "OIDC 授权被拒绝"
	case "oauth.consent.approve":
		return "OIDC 用户同意授权"
	case "oauth.consent.revoke":
		return "OIDC 撤销授权"
	case "oauth.token":
		return "OIDC 令牌签发"
	case "oauth.refresh":
		return "OIDC 令牌刷新"
	case "oauth.revoke":
		return "OIDC 令牌撤销"
	case "oauth.logout":
		return "OIDC 退出登录"
	case "oauth.backchannel_logout":
		if reason == "delivered" {
			return "OIDC 后台登出已送达"
		}
		return "OIDC 后台登出投递失败"
	default:
		return eventType
	}
}

// IssuerMiddleware puts the issuer into the request context. The library's
// handlers read it through IssuesFromContext when minting tokens and building
// endpoint URLs; mounting handlers directly (instead of op.CreateRouter)
// requires this wrapper explicitly.
func (p *Provider) IssuerMiddleware(next http.Handler) http.Handler {
	return op.NewIssuerInterceptor(p.IssuerFromRequest).Handler(next)
}
