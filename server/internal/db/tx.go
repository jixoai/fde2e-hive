package db

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
)

// WithTx runs fn inside a single transaction and commits only when fn returns
// nil. The sqlc handle passed to fn is bound to that transaction, so business
// writes and their audit facts (audit.Insert) either land together or not at
// all — the fail-closed contract.
//
// The rollback is deferred, so a panic in fn also rolls back before propagating.
func WithTx(ctx context.Context, pool *pgxpool.Pool, fn func(context.Context, *sqlcgen.Queries) error) (err error) {
	tx, err := pool.Begin(ctx)
	if err != nil {
		return fmt.Errorf("begin transaction: %w", err)
	}
	// Rollback after commit is a no-op; use a non-cancelled context so cleanup
	// still runs when the caller's context was cancelled mid-transaction.
	defer func() {
		if rollbackErr := tx.Rollback(context.WithoutCancel(ctx)); rollbackErr != nil {
			// Rollback after a successful commit returns pgx.ErrTxClosed; that is
			// expected and must not mask the function's real result.
			_ = rollbackErr
		}
	}()

	q := sqlcgen.New(tx)
	if err := fn(ctx, q); err != nil {
		return err
	}
	if err := tx.Commit(ctx); err != nil {
		return fmt.Errorf("commit transaction: %w", err)
	}
	return nil
}
