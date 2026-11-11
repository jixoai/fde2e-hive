package webrtc

import (
	"context"
	"testing"
	"time"
)

func TestRevocationClosesAllocationsAndRejectsReallocation(t *testing.T) {
	const accountID = "33333333-3333-4333-8333-333333333333"
	now := time.Now()
	credential, err := MintLong(nodeTestTurnSecret, accountID, "revoke01", now)
	if err != nil {
		t.Fatalf("MintLong: %v", err)
	}
	resolver := &fakeTurnAuthResolver{
		decisions: map[string]TurnAuthDecision{
			credential.Username: {Allowed: true, AccountID: accountID, BandwidthKbps: 2000},
		},
		states: map[string]TurnAccountState{
			credential.Username: {
				Username: credential.Username, AccountID: accountID,
				AccountStatus: AccountStatusActive, Found: true, BandwidthKbps: 2000,
			},
		},
	}
	server := startTestTURNServer(t, func(cfg *TURNConfig) {
		cfg.AuthResolver = resolver
		cfg.AuthPositiveTTL = 30 * time.Second
		cfg.AuthNegativeTTL = 10 * time.Second
		cfg.AllocationQuota = 2
	})

	relayed, cleanup, err := allocate(t, server, credential.Username, credential.Password)
	if err != nil {
		t.Fatalf("allocate: %v", err)
	}
	defer cleanup()
	if relayed.LocalAddr() == nil {
		t.Fatal("allocation has no relay address")
	}
	waitFor(t, 2*time.Second, func() bool {
		return server.Registry().AllocationCount(accountID) == 1
	}, "allocation registry did not track the allocation")
	if got := server.Registry().Bandwidth(accountID); got != 2000 {
		t.Fatalf("bucket bandwidth = %d, want 2000", got)
	}

	// Revoke the credential and ban-equivalent state; the reconciler closes the
	// live relay socket and invalidates the auth cache.
	resolver.setDecision(credential.Username, TurnAuthDecision{
		Allowed: false, AccountID: accountID, Reason: DenyRevoked,
	})
	resolver.mu.Lock()
	resolver.states[credential.Username] = TurnAccountState{
		Username: credential.Username, AccountID: accountID,
		AccountStatus: AccountStatusActive, Found: true, Revoked: true, BandwidthKbps: 2000,
	}
	resolver.mu.Unlock()

	if err := server.CheckRevocations(context.Background()); err != nil {
		t.Fatalf("CheckRevocations: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return server.Registry().AllocationCount(accountID) == 0
	}, "revocation did not close the allocation")

	// A fresh Allocate with the revoked credential must be rejected (the auth
	// cache was invalidated by the same reconciler pass).
	client := newTURNClient(t, server, credential.Username, credential.Password)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	if _, err := client.AllocateWithContext(ctx); err == nil {
		t.Fatal("revoked credential obtained a new allocation")
	}
}

func TestRevocationClosesAllocationsOnAccountBan(t *testing.T) {
	const accountID = "44444444-4444-4444-8444-444444444444"
	now := time.Now()
	credential, err := MintLong(nodeTestTurnSecret, accountID, "ban00001", now)
	if err != nil {
		t.Fatalf("MintLong: %v", err)
	}
	resolver := &fakeTurnAuthResolver{
		decisions: map[string]TurnAuthDecision{
			credential.Username: {Allowed: true, AccountID: accountID, BandwidthKbps: 2000},
		},
		states: map[string]TurnAccountState{
			credential.Username: {
				Username: credential.Username, AccountID: accountID,
				AccountStatus: AccountStatusActive, Found: true, BandwidthKbps: 2000,
			},
		},
	}
	server := startTestTURNServer(t, func(cfg *TURNConfig) {
		cfg.AuthResolver = resolver
		cfg.AuthPositiveTTL = 30 * time.Second
		cfg.AuthNegativeTTL = 10 * time.Second
	})
	_, cleanup, err := allocate(t, server, credential.Username, credential.Password)
	if err != nil {
		t.Fatalf("allocate: %v", err)
	}
	defer cleanup()
	waitFor(t, 2*time.Second, func() bool {
		return server.Registry().AllocationCount(accountID) == 1
	}, "allocation was not tracked")

	// Account ban: credential row is not revoked, but the account status is.
	resolver.setDecision(credential.Username, TurnAuthDecision{
		Allowed: false, AccountID: accountID, Reason: DenyAccountBanned,
	})
	resolver.mu.Lock()
	resolver.states[credential.Username] = TurnAccountState{
		Username: credential.Username, AccountID: accountID,
		AccountStatus: AccountStatusBanned, Found: true, BandwidthKbps: 2000,
	}
	resolver.mu.Unlock()
	if err := server.CheckRevocations(context.Background()); err != nil {
		t.Fatalf("CheckRevocations: %v", err)
	}
	waitFor(t, 2*time.Second, func() bool {
		return server.Registry().AllocationCount(accountID) == 0
	}, "account ban did not close the allocation")
}

func waitFor(t *testing.T, timeout time.Duration, condition func() bool, message string) {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		if condition() {
			return
		}
		time.Sleep(10 * time.Millisecond)
	}
	t.Fatalf("%s (timeout %s)", message, timeout)
}
