package webrtc

import (
	"context"
	"errors"
	"sync"
	"testing"
	"time"

	"github.com/pion/turn/v5"
)

const testAuthAccountID = "11111111-1111-4111-8111-111111111111"

type fakeTurnAuthResolver struct {
	mu         sync.Mutex
	decisions  map[string]TurnAuthDecision
	states     map[string]TurnAccountState
	calls      int
	stateCalls int
	err        error
}

func (f *fakeTurnAuthResolver) ResolveTurnAuth(_ context.Context, username string) (TurnAuthDecision, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.calls++
	if f.err != nil {
		return TurnAuthDecision{}, f.err
	}
	decision, ok := f.decisions[username]
	if !ok {
		return TurnAuthDecision{Username: username, Allowed: false, Reason: DenyMissingCredential}, nil
	}
	return decision, nil
}

func (f *fakeTurnAuthResolver) ResolveTurnAccountStates(_ context.Context, usernames []string) (map[string]TurnAccountState, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.stateCalls++
	if f.err != nil {
		return nil, f.err
	}
	out := make(map[string]TurnAccountState, len(usernames))
	for _, username := range usernames {
		if state, ok := f.states[username]; ok {
			out[username] = state
		}
	}
	return out, nil
}

func (f *fakeTurnAuthResolver) callCount() int {
	f.mu.Lock()
	defer f.mu.Unlock()
	return f.calls
}

func (f *fakeTurnAuthResolver) setDecision(username string, decision TurnAuthDecision) {
	f.mu.Lock()
	defer f.mu.Unlock()
	f.decisions[username] = decision
}

func TestTurnAuthenticatorCachesAndInvalidates(t *testing.T) {
	secret := "turn-auth-test-secret"
	now := time.Unix(1_800_000_000, 0).UTC()
	credential, err := MintLong(secret, testAuthAccountID, "nonce123", now)
	if err != nil {
		t.Fatalf("MintLong: %v", err)
	}

	resolver := &fakeTurnAuthResolver{
		decisions: map[string]TurnAuthDecision{
			credential.Username: {Allowed: true, AccountID: testAuthAccountID, BandwidthKbps: 2000},
		},
		states: map[string]TurnAccountState{},
	}
	auth := NewTurnAuthenticator(secret, resolver, 30*time.Second, 10*time.Second)
	current := now
	auth.SetClock(func() time.Time { return current })
	allowedCalls := 0
	auth.SetOnAllowed(func(accountID, username string, bandwidth int) {
		allowedCalls++
		if accountID != testAuthAccountID || bandwidth != 2000 {
			t.Errorf("onAllowed = %s/%d", accountID, bandwidth)
		}
	})

	attrs := &turn.RequestAttributes{Username: credential.Username, Realm: DefaultTURNRealm}
	userID, key, ok := auth.Authenticate(attrs)
	if !ok || userID != testAuthAccountID {
		t.Fatalf("first auth = %q, %v, %v", userID, ok, key != nil)
	}
	wantKey := turn.GenerateAuthKey(credential.Username, DefaultTURNRealm, credential.Password)
	if string(key) != string(wantKey) {
		t.Fatal("auth key does not match the REST password")
	}
	if _, _, ok := auth.Authenticate(attrs); !ok {
		t.Fatal("cached auth failed")
	}
	if calls := resolver.callCount(); calls != 1 {
		t.Fatalf("resolver calls = %d, want 1 (positive cache)", calls)
	}

	// Positive cache expires after 30s.
	current = now.Add(31 * time.Second)
	if _, _, ok := auth.Authenticate(attrs); !ok {
		t.Fatal("auth after positive TTL failed")
	}
	if calls := resolver.callCount(); calls != 2 {
		t.Fatalf("resolver calls = %d, want 2", calls)
	}

	// Revoked: negative cache (10s) must not hammer the resolver.
	resolver.setDecision(credential.Username, TurnAuthDecision{
		Allowed: false, AccountID: testAuthAccountID, Reason: DenyRevoked,
	})
	current = now.Add(62 * time.Second)
	if _, _, ok := auth.Authenticate(attrs); ok {
		t.Fatal("revoked credential authenticated")
	}
	if _, _, ok := auth.Authenticate(attrs); ok {
		t.Fatal("revoked credential authenticated from negative cache")
	}
	if calls := resolver.callCount(); calls != 3 {
		t.Fatalf("resolver calls = %d, want 3 (negative cache)", calls)
	}

	// After the negative TTL the resolver is consulted again.
	current = now.Add(73 * time.Second)
	if _, _, ok := auth.Authenticate(attrs); ok {
		t.Fatal("revoked credential authenticated")
	}
	if calls := resolver.callCount(); calls != 4 {
		t.Fatalf("resolver calls = %d, want 4", calls)
	}

	// InvalidateAccount drops the cached denial immediately.
	auth.InvalidateAccount(testAuthAccountID)
	if _, _, ok := auth.Authenticate(attrs); ok {
		t.Fatal("revoked credential authenticated")
	}
	if calls := resolver.callCount(); calls != 5 {
		t.Fatalf("resolver calls = %d, want 5 after InvalidateAccount", calls)
	}
	if allowedCalls != 3 {
		t.Fatalf("onAllowed calls = %d, want 3", allowedCalls)
	}
}

func TestTurnAuthenticatorRejectsExpiredAndMismatched(t *testing.T) {
	secret := "turn-auth-test-secret"
	now := time.Unix(1_800_000_000, 0).UTC()
	expired, err := MintAt(secret, testAuthAccountID, "old", time.Unix(now.Unix()-1, 0), now)
	if err != nil {
		t.Fatalf("MintAt: %v", err)
	}
	resolver := &fakeTurnAuthResolver{
		decisions: map[string]TurnAuthDecision{
			expired.Username: {Allowed: true, AccountID: testAuthAccountID},
		},
	}
	auth := NewTurnAuthenticator(secret, resolver, 30*time.Second, 10*time.Second)
	auth.SetClock(func() time.Time { return now })
	if _, _, ok := auth.Authenticate(&turn.RequestAttributes{Username: expired.Username, Realm: DefaultTURNRealm}); ok {
		t.Fatal("expired username authenticated")
	}
	if calls := resolver.callCount(); calls != 0 {
		t.Fatalf("resolver calls = %d, want 0 for an expired username", calls)
	}

	valid, err := MintLong(secret, testAuthAccountID, "nonce", now)
	if err != nil {
		t.Fatalf("MintLong: %v", err)
	}
	resolver.decisions[valid.Username] = TurnAuthDecision{
		Allowed: true, AccountID: "22222222-2222-4222-8222-222222222222",
	}
	if _, _, ok := auth.Authenticate(&turn.RequestAttributes{Username: valid.Username, Realm: DefaultTURNRealm}); ok {
		t.Fatal("mismatched account authenticated")
	}
}

func TestTurnAuthenticatorFailsClosedOnResolverError(t *testing.T) {
	secret := "turn-auth-test-secret"
	now := time.Unix(1_800_000_000, 0).UTC()
	credential, err := MintLong(secret, testAuthAccountID, "nonce", now)
	if err != nil {
		t.Fatalf("MintLong: %v", err)
	}
	resolver := &fakeTurnAuthResolver{err: errors.New("database down")}
	auth := NewTurnAuthenticator(secret, resolver, 30*time.Second, 10*time.Second)
	auth.SetClock(func() time.Time { return now })
	if _, _, ok := auth.Authenticate(&turn.RequestAttributes{Username: credential.Username, Realm: DefaultTURNRealm}); ok {
		t.Fatal("resolver failure authenticated")
	}
}

func TestMintLongAndParseAccountUsername(t *testing.T) {
	secret := "turn-auth-test-secret"
	now := time.Unix(1_800_000_000, 0).UTC()
	credential, err := MintLong(secret, testAuthAccountID, "nonce99", now)
	if err != nil {
		t.Fatalf("MintLong: %v", err)
	}
	if credential.ExpiresAt.Unix() != LongCredentialExpiryUnix {
		t.Fatalf("expiry = %d, want %d", credential.ExpiresAt.Unix(), LongCredentialExpiryUnix)
	}
	expiry, accountID, nonce, ok := ParseAccountUsername(credential.Username)
	if !ok || accountID != testAuthAccountID || nonce != "nonce99" || expiry.Unix() != LongCredentialExpiryUnix {
		t.Fatalf("parse = %v %q %q %v", expiry, accountID, nonce, ok)
	}
	if credential.Password != Password(secret, credential.Username) {
		t.Fatal("password is not the REST HMAC")
	}
	if PasswordHash(credential.Password) == credential.Password {
		t.Fatal("PasswordHash returned the plaintext")
	}
}
