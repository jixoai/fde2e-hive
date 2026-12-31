package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"testing"
	"time"

	"github.com/coder/websocket"

	"github.com/jixoai/fde2e-hive/server/internal/apierr"
)

// ---------------------------------------------------------------------------
// Hub caps, queue budget, concurrency gate, store cleanup
// ---------------------------------------------------------------------------

func TestCommHubConnCapsAndBudgets(t *testing.T) {
	hub := newCommHub()
	account := "acct-1"
	// Per-account WS cap is 4; 4 register, 5th fails. Other account still works.
	conns := make([]*commConn, 0, 5)
	for i := 0; i < 4; i++ {
		c := &commConn{id: int64(i + 1), accountID: account, hub: hub, send: make(chan []byte, 16), closed: make(chan struct{})}
		if !hub.register(c) {
			t.Fatalf("register conn %d failed", i)
		}
		conns = append(conns, c)
	}
	extra := &commConn{id: 99, accountID: account, hub: hub, send: make(chan []byte, 16), closed: make(chan struct{})}
	if hub.register(extra) {
		t.Error("5th WS connection for same account must be rejected")
	}
	other := &commConn{id: 100, accountID: "acct-2", hub: hub, send: make(chan []byte, 16), closed: make(chan struct{})}
	if !hub.register(other) {
		t.Error("other account connection must be accepted")
	}

	// SSE per-account cap 4 (independent from WS), and global cap counts both.
	subs := make([]*commSubscriber, 0, 5)
	for i := 0; i < 4; i++ {
		sub := newSSESubscriber(hub, account)
		if !hub.registerSSE(account, sub) {
			t.Fatalf("register sse %d failed", i)
		}
		subs = append(subs, sub)
	}
	if hub.registerSSE(account, newSSESubscriber(hub, account)) {
		t.Error("5th SSE connection for same account must be rejected")
	}
	// Global cap: fill up to 128 total (5 already), then verify rejection.
	acctN := 0
	for hub.totalConnsLocked() < commMaxConnsTotal {
		acctN++
		c := &commConn{accountID: fmt.Sprintf("bulk-%d", acctN), hub: hub, send: make(chan []byte, 1), closed: make(chan struct{})}
		if !hub.register(c) {
			break
		}
	}
	if got := hub.totalConnsLocked(); got != commMaxConnsTotal {
		t.Fatalf("global conn count = %d, want %d", got, commMaxConnsTotal)
	}
	if hub.register(&commConn{accountID: "over-global", hub: hub, send: make(chan []byte, 1), closed: make(chan struct{})}) {
		t.Error("connection over global cap must be rejected")
	}

	// Queue budget: 8MiB per account, 16MiB total; enqueue charges, dequeue releases.
	payload := make([]byte, commMaxQueuedBytesPerConn+1)
	for _, c := range conns[:1] {
		if c.enqueue(payload) {
			t.Error("payload larger than per-conn budget must be rejected")
		}
	}
	// Enqueue in 2MiB chunks: the per-account budget admits floor(cap/2MiB)
	// chunks and rejects the next.
	chunk := make([]byte, commMaxQueuedBytesPerConn/4)
	allowed := int(commMaxQueuedBytesPerAccount / int64(len(chunk)))
	if allowed < 2 || allowed >= len(conns) {
		t.Fatalf("test assumption broken: allowed=%d conns=%d", allowed, len(conns))
	}
	for i, c := range conns {
		got := c.enqueue(chunk)
		if i < allowed && !got {
			t.Fatalf("enqueue chunk on conn %d failed", c.id)
		}
		if i >= allowed && got {
			t.Errorf("enqueue over per-account budget on conn %d should be rejected", c.id)
		}
	}
	total, acct := hub.queuedBytes(account)
	if want := int64(allowed) * int64(len(chunk)); acct != want {
		t.Errorf("account queued = %d, want %d", acct, want)
	}
	if total != int64(allowed)*int64(len(chunk)) {
		t.Errorf("total queued = %d, want %d", total, int64(allowed)*int64(len(chunk)))
	}
	// Release everything: budgets return to zero.
	for _, c := range conns {
		for len(c.send) > 0 {
			p := <-c.send
			c.dequeue(p)
		}
	}
	if total, acct := hub.queuedBytes(account); total != 0 || acct != 0 {
		t.Errorf("queued after drain = total %d account %d, want 0/0", total, acct)
	}
	_ = subs
}

func TestCommHubSSEBudgetsAndHostCaps(t *testing.T) {
	hub := newCommHub()
	sub := newSSESubscriber(hub, "acct-sse")
	if !hub.registerSSE("acct-sse", sub) {
		t.Fatal("register sse")
	}
	big := make([]byte, commChannelSubQueueBytes+1)
	if sub.enqueue(big) {
		t.Error("SSE payload over per-subscriber budget must be rejected")
	}
	small := make([]byte, 1024)
	if !sub.enqueue(small) {
		t.Fatal("small SSE enqueue rejected")
	}
	if total, acct := hub.queuedBytes("acct-sse"); total != 1024 || acct != 1024 {
		t.Errorf("SSE queued = %d/%d, want 1024/1024", total, acct)
	}
	hub.removeSSE(sub)
	if total, acct := hub.queuedBytes("acct-sse"); total != 0 || acct != 0 {
		t.Errorf("SSE queued after remove = %d/%d, want 0/0", total, acct)
	}

	// Host register cap (2 host conns per account) + host request inflight caps.
	conns := make([]*commConn, 2)
	for i := range conns {
		c := &commConn{accountID: "host-acct", hub: hub, send: make(chan []byte, 16), closed: make(chan struct{})}
		if !hub.register(c) {
			t.Fatalf("register host conn %d", i)
		}
		if !hub.registerHost(c) {
			t.Fatalf("register host %d", i)
		}
		conns[i] = c
	}
	third := &commConn{accountID: "host-acct", hub: hub, send: make(chan []byte, 16), closed: make(chan struct{})}
	if !hub.register(third) {
		t.Fatal("register 3rd conn")
	}
	if hub.registerHost(third) {
		t.Error("3rd host.register on same account must be rejected (cap 2)")
	}
	if !hub.hostOnline("host-acct") {
		t.Error("hostOnline should be true")
	}
	// Inflight per-account cap 2 / total 4.
	for i := 0; i < commHostMaxInflightPerAccount; i++ {
		if !hub.acquireHostInflight("host-acct") {
			t.Fatalf("acquire inflight %d failed", i)
		}
	}
	if hub.acquireHostInflight("host-acct") {
		t.Error("inflight over per-account cap must fail")
	}
	// Other accounts fill the remaining global slots (4 total).
	for i := 0; i < commHostMaxInflightTotal-commHostMaxInflightPerAccount; i++ {
		if !hub.acquireHostInflight(fmt.Sprintf("other-%d", i)) {
			t.Fatalf("acquire global inflight %d failed", i)
		}
	}
	if hub.acquireHostInflight("over-global") {
		t.Error("inflight over global cap must fail")
	}
	for i := 0; i < commHostMaxInflightPerAccount; i++ {
		hub.releaseHostInflight("host-acct")
	}
	// pendingHost cap: fill pending directly and check dispatch returns BUSY.
	for i := 0; i < commHostMaxPending; i++ {
		hub.pendingHost[fmt.Sprintf("pending-%d", i)] = commPendingHost{accountID: "x", resp: make(chan hostResult, 1)}
	}
	if _, code := hub.dispatchHostRequest(context.Background(), "host-acct", "new-req", []byte(`{}`), time.Second); code != "BUSY" {
		t.Errorf("dispatch over pendingHost cap code = %q, want BUSY", code)
	}
}

func TestCommGateCapacityAndWait(t *testing.T) {
	a := &api{cfg: Config{}}
	gate := a.commGate()
	if cap(gate) != 1 {
		t.Fatalf("gate capacity = %d, want 1", cap(gate))
	}
	gate <- struct{}{}
	// Second acquisition blocks until commGateWait then the caller sees busy.
	select {
	case gate <- struct{}{}:
		t.Fatal("gate allowed a second concurrent holder")
	case <-time.After(20 * time.Millisecond):
	}
	<-gate
	select {
	case gate <- struct{}{}:
		<-gate
	default:
		t.Fatal("gate did not release")
	}
}

func TestPointsIntentStoreCleanupBounds(t *testing.T) {
	s := newPointsIntentStore()
	from := "acct-bounded"
	to := "acct-target"
	now := time.Now()
	// Create/cancel many intents: byID/idemBy must stay bounded by retention cap.
	for i := 0; i < pointsIntentRetainPerAccount*3; i++ {
		id := fmt.Sprintf("intent-%d", i)
		it := &pointsIntent{
			ID: id, Kind: "transfer", Status: "pending",
			FromAccountID: from, ToAccountID: to, AmountCents: 1,
			CreatedAt:      now.Add(time.Duration(i) * time.Millisecond),
			ExpiresAt:      now.Add(time.Hour),
			idempotencyKey: fmt.Sprintf("key-%d", i),
		}
		if created, pending, code := s.create(it); code != "" || created == nil || pending != nil {
			t.Fatalf("create %d: code=%q created=%v pending=%v", i, code, created, pending)
		}
		if _, code := s.transitionPending(id, from, "cancelled", now); code != "" {
			t.Fatalf("cancel %d: code=%q", i, code)
		}
	}
	// Bound: pointsIntentRetainPerAccount retained records plus the one pending
	// just created (cleanup runs before the insert).
	byID, idemBy := s.sizes()
	if byID > pointsIntentRetainPerAccount+1 {
		t.Errorf("byID size = %d, want <= %d", byID, pointsIntentRetainPerAccount+1)
	}
	if idemBy > pointsIntentRetainPerAccount+1 {
		t.Errorf("idemBy size = %d, want <= %d", idemBy, pointsIntentRetainPerAccount+1)
	}
	// Oldest records were evicted, newest retained.
	if _, ok := s.byID["intent-0"]; ok {
		t.Error("oldest cancelled intent should have been evicted")
	}
	if _, ok := s.byID[fmt.Sprintf("intent-%d", pointsIntentRetainPerAccount*3-1)]; !ok {
		t.Error("newest cancelled intent should be retained")
	}
	// No orphan idemBy entries: every key must map to a live intent.
	s.mu.Lock()
	for key, id := range s.idemBy {
		if _, ok := s.byID[id]; !ok {
			t.Errorf("orphan idemBy entry %q -> %q", key, id)
		}
	}
	s.mu.Unlock()

	// Global sweep: expired records older than recall window are removed even
	// when pendingBy is held by a fresh pending intent.
	s2 := newPointsIntentStore()
	old := &pointsIntent{
		ID: "old-intent", Kind: "transfer", Status: "pending",
		FromAccountID: from, ToAccountID: to, AmountCents: 1,
		CreatedAt: now.Add(-2 * pointsIntentRecallTTL), ExpiresAt: now.Add(-pointsIntentRecallTTL),
		idempotencyKey: "old-key",
	}
	if _, _, code := s2.create(old); code != "" {
		t.Fatalf("seed old: %s", code)
	}
	if _, code := s2.transitionPending("old-intent", from, "cancelled", now); code != "" {
		t.Fatalf("cancel old: %s", code)
	}
	fresh := &pointsIntent{
		ID: "fresh-intent", Kind: "transfer", Status: "pending",
		FromAccountID: from, ToAccountID: to, AmountCents: 1,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour), idempotencyKey: "fresh-key",
	}
	s2.lastCleanup = now.Add(-pointsCleanupInterval - time.Second)
	if _, _, code := s2.create(fresh); code != "" {
		t.Fatalf("seed fresh: %s", code)
	}
	if _, ok := s2.get("old-intent"); ok {
		t.Error("old non-pending intent should be swept after recall window")
	}
	byID2, idemBy2 := s2.sizes()
	if byID2 != 1 || idemBy2 != 1 {
		t.Errorf("sizes after sweep = byID %d idemBy %d, want 1/1", byID2, idemBy2)
	}
}

// TestPointsConfirmRestoreRefusedWhenNewPendingExists pins P2-6: if a new
// pending was created while a failed confirm is restoring the old intent, the
// old intent must NOT become a second pending and listPending must expose at
// most one.
func TestPointsConfirmRestoreRefusedWhenNewPendingExists(t *testing.T) {
	s := newPointsIntentStore()
	from := "acct-race"
	now := time.Now()
	old := &pointsIntent{
		ID: "intent-old", Kind: "transfer", Status: "pending",
		FromAccountID: from, ToAccountID: "to", AmountCents: 10,
		CreatedAt: now, ExpiresAt: now.Add(time.Hour), idempotencyKey: "old",
	}
	if _, _, code := s.create(old); code != "" {
		t.Fatalf("create old: %s", code)
	}
	if _, code := s.transitionPending("intent-old", from, "completed", now); code != "" {
		t.Fatalf("complete old: %s", code)
	}
	// Concurrent new create claims pendingBy.
	fresh := &pointsIntent{
		ID: "intent-new", Kind: "transfer", Status: "pending",
		FromAccountID: from, ToAccountID: "to", AmountCents: 10,
		CreatedAt: now.Add(time.Second), ExpiresAt: now.Add(time.Hour), idempotencyKey: "new",
	}
	if _, _, code := s.create(fresh); code != "" {
		t.Fatalf("create new: %s", code)
	}
	before, _ := s.get("intent-old")
	if s.transitionCompletedBackToPending(before) {
		t.Error("restore must be refused while another pending owns pendingBy")
	}
	got, _ := s.get("intent-old")
	if got.Status != "completed" {
		t.Errorf("old intent status = %q, want completed", got.Status)
	}
	pending := s.listPending(from)
	if len(pending) != 1 || pending[0].ID != "intent-new" {
		t.Errorf("listPending = %+v, want only intent-new", pending)
	}

	// Also: a pending record in byID that is NOT in pendingBy is never listed.
	s.mu.Lock()
	s.pendingBy[from] = ""
	s.byID["rogue"] = &pointsIntent{ID: "rogue", Status: "pending", FromAccountID: from, CreatedAt: now, ExpiresAt: now.Add(time.Hour)}
	s.pendingBy[from] = "missing"
	delete(s.pendingBy, from)
	s.mu.Unlock()
	if pending := s.listPending(from); len(pending) != 0 {
		t.Errorf("listPending leaked unregistered pending: %+v", pending)
	}
}

// TestCommHelloCloseForError pins P2-8: auth failures (401/403) close 4401 so
// clients re-login; internal errors (500/503) close 4500 so clients retry
// instead of logging the user out.
func TestCommHelloCloseForError(t *testing.T) {
	cases := []struct {
		status int
		want   websocket.StatusCode
	}{
		{http.StatusUnauthorized, 4401},
		{http.StatusForbidden, 4401},
		{http.StatusInternalServerError, 4500},
		{http.StatusServiceUnavailable, 4500},
	}
	for _, tc := range cases {
		e := apierr.New(tc.status, apierr.CodeInternal, "x")
		got, _ := commHelloCloseForError(e)
		if got != tc.want {
			t.Errorf("status %d close code = %v, want %v", tc.status, got, tc.want)
		}
	}
}
