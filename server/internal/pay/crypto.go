package pay

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"regexp"
	"strings"

	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

// Secret formats (design §2.1):
//   - appid: "app_" + 16..32 alphanumeric characters (we generate 24)
//   - api secret plaintext: "pp_api_" + base64url(32 bytes) == 43 chars
//   - webhook signing secret: 32 random bytes stored sealed; shown as
//     "pp_wh_" + base64url(32 bytes)
//   - checkout token: 32 random bytes base64url(43 chars); only sha256 stored
const (
	appIDPrefix         = "app_"
	apiSecretPrefix     = "pp_api_"
	webhookSecretPrefix = "pp_wh_"
	appIDRandomLength   = 24
	secretRandomBytes   = 32
	checkoutTokenBytes  = 32
	apiSecretMaskPrefix = 11 // "pp_api_" + 4 chars
)

// NewID returns a lowercase RFC 4122 v4 UUID string generated in-app so
// ciphertext AAD can bind the row id before the INSERT.
func NewID() (string, error) {
	buf := make([]byte, 16)
	if _, err := rand.Read(buf); err != nil {
		return "", fmt.Errorf("pay: read randomness: %w", err)
	}
	buf[6] = (buf[6] & 0x0f) | 0x40
	buf[8] = (buf[8] & 0x3f) | 0x80
	return formatUUID(buf), nil
}

func formatUUID(b []byte) string {
	h := hex.EncodeToString(b)
	return h[0:8] + "-" + h[8:12] + "-" + h[12:16] + "-" + h[16:20] + "-" + h[20:32]
}

func randomBytes(n int) ([]byte, error) {
	buf := make([]byte, n)
	if _, err := rand.Read(buf); err != nil {
		return nil, fmt.Errorf("pay: read randomness: %w", err)
	}
	return buf, nil
}

// AAD builders. Each namespace is distinct so a ciphertext from one row or
// purpose cannot be replayed onto another.
// AAD ids are lowercased: Postgres uuid comparison is case-insensitive but a
// caller may pass an uppercase path id; the sealed row must still open from
// both spellings.
func aadChannel(id, part string) string { return "pay-channel/" + strings.ToLower(id) + "/" + part }
func aadApp(id, part string) string     { return "pay-app/" + strings.ToLower(id) + "/" + part }
func aadSigningKey(keyID string) string { return "pay-key/" + strings.ToLower(keyID) + "/secret" }
func aadOrderToken(orderID string) string {
	return "pay-order/" + strings.ToLower(orderID) + "/checkout-token"
}

var uuidRE = regexp.MustCompile(`^[0-9a-fA-F]{8}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{4}-[0-9a-fA-F]{12}$`)

func isUUID(s string) bool { return uuidRE.MatchString(s) }

func sha256Hex(b []byte) string {
	sum := sha256.Sum256(b)
	return hex.EncodeToString(sum[:])
}

func fingerprint(plaintext string) string { return sha256Hex([]byte(plaintext)) }

func generateAppID() (string, error) {
	const alphabet = "abcdefghijklmnopqrstuvwxyzABCDEFGHIJKLMNOPQRSTUVWXYZ0123456789"
	raw, err := randomBytes(appIDRandomLength)
	if err != nil {
		return "", err
	}
	out := make([]byte, 0, len(appIDPrefix)+appIDRandomLength)
	out = append(out, appIDPrefix...)
	for _, b := range raw {
		// 62 does not divide 256; modulo bias is negligible for an identifier.
		out = append(out, alphabet[int(b)%len(alphabet)])
	}
	return string(out), nil
}

// generateAPISecret returns the display plaintext, its stored mask prefix and
// the sha256 fingerprint.
func generateAPISecret() (secret, maskPrefix, fp string, err error) {
	raw, err := randomBytes(secretRandomBytes)
	if err != nil {
		return "", "", "", err
	}
	secret = apiSecretPrefix + base64.RawURLEncoding.EncodeToString(raw)
	maskPrefix = secret[:apiSecretMaskPrefix]
	fp = fingerprint(secret)
	return secret, maskPrefix, fp, nil
}

// generateWebhookSecret returns the raw 32-byte signing secret, the display
// form ("pp_wh_" + base64url) and its sha256 fingerprint.
func generateWebhookSecret() (raw []byte, display, fp string, err error) {
	raw, err = randomBytes(secretRandomBytes)
	if err != nil {
		return nil, "", "", err
	}
	display = webhookSecretPrefix + base64.RawURLEncoding.EncodeToString(raw)
	fp = fingerprint(display)
	return raw, display, fp, nil
}

// generateCheckoutToken returns the bearer token and the sha256 hash stored in
// pay_orders.checkout_token_hash.
func generateCheckoutToken() (token, hash string, err error) {
	raw, err := randomBytes(checkoutTokenBytes)
	if err != nil {
		return "", "", err
	}
	token = base64.RawURLEncoding.EncodeToString(raw)
	hash = sha256Hex([]byte(token))
	return token, hash, nil
}

// seal encrypts plaintext with AES-256-GCM under the PAY key and AAD.
func seal(key, plaintext []byte, aad string) ([]byte, error) {
	sealed, err := endpointcrypto.Encrypt(key, plaintext, []byte(aad))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInternal("加密失败"), err)
	}
	return sealed, nil
}

// open decrypts a sealed value produced by seal.
func open(key, sealed []byte, aad string) ([]byte, error) {
	plaintext, err := endpointcrypto.Decrypt(key, sealed, []byte(aad))
	if err != nil {
		return nil, fmt.Errorf("%w: %v", errInternal("解密失败"), err)
	}
	return plaintext, nil
}

func isHex64(s string) bool {
	if len(s) != 64 {
		return false
	}
	for _, c := range s {
		if !((c >= '0' && c <= '9') || (c >= 'a' && c <= 'f')) {
			return false
		}
	}
	return true
}

func normalizeLower(s string) string { return strings.ToLower(strings.TrimSpace(s)) }

func base64RawURL(b []byte) string { return base64.RawURLEncoding.EncodeToString(b) }
