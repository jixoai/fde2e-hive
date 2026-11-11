package main

import (
	"context"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/edge/tunnel"
	hivelog "github.com/jixoai/fde2e-hive/server/internal/logging"
)

// tunnelOptions mirrors tunnel.Config and carries the CLI/env surface.
type tunnelOptions struct {
	PluginAddr         string
	PluginSecret       string
	DatabaseURL        string
	SubdomainHost      string
	MaxActiveChannels  int
	DailyCreateLimit   int
	DefaultExpiresDays int
	WorkConnCacheTTL   time.Duration
	LogLevel           slog.Level
	ShutdownTimeout    time.Duration
}

func defaultTunnelOptions() tunnelOptions {
	subdomainHost := envString("TUNNEL_SUBDOMAIN_HOST", "")
	if subdomainHost == "" {
		// The Hive API still documents FRPS_SUBDOMAIN_HOST; accept it as the
		// deployment-compatible fallback.
		subdomainHost = envString("FRPS_SUBDOMAIN_HOST", tunnel.DefaultSubdomainHost)
	}
	return tunnelOptions{
		PluginAddr:         envString("TUNNEL_PLUGIN_ADDR", tunnel.DefaultPluginAddr),
		PluginSecret:       strings.TrimSpace(os.Getenv("FRPS_PLUGIN_SECRET")),
		DatabaseURL:        envString("DATABASE_URL", ""),
		SubdomainHost:      subdomainHost,
		MaxActiveChannels:  envInt("TUNNEL_MAX_ACTIVE_CHANNELS", tunnel.DefaultMaxActiveChannels),
		DailyCreateLimit:   envInt("TUNNEL_DAILY_CREATE_LIMIT", tunnel.DefaultDailyCreateLimit),
		DefaultExpiresDays: envInt("TUNNEL_DEFAULT_EXPIRES_DAYS", tunnel.DefaultExpiresDays),
		WorkConnCacheTTL: envMilliseconds(
			"TUNNEL_WORKCONN_CACHE_TTL_MS", tunnel.DefaultWorkConnCacheTTL),
		LogLevel:        parseLogLevel(envString("LOG_LEVEL", "info")),
		ShutdownTimeout: envDuration("HTTP_SHUTDOWN_TIMEOUT", tunnel.DefaultShutdownTimeout),
	}
}

func (o tunnelOptions) config() tunnel.Config {
	return tunnel.Config{
		PluginAddr:         o.PluginAddr,
		PluginSecret:       strings.TrimSpace(o.PluginSecret),
		DatabaseURL:        o.DatabaseURL,
		SubdomainHost:      o.SubdomainHost,
		MaxActiveChannels:  o.MaxActiveChannels,
		DailyCreateLimit:   o.DailyCreateLimit,
		DefaultExpiresDays: o.DefaultExpiresDays,
		WorkConnCacheTTL:   o.WorkConnCacheTTL,
		LogLevel:           o.LogLevel,
		ShutdownTimeout:    o.ShutdownTimeout,
		ReadyTimeout:       tunnel.DefaultReadyTimeout,
	}
}

// tunnelConfigFile is the optional --config document. Pointers distinguish
// "absent" from zero values so environment/flag precedence stays intact;
// loadJSONConfig rejects unknown fields.
type tunnelConfigFile struct {
	PluginAddr         *string       `json:"pluginAddr"`
	PluginSecret       *string       `json:"pluginSecret"`
	DatabaseURL        *string       `json:"databaseUrl"`
	SubdomainHost      *string       `json:"subdomainHost"`
	MaxActiveChannels  *int          `json:"maxActiveChannels"`
	DailyCreateLimit   *int          `json:"dailyCreateLimit"`
	DefaultExpiresDays *int          `json:"defaultExpiresDays"`
	WorkConnCacheTTL   *durationJSON `json:"workConnCacheTtl"`
	LogLevel           *string       `json:"logLevel"`
	ShutdownTimeout    *durationJSON `json:"shutdownTimeout"`
}

func applyTunnelFile(file *tunnelConfigFile, opts *tunnelOptions, changed func(string) bool) error {
	if file.PluginAddr != nil && !changed("plugin-addr") {
		opts.PluginAddr = *file.PluginAddr
	}
	if file.PluginSecret != nil {
		// Only env/config can carry the secret; there is deliberately no
		// --plugin-secret flag (argv is world-readable on most systems).
		opts.PluginSecret = *file.PluginSecret
	}
	if file.DatabaseURL != nil && !changed("database-url") {
		opts.DatabaseURL = *file.DatabaseURL
	}
	if file.SubdomainHost != nil && !changed("subdomain-host") {
		opts.SubdomainHost = *file.SubdomainHost
	}
	if file.MaxActiveChannels != nil && !changed("max-active-channels") {
		opts.MaxActiveChannels = *file.MaxActiveChannels
	}
	if file.DailyCreateLimit != nil && !changed("daily-create-limit") {
		opts.DailyCreateLimit = *file.DailyCreateLimit
	}
	if file.DefaultExpiresDays != nil && !changed("default-expires-days") {
		opts.DefaultExpiresDays = *file.DefaultExpiresDays
	}
	if file.WorkConnCacheTTL != nil && !changed("workconn-cache-ttl") {
		opts.WorkConnCacheTTL = file.WorkConnCacheTTL.Duration
	}
	if file.LogLevel != nil && !changed("log-level") {
		level, err := parseLogLevelStrict(*file.LogLevel)
		if err != nil {
			return err
		}
		opts.LogLevel = level
	}
	if file.ShutdownTimeout != nil && !changed("shutdown-timeout") {
		opts.ShutdownTimeout = file.ShutdownTimeout.Duration
	}
	return nil
}

func newTunnelCmd() *cobra.Command {
	opts := defaultTunnelOptions()
	var configPath string
	cmd := &cobra.Command{
		Use:   "tunnel",
		Short: "Start the frps server plugin (per-tunnel Login/NewProxy auth)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if configPath != "" {
				if err := loadJSONConfig(configPath, func(file *tunnelConfigFile) error {
					return applyTunnelFile(file, &opts, cmd.Flags().Changed)
				}); err != nil {
					return err
				}
			}
			return serveTunnel(cmd.Context(), opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&configPath, "config", "", "optional JSON config file")
	flags.StringVar(&opts.PluginAddr, "plugin-addr", opts.PluginAddr, "plugin listen address host:port (TUNNEL_PLUGIN_ADDR)")
	flags.StringVar(&opts.DatabaseURL, "database-url", opts.DatabaseURL, "PostgreSQL URL (DATABASE_URL)")
	flags.StringVar(&opts.SubdomainHost, "subdomain-host", opts.SubdomainHost, "frps subdomainHost (TUNNEL_SUBDOMAIN_HOST)")
	flags.IntVar(&opts.MaxActiveChannels, "max-active-channels", opts.MaxActiveChannels, "control-plane active tunnel quota (TUNNEL_MAX_ACTIVE_CHANNELS)")
	flags.IntVar(&opts.DailyCreateLimit, "daily-create-limit", opts.DailyCreateLimit, "control-plane 24h create quota (TUNNEL_DAILY_CREATE_LIMIT)")
	flags.IntVar(&opts.DefaultExpiresDays, "default-expires-days", opts.DefaultExpiresDays, "control-plane default expiry days (TUNNEL_DEFAULT_EXPIRES_DAYS)")
	flags.DurationVar(&opts.WorkConnCacheTTL, "workconn-cache-ttl", opts.WorkConnCacheTTL, "NewWorkConn auth cache lifetime (TUNNEL_WORKCONN_CACHE_TTL_MS)")
	flags.DurationVar(&opts.ShutdownTimeout, "shutdown-timeout", opts.ShutdownTimeout, "graceful shutdown budget (HTTP_SHUTDOWN_TIMEOUT)")
	flags.String("log-level", logLevelName(opts.LogLevel), "debug|info|warn|error (LOG_LEVEL)")
	cmd.PreRunE = func(cmd *cobra.Command, _ []string) error {
		if cmd.Flags().Changed("log-level") {
			raw, _ := cmd.Flags().GetString("log-level")
			level, err := parseLogLevelStrict(raw)
			if err != nil {
				return err
			}
			opts.LogLevel = level
		}
		return nil
	}
	return cmd
}

// serveTunnel assembles the process: config validation, one PostgreSQL pool,
// the plugin HTTP server, and a signal-driven graceful shutdown.
func serveTunnel(parent context.Context, opts tunnelOptions) error {
	cfg := opts.config()
	if err := cfg.Validate(); err != nil {
		return err
	}

	logger := hivelog.New(opts.LogLevel, serviceName+"-tunnel")
	ctx, stop := signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, db.Options{
		URL:             opts.DatabaseURL,
		MaxConns:        4,
		ConnectTimeout:  5 * time.Second,
		ApplicationName: serviceName + "-tunnel",
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	server, err := tunnel.NewServer(cfg, tunnel.NewPgStore(pool), logger)
	if err != nil {
		return err
	}

	listener, err := net.Listen("tcp", cfg.PluginAddr)
	if err != nil {
		return fmt.Errorf("listen on %s: %w", cfg.PluginAddr, err)
	}
	logger.Info("frps tunnel plugin starting",
		"addr", listener.Addr().String(),
		"subdomain_host", cfg.SubdomainHost,
		"max_active_channels", cfg.MaxActiveChannels,
		"daily_create_limit", cfg.DailyCreateLimit,
		"default_expires_days", cfg.DefaultExpiresDays,
		"workconn_cache_ttl", cfg.WorkConnCacheTTL,
	)
	if err := server.Serve(ctx, listener); err != nil {
		return err
	}
	logger.Info("frps tunnel plugin stopped")
	return nil
}
