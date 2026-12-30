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
	// Pin the REAL wrapped envelope length arithmetic from the production
	// builder: wrap a client frame of exactly dmRelayMaxFrameBytes and use the
	// resulting len(relayData) as the maximum wrapped frame.
	const (
		hubSender = "11111111-2222-3333-4444-555555555555"
		hubTarget = "66666666-7777-8888-9999-aaaaaaaaaaaa"
	)
	rawMaxFrame := `{"type":"dm.message","messageId":"max","data":{"x":"` + strings.Repeat("a", dmRelayMaxFrameBytes-len(`{"type":"dm.message","messageId":"max","data":{"x":""}}`)) + `"}}`
	if len(rawMaxFrame) != dmRelayMaxFrameBytes {
		t.Fatalf("raw max frame = %d, want %d", len(rawMaxFrame), dmRelayMaxFrameBytes)
	}
	wrappedMax, err := buildDMRelayData(hubSender, hubTarget, []byte(rawMaxFrame))
	if err != nil {
		t.Fatalf("build max wrapped relay data: %v", err)
	}
	maxFrame := int64(len(wrappedMax))
	if maxFrame <= dmRelayMaxFrameBytes || maxFrame > dmRelayMaxRelayEnvelopeBytes {
		t.Fatalf("real wrapped max frame %d not within (%d, %d]", maxFrame, dmRelayMaxFrameBytes, dmRelayMaxRelayEnvelopeBytes)
	}
	t.Logf("real wrapped max frame length = %d bytes (frame %d + overhead %d)", maxFrame, len(rawMaxFrame), maxFrame-int64(len(rawMaxFrame)))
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

	// In-flight byte reservation uses the real handler payload size and the
	// per-account/global caps 2x max wrapped frame.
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

// TestTradeEventHubRelayFanoutSharedBytes verifies fan-out accounting: one
// shared Data slice delivered to every connection of the target account is
// charged once per connection counter but once per account/process (the
// backing buffer exists once), so a maximum frame reaches all 4 connections
// and two maximum frames still fit the 2x process/account budgets.
func TestTradeEventHubRelayFanoutSharedBytes(t *testing.T) {
	h := newTradeEventHub()
	var conns []*tradeEventConn
	for i := 0; i < tradeEventMaxConnsPerAccount; i++ {
		c, ok := h.register("acct-fan")
		if !ok {
			t.Fatalf("register fan-out conn %d failed", i)
		}
		conns = append(conns, c)
	}
	defer func() {
		for _, c := range conns {
			h.unregister(c)
		}
	}()
	size := int64(dmRelayMaxRelayEnvelopeBytes)
	frame1 := tradeEventFrame{EventName: dmRelayEventName, Seq: 1, Topic: dmRelayTopic, From: "dm:a", Data: json.RawMessage(strings.Repeat("x", int(size))), CreatedAt: time.Now().UTC()}
	if !h.deliverRelay("acct-fan", frame1) {
		t.Fatal("first max relay frame should be delivered")
	}
	for i, c := range conns {
		if len(c.relayFrames) != 1 {
			t.Fatalf("conn %d queued frames = %d, want 1 (fan-out must reach all connections)", i, len(c.relayFrames))
		}
		if got := c.relayQueuedBytes.Load(); got != size {
			t.Errorf("conn %d queued bytes = %d, want %d", i, got, size)
		}
	}
	if got := h.relayQueuedTotal.Load(); got != size {
		t.Errorf("global relay queued bytes after fan-out = %d, want %d (shared payload counted once)", got, size)
	}
	if got := h.relayQueuedByAccount["acct-fan"]; got != size {
		t.Errorf("per-account relay queued bytes after fan-out = %d, want %d", got, size)
	}
	// Second shared max frame: still fits (2x process/account budget) and
	// reaches all connections; a third is DROPPED on all connections.
	frame2 := tradeEventFrame{EventName: dmRelayEventName, Seq: 2, Topic: dmRelayTopic, From: "dm:a", Data: json.RawMessage(strings.Repeat("y", int(size))), CreatedAt: time.Now().UTC()}
	if !h.deliverRelay("acct-fan", frame2) {
		t.Fatal("second max relay frame should be delivered")
	}
	for i, c := range conns {
		if len(c.relayFrames) != 2 {
			t.Fatalf("conn %d queued frames after second = %d, want 2", i, len(c.relayFrames))
		}
	}
	if got := h.relayQueuedTotal.Load(); got != 2*size {
		t.Errorf("global relay queued bytes after two frames = %d, want %d", got, 2*size)
	}
	frame3 := tradeEventFrame{EventName: dmRelayEventName, Seq: 3, Topic: dmRelayTopic, From: "dm:a", Data: json.RawMessage(strings.Repeat("z", int(size))), CreatedAt: time.Now().UTC()}
	if h.deliverRelay("acct-fan", frame3) {
		t.Fatal("third max relay frame must be DROPPED by the 2x account/process budget")
	}
	for i, c := range conns {
		if len(c.relayFrames) != 2 {
			t.Errorf("conn %d queued frames after dropped third = %d, want 2", i, len(c.relayFrames))
		}
	}
	// Partial fan-out: release one conn's first frame, but the process budget
	// is still full (frame2 on all conns) so frame3 remains dropped until
	// enough references are released; once the second frame is released on
	// all conns the shared entry is gone and frame3 fits again.
	first := <-conns[0].relayFrames
	h.releaseRelayQueuedBytes(conns[0], first)
	if h.deliverRelay("acct-fan", frame3) {
		t.Fatal("frame3 must stay dropped while frame2 occupies the process budget")
	}
	for i, c := range conns {
		for len(c.relayFrames) > 0 {
			f := <-c.relayFrames
			h.releaseRelayQueuedBytes(c, f)
		}
		if i == 0 {
			// conn0's first frame was already released above.
		}
	}
	if h.relayQueuedTotal.Load() != 0 || len(h.relayShared) != 0 {
		t.Fatalf("after drain: relayQueuedTotal=%d shared=%d, want 0/0", h.relayQueuedTotal.Load(), len(h.relayShared))
	}
	if _, ok := h.relayQueuedByAccount["acct-fan"]; ok {
		t.Fatalf("per-account relay accounting not cleared: %v", h.relayQueuedByAccount)
	}
}

// TestTradeEventHubTradeEventFairness verifies a slow account cannot silently
// evict another account's realtime trade-event from the global fair-share
// budget: per-account queued bytes are capped at tradeMaxQueuedBytesPerAccount
// (8MiB), the process total is 16MiB, and shared payloads are charged once
// per account/process.
func TestTradeEventHubTradeEventFairness(t *testing.T) {
	h := newTradeEventHub()
	// Account A has two slow connections and saturates its 8MiB per-account
	// budget with distinct 2MiB payloads (4 payloads x 2MiB; each payload is
	// fan-out to both connections and charged once per account/process).
	connsA := []*tradeEventConn{}
	for i := 0; i < 2; i++ {
		c, ok := h.register("acct-a")
		if !ok {
			t.Fatalf("register acct-a conn %d failed", i)
		}
		connsA = append(connsA, c)
	}
	const chunk = 2 << 20
	accepted := 0
	for i := 0; i < 6; i++ {
		data := json.RawMessage(strings.Repeat("a", chunk))
		h.deliver("acct-a", tradeEventFrame{Seq: int64(i + 1), Topic: "account:acct-a", Data: data})
		if len(connsA[0].frames) > accepted {
			accepted = len(connsA[0].frames)
		}
	}
	if accepted != 4 {
		t.Fatalf("acct-a accepted %d payloads, want 4 (per-account 8MiB cap, shared payload charged once)", accepted)
	}
	if got := h.tradeQueuedByAccount["acct-a"]; got != tradeMaxQueuedBytesPerAccount {
		t.Fatalf("acct-a queued bytes = %d, want %d", got, tradeMaxQueuedBytesPerAccount)
	}
	if got := h.tradeQueuedTotal.Load(); got != tradeMaxQueuedBytesPerAccount {
		t.Fatalf("process trade queued bytes after acct-a saturation = %d, want %d", got, tradeMaxQueuedBytesPerAccount)
	}
	// Innocent account B's small realtime trade-event must still be admitted
	// (8MiB per-account cap leaves half of the 16MiB process budget free).
	connB, ok := h.register("acct-b")
	if !ok {
		t.Fatal("register acct-b failed")
	}
	evB := tradeEventFrame{Seq: 42, Topic: "account:acct-b", Data: json.RawMessage(`{"ok":true}`)}
	h.deliver("acct-b", evB)
	if len(connB.frames) != 1 {
		t.Fatalf("acct-b realtime trade-event dropped while acct-a saturated its own cap (frames=%d)", len(connB.frames))
	}
	// Release B's frame (written); another account C can then use the remaining
	// half of the global budget (8MiB of 16MiB): 4 x 2MiB fit, a 5th is dropped
	// by the 16MiB process cap.
	fB := <-connB.frames
	h.releaseQueuedBytes(connB, fB)
	connC, ok := h.register("acct-c")
	if !ok {
		t.Fatal("register acct-c failed")
	}
	for i := 0; i < 5; i++ {
		h.deliver("acct-c", tradeEventFrame{Seq: int64(100 + i), Topic: "account:acct-c", Data: json.RawMessage(strings.Repeat("c", chunk))})
	}
	if len(connC.frames) != 4 {
		t.Fatalf("acct-c accepted %d payloads, want 4 (remaining global budget 8MiB)", len(connC.frames))
	}
	if got := h.tradeQueuedTotal.Load(); got > tradeMaxQueuedBytesTotal {
		t.Fatalf("process trade queued bytes = %d exceeds cap %d", got, tradeMaxQueuedBytesTotal)
	}
	// Releasing one C frame frees global bytes; a new small frame then fits.
	fC := <-connC.frames
	h.releaseQueuedBytes(connC, fC)
	h.deliver("acct-c", tradeEventFrame{Seq: 200, Topic: "account:acct-c", Data: json.RawMessage(`{"ok":true}`)})
	if len(connC.frames) != 4 {
		t.Fatalf("acct-c frames after release = %d queued, want 4", len(connC.frames))
	}
	// Full drain returns all counters to zero and removes shared entries.
	for _, c := range append(connsA, connB, connC) {
		for len(c.frames) > 0 {
			f := <-c.frames
			h.releaseQueuedBytes(c, f)
		}
		h.unregister(c)
	}
	if h.tradeQueuedTotal.Load() != 0 || len(h.tradeQueuedByAccount) != 0 || len(h.tradeShared) != 0 {
		t.Fatalf("after drain: total=%d byAccount=%v shared=%d", h.tradeQueuedTotal.Load(), h.tradeQueuedByAccount, len(h.tradeShared))
	}
}
