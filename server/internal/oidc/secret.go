// Token/code primitives shared by the storage layer. Everything the database
// stores is a one-way hash; plaintext only ever leaves in the OAuth response.
package oidc

import (
	"crypto/rand"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"

	"github.com/jackc/pgx/v5"
)

// pgErrNoRows is the sentinel for "no such row" across the sqlc surface.
var pgErrNoRows = pgx.ErrNoRows

// hashSecret is the single hashing convention for codes, refresh tokens and
// client secrets: lowercase sha256 hex.
func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// newOpaqueToken returns a base64url random string with n bytes of entropy.
func newOpaqueToken(n int) (string, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// subtleCompare compares two equal-purpose hex strings without leaking their
// contents through timing. Different lengths compare unequal immediately,
// which is public information anyway.
func subtleCompare(a, b string) int {
	if len(a) != len(b) {
		return -1
	}
	return subtle.ConstantTimeCompare([]byte(a), []byte(b))
}

// stringValue dereferences an optional string column projection.
func stringValue(v *string) string {
	if v == nil {
		return ""
	}
	return *v
}

// NewClientSecret returns a 256-bit base64url client secret. The plaintext is
// shown exactly once (create/rotate response); only HashSecretHex is stored.
func NewClientSecret() (string, error) { return newOpaqueToken(clientSecretBytes) }

// HashSecretHex exposes the storage convention to the HTTP layer without
// duplicating the hashing rule.
func HashSecretHex(secret string) string { return hashSecret(secret) }
