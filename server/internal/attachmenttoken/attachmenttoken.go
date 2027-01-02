// Package attachmenttoken defines the deterministic plaintext derivation for
// attachment (agent quick-access) tokens.
//
// A token row's plaintext is:
//
//	"hive_" + base64url(HMAC-SHA256(key, "attachment-token\x00" + tokenID))
//
// where key is derived from AUTH_SECRET by
// endpointcrypto.DeriveAgentQuickTokenKey. The database only stores the sha256
// hash; both the production quick-access path (internal/httpapi) and the test
// fixture harness (internal/testfixture) MUST derive through this package so a
// fixture-minted token is recognized as current (never mistaken for a legacy
// random token and rotated by GET /api/agent-quick-access).
package attachmenttoken

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
)

const (
	// PlaintextPrefix marks every Hive token plaintext.
	PlaintextPrefix = "hive_"
	// PrefixLength is the length of the non-secret display prefix stored on
	// the token row (PlaintextPrefix + the first base64url MAC characters).
	PrefixLength = 12
	// DeriveLabel binds the MAC to the attachment-token namespace only: a MAC
	// over any other input (or under another label) can never equal a token
	// plaintext.
	DeriveLabel = "attachment-token\x00"
	// PlaintextLength is len(PlaintextPrefix) + base64url(32-byte MAC): 48.
	PlaintextLength = len(PlaintextPrefix) + 43
)

// Plaintext deterministically derives an attachment token plaintext from its
// token row id: "hive_" + base64url(HMAC-SHA256(key, "attachment-token\x00"+
// tokenID)) (32-byte MAC -> 43 chars, 48 total).
func Plaintext(key []byte, tokenID string) string {
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(DeriveLabel))
	mac.Write([]byte(tokenID))
	return PlaintextPrefix + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
}

// Prefix returns the non-secret display prefix (first PrefixLength characters)
// of a token plaintext. A shorter input is returned unchanged.
func Prefix(plaintext string) string {
	if len(plaintext) <= PrefixLength {
		return plaintext
	}
	return plaintext[:PrefixLength]
}
