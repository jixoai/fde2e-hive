// Package domainscope implements the pure matching/normalization rules for DNS
// subtree scope grants (change feat-domain-scope-grants).
//
// A stored scope is a bare lowercase DNS subtree root such as "example.com" or
// "qaq.example.com". It covers the root itself (`@`) and every subdomain at any
// depth (`*.example.com`, `*.qaq.example.com`, ...), i.e. the `**.example.com`
// semantics. Matching is label-boundary safe: "notexample.com" never matches
// "example.com".
//
// All matching is ASCII/punycode-only: labels are validated as LDH ASCII, so
// raw Unicode IDN labels never match and callers must present punycode forms
// ("xn--...") for both stored scopes and looked-up domain names.
package domainscope

import (
	"errors"
	"strings"
)

// MaxScopeLength mirrors the SQL CHECK char_length(domain_scope) <= 253.
const MaxScopeLength = 253

var (
	ErrEmpty    = errors.New("domainscope: scope is empty")
	ErrTooLong  = errors.New("domainscope: scope exceeds 253 characters")
	ErrInvalid  = errors.New("domainscope: scope is not a valid lowercase DNS name")
	ErrWildcard = errors.New("domainscope: stored scope must be a bare subtree root without wildcard")
)

// NormalizeScope validates and canonicalizes a stored subtree scope: trims
// whitespace, lowercases, strips a single trailing dot. Wildcard inputs such as
// "*.example.com" or "**.example.com" are rejected: stored scopes are bare
// subtree roots. The visible rules match the SQL CHECK constraint on
// domain_scope: lowercase ASCII hostname, <= 253 chars, at least two labels,
// each label 1-63 chars [a-z0-9]([a-z0-9-]*[a-z0-9])?, no leading/trailing dot
// after normalization, no wildcard, no whitespace, no path.
func NormalizeScope(raw string) (string, error) {
	scope := strings.TrimSpace(raw)
	if scope == "" {
		return "", ErrEmpty
	}
	if strings.ContainsAny(scope, "*") {
		return "", ErrWildcard
	}
	// A single trailing dot is the DNS root form; strip it before validation.
	scope = strings.TrimSuffix(scope, ".")
	if scope == "" {
		return "", ErrInvalid
	}
	scope = strings.ToLower(scope)
	if len(scope) > MaxScopeLength {
		return "", ErrTooLong
	}
	labels := strings.Split(scope, ".")
	if len(labels) < 2 {
		return "", ErrInvalid
	}
	for _, label := range labels {
		if !validLabel(label) {
			return "", ErrInvalid
		}
	}
	return scope, nil
}

// validLabel checks one lowercase LDH label: 1-63 chars, alnum, internal
// hyphens allowed, must start and end alphanumeric.
func validLabel(label string) bool {
	if len(label) < 1 || len(label) > 63 {
		return false
	}
	for i := 0; i < len(label); i++ {
		c := label[i]
		switch {
		case c >= 'a' && c <= 'z', c >= '0' && c <= '9':
		case c == '-' && i > 0 && i < len(label)-1:
		default:
			return false
		}
	}
	return true
}

// validDomainLabels checks a dotted lowercase ASCII/punycode hostname: at
// least two labels, each a valid LDH label (non-empty, no whitespace, no
// repeated/leading/trailing dot).
func validDomainLabels(name string) bool {
	if name == "" {
		return false
	}
	labels := strings.Split(name, ".")
	if len(labels) < 2 {
		return false
	}
	for _, label := range labels {
		if !validLabel(label) {
			return false
		}
	}
	return true
}

// normalizeFQDN lowercases and strips one trailing dot from a caller-supplied
// domain name for matching. Invalid shapes (leading dot, empty/repeated dot
// labels, whitespace, single label, non-ASCII) return "" so they never match a
// valid scope; full validation is the handler's job.
func normalizeFQDN(fqdn string) string {
	name := strings.ToLower(strings.TrimSpace(fqdn))
	name = strings.TrimSuffix(name, ".")
	if !validDomainLabels(name) {
		return ""
	}
	return name
}

// normalizeScopeForMatch canonicalizes a scope for matching without rejecting
// wildcard forms (a `**.example.com` style input is accepted defensively as
// "example.com"), but the SQL/API layers only store NormalizeScope output.
// Single-label, leading-dot, repeated-dot, whitespace and non-ASCII inputs are
// rejected (return "") so e.g. ScopeCovers("com", "example.com") is false.
func normalizeScopeForMatch(scope string) string {
	s := strings.ToLower(strings.TrimSpace(scope))
	s = strings.TrimSuffix(s, ".")
	s = strings.TrimPrefix(s, "**.")
	s = strings.TrimPrefix(s, "*.")
	if !validDomainLabels(s) {
		return ""
	}
	return s
}

// ScopeCovers reports whether scope covers fqdn. Both arguments are normalized
// (lowercase, trailing dots stripped); matching is exact or a label-boundary
// suffix match: fqdn == scope or strings.HasSuffix(fqdn, "."+scope).
// ScopeCovers("example.com", "notexample.com") == false;
// ScopeCovers("qaq.example.com", "example.com") == false;
// ScopeCovers("example.com", "x.y.example.com") == true;
// ScopeCovers("qaq.example.com", "x.qaq.example.com") == true.
func ScopeCovers(scope, fqdn string) bool {
	s := normalizeScopeForMatch(scope)
	name := normalizeFQDN(fqdn)
	if s == "" || name == "" {
		return false
	}
	return name == s || strings.HasSuffix(name, "."+s)
}

// ScopeContains reports whether parent covers child (parent == child or child
// is a subdomain of parent). Used by future sub-delegation validation so a
// caller cannot hand out a scope larger than the one they hold.
func ScopeContains(parent, child string) bool {
	p := normalizeScopeForMatch(parent)
	c := normalizeScopeForMatch(child)
	if p == "" || c == "" {
		return false
	}
	return c == p || strings.HasSuffix(c, "."+p)
}

// MatchAny reports whether any scope in scopes covers fqdn.
func MatchAny(scopes []string, fqdn string) bool {
	for _, scope := range scopes {
		if ScopeCovers(scope, fqdn) {
			return true
		}
	}
	return false
}
