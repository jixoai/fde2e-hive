// Package webrtc implements the realtime data plane: coturn-compatible REST
// TURN credentials, read-only quota/account resolution, and an embedded
// pion/turn server with peer-IP hardening.
//
// The credential math is a byte-for-byte port of apps/webrtc-worker/src/turn/
// credential.ts, which itself follows the coturn `use-auth-secret` (TURN REST
// API) convention:
//
//	username   = "<expiry-unix-seconds>:<sub>"
//	credential = base64(HMAC-SHA1(secret, username))
//
// coturn validates that formula statelessly; the golden vectors in
// credential_test.go were produced by the Node implementation.
package webrtc

import (
	"crypto/hmac"
	"crypto/sha1" //nolint:gosec // coturn's REST scheme is defined with HMAC-SHA1
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base64"
	"encoding/hex"
	"errors"
	"fmt"
	"regexp"
	"strconv"
	"strings"
	"time"
)

// TTL bounds from the Node service / spec (300s .. 24h).
const (
	TTLMinSeconds     = 300
	TTLMaxSeconds     = 86_400
	DefaultTTLSeconds = 3_600

	// LongCredentialExpiryUnix is 2100-01-01T00:00:00Z. The product default
	// embeds it in the REST username, so a credential does not expire just
	// because the page was closed; revocation is explicit and allocation
	// lifetimes still follow RFC 5766 (<=1h Refresh).
	LongCredentialExpiryUnix int64 = 4_102_444_800

	// PublicSTUNURL is the phase-one anonymous STUN URL returned by /v1/ice.
	PublicSTUNURL = "stun:webrtc.fde2e.com:3478"
)

// LongCredentialExpiry is the absolute long-lived expiry (2100-01-01 UTC).
var LongCredentialExpiry = time.Unix(LongCredentialExpiryUnix, 0).UTC()

// AccountPattern is the account/sub constraint: ^[A-Za-z0-9._-]{1,64}$.
var AccountPattern = regexp.MustCompile(`^[A-Za-z0-9._-]{1,64}$`)

var (
	// ErrInvalidTTL means the requested lifetime is outside 300..86400s.
	ErrInvalidTTL = errors.New("turn ttl out of range")
	// ErrInvalidSub means sub does not match AccountPattern.
	ErrInvalidSub = errors.New("turn sub is invalid")
	// ErrExpired means the credential's embedded expiry is in the past.
	ErrExpired = errors.New("turn credential expired")
	// ErrInvalidCredential means the username shape or HMAC is wrong.
	ErrInvalidCredential = errors.New("turn credential is invalid")
)

// Credential is one minted REST credential.
type Credential struct {
	Username   string    `json:"username"`
	Password   string    `json:"credential"`
	ExpiresAt  time.Time `json:"expiresAt"`
	TTLSeconds int       `json:"ttlSeconds"`
}

// Password derives the coturn REST password for a username:
// base64(HMAC-SHA1(secret, username)).
func Password(secret, username string) string {
	mac := hmac.New(sha1.New, []byte(secret))
	_, _ = mac.Write([]byte(username))
	return base64.StdEncoding.EncodeToString(mac.Sum(nil))
}

// Mint creates a REST credential valid for ttlSeconds from now.
func Mint(secret, sub string, ttlSeconds int, now time.Time) (Credential, error) {
	if ttlSeconds < TTLMinSeconds || ttlSeconds > TTLMaxSeconds {
		return Credential{}, fmt.Errorf("%w: %d", ErrInvalidTTL, ttlSeconds)
	}
	if !AccountPattern.MatchString(sub) {
		return Credential{}, fmt.Errorf("%w: %q", ErrInvalidSub, sub)
	}
	expiry := now.Unix() + int64(ttlSeconds)
	username := strconv.FormatInt(expiry, 10) + ":" + sub
	return Credential{
		Username:   username,
		Password:   Password(secret, username),
		ExpiresAt:  time.Unix(expiry, 0).UTC(),
		TTLSeconds: ttlSeconds,
	}, nil
}

// MintAt mints a credential with an explicit expiry and an optional nonce
// suffix. The nonce keeps revoke-and-reissue usernames unique even when the
// expiry second is identical (long-lived credentials).
func MintAt(secret, sub, nonce string, expiresAt, now time.Time) (Credential, error) {
	if !AccountPattern.MatchString(sub) {
		return Credential{}, fmt.Errorf("%w: %q", ErrInvalidSub, sub)
	}
	if nonce != "" && !AccountPattern.MatchString(nonce) {
		return Credential{}, fmt.Errorf("%w: nonce %q", ErrInvalidSub, nonce)
	}
	expiry := expiresAt.Unix()
	username := strconv.FormatInt(expiry, 10) + ":" + sub
	if nonce != "" {
		username += ":" + nonce
	}
	ttl := expiry - now.Unix()
	if ttl < 0 {
		ttl = 0
	}
	return Credential{
		Username:   username,
		Password:   Password(secret, username),
		ExpiresAt:  expiresAt.UTC(),
		TTLSeconds: int(ttl),
	}, nil
}

// MintLong mints the product-default long-lived credential (expiry 2100).
func MintLong(secret, sub, nonce string, now time.Time) (Credential, error) {
	return MintAt(secret, sub, nonce, LongCredentialExpiry, now)
}

// PasswordHash is the persisted issuance fact: SHA-256 hex of the derived
// password. It is not an authentication key (the server re-derives the HMAC
// from TURN_SECRET + username).
func PasswordHash(password string) string {
	sum := sha256.Sum256([]byte(password))
	return hex.EncodeToString(sum[:])
}

// ParseAccountUsername splits `<expiry>:<accountID>[:<nonce>]`. The account
// segment is returned verbatim; the DB resolver validates it as a UUID.
func ParseAccountUsername(username string) (expiry time.Time, accountID, nonce string, ok bool) {
	expiry, rest, ok := ParseUsername(username)
	if !ok {
		return time.Time{}, "", "", false
	}
	accountID, nonce, _ = strings.Cut(rest, ":")
	if accountID == "" {
		return time.Time{}, "", "", false
	}
	return expiry, accountID, nonce, true
}

// ParseUsername splits `<expiry>:<sub>`. ok is false when the expiry is not an
// integer (the username is then not a REST credential).
func ParseUsername(username string) (expiry time.Time, sub string, ok bool) {
	timestamp, rest, found := strings.Cut(username, ":")
	if !found {
		return time.Time{}, "", false
	}
	value, err := strconv.ParseInt(timestamp, 10, 64)
	if err != nil {
		return time.Time{}, "", false
	}
	return time.Unix(value, 0).UTC(), rest, true
}

// Validate checks a presented REST credential the way coturn does: the
// username must carry an integer expiry that has not passed and the password
// must match the HMAC (constant time). Coturn does not consult an account
// table — account bans/quotas are enforced at issuance.
func Validate(secret, username, password string, now time.Time) error {
	expiry, _, ok := ParseUsername(username)
	if !ok {
		return ErrInvalidCredential
	}
	if expiry.Unix() < now.Unix() {
		return ErrExpired
	}
	expected := []byte(Password(secret, username))
	actual := []byte(password)
	if subtle.ConstantTimeCompare(expected, actual) != 1 {
		return ErrInvalidCredential
	}
	return nil
}

// IceServer is one RTCIceServer entry.
type IceServer struct {
	URLs       []string `json:"urls"`
	Username   string   `json:"username,omitempty"`
	Credential string   `json:"credential,omitempty"`
}

// BuildIceServers mirrors the Node helper: STUN is always first, and the
// TURN UDP/TCP URLs are appended only when a credential is supplied.
func BuildIceServers(stunURL, turnHost string, turnPort int, username, credential string) []IceServer {
	servers := []IceServer{{URLs: []string{stunURL}}}
	if username != "" && credential != "" {
		servers = append(servers, IceServer{
			URLs: []string{
				"turn:" + turnHost + ":" + strconv.Itoa(turnPort) + "?transport=udp",
				"turn:" + turnHost + ":" + strconv.Itoa(turnPort) + "?transport=tcp",
			},
			Username:   username,
			Credential: credential,
		})
	}
	return servers
}
