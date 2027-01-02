package attachmenttoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"
)

// TestPlaintext pins the deterministic attachment-token derivation contract:
// same key + same token id always yields the same plaintext, different token
// ids yield distinct plaintexts, the result is "hive_" + 43 base64url chars
// (48 total), Prefix returns its 12-char display prefix, and a different key
// yields a different plaintext.
func TestPlaintext(t *testing.T) {
	key := []byte(strings.Repeat("k", 32))
	idA := "11111111-1111-4111-8111-111111111111"
	idB := "22222222-2222-4222-8222-222222222222"

	a1 := Plaintext(key, idA)
	a2 := Plaintext(key, idA)
	b := Plaintext(key, idB)
	if a1 != a2 {
		t.Errorf("derivation is not deterministic: %q vs %q", a1, a2)
	}
	if a1 == b {
		t.Errorf("different token ids produced the same plaintext: %q", a1)
	}
	if len(a1) != PlaintextLength || PlaintextLength != 48 || !strings.HasPrefix(a1, PlaintextPrefix) {
		t.Errorf("plaintext = %q (len %d), want hive_ + 43 chars (48)", a1, len(a1))
	}
	if got := Prefix(a1); len(got) != PrefixLength || got != a1[:PrefixLength] {
		t.Errorf("Prefix = %q (len %d), want first %d chars", got, len(got), PrefixLength)
	}

	// Independent expected-value assertion: the MAC is computed separately here
	// so a label/prefix/encoding drift is caught.
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte("attachment-token\x00"))
	mac.Write([]byte(idA))
	want := "hive_" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	if a1 != want {
		t.Errorf("Plaintext = %q, want independent HMAC %q", a1, want)
	}
	wantPrefix := "hive_" + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:PrefixLength-len("hive_")]
	if got := Prefix(a1); got != wantPrefix {
		t.Errorf("Prefix = %q, want %q", got, wantPrefix)
	}

	// A different key must produce a different plaintext (no keyless/empty-key
	// fallback equals the real derivation).
	otherKey := []byte(strings.Repeat("x", 32))
	if Plaintext(otherKey, idA) == a1 {
		t.Errorf("different key produced the same plaintext")
	}
	if Plaintext(nil, idA) == a1 {
		t.Errorf("empty key produced the same plaintext as a real key")
	}

	// The label isolates the namespace: a raw HMAC over the id alone differs.
	rawMAC := hmac.New(sha256.New, key)
	rawMAC.Write([]byte(idA))
	if Plaintext(key, idA) == "hive_"+base64.RawURLEncoding.EncodeToString(rawMAC.Sum(nil)) {
		t.Errorf("label is not bound into the MAC")
	}

	// Prefix on short input is returned unchanged instead of panicking.
	if got := Prefix("hive_"); got != "hive_" {
		t.Errorf("Prefix(short) = %q, want unchanged", got)
	}
	if got := Prefix(""); got != "" {
		t.Errorf("Prefix(empty) = %q, want empty", got)
	}
}
