// Package oidc implements the Hive OpenID Provider on top of
// github.com/zitadel/oidc/v3/pkg/op.
//
// Hive owns identity, sessions, policy and persistence; the library owns the
// OAuth 2.1 / OIDC Core state machine (authorization requests, codes, PKCE,
// token issuance, refresh rotation, revocation, introspection, end-session and
// JWKS). Nothing in this package hand-rolls JWT signing or the code state
// machine.
//
// Credential discipline: authorization codes and refresh tokens are persisted
// only as sha256 hex; opaque access tokens exist in the database solely as an
// opaque row and travel to clients as an AES-256-GCM encrypted "tokenID:sub"
// string. No token, secret or code plaintext reaches logs or audit facts.
package oidc

import (
	"context"
	"crypto"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha256"
	"crypto/x509"
	"encoding/base64"
	"encoding/pem"
	"errors"
	"fmt"
	"os"
	"strings"

	jose "github.com/go-jose/go-jose/v4"

	"github.com/zitadel/oidc/v3/pkg/op"
)

// ErrNoSigningKey means no signing key was configured outside development.
var ErrNoSigningKey = errors.New("oidc: no signing key configured")

// KeySet is the immutable signing material of one process. It holds the active
// key plus an optional next key that is published in JWKS but does not sign, so
// a rotation can be staged before switching SigningKey.
type KeySet struct {
	active *signingKey
	next   *signingKey
}

type signingKey struct {
	id  string
	alg jose.SignatureAlgorithm
	key any // *rsa.PrivateKey or *ecdsa.PrivateKey
}

func (k *signingKey) SignatureAlgorithm() jose.SignatureAlgorithm { return k.alg }
func (k *signingKey) Key() any                                    { return k.key }
func (k *signingKey) ID() string                                  { return k.id }

type publicKey struct{ *signingKey }

func (k *publicKey) Algorithm() jose.SignatureAlgorithm { return k.alg }
func (k *publicKey) Use() string                        { return "sig" }
func (k *publicKey) Key() any                           { return publicOf(k.key) }

func publicOf(key any) any {
	switch priv := key.(type) {
	case *rsa.PrivateKey:
		return &priv.PublicKey
	case *ecdsa.PrivateKey:
		return &priv.PublicKey
	default:
		return key
	}
}

// NewEphemeralKey generates an RSA-2048 key. It exists only for development
// and tests: production must supply a stable key so tokens remain verifiable
// across restarts.
func NewEphemeralKey() (*KeySet, error) {
	priv, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		return nil, fmt.Errorf("oidc: generate ephemeral signing key: %w", err)
	}
	key, err := newSigningKey(priv)
	if err != nil {
		return nil, err
	}
	return &KeySet{active: key}, nil
}

// ParsePEMKeys loads one active key from PEM and an optional staging key. Only
// PKCS#8 and PKCS#1/SEC1 unencrypted PEM blocks are accepted; the caller is
// responsible for file permissions (see LoadKeyFile).
func ParsePEMKeys(activePEM, nextPEM string) (*KeySet, error) {
	active, err := parsePEMKey(activePEM)
	if err != nil {
		return nil, fmt.Errorf("active signing key: %w", err)
	}
	set := &KeySet{active: active}
	if strings.TrimSpace(nextPEM) != "" {
		next, err := parsePEMKey(nextPEM)
		if err != nil {
			return nil, fmt.Errorf("next signing key: %w", err)
		}
		if next.id == active.id {
			return nil, errors.New("oidc: next signing key is identical to the active key")
		}
		set.next = next
	}
	return set, nil
}

func parsePEMKey(pemBytes string) (*signingKey, error) {
	block, rest := pem.Decode([]byte(pemBytes))
	if block == nil {
		return nil, errors.New("not a PEM encoded key")
	}
	if strings.TrimSpace(string(rest)) != "" {
		return nil, errors.New("trailing data after the PEM block")
	}
	var key any
	switch block.Type {
	case "PRIVATE KEY":
		parsed, err := x509.ParsePKCS8PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		key = parsed
	case "RSA PRIVATE KEY":
		parsed, err := x509.ParsePKCS1PrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		key = parsed
	case "EC PRIVATE KEY":
		parsed, err := x509.ParseECPrivateKey(block.Bytes)
		if err != nil {
			return nil, err
		}
		key = parsed
	default:
		return nil, fmt.Errorf("unsupported PEM block %q (want PRIVATE KEY, RSA PRIVATE KEY or EC PRIVATE KEY)", block.Type)
	}
	return newSigningKey(key)
}

func newSigningKey(key any) (*signingKey, error) {
	var alg jose.SignatureAlgorithm
	switch priv := key.(type) {
	case *rsa.PrivateKey:
		if priv.N == nil || priv.N.BitLen() < 2048 {
			return nil, errors.New("RSA signing key must be at least 2048 bits")
		}
		alg = jose.RS256
	case *ecdsa.PrivateKey:
		if priv.Curve != elliptic.P256() {
			return nil, errors.New("EC signing key must be P-256 (ES256)")
		}
		alg = jose.ES256
	default:
		return nil, fmt.Errorf("unsupported signing key type %T (want RSA or P-256 EC)", key)
	}
	id, err := jwkThumbprint(key)
	if err != nil {
		return nil, err
	}
	return &signingKey{id: id, alg: alg, key: key}, nil
}

// jwkThumbprint computes the RFC 7638 SHA-256 thumbprint of the public key and
// returns it base64url encoded. A stable kid lets clients cache JWKS safely.
func jwkThumbprint(key any) (string, error) {
	jwk := jose.JSONWebKey{Key: publicOf(key)}
	thumbprint, err := jwk.Thumbprint(crypto.SHA256)
	if err != nil {
		return "", fmt.Errorf("compute JWK thumbprint: %w", err)
	}
	return base64.RawURLEncoding.EncodeToString(thumbprint), nil
}

// SigningKey implements op.SigningKey for the active key.
func (k *KeySet) SigningKey(_ context.Context) (op.SigningKey, error) {
	if k == nil || k.active == nil {
		return nil, ErrNoSigningKey
	}
	return k.active, nil
}

// SignatureAlgorithms reports the single algorithm this provider signs with.
func (k *KeySet) SignatureAlgorithms(_ context.Context) ([]jose.SignatureAlgorithm, error) {
	if k == nil || k.active == nil {
		return nil, ErrNoSigningKey
	}
	return []jose.SignatureAlgorithm{k.active.alg}, nil
}

// KeySet implements op.KeyProvider; next is published ahead of promotion.
func (k *KeySet) KeySet(_ context.Context) ([]op.Key, error) {
	if k == nil || k.active == nil {
		return nil, ErrNoSigningKey
	}
	keys := []op.Key{&publicKey{k.active}}
	if k.next != nil {
		keys = append(keys, &publicKey{k.next})
	}
	return keys, nil
}

// Option values also satisfy the storage interfaces; keep the compiler honest.
var _ op.KeyProvider = (*KeySet)(nil)

// LoadKeyFile reads a 0600 PEM key file. Group/other read bits are a hard error:
// a world-readable signing key would let anyone mint Hive ID tokens.
func LoadKeyFile(path string) (string, error) {
	info, err := os.Stat(path)
	if err != nil {
		return "", fmt.Errorf("stat signing key file: %w", err)
	}
	if info.Mode().Perm()&0o077 != 0 {
		return "", fmt.Errorf("signing key file %s must not be readable by group/other (mode %04o, want 0600)", path, info.Mode().Perm())
	}
	data, err := os.ReadFile(path)
	if err != nil {
		return "", fmt.Errorf("read signing key file: %w", err)
	}
	return string(data), nil
}

// TokenCipher derives the 32-byte AES key that protects opaque access tokens.
// OIDC_TOKEN_KEY wins so it can rotate independently of AUTH_SECRET; the
// fallback keeps a deployment with only AUTH_SECRET working.
func TokenCipherKey(tokenKey, authSecret string) ([]byte, string, error) {
	material := strings.TrimSpace(tokenKey)
	label := "OIDC_TOKEN_KEY"
	if material == "" {
		material = authSecret
		label = "AUTH_SECRET"
	}
	if material == "" {
		return nil, "", errors.New("oidc: OIDC_TOKEN_KEY or AUTH_SECRET is required")
	}
	sum := sha256.Sum256([]byte("hive-oidc-token:" + material))
	return sum[:], label, nil
}

// CryptoKeyID is a non-secret identifier for the key that encrypted an access
// token; it never reveals key material.
func CryptoKeyID(tokenKey, authSecret string) string {
	key, _, err := TokenCipherKey(tokenKey, authSecret)
	if err != nil {
		return "unconfigured"
	}
	sum := sha256.Sum256(key)
	return base64.RawURLEncoding.EncodeToString(sum[:6])
}
