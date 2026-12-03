// Back-channel logout delivery (OpenID Connect Back-Channel Logout 1.0).
//
// The provider signs a short-lived logout_token with the active OIDC key and
// POSTs it as application/x-www-form-urlencoded to every client that has an
// active consent and a registered backchannel_logout_uri. Delivery is
// best-effort and always runs after the main transaction commits: a slow or
// broken RP must never roll back a ban, a password change or a logout.
package oidc

import (
	"context"
	"fmt"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	jose "github.com/go-jose/go-jose/v4"
	oidccrypto "github.com/zitadel/oidc/v3/pkg/crypto"
	"github.com/zitadel/oidc/v3/pkg/oidc"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/netguard"
)

const (
	// LogoutTokenEvent is the standard Security Event Token event name a
	// back-channel logout token must carry.
	LogoutTokenEvent = "http://schemas.openid.net/event/backchannel-logout"

	logoutTokenTTL = 2 * time.Minute

	backchannelRequestTimeout = 5 * time.Second
	backchannelOverallTimeout = 2 * time.Minute
	// The first POST plus three retries. 4xx and 3xx are not retried: the
	// endpoint is misconfigured or rejecting the token, and repeating it would
	// only create noise.
	backchannelAttempts = 4
)

var backchannelBackoff = []time.Duration{250 * time.Millisecond, time.Second, 2 * time.Second}

// backchannelNotifier owns signing + delivery. It is safe for concurrent use.
type backchannelNotifier struct {
	store   *Store
	issuer  string
	keys    *KeySet
	http    *http.Client
	audit   AuditSink
	runner  TxRunner
	logger  Logger
	backoff []time.Duration
}

func newBackchannelNotifier(store *Store, issuer string, keys *KeySet, audit AuditSink, runner TxRunner, logger Logger, allowPrivate bool, client *http.Client) *backchannelNotifier {
	dialer := &net.Dialer{Timeout: backchannelRequestTimeout}
	if !allowPrivate {
		// Never let an admin-configured URI (typo or malice) reach a private
		// network address; the control hook sees the resolved IP. Local tests
		// run with Insecure=true and a loopback RP.
		dialer.Control = netguard.DialControl
	}
	if client == nil {
		client = &http.Client{
			Timeout:   backchannelRequestTimeout,
			Transport: &http.Transport{Proxy: nil, DialContext: dialer.DialContext},
			CheckRedirect: func(*http.Request, []*http.Request) error {
				return http.ErrUseLastResponse
			},
		}
	}
	return &backchannelNotifier{
		store:   store,
		issuer:  issuer,
		keys:    keys,
		http:    client,
		audit:   audit,
		runner:  runner,
		logger:  logger,
		backoff: append([]time.Duration(nil), backchannelBackoff...),
	}
}

// SignLogoutToken mints one logout JWT for a client. The token carries kid so
// an RP can select the verification key from JWKS, and no nonce (RFC 8417
// forbids it for logout events).
func (p *Provider) SignLogoutToken(ctx context.Context, clientID, subject, sessionID string) (string, error) {
	return signLogoutToken(ctx, p.keys, p.issuer, clientID, subject, sessionID)
}

func signLogoutToken(ctx context.Context, keys *KeySet, issuer, clientID, subject, sessionID string) (string, error) {
	if clientID == "" || subject == "" {
		return "", fmt.Errorf("oidc: logout token requires client and subject")
	}
	if keys == nil {
		return "", ErrNoSigningKey
	}
	signingKey, err := keys.SigningKey(ctx)
	if err != nil {
		return "", err
	}
	jti, err := newOpaqueToken(16)
	if err != nil {
		return "", fmt.Errorf("oidc: generate logout token id: %w", err)
	}
	claims := oidc.NewLogoutTokenClaims(
		issuer,
		subject,
		oidc.Audience{clientID},
		time.Now().Add(logoutTokenTTL),
		jti,
		sessionID,
		0,
	)
	signer, err := jose.NewSigner(jose.SigningKey{
		Algorithm: signingKey.SignatureAlgorithm(),
		Key: jose.JSONWebKey{
			Key:       signingKey.Key(),
			KeyID:     signingKey.ID(),
			Algorithm: string(signingKey.SignatureAlgorithm()),
		},
	}, (&jose.SignerOptions{}).WithType("logout+jwt"))
	if err != nil {
		return "", fmt.Errorf("oidc: build logout signer: %w", err)
	}
	return oidccrypto.Sign(claims, signer)
}

// NotifyBackchannelLogout delivers a logout token to every consented client of
// the account. It returns immediately; failures are audited, never surfaced to
// the caller.
func (p *Provider) NotifyBackchannelLogout(accountID, sessionID string) {
	if p == nil || p.backchannel == nil || accountID == "" {
		return
	}
	accountID, sessionID = strings.TrimSpace(accountID), strings.TrimSpace(sessionID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), backchannelOverallTimeout)
		defer cancel()
		p.backchannel.notifyAccount(ctx, accountID, sessionID)
	}()
}

// NotifyBackchannelLogoutClient targets exactly one client, used when a user
// revokes that client's consent (the consent row is already gone, so the
// account-wide query would no longer include it).
func (p *Provider) NotifyBackchannelLogoutClient(accountID, clientID, sessionID string) {
	if p == nil || p.backchannel == nil || accountID == "" || clientID == "" {
		return
	}
	accountID, clientID = strings.TrimSpace(accountID), strings.TrimSpace(clientID)
	sessionID = strings.TrimSpace(sessionID)
	go func() {
		ctx, cancel := context.WithTimeout(context.Background(), backchannelOverallTimeout)
		defer cancel()
		p.backchannel.notifyClient(ctx, accountID, clientID, sessionID)
	}()
}

func (n *backchannelNotifier) notifyAccount(ctx context.Context, accountID, sessionID string) {
	rows, err := n.store.queries.ListBackchannelLogoutClientsByAccount(ctx, accountID)
	if err != nil {
		n.logger.Warn("oidc: list backchannel logout targets failed", "error", err)
		return
	}
	var wg sync.WaitGroup
	for _, row := range rows {
		if row.BackchannelLogoutUri == nil || *row.BackchannelLogoutUri == "" {
			continue
		}
		clientID, uri := row.ClientID, *row.BackchannelLogoutUri
		wg.Add(1)
		go func() {
			defer wg.Done()
			n.deliver(ctx, clientID, uri, accountID, sessionID)
		}()
	}
	wg.Wait()
}

func (n *backchannelNotifier) notifyClient(ctx context.Context, accountID, clientID, sessionID string) {
	row, err := n.store.queries.GetOIDCClientByClientID(ctx, clientID)
	if err != nil {
		n.logger.Warn("oidc: load backchannel logout client failed", "client_id", clientID, "error", err)
		return
	}
	if row.Disabled || row.BackchannelLogoutUri == nil || *row.BackchannelLogoutUri == "" {
		return
	}
	n.deliver(ctx, clientID, *row.BackchannelLogoutUri, accountID, sessionID)
}

func (n *backchannelNotifier) deliver(ctx context.Context, clientID, uri, accountID, sessionID string) {
	token, err := n.sign(ctx, clientID, accountID, sessionID)
	if err != nil {
		n.logger.Error("oidc: sign logout token failed", "client_id", clientID, "error", err)
		n.auditDelivery(accountID, clientID, "sign_failed", 0, 0)
		return
	}
	form := url.Values{"logout_token": {token}}.Encode()

	attempts, status := 0, 0
	var lastErr error
	for attempt := 1; attempt <= backchannelAttempts; attempt++ {
		attempts = attempt
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, uri, strings.NewReader(form))
		if reqErr != nil {
			lastErr = reqErr
			break
		}
		req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		req.Header.Set("Accept", "application/json")
		req.Header.Set("User-Agent", "HiveBackchannelLogout/1.0")

		resp, doErr := n.http.Do(req)
		if doErr != nil {
			lastErr = doErr
		} else {
			_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4<<10))
			resp.Body.Close()
			status = resp.StatusCode
			switch {
			case status >= 200 && status < 300:
				n.logger.Info("oidc: backchannel logout delivered", "client_id", clientID, "attempts", attempts)
				n.auditDelivery(accountID, clientID, "delivered", attempts, status)
				return
			case status >= 300 && status < 500:
				// Misconfigured endpoint or token rejected: retrying cannot help.
				n.logger.Warn("oidc: backchannel logout rejected", "client_id", clientID, "status", status, "attempts", attempts)
				n.auditDelivery(accountID, clientID, "rejected", attempts, status)
				return
			}
		}
		if attempt < backchannelAttempts {
			delay := n.backoff[(attempt-1)%len(n.backoff)]
			if !sleepContext(ctx, delay) {
				break
			}
		}
	}
	if lastErr != nil {
		n.logger.Warn("oidc: backchannel logout failed", "client_id", clientID, "attempts", attempts, "error", lastErr)
	} else {
		n.logger.Warn("oidc: backchannel logout failed", "client_id", clientID, "status", status, "attempts", attempts)
	}
	n.auditDelivery(accountID, clientID, "failed", attempts, status)
}

func (n *backchannelNotifier) sign(ctx context.Context, clientID, accountID, sessionID string) (string, error) {
	return signLogoutToken(ctx, n.keys, n.issuer, clientID, accountID, sessionID)
}

// auditDelivery records the outcome in its own transaction. It deliberately
// runs on a fresh context: the delivery context may be near its deadline, and
// the fact must not be lost. Neither the token nor the URI is recorded.
func (n *backchannelNotifier) auditDelivery(accountID, clientID, status string, attempts, httpStatus int) {
	if n.audit == nil || n.runner == nil {
		return
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := n.runner.WithTx(ctx, func(ctx context.Context, q *sqlcgen.Queries) error {
		return n.audit.Insert(ctx, q, AuditEvent{
			AccountID:  accountID,
			ActorName:  "oidc",
			EventType:  "oauth.backchannel_logout",
			Summary:    auditSummary("oauth.backchannel_logout", status),
			Severity:   backchannelSeverity(status),
			TargetKind: "oidc_client",
			TargetID:   clientID,
			Meta: map[string]any{
				"clientId":   clientID,
				"status":     status,
				"attempts":   attempts,
				"httpStatus": httpStatus,
			},
		})
	}); err != nil {
		n.logger.Warn("oidc: audit backchannel logout failed", "client_id", clientID, "error", err)
	}
}

func backchannelSeverity(status string) string {
	if status == "delivered" {
		return SeverityInfo
	}
	return SeverityWarning
}

func sleepContext(ctx context.Context, d time.Duration) bool {
	timer := time.NewTimer(d)
	defer timer.Stop()
	select {
	case <-ctx.Done():
		return false
	case <-timer.C:
		return true
	}
}
