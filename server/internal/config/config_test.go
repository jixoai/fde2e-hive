package config

import (
	"log/slog"
	"strings"
	"testing"
	"time"
)

// testSecret is a 32-char fixture (the minimum length for shared secrets).
var testSecret = strings.Repeat("k", 32)

func mapLookup(env map[string]string) func(string) (string, bool) {
	return func(key string) (string, bool) {
		v, ok := env[key]
		return v, ok
	}
}

func load(t *testing.T, env map[string]string) (*Config, error) {
	t.Helper()
	return LoadFrom(mapLookup(env))
}

func mustLoad(t *testing.T, env map[string]string) *Config {
	t.Helper()
	cfg, err := load(t, env)
	if err != nil {
		t.Fatalf("LoadFrom() error = %v", err)
	}
	return cfg
}

func minimalEnv() map[string]string {
	return map[string]string{
		"DATABASE_URL": "postgres://hive:hive@127.0.0.1:15432/hive_go_dev",
		"AUTH_SECRET":  testSecret,
	}
}

func TestLoadDefaults(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())

	if cfg.Env != "development" {
		t.Errorf("Env = %q, want development", cfg.Env)
	}
	if cfg.HTTP.Host != "127.0.0.1" || cfg.HTTP.Port != 8804 {
		t.Errorf("HTTP = %s:%d, want 127.0.0.1:8804", cfg.HTTP.Host, cfg.HTTP.Port)
	}
	if cfg.Address() != "127.0.0.1:8804" {
		t.Errorf("Address() = %q", cfg.Address())
	}
	if cfg.DB.PoolMax != 10 || cfg.DB.InvitePoolMax != 2 || cfg.DB.RegistrationConcurrency != 3 {
		t.Errorf("DB defaults = %+v", cfg.DB)
	}
	if cfg.Auth.SessionTTL != 168*time.Hour {
		t.Errorf("SessionTTL = %s, want 168h", cfg.Auth.SessionTTL)
	}
	if cfg.LogLevel != slog.LevelInfo {
		t.Errorf("LogLevel = %s, want info", cfg.LogLevel)
	}
	if cfg.TrustProxy {
		t.Error("TrustProxy default = true, want false")
	}
	if cfg.Frps.SubdomainHost != "site.fde2e.com" {
		t.Errorf("Frps.SubdomainHost = %q", cfg.Frps.SubdomainHost)
	}
	if cfg.Turn.Port != 3479 || cfg.Turn.Realm != "fde2e.com" {
		t.Errorf("Turn defaults = %+v", cfg.Turn)
	}
	if cfg.OIDC.Issuer != "https://account.fde2e.com" {
		t.Errorf("OIDC.Issuer default = %q, want https://account.fde2e.com", cfg.OIDC.Issuer)
	}
	if cfg.Mail.Domain != "fde2e.com" || strings.Join(cfg.Mail.Domains, ",") != "fde2e.com" {
		t.Errorf("Mail domain defaults = %q / %v", cfg.Mail.Domain, cfg.Mail.Domains)
	}
	if cfg.Mail.Hostname != "mail.fde2e.com" || cfg.Mail.AdminUser != "admin@fde2e.com" {
		t.Errorf("Mail derived defaults = %q / %q", cfg.Mail.Hostname, cfg.Mail.AdminUser)
	}
	if cfg.Mail.RelaySecurity != "implicit" {
		t.Errorf("Mail.RelaySecurity = %q, want implicit", cfg.Mail.RelaySecurity)
	}
	if cfg.Contact.Enabled {
		t.Error("Contact.Enabled default = true, want false")
	}
	if cfg.Contact.Mailbox != "contact@fde2e.com" {
		t.Errorf("Contact.Mailbox default = %q", cfg.Contact.Mailbox)
	}
	if cfg.Contact.PollInterval != 60*time.Second {
		t.Errorf("Contact.PollInterval default = %s, want 60s", cfg.Contact.PollInterval)
	}
	if len(cfg.Contact.SeedSubscribers) != 0 {
		t.Errorf("Contact.SeedSubscribers default = %v, want empty", cfg.Contact.SeedSubscribers)
	}
	if cfg.Magpie.SyncInterval != 300*time.Second {
		t.Errorf("Magpie.SyncInterval default = %s, want 300s", cfg.Magpie.SyncInterval)
	}
}

func TestLoadAdminUsername(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())
	if cfg.AdminUsername != "" {
		t.Errorf("AdminUsername default = %q, want empty", cfg.AdminUsername)
	}
	env := minimalEnv()
	env["HIVE_ADMIN_USERNAME"] = "  HiveOwner  "
	cfg = mustLoad(t, env)
	if cfg.AdminUsername != "HiveOwner" {
		t.Errorf("AdminUsername = %q, want trimmed HiveOwner", cfg.AdminUsername)
	}
}

func TestLoadMagpieSyncInterval(t *testing.T) {
	env := minimalEnv()
	env["MAGPIE_SYNC_INTERVAL_SECONDS"] = "45"
	cfg := mustLoad(t, env)
	if cfg.Magpie.SyncInterval != 45*time.Second {
		t.Errorf("Magpie.SyncInterval = %s, want 45s", cfg.Magpie.SyncInterval)
	}
	for _, raw := range []string{"29", "86401", "abc", "0", "-10"} {
		bad := minimalEnv()
		bad["MAGPIE_SYNC_INTERVAL_SECONDS"] = raw
		if _, err := load(t, bad); err == nil || !strings.Contains(err.Error(), "MAGPIE_SYNC_INTERVAL_SECONDS") {
			t.Errorf("MAGPIE_SYNC_INTERVAL_SECONDS=%s error = %v, want range/parse error", raw, err)
		}
	}
	// Boundaries are inclusive.
	for _, raw := range []string{"30", "86400"} {
		ok := minimalEnv()
		ok["MAGPIE_SYNC_INTERVAL_SECONDS"] = raw
		if _, err := load(t, ok); err != nil {
			t.Errorf("MAGPIE_SYNC_INTERVAL_SECONDS=%s rejected: %v", raw, err)
		}
	}
}

func TestLoadContactConfig(t *testing.T) {
	env := minimalEnv()
	env["CONTACT_ENABLED"] = "true"
	env["CONTACT_MAILBOX"] = " Contact@FDE2E.com "
	env["CONTACT_POLL_SECONDS"] = "30"
	env["CONTACT_SEED_SUBSCRIBERS"] = " a@example.com , B@Example.com "
	cfg := mustLoad(t, env)

	if !cfg.Contact.Enabled {
		t.Error("Contact.Enabled = false, want true")
	}
	if cfg.Contact.Mailbox != "contact@fde2e.com" {
		t.Errorf("Contact.Mailbox = %q, want lowercase", cfg.Contact.Mailbox)
	}
	if cfg.Contact.PollInterval != 30*time.Second {
		t.Errorf("Contact.PollInterval = %s, want 30s", cfg.Contact.PollInterval)
	}
	if got := strings.Join(cfg.Contact.SeedSubscribers, ","); got != "a@example.com,B@Example.com" {
		t.Errorf("Contact.SeedSubscribers = %q", got)
	}
}

func TestLoadContactMailboxValidation(t *testing.T) {
	cases := []struct {
		name    string
		mailbox string
	}{
		{"missing at", "contact"},
		{"missing local part", "@fde2e.com"},
		{"foreign domain", "contact@other.com"},
		{"bad local chars", "contact us@fde2e.com"},
	}
	for _, tc := range cases {
		env := minimalEnv()
		env["CONTACT_ENABLED"] = "true"
		env["CONTACT_MAILBOX"] = tc.mailbox
		if _, err := load(t, env); err == nil {
			t.Errorf("%s: CONTACT_MAILBOX %q accepted", tc.name, tc.mailbox)
		}
	}
	env := minimalEnv()
	env["CONTACT_POLL_SECONDS"] = "1"
	if _, err := load(t, env); err == nil {
		t.Error("CONTACT_POLL_SECONDS=1 accepted, want range error")
	}
}

func TestLoadMailDomains(t *testing.T) {
	env := minimalEnv()
	env["MAIL_DOMAIN"] = " FDE2E.com , Example.ORG ,mail.example.net "
	cfg := mustLoad(t, env)

	want := []string{"fde2e.com", "example.org", "mail.example.net"}
	if got := strings.Join(cfg.Mail.Domains, ","); got != strings.Join(want, ",") {
		t.Fatalf("Mail.Domains = %v, want %v", cfg.Mail.Domains, want)
	}
	if cfg.Mail.Domain != "fde2e.com" {
		t.Errorf("Mail.Domain = %q, want first entry", cfg.Mail.Domain)
	}
	// Derived defaults must use the primary domain, not the raw CSV.
	if cfg.Mail.Hostname != "mail.fde2e.com" {
		t.Errorf("Mail.Hostname = %q", cfg.Mail.Hostname)
	}
	if cfg.Mail.AdminUser != "admin@fde2e.com" {
		t.Errorf("Mail.AdminUser = %q", cfg.Mail.AdminUser)
	}
	if cfg.Mail.SystemFrom != "noreply@fde2e.com" {
		t.Errorf("Mail.SystemFrom = %q", cfg.Mail.SystemFrom)
	}
}

func TestParseMailDomains(t *testing.T) {
	valid := []struct {
		raw  string
		want []string
	}{
		{"", []string{"fde2e.com"}},
		{"fde2e.com", []string{"fde2e.com"}},
		{"fde2e.com,example.org", []string{"fde2e.com", "example.org"}},
		{"FDE2E.COM,Example.ORG", []string{"fde2e.com", "example.org"}},
	}
	for _, tt := range valid {
		got, problems := parseMailDomains(tt.raw)
		if len(problems) != 0 {
			t.Errorf("parseMailDomains(%q) problems = %v", tt.raw, problems)
			continue
		}
		if strings.Join(got, ",") != strings.Join(tt.want, ",") {
			t.Errorf("parseMailDomains(%q) = %v, want %v", tt.raw, got, tt.want)
		}
	}

	invalid := []struct {
		raw     string
		wantSub string
	}{
		{"fde2e.com,", "empty"},
		{",fde2e.com", "empty"},
		{"fde2e.com,,example.org", "empty"},
		{"fde2e.com,FDE2E.COM", "duplicated"},
		{"https://fde2e.com", "invalid"},
		{"fde2e.com/path", "invalid"},
		{"fde2e.com:25", "invalid"},
		{"fde2e .com", "invalid"},
		{"fde2e..com", "empty label"},
		{"-fde2e.com", "invalid"},
		{"fde2e-.com", "invalid"},
		{"localhost", "at least two labels"},
		{"mail.123", "all digits"},
		{strings.Repeat("a", 64) + ".com", "63 characters"},
	}
	for _, tt := range invalid {
		_, problems := parseMailDomains(tt.raw)
		if len(problems) == 0 {
			t.Errorf("parseMailDomains(%q) expected problems", tt.raw)
			continue
		}
		if !strings.Contains(strings.Join(problems, "; "), tt.wantSub) {
			t.Errorf("parseMailDomains(%q) problems = %v, want %q", tt.raw, problems, tt.wantSub)
		}
	}
}

func TestLoadMailRelaySecurity(t *testing.T) {
	env := minimalEnv()
	env["MAIL_RELAY_SECURITY"] = " STARTTLS "
	cfg := mustLoad(t, env)
	if cfg.Mail.RelaySecurity != "starttls" {
		t.Errorf("Mail.RelaySecurity = %q, want starttls", cfg.Mail.RelaySecurity)
	}

	env["MAIL_RELAY_SECURITY"] = ""
	cfg = mustLoad(t, env)
	if cfg.Mail.RelaySecurity != "implicit" {
		t.Errorf("Mail.RelaySecurity empty = %q, want implicit", cfg.Mail.RelaySecurity)
	}
}

func TestLoadOverridesAndCSV(t *testing.T) {
	env := minimalEnv()
	env["HIVE_ENV"] = "production"
	env["PORT"] = "9001"
	env["HOST"] = "0.0.0.0"
	env["WEB_ORIGINS"] = " https://a.example , https://b.example ,, "
	env["LOG_LEVEL"] = "debug"
	env["TRUST_PROXY"] = "true"
	env["SESSION_TTL_HOURS"] = "24"
	env["BETTER_AUTH_ALLOWED_HOSTS"] = "hive.example,local-*.fde2e.com"

	cfg := mustLoad(t, env)

	if cfg.Env != "production" || cfg.Address() != "0.0.0.0:9001" {
		t.Errorf("env/address = %q %q", cfg.Env, cfg.Address())
	}
	if got, want := strings.Join(cfg.WebOrigins, ","), "https://a.example,https://b.example"; got != want {
		t.Errorf("WebOrigins = %q, want %q", got, want)
	}
	if got, want := strings.Join(cfg.Auth.AllowedHosts, ","), "hive.example,local-*.fde2e.com"; got != want {
		t.Errorf("AllowedHosts = %q, want %q", got, want)
	}
	if cfg.LogLevel != slog.LevelDebug {
		t.Errorf("LogLevel = %s, want debug", cfg.LogLevel)
	}
	if !cfg.TrustProxy {
		t.Error("TrustProxy = false, want true")
	}
	if cfg.Auth.SessionTTL != 24*time.Hour {
		t.Errorf("SessionTTL = %s, want 24h", cfg.Auth.SessionTTL)
	}
}

func TestLoadLegacyBetterAuthSecretFallback(t *testing.T) {
	env := map[string]string{
		"DATABASE_URL":       "postgres://hive:hive@127.0.0.1:15432/hive_go_dev",
		"BETTER_AUTH_SECRET": testSecret,
	}
	cfg := mustLoad(t, env)
	if cfg.Auth.Secret != testSecret {
		t.Errorf("Auth.Secret = %q, want legacy fallback", cfg.Auth.Secret)
	}

	// AUTH_SECRET wins when both are present.
	env["AUTH_SECRET"] = "canonical-secret-canonical-secret"
	cfg = mustLoad(t, env)
	if cfg.Auth.Secret != "canonical-secret-canonical-secret" {
		t.Errorf("Auth.Secret = %q, want AUTH_SECRET to win", cfg.Auth.Secret)
	}
}

func TestLoadErrors(t *testing.T) {
	tests := []struct {
		name    string
		mutate  func(map[string]string)
		wantSub string
	}{
		{"missing database url", func(env map[string]string) { delete(env, "DATABASE_URL") }, "DATABASE_URL"},
		{"bad database scheme", func(env map[string]string) { env["DATABASE_URL"] = "mysql://x/y" }, "postgres"},
		{"bad port", func(env map[string]string) { env["PORT"] = "70000" }, "PORT"},
		{"non numeric port", func(env map[string]string) { env["PORT"] = "abc" }, "PORT"},
		{"short auth secret", func(env map[string]string) { env["AUTH_SECRET"] = "short" }, "AUTH_SECRET"},
		{"bad log level", func(env map[string]string) { env["LOG_LEVEL"] = "loud" }, "LOG_LEVEL"},
		{"bad bool", func(env map[string]string) { env["TRUST_PROXY"] = "yes-please" }, "TRUST_PROXY"},
		{"bad duration", func(env map[string]string) { env["DB_CONNECT_TIMEOUT"] = "soon" }, "DB_CONNECT_TIMEOUT"},
		{"bad hours", func(env map[string]string) { env["SESSION_TTL_HOURS"] = "0" }, "SESSION_TTL_HOURS"},
		{"bad mail domain", func(env map[string]string) { env["MAIL_DOMAIN"] = "https://fde2e.com" }, "MAIL_DOMAIN"},
		{"empty mail domain item", func(env map[string]string) { env["MAIL_DOMAIN"] = "fde2e.com," }, "MAIL_DOMAIN"},
		{"duplicate mail domain", func(env map[string]string) { env["MAIL_DOMAIN"] = "fde2e.com,FDE2E.COM" }, "MAIL_DOMAIN"},
		{"bad relay security", func(env map[string]string) { env["MAIL_RELAY_SECURITY"] = "ssl" }, "MAIL_RELAY_SECURITY"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			env := minimalEnv()
			tt.mutate(env)
			_, err := load(t, env)
			if err == nil {
				t.Fatal("LoadFrom() error = nil, want error")
			}
			if !strings.Contains(err.Error(), tt.wantSub) {
				t.Errorf("error = %q, want substring %q", err, tt.wantSub)
			}
		})
	}
}

func TestValidateForServe(t *testing.T) {
	// AUTH_SECRET is not required for migrate/bootstrap, so Load succeeds...
	env := minimalEnv()
	delete(env, "AUTH_SECRET")
	cfg := mustLoad(t, env)

	// ...but serve refuses to start without it.
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "AUTH_SECRET") {
		t.Fatalf("ValidateForServe() error = %v, want AUTH_SECRET error", err)
	}

	cfg.Auth.Secret = testSecret
	if err := cfg.ValidateForServe(); err != nil {
		t.Fatalf("ValidateForServe() error = %v", err)
	}
}

// TestValidateForServeOIDC pins the OIDC production gate: a non-development
// environment without a signing key must refuse to start, and a plain-http
// issuer is only acceptable in development.
func TestValidateForServeOIDC(t *testing.T) {
	env := minimalEnv()
	env["AUTH_SECRET"] = testSecret
	env["HIVE_ENV"] = "production"
	cfg := mustLoad(t, env)
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "OIDC_SIGNING_KEY") {
		t.Fatalf("ValidateForServe() error = %v, want OIDC_SIGNING_KEY error", err)
	}

	cfg.OIDC.SigningKey = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	if err := cfg.ValidateForServe(); err != nil {
		t.Fatalf("ValidateForServe() with signing key error = %v", err)
	}

	cfg.OIDC.Issuer = "http://hive.fde2e.com"
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("ValidateForServe() plain-http issuer error = %v, want https error", err)
	}

	cfg.OIDC.Issuer = "https://hive.fde2e.com/?x=1"
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "query") {
		t.Fatalf("ValidateForServe() issuer query error = %v", err)
	}

	cfg.OIDC.Issuer = "https://hive.fde2e.com"
	cfg.OIDC.TokenKey = "short"
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "OIDC_TOKEN_KEY") {
		t.Fatalf("ValidateForServe() short token key error = %v", err)
	}

	// Development may run without a signing key and with a plain-http issuer.
	devEnv := minimalEnv()
	devEnv["AUTH_SECRET"] = testSecret
	devEnv["HIVE_ENV"] = "development"
	dev := mustLoad(t, devEnv)
	dev.OIDC.Issuer = "http://127.0.0.1:8804"
	if err := dev.ValidateForServe(); err != nil {
		t.Fatalf("development ValidateForServe() error = %v", err)
	}
}

// TestValidateForServeAliyunSTSEndpoint pins the ALIYUN_STS_ENDPOINT gate:
// the local stub override is accepted in development only; production must
// always use the public STS endpoint.
func TestValidateForServeAliyunSTSEndpoint(t *testing.T) {
	env := minimalEnv()
	env["HIVE_ENV"] = "production"
	env["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	env["ALIYUN_STS_ENDPOINT"] = "http://127.0.0.1:15499"
	cfg := mustLoad(t, env)
	if cfg.AliyunSTSEndpoint != "http://127.0.0.1:15499" {
		t.Fatalf("AliyunSTSEndpoint = %q, want stub override", cfg.AliyunSTSEndpoint)
	}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "ALIYUN_STS_ENDPOINT") {
		t.Fatalf("ValidateForServe() error = %v, want ALIYUN_STS_ENDPOINT error", err)
	}

	devEnv := minimalEnv()
	devEnv["HIVE_ENV"] = "development"
	devEnv["ALIYUN_STS_ENDPOINT"] = "http://127.0.0.1:15499"
	dev := mustLoad(t, devEnv)
	if dev.Env != "development" || dev.AliyunSTSEndpoint != "http://127.0.0.1:15499" {
		t.Fatalf("development AliyunSTSEndpoint = %q", dev.AliyunSTSEndpoint)
	}
	if err := dev.ValidateForServe(); err != nil {
		t.Fatalf("development ValidateForServe() error = %v", err)
	}
}

// TestLoadWebAuthNConfig pins the Passkey RP defaults and the disable switch.
// Passkeys are enabled by default and derive from OIDC_ISSUER, so an operator
// can only turn them off explicitly through WEBAUTHN_ENABLED=false.
func TestLoadWebAuthNConfig(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())
	if !cfg.WebAuthN.Enabled || !cfg.WebAuthN.RPConfigured() {
		t.Fatalf("default WebAuthN = %+v, want enabled with derived RP", cfg.WebAuthN)
	}
	if cfg.WebAuthN.RPID != "account.fde2e.com" {
		t.Errorf("default RPID = %q, want account.fde2e.com", cfg.WebAuthN.RPID)
	}
	if len(cfg.WebAuthN.RPOrigins) != 1 || cfg.WebAuthN.RPOrigins[0] != "https://account.fde2e.com" {
		t.Errorf("default RPOrigins = %v, want [https://account.fde2e.com]", cfg.WebAuthN.RPOrigins)
	}
	if cfg.WebAuthN.DisplayName != "FDE2E" {
		t.Errorf("default DisplayName = %q", cfg.WebAuthN.DisplayName)
	}
	if err := cfg.ValidateForServe(); err != nil {
		t.Errorf("default ValidateForServe() error = %v, want nil", err)
	}

	// Explicit alpha override: RPID and origins in the same alpha-account scope
	// so ValidateForServe accepts the derived configuration.
	env := minimalEnv()
	env["WEBAUTHN_RP_ID"] = "alpha-account.fde2e.com"
	env["WEBAUTHN_RP_ORIGINS"] = "https://alpha-account.fde2e.com, https://sub.alpha-account.fde2e.com"
	env["WEBAUTHN_DISPLAY_NAME"] = "FDE2E Alpha"
	override := mustLoad(t, env)
	if override.WebAuthN.RPID != "alpha-account.fde2e.com" || len(override.WebAuthN.RPOrigins) != 2 || override.WebAuthN.DisplayName != "FDE2E Alpha" {
		t.Errorf("override WebAuthN = %+v", override.WebAuthN)
	}
	if err := override.ValidateForServe(); err != nil {
		t.Errorf("override ValidateForServe() error = %v, want nil", err)
	}

	// Explicit disable: endpoints return 503.
	offEnv := minimalEnv()
	offEnv["WEBAUTHN_ENABLED"] = "false"
	off := mustLoad(t, offEnv)
	if off.WebAuthN.Enabled || off.WebAuthN.RPConfigured() || off.WebAuthN.RPID != "" {
		t.Errorf("disabled WebAuthN = %+v, want Enabled=false RPID empty", off.WebAuthN)
	}
	if err := off.ValidateForServe(); err != nil {
		t.Errorf("disabled ValidateForServe() error = %v, want nil", err)
	}

	// Disabled while still pinning an explicit RPID is contradictory.
	contradict := minimalEnv()
	contradict["WEBAUTHN_ENABLED"] = "false"
	contradict["WEBAUTHN_RP_ID"] = "hive.fde2e.com"
	if _, err := load(t, contradict); err == nil || !strings.Contains(err.Error(), "WEBAUTHN_ENABLED") {
		t.Fatalf("WEBAUTHN_ENABLED=false + RPID error = %v, want WEBAUTHN_ENABLED error", err)
	}
}

// TestValidateForServeWebAuthNOrigins refuses an enabled RP whose origins are
// missing, malformed, not scoped to the RPID, or plain http outside dev.
func TestValidateForServeWebAuthNOrigins(t *testing.T) {
	base := func() *Config {
		cfg := mustLoad(t, minimalEnv())
		cfg.Env = "production"
		cfg.OIDC.SigningKey = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
		return cfg
	}
	cfg := base()
	cfg.WebAuthN.RPOrigins = nil
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "WEBAUTHN_RP_ORIGINS") {
		t.Fatalf("missing origins error = %v, want WEBAUTHN_RP_ORIGINS error", err)
	}
	cfg = base()
	cfg.WebAuthN.RPOrigins = []string{"not-a-url"}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "WEBAUTHN_RP_ORIGINS") {
		t.Fatalf("malformed origins error = %v, want WEBAUTHN_RP_ORIGINS error", err)
	}
	cfg = base()
	cfg.WebAuthN.RPOrigins = []string{"https://elsewhere.example"}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "scoped") {
		t.Fatalf("unscoped origins error = %v, want scoped error", err)
	}
	cfg = base()
	cfg.WebAuthN.RPOrigins = []string{"http://hive.fde2e.com"}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("plain-http origins error = %v, want https error", err)
	}
	// A hive host cannot be the Passkey relying party even when scoped to itself.
	cfg = base()
	cfg.WebAuthN.RPID = "hive.fde2e.com"
	cfg.WebAuthN.RPOrigins = []string{"https://hive.fde2e.com"}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "not hive") {
		t.Fatalf("hive RP error = %v, want not hive error", err)
	}
	// The legacy redirect-only accounts host cannot be the Passkey relying party,
	// neither as an RPID nor as an explicit origin.
	envLegacy := minimalEnv()
	envLegacy["WEBAUTHN_RP_ID"] = "accounts.fde2e.com"
	envLegacy["WEBAUTHN_RP_ORIGINS"] = "https://accounts.fde2e.com"
	cfg = mustLoad(t, envLegacy)
	cfg.Env = "production"
	cfg.OIDC.SigningKey = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "legacy") || !strings.Contains(err.Error(), "account.fde2e.com") {
		t.Fatalf("legacy accounts RP error = %v, want legacy/account.fde2e.com error", err)
	}
	cfg = base()
	cfg.WebAuthN.RPID = "account.fde2e.com"
	cfg.WebAuthN.RPOrigins = []string{"https://accounts.fde2e.com"}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "legacy") || !strings.Contains(err.Error(), "account.fde2e.com") {
		t.Fatalf("legacy accounts origin error = %v, want legacy/account.fde2e.com error", err)
	}
	cfg = base()
	cfg.WebAuthN.RPID = "account.fde2e.com"
	cfg.WebAuthN.RPOrigins = []string{"https://accounts.fde2e.com", "https://sub.accounts.fde2e.com"}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "legacy") {
		t.Fatalf("legacy accounts subdomain origin error = %v, want legacy error", err)
	}
	// Development accepts localhost plain http.
	dev := mustLoad(t, minimalEnv())
	dev.WebAuthN.RPID = "localhost"
	dev.WebAuthN.RPOrigins = []string{"http://localhost:8090"}
	if err := dev.ValidateForServe(); err != nil {
		t.Fatalf("development localhost origins error = %v", err)
	}
}

// TestLoadPayDefaults pins the PAY gateway section defaults.
func TestLoadPayDefaults(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())
	if cfg.Pay.Host != "127.0.0.1" || cfg.Pay.Port != 8810 {
		t.Errorf("Pay listener defaults = %s:%d, want 127.0.0.1:8810", cfg.Pay.Host, cfg.Pay.Port)
	}
	if cfg.PayAddress() != "127.0.0.1:8810" {
		t.Errorf("PayAddress() = %q", cfg.PayAddress())
	}
	if cfg.Pay.PublicURL != "https://pay.fde2e.com" {
		t.Errorf("Pay.PublicURL = %q, want https://pay.fde2e.com", cfg.Pay.PublicURL)
	}
}

// TestLoadPayEnvOverride pins explicit HIVE_PAY_* overrides.
func TestLoadPayEnvOverride(t *testing.T) {
	env := minimalEnv()
	env["HIVE_PAY_HOST"] = "0.0.0.0"
	env["HIVE_PAY_PORT"] = "18810"
	env["HIVE_PAY_PUBLIC_URL"] = "https://alpha-pay.fde2e.com/"
	cfg := mustLoad(t, env)
	if cfg.Pay.Host != "0.0.0.0" || cfg.Pay.Port != 18810 || cfg.Pay.PublicURL != "https://alpha-pay.fde2e.com" {
		t.Errorf("Pay override = %+v", cfg.Pay)
	}
}

// TestValidateForServePay only requires AUTH_SECRET + DATABASE_URL + valid Pay
// section; OIDC/mail/WebAuthn are deliberately NOT required.
func TestValidateForServePay(t *testing.T) {
	env := minimalEnv()
	delete(env, "AUTH_SECRET")
	cfg := mustLoad(t, env)
	if err := cfg.ValidateForServePay(); err == nil || !strings.Contains(err.Error(), "AUTH_SECRET") {
		t.Fatalf("ValidateForServePay() error = %v, want AUTH_SECRET error", err)
	}

	// Non-development: no OIDC signing key is still accepted by serve pay.
	prodEnv := minimalEnv()
	prodEnv["HIVE_ENV"] = "production"
	prod := mustLoad(t, prodEnv)
	if err := prod.ValidateForServe(); err == nil {
		t.Fatal("ValidateForServe() should still require OIDC outside development")
	}
	if err := prod.ValidateForServePay(); err != nil {
		t.Fatalf("ValidateForServePay() production error = %v, want nil (no OIDC requirement)", err)
	}

	// Development allows http + localhost public URL.
	dev := mustLoad(t, minimalEnv())
	dev.Pay.PublicURL = "http://127.0.0.1:8810"
	if err := dev.ValidateForServePay(); err != nil {
		t.Fatalf("development ValidateForServePay() localhost http error = %v", err)
	}

	// Non-development refuses http and localhost public URLs.
	bad := mustLoad(t, prodEnv)
	bad.Pay.PublicURL = "http://pay.fde2e.com"
	if err := bad.ValidateForServePay(); err == nil || !strings.Contains(err.Error(), "https") {
		t.Fatalf("plain-http public URL error = %v, want https error", err)
	}
	bad.Pay.PublicURL = "https://127.0.0.1:8810"
	if err := bad.ValidateForServePay(); err == nil || !strings.Contains(err.Error(), "public host") {
		t.Fatalf("loopback public URL error = %v, want public host error", err)
	}
	bad.Pay.PublicURL = "https://192.168.1.1"
	if err := bad.ValidateForServePay(); err == nil || !strings.Contains(err.Error(), "private") {
		t.Fatalf("private IP public URL error = %v, want private error", err)
	}
	bad.Pay.PublicURL = "not-a-url"
	if err := bad.ValidateForServePay(); err == nil || !strings.Contains(err.Error(), "absolute URL") {
		t.Fatalf("malformed public URL error = %v, want absolute URL error", err)
	}
	// Invalid database URL.
	badDsn := mustLoad(t, minimalEnv())
	badDsn.DatabaseURL = "mysql://x/y"
	if err := badDsn.ValidateForServePay(); err == nil || !strings.Contains(err.Error(), "DATABASE_URL") {
		t.Fatalf("bad DATABASE_URL error = %v, want DATABASE_URL error", err)
	}
}

// A-axis P2-2: HIVE_ORIGIN is parsed with the documented production default and
// override, and ValidateForServe rejects malformed or plain-http production values.
func TestLoadHiveOrigin(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())
	if cfg.HiveOrigin != "https://hive.fde2e.com" {
		t.Errorf("HiveOrigin default = %q, want https://hive.fde2e.com", cfg.HiveOrigin)
	}

	env := minimalEnv()
	env["HIVE_ORIGIN"] = "https://alpha-hive.fde2e.com"
	if got := mustLoad(t, env).HiveOrigin; got != "https://alpha-hive.fde2e.com" {
		t.Errorf("HiveOrigin override = %q, want alpha-hive origin", got)
	}

	env["HIVE_ORIGIN"] = "https://alpha-hive.fde2e.com/"
	if got := mustLoad(t, env).HiveOrigin; got != "https://alpha-hive.fde2e.com" {
		t.Errorf("HiveOrigin trailing slash normalized = %q, want no trailing slash", got)
	}
	env["HIVE_ORIGIN"] = "https://alpha-hive.fde2e.com/path"
	cfg = mustLoad(t, env)
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "HIVE_ORIGIN") {
		t.Errorf("HIVE_ORIGIN with path error = %v, want HIVE_ORIGIN error", err)
	}

	env["HIVE_ENV"] = "production"
	env["HIVE_ORIGIN"] = "http://hive.fde2e.com"
	env["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	cfg = mustLoad(t, env)
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "HIVE_ORIGIN must use https") {
		t.Errorf("plain-http production HIVE_ORIGIN error = %v", err)
	}

	// Development may use a plain-http loopback origin (alpha local testing).
	devEnv := minimalEnv()
	devEnv["HIVE_ORIGIN"] = "http://127.0.0.1:13650"
	dev := mustLoad(t, devEnv)
	if err := dev.ValidateForServe(); err != nil {
		t.Errorf("development loopback HIVE_ORIGIN error = %v", err)
	}
}

// CENTER_ORIGIN defaults to center.fde2e.com, accepts bare https origins and
// development loopback; CENTER_PUBLISH_DIR must be absolute and optional.
func TestLoadCenterConfig(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())
	if cfg.Center.Origin != "https://center.fde2e.com" {
		t.Errorf("Center.Origin default = %q, want https://center.fde2e.com", cfg.Center.Origin)
	}
	if cfg.Center.PublishDir != "" {
		t.Errorf("Center.PublishDir default = %q, want empty", cfg.Center.PublishDir)
	}

	env := minimalEnv()
	env["CENTER_ORIGIN"] = "https://alpha-center.fde2e.com/"
	env["CENTER_PUBLISH_DIR"] = "/www/center"
	cfg = mustLoad(t, env)
	if cfg.Center.Origin != "https://alpha-center.fde2e.com" {
		t.Errorf("Center.Origin override = %q", cfg.Center.Origin)
	}
	if cfg.Center.PublishDir != "/www/center" {
		t.Errorf("Center.PublishDir = %q", cfg.Center.PublishDir)
	}
	if err := cfg.ValidateForServe(); err != nil {
		t.Errorf("valid center config rejected: %v", err)
	}

	env["CENTER_ORIGIN"] = "https://alpha-center.fde2e.com/path"
	env["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	cfg = mustLoad(t, env)
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "CENTER_ORIGIN") {
		t.Errorf("CENTER_ORIGIN with path error = %v", err)
	}

	badDir := minimalEnv()
	badDir["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	badDir["CENTER_PUBLISH_DIR"] = "relative/center"
	if err := mustLoad(t, badDir).ValidateForServe(); err == nil || !strings.Contains(err.Error(), "CENTER_PUBLISH_DIR") {
		t.Errorf("relative CENTER_PUBLISH_DIR error = %v", err)
	}

	prod := minimalEnv()
	prod["HIVE_ENV"] = "production"
	prod["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	prod["CENTER_ORIGIN"] = "http://center.fde2e.com"
	if err := mustLoad(t, prod).ValidateForServe(); err == nil || !strings.Contains(err.Error(), "CENTER_ORIGIN must use https") {
		t.Errorf("plain-http production CENTER_ORIGIN error = %v", err)
	}

	dev := minimalEnv()
	dev["CENTER_ORIGIN"] = "http://127.0.0.1:13650"
	if err := mustLoad(t, dev).ValidateForServe(); err != nil {
		t.Errorf("development loopback CENTER_ORIGIN error = %v", err)
	}
}

// TestTestFixturesConfig pins the Shift-Left fixture switches: defaults are
// closed, TTL/janitor ranges are enforced, and production refuses to enable
// the fixture surface without the explicit allow flag (fail-closed startup).
func TestTestFixturesConfig(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())
	if cfg.TestFixtures.Enabled {
		t.Error("TestFixtures.Enabled default = true, want false")
	}
	if cfg.TestFixtures.AllowProduction {
		t.Error("TestFixtures.AllowProduction default = true, want false")
	}
	if cfg.TestFixtures.TTLMinutes != 60 {
		t.Errorf("TestFixtures.TTLMinutes default = %d, want 60", cfg.TestFixtures.TTLMinutes)
	}
	if cfg.TestFixtures.JanitorInterval != 60*time.Second {
		t.Errorf("TestFixtures.JanitorInterval default = %s, want 60s", cfg.TestFixtures.JanitorInterval)
	}

	env := minimalEnv()
	env["TEST_FIXTURES_ENABLED"] = "true"
	env["TEST_FIXTURES_TTL_MINUTES"] = "120"
	env["TEST_FIXTURES_JANITOR_INTERVAL_SECONDS"] = "30"
	cfg = mustLoad(t, env)
	if !cfg.TestFixtures.Enabled || cfg.TestFixtures.TTLMinutes != 120 || cfg.TestFixtures.JanitorInterval != 30*time.Second {
		t.Errorf("TestFixtures override = %+v", cfg.TestFixtures)
	}
	if err := cfg.ValidateForServe(); err != nil {
		t.Errorf("development fixtures enabled rejected: %v", err)
	}

	// Ranges: TTL 5..1440 inclusive, janitor 5..86400 inclusive.
	for _, raw := range []string{"4", "1441", "abc", "0"} {
		bad := minimalEnv()
		bad["TEST_FIXTURES_TTL_MINUTES"] = raw
		if _, err := load(t, bad); err == nil || !strings.Contains(err.Error(), "TEST_FIXTURES_TTL_MINUTES") {
			t.Errorf("TEST_FIXTURES_TTL_MINUTES=%s error = %v, want range/parse error", raw, err)
		}
	}
	for _, raw := range []string{"5", "1440"} {
		ok := minimalEnv()
		ok["TEST_FIXTURES_TTL_MINUTES"] = raw
		if _, err := load(t, ok); err != nil {
			t.Errorf("TEST_FIXTURES_TTL_MINUTES=%s rejected: %v", raw, err)
		}
	}
	for _, raw := range []string{"4", "86401", "abc"} {
		bad := minimalEnv()
		bad["TEST_FIXTURES_JANITOR_INTERVAL_SECONDS"] = raw
		if _, err := load(t, bad); err == nil || !strings.Contains(err.Error(), "TEST_FIXTURES_JANITOR_INTERVAL_SECONDS") {
			t.Errorf("TEST_FIXTURES_JANITOR_INTERVAL_SECONDS=%s error = %v, want range/parse error", raw, err)
		}
	}

	// Production fail-closed: enabled without allow flag refuses to start.
	prodEnv := func() map[string]string {
		e := minimalEnv()
		e["HIVE_ENV"] = "production"
		e["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
		e["TEST_FIXTURES_ENABLED"] = "true"
		return e
	}
	prod := mustLoad(t, prodEnv())
	if err := prod.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "TEST_FIXTURES_ALLOW_PRODUCTION") {
		t.Errorf("production fixtures enabled without allow error = %v, want TEST_FIXTURES_ALLOW_PRODUCTION error", err)
	}

	allowedEnv := prodEnv()
	allowedEnv["TEST_FIXTURES_ALLOW_PRODUCTION"] = "true"
	allowed := mustLoad(t, allowedEnv)
	if !allowed.TestFixtures.AllowProduction {
		t.Error("AllowProduction = false, want true")
	}
	if err := allowed.ValidateForServe(); err != nil {
		t.Errorf("production fixtures enabled with allow rejected: %v", err)
	}

	// Disabled in production never needs the allow flag.
	prodOff := prodEnv()
	prodOff["TEST_FIXTURES_ENABLED"] = "false"
	if err := mustLoad(t, prodOff).ValidateForServe(); err != nil {
		t.Errorf("production fixtures disabled rejected: %v", err)
	}
}

// TestLoadUCloudConfig pins the UCloud provider switches: both halves enable
// the provider, neither keeps it disabled, a half-configured pair fails load,
// and UCLOUD_API_BASE_URL is development-only.
func TestLoadUCloudConfig(t *testing.T) {
	cfg := mustLoad(t, minimalEnv())
	if cfg.UCloud.Configured() {
		t.Fatal("UCloud default should be unconfigured")
	}
	if cfg.UCloud.AccessKeyID != "" || cfg.UCloud.AccessKeySecret != "" || len(cfg.UCloud.Regions) != 0 {
		t.Fatalf("UCloud defaults = %+v", cfg.UCloud)
	}

	env := minimalEnv()
	env["UCLOUD_ACCESS_KEY_ID"] = "  fake-ak  "
	env["UCLOUD_ACCESS_KEY_SECRET"] = "fake-sk"
	env["UCLOUD_PROJECT_ID"] = "proj-1"
	env["UCLOUD_REGIONS"] = "hk, cn-bj2 , hk"
	cfg = mustLoad(t, env)
	if !cfg.UCloud.Configured() {
		t.Fatal("UCloud with both keys should be configured")
	}
	if cfg.UCloud.AccessKeyID != "fake-ak" || cfg.UCloud.AccessKeySecret != "fake-sk" || cfg.UCloud.ProjectID != "proj-1" {
		t.Errorf("UCloud values = %+v", cfg.UCloud)
	}
	if len(cfg.UCloud.Regions) != 3 || cfg.UCloud.Regions[0] != "hk" || cfg.UCloud.Regions[1] != "cn-bj2" || cfg.UCloud.Regions[2] != "hk" {
		t.Errorf("UCloud.Regions = %v (csv order preserved; dedupe happens at scan)", cfg.UCloud.Regions)
	}

	// Half-configured pairs fail loudly at load.
	for _, key := range []string{"UCLOUD_ACCESS_KEY_ID", "UCLOUD_ACCESS_KEY_SECRET"} {
		half := minimalEnv()
		half[key] = "only-one"
		if _, err := load(t, half); err == nil || !strings.Contains(err.Error(), "UCLOUD_ACCESS_KEY_ID") {
			t.Errorf("half-configured %s load error = %v, want pair error", key, err)
		}
	}
}

// TestValidateForServeUCloudEndpoint pins the fixed-endpoint gate: the test
// base URL override is accepted in development only; production refuses it so
// the UCloud endpoint stays https://api.ucloud.cn.
func TestValidateForServeUCloudEndpoint(t *testing.T) {
	env := minimalEnv()
	env["HIVE_ENV"] = "production"
	env["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	env["UCLOUD_API_BASE_URL"] = "http://127.0.0.1:15499/"
	cfg := mustLoad(t, env)
	if cfg.UCloud.Endpoint != "http://127.0.0.1:15499" {
		t.Fatalf("UCloud.Endpoint = %q, want trailing slash trimmed stub override", cfg.UCloud.Endpoint)
	}
	if err := cfg.ValidateForServe(); err == nil || !strings.Contains(err.Error(), "UCLOUD_API_BASE_URL") {
		t.Fatalf("production ValidateForServe error = %v, want UCLOUD_API_BASE_URL error", err)
	}

	devEnv := minimalEnv()
	devEnv["HIVE_ENV"] = "development"
	devEnv["UCLOUD_API_BASE_URL"] = "http://127.0.0.1:15499"
	dev := mustLoad(t, devEnv)
	if err := dev.ValidateForServe(); err != nil {
		t.Fatalf("development ValidateForServe error = %v", err)
	}
	// A production config without the override validates normally.
	prodEnv := minimalEnv()
	prodEnv["HIVE_ENV"] = "production"
	prodEnv["OIDC_SIGNING_KEY"] = "-----BEGIN PRIVATE KEY-----\nAAAA\n-----END PRIVATE KEY-----"
	if err := mustLoad(t, prodEnv).ValidateForServe(); err != nil {
		t.Fatalf("production ValidateForServe without UCloud error = %v", err)
	}
}
