// Package pkce generates the RFC 7636 S256 verifier/challenge pair used by
// `hive auth login`, plus the CSRF state nonce.
package pkce

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"encoding/hex"
	"fmt"
	"io"
)

const (
	// VerifierBytes is the entropy of the code_verifier. Base64url encoding of
	// 32 bytes yields 43 characters, matching both RFC 7636 (43-128) and the
	// server's `^[A-Za-z0-9._~-]{32,128}$` verifier rule.
	VerifierBytes = 32
	// StateBytes is the entropy of the CSRF state nonce.
	StateBytes = 16
)

// NewVerifier returns a fresh code_verifier (base64url, no padding).
func NewVerifier(random io.Reader) (string, error) {
	buf := make([]byte, VerifierBytes)
	if _, err := io.ReadFull(random, buf); err != nil {
		return "", fmt.Errorf("生成 PKCE verifier 失败：%w", err)
	}
	return base64.RawURLEncoding.EncodeToString(buf), nil
}

// Challenge computes S256(code_verifier): base64url(sha256(verifier)).
func Challenge(verifier string) string {
	sum := sha256.Sum256([]byte(verifier))
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

// NewState returns a fresh state nonce (hex).
func NewState(random io.Reader) (string, error) {
	buf := make([]byte, StateBytes)
	if _, err := io.ReadFull(random, buf); err != nil {
		return "", fmt.Errorf("生成 state 失败：%w", err)
	}
	return hex.EncodeToString(buf), nil
}

// NewPair returns verifier, challenge and state from the same random source.
func NewPair(random io.Reader) (verifier, challenge, state string, err error) {
	if random == nil {
		random = rand.Reader
	}
	verifier, err = NewVerifier(random)
	if err != nil {
		return "", "", "", err
	}
	state, err = NewState(random)
	if err != nil {
		return "", "", "", err
	}
	return verifier, Challenge(verifier), state, nil
}
