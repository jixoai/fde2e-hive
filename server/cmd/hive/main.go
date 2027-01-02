// Command hive is the single entry point for the FDE2E Hive Go server:
//
//	hive serve            start the HTTP API (D1: health probes only)
//	hive migrate          apply embedded schema migrations
//	hive bootstrap-admin  create (or promote) the first administrator
//	hive admin set-password  create, promote or reset the administrator (idempotent)
//	hive healthcheck      probe /healthz (distroless-safe container healthcheck)
//	hive version          print build information
package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/signal"
	"runtime"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/server/internal/bootstrap"
	"github.com/jixoai/fde2e-hive/server/internal/cloud"
	"github.com/jixoai/fde2e-hive/server/internal/config"
	"github.com/jixoai/fde2e-hive/server/internal/contact"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/httpapi"
	"github.com/jixoai/fde2e-hive/server/internal/logging"
	"github.com/jixoai/fde2e-hive/server/internal/magpie"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
	"github.com/jixoai/fde2e-hive/server/internal/systemmail"
	"github.com/jixoai/fde2e-hive/server/internal/testfixture"
	"github.com/jixoai/fde2e-hive/server/internal/webmail"
)

// Set with -ldflags "-X main.version=... -X main.commit=... -X main.buildTime=...".
var (
	version   = "dev"
	commit    = "none"
	buildTime = "unknown"
)

const serviceName = "hive"

func main() {
	os.Exit(run(os.Args[1:]))
}

func run(args []string) int {
	root := newRootCmd()
	root.SetArgs(args)
	if err := root.Execute(); err != nil {
		fmt.Fprintf(os.Stderr, "hive: %v\n", err)
		return 1
	}
	return 0
}

func newRootCmd() *cobra.Command {
	root := &cobra.Command{
		Use:           "hive",
		Short:         "FDE2E Hive control-plane server",
		Long:          "FDE2E Hive control-plane server (Go rewrite). D1 provides the platform skeleton: config, database, migrations and admin bootstrap.",
		SilenceUsage:  true,
		SilenceErrors: true,
	}
	root.AddCommand(
		serveCommandWithPay(),
		newMigrateCmd(),
		newBootstrapAdminCmd(),
		newAdminCmd(),
		newSpecCmd(),
		newVersionCmd(),
		newHealthcheckCmd(),
	)
	return root
}

// newHealthcheckCmd probes a health endpoint. Distroless images have no curl,
// so Compose healthchecks call the binary itself.
func newHealthcheckCmd() *cobra.Command {
	var (
		url     string
		timeout time.Duration
	)
	cmd := &cobra.Command{
		Use:   "healthcheck",
		Short: "Probe an HTTP health endpoint (container healthcheck)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			ctx, cancel := context.WithTimeout(cmd.Context(), timeout)
			defer cancel()
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
			if err != nil {
				return err
			}
			resp, err := http.DefaultClient.Do(req)
			if err != nil {
				return err
			}
			defer resp.Body.Close()
			if resp.StatusCode < http.StatusOK || resp.StatusCode >= http.StatusMultipleChoices {
				return fmt.Errorf("health endpoint returned %d", resp.StatusCode)
			}
			return nil
		},
	}
	cmd.Flags().StringVar(&url, "url", "http://127.0.0.1:8804/healthz", "health endpoint to probe")
	cmd.Flags().DurationVar(&timeout, "timeout", 3*time.Second, "probe timeout")
	return cmd
}

func newServeCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "serve",
		Short: "Start the HTTP API (health probes only in D1)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if err := cfg.ValidateForServe(); err != nil {
				return err
			}
			logger := logging.New(cfg.LogLevel, serviceName).
				With("env", cfg.Env, "version", version)

			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			pool, err := db.Open(ctx, db.Options{
				URL:             cfg.DatabaseURL,
				MaxConns:        int32(cfg.DB.PoolMax),
				ConnectTimeout:  cfg.DB.ConnectTimeout,
				ApplicationName: serviceName,
			})
			if err != nil {
				return err
			}
			defer pool.Close()

			mailSvc := mail.New(pool, mail.Config{
				Enabled:           cfg.Mail.Enabled,
				EngineURL:         cfg.Mail.EngineURL,
				AdminUser:         cfg.Mail.AdminUser,
				AdminPassword:     cfg.Mail.AdminPassword,
				Domain:            cfg.Mail.Domain,
				Domains:           cfg.Mail.Domains,
				Hostname:          cfg.Mail.Hostname,
				RelayHost:         cfg.Mail.RelayHost,
				RelayPort:         cfg.Mail.RelayPort,
				RelayUser:         cfg.Mail.RelayUser,
				RelayPassword:     cfg.Mail.RelayPassword,
				RelaySecurity:     cfg.Mail.RelaySecurity,
				AutoProvision:     cfg.Mail.AutoProvision,
				DefaultQuotaBytes: cfg.Mail.DefaultQuotaBytes,
				MaxQuotaBytes:     cfg.Mail.MaxQuotaBytes,
				DailySendLimit:    cfg.Mail.DailySendLimit,
				WebmailURL:        cfg.Mail.WebmailURL,
			}, nil, logger)
			if mailSvc.Enabled() {
				go mailSvc.Run(ctx)
			}

			// Contact hub reuses the mail control plane (mailbox provisioning)
			// and the Webmail BFF (JMAP send/list/get); it never talks to
			// Stalwart directly. A disabled mail service turns the hub off.
			webmailSvc := webmail.New(pool, mailSvc, logger)
			contactSvc := contact.New(pool, mailSvc, webmailSvc, contact.Config{
				Enabled:         cfg.Contact.Enabled,
				Mailbox:         cfg.Contact.Mailbox,
				PollInterval:    cfg.Contact.PollInterval,
				SeedSubscribers: cfg.Contact.SeedSubscribers,
				AdminUsername:   cfg.AdminUsername,
			}, logger)
			if contactSvc.Enabled() {
				go contactSvc.Run(ctx)
			} else if cfg.Contact.Enabled {
				logger.Warn("contact hub enabled but mail service is not configured; contact APIs answer 503")
			}

			var systemMailer systemmail.Mailer
			if cfg.Mail.SystemFrom != "" && cfg.Mail.SystemSMTPAddr != "" {
				systemMailer = systemmail.NewSMTP(systemmail.Config{
					Addr:      cfg.Mail.SystemSMTPAddr,
					From:      cfg.Mail.SystemFrom,
					Username:  cfg.Mail.SystemSMTPUser,
					Password:  cfg.Mail.SystemSMTPPassword,
					Security:  cfg.Mail.SystemSMTPSecurity,
					HelloName: cfg.Mail.SystemSMTPHello,
					Timeout:   10 * time.Second,
				})
			}

			oidcProvider, oidcErr := newOIDCProvider(cfg, pool, logger)
			if oidcErr != nil {
				return oidcErr
			}

			srv := httpapi.New(httpapi.Config{
				Addr:              cfg.Address(),
				ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
				Version:           version,
				SessionTTL:        cfg.Auth.SessionTTL,
				AuthSecret:        cfg.Auth.Secret,
				AdminUsername:     cfg.AdminUsername,
				// The accounts spec allows plain http in local development only;
				// every other environment keeps the Secure attribute.
				CookieSecure:        cfg.Env != "development",
				SMSAllowLoopback:    cfg.Env == "development",
				TrustProxy:          cfg.TrustProxy,
				WebOrigins:          cfg.WebOrigins,
				ChatClientOrigins:   cfg.ChatOrigins,
				HostGatewaySuffix:   cfg.HostGatewaySuffix,
				CommBodyTimeout:     cfg.CommBodyTimeout,
				HiveOrigin:          cfg.HiveOrigin,
				CenterOrigin:        cfg.Center.Origin,
				CenterPublishDir:    cfg.Center.PublishDir,
				Mail:                mailSvc,
				Webmail:             webmailSvc,
				Contact:             contactSvc,
				MailDomain:          cfg.Mail.Domain,
				SystemMailer:        systemMailer,
				OIDC:                oidcProvider,
				Magpie:              magpie.New(cfg.Magpie.WebURL, cfg.Magpie.WebKey),
				PayPublicURL:        cfg.Pay.PublicURL,
				AliyunSTSEndpoint:   cfg.AliyunSTSEndpoint,
				WebAuthNRPID:        cfg.WebAuthN.RPID,
				WebAuthNRPOrigins:   cfg.WebAuthN.RPOrigins,
				WebAuthNDisplayName: cfg.WebAuthN.DisplayName,
				UCloud: cloud.UCloudConfig{
					AccessKeyID:     cfg.UCloud.AccessKeyID,
					AccessKeySecret: cfg.UCloud.AccessKeySecret,
					ProjectID:       cfg.UCloud.ProjectID,
					Regions:         cfg.UCloud.Regions,
					BaseURL:         cfg.UCloud.Endpoint,
				},
				TestFixtures: httpapi.TestFixturesConfig{
					Enabled:    cfg.TestFixtures.Enabled,
					TTLMinutes: cfg.TestFixtures.TTLMinutes,
				},
			}, pool, logger)

			if cfg.UCloud.Configured() {
				logger.Info("cloud resource UCloud provider configured", "regions_override", len(cfg.UCloud.Regions) > 0)
			} else {
				logger.Info("cloud resource UCloud provider not configured; /api/cloud answers configuration guidance")
			}

			// 测试夹具 TTL janitor（change feat-test-fixture-harness）：仅夹具启用
			// 且 pool 非空时启动，与邮件 reconciler 并行；到期 run 自动两阶段清理，
			// 失败留待重试，ctx 取消即停。
			if cfg.TestFixtures.Enabled {
				go testfixture.StartJanitor(ctx, pool, mailSvc, cfg.TestFixtures.JanitorInterval, testfixture.Options{
					TTLMinutes: cfg.TestFixtures.TTLMinutes,
					MailDomain: cfg.Mail.Domain,
				}, func(msg string, args ...any) {
					logger.Info(msg, args...)
				})
				if cfg.TestFixtures.AllowProduction && cfg.Env == "production" {
					logger.Warn("test fixture harness enabled in PRODUCTION (TEST_FIXTURES_ALLOW_PRODUCTION=true); use dedicated auto-cleanup runs only",
						"ttl_minutes", cfg.TestFixtures.TTLMinutes, "janitor_interval_seconds", int(cfg.TestFixtures.JanitorInterval.Seconds()))
				} else {
					logger.Info("test fixture harness enabled",
						"ttl_minutes", cfg.TestFixtures.TTLMinutes, "janitor_interval_seconds", int(cfg.TestFixtures.JanitorInterval.Seconds()))
				}
			}

			// Magpie usage cache sync: run one round immediately at startup, then
			// tick per MAGPIE_SYNC_INTERVAL_SECONDS. This is the fallback for the
			// write-path refresh; a failing service only logs a warning and never
			// affects the API. Stops with the process context.
			go func() {
				runSync := func() {
					syncCtx, cancel := context.WithTimeout(ctx, httpapi.MagpieSyncRunTimeout)
					defer cancel()
					synced, healed := srv.SyncMagpieUsage(syncCtx)
					if synced > 0 || healed > 0 {
						logger.Info("magpie usage sync completed", "synced", synced, "healed", healed)
					}
				}
				runSync()
				ticker := time.NewTicker(httpapi.MagpieSyncInterval(cfg.Magpie.SyncInterval))
				defer ticker.Stop()
				for {
					select {
					case <-ctx.Done():
						return
					case <-ticker.C:
						runSync()
					}
				}
			}()

			// Chat 充值队列 sweeper：每秒过期 5 分钟 pending、回收超过 2 分钟且有排队的
			// 最早 pending，并为排队订单分配可用金额（迁移 0056 充值状态机）。
			go srv.RunRechargeQueueSweeper(ctx)
			logger.Info("http server starting", "addr", cfg.Address())
			errCh := make(chan error, 1)
			go func() { errCh <- srv.Start() }()

			select {
			case err := <-errCh:
				return err
			case <-ctx.Done():
				logger.Info("shutdown signal received")
				shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
				defer cancel()
				return srv.Shutdown(shutdownCtx)
			}
		},
	}
}

func newMigrateCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "migrate",
		Short: "Apply embedded schema migrations (idempotent)",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			logger := logging.New(cfg.LogLevel, serviceName)

			ctx, cancel := context.WithTimeout(cmd.Context(), 2*time.Minute)
			defer cancel()

			result, err := db.Migrate(ctx, cfg.DatabaseURL)
			if err != nil {
				return err
			}
			for _, m := range result.Applied {
				fmt.Printf("applied %04d %-28s (%s)\n", m.Version, m.Path, m.Duration.Round(time.Millisecond))
			}
			if result.AlreadyCurrent() {
				fmt.Printf("no pending migrations (schema version %d, table %s)\n",
					result.Version, db.VersionTable)
			} else {
				fmt.Printf("migrations complete: %d applied (schema version %d, table %s)\n",
					len(result.Applied), result.Version, db.VersionTable)
			}
			logger.Info("migrations up to date",
				"applied", len(result.Applied), "version", result.Version, "table", db.VersionTable)
			return nil
		},
	}
}

func newBootstrapAdminCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "bootstrap-admin",
		Short: "Create or promote the first administrator (idempotent)",
		Long: "Reads ADMIN_USERNAME, ADMIN_PASSWORD and optional ADMIN_DISPLAY_NAME.\n" +
			"An existing admin is a no-op; an existing non-admin account is promoted.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			username := os.Getenv("ADMIN_USERNAME")
			password := os.Getenv("ADMIN_PASSWORD")
			displayName := os.Getenv("ADMIN_DISPLAY_NAME")
			if username == "" || password == "" {
				return errors.New("ADMIN_USERNAME and ADMIN_PASSWORD are required (ADMIN_DISPLAY_NAME optional)")
			}

			cfg, err := config.Load()
			if err != nil {
				return err
			}
			logger := logging.New(cfg.LogLevel, serviceName)

			ctx, cancel := context.WithTimeout(cmd.Context(), 60*time.Second)
			defer cancel()

			pool, err := db.Open(ctx, db.Options{
				URL:             cfg.DatabaseURL,
				MaxConns:        2,
				ConnectTimeout:  cfg.DB.ConnectTimeout,
				ApplicationName: serviceName,
			})
			if err != nil {
				return err
			}
			defer pool.Close()

			result, err := bootstrap.EnsureAdmin(ctx, pool, bootstrap.AdminInput{
				Username:    username,
				Password:    password,
				DisplayName: displayName,
			})
			if err != nil {
				return err
			}

			switch {
			case result.Created:
				fmt.Printf("[bootstrap] 已创建 admin「%s」（id %s），可直接登录管理面\n",
					result.Username, result.AccountID)
			case result.Promoted:
				fmt.Printf("[bootstrap] 幂等：账号「%s」已存在，已提升为 admin（id %s）\n",
					result.Username, result.AccountID)
			default:
				fmt.Printf("[bootstrap] 幂等跳过：admin「%s」已存在（id %s）\n",
					result.Username, result.AccountID)
			}
			logger.Info("bootstrap admin complete",
				"username", result.Username,
				"account_id", result.AccountID,
				"created", result.Created,
				"promoted", result.Promoted)
			return nil
		},
	}
}

func newVersionCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "version",
		Short: "Print build information",
		Run: func(_ *cobra.Command, _ []string) {
			fmt.Printf("hive %s (commit %s, built %s, %s)\n", version, commit, buildTime, runtime.Version())
		},
	}
}
