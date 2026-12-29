package httpapi

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
)

// TestTradeEventHubRelayBudgets pins the in-memory hub accounting directly:
// per-connection relay byte budget, separate relay/trade-event queues, and
// per-account/global in-flight byte reservation.
func TestTradeEventHubRelayBudgets(t *testing.T) {
	h := newTradeEventHub()
	conn := h.register("acct-b")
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
	// ~6MB payloads: 6+6=12MB fits the 16MB per-connection relay budget; the
	// third (18MB) is dropped, even though the 8-slot relay queue has room.
	big := 6 << 20
	if !h.deliverRelay("acct-b", makeRelay(1, big)) {
		t.Fatal("first 6MB relay frame should be accepted")
	}
	if !h.deliverRelay("acct-b", makeRelay(2, big)) {
		t.Fatal("second 6MB relay frame should be accepted")
	}
	if h.deliverRelay("acct-b", makeRelay(3, big)) {
		t.Fatal("third 6MB relay frame should be DROPPED by byte budget")
	}
	// Draining one relay frame frees bytes so the next frame fits again.
	first := <-conn.relayFrames
	h.releaseRelayQueuedBytes(conn, first)
	if !h.deliverRelay("acct-b", makeRelay(4, big)) {
		t.Fatal("relay frame after freeing bytes should be accepted")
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
		h.releaseQueuedBytes(conn, got)
	default:
		t.Fatal("trade-event was dropped when relay queue was full (queues must be independent)")
	}

	// Drain the remaining big frame(s) before testing the slot-depth cap.
	for len(conn.relayFrames) > 0 {
		f := <-conn.relayFrames
		h.releaseRelayQueuedBytes(conn, f)
	}
	if conn.relayQueuedBytes.Load() != 0 {
		t.Fatalf("relay byte accounting = %d after draining, want 0", conn.relayQueuedBytes.Load())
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

	// In-flight byte reservation: per-account cap 12MB (two 6MB frames), global
	// cap 24MB.
	if !h.reserveRelay("acct-x", 6<<20) || !h.reserveRelay("acct-x", 6<<20) {
		t.Fatal("two 6MB reservations for one account should fit the 12MB cap")
	}
	if h.reserveRelay("acct-x", 6<<20) {
		t.Fatal("third 6MB reservation for one account should be rejected")
	}
	// Other accounts can still reserve up to the global 24MB cap.
	if !h.reserveRelay("acct-y", 6<<20) || !h.reserveRelay("acct-z", 6<<20) {
		t.Fatal("reservations for other accounts should fit the 24MB global cap")
	}
	if h.reserveRelay("acct-w", 6<<20) {
		t.Fatal("global in-flight cap should reject a fourth 6MB reservation")
	}
	h.releaseRelay("acct-x", 6<<20)
	if !h.reserveRelay("acct-x", 6<<20) {
		t.Fatal("released bytes should be reservable again")
	}
	h.releaseRelay("acct-x", 12<<20)
	h.releaseRelay("acct-y", 6<<20)
	h.releaseRelay("acct-z", 6<<20)
	if h.inFlightTotal != 0 || len(h.inFlightByAccount) != 0 {
		t.Fatalf("in-flight accounting not empty after full release: total=%d map=%v", h.inFlightTotal, h.inFlightByAccount)
	}
}

// TestTradeEventHubDeliverByteBudget verifies the persisted trade-event queue
// also has a byte budget (drops rather than growing unbounded).
func TestTradeEventHubDeliverByteBudget(t *testing.T) {
	h := newTradeEventHub()
	conn := h.register("acct-b")
	defer h.unregister(conn)
	chunk := 4 << 20
	for i := 0; i < 5; i++ { // 5 x 4MB = 20MB > 16MB budget
		h.deliver("acct-b", tradeEventFrame{Seq: int64(i + 1), Topic: "account:acct-b", Data: json.RawMessage(strings.Repeat("y", chunk))})
	}
	if queued := conn.queuedBytes.Load(); queued > tradeConnMaxQueuedBytes {
		t.Fatalf("queued trade-event bytes = %d, exceeds cap %d", queued, tradeConnMaxQueuedBytes)
	}
	if len(conn.frames) != 4 {
		t.Fatalf("queued trade-event frames = %d, want 4 (fifth over byte budget dropped)", len(conn.frames))
	}
}
