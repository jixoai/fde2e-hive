// Package httpapi wires the HTTP surface. D1 only exposes health probes; the
// BFF domain endpoints are D2's deliverable.
package httpapi

import (
	"context"
	"errors"
	"log/slog"
	"net/http"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/go-chi/chi/v5/middleware"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
)

// Config describes the listener.
type Config struct {
	Addr              string
	ReadHeaderTimeout time.Duration
	Version           string
}

// Server owns the net/http server and its handler graph.
type Server struct {
	srv *http.Server
}

// New builds the router: process liveness at /healthz and dependency readiness
// at /v1/healthz (DB connectivity), matching the probe split used by the Node
// services. huma is mounted on chi now so D2 only adds operations.
func New(cfg Config, pool *pgxpool.Pool, logger *slog.Logger) *Server {
	router := chi.NewMux()
	router.Use(middleware.RequestID)
	router.Use(middleware.Recoverer)

	version := cfg.Version
	if version == "" {
		version = "dev"
	}
	humaConfig := huma.DefaultConfig("FDE2E Hive API", version)
	humaConfig.Info.Description = "FDE2E Hive control plane (Go rewrite, skeleton)."
	// Skip huma's schema-link create hook: it injects a "$schema" field into every
	// response body, but the health contracts are exactly {"ok":true|false}.
	// The OpenAPI document is still generated and served at /openapi.
	humaConfig.CreateHooks = nil
	api := humachi.New(router, humaConfig)

	huma.Register(api, huma.Operation{
		OperationID: "healthz",
		Method:      http.MethodGet,
		Path:        "/healthz",
		Summary:     "Process liveness",
		Tags:        []string{"health"},
	}, func(_ context.Context, _ *struct{}) (*healthOutput, error) {
		return &healthOutput{Status: http.StatusOK, Body: healthBody{OK: true}}, nil
	})

	huma.Register(api, huma.Operation{
		OperationID: "readyz",
		Method:      http.MethodGet,
		Path:        "/v1/healthz",
		Summary:     "Dependency readiness (database)",
		Tags:        []string{"health"},
	}, func(ctx context.Context, _ *struct{}) (*healthOutput, error) {
		pingCtx, cancel := context.WithTimeout(ctx, 2*time.Second)
		defer cancel()
		if err := db.Ping(pingCtx, pool); err != nil {
			logger.Warn("readiness probe failed", "error", err)
			return &healthOutput{Status: http.StatusServiceUnavailable, Body: healthBody{OK: false}}, nil
		}
		return &healthOutput{Status: http.StatusOK, Body: healthBody{OK: true}}, nil
	})

	return &Server{srv: &http.Server{
		Addr:              cfg.Addr,
		Handler:           router,
		ReadHeaderTimeout: cfg.ReadHeaderTimeout,
	}}
}

type healthBody struct {
	OK bool `json:"ok"`
}

// healthOutput uses huma's conventional Status/Body fields. Status must be set
// on every return path: huma writes the field value directly, so a zero value
// becomes an invalid WriteHeader(0) panic.
type healthOutput struct {
	Status int
	Body   healthBody
}

// Start blocks until the server stops. A clean Shutdown is reported as nil.
func (s *Server) Start() error {
	if err := s.srv.ListenAndServe(); err != nil && !errors.Is(err, http.ErrServerClosed) {
		return err
	}
	return nil
}

// Shutdown gracefully stops the server.
func (s *Server) Shutdown(ctx context.Context) error {
	return s.srv.Shutdown(ctx)
}
