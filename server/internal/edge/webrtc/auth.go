package webrtc

import (
	"context"
	"sync"
	"time"

	"github.com/pion/turn/v5"
)

// Default auth cache lifetimes (design §4: positive 30–60s, negative 5–30s).
const (
	DefaultAuthPositiveTTL = 30 * time.Second
	DefaultAuthNegativeTTL = 10 * time.Second

	minAuthTTL = time.Second
	maxAuthTTL = 2 * time.Minute
)

// Account statuses (accounts.status in the baseline schema).
const (
	AccountStatusActive = "active"
	AccountStatusBanned = "banned"
)

// Denial reasons (diagnostics only; never returned to the TURN client, which
// sees a generic 401).
const (
	DenyMissingCredential = "credential_missing"
	DenyRevoked           = "credential_revoked"
	DenyExpired           = "credential_expired"
	DenyAccountBanned     = "account_banned"
	DenyBandwidthZero     = "bandwidth_zero"
	DenyBandwidthExceeded = "bandwidth_exceeded"
	DenyResolverError     = "resolver_error"
)

// TurnAuthDecision is one credential-authorisation verdict.
type TurnAuthDecision struct {
	Allowed       bool
	AccountID     string
	Username      string
	ExpiresAt     time.Time
	BandwidthKbps int
	// Reason is one of the Deny* constants when Allowed is false.
	Reason string
}

// TurnAccountState is the revocation watcher's batched view of one username.
type TurnAccountState struct {
	Username      string
	AccountID     string
	AccountStatus string
	Revoked       bool
	Expired       bool
	Found         bool
	BandwidthKbps int
}

// TurnAuthResolver reads TURN credential/account state. The PostgreSQL
// implementation is the production path; tests use fakes.
type TurnAuthResolver interface {
	ResolveTurnAuth(ctx context.Context, username string) (TurnAuthDecision, error)
	ResolveTurnAccountStates(ctx context.Context, usernames []string) (map[string]TurnAccountState, error)
}

// TurnAuthenticator is the pion AuthHandler custom implementation. It checks
// the persisted credential lifecycle, the owning account status and the
// account's TURN bandwidth reservation, with positive/negative caching.
//
// The AuthHandler protocol is called on every authenticated request
// (Allocate/Refresh/CreatePermission/ChannelBind), so the cache is mandatory.
// A revocation watcher invalidates affected entries immediately; absent that,
// a positive cached decision expires within DefaultAuthPositiveTTL.
type TurnAuthenticator struct {
	secret      string
	resolver    TurnAuthResolver
	positiveTTL time.Duration
	negativeTTL time.Duration
	now         func() time.Time

	mu         sync.Mutex
	cache      map[string]authCacheEntry
	maxEntries int

	// onAllowed is invoked after every successful decision (including cached
	// ones) so the relay registry can bind the username and refresh the
	// account's shared token bucket.
	onAllowed func(accountID, username string, bandwidthKbps int)
}

type authCacheEntry struct {
	decision TurnAuthDecision
	expires  time.Time
}

// NewTurnAuthenticator builds the custom handler. TTLs outside the documented
// range are clamped; zero selects the defaults.
func NewTurnAuthenticator(secret string, resolver TurnAuthResolver, positiveTTL, negativeTTL time.Duration) *TurnAuthenticator {
	if positiveTTL <= 0 {
		positiveTTL = DefaultAuthPositiveTTL
	}
	if negativeTTL <= 0 {
		negativeTTL = DefaultAuthNegativeTTL
	}
	positiveTTL = clampTTL(positiveTTL)
	negativeTTL = clampTTL(negativeTTL)
	return &TurnAuthenticator{
		secret:      secret,
		resolver:    resolver,
		positiveTTL: positiveTTL,
		negativeTTL: negativeTTL,
		now:         time.Now,
		cache:       make(map[string]authCacheEntry),
		maxEntries:  16_384,
	}
}

func clampTTL(ttl time.Duration) time.Duration {
	if ttl < minAuthTTL {
		return minAuthTTL
	}
	if ttl > maxAuthTTL {
		return maxAuthTTL
	}
	return ttl
}

// SetClock replaces the clock (tests).
func (a *TurnAuthenticator) SetClock(now func() time.Time) {
	if now != nil {
		a.now = now
	}
}

// SetOnAllowed registers the success callback (relay registry binding).
func (a *TurnAuthenticator) SetOnAllowed(fn func(accountID, username string, bandwidthKbps int)) {
	a.onAllowed = fn
}

// Authenticate implements turn.AuthHandler. The returned userID is the account
// ID so the relay generator, quota handler and revocation watcher can group all
// allocations of one account.
func (a *TurnAuthenticator) Authenticate(attrs *turn.RequestAttributes) (string, []byte, bool) {
	if a == nil || a.secret == "" || a.resolver == nil || attrs == nil {
		return "", nil, false
	}
	expiry, accountID, _, ok := ParseAccountUsername(attrs.Username)
	if !ok || expiry.Unix() < a.now().Unix() {
		return "", nil, false
	}
	decision, cached := a.lookup(attrs.Username)
	if !cached || !decision.Allowed || decision.AccountID == "" {
		return "", nil, false
	}
	if decision.AccountID != accountID {
		return "", nil, false
	}
	if a.onAllowed != nil {
		a.onAllowed(decision.AccountID, attrs.Username, decision.BandwidthKbps)
	}
	password := Password(a.secret, attrs.Username)
	return decision.AccountID, turn.GenerateAuthKey(attrs.Username, attrs.Realm, password), true
}

func (a *TurnAuthenticator) lookup(username string) (TurnAuthDecision, bool) {
	now := a.now()
	a.mu.Lock()
	entry, ok := a.cache[username]
	a.mu.Unlock()
	if ok && now.Before(entry.expires) {
		return entry.decision, true
	}

	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	decision, err := a.resolver.ResolveTurnAuth(ctx, username)
	ttl := a.negativeTTL
	if err != nil {
		decision = TurnAuthDecision{Username: username, Allowed: false, Reason: DenyResolverError}
	} else if decision.Allowed {
		ttl = a.positiveTTL
	}
	decision.Username = username
	a.store(username, decision, ttl)
	return decision, true
}

func (a *TurnAuthenticator) store(username string, decision TurnAuthDecision, ttl time.Duration) {
	if username == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	now := a.now()
	for key, entry := range a.cache {
		if !now.Before(entry.expires) {
			delete(a.cache, key)
		}
	}
	if len(a.cache) >= a.maxEntries {
		for key := range a.cache {
			delete(a.cache, key)
			break
		}
	}
	a.cache[username] = authCacheEntry{decision: decision, expires: now.Add(ttl)}
}

// InvalidateUsername drops one cached credential decision (revoke path).
func (a *TurnAuthenticator) InvalidateUsername(username string) {
	if a == nil || username == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	delete(a.cache, username)
}

// InvalidateAccount drops every cached decision for an account (ban or
// bandwidth-zero path).
func (a *TurnAuthenticator) InvalidateAccount(accountID string) {
	if a == nil || accountID == "" {
		return
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	for username, entry := range a.cache {
		if entry.decision.AccountID == accountID {
			delete(a.cache, username)
		}
	}
}

// CachedEntry is one cached credential decision identity.
type CachedEntry struct {
	AccountID string
	Username  string
	Allowed   bool
}

// CachedEntries returns a snapshot of cached credential identities. The
// revocation watcher uses it to re-check accounts that currently have no live
// allocation but could still benefit from a positive cache entry.
func (a *TurnAuthenticator) CachedEntries() []CachedEntry {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	out := make([]CachedEntry, 0, len(a.cache))
	for username, entry := range a.cache {
		if entry.decision.AccountID == "" {
			continue
		}
		out = append(out, CachedEntry{
			AccountID: entry.decision.AccountID,
			Username:  username,
			Allowed:   entry.decision.Allowed,
		})
	}
	return out
}

// CachedAccountIDs returns the distinct account IDs in the positive cache
// (diagnostics/tests).
func (a *TurnAuthenticator) CachedAccountIDs() []string {
	if a == nil {
		return nil
	}
	a.mu.Lock()
	defer a.mu.Unlock()
	seen := make(map[string]struct{}, len(a.cache))
	out := make([]string, 0, len(a.cache))
	for _, entry := range a.cache {
		id := entry.decision.AccountID
		if id == "" {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
