package site

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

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
		default:
			return errors.New("stubRow: unsupported destination")
		}
	}
	return nil
}

type stubQuerier struct{ row stubRow }

func (q stubQuerier) QueryRow(context.Context, string, ...any) pgx.Row { return q.row }

func TestPgResolverTargetDerivation(t *testing.T) {
	const channelTarget = "http://127.0.0.1:18080"
	const accountID = "11111111-1111-4111-8111-111111111111"

	t.Run("channel falls back to the configured frps vhost", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{row: stubRow{values: []any{accountID, "channel", "active", ""}}}, channelTarget)
		route, err := resolver.Resolve(context.Background(), "app-alpha.site.fde2e.com")
		if err != nil {
			t.Fatal(err)
		}
		if route == nil || route.Kind != KindChannel || route.Target != channelTarget || route.AccountID != accountID {
			t.Fatalf("unexpected route: %+v", route)
		}
		if !route.TrustedUpstream {
			t.Fatalf("channel routes must be trusted (operator-configured frps vhost)")
		}
	})

	t.Run("banned account is not served", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{row: stubRow{values: []any{accountID, "channel", "banned", ""}}}, channelTarget)
		route, err := resolver.Resolve(context.Background(), "app-alpha.site.fde2e.com")
		if err != nil || route != nil {
			t.Fatalf("route = %+v, err = %v", route, err)
		}
	})

	t.Run("upstream uses the registered target", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{
			row: stubRow{values: []any{accountID, "upstream", "active", "https://example.com/app"}},
		}, channelTarget)
		route, err := resolver.Resolve(context.Background(), "app-alpha.site.fde2e.com")
		if err != nil || route == nil || route.Kind != KindUpstream || route.Target != "https://example.com/app" {
			t.Fatalf("route = %+v, err = %v", route, err)
		}
		if route.TrustedUpstream {
			t.Fatalf("user upstream targets must stay untrusted")
		}
	})

	t.Run("upstream with an empty target resolves to the branded 502 path", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{row: stubRow{values: []any{accountID, "upstream", "active", ""}}}, channelTarget)
		route, err := resolver.Resolve(context.Background(), "app-alpha.site.fde2e.com")
		if err != nil || route == nil || route.Target != "" {
			t.Fatalf("route = %+v, err = %v", route, err)
		}
	})

	t.Run("unknown host is not an error", func(t *testing.T) {
		resolver := NewPgResolver(stubQuerier{row: stubRow{err: pgx.ErrNoRows}}, channelTarget)
		route, err := resolver.Resolve(context.Background(), "app-none.site.fde2e.com")
		if err != nil || route != nil {
			t.Fatalf("route = %+v, err = %v", route, err)
		}
	})
}

// TestPgResolverAgainstBaseline is a read-only smoke test: it proves the
// production SQL compiles against the real baseline schema and that an
// unknown host resolves to "not registered" without touching any writer.
func TestPgResolverAgainstBaseline(t *testing.T) {
	url := strings.TrimSpace(os.Getenv("TEST_DATABASE_URL"))
	explicit := url != ""
	if url == "" {
		url = defaultTestDatabaseURL
	}
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	pool, err := db.Open(ctx, db.Options{URL: url, MaxConns: 1, ApplicationName: "hive-site-test"})
	if err != nil {
		if explicit {
			t.Fatalf("TEST_DATABASE_URL is set but the database is unreachable: %v", err)
		}
		t.Skipf("read-only resolver smoke skipped: cannot reach %s (%v)", url, err)
	}
	t.Cleanup(pool.Close)

	resolver := NewPgResolver(pool, "http://127.0.0.1:18080")
	route, err := resolver.Resolve(context.Background(), "app-doesnotexist.site.fde2e.com")
	if err != nil {
		t.Fatalf("resolve unknown host: %v", err)
	}
	if route != nil {
		t.Fatalf("unexpected route for an unknown host: %+v", route)
	}
}
