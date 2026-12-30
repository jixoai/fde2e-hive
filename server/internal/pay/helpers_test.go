package pay

import (
	"context"
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"fmt"
	"net/url"
	"strings"
	"testing"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"

	migrations "github.com/jixoai/fde2e-hive/server/db/migrations"
	"github.com/jixoai/fde2e-hive/server/internal/db"
)

func dbMigrate(ctx context.Context, url string) (db.MigrateResult, error) {
	return db.Migrate(ctx, url)
}

func runGoose(ctx context.Context, url string, up bool) error {
	return runGooseTarget(ctx, url, up, 0)
}

// runGooseTarget applies up (all) or rolls back through a target version.
// version=0 with up=false keeps goose's "one migration" behavior for callers
// that do not pin a version; tests spanning later migrations pin exact targets
// so appending a migration from another change never shifts their rollback.
func runGooseTarget(ctx context.Context, url string, up bool, version int64) error {
	sqlDB, err := sql.Open("pgx", url)
	if err != nil {
		return fmt.Errorf("open: %w", err)
	}
	defer sqlDB.Close()
	provider, err := goose.NewProvider(goose.DialectPostgres, sqlDB, migrations.FS,
		goose.WithTableName(db.VersionTable), goose.WithAllowOutofOrder(true), goose.WithVerbose(false))
	if err != nil {
		return fmt.Errorf("provider: %w", err)
	}
	if up {
		_, err = provider.Up(ctx)
	} else if version > 0 {
		_, err = provider.DownTo(ctx, version)
	} else {
		_, err = provider.Down(ctx)
	}
	if err != nil {
		return fmt.Errorf("goose apply: %w", err)
	}
	return nil
}

func openTestPool(ctx context.Context, databaseURL, appName string) (*pgxpool.Pool, error) {
	return db.Open(ctx, db.Options{URL: databaseURL, MaxConns: 8, ApplicationName: appName})
}

// isolatedMigrationDatabase creates a throwaway database derived from baseURL
// and drops it on cleanup. Tests that roll migrations down must never run
// against a database shared with concurrently executing packages.
func isolatedMigrationDatabase(t *testing.T, ctx context.Context, baseURL string) string {
	t.Helper()
	parsed, err := url.Parse(baseURL)
	if err != nil {
		t.Fatalf("parse TEST_DATABASE_URL: %v", err)
	}
	admin := *parsed
	admin.Path = "/postgres"
	adminConn, err := pgx.Connect(ctx, admin.String())
	if err != nil {
		t.Skipf("migration isolation skipped: cannot connect to %s (%v)", admin.String(), err)
	}
	buf := make([]byte, 6)
	if _, err := rand.Read(buf); err != nil {
		t.Fatal(err)
	}
	name := "hive_pay_mig_" + hex.EncodeToString(buf)
	if _, err := adminConn.Exec(ctx, `CREATE DATABASE `+pgx.Identifier{name}.Sanitize()); err != nil {
		_ = adminConn.Close(ctx)
		t.Fatalf("create isolated database: %v", err)
	}
	t.Cleanup(func() {
		cleanupCtx := context.Background()
		conn, err := pgx.Connect(cleanupCtx, admin.String())
		if err != nil {
			t.Errorf("connect admin for cleanup: %v", err)
			return
		}
		defer conn.Close(cleanupCtx)
		// Wait for pooled connections to close before dropping.
		_, err = conn.Exec(cleanupCtx, `SELECT pg_terminate_backend(pid) FROM pg_stat_activity WHERE datname = $1 AND pid <> pg_backend_pid()`, name)
		if err == nil {
			_, err = conn.Exec(cleanupCtx, `DROP DATABASE IF EXISTS `+pgx.Identifier{name}.Sanitize())
		}
		if err != nil && !strings.Contains(err.Error(), "does not exist") {
			t.Errorf("drop isolated database %s: %v", name, err)
		}
	})
	isolated := *parsed
	isolated.Path = "/" + name
	return isolated.String()
}
