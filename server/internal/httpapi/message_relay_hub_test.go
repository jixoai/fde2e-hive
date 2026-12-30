package httpapi

import (
	"encoding/json"
	"fmt"
	"strings"
	"testing"
	"time"
)

// TestTradeEventHubRelayBudgets pins the in-memory hub accounting directly:
// per-connection and process-wide relay byte budgets, separate relay/trade-event
// queues, per-account/global in-flight byte reservation and connection limits.
func TestTradeEventHubRelayBudgets(t *testing.T) {
	h := newTradeEventHub()
	conn, ok := h.register("acct-b")
	if !ok {
		t.Fatal("register failed")
	}
	defer h.unregister(conn)

	makeRelay := func(seq int64, payloadBytes int) tradeEventFrame {
		return tradeEventFrame{
			EventName: dmRelayEventName,
			Seq:       seq,
			Topic:     dmRelayTopic,
			From:      "dm:acct-a",
			Data:      json.RawMessage(strings.Repeat("x", payloadBytes)),
			CreatedAt: time.Now().UTC(),
		}
	}
	// Use the real wrapped-frame budget constants: two maximum wrapped frames
	// (6MiB client frame + 512B envelope overhead) fit per connection and
	// process-wide; a third is DROPPED even though the 8-slot queue has room.
	maxFrame := int64(dmRelayMaxFrameBytes + dmRelayEnvelopeOverhead)
	if !h.deliverRelay("acct-b", makeRelay(1, int(maxFrame))) {
		t.Fatal("first max relay frame should be accepted")
	}
	if !h.deliverRelay("acct-b", makeRelay(2, int(maxFrame))) {
		t.Fatal("second max relay frame should be accepted")
	}
	if h.deliverRelay("acct-b", makeRelay(3, int(maxFrame))) {
		t.Fatal("third max relay frame should be DROPPED by byte budget")
	}
	if got := h.relayQueuedTotal.Load(); got != 2*maxFrame {
		t.Fatalf("global relay queued bytes = %d, want %d", got, 2*maxFrame)
	}
	// Bytes stay charged until the SSE writer RELEASES AFTER WRITE: dequeueing
	// alone must not free the budget.
	first := <-conn.relayFrames
	if h.deliverRelay("acct-b", makeRelay(4, int(maxFrame))) {
		t.Fatal("dequeued-but-not-yet-written frame must stay charged; next frame must be DROPPED")
	}
	h.releaseRelayQueuedBytes(conn, first)
	if !h.deliverRelay("acct-b", makeRelay(4, int(maxFrame))) {
		t.Fatal("relay frame after release-after-write should be accepted")
	}

	// The trade-event queue is independent: while the relay byte budget is at
	// its cap, a persisted trade-event still enqueues and is not dropped.
	ev := tradeEventFrame{Seq: 42, Topic: "account:acct-b", Data: json.RawMessage(`{"ok":true}`), CreatedAt: time.Now().UTC()}
	h.deliver("acct-b", ev)
	select {
	case got := <-conn.frames:
		if got.Seq != 42 {
			t.Fatalf("trade-event seq = %d, want 42", got.Seq)
		}
		h.deliver("acct-b", tradeEventFrame{Seq: 43, Topic: "account:acct-b", Data: json.RawMessage(`{"ok":true}`)})
		got2 := <-conn.frames
		if got2.Seq != 43 {
			t.Fatalf("trade-event seq = %d, want 43", got2.Seq)
		}
		// Release both frames AFTER simulated writes.
		h.releaseQueuedBytes(conn, got)
		h.releaseQueuedBytes(conn, got2)
	default:
		t.Fatal("trade-event was dropped when relay queue was full (queues must be independent)")
	}

	// Drain relay frames and release after simulated writes.
	for len(conn.relayFrames) > 0 {
		f := <-conn.relayFrames
		h.releaseRelayQueuedBytes(conn, f)
	}
	if conn.relayQueuedBytes.Load() != 0 || h.relayQueuedTotal.Load() != 0 {
		t.Fatalf("relay accounting after drain = conn %d total %d, want 0/0", conn.relayQueuedBytes.Load(), h.relayQueuedTotal.Load())
	}
	// relay queue depth cap (8 slots) still drops once full with tiny frames.
	for i := 0; i < dmRelayQueueSlots; i++ {
		if !h.deliverRelay("acct-b", makeRelay(int64(10+i), 1)) {
			t.Fatalf("small relay frame %d should fit queue depth", i)
		}
	}
	if h.deliverRelay("acct-b", makeRelay(99, 1)) {
		t.Fatal("relay frame beyond queue depth should be DROPPED")
	}
	for len(conn.relayFrames) > 0 {
		f := <-conn.relayFrames
		h.releaseRelayQueuedBytes(conn, f)
	}

	// Global queue budget across connections: two maximum frames are already
	// process-wide; a second connection on another account cannot accept a
	// third max frame until one is released/written.
	conn2, ok := h.register("acct-c")
	if !ok {
		t.Fatal("register second account failed")
	}
	defer h.unregister(conn2)
	if !h.deliverRelay("acct-b", makeRelay(20, int(maxFrame))) {
		t.Fatal("first max frame across accounts should fit")
	}
	if !h.deliverRelay("acct-c", makeRelay(21, int(maxFrame))) {
		t.Fatal("second max frame (other account) should fit global budget")
	}
	if h.deliverRelay("acct-c", makeRelay(22, int(maxFrame))) {
		t.Fatal("third max frame process-wide should be DROPPED by global budget")
	}
	// Simulate writers draining and releasing both.
	for _, c := range []*tradeEventConn{conn, conn2} {
		for len(c.relayFrames) > 0 {
			f := <-c.relayFrames
			h.releaseRelayQueuedBytes(c, f)
		}
	}
	if got := h.relayQueuedTotal.Load(); got != 0 {
		t.Fatalf("global relay queued bytes after drain = %d, want 0", got)
	}

	// In-flight byte reservation: per-account cap 2x max wrapped frame, global
	// cap 2x max wrapped frame (same formula as the real handler).
	if !h.reserveRelay("acct-x", maxFrame) || !h.reserveRelay("acct-x", maxFrame) {
		t.Fatal("two max-frame reservations for one account should fit the per-account cap")
	}
	if h.reserveRelay("acct-x", maxFrame) {
		t.Fatal("third max-frame reservation for one account should be rejected")
	}
	// Global in-flight cap is also 2x max frame: other accounts are blocked
	// until acct-x releases.
	if h.reserveRelay("acct-y", maxFrame) {
		t.Fatal("global in-flight cap should reject another max-frame reservation")
	}
	h.releaseRelay("acct-x", maxFrame)
	if !h.reserveRelay("acct-y", maxFrame) {
		t.Fatal("released bytes should be reservable by another account")
	}
	h.releaseRelay("acct-x", maxFrame)
	h.releaseRelay("acct-y", maxFrame)
	if h.inFlightTotal != 0 || len(h.inFlightByAccount) != 0 {
		t.Fatalf("in-flight accounting not empty after full release: total=%d map=%v", h.inFlightTotal, h.inFlightByAccount)
	}
}

// TestTradeEventHubDeliverByteBudget verifies the persisted trade-event queue
// also has per-connection and process-wide byte budgets (drops rather than
// growing unbounded) and that queued bytes stay charged until release-after-write.
func TestTradeEventHubDeliverByteBudget(t *testing.T) {
	h := newTradeEventHub()
	conn, ok := h.register("acct-b")
	if !ok {
		t.Fatal("register failed")
	}
	defer h.unregister(conn)
	chunk := 4 << 20
	for i := 0; i < 5; i++ { // 5 x 4MB = 20MB > 8MB per-connection/global budget
		h.deliver("acct-b", tradeEventFrame{Seq: int64(i + 1), Topic: "account:acct-b", Data: json.RawMessage(strings.Repeat("y", chunk))})
	}
	if queued := conn.queuedBytes.Load(); queued > tradeConnMaxQueuedBytes {
		t.Fatalf("queued trade-event bytes = %d, exceeds cap %d", queued, tradeConnMaxQueuedBytes)
	}
	if len(conn.frames) != 2 {
		t.Fatalf("queued trade-event frames = %d, want 2 (8MB / 4MB cap)", len(conn.frames))
	}
	// Dequeueing without releasing keeps the budget charged: the new frame
	// (which would push 12MB > 8MB) is dropped.
	first := <-conn.frames
	h.deliver("acct-b", tradeEventFrame{Seq: 99, Topic: "account:acct-b", Data: json.RawMessage(strings.Repeat("y", chunk))})
	if len(conn.frames) != 1 {
		t.Fatalf("queued after blocked dequeue = %d, want 1 (dequeued frame still charged)", len(conn.frames))
	}
	// After release-after-write the new frame fits again (4MB + 4MB = 8MB).
	h.releaseQueuedBytes(conn, first)
	h.deliver("acct-b", tradeEventFrame{Seq: 100, Topic: "account:acct-b", Data: json.RawMessage(strings.Repeat("y", chunk))})
	if len(conn.frames) != 2 {
		t.Fatalf("queued after release = %d, want 2", len(conn.frames))
	}
}

// TestTradeEventHubConnectionLimits verifies per-account and process-wide SSE
// connection caps (caller answers 429).
func TestTradeEventHubConnectionLimits(t *testing.T) {
	h := newTradeEventHub()
	var conns []*tradeEventConn
	for i := 0; i < tradeEventMaxConnsPerAccount; i++ {
		c, ok := h.register("acct-a")
		if !ok {
			t.Fatalf("connection %d within per-account cap should be accepted", i)
		}
		conns = append(conns, c)
	}
	if _, ok := h.register("acct-a"); ok {
		t.Fatalf("per-account cap %d should reject the next connection", tradeEventMaxConnsPerAccount)
	}
	// Other accounts share the process-wide cap.
	filled := len(conns)
	for i := 0; i < tradeEventMaxConnsTotal-filled; i++ {
		c, ok := h.register(fmt.Sprintf("acct-%d", i))
		if !ok {
			t.Fatalf("connection %d within process cap should be accepted", i)
		}
		conns = append(conns, c)
	}
	if _, ok := h.register("acct-overflow"); ok {
		t.Fatalf("process cap %d should reject the next connection", tradeEventMaxConnsTotal)
	}
	// Releasing one connection frees a slot.
	h.unregister(conns[0])
	if c, ok := h.register("acct-overflow"); !ok {
		t.Fatal("slot freed by unregister should be reusable")
	} else {
		conns[0] = c
	}
	for _, c := range conns {
		h.unregister(c)
	}
}

// TestTradeEventHubUnregisterReleasesQueuedBytes verifies queued frames on a
// closing connection return their bytes to the per-connection and global budgets.
func TestTradeEventHubUnregisterReleasesQueuedBytes(t *testing.T) {
	h := newTradeEventHub()
	conn, _ := h.register("acct-b")
	h.deliverRelay("acct-b", tradeEventFrame{EventName: dmRelayEventName, Seq: 1, Data: json.RawMessage(strings.Repeat("x", 1000))})
	h.deliver("acct-b", tradeEventFrame{Seq: 2, Data: json.RawMessage(strings.Repeat("y", 500))})
	if h.relayQueuedTotal.Load() != 1000 || h.tradeQueuedTotal.Load() != 500 {
		t.Fatalf("queued before unregister: relay=%d trade=%d", h.relayQueuedTotal.Load(), h.tradeQueuedTotal.Load())
	}
	h.unregister(conn)
	if h.relayQueuedTotal.Load() != 0 || h.tradeQueuedTotal.Load() != 0 ||
		conn.relayQueuedBytes.Load() != 0 || conn.queuedBytes.Load() != 0 {
		t.Fatalf("queued after unregister: relay=%d trade=%d connRelay=%d connTrade=%d",
			h.relayQueuedTotal.Load(), h.tradeQueuedTotal.Load(), conn.relayQueuedBytes.Load(), conn.queuedBytes.Load())
	}
}
