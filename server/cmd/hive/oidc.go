// OIDC provider construction for `hive serve`.
//
// The provider is enabled only when a signing key is configured. Development
// may run without one: an ephemeral key is generated (tokens do not survive a
// restart) and a clear warning is logged. Production environments refuse to
// start without a stable key — otherwise every deploy would silently
// invalidate every client's token verification cache.
package main

import (
	"context"
	"log/slog"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/audit"
	"github.com/jixoai/fde2e-hive/server/internal/config"
	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/oidc"
)

// newOIDCProvider builds the provider or returns nil when disabled.
func newOIDCProvider(cfg *config.Config, pool *pgxpool.Pool, logger *slog.Logger) (*oidc.Provider, error) {
	if !cfg.OIDC.Enabled() {
		// ValidateForServe already refuses non-development environments; this
		// branch only serves local development.
		logger.Warn("OIDC Provider disabled: no signing key configured (development only)")
		return nil, nil
	}

	keyPEM := cfg.OIDC.SigningKey
	if cfg.OIDC.SigningKeyFile != "" {
		loaded, err := oidc.LoadKeyFile(cfg.OIDC.SigningKeyFile)
		if err != nil {
			return nil, err
		}
		keyPEM = loaded
	}
	nextPEM := cfg.OIDC.SigningKeyNext
	if cfg.OIDC.SigningKeyNextFile != "" {
		loaded, err := oidc.LoadKeyFile(cfg.OIDC.SigningKeyNextFile)
		if err != nil {
			return nil, err
		}
		nextPEM = loaded
	}
	keys, err := oidc.ParsePEMKeys(keyPEM, nextPEM)
	if err != nil {
		return nil, err
	}

	cryptoKey, providerLabel, err := oidc.TokenCipherKey(cfg.OIDC.TokenKey, cfg.Auth.Secret)
	if err != nil {
		return nil, err
	}
	keyID := oidc.CryptoKeyID(cfg.OIDC.TokenKey, cfg.Auth.Secret)

	store := oidc.NewStore(pool, keys, slogLogger{logger})
	store.SetAuditSink(auditSink{})
	provider, err := oidc.NewProvider(oidc.Config{
		Issuer:      cfg.OIDC.Issuer,
		Insecure:    cfg.Env == "development",
		Keys:        keys,
		CryptoKey:   cryptoKey,
		CryptoKeyID: keyID,
		Storage:     store,
		Audit:       auditSink{},
		Runner:      txRunner{pool: pool},
		Logger:      slogLogger{logger},
	})
	if err != nil {
		return nil, err
	}
	logger.Info("OIDC provider enabled", "issuer", cfg.OIDC.Issuer, "tokenKeySource", providerLabel, "keyId", keyID)
	return provider, nil
}

// slogLogger adapts *slog.Logger to the oidc.Logger surface.
type slogLogger struct{ l *slog.Logger }

func (s slogLogger) Info(msg string, args ...any)  { s.l.Info(msg, args...) }
func (s slogLogger) Warn(msg string, args ...any)  { s.l.Warn(msg, args...) }
func (s slogLogger) Error(msg string, args ...any) { s.l.Error(msg, args...) }
func (s slogLogger) Debug(msg string, args ...any) { s.l.Debug(msg, args...) }

// auditSink adapts internal/audit to oidc.AuditSink without an import cycle
// (internal/oidc deliberately does not import internal/audit).
type auditSink struct{}

func (auditSink) Insert(ctx context.Context, q *sqlcgen.Queries, ev oidc.AuditEvent) error {
	var accountID *string
	if ev.AccountID != "" {
		id := ev.AccountID
		accountID = &id
	}
	var targetID *string
	if ev.TargetID != "" {
		id := ev.TargetID
		targetID = &id
	}
	return audit.Insert(ctx, q, audit.Event{
		AccountID:  accountID,
		ActorName:  ev.ActorName,
		EventType:  ev.EventType,
		Summary:    ev.Summary,
		Severity:   ev.Severity,
		TargetKind: ev.TargetKind,
		TargetID:   targetID,
		Meta:       ev.Meta,
	})
}

// txRunner adapts db.WithTx to oidc.TxRunner.
type txRunner struct{ pool *pgxpool.Pool }

func (t txRunner) WithTx(ctx context.Context, fn func(context.Context, *sqlcgen.Queries) error) error {
	return db.WithTx(ctx, t.pool, fn)
}
