// Package site implements the tenant site data plane: Host parsing, route
// resolution (PostgreSQL + 1s cache), the stdlib reverse proxy and the branded
// error pages.
//
// Behaviour is ported from apps/site-worker (Node/TS), which remains the
// reference implementation until cut-over. The one intentional difference is
// the proxy engine: httputil.ReverseProxy also forwards Connection/Upgrade
// (WebSockets), which the Node channel proxy filtered out.
//
// The unified endpoint model (change hive-endpoint-unify) replaced the legacy
// `<service>-<username>` host space: any validated label under the site domain
// is a candidate route. Reserved labels stay unreachable here and are also
// rejected at creation time (ValidateLabel).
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

// EndpointLabelMaxLength is the control-plane label limit (2..31 characters),
// tighter than a DNS label because it is also a product namespace.
const EndpointLabelMaxLength = 31

// endpointLabelPattern is the published label rule:
// ^[a-z0-9][a-z0-9-]{1,30}$ (2..31 chars, starts alphanumeric).
var endpointLabelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{1,30}$`)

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
		// endpoint / data-plane infrastructure
		"turn", "stun", "frps", "frpc", "dataplane", "endpoint", "endpoints",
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
	if !endpointLabelPattern.MatchString(label) {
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
	label, ok := ValidateLabel(match[1])
	if !ok {
		return HostParts{}, false
	}
	return HostParts{Label: label, FQDN: fqdn}, true
}
