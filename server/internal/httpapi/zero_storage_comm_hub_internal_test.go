package httpapi

import (
	"bytes"
	"context"
	"crypto/mldsa"
	"crypto/sha3"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"sync"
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
	// Enqueue in 4MiB chunks: the per-account (13MiB) budget admits 3 chunks
	// across the 4 connections and rejects the 4th.
	chunk := make([]byte, commMaxQueuedBytesPerConn/2)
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
	if _, code := hub.dispatchHostRequest(context.Background(), "host-acct", "new-req", []byte(`{}`), time.Second, nil); code != "BUSY" {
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

// TestCommPreauthInboundAndQueueInvariants covers the round-2 memory/state
// invariants directly:
//   - pre-auth caps (global/per-IP);
//   - inbound budget charge/release and large-slot accounting;
//   - enqueue racing signalClosed never leaks queued bytes (P2-N7);
//   - validateChannelFrame rejects extreme ts (P2-N6);
//   - rollbackTransition refuses when another pending owns pendingBy and
//     isPendingOwner guards confirm (P2-N2).
func TestCommPreauthInboundAndQueueInvariants(t *testing.T) {
	hub := newCommHub()
	// Pre-auth per-IP cap 32.
	for i := 0; i < commMaxPreauthPerIP; i++ {
		if !hub.acquirePreauth("203.0.113.7") {
			t.Fatalf("preauth %d should be allowed", i)
		}
	}
	if hub.acquirePreauth("203.0.113.7") {
		t.Error("preauth over per-IP cap must be rejected")
	}
	if !hub.acquirePreauth("203.0.113.8") {
		t.Error("other IP must still be allowed below global cap")
	}
	for i := 2; i < 20 && len(hub.preauthByIP) >= 0; i++ {
		for j := 0; j < commMaxPreauthPerIP; j++ {
			if total, _ := hub.preauthCounts("203.0.113.7"); total >= commMaxPreauthTotal {
				break
			}
			hub.acquirePreauth(fmt.Sprintf("198.51.100.%d", i))
		}
		if total, _ := hub.preauthCounts("203.0.113.7"); total >= commMaxPreauthTotal {
			break
		}
	}
	if got, _ := hub.preauthCounts("203.0.113.7"); got != commMaxPreauthTotal {
		t.Fatalf("preauth total = %d, want %d", got, commMaxPreauthTotal)
	}
	if hub.acquirePreauth("192.0.2.99") {
		t.Error("preauth over global cap must be rejected")
	}
	// Release returns counts.
	for i := 0; i < commMaxPreauthPerIP; i++ {
		hub.releasePreauth("203.0.113.7")
	}
	if got, byIP := hub.preauthCounts("203.0.113.7"); byIP != 0 || got != commMaxPreauthTotal-commMaxPreauthPerIP {
		t.Errorf("preauth after release = total %d ip %d", got, byIP)
	}
	// Drain remaining preauth so the hub starts clean for budget checks.
	hub.mu.Lock()
	hub.preauthTotal = 0
	hub.preauthByIP = map[string]int{}
	hub.mu.Unlock()

	// Inbound large slots: only commMaxInboundSlots concurrent large reads.
	for i := 0; i < commMaxInboundSlots; i++ {
		if !hub.acquireInboundLarge(1 << 20) {
			t.Fatalf("large slot %d should be available", i)
		}
	}
	if hub.acquireInboundLarge(1 << 20) {
		t.Error("third large slot must be rejected")
	}
	hub.releaseInboundLarge(1 << 20)
	if !hub.acquireInboundLarge(1 << 20) {
		t.Error("released large slot should be reusable")
	}
	hub.releaseInboundLarge(1 << 20)
	// Small sizes never consume a large slot.
	for i := 0; i < commMaxInboundSlots+4; i++ {
		if !hub.acquireInboundLarge(1024) {
			t.Fatalf("small acquire %d should be a no-op", i)
		}
		hub.releaseInboundLarge(1024)
	}

	// Inbound byte budget: charge up to the inbound cap (20MiB), extra fails,
	// release restores.
	ok, rel1 := hub.chargeInbound(commMaxInboundBytes/2, 0)
	if !ok {
		t.Fatal("first half charge failed")
	}
	ok, rel2 := hub.chargeInbound(commMaxInboundBytes/2, 0)
	if !ok {
		t.Fatal("second half charge failed")
	}
	if hub.inboundUsed() != commMaxInboundBytes {
		t.Errorf("inbound used = %d, want %d", hub.inboundUsed(), commMaxInboundBytes)
	}
	if ok, _ := hub.chargeInbound(1, 0); ok {
		t.Error("charge over budget must fail")
	}
	// Over-cap single charge fails immediately.
	if ok, _ := hub.chargeInbound(commMaxInboundBytes+1, 10); ok {
		t.Error("single charge over cap must fail")
	}
	rel1()
	rel2()
	if hub.inboundUsed() != 0 {
		t.Errorf("inbound used after release = %d, want 0", hub.inboundUsed())
	}
	// Combined inbound+queued cap (commMaxMemBytes): with the inbound budget
	// full (20MiB), queue charges up to the shared 25MiB cap still fit and the
	// next byte is refused.
	ok, relAll := hub.chargeInbound(commMaxInboundBytes, 0)
	if !ok {
		t.Fatal("full inbound charge failed")
	}
	qconn := &commConn{accountID: "acct-memcap", hub: hub, send: make(chan []byte, 4), closed: make(chan struct{})}
	fit := commMaxMemBytes - commMaxInboundBytes
	if fit > commMaxQueuedBytesPerAccount {
		fit = commMaxQueuedBytesPerAccount
	}
	if !qconn.enqueue(make([]byte, fit)) {
		t.Errorf("queue charge of %d within shared cap must fit", fit)
	}
	if qconn.enqueue(make([]byte, 1024)) {
		t.Error("queue charge over shared memory cap must be rejected")
	}
	// Drain the queue then release the inbound charge.
	for len(qconn.send) > 0 {
		pp := <-qconn.send
		qconn.dequeue(pp)
	}
	relAll()
	if total, acct := hub.queuedBytes("acct-memcap"); total != 0 || acct != 0 {
		t.Errorf("queued after drain = %d/%d, want 0/0", total, acct)
	}

	// P2-N7: if signalClosed runs while enqueue is blocked... enqueue holds
	// queueMu across the send; after signalClosed the enqueue must fail and
	// leave no queued bytes. Simulate by closing first, then enqueuing.
	conn := &commConn{accountID: "acct-q", hub: hub, send: make(chan []byte, 2), closed: make(chan struct{})}
	conn.signalClosed()
	if conn.enqueue([]byte("payload")) {
		t.Error("enqueue after signalClosed must fail")
	}
	if total, acct := hub.queuedBytes("acct-q"); total != 0 || acct != 0 {
		t.Errorf("queued bytes leaked after closed enqueue: %d/%d", total, acct)
	}
	// unregister with a buffered send queue releases all bytes.
	conn2 := &commConn{accountID: "acct-q2", hub: hub, send: make(chan []byte, 2), closed: make(chan struct{})}
	if !hub.register(conn2) {
		t.Fatal("register conn2")
	}
	if !conn2.enqueue([]byte("aa")) || !conn2.enqueue([]byte("bb")) {
		t.Fatal("enqueue conn2")
	}
	hub.unregister(conn2)
	if total, acct := hub.queuedBytes("acct-q2"); total != 0 || acct != 0 {
		t.Errorf("queued bytes after unregister = %d/%d, want 0/0", total, acct)
	}

	// P2-N6: overflow-safe ts window.
	key := newCommSignKeyForInternal(t)
	channel := key.channelIDForInternal(t)
	payload := []byte(`{"x":1}`)
	for _, ts := range []int64{-9223372036854775808, 9223372036854775807, 0, 1} {
		canonical := "fde2e-channel-v1\n" + channel + "\n1\n" + fmt.Sprintf("%d", ts) + "\n" +
			base64.RawURLEncoding.EncodeToString(mldsaSHA3(payload))
		sig, err := key.priv.Sign(nil, []byte(canonical), nil)
		if err != nil {
			t.Fatalf("sign: %v", err)
		}
		raw, _ := json.Marshal(map[string]any{
			"v": 1, "channel": channel, "seq": 1, "ts": ts,
			"payload":    json.RawMessage(payload),
			"signPubKey": key.pub,
			"sig":        base64.RawURLEncoding.EncodeToString(sig),
		})
		if _, code := validateChannelFrame(raw, time.Now(), channel); code != "E_VALIDATION" {
			t.Errorf("extreme ts=%d code = %q, want E_VALIDATION", ts, code)
		}
	}

	// P2-N2: rollbackTransition refuses when another pending owns pendingBy.
	store := newPointsIntentStore()
	now := time.Now()
	mk := func(id, key string, at time.Time) *pointsIntent {
		return &pointsIntent{ID: id, Kind: "transfer", Status: "pending", FromAccountID: "acct-a",
			ToAccountID: "acct-b", AmountCents: 1, CreatedAt: at, ExpiresAt: at.Add(time.Hour), idempotencyKey: key}
	}
	if _, _, code := store.create(mk("i1", "k1", now)); code != "" {
		t.Fatalf("create i1: %s", code)
	}
	if _, code := store.transitionPending("i1", "acct-a", "cancelled", now); code != "" {
		t.Fatalf("cancel i1: %s", code)
	}
	if _, _, code := store.create(mk("i2", "k2", now.Add(time.Second))); code != "" {
		t.Fatalf("create i2: %s", code)
	}
	if store.rollbackTransition("i1", "acct-a", "pending") {
		t.Error("rollbackTransition must refuse while i2 owns pendingBy")
	}
	if got, _ := store.get("i1"); got.Status != "cancelled" {
		t.Errorf("i1 status after refused rollback = %q, want cancelled", got.Status)
	}
	if store.isPendingOwner("acct-a", "i1") {
		t.Error("i1 must not be pending owner while i2 is pending")
	}
	if !store.isPendingOwner("acct-a", "i2") {
		t.Error("i2 should be pending owner")
	}
	// When no other pending exists, rollback succeeds and restores ownership.
	if _, code := store.transitionPending("i2", "acct-a", "cancelled", now); code != "" {
		t.Fatalf("cancel i2: %s", code)
	}
	if !store.rollbackTransition("i1", "acct-a", "pending") {
		t.Error("rollbackTransition should succeed with pendingBy free")
	}
	if !store.isPendingOwner("acct-a", "i1") {
		t.Error("i1 should own pendingBy after rollback")
	}
}

// --- internal signing helpers (separate from the httpapi_test package ones) ---

type internalCommKey struct {
	pub  string
	priv *mldsa.PrivateKey
}

func newCommSignKeyForInternal(t *testing.T) internalCommKey {
	t.Helper()
	priv, err := mldsa.GenerateKey(mldsa.MLDSA65())
	if err != nil {
		t.Fatalf("mldsa generate: %v", err)
	}
	return internalCommKey{pub: base64.RawURLEncoding.EncodeToString(priv.PublicKey().Bytes()), priv: priv}
}

func (k internalCommKey) channelIDForInternal(t *testing.T) string {
	t.Helper()
	raw, err := base64.RawURLEncoding.DecodeString(k.pub)
	if err != nil {
		t.Fatalf("decode pub: %v", err)
	}
	sum := sha3.Sum256(raw)
	return base64.RawURLEncoding.EncodeToString(sum[:])
}

func mldsaSHA3(b []byte) []byte {
	sum := sha3.Sum256(b)
	return sum[:]
}

// TestHostResponseLimiterCaseInsensitiveFallback is covered by commHandleFrame
// behavior tests; this internal test pins publishWrapCharge accounting.
func TestPublishWrapChargeBySubscriberKinds(t *testing.T) {
	const frameLen = 5 << 20
	if got := publishWrapCharge(frameLen, false, false); got != 0 {
		t.Errorf("no subscribers charge = %d, want 0", got)
	}
	if got := publishWrapCharge(frameLen, true, false); got != int64(frameLen+40) {
		t.Errorf("WS-only charge = %d, want %d", got, frameLen+40)
	}
	if got := publishWrapCharge(frameLen, false, true); got != int64(frameLen+16) {
		t.Errorf("SSE-only charge = %d, want %d", got, frameLen+16)
	}
	if got := publishWrapCharge(frameLen, true, true); got != int64(2*frameLen+56) {
		t.Errorf("WS+SSE charge = %d, want %d", got, 2*frameLen+56)
	}
	// Worst-case heap math: a 6.06MiB read charge + WS wrap + SSE wrap must fit
	// on top of a read charge within commMaxInboundBytes and commMaxMemBytes.
	readCharge := int64(commMaxMessageBytes)
	wrapBoth := publishWrapCharge(commMaxFrameBytes, true, true)
	if readCharge+wrapBoth > commMaxMemBytes {
		t.Errorf("6MiB broadcast peak %d exceeds commMaxMemBytes %d", readCharge+wrapBoth, commMaxMemBytes)
	}
	// A 5.8MiB frame read charge + WS/SSE wraps must fit the inbound budget.
	nearCap := int64(5*1024*1024 + 820*1024)
	if nearCap+publishWrapCharge(int(nearCap), true, true) > commMaxInboundBytes {
		t.Errorf("5.8MiB broadcast %d exceeds inbound budget %d", nearCap+publishWrapCharge(int(nearCap), true, true), commMaxInboundBytes)
	}
	// 2x 6MiB reads (2 slots) must fit the inbound budget.
	if 2*readCharge > commMaxInboundBytes {
		t.Errorf("two large reads %d exceed inbound budget %d", 2*readCharge, commMaxInboundBytes)
	}
}

// TestCommReadInboundMessageBudget pins P1-N5 / P2-N11 / P2-N21: the inbound
// read helper charges before allocating, reads the rear part directly into the
// single buffer, releases idempotently, and refuses (E_BUSY, no allocation)
// when the budget/slots are exhausted; the budget returns to zero after use.
func TestCommReadInboundMessageBudget(t *testing.T) {
	hub := newCommHub()
	a := &api{commHub: hub}

	// Small message: charged 64KiB transiently, then released -> 0.
	small := []byte(`{"type":"relay","reqId":"1","frame":{"x":1}}`)
	data, release, largeSlot, code := a.commReadInboundMessage(bytes.NewReader(small))
	if code != "" || string(data) != string(small) || largeSlot {
		t.Fatalf("small read = (%q, %q, slot=%v), want full message without large slot", data, code, largeSlot)
	}
	if used := hub.inboundUsed(); used != commLargeFrameThreshold {
		t.Errorf("inbound used during small frame = %d, want %d", used, commLargeFrameThreshold)
	}
	release()
	release() // idempotent (sync.Once): must not double-release slot/bytes
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used after small release = %d, want 0", used)
	}
	// Repeating release did not corrupt the budget: another charge still works.
	ok, rel := hub.chargeInbound(commLargeFrameThreshold, 0)
	if !ok {
		t.Fatal("charge after double release failed")
	}
	rel()

	// Large message: charged commMaxMessageBytes while reading; data exact.
	large := make([]byte, commLargeFrameThreshold+200*1024)
	for i := range large {
		large[i] = 'a'
	}
	large[0], large[len(large)-1] = '{', '}'
	data, release, largeSlot, code = a.commReadInboundMessage(bytes.NewReader(large))
	if code != "" || len(data) != len(large) || data[0] != '{' || data[len(data)-1] != '}' || !largeSlot {
		t.Fatalf("large read len=%d code=%q slot=%v", len(data), code, largeSlot)
	}
	if used := hub.inboundUsed(); used != commMaxMessageBytes {
		t.Errorf("inbound used during large frame = %d, want %d", used, commMaxMessageBytes)
	}
	release()
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used after large release = %d, want 0", used)
	}

	// Budget exhausted: helper drains and returns E_BUSY without retaining
	// any charge or slot.
	ok, hold := hub.chargeInbound(commMaxInboundBytes, 0)
	if !ok {
		t.Fatal("fill inbound budget")
	}
	data, release, largeSlot, code = a.commReadInboundMessage(bytes.NewReader(large))
	if code != "E_BUSY" || data != nil || release != nil || largeSlot {
		t.Errorf("read with full budget = (len %d, code %q slot=%v), want E_BUSY", len(data), code, largeSlot)
	}
	hold()
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used after E_BUSY = %d, want 0", used)
	}
	// Both large slots held: small message still readable (only 64KiB charge).
	for i := 0; i < commMaxInboundSlots; i++ {
		if !hub.acquireInboundLarge(1 << 20) {
			t.Fatalf("acquire large slot %d", i)
		}
	}
	data, release, largeSlot, code = a.commReadInboundMessage(bytes.NewReader(small))
	if code != "" || string(data) != string(small) {
		t.Errorf("small read with all large slots held = (%q,%q), want ok", string(data), code)
	}
	release()
	// Large message with all large slots held -> E_BUSY, drained, no charge.
	data, release, largeSlot, code = a.commReadInboundMessage(bytes.NewReader(large))
	if code != "E_BUSY" || data != nil || largeSlot {
		t.Errorf("large read with slots held = (%d,%q slot=%v), want E_BUSY", len(data), code, largeSlot)
	}
	for i := 0; i < commMaxInboundSlots; i++ {
		hub.releaseInboundLarge(1 << 20)
	}
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used at test end = %d, want 0", used)
	}

	// Message over commMaxMessageBytes -> E_VALIDATION and no leaked charge.
	tooBig := make([]byte, commMaxMessageBytes+10)
	for i := range tooBig {
		tooBig[i] = 'b'
	}
	_, _, largeSlot, code = a.commReadInboundMessage(bytes.NewReader(tooBig))
	if code != "E_VALIDATION" || largeSlot {
		t.Errorf("oversize read code = %q slot=%v, want E_VALIDATION", code, largeSlot)
	}
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used after oversize = %d, want 0", used)
	}
}

// TestCommHostResponseReusesReadSlot pins P1-N6 at the unit level: a heavy
// host.response handler reuses the large-read slot the read loop already holds
// (largeSlot=true) instead of acquiring a second one, so two concurrent heavy
// responses (2 slots total) and a heavy response while another slot is held by
// a concurrent large relay frame both resolve ok; the decoded body charge is
// still applied and the budget returns to zero after.
func TestCommHostResponseReusesReadSlot(t *testing.T) {
	hub := newCommHub()
	a := &api{commHub: hub, cfg: Config{}}
	a.commGateSlotsLarge = make(chan struct{}, 1)

	makeResp := func(reqID string, payloadBytes int) []byte {
		body := make([]byte, payloadBytes)
		for i := range body {
			body[i] = 'x'
		}
		enc := base64.StdEncoding.EncodeToString(body)
		raw, _ := json.Marshal(map[string]any{
			"type": "host.response", "reqId": reqID, "status": 200,
			"headers": map[string]any{"Content-Type": "application/json"}, "bodyBase64": enc,
		})
		return raw
	}

	// Register a pending host request that we can resolve and inspect.
	startPending := func(reqID, accountID string) chan hostResult {
		ch := make(chan hostResult, 1)
		hub.mu.Lock()
		hub.pendingHost[reqID] = commPendingHost{accountID: accountID, resp: ch}
		hub.mu.Unlock()
		return ch
	}

	// Case 1: two concurrent heavy responses, each holding its own read-loop
	// slot (simulating two WS connections whose read loops acquired a slot).
	resp1 := makeResp("req-1", 300*1024)
	resp2 := makeResp("req-2", 300*1024)
	ch1 := startPending("req-1", "acct-1")
	ch2 := startPending("req-2", "acct-2")
	ok, relRead1 := hub.chargeInbound(commMaxMessageBytes, 0)
	if !ok {
		t.Fatal("read charge 1")
	}
	if !hub.acquireInboundLarge(commMaxMessageBytes) {
		t.Fatal("read slot 1")
	}
	ok, relRead2 := hub.chargeInbound(commMaxMessageBytes, 0)
	if !ok {
		t.Fatal("read charge 2")
	}
	if !hub.acquireInboundLarge(commMaxMessageBytes) {
		t.Fatal("read slot 2")
	}
	// Both large slots are now held by the two read loops (simulated). The
	// handlers must run sequentially behind commGateLarge and reuse the slot.
	var wg sync.WaitGroup
	wg.Add(2)
	go func() {
		defer wg.Done()
		a.commHandleHostResponse("acct-1", resp1, true)
	}()
	go func() {
		defer wg.Done()
		a.commHandleHostResponse("acct-2", resp2, true)
	}()
	wg.Wait()
	for i, ch := range []chan hostResult{ch1, ch2} {
		select {
		case res := <-ch:
			if res.bad {
				t.Errorf("case1 response %d = bad, want ok", i)
			}
			if len(res.body) != 300*1024 {
				t.Errorf("case1 response %d body len = %d, want %d", i, len(res.body), 300*1024)
			}
			if res.release != nil {
				res.release()
			}
		default:
			t.Errorf("case1 response %d not delivered", i)
		}
	}
	// Heavy responses charged their decoded size against the inbound budget
	// (still held by the read-loop charges) and the release returned them; the
	// budget then returns to zero after the read-loop releases run.
	if used := hub.inboundUsed(); used != 2*commMaxMessageBytes {
		t.Errorf("inbound used after heavy responses + read slots = %d, want %d", used, 2*commMaxMessageBytes)
	}
	relRead1()
	relRead2()
	// Simulate the read loop's combined release (bytes + large slot).
	hub.releaseInboundLarge(commMaxMessageBytes)
	hub.releaseInboundLarge(commMaxMessageBytes)
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used after read releases = %d, want 0", used)
	}
	// Large slots are both free again.
	if !hub.acquireInboundLarge(commMaxMessageBytes) || !hub.acquireInboundLarge(commMaxMessageBytes) {
		t.Error("large slots not returned after heavy responses")
	}
	hub.releaseInboundLarge(commMaxMessageBytes)
	hub.releaseInboundLarge(commMaxMessageBytes)

	// Case 2: one other connection holds a large slot (a concurrent large relay
	// read). The heavy response still reuses its own read-loop slot.
	if !hub.acquireInboundLarge(commMaxMessageBytes) {
		t.Fatal("other large slot")
	}
	resp3 := makeResp("req-3", 300*1024)
	ch3 := startPending("req-3", "acct-3")
	ok, relRead3 := hub.chargeInbound(commMaxMessageBytes, 0)
	if !ok {
		t.Fatal("read charge 3")
	}
	if !hub.acquireInboundLarge(commMaxMessageBytes) {
		t.Fatal("read slot 3")
	}
	a.commHandleHostResponse("acct-3", resp3, true)
	select {
	case res := <-ch3:
		if res.bad || len(res.body) != 300*1024 {
			t.Errorf("case2 response bad=%v len=%d", res.bad, len(res.body))
		}
		if res.release != nil {
			res.release()
		}
	default:
		t.Error("case2 response not delivered")
	}
	relRead3()
	hub.releaseInboundLarge(commMaxMessageBytes) // read-loop slot for req-3
	hub.releaseInboundLarge(commMaxMessageBytes) // other connection's concurrent slot
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used at end = %d, want 0", used)
	}

	// Case 3: a direct caller that did NOT come through the large-read path
	// (largeSlot=false, e.g. a small frame carrying oddly heavy headers) must
	// still acquire its own slot if free; with both slots held it reports bad.
	resp4 := makeResp("req-4", 300*1024)
	ch4 := startPending("req-4", "acct-4")
	a.commHandleHostResponse("acct-4", resp4, false)
	select {
	case res := <-ch4:
		if res.bad || len(res.body) != 300*1024 {
			t.Errorf("case3 (direct) response bad=%v len=%d", res.bad, len(res.body))
		}
		if res.release != nil {
			res.release()
		}
	default:
		t.Error("case3 response not delivered")
	}
	// Slots must be free after the direct call.
	if !hub.acquireInboundLarge(commMaxMessageBytes) || !hub.acquireInboundLarge(commMaxMessageBytes) {
		t.Error("slots leaked by direct heavy response")
	}
	hub.releaseInboundLarge(commMaxMessageBytes)
	hub.releaseInboundLarge(commMaxMessageBytes)
	if used := hub.inboundUsed(); used != 0 {
		t.Errorf("inbound used at end = %d, want 0", used)
	}
}
