package httpapi

// PAY control-plane realtime channel (SSE).
//
// The PAY scheduler and gateway run in a separate process (`hive serve pay`),
// so an in-process hub would miss every write performed there. Instead one
// shared hub per API process LISTENs on PostgreSQL NOTIFY `pay_events`, fired
// by statement-level triggers on the business pay_* tables (migration 0048). Every SSE
// connection subscribes to that hub in memory, so N browser tabs never occupy
// N database connections (the production API pool is 4 connections).
//
// A 15s poll in the client is only the fallback when SSE is unavailable.

import (
	"context"
	"io"
	"strings"
	"sync"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/jixoai/fde2e-hive/server/internal/session"
)

type payEventHub struct {
	mu       sync.Mutex
	subs     map[chan struct{}]struct{}
	listener *pgxpool.Conn
	started  bool
	closed   bool
	stop     chan struct{}
	stopOnce sync.Once
}

func newPayEventHub() *payEventHub {
	return &payEventHub{
		subs: make(map[chan struct{}]struct{}),
		stop: make(chan struct{}),
	}
}

// ensureListener starts the single process-wide LISTEN connection on demand.
// The connection comes from its own small pgxpool so it cannot drain the API
// pool, and it reconnects with backoff if PostgreSQL drops it.
func (h *payEventHub) ensureListener(pool *pgxpool.Pool, onDead func()) {
	if pool == nil {
		return
	}
	h.mu.Lock()
	if h.started || h.closed {
		h.mu.Unlock()
		return
	}
	h.started = true
	h.mu.Unlock()
	go h.listenLoop(pool)
}

func (h *payEventHub) listenLoop(pool *pgxpool.Pool) {
	// Dedicated 1-conn pool for LISTEN so the API request pool is untouched.
	cfg := pool.Config()
	cfg.MaxConns = 1
	cfg.MinConns = 0
	cfg.MaxConnLifetime = 0
	listenPool, err := pgxpool.NewWithConfig(context.Background(), cfg)
	if err != nil {
		h.mu.Lock()
		h.started = false
		h.mu.Unlock()
		h.notifyAll()
		return
	}
	defer listenPool.Close()
	defer func() {
		h.mu.Lock()
		h.started = false
		h.mu.Unlock()
	}()
	backoff := time.Second
	for {
		select {
		case <-h.stop:
			return
		default:
		}
		conn, err := listenPool.Acquire(context.Background())
		if err != nil {
			if strings.Contains(err.Error(), "closed pool") {
				return
			}
			select {
			case <-h.stop:
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		if _, err := conn.Exec(context.Background(), "LISTEN pay_events"); err != nil {
			conn.Release()
			select {
			case <-h.stop:
				return
			case <-time.After(backoff):
			}
			if backoff < 30*time.Second {
				backoff *= 2
			}
			continue
		}
		h.mu.Lock()
		h.listener = conn
		h.mu.Unlock()
		backoff = time.Second
		// Block on notifications until the stop channel fires.
		notifyCtx, cancel := context.WithCancel(context.Background())
		go func() {
			select {
			case <-h.stop:
				cancel()
			case <-notifyCtx.Done():
			}
		}()
		for {
			if _, werr := conn.Conn().WaitForNotification(notifyCtx); werr != nil {
				cancel()
				break
			}
			h.notifyAll()
		}
		h.mu.Lock()
		h.listener = nil
		h.mu.Unlock()
		// Drop the broken connection rather than returning it to the pool.
		pgxConn := conn.Hijack()
		_ = pgxConn.Close(context.Background())
		h.notifyAll()
	}
}

func (h *payEventHub) subscribe() (<-chan struct{}, func()) {
	ch := make(chan struct{}, 1)
	h.mu.Lock()
	h.subs[ch] = struct{}{}
	h.mu.Unlock()
	return ch, func() {
		h.mu.Lock()
		delete(h.subs, ch)
		h.mu.Unlock()
	}
}

func (h *payEventHub) notifyAll() {
	h.mu.Lock()
	defer h.mu.Unlock()
	for ch := range h.subs {
		select {
		case ch <- struct{}{}:
		default:
		}
	}
}

func (h *payEventHub) shutdown() {
	h.stopOnce.Do(func() {
		close(h.stop)
		h.mu.Lock()
		h.closed = true
		h.mu.Unlock()
	})
}

func (a *api) payEventsStream(ctx context.Context, _ *struct{}) (*huma.StreamResponse, error) {
	acc, apiErr := a.requirePayEntry(ctx, payScopeRead)
	if apiErr != nil {
		return nil, apiErr
	}
	if a.pool == nil || a.pay == nil {
		return nil, payUnconfigured()
	}
	a.payEvents.ensureListener(a.pool, nil)
	snap := acc.snap
	return &huma.StreamResponse{Body: func(hctx huma.Context) {
		hctx.SetHeader("Content-Type", "text/event-stream; charset=utf-8")
		hctx.SetHeader("Cache-Control", "no-store")
		hctx.SetHeader("X-Accel-Buffering", "no")
		hctx.SetHeader("Referrer-Policy", "no-referrer")
		writer := hctx.BodyWriter()
		if _, err := io.WriteString(writer, "retry: 3000\n\n"); err != nil {
			return
		}
		if err := writeSSE(writer, "ready", map[string]bool{"ok": true}); err != nil {
			return
		}
		flushWriter(writer)

		events, unsubscribe := a.payEvents.subscribe()
		defer unsubscribe()

		// Coalesce bursts of DB writes into one frame.
		const debounceWindow = 250 * time.Millisecond
		var debounce *time.Timer
		var debounceC <-chan time.Time
		defer func() {
			if debounce != nil {
				debounce.Stop()
			}
		}()

		ping := time.NewTicker(20 * time.Second)
		defer ping.Stop()
		sessionCheck := time.NewTicker(30 * time.Second)
		defer sessionCheck.Stop()
		for {
			select {
			case <-hctx.Context().Done():
				return
			case <-a.payEvents.stop:
				return
			case <-events:
				if debounceC == nil {
					debounce = time.NewTimer(debounceWindow)
					debounceC = debounce.C
				}
			case <-debounceC:
				debounce = nil
				debounceC = nil
				if err := writeSSE(writer, "change", map[string]bool{"ok": true}); err != nil {
					return
				}
				flushWriter(writer)
			case <-ping.C:
				if _, err := io.WriteString(writer, ": ping\n\n"); err != nil {
					return
				}
				flushWriter(writer)
			case <-sessionCheck.C:
				if !a.payStreamSessionAlive(hctx.Context(), snap) {
					return
				}
			}
		}
	}}, nil
}

// payStreamSessionAlive re-validates the identity and pay entry capability so
// a live stream cannot outlive a logout, ban, token revocation or capability
// revocation. URL-token identities re-validate their token (no session row);
// cookie sessions keep the sessions-table lookup.
func (a *api) payStreamSessionAlive(ctx context.Context, snap session.Snapshot) bool {
	if snap.TokenHash == "" {
		return false
	}
	checkCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 5*time.Second)
	defer cancel()
	fresh, ok := a.revalidatedStreamIdentity(checkCtx, snap)
	if !ok {
		return false
	}
	// Re-evaluate against the freshly re-read account snapshot (role, realm,
	// status), not the snapshot captured when the stream opened: a demoted
	// admin or changed realm must lose access on the next 30s check.
	acc, apiErr := a.payAccessForSnapshot(checkCtx, fresh, payScopeRead)
	if apiErr != nil || (!acc.admin && !acc.canEnter()) || !acc.scopeAllowed(payScopeRead) {
		return false
	}
	if gateErr := a.enforceAppGate(checkCtx, fresh, "pay"); gateErr != nil {
		return false
	}
	return true
}
