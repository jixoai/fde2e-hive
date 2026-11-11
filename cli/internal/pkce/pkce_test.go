package pkce

import (
	"bytes"
	"crypto/rand"
	"encoding/base64"
	"regexp"
	"testing"
)

// RFC 7636 Appendix B test vector.
func TestChallengeRFC7636Vector(t *testing.T) {
	verifier := "dBjftJeZ4CVP-mB92K27uhbUJU1p1r_wW1gFWFOEjXk"
	want := "E9Melhoa2OwvFrEMTJguCHaoeK1t8URWbuGJSstw-cM"
	if got := Challenge(verifier); got != want {
		t.Fatalf("Challenge = %q, want %q", got, want)
	}
}

func TestNewVerifierShape(t *testing.T) {
	pattern := regexp.MustCompile(`^[A-Za-z0-9._~-]{43,128}$`)
	for i := 0; i < 20; i++ {
		verifier, err := NewVerifier(rand.Reader)
		if err != nil {
			t.Fatalf("NewVerifier: %v", err)
		}
		if !pattern.MatchString(verifier) {
			t.Fatalf("verifier %q does not match the server rule", verifier)
		}
		decoded, err := base64.RawURLEncoding.DecodeString(verifier)
		if err != nil || len(decoded) != VerifierBytes {
			t.Fatalf("verifier decodes to %d bytes (err=%v), want %d", len(decoded), err, VerifierBytes)
		}
		challenge := Challenge(verifier)
		if !pattern.MatchString(challenge) {
			t.Fatalf("challenge %q does not match the 43-128 character rule", challenge)
		}
	}
}

func TestNewPairUsesSameSource(t *testing.T) {
	seed := make([]byte, VerifierBytes+StateBytes)
	for i := range seed {
		seed[i] = byte(i)
	}
	verifier, challenge, state, err := NewPair(bytes.NewReader(seed))
	if err != nil {
		t.Fatalf("NewPair: %v", err)
	}
	if challenge != Challenge(verifier) {
		t.Fatal("challenge does not derive from verifier")
	}
	if len(state) != StateBytes*2 {
		t.Fatalf("state length = %d, want %d hex chars", len(state), StateBytes*2)
	}
	if !regexp.MustCompile(`^[0-9a-f]+$`).MatchString(state) {
		t.Fatalf("state %q is not lowercase hex", state)
	}
}

func TestNewVerifierShortReader(t *testing.T) {
	if _, err := NewVerifier(bytes.NewReader([]byte{1, 2, 3})); err == nil {
		t.Fatal("short random source should error")
	}
}
