package webrtc

import (
	"context"
	"errors"
	"fmt"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
)

// RowQuerier is the minimal read surface the PostgreSQL resolver needs
// (*pgxpool.Pool in production).
type RowQuerier interface {
	QueryRow(ctx context.Context, sql string, args ...any) pgx.Row
}

// PgResolver reads accounts and turn_leases (read-only). It never inserts or
// updates: lease accounting and audit are control-plane writes.
type PgResolver struct {
	pool RowQuerier
}

// NewPgResolver builds the PostgreSQL quota resolver.
func NewPgResolver(pool RowQuerier) *PgResolver {
	return &PgResolver{pool: pool}
}

// Account implements QuotaResolver.
func (r *PgResolver) Account(ctx context.Context, accountID string) (Account, error) {
	var account Account
	err := r.pool.QueryRow(ctx,
		`SELECT id::text, status FROM accounts WHERE id = $1::uuid`, accountID,
	).Scan(&account.ID, &account.Status)
	if errors.Is(err, pgx.ErrNoRows) {
		return Account{}, ErrAccountNotFound
	}
	if err != nil {
		// A malformed uuid is indistinguishable from "no such account" for
		// our callers (PostgreSQL 22P02 invalid_text_representation).
		var pgErr *pgconn.PgError
		if errors.As(err, &pgErr) && pgErr.Code == "22P02" {
			return Account{}, ErrAccountNotFound
		}
		return Account{}, fmt.Errorf("load turn account: %w", err)
	}
	return account, nil
}

// Usage implements QuotaResolver. It maps the baseline turn_leases model:
//
//   - concurrent leases are rows with kind='concurrent' (one per credential,
//     used=1) and are active while expires_at > now();
//   - the daily bucket is kind='daily' keyed by the UTC date, with `used`
//     incremented by the control plane.
func (r *PgResolver) Usage(ctx context.Context, accountID string) (Usage, error) {
	const query = `
SELECT
  COALESCE((SELECT count(*)::int FROM turn_leases
             WHERE account_id = $1::uuid AND kind = 'concurrent' AND expires_at > now()), 0) AS concurrent_used,
  COALESCE((SELECT used FROM turn_leases
             WHERE account_id = $1::uuid AND kind = 'daily'
               AND quota_window = to_char(now() AT TIME ZONE 'UTC', 'YYYY-MM-DD')), 0) AS daily_used,
  COALESCE((SELECT min(expires_at) FROM turn_leases
             WHERE account_id = $1::uuid AND kind = 'concurrent' AND expires_at > now()),
           'epoch'::timestamptz) AS nearest_expiry,
  (date_trunc('day', now() AT TIME ZONE 'UTC') + interval '1 day') AT TIME ZONE 'UTC' AS daily_reset_at`

	var (
		usage   Usage
		nearest time.Time
		reset   time.Time
	)
	if err := r.pool.QueryRow(ctx, query, accountID).Scan(
		&usage.ConcurrentUsed, &usage.DailyUsed, &nearest, &reset,
	); err != nil {
		return Usage{}, fmt.Errorf("load turn usage: %w", err)
	}
	if nearest.Year() > 1970 {
		usage.NearestExpiry = nearest
	}
	usage.DailyResetAt = reset
	return usage, nil
}
