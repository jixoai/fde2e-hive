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
