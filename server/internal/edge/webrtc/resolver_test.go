package webrtc

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"

	"github.com/jixoai/fde2e-hive/server/internal/db"
)

const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

type stubRow struct {
	values []any
	err    error
}

func (r stubRow) Scan(dest ...any) error {
	if r.err != nil {
		return r.err
	}
	if len(dest) != len(r.values) {
		return errors.New("stubRow: destination/value count mismatch")
	}
	for i, target := range dest {
		switch ptr := target.(type) {
		case *string:
			*ptr = r.values[i].(string)
		case *int:
			*ptr = r.values[i].(int)
		case *time.Time:
			*ptr = r.values[i].(time.Time)
		default:
			return errors.New("stubRow: unsupported destination")
		}
	}
	return nil
}

type stubQuerier struct{ row stubRow }

func (q stubQuerier) QueryRow(context.Context, string, ...any) pgx.Row { return q.row }

func TestPgResolverAccount(t *testing.T) {
	t.Run("found", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{row: stubRow{values: []any{"11111111-1111-4111-8111-111111111111", "active"}}})
		account, err := resolver.Account(context.Background(), "11111111-1111-4111-8111-111111111111")
		if err != nil || account.Status != AccountStatusActive {
			t.Fatalf("account = %+v, err = %v", account, err)
		}
	})

	t.Run("missing row", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{row: stubRow{err: pgx.ErrNoRows}})
		if _, err := resolver.Account(context.Background(), "u_missing"); !errors.Is(err, ErrAccountNotFound) {
			t.Fatalf("err = %v", err)
		}
	})

	t.Run("malformed uuid maps to not found", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{row: stubRow{err: &pgconn.PgError{Code: "22P02"}}})
		if _, err := resolver.Account(context.Background(), "not-a-uuid"); !errors.Is(err, ErrAccountNotFound) {
			t.Fatalf("err = %v", err)
		}
	})
}

func TestPgResolverUsage(t *testing.T) {
	reset := time.Date(2025, 10, 10, 0, 0, 0, 0, time.UTC)
	nearest := time.Date(2025, 10, 9, 10, 0, 0, 0, time.UTC)
	resolver := NewPgResolver(stubQuerier{row: stubRow{values: []any{3, 7, nearest, reset}}})
	usage, err := resolver.Usage(context.Background(), "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if usage.ConcurrentUsed != 3 || usage.DailyUsed != 7 {
		t.Fatalf("usage = %+v", usage)
	}
	if !usage.NearestExpiry.Equal(nearest) || !usage.DailyResetAt.Equal(reset) {
		t.Fatalf("usage timestamps = %+v", usage)
	}

	// COALESCE(min(expires_at), 'epoch') means "no active lease".
	epoch := time.Unix(0, 0).UTC()
	resolver = NewPgResolver(stubQuerier{row: stubRow{values: []any{0, 0, epoch, reset}}})
	usage, err = resolver.Usage(context.Background(), "11111111-1111-4111-8111-111111111111")
	if err != nil {
		t.Fatalf("Usage: %v", err)
	}
	if !usage.NearestExpiry.IsZero() {
		t.Fatalf("epoch sentinel must become the zero time, got %v", usage.NearestExpiry)
	}
}

// TestPgResolverReadOnlySmoke proves the production SQL runs against the real
// baseline schema without writing anything.
func TestPgResolverReadOnlySmoke(t *testing.T) {
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if url == "" {
		url = defaultTestDatabaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 1, ApplicationName: "hive-turn-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("read-only resolver smoke skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)

	resolver := NewPgResolver(pool)
	const missing = "00000000-0000-4000-8000-000000000000"
	if _, err := resolver.Account(ctx, missing); !errors.Is(err, ErrAccountNotFound) {
		t.Fatalf("Account(%s) err = %v, want ErrAccountNotFound", missing, err)
	}
	usage, err := resolver.Usage(ctx, missing)
	if err != nil {
		t.Fatalf("Usage(%s): %v", missing, err)
	}
	if usage.ConcurrentUsed != 0 || usage.DailyUsed != 0 || !usage.NearestExpiry.IsZero() {
		t.Fatalf("usage for an account without leases = %+v", usage)
	}
	if usage.DailyResetAt.IsZero() {
		t.Fatal("daily reset timestamp is missing")
	}
}
