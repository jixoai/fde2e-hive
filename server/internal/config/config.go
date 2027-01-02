// Package config loads Hive server configuration from environment variables.
//
// Variable names follow the existing Node services (deploy/hive/env.example,
// apps/api/.env.example) so a cut-over needs no re-invention of the secret set:
//
//	DATABASE_URL / SERVICE_SECRET / WEB_ORIGINS / TURN_* / FRPS_* / PORT / HOST ...
//
// AUTH_SECRET is the canonical name for the Go server; the legacy
// BETTER_AUTH_SECRET is accepted as a fallback while the Node service is still
// deployed (removed together with the Node implementation at cut-over).
//
// Load validates shape only (URL scheme, integer ranges, durations). Required
// secrets are enforced per command: `serve` calls ValidateForServe, while
// `migrate` / `bootstrap-admin` only need DATABASE_URL.
package config

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// MinimumSecretLength is the minimum length for shared secrets (32 chars, the
// same bar as the Node services and deploy/env.example).
const MinimumSecretLength = 32

// defaultMailDomain is the historical single-domain default; MAIL_DOMAIN may
// now carry a comma-separated list whose first entry stays the primary domain.
const defaultMailDomain = "fde2e.com"

// Config is the fully parsed process configuration.
type Config struct {
	// Env is the deployment environment label (HIVE_ENV, default "development").
	Env string

	DatabaseURL string
	DB          DB
	HTTP        HTTP
	Auth        Auth
	WebOrigins  []string
	// ChatOrigins is the CHAT_CLIENT_ORIGINS allowlist for the public chat config
	// endpoint; empty uses the defaults declared in httpapi.
	ChatOrigins []string
	// HostGatewaySuffix is HOST_GATEWAY_SUFFIX (default .user.chat.fde2e.com):
	// request Host suffix that identifies a user subdomain served by the
	// zero-storage host gateway (local E2E uses .user.chat.fde2e.localhost).
	HostGatewaySuffix string
	// CommBodyTimeout is HIVE_COMM_BODY_TIMEOUT (default 60s): the WebSocket
	// message-body read timeout (header wait is intentionally unbounded so
	// idle connections stay open); zero means the httpapi default.
	CommBodyTimeout time.Duration
	Service         Service
	Turn            Turn
	Frps            Frps
	Mail            Mail
	OIDC            OIDC
	// WebAuthN configures the Passkey relying party (WEBAUTHN_RP_ID /
	// WEBAUTHN_RP_ORIGINS). By default Passkeys are enabled and derive from
	// OIDC_ISSUER (RPID = issuer host, RPOrigins = issuer origin);
	// WEBAUTHN_ENABLED=false disables the Passkey endpoints (readable 503).
	WebAuthN WebAuthN
	// Contact is the contact-hub configuration (form submissions, contact@
	// notifications/forwarding). It is inert unless CONTACT_ENABLED=true and the
	// mail control plane is configured.
	Contact Contact

	// TrustProxy enables X-Forwarded-For parsing for audit/rate-limit IPs.
	// Keep false unless the process is only reachable through the trusted
	// OpenResty edge (otherwise client IPs become forgeable).
	TrustProxy bool

	LogLevel slog.Level

	// HiveOrigin is HIVE_ORIGIN (default https://hive.fde2e.com): the only
	// origin the accounts SSO redirectTo allowlist accepts.
	HiveOrigin string

	// AdminUsername is HIVE_ADMIN_USERNAME: the preferred default mentor for
	// newly created AI employees. When unset or not matching an active
	// internal human admin, the earliest active internal human admin is used.
	AdminUsername string

	// Magpie holds the Token API usage-query upstream (MAGPIE_* env).
	Magpie Magpie

	// AliyunSTSEndpoint overrides the STS endpoint used for RAM account
	// credential validation. Only HIVE_ENV=development may set it (local
	// stubs); production always uses the public STS endpoint.
	AliyunSTSEndpoint string

	// Pay configures the independent payment gateway process (`hive serve pay`,
	// pay.fde2e.com). It is separate from the main API listener and only needs
	// AUTH_SECRET + DATABASE_URL + a valid Pay section (see ValidateForServePay).
	Pay Pay

	// Center configures the FDE2E 应用中心 (center.fde2e.com) registry used by
	// the admin console's 「应用中心」 page (change feat-hive-center-management).
	Center Center

	// TestFixtures configures the Shift-Left test fixture harness
	// (change feat-test-fixture-harness). Disabled by default; production
	// additionally requires TEST_FIXTURES_ALLOW_PRODUCTION=true so a stray env
	// cannot open the admin fixture surface on hive.fde2e.com.
	TestFixtures TestFixtures

	// UCloud configures the read-only UCloud cloud-resource inventory and its
	// non-destructive lifecycle actions (change feat-cloud-resource-ucloud).
	// Both UCLOUD_ACCESS_KEY_ID and UCLOUD_ACCESS_KEY_SECRET are required to
	// enable the provider; neither configured keeps the provider disabled
	// (the console shows configuration guidance). A half-configured pair is a
	// startup error.
	UCloud UCloud
}

// UCloud is the UCloud provider configuration (UCLOUD_*).
type UCloud struct {
	// AccessKeyID is UCLOUD_ACCESS_KEY_ID (the API PublicKey).
	AccessKeyID string
	// AccessKeySecret is UCLOUD_ACCESS_KEY_SECRET (the API PrivateKey).
	AccessKeySecret string
	// ProjectID is UCLOUD_PROJECT_ID (optional; sub-accounts may require it).
	ProjectID string
	// Regions is UCLOUD_REGIONS (csv, optional): an explicit scan allowlist.
	// Empty discovers regions through GetRegion.
	Regions []string
	// Endpoint is UCLOUD_API_BASE_URL (test/local stub only). Production
	// rejects any value so the endpoint stays fixed at https://api.ucloud.cn.
	Endpoint string
}

// Configured reports whether both UCloud credential halves are present.
func (u UCloud) Configured() bool {
	return u.AccessKeyID != "" && u.AccessKeySecret != ""
}

// TestFixtures is the test-fixture harness configuration (TEST_FIXTURES_*).
type TestFixtures struct {
	// Enabled is TEST_FIXTURES_ENABLED (default false). When false every
	// fixture endpoint answers 404 E_NOT_FOUND.
	Enabled bool
	// AllowProduction is TEST_FIXTURES_ALLOW_PRODUCTION (default false).
	// HIVE_ENV=production + Enabled=true without this flag fails closed at
	// startup (ValidateForServe).
	AllowProduction bool
	// TTLMinutes is TEST_FIXTURES_TTL_MINUTES (default 60, range 5–1440): the
	// default lifetime of an auto-cleanup fixture run.
	TTLMinutes int
	// JanitorInterval is TEST_FIXTURES_JANITOR_INTERVAL_SECONDS (default 60,
	// range 5–86400): how often the background janitor sweeps expired runs.
	JanitorInterval time.Duration
}

// Center is the center.fde2e.com configuration.
type Center struct {
	// Origin is CENTER_ORIGIN (default https://center.fde2e.com): the static
	// center site root read by the admin BFF (/api/v1/manifest, /icons/index.json).
	Origin string
	// PublishDir is CENTER_PUBLISH_DIR (optional; empty = read-only management).
	// When set, it must be an existing directory mounted from the center site
	// root (/www/center): the publish adapter writes the additive bundle
	// api/v1/app-public/** and icons/** there.
	PublishDir string
}

// Pay holds the PAY gateway listener and public URL configuration.
type Pay struct {
	// Host is HIVE_PAY_HOST (default 127.0.0.1: the gateway is only reachable
	// through the trusted OpenResty edge).
	Host string
	// Port is HIVE_PAY_PORT (default 8810).
	Port int
	// PublicURL is HIVE_PAY_PUBLIC_URL (default https://pay.fde2e.com). Outside
	// development it must be an https URL with a public host; development allows
	// http/localhost.
	PublicURL string
}

// PayAddress returns the host:port listen address for the pay gateway.
func (c *Config) PayAddress() string {
	return fmt.Sprintf("%s:%d", c.Pay.Host, c.Pay.Port)
}

// Magpie is the Magpie web API configuration for Token API usage queries and
// the per-user gateway key usage cache sync loop.
type Magpie struct {
	WebURL string
	WebKey string
	// SyncInterval is MAGPIE_SYNC_INTERVAL_SECONDS (default 300s, range
	// 30–86400s): how often the serve process refreshes magpie_user_keys usage
	// cache from Magpie and self-heals quotas=false keys.
	SyncInterval time.Duration
}

// WebAuthN is the Passkey relying-party configuration (WEBAUTHN_RP_ID /
// WEBAUTHN_RP_ORIGINS / WEBAUTHN_DISPLAY_NAME / WEBAUTHN_ENABLED). An empty
// RPID means the Passkey endpoints are disabled (503 E_UNAVAILABLE).
type WebAuthN struct {
	// Enabled is WEBAUTHN_ENABLED (default true).
	Enabled bool
	// RPID is WEBAUTHN_RP_ID (default = host of OIDC_ISSUER when enabled).
	RPID string
	// RPOrigins is WEBAUTHN_RP_ORIGINS (csv, default = origin of OIDC_ISSUER when enabled).
	RPOrigins []string
	// DisplayName is WEBAUTHN_DISPLAY_NAME (default "FDE2E Hive").
	DisplayName string
}

// RPConfigured reports whether the Passkey endpoints have a usable relying
// party (enabled and a non-empty RPID).
func (w WebAuthN) RPConfigured() bool { return w.Enabled && w.RPID != "" }

// DB holds connection-pool sizing and timeouts.
type DB struct {
	PoolMax                 int
	InvitePoolMax           int
	RegistrationConcurrency int
	ConnectTimeout          time.Duration
}

// HTTP holds the listener configuration.
type HTTP struct {
	Host              string
	Port              int
	ReadHeaderTimeout time.Duration
	ShutdownTimeout   time.Duration
}

// Auth holds session/cookie configuration.
type Auth struct {
	// Secret is AUTH_SECRET (fallback BETTER_AUTH_SECRET). Used to derive
	// session token hashes / cookie signing once D2 wires sessions.
	Secret string
	// SessionTTL is the absolute session lifetime (SESSION_TTL_HOURS).
	SessionTTL time.Duration
	// AllowedHosts mirrors BETTER_AUTH_ALLOWED_HOSTS (dynamic base URL host
	// allowlist; supports host:port and *.domain patterns).
	AllowedHosts []string
}

// Service holds service-to-service HMAC secrets.
type Service struct {
	// Secret is SERVICE_SECRET (api <-> site/webrtc workers).
	Secret string
	// TunnelSecret is TUNNEL_SERVICE_SECRET (hive <-> tunnel data plane).
	TunnelSecret string
}

// Turn holds TURN credential issuance configuration.
type Turn struct {
	Secret     string
	Realm      string
	Host       string
	Port       int
	ExternalIP string
	TotalQuota int
}

// Frps holds frps plugin integration configuration.
type Frps struct {
	PluginSecret  string
	SubdomainHost string
	ServerAddr    string
	ServerPort    int
}

// Mail holds the work-mail control-plane configuration. The service is
// enabled only when both MAIL_ENGINE_URL and MAIL_ADMIN_PASSWORD are set;
// an unconfigured Hive still starts and returns a readable 503 from mail APIs.
type Mail struct {
	Enabled       bool
	EngineURL     string
	AdminUser     string
	AdminPassword string
	Domain        string
	// Domains is MAIL_DOMAIN parsed as a comma-separated list. The first
	// entry is the primary domain used for address generation; additional
	// entries are registered in mail_domains with active=false (registry-
	// only) and are not delivery-routed by this change.
	Domains           []string
	Hostname          string
	RelayHost         string
	RelayPort         int
	RelayUser         string
	RelayPassword     string
	RelaySecurity     string
	AutoProvision     bool
	DefaultQuotaBytes int64
	MaxQuotaBytes     int64
	DailySendLimit    int
	WebmailURL        string

	// System mail (login codes / password resets). From is the visible sender
	// (MAIL_SYSTEM_FROM, default noreply@<domain>); SMTPAddr points at the
	// Stalwart MTA on the compose network so local-domain delivery never waits
	// for an external relay.
	SystemFrom         string
	SystemSMTPAddr     string
	SystemSMTPSecurity string
	SystemSMTPUser     string
	SystemSMTPPassword string
	SystemSMTPHello    string
}

// OIDC holds the OpenID Provider configuration. The provider is enabled only
// when a signing key is configured (inline PEM or a 0600 file); otherwise every
// /oauth and /.well-known endpoint stays unregistered.
type OIDC struct {
	// Issuer is OIDC_ISSUER (default https://account.fde2e.com). It is published
	// in every token and must stay stable once clients have integrated.
	Issuer string
	// IssuerInsecure permits a plain-http issuer (development only).
	IssuerInsecure bool
	// SigningKey is OIDC_SIGNING_KEY (inline PEM).
	SigningKey string
	// SigningKeyNext is OIDC_SIGNING_KEY_NEXT (staged rotation key, JWKS-only).
	SigningKeyNext string
	// SigningKeyFile is OIDC_SIGNING_KEY_FILE (0600 PEM file).
	SigningKeyFile string
	// SigningKeyNextFile is OIDC_SIGNING_KEY_NEXT_FILE.
	SigningKeyNextFile string
	// TokenKey is OIDC_TOKEN_KEY (opaque access-token encryption); empty falls
	// back to AUTH_SECRET.
	TokenKey string
}

// Enabled reports whether a signing key source is configured.
func (o OIDC) Enabled() bool {
	return o.SigningKey != "" || o.SigningKeyFile != ""
}

// Contact holds the contact-hub configuration (CONTACT_* env).
type Contact struct {
	// Enabled is CONTACT_ENABLED (default false). When false the public form and
	// the admin surface answer 503 and no worker starts.
	Enabled bool
	// Mailbox is CONTACT_MAILBOX (default contact@MAIL_DOMAIN), lowercase.
	Mailbox string
	// PollInterval is CONTACT_POLL_SECONDS (default 60s).
	PollInterval time.Duration
	// SeedSubscribers is CONTACT_SEED_SUBSCRIBERS: addresses inserted once at
	// worker start; existing rows are never rewritten.
	SeedSubscribers []string
}

// Load reads configuration from the process environment.
func Load() (*Config, error) {
	return LoadFrom(lookupOS)
}

// LoadFrom reads configuration through lookup, which makes tests hermetic.
// An empty (or whitespace-only) value is treated as unset.
func LoadFrom(lookup func(key string) (string, bool)) (*Config, error) {
	r := &reader{lookup: lookup}

	mailURL := r.str("MAIL_ENGINE_URL", "")
	mailAdminPassword := r.str("MAIL_ADMIN_PASSWORD", "")
	mailDomains, domainProblems := parseMailDomains(r.raw("MAIL_DOMAIN"))
	for _, problem := range domainProblems {
		r.failf("MAIL_DOMAIN", "%s", problem)
	}
	// Keep deriving defaults from the primary domain even when later entries
	// are invalid; Load already records the error and will not return a config.
	if len(mailDomains) == 0 {
		mailDomains = []string{defaultMailDomain}
	}
	mailDomain := mailDomains[0]
	mailRelaySecurity := strings.ToLower(r.str("MAIL_RELAY_SECURITY", "implicit"))
	switch mailRelaySecurity {
	case "implicit", "starttls":
	default:
		r.failf("MAIL_RELAY_SECURITY", "must be one of implicit|starttls, got %q", mailRelaySecurity)
	}
	mailHostname := r.str("MAIL_HOSTNAME", "mail."+mailDomain)
	mailAdminUser := r.str("MAIL_ADMIN_USER", "admin@"+mailDomain)
	mailWebmail := r.str("MAIL_WEBMAIL_URL", "https://mail."+mailDomain)
	mailSystemFrom := r.str("MAIL_SYSTEM_FROM", "noreply@"+mailDomain)
	mailSystemAddr := r.str("MAIL_SYSTEM_SMTP_ADDR", "stalwart:25")
	mailSystemSecurity := strings.ToLower(r.str("MAIL_SYSTEM_SMTP_SECURITY", "none"))
	switch mailSystemSecurity {
	case "none", "starttls", "implicit":
	default:
		r.failf("MAIL_SYSTEM_SMTP_SECURITY", "must be one of none|starttls|implicit, got %q", mailSystemSecurity)
	}

	contactEnabled := r.boolean("CONTACT_ENABLED", false)
	contactMailbox := strings.ToLower(r.str("CONTACT_MAILBOX", "contact@"+mailDomain))
	if problem := validateContactMailbox(contactMailbox, mailDomain); problem != "" {
		r.failf("CONTACT_MAILBOX", "%s", problem)
	}

	oidcIssuer := r.str("OIDC_ISSUER", "https://account.fde2e.com")
	webAuthNCfg := deriveWebAuthNConfig(r, oidcIssuer)

	cfg := &Config{
		Env:           r.str("HIVE_ENV", "development"),
		HiveOrigin:    strings.TrimRight(r.str("HIVE_ORIGIN", "https://hive.fde2e.com"), "/"),
		AdminUsername: strings.TrimSpace(r.str("HIVE_ADMIN_USERNAME", "")),
		DatabaseURL:   r.required("DATABASE_URL"),
		DB: DB{
			PoolMax:                 r.intRange("DB_POOL_MAX", 10, 1, 1000),
			InvitePoolMax:           r.intRange("DB_INVITE_POOL_MAX", 2, 1, 1000),
			RegistrationConcurrency: r.intRange("REGISTRATION_CONCURRENCY", 3, 1, 1000),
			ConnectTimeout:          r.duration("DB_CONNECT_TIMEOUT", 5*time.Second),
		},
		HTTP: HTTP{
			Host:              r.str("HOST", "127.0.0.1"),
			Port:              r.intRange("PORT", 8804, 1, 65535),
			ReadHeaderTimeout: r.duration("HTTP_READ_HEADER_TIMEOUT", 10*time.Second),
			ShutdownTimeout:   r.duration("HTTP_SHUTDOWN_TIMEOUT", 10*time.Second),
		},
		Auth: Auth{
			Secret:       firstNonEmpty(r.str("AUTH_SECRET", ""), r.str("BETTER_AUTH_SECRET", "")),
			SessionTTL:   r.duration("SESSION_TTL_HOURS", 168*time.Hour),
			AllowedHosts: r.csv("BETTER_AUTH_ALLOWED_HOSTS"),
		},
		WebOrigins:        r.csv("WEB_ORIGINS"),
		ChatOrigins:       r.csv("CHAT_CLIENT_ORIGINS"),
		HostGatewaySuffix: strings.ToLower(strings.TrimSpace(r.str("HOST_GATEWAY_SUFFIX", ".user.chat.fde2e.com"))),
		CommBodyTimeout:   r.duration("HIVE_COMM_BODY_TIMEOUT", 60*time.Second),
		Service: Service{
			Secret:       r.str("SERVICE_SECRET", ""),
			TunnelSecret: r.str("TUNNEL_SERVICE_SECRET", ""),
		},
		Turn: Turn{
			Secret:     r.str("TURN_SECRET", ""),
			Realm:      r.str("TURN_REALM", "fde2e.com"),
			Host:       r.str("TURN_HOST", ""),
			Port:       r.intRange("TURN_PORT", 3479, 1, 65535),
			ExternalIP: r.str("TURN_EXTERNAL_IP", ""),
			TotalQuota: r.intRange("TURN_TOTAL_QUOTA", 500, 0, 100000),
		},
		Frps: Frps{
			PluginSecret:  r.str("FRPS_PLUGIN_SECRET", ""),
			SubdomainHost: r.str("FRPS_SUBDOMAIN_HOST", "site.fde2e.com"),
			ServerAddr:    r.str("TUNNEL_FRPS_SERVER_ADDR", "tunnel.fde2e.com"),
			ServerPort:    r.intRange("TUNNEL_FRPS_SERVER_PORT", 13790, 1, 65535),
		},
		Mail: Mail{
			Enabled:           mailURL != "" && mailAdminPassword != "",
			EngineURL:         mailURL,
			AdminUser:         mailAdminUser,
			AdminPassword:     mailAdminPassword,
			Domain:            mailDomain,
			Domains:           mailDomains,
			Hostname:          mailHostname,
			RelayHost:         r.str("MAIL_RELAY_HOST", "smtp.resend.com"),
			RelayPort:         r.intRange("MAIL_RELAY_PORT", 465, 1, 65535),
			RelayUser:         r.str("MAIL_RELAY_USER", "resend"),
			RelayPassword:     r.str("MAIL_RELAY_PASSWORD", ""),
			RelaySecurity:     mailRelaySecurity,
			AutoProvision:     r.boolean("MAIL_AUTO_PROVISION", true),
			DefaultQuotaBytes: int64(r.intRange("MAIL_DEFAULT_QUOTA_BYTES", 536870912, 64<<20, 1<<40)),
			MaxQuotaBytes:     int64(r.intRange("MAIL_MAX_QUOTA_BYTES", 2147483648, 64<<20, 1<<40)),
			DailySendLimit:    r.intRange("MAIL_DAILY_SEND_LIMIT", 200, 0, 100000),
			WebmailURL:        mailWebmail,

			SystemFrom:         mailSystemFrom,
			SystemSMTPAddr:     mailSystemAddr,
			SystemSMTPSecurity: mailSystemSecurity,
			SystemSMTPUser:     r.str("MAIL_SYSTEM_SMTP_USER", ""),
			SystemSMTPPassword: r.str("MAIL_SYSTEM_SMTP_PASSWORD", ""),
			SystemSMTPHello:    r.str("MAIL_SYSTEM_SMTP_HELO", "mail."+mailDomain),
		},
		OIDC: OIDC{
			Issuer:             oidcIssuer,
			IssuerInsecure:     r.boolean("OIDC_INSECURE_ISSUER", false),
			SigningKey:         r.str("OIDC_SIGNING_KEY", ""),
			SigningKeyNext:     r.str("OIDC_SIGNING_KEY_NEXT", ""),
			SigningKeyFile:     r.str("OIDC_SIGNING_KEY_FILE", ""),
			SigningKeyNextFile: r.str("OIDC_SIGNING_KEY_NEXT_FILE", ""),
			TokenKey:           r.str("OIDC_TOKEN_KEY", ""),
		},
		Contact: Contact{
			Enabled:         contactEnabled,
			Mailbox:         contactMailbox,
			PollInterval:    time.Duration(r.intRange("CONTACT_POLL_SECONDS", 60, 5, 3600)) * time.Second,
			SeedSubscribers: r.csv("CONTACT_SEED_SUBSCRIBERS"),
		},
		WebAuthN:   webAuthNCfg,
		TrustProxy: r.boolean("TRUST_PROXY", false),
		LogLevel:   r.logLevel("LOG_LEVEL", slog.LevelInfo),
		Magpie: Magpie{
			WebURL:       r.str("MAGPIE_WEB_URL", "https://magpie.aiweb.xin"),
			WebKey:       r.str("MAGPIE_WEB_KEY", ""),
			SyncInterval: time.Duration(r.intRange("MAGPIE_SYNC_INTERVAL_SECONDS", 300, 30, 86400)) * time.Second,
		},
		AliyunSTSEndpoint: r.str("ALIYUN_STS_ENDPOINT", ""),
		Pay: Pay{
			Host:      r.str("HIVE_PAY_HOST", "127.0.0.1"),
			Port:      r.intRange("HIVE_PAY_PORT", 8810, 1, 65535),
			PublicURL: strings.TrimRight(r.str("HIVE_PAY_PUBLIC_URL", "https://pay.fde2e.com"), "/"),
		},
		Center: Center{
			Origin:     strings.TrimRight(r.str("CENTER_ORIGIN", "https://center.fde2e.com"), "/"),
			PublishDir: r.str("CENTER_PUBLISH_DIR", ""),
		},
		TestFixtures: TestFixtures{
			Enabled:         r.boolean("TEST_FIXTURES_ENABLED", false),
			AllowProduction: r.boolean("TEST_FIXTURES_ALLOW_PRODUCTION", false),
			TTLMinutes:      r.intRange("TEST_FIXTURES_TTL_MINUTES", 60, 5, 1440),
			JanitorInterval: time.Duration(r.intRange("TEST_FIXTURES_JANITOR_INTERVAL_SECONDS", 60, 5, 86400)) * time.Second,
		},
		UCloud: UCloud{
			AccessKeyID:     r.str("UCLOUD_ACCESS_KEY_ID", ""),
			AccessKeySecret: r.str("UCLOUD_ACCESS_KEY_SECRET", ""),
			ProjectID:       r.str("UCLOUD_PROJECT_ID", ""),
			Regions:         r.csv("UCLOUD_REGIONS"),
			Endpoint:        strings.TrimRight(r.str("UCLOUD_API_BASE_URL", ""), "/"),
		},
	}

	// UCloud credentials must be configured as a pair: a half-configured pair
	// fails loudly at startup instead of silently disabling the provider.
	if (cfg.UCloud.AccessKeyID == "") != (cfg.UCloud.AccessKeySecret == "") {
		r.failf("UCLOUD_ACCESS_KEY_ID", "UCLOUD_ACCESS_KEY_ID and UCLOUD_ACCESS_KEY_SECRET must be configured together")
	}

	if cfg.DatabaseURL != "" && !isPostgresURL(cfg.DatabaseURL) {
		r.failf("DATABASE_URL", "must be a postgres:// or postgresql:// URL")
	}
	if cfg.Auth.Secret != "" && len(cfg.Auth.Secret) < MinimumSecretLength {
		r.failf("AUTH_SECRET", "must be at least %d characters (BETTER_AUTH_SECRET legacy fallback counts)", MinimumSecretLength)
	}
	if cfg.Service.Secret != "" && len(cfg.Service.Secret) < MinimumSecretLength {
		r.failf("SERVICE_SECRET", "must be at least %d characters", MinimumSecretLength)
	}
	if cfg.Service.TunnelSecret != "" && len(cfg.Service.TunnelSecret) < MinimumSecretLength {
		r.failf("TUNNEL_SERVICE_SECRET", "must be at least %d characters", MinimumSecretLength)
	}

	if err := errors.Join(r.errs...); err != nil {
		return nil, fmt.Errorf("invalid configuration: %w", err)
	}
	return cfg, nil
}

// ValidateForServePay enforces only what the independent PAY gateway process
// needs: AUTH_SECRET (>=32 chars) for sealing/deriving PAY keys, a valid
// DATABASE_URL, and a valid Pay listener/public URL section. OIDC, mail and
// WebAuthn are NOT required (the gateway serves no control-plane console).
func (c *Config) ValidateForServePay() error {
	var errs []error
	if c.Auth.Secret == "" {
		errs = append(errs, errors.New("AUTH_SECRET (or legacy BETTER_AUTH_SECRET) is required for serve pay"))
	} else if len(c.Auth.Secret) < MinimumSecretLength {
		errs = append(errs, fmt.Errorf("AUTH_SECRET must be at least %d characters", MinimumSecretLength))
	}
	if c.DatabaseURL == "" {
		errs = append(errs, errors.New("DATABASE_URL is required for serve pay"))
	} else if !isPostgresURL(c.DatabaseURL) {
		errs = append(errs, errors.New("DATABASE_URL must be a postgres:// or postgresql:// URL"))
	}
	if c.Pay.Port < 1 || c.Pay.Port > 65535 {
		errs = append(errs, fmt.Errorf("HIVE_PAY_PORT must be between 1 and 65535, got %d", c.Pay.Port))
	}
	errs = append(errs, validatePayPublicURL(c.Pay.PublicURL, c.Env)...)
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return nil
}

// validatePayPublicURL enforces the www gateway public URL policy: an absolute
// URL with a host; https with a public host outside development; development
// also permits http and localhost/loopback hosts.
func validatePayPublicURL(raw, env string) []error {
	u, err := url.Parse(raw)
	if err != nil || u.Scheme == "" || u.Host == "" {
		return []error{fmt.Errorf("HIVE_PAY_PUBLIC_URL must be an absolute URL, got %q", raw)}
	}
	if u.RawQuery != "" || u.Fragment != "" || u.User != nil {
		return []error{errors.New("HIVE_PAY_PUBLIC_URL must not contain userinfo, query or fragment")}
	}
	host := strings.ToLower(u.Hostname())
	isLocal := host == "localhost" || host == "127.0.0.1" || host == "::1"
	if u.Scheme != "https" {
		if env != "development" || !isLocal {
			return []error{fmt.Errorf("HIVE_PAY_PUBLIC_URL must use https outside development (got %q)", raw)}
		}
	}
	if !isLocal {
		if ip := net.ParseIP(host); ip != nil && !isPublicPayIP(ip) {
			return []error{fmt.Errorf("HIVE_PAY_PUBLIC_URL must not use a private or loopback address (got %q)", raw)}
		}
	}
	if env != "development" && isLocal {
		return []error{fmt.Errorf("HIVE_PAY_PUBLIC_URL must use a public host outside development (got %q)", raw)}
	}
	return nil
}

// isPublicPayIP mirrors netguard.IsPublicIP without importing it from config
// (config is loaded by every command including migrate). It rejects loopback,
// private, link-local and unspecified ranges.
func isPublicPayIP(ip net.IP) bool {
	if ip == nil || ip.IsLoopback() || ip.IsPrivate() || ip.IsLinkLocalUnicast() ||
		ip.IsLinkLocalMulticast() || ip.IsMulticast() || ip.IsUnspecified() || ip.IsInterfaceLocalMulticast() {
		return false
	}
	return true
}

// ValidateForServe enforces the secrets the HTTP server needs.
func (c *Config) ValidateForServe() error {
	var errs []error
	if c.Auth.Secret == "" {
		errs = append(errs, errors.New("AUTH_SECRET (or legacy BETTER_AUTH_SECRET) is required for serve"))
	} else if len(c.Auth.Secret) < MinimumSecretLength {
		errs = append(errs, fmt.Errorf("AUTH_SECRET must be at least %d characters", MinimumSecretLength))
	}
	if c.Env != "development" && !c.OIDC.Enabled() {
		// Without a stable signing key every restart would invalidate every
		// client's cached JWKS/ID-token assumptions, so production refuses to
		// start rather than silently generate a throwaway key.
		errs = append(errs, errors.New("OIDC_SIGNING_KEY or OIDC_SIGNING_KEY_FILE is required for serve outside development"))
	}
	if c.HiveOrigin != "" {
		parsed, err := url.Parse(c.HiveOrigin)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
			errs = append(errs, fmt.Errorf("HIVE_ORIGIN must be a bare absolute origin, got %q", c.HiveOrigin))
		} else if parsed.Scheme != "https" && !(c.Env == "development" && (parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1")) {
			errs = append(errs, fmt.Errorf("HIVE_ORIGIN must use https outside development (got %q)", c.HiveOrigin))
		}
	}
	if c.OIDC.Issuer != "" {
		parsed, err := url.Parse(c.OIDC.Issuer)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" {
			errs = append(errs, fmt.Errorf("OIDC_ISSUER must be an absolute URL, got %q", c.OIDC.Issuer))
		} else if parsed.Scheme != "https" && !(c.OIDC.IssuerInsecure || c.Env == "development") {
			errs = append(errs, fmt.Errorf("OIDC_ISSUER must use https outside development (got %q)", c.OIDC.Issuer))
		} else if parsed.RawQuery != "" || parsed.Fragment != "" {
			errs = append(errs, errors.New("OIDC_ISSUER must not contain a query or fragment"))
		}
	}
	if c.OIDC.TokenKey != "" && len(c.OIDC.TokenKey) < MinimumSecretLength {
		errs = append(errs, fmt.Errorf("OIDC_TOKEN_KEY must be at least %d characters", MinimumSecretLength))
	}
	if c.AliyunSTSEndpoint != "" && c.Env != "development" {
		errs = append(errs, errors.New("ALIYUN_STS_ENDPOINT is only allowed when HIVE_ENV=development"))
	}
	if c.UCloud.Endpoint != "" && c.Env != "development" {
		errs = append(errs, errors.New("UCLOUD_API_BASE_URL is only allowed when HIVE_ENV=development"))
	}
	// Fail-closed test fixtures (change feat-test-fixture-harness): enabling
	// the admin fixture surface on a production deployment requires the
	// explicit TEST_FIXTURES_ALLOW_PRODUCTION=true acknowledgement, otherwise a
	// stray env var would let anyone with admin credentials mint test accounts
	// on the live database.
	if c.TestFixtures.Enabled && c.Env == "production" && !c.TestFixtures.AllowProduction {
		errs = append(errs, errors.New("TEST_FIXTURES_ENABLED=true is not allowed in production without TEST_FIXTURES_ALLOW_PRODUCTION=true"))
	}
	if c.Center.Origin != "" {
		parsed, err := url.Parse(c.Center.Origin)
		if err != nil || parsed.Scheme == "" || parsed.Host == "" || parsed.Path != "" || parsed.RawQuery != "" || parsed.Fragment != "" || parsed.User != nil {
			errs = append(errs, fmt.Errorf("CENTER_ORIGIN must be a bare absolute origin, got %q", c.Center.Origin))
		} else if parsed.Scheme != "https" && !(c.Env == "development" && (parsed.Hostname() == "localhost" || parsed.Hostname() == "127.0.0.1")) {
			errs = append(errs, fmt.Errorf("CENTER_ORIGIN must use https outside development (got %q)", c.Center.Origin))
		}
	}
	if c.Center.PublishDir != "" && !filepath.IsAbs(c.Center.PublishDir) {
		errs = append(errs, fmt.Errorf("CENTER_PUBLISH_DIR must be an absolute path, got %q", c.Center.PublishDir))
	}
	for _, originErr := range validateWebAuthNOrigins(c.WebAuthN, c.Env) {
		errs = append(errs, originErr)
	}
	if err := errors.Join(errs...); err != nil {
		return fmt.Errorf("invalid configuration: %w", err)
	}
	return nil
}

// validateWebAuthNOrigins checks the relying-party origin set when Passkeys
// are configured: an enabled RP needs at least one absolute origin whose host
// is the RPID or a registrable subdomain of it (WebAuthn scoping rule), and
// plain http origins are only accepted in development or for loopback hosts
// (localhost / 127.0.0.1, which browsers treat as secure contexts).
func validateWebAuthNOrigins(w WebAuthN, env string) []error {
	if !w.Enabled || w.RPID == "" {
		return nil
	}
	var errs []error
	if strings.EqualFold(w.RPID, "accounts.fde2e.com") || strings.HasSuffix(strings.ToLower(w.RPID), ".accounts.fde2e.com") {
		errs = append(errs, fmt.Errorf("WEBAUTHN_RP_ID %q targets the legacy redirect-only accounts host; use account.fde2e.com", w.RPID))
	}
	if len(w.RPOrigins) == 0 {
		return append(errs, fmt.Errorf("WEBAUTHN_RP_ORIGINS is required when WEBAUTHN_RP_ID is set"))
	}
	for _, raw := range w.RPOrigins {
		parsed, err := url.Parse(raw)
		if err != nil || parsed.Host == "" || (parsed.Scheme != "https" && parsed.Scheme != "http") {
			errs = append(errs, fmt.Errorf("WEBAUTHN_RP_ORIGINS entry %q must be an absolute http(s) origin", raw))
			continue
		}
		if parsed.Scheme == "http" && env != "development" && parsed.Hostname() != "localhost" && parsed.Hostname() != "127.0.0.1" {
			errs = append(errs, fmt.Errorf("WEBAUTHN_RP_ORIGINS entry %q must use https outside development", raw))
		}
		host := parsed.Hostname()
		if host != w.RPID && !strings.HasSuffix(host, "."+w.RPID) {
			errs = append(errs, fmt.Errorf("WEBAUTHN_RP_ORIGINS entry %q host is not scoped to WEBAUTHN_RP_ID %q", raw, w.RPID))
		}
		if host == "hive.fde2e.com" || strings.HasSuffix(host, ".hive.fde2e.com") {
			errs = append(errs, fmt.Errorf("WEBAUTHN_RP_ORIGINS entry %q must target the accounts domain, not hive", raw))
		}
		if host == "accounts.fde2e.com" || strings.HasSuffix(host, ".accounts.fde2e.com") {
			errs = append(errs, fmt.Errorf("WEBAUTHN_RP_ORIGINS entry %q targets the legacy redirect-only accounts host; use account.fde2e.com", raw))
		}
	}
	return errs
}

// deriveWebAuthNConfig resolves WEBAUTHN_ENABLED / WEBAUTHN_RP_ID /
// WEBAUTHN_RP_ORIGINS / WEBAUTHN_DISPLAY_NAME. Passkeys are on by default and
// derive from OIDC_ISSUER so a standard deployment needs no extra
// configuration: RPID = issuer host, RPOrigins = issuer origin.
// WEBAUTHN_ENABLED=false turns the endpoints off (503 E_UNAVAILABLE); the
// combination WEBAUTHN_ENABLED=false with an explicit WEBAUTHN_RP_ID is
// rejected so operators do not silently lose an intended RP.
func deriveWebAuthNConfig(r *reader, oidcIssuer string) WebAuthN {
	enabled := r.boolean("WEBAUTHN_ENABLED", true)
	rpID := r.str("WEBAUTHN_RP_ID", "")
	rpOrigins := r.csv("WEBAUTHN_RP_ORIGINS")
	displayName := r.str("WEBAUTHN_DISPLAY_NAME", "FDE2E")

	if !enabled {
		if rpID != "" {
			r.failf("WEBAUTHN_ENABLED", "cannot be false while WEBAUTHN_RP_ID is set")
		}
		return WebAuthN{Enabled: false, DisplayName: displayName}
	}
	if parsed, err := url.Parse(oidcIssuer); err == nil && parsed.Host != "" {
		if rpID == "" {
			host := parsed.Host
			if h, _, ok := strings.Cut(host, ":"); ok {
				host = h
			}
			rpID = host
		}
		if len(rpOrigins) == 0 {
			rpOrigins = []string{parsed.Scheme + "://" + parsed.Host}
		}
	}
	return WebAuthN{
		Enabled:     true,
		RPID:        rpID,
		RPOrigins:   rpOrigins,
		DisplayName: displayName,
	}
}

// Address returns the host:port listen address.
func (c *Config) Address() string {
	return fmt.Sprintf("%s:%d", c.HTTP.Host, c.HTTP.Port)
}

func isPostgresURL(raw string) bool {
	u, err := url.Parse(raw)
	if err != nil {
		return false
	}
	switch u.Scheme {
	case "postgres", "postgresql":
		return u.Host != "" && strings.Trim(u.Path, "/") != ""
	default:
		return false
	}
}

func firstNonEmpty(values ...string) string {
	for _, v := range values {
		if v != "" {
			return v
		}
	}
	return ""
}

// reader accumulates parse failures so one run reports every bad variable.
type reader struct {
	lookup func(key string) (string, bool)
	errs   []error
}

func (r *reader) raw(key string) string {
	if r.lookup == nil {
		return ""
	}
	v, ok := r.lookup(key)
	if !ok {
		return ""
	}
	return strings.TrimSpace(v)
}

func (r *reader) str(key, def string) string {
	if v := r.raw(key); v != "" {
		return v
	}
	return def
}

func (r *reader) required(key string) string {
	if v := r.raw(key); v != "" {
		return v
	}
	r.failf(key, "is required")
	return ""
}

func (r *reader) intRange(key string, def, min, max int) int {
	raw := r.raw(key)
	if raw == "" {
		return def
	}
	v, err := strconv.Atoi(raw)
	if err != nil {
		r.failf(key, "must be an integer, got %q", raw)
		return def
	}
	if v < min || v > max {
		r.failf(key, "must be between %d and %d, got %d", min, max, v)
		return def
	}
	return v
}

func (r *reader) boolean(key string, def bool) bool {
	raw := r.raw(key)
	if raw == "" {
		return def
	}
	v, err := strconv.ParseBool(raw)
	if err != nil {
		r.failf(key, "must be a boolean, got %q", raw)
		return def
	}
	return v
}

func (r *reader) duration(key string, def time.Duration) time.Duration {
	raw := r.raw(key)
	if raw == "" {
		return def
	}
	// The *_HOURS variables are plain numbers; other names take Go durations.
	if strings.HasSuffix(key, "_HOURS") {
		hours, err := strconv.Atoi(raw)
		if err != nil || hours <= 0 {
			r.failf(key, "must be a positive integer number of hours, got %q", raw)
			return def
		}
		return time.Duration(hours) * time.Hour
	}
	v, err := time.ParseDuration(raw)
	if err != nil || v <= 0 {
		r.failf(key, "must be a positive duration (e.g. 5s), got %q", raw)
		return def
	}
	return v
}

func (r *reader) csv(key string) []string {
	raw := r.raw(key)
	if raw == "" {
		return nil
	}
	parts := strings.Split(raw, ",")
	out := make([]string, 0, len(parts))
	for _, p := range parts {
		if p = strings.TrimSpace(p); p != "" {
			out = append(out, p)
		}
	}
	return out
}

func (r *reader) logLevel(key string, def slog.Level) slog.Level {
	raw := strings.ToLower(r.raw(key))
	if raw == "" {
		return def
	}
	switch raw {
	case "debug":
		return slog.LevelDebug
	case "info":
		return slog.LevelInfo
	case "warn", "warning":
		return slog.LevelWarn
	case "error":
		return slog.LevelError
	default:
		r.failf(key, "must be one of debug|info|warn|error, got %q", raw)
		return def
	}
}

func (r *reader) failf(key, format string, args ...any) {
	r.errs = append(r.errs, fmt.Errorf("%s: %s", key, fmt.Sprintf(format, args...)))
}

var dnsLabelRE = regexp.MustCompile(`^[a-z0-9](?:[a-z0-9-]{0,61}[a-z0-9])?$`)

// parseMailDomains parses MAIL_DOMAIN as a comma-separated list. The first
// entry is the primary domain; whitespace and case are normalized, but empty
// entries, duplicates and malformed DNS names are reported so startup fails
// loudly instead of silently dropping a domain.
func parseMailDomains(raw string) ([]string, []string) {
	raw = strings.TrimSpace(raw)
	if raw == "" {
		return []string{defaultMailDomain}, nil
	}
	parts := strings.Split(raw, ",")
	domains := make([]string, 0, len(parts))
	seen := make(map[string]struct{}, len(parts))
	var problems []string
	for i, part := range parts {
		domain := strings.ToLower(strings.TrimSpace(part))
		if domain == "" {
			problems = append(problems, fmt.Sprintf("item %d is empty (leading, trailing or doubled comma)", i+1))
			continue
		}
		if err := validateMailDomain(domain); err != nil {
			problems = append(problems, fmt.Sprintf("item %q is invalid: %v", part, err))
			continue
		}
		if _, ok := seen[domain]; ok {
			problems = append(problems, fmt.Sprintf("domain %q is duplicated", domain))
			continue
		}
		seen[domain] = struct{}{}
		domains = append(domains, domain)
	}
	return domains, problems
}

// validateMailDomain enforces the conservative shape accepted for MAIL_DOMAIN:
// a plain DNS name (no scheme, slash, port or whitespace), at most 253 bytes,
// labels of 1-63 characters that do not start or end with a hyphen, and at
// least one dot.
func validateMailDomain(domain string) error {
	if len(domain) > 253 {
		return fmt.Errorf("length %d exceeds the DNS limit of 253", len(domain))
	}
	labels := strings.Split(domain, ".")
	if len(labels) < 2 {
		return fmt.Errorf("must contain at least two labels")
	}
	for _, label := range labels {
		if label == "" {
			return fmt.Errorf("contains an empty label")
		}
		if len(label) > 63 {
			return fmt.Errorf("label %q exceeds 63 characters", label)
		}
		if !dnsLabelRE.MatchString(label) {
			return fmt.Errorf("label %q must contain only letters, digits or hyphens and may not start/end with a hyphen", label)
		}
	}
	tld := labels[len(labels)-1]
	if len(tld) < 2 {
		return fmt.Errorf("top-level label %q is too short", tld)
	}
	numeric := true
	for _, r := range tld {
		if r < '0' || r > '9' {
			numeric = false
			break
		}
	}
	if numeric {
		return fmt.Errorf("top-level label %q must not be all digits", tld)
	}
	return nil
}

// validateContactMailbox enforces the CONTACT_MAILBOX shape: a lowercase
// local part @ the primary MAIL_DOMAIN. The mail control plane can only create
// addresses under its primary domain, so a mismatch would silently provision a
// different mailbox.
func validateContactMailbox(address, primaryDomain string) string {
	at := strings.LastIndex(address, "@")
	if at <= 0 || at == len(address)-1 {
		return fmt.Sprintf("must be a full lowercase address local@%s, got %q", primaryDomain, address)
	}
	local, domain := address[:at], address[at+1:]
	if _, err := mail.NormalizeLocalPart(local, false); err != nil {
		return fmt.Sprintf("local part %q is not a valid, non-reserved mailbox local part", local)
	}
	if domain != primaryDomain {
		return fmt.Sprintf("domain %q must equal the primary MAIL_DOMAIN %q", domain, primaryDomain)
	}
	if address != strings.ToLower(address) {
		return "must be lowercase"
	}
	return ""
}

func lookupOS(key string) (string, bool) {
	return os.LookupEnv(key)
}
