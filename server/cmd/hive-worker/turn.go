package main

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net"
	"os"
	"os/signal"
	"strings"
	"syscall"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"
	pionlogging "github.com/pion/logging"
	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/edge/webrtc"
	hivelog "github.com/jixoai/fde2e-hive/server/internal/logging"
)

type turnOptions struct {
	ListenIP           string
	Port               int
	Realm              string
	Secret             string
	StaticUsername     string
	StaticPassword     string
	ExternalIP         string
	RelayMinPort       int
	RelayMaxPort       int
	DisableTCP         bool
	AllowPrivatePeers  bool
	AllowLoopbackPeers bool
	AllowedPeers       []string
	DeniedPeers        []string
	LogLevel           string

	// Persisted-credential auth (turn_credentials). Empty DatabaseURL keeps the
	// stateless coturn REST handler for local development only.
	DatabaseURL        string
	AuthPositiveTTL    time.Duration
	AuthNegativeTTL    time.Duration
	RevocationInterval time.Duration
	AllocationQuota    int
}

func defaultTurnOptions() turnOptions {
	return turnOptions{
		ListenIP:           envString("TURN_LISTEN_IP", webrtc.DefaultListenIP),
		Port:               envInt("TURN_PORT", webrtc.DefaultTURNPort),
		Realm:              envString("TURN_REALM", webrtc.DefaultTURNRealm),
		Secret:             envString("TURN_SECRET", ""),
		StaticUsername:     envString("TURN_STATIC_USERNAME", ""),
		StaticPassword:     os.Getenv("TURN_STATIC_PASSWORD"),
		ExternalIP:         envString("TURN_EXTERNAL_IP", ""),
		RelayMinPort:       envInt("TURN_RELAY_MIN_PORT", webrtc.DefaultRelayMinPort),
		RelayMaxPort:       envInt("TURN_RELAY_MAX_PORT", webrtc.DefaultRelayMaxPort),
		DisableTCP:         envBool("TURN_DISABLE_TCP", false),
		AllowPrivatePeers:  envBool("TURN_ALLOW_PRIVATE_PEERS", false),
		AllowLoopbackPeers: envBool("TURN_ALLOW_LOOPBACK_PEERS", false),
		AllowedPeers:       envList("TURN_ALLOWED_PEERS"),
		DeniedPeers:        envList("TURN_DENIED_PEERS"),
		LogLevel:           envString("LOG_LEVEL", "warn"),

		DatabaseURL: envString("DATABASE_URL", ""),
		AuthPositiveTTL: envMilliseconds(
			"TURN_AUTH_POSITIVE_TTL_MS", webrtc.DefaultAuthPositiveTTL),
		AuthNegativeTTL: envMilliseconds(
			"TURN_AUTH_NEGATIVE_TTL_MS", webrtc.DefaultAuthNegativeTTL),
		RevocationInterval: envMilliseconds(
			"TURN_REVOCATION_INTERVAL_MS", webrtc.DefaultRevocationInterval),
		AllocationQuota: envInt("TURN_USER_QUOTA", 12),
	}
}

type turnConfigFile struct {
	ListenIP           *string  `json:"listenIp"`
	Port               *int     `json:"port"`
	Realm              *string  `json:"realm"`
	Secret             *string  `json:"secret"`
	StaticUsername     *string  `json:"staticUsername"`
	StaticPassword     *string  `json:"staticPassword"`
	ExternalIP         *string  `json:"externalIp"`
	RelayMinPort       *int     `json:"relayMinPort"`
	RelayMaxPort       *int     `json:"relayMaxPort"`
	DisableTCP         *bool    `json:"disableTcp"`
	AllowPrivatePeers  *bool    `json:"allowPrivatePeers"`
	AllowLoopbackPeers *bool    `json:"allowLoopbackPeers"`
	AllowedPeers       []string `json:"allowedPeers"`
	DeniedPeers        []string `json:"deniedPeers"`
	LogLevel           *string  `json:"logLevel"`

	DatabaseURL        *string       `json:"databaseUrl"`
	AuthPositiveTTL    *durationJSON `json:"authPositiveTtl"`
	AuthNegativeTTL    *durationJSON `json:"authNegativeTtl"`
	RevocationInterval *durationJSON `json:"revocationInterval"`
	AllocationQuota    *int          `json:"allocationQuota"`
}

func newTurnCmd() *cobra.Command {
	opts := defaultTurnOptions()
	var configPath string
	cmd := &cobra.Command{
		Use:   "turn",
		Short: "Start the embedded TURN/STUN server (pion/turn)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			if configPath != "" {
				if err := loadJSONConfig(configPath, func(file *turnConfigFile) error {
					apply := func(name string, set func()) {
						if !cmd.Flags().Changed(name) {
							set()
						}
					}
					apply("listen-ip", func() {
						if file.ListenIP != nil {
							opts.ListenIP = *file.ListenIP
						}
					})
					apply("port", func() {
						if file.Port != nil {
							opts.Port = *file.Port
						}
					})
					apply("realm", func() {
						if file.Realm != nil {
							opts.Realm = *file.Realm
						}
					})
					apply("secret", func() {
						if file.Secret != nil {
							opts.Secret = *file.Secret
						}
					})
					apply("static-username", func() {
						if file.StaticUsername != nil {
							opts.StaticUsername = *file.StaticUsername
						}
					})
					apply("static-password", func() {
						if file.StaticPassword != nil {
							opts.StaticPassword = *file.StaticPassword
						}
					})
					apply("external-ip", func() {
						if file.ExternalIP != nil {
							opts.ExternalIP = *file.ExternalIP
						}
					})
					apply("relay-min-port", func() {
						if file.RelayMinPort != nil {
							opts.RelayMinPort = *file.RelayMinPort
						}
					})
					apply("relay-max-port", func() {
						if file.RelayMaxPort != nil {
							opts.RelayMaxPort = *file.RelayMaxPort
						}
					})
					apply("disable-tcp", func() {
						if file.DisableTCP != nil {
							opts.DisableTCP = *file.DisableTCP
						}
					})
					apply("allow-private-peers", func() {
						if file.AllowPrivatePeers != nil {
							opts.AllowPrivatePeers = *file.AllowPrivatePeers
						}
					})
					apply("allow-loopback-peers", func() {
						if file.AllowLoopbackPeers != nil {
							opts.AllowLoopbackPeers = *file.AllowLoopbackPeers
						}
					})
					apply("allowed-peers", func() {
						if file.AllowedPeers != nil {
							opts.AllowedPeers = file.AllowedPeers
						}
					})
					apply("denied-peers", func() {
						if file.DeniedPeers != nil {
							opts.DeniedPeers = file.DeniedPeers
						}
					})
					apply("log-level", func() {
						if file.LogLevel != nil {
							opts.LogLevel = *file.LogLevel
						}
					})
					apply("database-url", func() {
						if file.DatabaseURL != nil {
							opts.DatabaseURL = *file.DatabaseURL
						}
					})
					apply("auth-positive-ttl", func() {
						if file.AuthPositiveTTL != nil {
							opts.AuthPositiveTTL = file.AuthPositiveTTL.Duration
						}
					})
					apply("auth-negative-ttl", func() {
						if file.AuthNegativeTTL != nil {
							opts.AuthNegativeTTL = file.AuthNegativeTTL.Duration
						}
					})
					apply("revocation-interval", func() {
						if file.RevocationInterval != nil {
							opts.RevocationInterval = file.RevocationInterval.Duration
						}
					})
					apply("allocation-quota", func() {
						if file.AllocationQuota != nil {
							opts.AllocationQuota = *file.AllocationQuota
						}
					})
					return nil
				}); err != nil {
					return err
				}
			}
			return serveTurn(cmd.Context(), opts)
		},
	}
	flags := cmd.Flags()
	flags.StringVar(&configPath, "config", "", "optional JSON config file")
	flags.StringVar(&opts.ListenIP, "listen-ip", opts.ListenIP, "listener bind IP (TURN_LISTEN_IP)")
	flags.IntVar(&opts.Port, "port", opts.Port, "TURN port (TURN_PORT)")
	flags.StringVar(&opts.Realm, "realm", opts.Realm, "TURN realm (TURN_REALM)")
	flags.StringVar(&opts.Secret, "secret", opts.Secret, "coturn static-auth-secret (TURN_SECRET)")
	flags.StringVar(&opts.StaticUsername, "static-username", opts.StaticUsername, "optional long-term static username")
	flags.StringVar(&opts.StaticPassword, "static-password", opts.StaticPassword, "optional long-term static password")
	flags.StringVar(&opts.ExternalIP, "external-ip", opts.ExternalIP, "relay address returned to clients (TURN_EXTERNAL_IP)")
	flags.IntVar(&opts.RelayMinPort, "relay-min-port", opts.RelayMinPort, "relay UDP port range start")
	flags.IntVar(&opts.RelayMaxPort, "relay-max-port", opts.RelayMaxPort, "relay UDP port range end")
	flags.BoolVar(&opts.DisableTCP, "disable-tcp", opts.DisableTCP, "disable the TURN TCP listener")
	flags.BoolVar(&opts.AllowPrivatePeers, "allow-private-peers", opts.AllowPrivatePeers, "allow relaying to RFC1918/ULA peers")
	flags.BoolVar(&opts.AllowLoopbackPeers, "allow-loopback-peers", opts.AllowLoopbackPeers, "allow relaying to loopback peers")
	flags.StringSliceVar(&opts.AllowedPeers, "allowed-peers", opts.AllowedPeers, "peer CIDRs always allowed (comma separated)")
	flags.StringSliceVar(&opts.DeniedPeers, "denied-peers", opts.DeniedPeers, "peer CIDRs always denied (comma separated)")
	flags.StringVar(&opts.LogLevel, "log-level", opts.LogLevel, "pion log level: debug|info|warn|error|disabled")
	flags.StringVar(&opts.DatabaseURL, "database-url", opts.DatabaseURL, "PostgreSQL URL for persisted TURN credentials (DATABASE_URL)")
	flags.DurationVar(&opts.AuthPositiveTTL, "auth-positive-ttl", opts.AuthPositiveTTL, "positive auth cache lifetime (TURN_AUTH_POSITIVE_TTL_MS)")
	flags.DurationVar(&opts.AuthNegativeTTL, "auth-negative-ttl", opts.AuthNegativeTTL, "negative auth cache lifetime (TURN_AUTH_NEGATIVE_TTL_MS)")
	flags.DurationVar(&opts.RevocationInterval, "revocation-interval", opts.RevocationInterval, "credential/account reconciler interval (TURN_REVOCATION_INTERVAL_MS)")
	flags.IntVar(&opts.AllocationQuota, "allocation-quota", opts.AllocationQuota, "per-account concurrent allocation cap (TURN_USER_QUOTA)")
	return cmd
}

func serveTurn(parent context.Context, opts turnOptions) error {
	if opts.Secret == "" && (opts.StaticUsername == "" || opts.StaticPassword == "") {
		return errors.New("TURN_SECRET or TURN_STATIC_USERNAME/TURN_STATIC_PASSWORD is required")
	}
	if opts.Secret != "" && len(opts.Secret) < 16 {
		return errors.New("TURN_SECRET must be at least 16 characters (coturn --static-auth-secret)")
	}
	if opts.Port < 0 || opts.Port > 65_535 {
		return fmt.Errorf("TURN port out of range: %d", opts.Port)
	}
	if opts.RelayMinPort < 1 || opts.RelayMaxPort > 65_535 || opts.RelayMinPort > opts.RelayMaxPort {
		return fmt.Errorf("invalid relay port range %d-%d", opts.RelayMinPort, opts.RelayMaxPort)
	}
	allowed, err := webrtc.ParsePrefixes(opts.AllowedPeers)
	if err != nil {
		return err
	}
	denied, err := webrtc.ParsePrefixes(opts.DeniedPeers)
	if err != nil {
		return err
	}
	var relayIP net.IP
	if opts.ExternalIP != "" {
		relayIP = net.ParseIP(opts.ExternalIP)
		if relayIP == nil {
			return fmt.Errorf("TURN_EXTERNAL_IP is not a valid IP: %q", opts.ExternalIP)
		}
	}
	logLevel, err := parsePionLogLevel(opts.LogLevel)
	if err != nil {
		return err
	}

	logger := hivelog.New(slog.LevelInfo, serviceName+"-turn")
	ctx, stop := signal.NotifyContext(parent, syscall.SIGINT, syscall.SIGTERM)
	defer stop()

	var authResolver webrtc.TurnAuthResolver
	var authPool *pgxpool.Pool
	if strings.TrimSpace(opts.DatabaseURL) != "" {
		authPool, err = db.Open(ctx, db.Options{
			URL:             opts.DatabaseURL,
			MaxConns:        4,
			ConnectTimeout:  5 * time.Second,
			ApplicationName: serviceName + "-turn-auth",
		})
		if err != nil {
			return fmt.Errorf("TURN auth database: %w", err)
		}
		defer authPool.Close()
		authResolver = webrtc.NewPgTurnAuthStore(authPool)
	} else {
		logger.Warn("TURN auth database is not configured; stateless REST credentials are enabled (development only)")
	}

	server, err := webrtc.NewTURNServer(webrtc.TURNConfig{
		Realm:          opts.Realm,
		Secret:         opts.Secret,
		StaticUsername: opts.StaticUsername,
		StaticPassword: opts.StaticPassword,
		ListenIP:       opts.ListenIP,
		Port:           opts.Port,
		DisableTCP:     opts.DisableTCP,
		RelayIP:        relayIP,
		RelayMinPort:   uint16(opts.RelayMinPort),
		RelayMaxPort:   uint16(opts.RelayMaxPort),
		Peer: webrtc.PeerPolicy{
			AllowPrivate:  opts.AllowPrivatePeers,
			AllowLoopback: opts.AllowLoopbackPeers,
			Allowed:       allowed,
			Denied:        denied,
		},
		AuthResolver:       authResolver,
		AuthPositiveTTL:    opts.AuthPositiveTTL,
		AuthNegativeTTL:    opts.AuthNegativeTTL,
		RevocationInterval: opts.RevocationInterval,
		AllocationQuota:    opts.AllocationQuota,
		Logger:             logger,
		LogWriter:          os.Stderr,
		LogLevel:           logLevel,
		LogLevelSet:        true,
	})
	if err != nil {
		return err
	}
	if authResolver != nil {
		server.StartRevocationWatcher(ctx)
	}
	udpAddr, tcpAddr := server.StartupSummary()
	logger.Info("TURN server starting",
		"udp", udpAddr,
		"tcp", tcpAddr,
		"realm", opts.Realm,
		"relay_ip", opts.ExternalIP,
		"relay_ports", fmt.Sprintf("%d-%d", opts.RelayMinPort, opts.RelayMaxPort),
		"allow_private_peers", opts.AllowPrivatePeers,
		"allow_loopback_peers", opts.AllowLoopbackPeers,
		"auth_db", authResolver != nil,
		"allocation_quota", opts.AllocationQuota,
		"revocation_interval", opts.RevocationInterval,
	)

	<-ctx.Done()
	logger.Info("shutdown signal received")
	return server.Close()
}

func parsePionLogLevel(raw string) (pionlogging.LogLevel, error) {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "disabled", "off", "none":
		return pionlogging.LogLevelDisabled, nil
	case "error":
		return pionlogging.LogLevelError, nil
	case "warn", "warning", "":
		return pionlogging.LogLevelWarn, nil
	case "info":
		return pionlogging.LogLevelInfo, nil
	case "debug":
		return pionlogging.LogLevelDebug, nil
	case "trace":
		return pionlogging.LogLevelTrace, nil
	default:
		return pionlogging.LogLevelWarn, fmt.Errorf("log level must be debug|info|warn|error|disabled, got %q", raw)
	}
}
