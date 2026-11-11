package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"net/http"
	"net/url"
	"os/signal"
	"strconv"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/edge/site"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
	hivelog "github.com/jixoai/fde2e-hive/server/internal/logging"
)

type siteOptions struct {
	Addr                  string
	DatabaseURL           string
	ChannelTarget         string
	CacheTTL              time.Duration
	UpstreamTimeout       time.Duration
	AllowPrivateUpstreams bool
	ShutdownTimeout       time.Duration
	LogLevel              slog.Level
}

func defaultSiteOptions() siteOptions {
	return siteOptions{
		Addr:                  net.JoinHostPort(envString("HOST", "127.0.0.1"), strconv.Itoa(envInt("PORT", 15440))),
		DatabaseURL:           envString("DATABASE_URL", ""),
		ChannelTarget:         envString("SITE_CHANNEL_TARGET", "http://127.0.0.1:18080"),
		CacheTTL:              envMilliseconds("SITE_ROUTES_CACHE_TTL_MS", time.Second),
		UpstreamTimeout:       envMilliseconds("UPSTREAM_TIMEOUT_MS", 30*time.Second),
		AllowPrivateUpstreams: envBool("SITE_ALLOW_PRIVATE_UPSTREAMS", false),
		ShutdownTimeout:       envDuration("HTTP_SHUTDOWN_TIMEOUT", 10*time.Second),
		LogLevel:              parseLogLevel(envString("LOG_LEVEL", "info")),
	}
}

// siteConfigFile mirrors siteOptions; pointers distinguish "absent" from the
// zero value so flags keep their precedence.
type siteConfigFile struct {
	Addr                  *string       `json:"addr"`
	DatabaseURL           *string       `json:"databaseUrl"`
	ChannelTarget         *string       `json:"channelTarget"`
	CacheTTL              *durationJSON `json:"cacheTtl"`
	UpstreamTimeout       *durationJSON `json:"upstreamTimeout"`
	AllowPrivateUpstreams *bool         `json:"allowPrivateUpstreams"`
	ShutdownTimeout       *durationJSON `json:"shutdownTimeout"`
	LogLevel              *string       `json:"logLevel"`
}

func newSiteCmd() *cobra.Command {
	opts := defaultSiteOptions()
	var configPath string
	cmd := &cobra.Command{
		Use:   "site",
		Short: "Start the tenant site reverse proxy (Host -> domains -> upstream)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if configPath != "" {
				if err := loadJSONConfig(configPath, func(file *siteConfigFile) error {
					if file.Addr != nil && !cmd.Flags().Changed("addr") {
						opts.Addr = *file.Addr
					}
					if file.DatabaseURL != nil && !cmd.Flags().Changed("database-url") {
						opts.DatabaseURL = *file.DatabaseURL
					}
					if file.ChannelTarget != nil && !cmd.Flags().Changed("channel-target") {
						opts.ChannelTarget = *file.ChannelTarget
					}
					if file.CacheTTL != nil && !cmd.Flags().Changed("cache-ttl") {
						opts.CacheTTL = file.CacheTTL.Duration
					}
					if file.UpstreamTimeout != nil && !cmd.Flags().Changed("upstream-timeout") {
						opts.UpstreamTimeout = file.UpstreamTimeout.Duration
					}
					if file.AllowPrivateUpstreams != nil && !cmd.Flags().Changed("allow-private-upstreams") {
						opts.AllowPrivateUpstreams = *file.AllowPrivateUpstreams
					}
					if file.ShutdownTimeout != nil && !cmd.Flags().Changed("shutdown-timeout") {
						opts.ShutdownTimeout = file.ShutdownTimeout.Duration
					}
					if file.LogLevel != nil && !cmd.Flags().Changed("log-level") {
						level, err := parseLogLevelStrict(*file.LogLevel)
						if err != nil {
							return err
						}
						opts.LogLevel = level
					}
					return nil
				}); err != nil {
					return err
				}
			}
			return serveSite(cmd.Context(), opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&configPath, "config", "", "optional JSON config file")
	flags.StringVar(&opts.Addr, "addr", opts.Addr, "listen address host:port (HOST/PORT)")
	flags.StringVar(&opts.DatabaseURL, "database-url", opts.DatabaseURL, "PostgreSQL URL (DATABASE_URL)")
	flags.StringVar(&opts.ChannelTarget, "channel-target", opts.ChannelTarget, "frps vhost base URL for channel domains (SITE_CHANNEL_TARGET)")
	flags.DurationVar(&opts.CacheTTL, "cache-ttl", opts.CacheTTL, "route cache TTL, 0 disables (SITE_ROUTES_CACHE_TTL_MS)")
	flags.DurationVar(&opts.UpstreamTimeout, "upstream-timeout", opts.UpstreamTimeout, "upstream dial/response-header timeout (UPSTREAM_TIMEOUT_MS)")
	flags.BoolVar(&opts.AllowPrivateUpstreams, "allow-private-upstreams", opts.AllowPrivateUpstreams, "allow user upstreams to reach private addresses (SITE_ALLOW_PRIVATE_UPSTREAMS; testing only)")
	flags.DurationVar(&opts.ShutdownTimeout, "shutdown-timeout", opts.ShutdownTimeout, "graceful shutdown budget")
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

// siteHeaderKey derives the endpoint-header AES key from AUTH_SECRET. The data
// plane cannot decrypt configured headers without it, so a missing secret is
// logged loudly; routes without encrypted headers keep working (the resolver
// fails closed only when a row actually carries headers).
func siteHeaderKey(logger *slog.Logger) []byte {
	key, err := endpointcrypto.LoadKeyFromEnv()
	if err != nil {
		logger.Warn("site gateway: endpoint header decryption key unavailable; proxy endpoints with custom headers will fail closed",
			"error", err)
		return nil
	}
	return key
}

func serveSite(parent context.Context, opts siteOptions) error {
	if opts.DatabaseURL == "" {
		return errors.New("DATABASE_URL is required for `hive-worker site`")
	}
	if opts.ChannelTarget != "" {
		target, err := url.Parse(opts.ChannelTarget)
		if err != nil || (target.Scheme != "http" && target.Scheme != "https") || target.Host == "" {
			return fmt.Errorf("SITE_CHANNEL_TARGET must be an absolute http(s) URL, got %q", opts.ChannelTarget)
		}
	}
	if opts.CacheTTL < 0 {
		return errors.New("cache TTL must be >= 0")
	}
	if opts.UpstreamTimeout <= 0 {
		return errors.New("upstream timeout must be > 0")
	}

	logger := hivelog.New(opts.LogLevel, serviceName+"-site")
	ctx, stop := signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	pool, err := db.Open(ctx, db.Options{
		URL:             opts.DatabaseURL,
		MaxConns:        4,
		ConnectTimeout:  5 * time.Second,
		ApplicationName: serviceName + "-site",
	})
	if err != nil {
		return err
	}
	defer pool.Close()

	resolver := site.NewPgResolver(sqlcgen.New(pool), opts.ChannelTarget, siteHeaderKey(logger))

	gateway, err := site.NewGateway(site.GatewayConfig{
		Resolver:              site.NewCache(resolver, opts.CacheTTL),
		UpstreamTimeout:       opts.UpstreamTimeout,
		AllowPrivateUpstreams: opts.AllowPrivateUpstreams,
		Logger:                logger,
		OnError: func(event site.ErrorEvent) {
			logger.Warn("site gateway event",
				"host", event.Host,
				"type", event.Type,
				"reason", event.Reason,
				"method", event.Method,
				"path", event.Path,
				"ip", event.IP,
			)
		},
	})
	if err != nil {
		return err
	}

	server := &http.Server{
		Addr:              opts.Addr,
		Handler:           gateway,
		ReadHeaderTimeout: 10 * time.Second,
	}
	logger.Info("site gateway starting",
		"addr", opts.Addr,
		"cache_ttl", opts.CacheTTL.String(),
		"upstream_timeout", opts.UpstreamTimeout.String(),
		"channel_target", opts.ChannelTarget,
		"allow_private_upstreams", opts.AllowPrivateUpstreams,
	)

	errCh := make(chan error, 1)
	go func() { errCh <- server.ListenAndServe() }()

	select {
	case err := <-errCh:
		if errors.Is(err, http.ErrServerClosed) {
			return nil
		}
		return err
	case <-ctx.Done():
		logger.Info("shutdown signal received")
		shutdownCtx, cancel := context.WithTimeout(context.Background(), opts.ShutdownTimeout)
		defer cancel()
		return server.Shutdown(shutdownCtx)
	}
}
