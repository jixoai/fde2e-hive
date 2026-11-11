package site

import (
	"regexp"
	"strings"
)

// Endpoint request-header policy (shared by the control plane that validates
// and encrypts values and the data plane that injects them).
//
// Values that are encrypted and injected must never be able to override the
// transport identity (Host), the client's own credentials (Authorization /
// Cookie), gateway-appended forwarding metadata, or hop-by-hop/framing headers.
const (
	// MaxEndpointHeaders bounds one endpoint's custom header set.
	MaxEndpointHeaders = 20
	// MaxHeaderValueBytes bounds one decrypted value.
	MaxHeaderValueBytes = 4096
	// MaxHeaderTotalBytes bounds the whole decrypted header set.
	MaxHeaderTotalBytes = 16 * 1024
)

var injectedHeaderNamePattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,63}$`)

// forbiddenInjectedHeaders is the exact-name deny list (lowercase). Prefix
// families (x-forwarded-*, proxy-*, sec-*) are handled separately.
var forbiddenInjectedHeaders = map[string]bool{
	"host":                true,
	"authorization":       true,
	"proxy-authorization": true,
	"cookie":              true,
	"set-cookie":          true,
	"forwarded":           true,
	"x-real-ip":           true,
	"x-request-id":        true,
	"connection":          true,
	"upgrade":             true,
	"te":                  true,
	"trailer":             true,
	"transfer-encoding":   true,
	"content-length":      true,
	"content-encoding":    true,
	"accept-encoding":     true,
}

var forbiddenInjectedHeaderPrefixes = []string{
	"x-forwarded-",
	"proxy-",
	"sec-",
}

// NormalizeHeaderName lower-cases and trims a header name.
func NormalizeHeaderName(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// IsForbiddenRequestHeader reports whether name is in the injection deny list.
func IsForbiddenRequestHeader(name string) bool {
	normalized := NormalizeHeaderName(name)
	if forbiddenInjectedHeaders[normalized] {
		return true
	}
	for _, prefix := range forbiddenInjectedHeaderPrefixes {
		if strings.HasPrefix(normalized, prefix) {
			return true
		}
	}
	return false
}

// ValidateHeaderName applies the conservative name whitelist and the deny list.
// The returned name is normalised (lowercase).
func ValidateHeaderName(raw string) (string, bool) {
	name := NormalizeHeaderName(raw)
	if !injectedHeaderNamePattern.MatchString(name) {
		return "", false
	}
	if IsForbiddenRequestHeader(name) {
		return "", false
	}
	return name, true
}
