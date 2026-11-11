package endpointcrypto

import (
	"bytes"
	"crypto/rand"
	"errors"
	"strings"
	"testing"
)

const testSecret = "0123456789abcdef0123456789abcdef"

func TestDeriveKeyDeterministic(t *testing.T) {
	key1, err := DeriveKey(testSecret)
	if err != nil {
		t.Fatalf("DeriveKey: %v", err)
	}
	key2, err := DeriveKey("  " + testSecret + "  ")
	if err != nil {
		t.Fatalf("DeriveKey (trimmed): %v", err)
	}
	if !bytes.Equal(key1, key2) {
		t.Error("derivation is not deterministic across whitespace")
	}
	if len(key1) != KeySize {
		t.Fatalf("key length = %d, want %d", len(key1), KeySize)
	}
	other, err := DeriveKey(strings.Repeat("x", 32))
	if err != nil {
		t.Fatalf("DeriveKey(other): %v", err)
	}
	if bytes.Equal(key1, other) {
		t.Error("different secrets produced the same key")
	}
	for _, secret := range []string{"", "short", strings.Repeat("a", MinSecretLength-1)} {
		if _, err := DeriveKey(secret); !errors.Is(err, ErrInvalidKey) {
			t.Errorf("DeriveKey(%q) error = %v, want ErrInvalidKey", secret, err)
		}
	}
}

func TestEncryptDecryptRoundTrip(t *testing.T) {
	key, err := DeriveKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	aad := HeaderAAD("endpoint-1", "X-Api-Key")
	sealed, err := Encrypt(key, []byte("super-secret"), aad)
	if err != nil {
		t.Fatalf("Encrypt: %v", err)
	}
	if bytes.Contains(sealed, []byte("super-secret")) {
		t.Fatal("ciphertext contains the plaintext")
	}
	plaintext, err := Decrypt(key, sealed, aad)
	if err != nil || string(plaintext) != "super-secret" {
		t.Fatalf("Decrypt = %q, %v", plaintext, err)
	}

	// AAD is case-insensitive for the header name (names are normalised).
	lowerAAD := HeaderAAD("endpoint-1", "x-api-key")
	if _, err := Decrypt(key, sealed, lowerAAD); err != nil {
		t.Fatalf("decrypt with normalised AAD: %v", err)
	}

	// Wrong endpoint, wrong name, wrong key, tampering: all fail closed.
	for _, tc := range []struct {
		name string
		aad  []byte
		key  []byte
	}{
		{"wrong endpoint", HeaderAAD("endpoint-2", "x-api-key"), key},
		{"wrong header", HeaderAAD("endpoint-1", "x-other-key"), key},
		{"wrong key", mustDerive(t, strings.Repeat("y", 32)), key},
	} {
		if _, err := Decrypt(tc.key, sealed, tc.aad); !errors.Is(err, ErrDecrypt) {
			t.Errorf("%s: error = %v, want ErrDecrypt", tc.name, err)
		}
	}
	tampered := append([]byte(nil), sealed...)
	tampered[len(tampered)-1] ^= 0xff
	if _, err := Decrypt(key, tampered, aad); !errors.Is(err, ErrDecrypt) {
		t.Errorf("tampered ciphertext error = %v, want ErrDecrypt", err)
	}
	if _, err := Decrypt(key, []byte("short"), aad); !errors.Is(err, ErrDecrypt) {
		t.Errorf("short ciphertext error = %v, want ErrDecrypt", err)
	}
}

func TestEncryptUsesFreshNonce(t *testing.T) {
	key, err := DeriveKey(testSecret)
	if err != nil {
		t.Fatal(err)
	}
	aad := HeaderAAD("endpoint-1", "x-api-key")
	first, err := Encrypt(key, []byte("same"), aad)
	if err != nil {
		t.Fatal(err)
	}
	second, err := Encrypt(key, []byte("same"), aad)
	if err != nil {
		t.Fatal(err)
	}
	if bytes.Equal(first, second) {
		t.Fatal("two encryptions of the same value are identical (nonce reuse)")
	}
	if bytes.Equal(first[:nonceSize], second[:nonceSize]) {
		t.Fatal("nonce reused across encryptions")
	}
}

func TestEncryptRejectsInvalidKey(t *testing.T) {
	short := make([]byte, 16)
	if _, err := rand.Read(short); err != nil {
		t.Fatal(err)
	}
	if _, err := Encrypt(short, []byte("x"), nil); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("Encrypt with a 16-byte key error = %v, want ErrInvalidKey", err)
	}
	if _, err := Decrypt(short, make([]byte, nonceSize+tagSize), nil); !errors.Is(err, ErrInvalidKey) {
		t.Errorf("Decrypt with a 16-byte key error = %v, want ErrInvalidKey", err)
	}
}

func mustDerive(t *testing.T, secret string) []byte {
	t.Helper()
	key, err := DeriveKey(secret)
	if err != nil {
		t.Fatalf("DeriveKey(%q): %v", secret, err)
	}
	return key
}
