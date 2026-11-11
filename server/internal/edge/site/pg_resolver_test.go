package site

import (
	"context"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/jixoai/fde2e-hive/server/internal/db"
	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/endpointcrypto"
)

const defaultTestDatabaseURL = "postgres://hive:hive@127.0.0.1:15432/hive_go_dev"

type stubStore struct {
	row     sqlcgen.GetActiveEndpointByFQDNRow
	err     error
	headers []sqlcgen.ListEndpointHeadersRow
	hErr    error
}

func (s stubStore) GetActiveEndpointByFQDN(context.Context, string) (sqlcgen.GetActiveEndpointByFQDNRow, error) {
	return s.row, s.err
}

func (s stubStore) ListEndpointHeaders(context.Context, string) ([]sqlcgen.ListEndpointHeadersRow, error) {
	return s.headers, s.hErr
}

const testAccountID = "11111111-1111-4111-8111-111111111111"

func TestPgResolverTargetDerivation(t *testing.T) {
	const channelTarget = "http://127.0.0.1:18080"

	t.Run("tunnel routes to the configured frps vhost and stays trusted", func(t *testing.T) {
		resolver := NewPgResolver(stubStore{row: sqlcgen.GetActiveEndpointByFQDNRow{
			ID: "33333333-3333-4333-8333-333333333333", AccountID: testAccountID,
			Mode: ModeTunnel, UpstreamPathMode: PathModePrefix,
		}}, channelTarget, nil)
		route, err := resolver.Resolve(context.Background(), "app-alpha.site.fde2e.com")
		if err != nil {
			t.Fatal(err)
		}
		if route == nil || route.Mode != ModeTunnel || route.Target != channelTarget || route.AccountID != testAccountID {
			t.Fatalf("unexpected route: %+v", route)
		}
		if !route.TrustedUpstream {
			t.Fatalf("tunnel routes must be trusted (operator-configured frps vhost)")
		}
	})

	t.Run("proxy uses the registered target and path mode", func(t *testing.T) {
		resolver := NewPgResolver(stubStore{row: sqlcgen.GetActiveEndpointByFQDNRow{
			ID: "33333333-3333-4333-8333-333333333333", AccountID: testAccountID,
			Mode: ModeProxy, TargetUrl: "https://example.com/app", UpstreamPathMode: PathModeStrip,
		}}, channelTarget, nil)
		route, err := resolver.Resolve(context.Background(), "docs.site.fde2e.com")
		if err != nil || route == nil || route.Mode != ModeProxy || route.Target != "https://example.com/app" {
			t.Fatalf("route = %+v, err = %v", route, err)
		}
		if route.PathMode != PathModeStrip {
			t.Fatalf("path mode = %q, want strip", route.PathMode)
		}
		if route.TrustedUpstream {
			t.Fatalf("user proxy targets must stay untrusted")
		}
	})

	t.Run("unknown host is not an error", func(t *testing.T) {
		resolver := NewPgResolver(stubStore{err: pgx.ErrNoRows}, channelTarget, nil)
		route, err := resolver.Resolve(context.Background(), "app-none.site.fde2e.com")
		if err != nil || route != nil {
			t.Fatalf("route = %+v, err = %v", route, err)
		}
	})
}

func TestPgResolverDecryptsInjectedHeaders(t *testing.T) {
	const channelTarget = "http://127.0.0.1:18080"
	endpointID := "33333333-3333-4333-8333-333333333333"
	key, err := endpointcrypto.DeriveKey(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := endpointcrypto.Encrypt(key, []byte("secret-value"), endpointcrypto.HeaderAAD(endpointID, "x-api-key"))
	if err != nil {
		t.Fatal(err)
	}
	store := stubStore{
		row: sqlcgen.GetActiveEndpointByFQDNRow{
			ID: endpointID, AccountID: testAccountID, Mode: ModeProxy,
			TargetUrl: "https://example.com", UpstreamPathMode: PathModePrefix,
		},
		headers: []sqlcgen.ListEndpointHeadersRow{
			{Name: "x-api-key", ValueEnc: sealed},
			// A forbidden row must be ignored, never injected.
			{Name: "authorization", ValueEnc: sealed},
		},
	}
	resolver := NewPgResolver(store, channelTarget, key)
	route, resolveErr := resolver.Resolve(context.Background(), "docs.site.fde2e.com")
	if resolveErr != nil {
		t.Fatalf("resolve: %v", resolveErr)
	}
	if route.Headers["x-api-key"] != "secret-value" {
		t.Fatalf("headers = %+v, want the decrypted value", route.Headers)
	}
	if _, present := route.Headers["authorization"]; present {
		t.Fatalf("forbidden header was injected: %+v", route.Headers)
	}
}

func TestPgResolverFailsClosedWithoutHeaderKey(t *testing.T) {
	endpointID := "33333333-3333-4333-8333-333333333333"
	store := stubStore{
		row: sqlcgen.GetActiveEndpointByFQDNRow{
			ID: endpointID, AccountID: testAccountID, Mode: ModeProxy,
			TargetUrl: "https://example.com", UpstreamPathMode: PathModePrefix,
		},
		headers: []sqlcgen.ListEndpointHeadersRow{{Name: "x-api-key", ValueEnc: []byte("ciphertext")}},
	}
	resolver := NewPgResolver(store, "", nil)
	if _, err := resolver.Resolve(context.Background(), "docs.site.fde2e.com"); err == nil {
		t.Fatal("expected an error when encrypted headers exist but no key is configured")
	}
}

func TestPgResolverRejectsTamperedHeader(t *testing.T) {
	endpointID := "33333333-3333-4333-8333-333333333333"
	key, err := endpointcrypto.DeriveKey(strings.Repeat("k", 32))
	if err != nil {
		t.Fatal(err)
	}
	sealed, err := endpointcrypto.Encrypt(key, []byte("value"), endpointcrypto.HeaderAAD(endpointID, "x-api-key"))
	if err != nil {
		t.Fatal(err)
	}
	// Moving the ciphertext to another header name must fail the AAD check.
	store := stubStore{
		row: sqlcgen.GetActiveEndpointByFQDNRow{
			ID: endpointID, AccountID: testAccountID, Mode: ModeProxy,
			TargetUrl: "https://example.com", UpstreamPathMode: PathModePrefix,
		},
		headers: []sqlcgen.ListEndpointHeadersRow{{Name: "x-other-key", ValueEnc: sealed}},
	}
	resolver := NewPgResolver(store, "", key)
	if _, err := resolver.Resolve(context.Background(), "docs.site.fde2e.com"); err == nil {
		t.Fatal("expected a decryption failure for a ciphertext bound to another name")
	}
}

// TestPgResolverAgainstBaseline is a read-only smoke test: it proves the
// production SQL compiles against the real schema and that an unknown host
// resolves to "not registered" without touching any writer.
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

	migrateCtx, migrateCancel := context.WithTimeout(context.Background(), 2*time.Minute)
	defer migrateCancel()
	if _, err := db.Migrate(migrateCtx, url); err != nil {
		t.Fatalf("migrate test database: %v", err)
	}

	resolver := NewPgResolver(sqlcgen.New(pool), "http://127.0.0.1:18080", nil)
	route, err := resolver.Resolve(context.Background(), "app-doesnotexist.site.fde2e.com")
	if err != nil {
		t.Fatalf("resolve unknown host: %v", err)
	}
	if route != nil {
		t.Fatalf("unexpected route for an unknown host: %+v", route)
	}
}
