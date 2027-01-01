package testfixture

import (
	"context"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/mail"
)

// AutoCleanup is the Go test-level helper (Shift-Left): it applies scenario
// and registers a t.Cleanup that calls Cleanup. If cleanup fails (for example
// because a mail engine delete job never drained), the test fails loudly so
// leftover fixture data cannot quietly accumulate in the shared test database.
//
// Example:
//
//	pool := requireDatabase(t)
//	run, handles, err := testfixture.AutoCleanup(t, pool, nil, testfixture.Actor{Username: "admin"}, &testfixture.Scenario{
//	    Name: "demo",
//	    Accounts: []testfixture.AccountSpec{{Key: "a", Capabilities: []string{"chat.basic"}}},
//	})
//	// handles.Accounts["a"].Password is the one-time plaintext password.
//	// The registered t.Cleanup removes the fixture accounts and audit noise.
//
// Tests that assert cleanup internals call Apply/Cleanup directly instead of
// AutoCleanup (AutoCleanup always registers the t.Cleanup teardown).
func AutoCleanup(t *testing.T, pool *pgxpool.Pool, mailSvc *mail.Service, actor Actor, scene *Scenario, opts ...Options) (*Run, *Handles, error) {
	t.Helper()
	var opt Options
	if len(opts) > 0 {
		opt = opts[0]
	}
	run, handles, apiErr := Apply(context.Background(), pool, mailSvc, actor, scene, opt)
	if apiErr != nil {
		return nil, nil, apiErr
	}
	t.Cleanup(func() {
		ctx, cancel := context.WithTimeout(context.Background(), 60*time.Second)
		defer cancel()
		if _, cleanErr := Cleanup(ctx, pool, mailSvc, actor, run.ID, opt); cleanErr != nil {
			t.Errorf("testfixture.AutoCleanup: cleanup of run %s failed (state should be cleaned): %s (hint: %s)", run.ID, cleanErr.Message, cleanErr.Hint)
		}
	})
	return run, handles, nil
}

// EnsureMigrations applies the embedded migrations to url; a small convenience
// for test packages that only import testfixture. It mirrors db.Migrate.
func EnsureMigrations(ctx context.Context, url string) error {
	_, err := db.Migrate(ctx, url)
	return err
}
