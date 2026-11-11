package main

import (
	"log/slog"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/jixoai/fde2e-hive/server/internal/edge/tunnel"
)

func clearTunnelEnv(t *testing.T) {
	t.Helper()
	for _, key := range []string{
		"TUNNEL_PLUGIN_ADDR",
		"FRPS_PLUGIN_SECRET",
		"DATABASE_URL",
		"TUNNEL_SUBDOMAIN_HOST",
		"FRPS_SUBDOMAIN_HOST",
		"TUNNEL_MAX_ACTIVE_CHANNELS",
		"TUNNEL_DAILY_CREATE_LIMIT",
		"TUNNEL_DEFAULT_EXPIRES_DAYS",
		"LOG_LEVEL",
		"HTTP_SHUTDOWN_TIMEOUT",
	} {
		t.Setenv(key, "")
	}
}

func validTunnelOptions() tunnelOptions {
	return tunnelOptions{
		PluginAddr:         "127.0.0.1:8807",
		PluginSecret:       strings.Repeat("s", tunnel.MinPluginSecretLength),
		DatabaseURL:        "postgres://hive:hive@127.0.0.1:15432/hive_go_dev",
		SubdomainHost:      "site.fde2e.com",
		MaxActiveChannels:  tunnel.DefaultMaxActiveChannels,
		DailyCreateLimit:   tunnel.DefaultDailyCreateLimit,
		DefaultExpiresDays: tunnel.DefaultExpiresDays,
		LogLevel:           slog.LevelInfo,
		ShutdownTimeout:    10 * time.Second,
	}
}

func TestTunnelOptionsDefaults(t *testing.T) {
	clearTunnelEnv(t)
	opts := defaultTunnelOptions()
	if opts.PluginAddr != tunnel.DefaultPluginAddr {
		t.Fatalf("plugin addr = %q", opts.PluginAddr)
	}
	if opts.SubdomainHost != tunnel.DefaultSubdomainHost {
		t.Fatalf("subdomain host = %q", opts.SubdomainHost)
	}
	if opts.MaxActiveChannels != tunnel.DefaultMaxActiveChannels ||
		opts.DailyCreateLimit != tunnel.DefaultDailyCreateLimit ||
		opts.DefaultExpiresDays != tunnel.DefaultExpiresDays {
		t.Fatalf("quota defaults = %+v", opts)
	}
	if opts.PluginSecret != "" || opts.DatabaseURL != "" {
		t.Fatalf("secrets should be empty without env: %+v", opts)
	}
	if opts.ShutdownTimeout != tunnel.DefaultShutdownTimeout {
		t.Fatalf("shutdown timeout = %s", opts.ShutdownTimeout)
	}
}

func TestTunnelOptionsFromEnv(t *testing.T) {
	clearTunnelEnv(t)
	t.Setenv("TUNNEL_PLUGIN_ADDR", "0.0.0.0:9888")
	t.Setenv("FRPS_PLUGIN_SECRET", strings.Repeat("x", 40))
	t.Setenv("DATABASE_URL", "postgres://u:p@db:5432/hive")
	t.Setenv("TUNNEL_SUBDOMAIN_HOST", "tunnel.example.com")
	t.Setenv("TUNNEL_MAX_ACTIVE_CHANNELS", "7")
	t.Setenv("TUNNEL_DAILY_CREATE_LIMIT", "8")
	t.Setenv("TUNNEL_DEFAULT_EXPIRES_DAYS", "9")
	t.Setenv("LOG_LEVEL", "debug")
	t.Setenv("HTTP_SHUTDOWN_TIMEOUT", "2500")

	opts := defaultTunnelOptions()
	if opts.PluginAddr != "0.0.0.0:9888" || opts.PluginSecret != strings.Repeat("x", 40) {
		t.Fatalf("opts = %+v", opts)
	}
	if opts.SubdomainHost != "tunnel.example.com" {
		t.Fatalf("subdomain host = %q", opts.SubdomainHost)
	}
	if opts.MaxActiveChannels != 7 || opts.DailyCreateLimit != 8 || opts.DefaultExpiresDays != 9 {
		t.Fatalf("quotas = %+v", opts)
	}
	if opts.LogLevel != slog.LevelDebug {
		t.Fatalf("log level = %v", opts.LogLevel)
	}
	if opts.ShutdownTimeout != 2500*time.Millisecond {
		t.Fatalf("shutdown timeout = %s", opts.ShutdownTimeout)
	}
}

func TestFRPSSubdomainHostFallback(t *testing.T) {
	clearTunnelEnv(t)
	t.Setenv("FRPS_SUBDOMAIN_HOST", "legacy.example.com")
	if got := defaultTunnelOptions().SubdomainHost; got != "legacy.example.com" {
		t.Fatalf("fallback subdomain host = %q", got)
	}
}

func TestTunnelConfigFileStrictAndPrecedence(t *testing.T) {
	dir := t.TempDir()
	valid := filepath.Join(dir, "tunnel.json")
	body := `{
		"pluginAddr": "127.0.0.1:9000",
		"pluginSecret": "` + strings.Repeat("p", 40) + `",
		"databaseUrl": "postgres://hive:hive@127.0.0.1:15432/hive_go_dev",
		"subdomainHost": "tunnel.example.com",
		"maxActiveChannels": 7,
		"dailyCreateLimit": 8,
		"defaultExpiresDays": 9,
		"logLevel": "debug",
		"shutdownTimeout": "3s"
	}`
	if err := os.WriteFile(valid, []byte(body), 0o600); err != nil {
		t.Fatal(err)
	}

	opts := validTunnelOptions()
	if err := loadJSONConfig(valid, func(file *tunnelConfigFile) error {
		return applyTunnelFile(file, &opts, func(string) bool { return false })
	}); err != nil {
		t.Fatalf("load valid config: %v", err)
	}
	if opts.PluginAddr != "127.0.0.1:9000" || opts.MaxActiveChannels != 7 ||
		opts.DailyCreateLimit != 8 || opts.DefaultExpiresDays != 9 ||
		opts.SubdomainHost != "tunnel.example.com" || opts.LogLevel != slog.LevelDebug ||
		opts.ShutdownTimeout != 3*time.Second {
		t.Fatalf("applied config = %+v", opts)
	}

	// Explicit flags win over the file.
	opts = validTunnelOptions()
	if err := loadJSONConfig(valid, func(file *tunnelConfigFile) error {
		return applyTunnelFile(file, &opts, func(name string) bool { return name == "plugin-addr" })
	}); err != nil {
		t.Fatal(err)
	}
	if opts.PluginAddr != validTunnelOptions().PluginAddr {
		t.Fatalf("flag precedence broken: %q", opts.PluginAddr)
	}

	unknown := filepath.Join(dir, "unknown.json")
	if err := os.WriteFile(unknown, []byte(`{"pluginAddr":"127.0.0.1:9000","unknown":true}`), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := loadJSONConfig(unknown, func(*tunnelConfigFile) error { return nil }); err == nil {
		t.Fatal("unknown config fields must be rejected")
	}
}

func TestTunnelCmdRejectsUnknownConfigField(t *testing.T) {
	dir := t.TempDir()
	path := filepath.Join(dir, "bad.json")
	if err := os.WriteFile(path, []byte(`{"unknown":1}`), 0o600); err != nil {
		t.Fatal(err)
	}
	cmd := newTunnelCmd()
	cmd.SilenceUsage = true
	cmd.SilenceErrors = true
	cmd.SetArgs([]string{"--config", path})
	if err := cmd.Execute(); err == nil {
		t.Fatal("tunnel command accepted an unknown config field")
	}
}

func TestTunnelOptionsValidate(t *testing.T) {
	if err := validTunnelOptions().config().Validate(); err != nil {
		t.Fatalf("valid options rejected: %v", err)
	}

	cases := []struct {
		name   string
		mutate func(*tunnelOptions)
		want   string
	}{
		{"missing secret", func(o *tunnelOptions) { o.PluginSecret = "" }, "FRPS_PLUGIN_SECRET"},
		{"short secret", func(o *tunnelOptions) { o.PluginSecret = "short" }, "FRPS_PLUGIN_SECRET"},
		{"bad addr", func(o *tunnelOptions) { o.PluginAddr = "not-an-address" }, "TUNNEL_PLUGIN_ADDR"},
		{"bad database url", func(o *tunnelOptions) { o.DatabaseURL = "mysql://x/y" }, "DATABASE_URL"},
		{"bad subdomain host", func(o *tunnelOptions) { o.SubdomainHost = "https://site.fde2e.com" }, "TUNNEL_SUBDOMAIN_HOST"},
		{"active quota", func(o *tunnelOptions) { o.MaxActiveChannels = 0 }, "TUNNEL_MAX_ACTIVE_CHANNELS"},
		{"daily quota", func(o *tunnelOptions) { o.DailyCreateLimit = 101 }, "TUNNEL_DAILY_CREATE_LIMIT"},
		{"expiry days", func(o *tunnelOptions) { o.DefaultExpiresDays = 4000 }, "TUNNEL_DEFAULT_EXPIRES_DAYS"},
		{"shutdown timeout", func(o *tunnelOptions) { o.ShutdownTimeout = 0 }, "shutdown timeout"},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			opts := validTunnelOptions()
			tc.mutate(&opts)
			err := opts.config().Validate()
			if err == nil || !strings.Contains(err.Error(), tc.want) {
				t.Fatalf("Validate() = %v, want a %q error", err, tc.want)
			}
		})
	}
}

func TestTunnelCommandRegistered(t *testing.T) {
	root := newRootCmd()
	for _, command := range root.Commands() {
		if command.Name() == "tunnel" {
			return
		}
	}
	t.Fatal("hive-worker root does not register the tunnel subcommand")
}
