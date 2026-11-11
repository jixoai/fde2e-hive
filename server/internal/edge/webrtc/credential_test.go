package webrtc

import (
	"errors"
	"reflect"
	"strings"
	"testing"
	"time"
)

// nodeTestTurnSecret is the frozen fixture secret from the Node test suite
// (apps/webrtc-worker/test/helpers.ts, TEST_TURN_SECRET). It is a test-only
// value, never a production secret. The golden credentials below were
// produced by the Node implementation with this exact secret.
const nodeTestTurnSecret = "turn-test-secret-0123456789abcdef"

func TestMintGoldenNormal(t *testing.T) {
	// Frozen vector from apps/webrtc-worker/test/credential-math.test.ts:
	// nowMs=1_760_000_000_000, ttl=3600, sub=u_demo.
	minted, err := Mint(nodeTestTurnSecret, "u_demo", 3600, time.UnixMilli(1_760_000_000_000))
	if err != nil {
		t.Fatalf("Mint: %v", err)
	}
	if minted.Username != "1760003600:u_demo" {
		t.Fatalf("username = %q", minted.Username)
	}
	if minted.Password != "oL0ycWIIrOt6YuDRnBlI8PfBeQw=" {
		t.Fatalf("credential = %q (Node golden mismatch)", minted.Password)
	}
	if got := minted.ExpiresAt.Format(time.RFC3339); got != "2025-10-09T09:53:20Z" {
		t.Fatalf("expiresAt = %q", got)
	}
	// Independent recomputation must agree with the frozen vector.
	if got := Password(nodeTestTurnSecret, minted.Username); got != minted.Password {
		t.Fatalf("Password() drift: %q", got)
	}
}

func TestValidateGoldenGroups(t *testing.T) {
	now := time.Unix(1_760_000_000, 0)

	t.Run("normal credential is valid before expiry", func(t *testing.T) {
		// Node: turnCredentialPassword(secret, "1760003600:u_demo")
		if err := Validate(nodeTestTurnSecret, "1760003600:u_demo", "oL0ycWIIrOt6YuDRnBlI8PfBeQw=", now); err != nil {
			t.Fatalf("valid credential rejected: %v", err)
		}
	})

	t.Run("expired credential is rejected", func(t *testing.T) {
		// Node: turnCredentialPassword(secret, "1700000000:u_old")
		const credential = "ZIIra+u215zdd6WLAsSdElW9PVU="
		if err := Validate(nodeTestTurnSecret, "1700000000:u_old", credential, now); !errors.Is(err, ErrExpired) {
			t.Fatalf("err = %v, want ErrExpired", err)
		}
		// One second before expiry it is still accepted (coturn compares <).
		if err := Validate(nodeTestTurnSecret, "1700000000:u_old", credential, time.Unix(1_699_999_999, 0)); err != nil {
			t.Fatalf("credential rejected before expiry: %v", err)
		}
	})

	t.Run("unknown account credential is cryptographically valid (REST has no account table)", func(t *testing.T) {
		// Node: turnCredentialPassword(secret, "1760003600:u_unknown")
		// coturn validates the HMAC only; account bans/quotas are enforced at
		// issuance. The issuer denies unknown accounts (quota_test.go).
		const credential = "oLDV9+LZL7+sLBUbpwFaOzHnUOM="
		if err := Validate(nodeTestTurnSecret, "1760003600:u_unknown", credential, now); err != nil {
			t.Fatalf("unknown-account credential should still validate: %v", err)
		}
	})

	t.Run("foreign secret is rejected", func(t *testing.T) {
		if err := Validate("another-secret", "1760003600:u_demo", "oL0ycWIIrOt6YuDRnBlI8PfBeQw=", now); !errors.Is(err, ErrInvalidCredential) {
			t.Fatalf("err = %v, want ErrInvalidCredential", err)
		}
	})

	t.Run("malformed username is rejected", func(t *testing.T) {
		for _, username := range []string{"", "u_demo", "not-a-timestamp:u_demo"} {
			if err := Validate(nodeTestTurnSecret, username, "x", now); !errors.Is(err, ErrInvalidCredential) {
				t.Fatalf("username %q: err = %v", username, err)
			}
		}
	})
}

func TestMintValidation(t *testing.T) {
	now := time.Unix(0, 0)
	if _, err := Mint(nodeTestTurnSecret, "u1", TTLMinSeconds, now); err != nil {
		t.Fatalf("min TTL rejected: %v", err)
	}
	if _, err := Mint(nodeTestTurnSecret, "u1", TTLMaxSeconds, now); err != nil {
		t.Fatalf("max TTL rejected: %v", err)
	}
	for _, ttl := range []int{TTLMinSeconds - 1, TTLMaxSeconds + 1, -1} {
		if _, err := Mint(nodeTestTurnSecret, "u1", ttl, now); !errors.Is(err, ErrInvalidTTL) {
			t.Fatalf("ttl %d: err = %v", ttl, err)
		}
	}
	for _, sub := range []string{"", "bad:sub", "bad sub", "a2345678901234567890123456789012345678901234567890123456789012345"} {
		if _, err := Mint(nodeTestTurnSecret, sub, 600, now); !errors.Is(err, ErrInvalidSub) {
			t.Fatalf("sub %q: err = %v", sub, err)
		}
	}
	// Boundary: exactly 64 chars is allowed, 65 is not.
	if _, err := Mint(nodeTestTurnSecret, strings.Repeat("a", 64), 600, now); err != nil {
		t.Fatalf("64-char sub rejected: %v", err)
	}
}

func TestParseUsername(t *testing.T) {
	expiry, sub, ok := ParseUsername("1760003600:team:alice")
	if !ok || sub != "team:alice" || expiry.Unix() != 1_760_003_600 {
		t.Fatalf("parse = %v %q %v", expiry, sub, ok)
	}
	if _, _, ok := ParseUsername("u_demo"); ok {
		t.Fatal("username without expiry must not parse")
	}
}

func TestBuildIceServers(t *testing.T) {
	stunOnly := BuildIceServers("stun:webrtc.fde2e.com:3478", "webrtc.fde2e.com", 3479, "", "")
	wantStunOnly := []IceServer{{URLs: []string{"stun:webrtc.fde2e.com:3478"}}}
	if !reflect.DeepEqual(stunOnly, wantStunOnly) {
		t.Fatalf("stun-only = %#v", stunOnly)
	}

	withTurn := BuildIceServers("stun:webrtc.fde2e.com:3478", "webrtc.fde2e.com", 3479, "1760003600:u_demo", "secret-value")
	wantWithTurn := []IceServer{
		{URLs: []string{"stun:webrtc.fde2e.com:3478"}},
		{
			URLs: []string{
				"turn:webrtc.fde2e.com:3479?transport=udp",
				"turn:webrtc.fde2e.com:3479?transport=tcp",
			},
			Username:   "1760003600:u_demo",
			Credential: "secret-value",
		},
	}
	if !reflect.DeepEqual(withTurn, wantWithTurn) {
		t.Fatalf("with turn = %#v", withTurn)
	}
}
