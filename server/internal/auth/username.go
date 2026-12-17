package auth

import (
	"fmt"
	"regexp"
	"strings"
)

// Username rules are shared with the tenant-domain system (`<service>-<username>`).
// Source of truth in the Node era: packages/shared/src/username.ts; this port
// keeps the same pattern and reserved list so cut-over changes no usernames.
const (
	UsernameMinLength = 3
	UsernameMaxLength = 30
)

// UsernamePattern is the normalized (lowercase) username shape.
var UsernamePattern = regexp.MustCompile(`^[a-z0-9]{3,30}$`)

// reservedUsernames covers domain-system infrastructure names and common
// service words that would collide with `<service>-<username>` labels.
var reservedUsernames = map[string]struct{}{
	"auth": {}, "site": {}, "tunnel": {}, "webrtc": {}, "report": {}, "worker": {},
	"www": {}, "api": {}, "admin": {}, "root": {}, "system": {}, "hive": {},
	"support": {}, "mail": {}, "smtp": {}, "ns": {}, "dns": {}, "cdn": {}, "static": {},
	"app": {}, "billing": {}, "blog": {}, "cache": {}, "cloud": {}, "console": {},
	"dashboard": {}, "db": {}, "dev": {}, "docs": {}, "edge": {}, "ftp": {},
	"gateway": {}, "git": {}, "help": {}, "imap": {}, "internal": {}, "localhost": {},
	"login": {}, "media": {}, "monitor": {}, "mysql": {}, "noreply": {}, "pay": {}, "contact": {},
	"pop": {}, "postgres": {}, "prod": {}, "proxy": {}, "redis": {}, "register": {},
	"security": {}, "server": {}, "shop": {}, "sso": {}, "staging": {}, "status": {},
	"store": {}, "test": {}, "vpn": {}, "web": {}, "ws": {}, "wss": {},
}

// UsernameError explains why a username was rejected.
type UsernameError struct {
	Input  string
	Reason string // "format" | "reserved"
}

func (e *UsernameError) Error() string {
	if e.Reason == "reserved" {
		return fmt.Sprintf("auth: username %q is reserved", e.Input)
	}
	return fmt.Sprintf("auth: username %q must match %s", e.Input, UsernamePattern.String())
}

// NormalizeUsername trims and lowercases raw input; the stored value is always
// the normalized one.
func NormalizeUsername(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// IsReservedUsername reports whether username (after normalization) is reserved.
func IsReservedUsername(username string) bool {
	_, ok := reservedUsernames[NormalizeUsername(username)]
	return ok
}

// ValidateUsername normalizes and validates a username, returning the stored
// form. It rejects reserved words and control characters through the pattern.
func ValidateUsername(raw string) (string, error) {
	username := NormalizeUsername(raw)
	if !UsernamePattern.MatchString(username) {
		return "", &UsernameError{Input: raw, Reason: "format"}
	}
	if IsReservedUsername(username) {
		return "", &UsernameError{Input: username, Reason: "reserved"}
	}
	return username, nil
}
