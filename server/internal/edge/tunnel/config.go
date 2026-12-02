// Package tunnel implements the frps server plugin data plane: per-tunnel
// authentication for the Login and NewProxy plugin operations, fail-closed
// audit facts, and the plugin's health probes.
//
// The data plane deliberately does not own tunnel lifecycle (create/revoke/
// quota): it only reads the `tunnels` row that the control-plane API created
// and never writes tunnel tokens or pricing fields.
package tunnel

import (
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
)

const (
	// DefaultPluginAddr is the loopback address frps calls for Login/NewProxy.
	DefaultPluginAddr = "127.0.0.1:8807"
	// DefaultSubdomainHost is the frps subdomainHost shared by tenant sites.
	DefaultSubdomainHost = "site.fde2e.com"
	// DefaultMaxActiveChannels mirrors TUNNEL_MAX_ACTIVE_CHANNELS (control
	// plane only; accepted here so one env set configures both processes).
	DefaultMaxActiveChannels = 5
	// DefaultDailyCreateLimit mirrors TUNNEL_DAILY_CREATE_LIMIT.
	DefaultDailyCreateLimit = 10
	// DefaultExpiresDays mirrors TUNNEL_DEFAULT_EXPIRES_DAYS. 0 = endpoints
	// never expire (the unified tunnel model default).
	DefaultExpiresDays = 0
	// DefaultShutdownTimeout bounds graceful plugin shutdown.
	DefaultShutdownTimeout = 10 * time.Second
	// DefaultReadyTimeout bounds the /readyz database probe.
	DefaultReadyTimeout = 2 * time.Second
	// DefaultWorkConnCacheTTL bounds how long a successful Login/NewProxy
	// snapshot may authorise new frp work connections (data connections).
	// Revocation therefore cuts new HTTP/TCP data connections within this
	// window; existing connections follow the frp protocol and are not killed
	// (frp v0.62.1 exposes no server-side proxy close API).
	DefaultWorkConnCacheTTL = time.Second
	// MinWorkConnCacheTTL / MaxWorkConnCacheTTL clamp the operator setting.
	MinWorkConnCacheTTL = 250 * time.Millisecond
	MaxWorkConnCacheTTL = 30 * time.Second
	// MinPluginSecretLength is the minimum FRPS_PLUGIN_SECRET length. The Node
	// worker accepted 16; the Go data plane requires 32 (deploy/env.example
	// generates 48 hex characters).
	MinPluginSecretLength = 32
)

var (
	// subdomainLabelPattern is the same shape the baseline `tunnels.subdomain`
	// CHECK accepts; keeping it here rejects odd rows before frps sees them.
	subdomainLabelPattern = regexp.MustCompile(`^[a-z0-9][a-z0-9-]{0,62}$`)
	hostLabelPattern      = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?$`)
)

// Config is the complete plugin data-plane configuration.
type Config struct {
	// PluginAddr is the listen address for the plugin HTTP server
	// (TUNNEL_PLUGIN_ADDR, default 127.0.0.1:8807).
	PluginAddr string
	// PluginSecret is the path secret segment frps includes in
	// [[httpPlugins]].path (FRPS_PLUGIN_SECRET, >= 32 characters).
	PluginSecret string
	// DatabaseURL is the Hive PostgreSQL URL (DATABASE_URL).
	DatabaseURL string
	// SubdomainHost is the frps subdomainHost (TUNNEL_SUBDOMAIN_HOST).
	SubdomainHost string
	// MaxActiveChannels / DailyCreateLimit / DefaultExpiresDays are control
	// plane limits. The plugin validates their range for config parity; it
	// does not enforce quotas itself.
	MaxActiveChannels  int
	DailyCreateLimit   int
	DefaultExpiresDays int
	// WorkConnCacheTTL is the positive cache lifetime for Login/NewProxy
	// snapshots used by the NewWorkConn authorisation hook. Zero uses the
	// default; the value is clamped to the documented range.
	WorkConnCacheTTL time.Duration
	LogLevel         slog.Level
	ShutdownTimeout  time.Duration
	ReadyTimeout     time.Duration
}

// Validate reports every invalid configuration value at once.
func (c Config) Validate() error {
	var errs []error

	if strings.TrimSpace(c.PluginAddr) == "" {
		errs = append(errs, errors.New("TUNNEL_PLUGIN_ADDR is required"))
	} else if _, port, err := net.SplitHostPort(c.PluginAddr); err != nil {
		errs = append(errs, fmt.Errorf("TUNNEL_PLUGIN_ADDR must be host:port: %w", err))
	} else if parsed, err := strconv.Atoi(port); err != nil || parsed < 0 || parsed > 65535 {
		errs = append(errs, fmt.Errorf("TUNNEL_PLUGIN_ADDR has an invalid port %q", port))
	}

	if len(strings.TrimSpace(c.PluginSecret)) < MinPluginSecretLength {
		errs = append(errs, fmt.Errorf("FRPS_PLUGIN_SECRET must be at least %d characters", MinPluginSecretLength))
	}

	if strings.TrimSpace(c.DatabaseURL) == "" {
		errs = append(errs, errors.New("DATABASE_URL is required"))
	} else if u, err := url.Parse(c.DatabaseURL); err != nil || u.Host == "" ||
		strings.Trim(u.Path, "/") == "" ||
		(u.Scheme != "postgres" && u.Scheme != "postgresql") {
		errs = append(errs, errors.New("DATABASE_URL must be a postgres:// or postgresql:// URL with a database name"))
	}

	if err := validateSubdomainHost(c.SubdomainHost); err != nil {
		errs = append(errs, err)
	}
	if c.MaxActiveChannels < 1 || c.MaxActiveChannels > 100 {
		errs = append(errs, fmt.Errorf("TUNNEL_MAX_ACTIVE_CHANNELS must be between 1 and 100, got %d", c.MaxActiveChannels))
	}
	if c.DailyCreateLimit < 1 || c.DailyCreateLimit > 100 {
		errs = append(errs, fmt.Errorf("TUNNEL_DAILY_CREATE_LIMIT must be between 1 and 100, got %d", c.DailyCreateLimit))
	}
	if c.DefaultExpiresDays < 0 || c.DefaultExpiresDays > 3650 {
		errs = append(errs, fmt.Errorf("TUNNEL_DEFAULT_EXPIRES_DAYS must be between 0 and 3650, got %d", c.DefaultExpiresDays))
	}
	if c.ShutdownTimeout <= 0 {
		errs = append(errs, errors.New("shutdown timeout must be > 0"))
	}
	if c.ReadyTimeout <= 0 {
		errs = append(errs, errors.New("readiness timeout must be > 0"))
	}
	if c.WorkConnCacheTTL < 0 ||
		(c.WorkConnCacheTTL > 0 && (c.WorkConnCacheTTL < MinWorkConnCacheTTL || c.WorkConnCacheTTL > MaxWorkConnCacheTTL)) {
		errs = append(errs, fmt.Errorf("work-conn cache ttl must be between %s and %s, got %s",
			MinWorkConnCacheTTL, MaxWorkConnCacheTTL, c.WorkConnCacheTTL))
	}

	return errors.Join(errs...)
}

// workConnCacheTTL returns the effective cache lifetime (default when unset).
func (c Config) workConnCacheTTL() time.Duration {
	if c.WorkConnCacheTTL <= 0 {
		return DefaultWorkConnCacheTTL
	}
	return c.WorkConnCacheTTL
}

func validateSubdomainHost(raw string) error {
	host := normalizeSubdomainHost(raw)
	if host == "" {
		return errors.New("TUNNEL_SUBDOMAIN_HOST is required")
	}
	if host != strings.ToLower(host) {
		return fmt.Errorf("TUNNEL_SUBDOMAIN_HOST must be lowercase, got %q", raw)
	}
	if strings.ContainsAny(host, "/:@ \t\r\n") {
		return fmt.Errorf("TUNNEL_SUBDOMAIN_HOST must be a bare hostname, got %q", raw)
	}
	labels := strings.Split(host, ".")
	if len(labels) < 2 {
		return fmt.Errorf("TUNNEL_SUBDOMAIN_HOST must be a fully-qualified hostname, got %q", raw)
	}
	for _, label := range labels {
		if !hostLabelPattern.MatchString(label) {
			return fmt.Errorf("TUNNEL_SUBDOMAIN_HOST has an invalid label %q", label)
		}
	}
	return nil
}

func normalizeSubdomainHost(raw string) string {
	return strings.TrimSuffix(strings.TrimSpace(raw), ".")
}

// FQDN renders the public hostname for a tunnel subdomain.
func (c Config) FQDN(subdomain string) string {
	host := normalizeSubdomainHost(c.SubdomainHost)
	if host == "" {
		return ""
	}
	return strings.ToLower(strings.TrimSpace(subdomain)) + "." + host
}

// SubdomainAllowed applies the tunnel subdomain whitelist: one DNS label
// matching the baseline schema shape. The control plane decides which label a
// tunnel owns; the plugin only permits that exact label, under the configured
// subdomain host, and never a custom domain.
func (c Config) SubdomainAllowed(subdomain string) bool {
	value := strings.TrimSpace(subdomain)
	if !subdomainLabelPattern.MatchString(value) {
		return false
	}
	fqdn := c.FQDN(value)
	return fqdn != "" && len(fqdn) <= 253
}

// TunnelProxyName is the globally unique frps proxy name derived from the
// tunnel id (`tunnel-<uuid>`), matching the Node worker's naming contract.
func TunnelProxyName(tunnelID string) string {
	id := strings.ToLower(strings.TrimSpace(tunnelID))
	if id == "" {
		return ""
	}
	return "tunnel-" + id
}
