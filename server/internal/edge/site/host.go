// Package site implements the tenant site data plane: Host parsing, route
// resolution (PostgreSQL + 1s cache), the stdlib reverse proxy and the branded
// error pages.
//
// Behaviour is ported from apps/site-worker (Node/TS), which remains the
// reference implementation until cut-over. The one intentional difference is
// the proxy engine: httputil.ReverseProxy also forwards Connection/Upgrade
// (WebSockets), which the Node channel proxy filtered out.
//
// The unified tunnel model (changes hive-endpoint-unify + feat-hive-cli-tunnel)
// replaced the legacy `<service>-<username>` host space with a single tunnel
// label; the
// 2026-11-13 product decision restored the account scoping by appending the
// username server-side: a tunnel's public host is
// `<label>-<username>.site.fde2e.com` (label stays the user input, 2..31).
// Parsing therefore accepts any DNS-shaped first label up to 63 characters;
// label reservation and the 2..31 product rule are creation-time policy
// (ValidateLabel), not routing policy. Routing is database-driven, so a
// well-shaped host without a row is still a branded 404.
package site

import (
	"regexp"
	"sort"
	"strings"
)

// SiteDomain is the fixed root of the tenant site host space in this process:
// every public host is `<label>.site.fde2e.com`. In the control plane the root
// is FRPS_SUBDOMAIN_HOST; deployments keep both in sync (default identical).
const SiteDomain = "site.fde2e.com"

// SiteHostMaxLabelLength bounds the first label.
const SiteHostMaxLabelLength = 63

// TunnelLabelMaxLength is the control-plane label limit (2..31 characters),
// tighter than a DNS label because it is also a product namespace.
const TunnelLabelMaxLength = 31

// tunnelLabelPattern is the published label rule:
// ^[a-z0-9][a-z0-9-]{1,30}$ (2..31 chars, starts alphanumeric).
var tunnelLabelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}$`)

// tunnelHostLabelPattern is the first-label shape a registered endpoint fqdn
// may occupy: a DNS label (2..63 characters, starts alphanumeric). It is wider
// than the user-facing rule because the control plane appends the account
// username (`<label>-<username>`), and still rejects one-character labels
// (the site space is a product namespace, not a general DNS host).
var tunnelHostLabelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,62}$`)

var siteHostPattern = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{0,61}[a-z0-9]?)\.` + regexp.QuoteMeta(SiteDomain) + `$`)

// reservedUsernames mirrors RESERVED_USERNAMES in packages/shared/src/username.ts.
// It is reused as the endpoint-label reservation set so a public host can never
// shadow product or infrastructure names.
var reservedUsernames = map[string]struct{}{
	"auth": {}, "site": {}, "tunnel": {}, "webrtc": {}, "report": {}, "worker": {},
	"www": {}, "api": {}, "admin": {}, "root": {}, "system": {}, "hive": {},
	"support": {}, "mail": {}, "smtp": {}, "ns": {}, "dns": {}, "cdn": {},
	"static": {}, "app": {}, "billing": {}, "blog": {}, "cache": {}, "cloud": {},
	"console": {}, "dashboard": {}, "db": {}, "dev": {}, "docs": {}, "edge": {},
	"ftp": {}, "gateway": {}, "git": {}, "help": {}, "imap": {}, "internal": {},
	"localhost": {}, "login": {}, "media": {}, "monitor": {}, "mysql": {},
	"noreply": {}, "pay": {}, "pop": {}, "postgres": {}, "prod": {}, "proxy": {},
	"redis": {}, "register": {}, "security": {}, "server": {}, "shop": {},
	"sso": {}, "staging": {}, "status": {}, "store": {}, "test": {}, "vpn": {},
	"web": {}, "ws": {}, "wss": {},
}

// reservedHostLabels is the reservation set for endpoint labels: reserved
// usernames plus the site/data-plane infrastructure names introduced by the
// endpoint model.
var reservedHostLabels = func() map[string]struct{} {
	set := make(map[string]struct{}, len(reservedUsernames)+24)
	for name := range reservedUsernames {
		set[name] = struct{}{}
	}
	for _, name := range []string{
		"site-worker", "sitegateway", "registry", "registry-ui",
		// tunnel / data-plane infrastructure (endpoint names stay reserved for
		// historical links and cannot shadow the new /tunnels surface)
		"turn", "stun", "frps", "frpc", "dataplane", "tunnel", "tunnels",
		"endpoint", "endpoints",
		"pg", "prometheus", "grafana", "alertmanager", "acme", "cert",
		"abuse", "postmaster", "hostmaster", "webmaster", "status-page",
		"_acme-challenge", "_hive-verify",
	} {
		set[name] = struct{}{}
	}
	return set
}()

// HostParts is a parsed tenant site host.
type HostParts struct {
	// Label is the first label (the endpoint label).
	Label string
	// FQDN is the normalised host: lower case, no port, no trailing dot.
	FQDN string
}

// NormalizeHost lower-cases the host, strips the port and one trailing dot.
// IPv6 literals are not site hosts and normalise to "".
func NormalizeHost(host string) string {
	value := strings.ToLower(strings.TrimSpace(host))
	if strings.HasPrefix(value, "[") {
		return ""
	}
	if colon := strings.IndexByte(value, ':'); colon >= 0 {
		value = value[:colon]
	}
	value = strings.TrimSuffix(value, ".")
	return value
}

// NormalizeLabel trims and lower-cases a label. It never rejects; callers that
// need the policy use ValidateLabel.
func NormalizeLabel(raw string) string {
	return strings.ToLower(strings.TrimSpace(raw))
}

// ValidateLabel applies the published endpoint-label rule and the reservation
// set. The returned label is normalised (trimmed/lowercase). The rule matches
// the API contract exactly: ^[a-z0-9][a-z0-9-]{1,30}$, minus a trailing '-'
// (invalid DNS name and unreachable through ParseHost).
func ValidateLabel(raw string) (string, bool) {
	label := NormalizeLabel(raw)
	if !tunnelLabelPattern.MatchString(label) {
		return "", false
	}
	if strings.HasSuffix(label, "-") {
		return "", false
	}
	if _, reserved := reservedHostLabels[label]; reserved {
		return "", false
	}
	return label, true
}

// LabelReserved reports whether the normalised label is in the reservation set.
func LabelReserved(raw string) bool {
	_, reserved := reservedHostLabels[NormalizeLabel(raw)]
	return reserved
}

// ReservedLabels returns the reservation set in sorted order (options output).
func ReservedLabels() []string {
	out := make([]string, 0, len(reservedHostLabels))
	for label := range reservedHostLabels {
		out = append(out, label)
	}
	sort.Strings(out)
	return out
}

// validateHostLabel reports whether s has the shape of a registered endpoint
// host label (2..63 chars). Reservation is deliberately not applied here: the
// account suffix can produce reserved-looking combinations (e.g. label "site"
// + username "worker" -> "site-worker") that are legitimate tenant addresses.
func validateHostLabel(raw string) bool {
	label := NormalizeLabel(raw)
	return tunnelHostLabelPattern.MatchString(label) && !strings.HasSuffix(label, "-")
}

// ParseHost parses a tenant site host. ok is false for every host outside the
// site space; callers treat that as "not registered" (branded 404) and never
// leak internal routing.
func ParseHost(rawHost string) (HostParts, bool) {
	fqdn := NormalizeHost(rawHost)
	if fqdn == "" || len(fqdn) > SiteHostMaxLabelLength+1+len(SiteDomain) {
		return HostParts{}, false
	}
	match := siteHostPattern.FindStringSubmatch(fqdn)
	if match == nil {
		return HostParts{}, false
	}
	label := match[1]
	if !validateHostLabel(label) {
		return HostParts{}, false
	}
	return HostParts{Label: label, FQDN: fqdn}, true
}
