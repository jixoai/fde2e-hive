// Package site implements the tenant site data plane: Host parsing, route
// resolution (PostgreSQL + 1s cache), the stdlib reverse proxy and the branded
// error pages.
//
// Behaviour is ported from apps/site-worker (Node/TS), which remains the
// reference implementation until cut-over. The one intentional difference is
// the proxy engine: httputil.ReverseProxy also forwards Connection/Upgrade
// (WebSockets), which the Node channel proxy filtered out.
package site

import (
	"regexp"
	"strings"
)

// SiteDomain is the fixed root of the tenant site host space:
// every service domain is `<service>-<username>.site.fde2e.com`.
const SiteDomain = "site.fde2e.com"

// SiteHostMaxLabelLength bounds the first label (`<service>-<username>`).
const SiteHostMaxLabelLength = 63

// ServiceSlugs is the closed service whitelist (product naming, not tenant
// choice). Keep in sync with packages/shared/src/site.ts.
var ServiceSlugs = []string{
	"app",
	"web",
	"docs",
	"portal",
	"console",
	"chat",
	"blog",
	"shop",
	"status",
}

var serviceSlugSet = func() map[string]struct{} {
	set := make(map[string]struct{}, len(ServiceSlugs))
	for _, slug := range ServiceSlugs {
		set[slug] = struct{}{}
	}
	return set
}()

// usernamePattern is the account username rule (the same source of truth used
// by tenant accounts): ^[a-z0-9]{3,30}$.
var usernamePattern = regexp.MustCompile(`^[a-z0-9]{3,30}$`)

var siteHostPattern = regexp.MustCompile(`^([a-z0-9][a-z0-9-]{0,61}[a-z0-9]?)\.` + regexp.QuoteMeta(SiteDomain) + `$`)

// reservedUsernames mirrors RESERVED_USERNAMES in packages/shared/src/username.ts.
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

// reservedHostLabels mirrors RESERVED_HOST_LABELS (reserved usernames plus
// infrastructure labels reserved for the site edge itself).
var reservedHostLabels = func() map[string]struct{} {
	set := make(map[string]struct{}, len(reservedUsernames)+5)
	for name := range reservedUsernames {
		set[name] = struct{}{}
	}
	for _, name := range []string{"site-worker", "sitegateway", "gateway", "registry", "registry-ui"} {
		set[name] = struct{}{}
	}
	return set
}()

// HostParts is a parsed `<service>-<username>.site.fde2e.com` host.
type HostParts struct {
	ServiceSlug string
	Username    string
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
	if len(label) > SiteHostMaxLabelLength {
		return HostParts{}, false
	}
	if _, reserved := reservedHostLabels[label]; reserved {
		return HostParts{}, false
	}

	// label = <service>-<username>; neither part contains '-', so every split
	// point is tried (the service must be a whitelisted slug and the username
	// must satisfy the account rule).
	for index := 2; index <= len(label)-3; index++ {
		if label[index] != '-' {
			continue
		}
		serviceSlug := label[:index]
		username := label[index+1:]
		if _, ok := serviceSlugSet[serviceSlug]; !ok {
			continue
		}
		if !usernamePattern.MatchString(username) {
			continue
		}
		if _, reserved := reservedUsernames[username]; reserved {
			continue
		}
		return HostParts{ServiceSlug: serviceSlug, Username: username, FQDN: fqdn}, true
	}
	return HostParts{}, false
}

// BuildFQDN builds `<service>-<username>.site.fde2e.com` after normalising the
// username. The caller is responsible for validating the inputs.
func BuildFQDN(serviceSlug, username string) string {
	return strings.ToLower(strings.TrimSpace(serviceSlug)) + "-" +
		strings.ToLower(strings.TrimSpace(username)) + "." + SiteDomain
}
