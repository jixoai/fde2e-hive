package httpapi

import (
	"crypto/sha256"
	"encoding/hex"
	"testing"
	"time"
)

func TestHashServiceLeaseToken(t *testing.T) {
	token := "lease-token-example"
	digest := sha256.Sum256([]byte(token))
	want := hex.EncodeToString(digest[:])
	if got := hashServiceLeaseToken(token); got != want {
		t.Fatalf("hashServiceLeaseToken() = %q, want %q", got, want)
	}
	if got := hashServiceLeaseToken(token); got == token {
		t.Fatal("lease token was stored without hashing")
	}
}

func TestServiceLeaseClaimArbitration(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	tests := []struct {
		name          string
		state         string
		finished      bool
		expiresAt     time.Time
		wantClaimable bool
	}{
		{name: "no lease", state: "uploading", expiresAt: time.Unix(0, 0), wantClaimable: true},
		{name: "expired lease can be reclaimed", state: "running", expiresAt: now.Add(-time.Second), wantClaimable: true},
		{name: "active lease excludes second provider", state: "uploading", expiresAt: now.Add(time.Second), wantClaimable: false},
		{name: "terminal state cannot be claimed", state: "succeeded", expiresAt: time.Unix(0, 0), wantClaimable: false},
		{name: "finished task cannot be claimed", state: "running", finished: true, expiresAt: time.Unix(0, 0), wantClaimable: false},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := serviceLeaseCanClaim(tt.state, tt.finished, tt.expiresAt, now); got != tt.wantClaimable {
				t.Fatalf("serviceLeaseCanClaim() = %t, want %t", got, tt.wantClaimable)
			}
		})
	}
}

func TestServiceLeaseTokenMatches(t *testing.T) {
	now := time.Date(2026, time.December, 16, 12, 0, 0, 0, time.UTC)
	token := "lease-token-example"
	hash := hashServiceLeaseToken(token)
	if !serviceLeaseTokenMatches(token, hash, now.Add(time.Second), now) {
		t.Fatal("matching live token was rejected")
	}
	if serviceLeaseTokenMatches("different-token", hash, now.Add(time.Second), now) {
		t.Fatal("mismatched token was accepted")
	}
	if serviceLeaseTokenMatches(token, hash, now, now) {
		t.Fatal("expired token was accepted")
	}
	if serviceLeaseTokenMatches("", hash, now.Add(time.Second), now) {
		t.Fatal("empty token was accepted")
	}
}
