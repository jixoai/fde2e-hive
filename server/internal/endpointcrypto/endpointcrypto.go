// Package endpointcrypto seals endpoint request-header values at rest.
//
// Threat model: the database (dumps, backups, read replicas) must never contain
// a usable upstream credential. Values are encrypted with AES-256-GCM using a
// key derived from the deployment AUTH_SECRET (HKDF-SHA256, no new plaintext
// config); the additional-authenticated-data binds each ciphertext to its
// endpoint id and header name, so a dump cannot be replayed onto another row.
//
// Both the control plane (create/update) and the site data plane (inject)
// derive the same key from the same environment variable; see
// deploy/hive/docker-compose.go.yml.
package endpointcrypto

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"errors"
	"fmt"
	"os"
	"strings"
)

const (
	// KeySize is the AES-256 key length.
	KeySize = 32
	// MinSecretLength mirrors config.MinimumSecretLength: a shorter AUTH_SECRET
	// is rejected by the server before it can reach this package.
	MinSecretLength = 32

	nonceSize = 12
	tagSize   = 16
)

// hkdfSalt and hkdfInfo are fixed protocol labels. Changing either invalidates
// every stored ciphertext, so they are part of the on-disk format version.
var (
	hkdfSalt = []byte("fde2e-hive/endpoint-headers")
	hkdfInfo = []byte("aes-256-gcm/v1")
)

// ErrInvalidKey means the derived key cannot be used (empty/short secret).
var ErrInvalidKey = errors.New("endpointcrypto: invalid AUTH_SECRET for header encryption")

// ErrDecrypt means the ciphertext is malformed, was tampered with, or belongs
// to a different header row (AAD mismatch).
var ErrDecrypt = errors.New("endpointcrypto: cannot decrypt header value")

// DeriveKey turns AUTH_SECRET into a 32-byte AES key with HKDF-SHA256.
func DeriveKey(authSecret string) ([]byte, error) {
	return deriveKeyWithLabel(authSecret, hkdfSalt, hkdfInfo)
}

// tokenAPIKeySalt/Info isolate Token API sealed codes and parameters from the
// endpoint-header key: a compromised dataplane holding AUTH_SECRET cannot
// decrypt token_api_* rows with the header key it knows.
var (
	tokenAPIKeySalt = []byte("fde2e-hive/token-api")
	tokenAPIKeyInfo = []byte("aes-256-gcm/v1")
)

// DeriveTokenAPIKey turns AUTH_SECRET into the Token API AES-256 key.
func DeriveTokenAPIKey(authSecret string) ([]byte, error) {
	return deriveKeyWithLabel(authSecret, tokenAPIKeySalt, tokenAPIKeyInfo)
}

// agentQuickTokenKeySalt/Info isolate deterministic attachment-token
// derivation from every at-rest encryption key: a dataplane holding the
// endpoint or token-api key must not be able to derive AI employee quick-login
// tokens, and rotating the at-rest labels never touches token derivation.
var (
	agentQuickTokenKeySalt = []byte("fde2e-hive/agent-quick-token")
	agentQuickTokenKeyInfo = []byte("v1")
)

// DeriveAgentQuickTokenKey turns AUTH_SECRET into the 32-byte HMAC key used to
// derive attachment quick-access tokens from their token row id.
func DeriveAgentQuickTokenKey(authSecret string) ([]byte, error) {
	return deriveKeyWithLabel(authSecret, agentQuickTokenKeySalt, agentQuickTokenKeyInfo)
}

// payKeySalt/Info isolate the PAY slice at-rest ciphertexts (channel configs,
// app api secrets, epay config, webhook signing keys) from every other
// endpointcrypto domain. AAD strings bind each ciphertext to its row, e.g.
// "pay-channel/<id>/config" or "pay-key/<key_id>/secret".
var (
	payKeySalt = []byte("fde2e-hive/pay")
	payKeyInfo = []byte("aes-256-gcm/v1")
)

// DerivePayKey turns AUTH_SECRET into the PAY slice AES-256 key.
func DerivePayKey(authSecret string) ([]byte, error) {
	return deriveKeyWithLabel(authSecret, payKeySalt, payKeyInfo)
}

func deriveKeyWithLabel(authSecret string, salt []byte, info []byte) ([]byte, error) {
	secret := strings.TrimSpace(authSecret)
	if len(secret) < MinSecretLength {
		return nil, fmt.Errorf("%w: need at least %d characters", ErrInvalidKey, MinSecretLength)
	}
	key, err := hkdf.Key(sha256.New, []byte(secret), salt, string(info), KeySize)
	if err != nil {
		return nil, fmt.Errorf("derive encryption key: %w", err)
	}
	return key, nil
}

// LoadKeyFromEnv derives the key from AUTH_SECRET (legacy BETTER_AUTH_SECRET
// fallback, matching internal/config). The returned error is safe to log but
// must not be shown to end users.
func LoadKeyFromEnv() ([]byte, error) {
	secret := strings.TrimSpace(os.Getenv("AUTH_SECRET"))
	if secret == "" {
		secret = strings.TrimSpace(os.Getenv("BETTER_AUTH_SECRET"))
	}
	if secret == "" {
		return nil, fmt.Errorf("%w: AUTH_SECRET is not set", ErrInvalidKey)
	}
	return DeriveKey(secret)
}

// HeaderAAD builds the additional authenticated data for one header row. The
// NUL separator makes ("ab","c") and ("a","bc") distinct.
func HeaderAAD(tunnelID, name string) []byte {
	return []byte(tunnelID + "\x00" + strings.ToLower(strings.TrimSpace(name)))
}

// TunnelTokenAAD builds the additional authenticated data for the sealed
// tunnel token of one endpoint (controlled reveal). It shares the key with
// header values but not their AAD namespace: the leading 0x01 never appears in
// an endpoint header name (the schema restricts names to [a-z0-9-]), so this
// value can never equal HeaderAAD(tunnelID, name) — not even for a header
// literally named "tunnel-token".
func TunnelTokenAAD(tunnelID string) []byte {
	return []byte(tunnelID + "\x00" + "\x01tunnel-token")
}

// Encrypt seals plaintext with AES-256-GCM. The output is nonce || ciphertext
// (including the GCM tag); no nonce is ever reused.
func Encrypt(key, plaintext, aad []byte) ([]byte, error) {
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, nonceSize)
	if _, err := rand.Read(nonce); err != nil {
		return nil, fmt.Errorf("read nonce: %w", err)
	}
	sealed := aead.Seal(nil, nonce, plaintext, aad)
	out := make([]byte, 0, nonceSize+len(sealed))
	out = append(out, nonce...)
	out = append(out, sealed...)
	return out, nil
}

// Decrypt opens a nonce || ciphertext value produced by Encrypt.
func Decrypt(key, sealed, aad []byte) ([]byte, error) {
	if len(sealed) < nonceSize+tagSize {
		return nil, ErrDecrypt
	}
	aead, err := newGCM(key)
	if err != nil {
		return nil, err
	}
	nonce := sealed[:nonceSize]
	ciphertext := sealed[nonceSize:]
	plaintext, err := aead.Open(nil, nonce, ciphertext, aad)
	if err != nil {
		return nil, ErrDecrypt
	}
	return plaintext, nil
}

func newGCM(key []byte) (cipher.AEAD, error) {
	if len(key) != KeySize {
		return nil, ErrInvalidKey
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, fmt.Errorf("create AES cipher: %w", err)
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, fmt.Errorf("create GCM: %w", err)
	}
	return aead, nil
}
