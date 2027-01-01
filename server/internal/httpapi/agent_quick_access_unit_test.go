package httpapi

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"strings"
	"testing"

	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// TestAttachmentTokenDerivation pins the deterministic attachment-token
// derivation (change feat-agent-default-quick-access): same key + same token
// id always yields the same plaintext, different token ids yield distinct
// plaintexts, the result is "hive_" + 43 base64url chars (48 total), its
// tokenPrefixLength prefix matches, hashSecret(plaintext) != plaintext, and an
// absent/short AUTH_SECRET fails closed instead of deriving from an empty key.
func TestAttachmentTokenDerivation(t *testing.T) {
	secret := strings.Repeat("k", 32)
	key, err := endpointcrypto.DeriveAgentQuickTokenKey(secret)
	if err != nil {
		t.Fatalf("derive key: %v", err)
	}
	if len(key) != endpointcrypto.KeySize {
		t.Fatalf("key length = %d, want %d", len(key), endpointcrypto.KeySize)
	}
	idA := "11111111-1111-4111-8111-111111111111"
	idB := "22222222-2222-4222-8222-222222222222"

	a1 := attachmentTokenPlaintext(key, idA)
	a2 := attachmentTokenPlaintext(key, idA)
	b := attachmentTokenPlaintext(key, idB)
	if a1 != a2 {
		t.Errorf("derivation is not deterministic: %q vs %q", a1, a2)
	}
	if a1 == b {
		t.Errorf("different token ids produced the same plaintext: %q", a1)
	}
	if len(a1) != 48 || !strings.HasPrefix(a1, tokenPlaintextPrefix) {
		t.Errorf("plaintext = %q (len %d), want hive_ + 43 chars", a1, len(a1))
	}
	if !strings.HasPrefix(a1, tokenPlaintextPrefix) {
		t.Errorf("plaintext %q missing tokenPlaintextPrefix %q", a1, tokenPlaintextPrefix)
	}
	if got := a1[:tokenPrefixLength]; len(got) != tokenPrefixLength {
		t.Errorf("prefix length = %d, want %d", len(got), tokenPrefixLength)
	}
	// Independent expected-prefix assertion: the first 12 chars are "hive_" + the
	// first 7 base64url chars of the MAC, computed separately here.
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(attachmentTokenDeriveLabel))
	mac.Write([]byte(idA))
	wantPrefix := tokenPlaintextPrefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))[:tokenPrefixLength-len(tokenPlaintextPrefix)]
	if got := a1[:tokenPrefixLength]; got != wantPrefix {
		t.Errorf("prefix = %q, want %q", got, wantPrefix)
	}
	if hashSecret(a1) == a1 || len(hashSecret(a1)) != 64 {
		t.Errorf("hashSecret output shape unexpected: %q", hashSecret(a1))
	}
	// A different AUTH_SECRET yields a different key/plaintext.
	otherKey, err := endpointcrypto.DeriveAgentQuickTokenKey(strings.Repeat("x", 32))
	if err != nil {
		t.Fatalf("derive other key: %v", err)
	}
	if attachmentTokenPlaintext(otherKey, idA) == a1 {
		t.Errorf("different AUTH_SECRET produced the same plaintext")
	}
	// Derived token key is isolated from the at-rest encryption keys.
	encKey, err := endpointcrypto.DeriveKey(secret)
	if err != nil {
		t.Fatalf("derive encryption key: %v", err)
	}
	if string(encKey) == string(key) {
		t.Errorf("agent quick token key equals the endpoint header key (labels not isolated)")
	}
	// Empty / short AUTH_SECRET fails closed at derivation.
	for _, bad := range []string{"", "short", strings.Repeat("a", endpointcrypto.MinSecretLength-1)} {
		if _, err := endpointcrypto.DeriveAgentQuickTokenKey(bad); err == nil {
			t.Errorf("DeriveAgentQuickTokenKey(%q) accepted a short/empty secret", bad)
		}
	}
	a := &api{cfg: Config{AuthSecret: ""}}
	if _, apiErr := a.agentQuickTokenKey(); apiErr == nil {
		t.Errorf("empty AUTH_SECRET must yield a readable configuration error")
	} else if apiErr.Status() != 503 {
		t.Errorf("empty AUTH_SECRET error status = %d, want 503", apiErr.Status())
	}
	// newUUIDv4 returns a lowercase v4 UUID.
	id, err := newUUIDv4()
	if err != nil {
		t.Fatalf("newUUIDv4: %v", err)
	}
	if len(id) != 36 || !uuidPattern.MatchString(id) || id[14] != '4' {
		t.Errorf("newUUIDv4 = %q, want v4 UUID", id)
	}
}
