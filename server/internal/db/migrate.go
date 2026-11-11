package db

import (
	"context"
	"database/sql"
	"fmt"
	"path"
	"time"

	// Register the "pgx" database/sql driver for the goose migration runner.
	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/pressly/goose/v3"
	"github.com/pressly/goose/v3/lock"

	migrations "github.com/jixoai/fde2e-hive/server/db/migrations"
)

// VersionTable is the migration bookkeeping table. It is deliberately distinct
// from the Node services' schema_migrations / *_schema_migrations tables so the
// Go baseline can be applied to a database without touching legacy state while
// the Node implementation is still deployed.
const VersionTable = "hive_schema_migrations"

// migrationLockID is an advisory-lock key specific to Hive migrations
// (ASCII "hive"), avoiding collisions with other goose users in the same
// database.
const migrationLockID int64 = 0x68697665

// AppliedMigration is one migration that this run executed.
type AppliedMigration struct {
	Version  int64
	Path     string
	Duration time.Duration
}

// MigrateResult reports what a Migrate call did.
type MigrateResult struct {
	// Applied is empty when the database was already up to date.
	Applied []AppliedMigration
	// Version is the current schema version after the run.
	Version int64
}

// AlreadyCurrent reports whether this run was a no-op.
func (r MigrateResult) AlreadyCurrent() bool { return len(r.Applied) == 0 }

// Migrate applies every embedded migration that is not yet recorded in
// VersionTable. It is idempotent: a second call applies nothing and returns the
// current version. Each migration file runs in its own transaction (goose
// default); a PostgreSQL advisory lock serialises concurrent runners.
func Migrate(ctx context.Context, databaseURL string) (MigrateResult, error) {
	var result MigrateResult

	// goose works on database/sql; pgx's stdlib driver keeps a single driver
	// dependency for both the pool and migrations.
	sqlDB, err := sql.Open("pgx", databaseURL)
	if err != nil {
		return result, fmt.Errorf("open database: %w", err)
	}
	defer sqlDB.Close()
	sqlDB.SetMaxOpenConns(2)
	sqlDB.SetMaxIdleConns(2)

	if err := sqlDB.PingContext(ctx); err != nil {
		return result, fmt.Errorf("ping database: %w", err)
	}

	locker, err := lock.NewPostgresSessionLocker(lock.WithLockID(migrationLockID))
	if err != nil {
		return result, fmt.Errorf("create migration locker: %w", err)
	}

	provider, err := goose.NewProvider(
		goose.DialectPostgres,
		sqlDB,
		migrations.FS,
		goose.WithTableName(VersionTable),
		goose.WithSessionLocker(locker),
		goose.WithVerbose(false),
		// Parallel slices left 0004–0008 free while 0009/0010 already landed on
		// main. Endpoint schema claims 0004, so an existing database whose
		// version is 10 must still apply the lower-numbered migration.
		goose.WithAllowOutofOrder(true),
	)
	if err != nil {
		return result, fmt.Errorf("create migration provider: %w", err)
	}

	results, err := provider.Up(ctx)
	if err != nil {
		return result, fmt.Errorf("apply migrations: %w", err)
	}
	for _, r := range results {
		if r.Error != nil {
			return result, fmt.Errorf("apply migration %s: %w", r.Source.Path, r.Error)
		}
		result.Applied = append(result.Applied, AppliedMigration{
			Version:  r.Source.Version,
			Path:     path.Base(r.Source.Path),
			Duration: r.Duration,
		})
	}

	version, err := provider.GetDBVersion(ctx)
	if err != nil {
		return result, fmt.Errorf("read schema version: %w", err)
	}
	result.Version = version
	return result, nil
}
