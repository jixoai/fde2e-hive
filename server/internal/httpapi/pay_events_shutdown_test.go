package httpapi

import (
	"bufio"
	"context"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// TestPayEventsStreamStopsOnShutdown proves an open SSE stream terminates when
// the hub shuts down (graceful API restart must not block on open /pay tabs).
func TestPayEventsStreamStopsOnShutdown(t *testing.T) {
	pool := requireGateTestDatabase(t)
	ctx := context.Background()
	suffix := gateTestSuffix(t)
	accountID, _ := seedGateTestAccount(t, pool, "pessh"+suffix, "pay events shutdown 123")
	q := sqlcgen.New(pool)
	prep, err := session.NewManager(pool, session.Config{TTL: time.Hour}).Prepare()
	if err != nil {
		t.Fatalf("prepare session: %v", err)
	}
	if _, err := q.InsertSession(ctx, session.InsertParamsWithAudience(prep, accountID, nil, nil, session.AudienceHive)); err != nil {
		t.Fatalf("insert session: %v", err)
	}
	if _, err := pool.Exec(ctx, `UPDATE accounts SET role='admin' WHERE id=$1::uuid`, accountID); err != nil {
		t.Fatalf("promote admin: %v", err)
	}
	_ = pgtype.Timestamptz{}

	cfg := Config{AuthSecret: "pay-events-shutdown-test-secret-0123456789", SessionTTL: time.Hour}
	handler, hub, _ := newHandler(cfg, pool, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ts := httptest.NewServer(handler)
	t.Cleanup(ts.Close)

	req, err := http.NewRequest(http.MethodGet, ts.URL+"/api/pay/events/stream", nil)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(&http.Cookie{Name: session.CookieName, Value: prep.Token})
	resp, err := http.DefaultClient.Do(req)
	if err != nil {
		t.Fatalf("open stream: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("stream status = %d, want 200", resp.StatusCode)
	}
	reader := bufio.NewReader(resp.Body)
	ready := make(chan bool, 1)
	go func() {
		for {
			line, rerr := reader.ReadString('\n')
			if rerr != nil {
				ready <- false
				return
			}
			if strings.TrimSpace(line) == "event: ready" {
				ready <- true
				return
			}
		}
	}()
	select {
	case ok := <-ready:
		if !ok {
			t.Fatal("stream closed before ready")
		}
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for SSE ready")
	}
	// Shut the hub down; the stream handler must return so the client sees EOF.
	hub.shutdown()
	done := make(chan error, 1)
	go func() {
		for {
			if _, rerr := reader.ReadString('\n'); rerr != nil {
				done <- rerr
				return
			}
		}
	}()
	select {
	case <-done:
	case <-time.After(2 * time.Second):
		t.Fatal("SSE stream still open after hub.shutdown()")
	}
}

// TestServerShutdownClosesPayEventHub ensures Server.Shutdown propagates to the
// PAY event hub so the LISTEN goroutine and open streams stop.
func TestServerShutdownClosesPayEventHub(t *testing.T) {
	srv := New(Config{Addr: "127.0.0.1:0", ReadHeaderTimeout: time.Second, Version: "test"}, nil, slog.New(slog.NewTextHandler(io.Discard, nil)))
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	if err := srv.Shutdown(ctx); err != nil {
		t.Fatalf("Shutdown: %v", err)
	}
	select {
	case <-srv.payEvents.stop:
	default:
		t.Fatal("payEvents hub was not shut down by Server.Shutdown")
	}
}
