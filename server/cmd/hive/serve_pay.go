package main

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"os/signal"
	"syscall"
	"time"

	"github.com/spf13/cobra"

	"github.com/jixoai/fde2e-hive/server/internal/config"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/logging"
	"github.com/jixoai/fde2e-hive/server/internal/pay"
	"github.com/jixoai/fde2e-hive/server/internal/paygateway"
)

// newServePayCmd builds `hive serve pay`: the independent PAY protocol
// gateway process (pay.fde2e.com). It validates only AUTH_SECRET + DATABASE_URL
// + the Pay section (ValidateForServePay), starts the single-instance pay
// scheduler and serves the isolated paygateway router on HIVE_PAY_PORT.
func newServePayCmd() *cobra.Command {
	return &cobra.Command{
		Use:   "pay",
		Short: "Start the independent PAY gateway (pay.fde2e.com protocol surface)",
		Long: "Start the independent PAY protocol gateway process.\n" +
			"Validates only AUTH_SECRET, DATABASE_URL and the HIVE_PAY_* section;\n" +
			"serves native API v1, EasyPay V1/V2, the public checkout page and\n" +
			"health probes. It never registers the Hive control plane or /admin.",
		RunE: func(cmd *cobra.Command, _ []string) error {
			cfg, err := config.Load()
			if err != nil {
				return err
			}
			if err := cfg.ValidateForServePay(); err != nil {
				return err
			}
			logger := logging.New(cfg.LogLevel, "hive-pay").
				With("env", cfg.Env, "version", version)

			ctx, stop := signal.NotifyContext(cmd.Context(), syscall.SIGINT, syscall.SIGTERM)
			defer stop()

			pool, err := db.Open(ctx, db.Options{
				URL:             cfg.DatabaseURL,
				MaxConns:        int32(cfg.DB.PoolMax),
				ConnectTimeout:  cfg.DB.ConnectTimeout,
				ApplicationName: "hive-pay",
			})
			if err != nil {
				return err
			}
			defer pool.Close()

			store, err := pay.NewStore(pool, cfg.Auth.Secret)
			if err != nil {
				return err
			}
			store.AllowLocalhostCallbacks = cfg.Env == "development"

			handler, err := paygateway.New(paygateway.Config{
				PublicURL:               cfg.Pay.PublicURL,
				AllowLocalhostCallbacks: cfg.Env == "development",
				TrustProxy:              cfg.TrustProxy,
			}, store, logger)
			if err != nil {
				return err
			}

			// Single-instance scheduler loop (lease-backed); a failed tick is
			// logged and never stops the gateway.
			scheduler := pay.NewScheduler(store)
			scheduler.Logf = func(format string, args ...any) {
				logger.Warn(fmt.Sprintf(format, args...))
			}
			schedulerDone := make(chan struct{})
			go func() {
				defer close(schedulerDone)
				scheduler.Start(ctx)
			}()

			srv := &http.Server{
				Addr:              cfg.PayAddress(),
				Handler:           handler,
				ReadHeaderTimeout: cfg.HTTP.ReadHeaderTimeout,
			}

			logger.Info("pay gateway starting", "addr", cfg.PayAddress(), "public_url", cfg.Pay.PublicURL)
			errCh := make(chan error, 1)
			go func() { errCh <- srv.ListenAndServe() }()

			select {
			case serveErr := <-errCh:
				if serveErr != nil && !errors.Is(serveErr, http.ErrServerClosed) {
					return serveErr
				}
				return nil
			case <-ctx.Done():
				logger.Info("pay gateway shutdown signal received")
				shutdownCtx, cancel := context.WithTimeout(context.Background(), cfg.HTTP.ShutdownTimeout)
				defer cancel()
				if shutdownErr := srv.Shutdown(shutdownCtx); shutdownErr != nil {
					logger.Warn("pay gateway shutdown failed", "error", shutdownErr)
				}
				// The scheduler releases its lease on ctx.Done; wait briefly so
				// shutdown is orderly.
				select {
				case <-schedulerDone:
				case <-time.After(5 * time.Second):
				}
				return nil
			}
		},
	}
}

// serveCommandWithPay attaches the `pay` subcommand to the existing serve
// command without modifying newServeCmd (keeps the main API command intact).
func serveCommandWithPay() *cobra.Command {
	serve := newServeCmd()
	serve.AddCommand(newServePayCmd())
	return serve
}
