// Package auth holds credential primitives shared by the CLI and (later) the
// HTTP domain: argon2id PHC hashing, password policy and username rules.
package auth

import (
	"crypto/rand"
	"crypto/subtle"
	"encoding/base64"
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/crypto/argon2"
)

// Password policy baseline (design §5 / accounts spec): 10–128 characters, no
// forced character classes.
const (
	MinPasswordLength = 10
	MaxPasswordLength = 128
)

// argon2id parameters: OWASP baseline, identical to the Node service
// (memory 19456 KiB, iterations 2, parallelism 1, 32-byte key) so the PHC
// strings have one shape across implementations.
const (
	argonMemoryKiB  uint32 = 19456
	argonIterations uint32 = 2
	argonThreads    uint8  = 1
	argonKeyLength  uint32 = 32
	argonSaltLength        = 16
)

// PHC verification bounds. Hashes come from our own database, but a corrupted
// or hostile row must not be able to force a multi-gigabyte allocation.
const (
	maxMemoryKiB       = 1024 * 1024
	maxIterations      = 10
	maxThreads         = 16
	minKeyLength       = 16
	maxKeyLength       = 64
	minEncodedSaltSize = 8
	maxEncodedSaltSize = 64
)

var phcB64 = base64.RawStdEncoding

// ErrInvalidHash is returned when a stored credential is not a well-formed
// argon2id PHC string. Callers should treat it as a verification failure.
var ErrInvalidHash = errors.New("auth: invalid argon2id PHC hash")

// ValidatePasswordPolicy enforces the password length policy.
func ValidatePasswordPolicy(password string) error {
	n := utf8.RuneCountInString(password)
	if n < MinPasswordLength || n > MaxPasswordLength {
		return fmt.Errorf("auth: password must be %d-%d characters, got %d", MinPasswordLength, MaxPasswordLength, n)
	}
	return nil
}

// HashPassword validates the policy and returns an argon2id PHC string:
//
//	$argon2id$v=19$m=19456,t=2,p=1$<salt>$<hash>
//
// Salt and hash use unpadded standard base64, as required by the PHC format.
func HashPassword(password string) (string, error) {
	if err := ValidatePasswordPolicy(password); err != nil {
		return "", err
	}
	salt := make([]byte, argonSaltLength)
	if _, err := rand.Read(salt); err != nil {
		return "", fmt.Errorf("auth: read salt: %w", err)
	}
	key := argon2.IDKey([]byte(password), salt, argonIterations, argonMemoryKiB, argonThreads, argonKeyLength)
	return fmt.Sprintf("$argon2id$v=%d$m=%d,t=%d,p=%d$%s$%s",
		argon2.Version,
		argonMemoryKiB,
		argonIterations,
		argonThreads,
		phcB64.EncodeToString(salt),
		phcB64.EncodeToString(key),
	), nil
}

// VerifyPassword checks password against a stored PHC hash in constant time.
// A malformed hash returns (false, ErrInvalidHash); a mismatch returns
// (false, nil).
func VerifyPassword(encoded, password string) (bool, error) {
	params, salt, want, err := parsePHC(encoded)
	if err != nil {
		return false, err
	}
	got := argon2.IDKey([]byte(password), salt, params.iterations, params.memoryKiB, params.threads, uint32(len(want)))
	return subtle.ConstantTimeCompare(got, want) == 1, nil
}

type argonParams struct {
	memoryKiB  uint32
	iterations uint32
	threads    uint8
}

func parsePHC(encoded string) (argonParams, []byte, []byte, error) {
	var zero argonParams
	parts := strings.Split(encoded, "$")
	// ["", "argon2id", "v=19", "m=...,t=...,p=...", salt, hash]
	if len(parts) != 6 || parts[0] != "" {
		return zero, nil, nil, ErrInvalidHash
	}
	if parts[1] != "argon2id" {
		return zero, nil, nil, fmt.Errorf("%w: unsupported algorithm %q", ErrInvalidHash, parts[1])
	}
	version, err := parseKV(parts[2], "v")
	if err != nil {
		return zero, nil, nil, err
	}
	if version != uint64(argon2.Version) {
		return zero, nil, nil, fmt.Errorf("%w: unsupported version %d", ErrInvalidHash, version)
	}

	var params argonParams
	memory, err := parseKV(parts[3], "m")
	if err != nil {
		return zero, nil, nil, err
	}
	iterations, err := parseKV(parts[3], "t")
	if err != nil {
		return zero, nil, nil, err
	}
	threads, err := parseKV(parts[3], "p")
	if err != nil {
		return zero, nil, nil, err
	}
	if memory < 8*1024 || memory > maxMemoryKiB {
		return zero, nil, nil, fmt.Errorf("%w: memory out of range", ErrInvalidHash)
	}
	if iterations < 1 || iterations > maxIterations {
		return zero, nil, nil, fmt.Errorf("%w: iterations out of range", ErrInvalidHash)
	}
	if threads < 1 || threads > maxThreads {
		return zero, nil, nil, fmt.Errorf("%w: parallelism out of range", ErrInvalidHash)
	}
	params.memoryKiB = uint32(memory)
	params.iterations = uint32(iterations)
	params.threads = uint8(threads)

	salt, err := decodePart(parts[4], minEncodedSaltSize, maxEncodedSaltSize)
	if err != nil {
		return zero, nil, nil, err
	}
	key, err := decodePart(parts[5], minKeyLength, maxKeyLength)
	if err != nil {
		return zero, nil, nil, err
	}
	return params, salt, key, nil
}

// parseKV reads "k=v,k=v" style PHC parameter segments.
func parseKV(segment, key string) (uint64, error) {
	for _, pair := range strings.Split(segment, ",") {
		k, v, ok := strings.Cut(pair, "=")
		if !ok {
			return 0, fmt.Errorf("%w: malformed parameter %q", ErrInvalidHash, pair)
		}
		if k != key {
			continue
		}
		n, err := strconv.ParseUint(v, 10, 32)
		if err != nil {
			return 0, fmt.Errorf("%w: invalid %s value %q", ErrInvalidHash, key, v)
		}
		return n, nil
	}
	return 0, fmt.Errorf("%w: missing %s parameter", ErrInvalidHash, key)
}

func decodePart(encoded string, minLen, maxLen int) ([]byte, error) {
	raw, err := phcB64.DecodeString(encoded)
	if err != nil {
		return nil, fmt.Errorf("%w: invalid base64: %v", ErrInvalidHash, err)
	}
	if len(raw) < minLen || len(raw) > maxLen {
		return nil, fmt.Errorf("%w: decoded length out of range", ErrInvalidHash)
	}
	return raw, nil
}
