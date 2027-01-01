package testfixture

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/auth"
)

// Token constants mirror the httpapi token contract (hive_ prefix, 32 random
// bytes base64url, 12-char display prefix, 64-char sha256 hex hash).
const (
	tokenPlaintextPrefix = "hive_"
	tokenRandomBytes     = 32
	tokenPrefixLength    = 12
	tokenNameMaxLength   = 64

	minTokenExpiresDays = 1
	maxTokenExpiresDays = 90
	defaultExpiresDays  = 30
)

// hashSecret is the single hashing convention for token material: lowercase
// sha256 hex. Plaintext never reaches the database or the logs.
func hashSecret(secret string) string {
	sum := sha256.Sum256([]byte(secret))
	return hex.EncodeToString(sum[:])
}

// newOpaqueToken returns a URL-safe random string with the given entropy.
func newOpaqueToken(randomBytes int) (string, error) {
	buf := make([]byte, randomBytes)
	if _, err := rand.Read(buf); err != nil {
		return "", err
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// newTokenPlaintext mints a hive_ token and returns plaintext + display prefix.
func newTokenPlaintext() (plaintext, prefix string, err error) {
	body, err := newOpaqueToken(tokenRandomBytes)
	if err != nil {
		return "", "", err
	}
	plaintext = tokenPlaintextPrefix + body
	return plaintext, plaintext[:tokenPrefixLength], nil
}

// newUUIDv4 returns a random RFC 4122 version 4 UUID in canonical text form.
func newUUIDv4() (string, error) {
	var b [16]byte
	if _, err := rand.Read(b[:]); err != nil {
		return "", err
	}
	b[6] = (b[6] & 0x0f) | 0x40
	b[8] = (b[8] & 0x3f) | 0x80
	return fmt.Sprintf("%x-%x-%x-%x-%x", b[0:4], b[4:6], b[6:8], b[8:10], b[10:16]), nil
}

// runShortHex is the 8-character lowercase hex prefix of a run id (uuid
// dashes stripped) used to make auto-generated usernames recognizable.
func runShortHex(runID string) string {
	clean := strings.ToLower(strings.ReplaceAll(runID, "-", ""))
	if len(clean) > 8 {
		clean = clean[:8]
	}
	for len(clean) < 8 {
		clean += "0"
	}
	return clean
}

// autoUsername builds fx + runShortHex + sanitized key, truncated to the
// accounts username limit (30 chars: 2 + 8 + up to 20).
func autoUsername(runShort, key string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(key) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		}
	}
	cleanKey := b.String()
	if len(cleanKey) > 20 {
		cleanKey = cleanKey[:20]
	}
	return "fx" + runShort + cleanKey
}

// initialPasswordAlphabet matches httpapi.newInitialPassword (base58: no 0/O/I/l)
// so support staff see one shape across implementations.
const initialPasswordAlphabet = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// newInitialPassword returns a 16-character high-entropy password.
func newInitialPassword() (string, error) {
	const length = 16
	out := make([]byte, length)
	buf := make([]byte, length*2)
	limit := byte(256 - (256 % len(initialPasswordAlphabet)))
	filled := 0
	for filled < length {
		if _, err := rand.Read(buf); err != nil {
			return "", fmt.Errorf("read random bytes: %w", err)
		}
		for _, b := range buf {
			if b >= limit {
				continue
			}
			out[filled] = initialPasswordAlphabet[int(b)%len(initialPasswordAlphabet)]
			filled++
			if filled == length {
				break
			}
		}
	}
	return string(out), nil
}

// validateAccountUsername normalizes and validates a caller-provided username
// exactly like the admin account-create contract.
func validateAccountUsername(raw string) (string, error) {
	return auth.ValidateUsername(raw)
}

func normalizeAccountUsername(raw string) (string, error) {
	return auth.ValidateUsername(raw)
}

func hashPassword(password string) (string, error) {
	return auth.HashPassword(password)
}

func expiresIso(t time.Time) string {
	return t.UTC().Format(time.RFC3339)
}
