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
	chunk := 2 << 20
	for i := 0; i < 5; i++ { // 5 x 2MiB = 10MiB > 4MiB per-account budget
		h.deliver("acct-b", tradeEventFrame{Seq: int64(i + 1), Topic: "account:acct-b", Data: json.RawMessage(strings.Repeat("y", chunk))})
	}
	if queued := conn.queuedBytes.Load(); queued > tradeConnMaxQueuedBytes {
		t.Fatalf("queued trade-event bytes = %d, exceeds cap %d", queued, tradeConnMaxQueuedBytes)
	}
	if queued := conn.queuedBytes.Load(); queued > tradeMaxQueuedBytesPerAccount {
		t.Fatalf("queued trade-event bytes = %d, exceeds per-account cap %d", queued, tradeMaxQueuedBytesPerAccount)
	}
	if len(conn.frames) != 2 {
		t.Fatalf("queued trade-event frames = %d, want 2 (4MiB / 2MiB per-account cap)", len(conn.frames))
	}
	// Dequeueing without releasing keeps the budget charged: the new frame
	// (which would push 6MiB > 4MiB per-account cap) is dropped.
	first := <-conn.frames
	h.deliver("acct-b", tradeEventFrame{Seq: 99, Topic: "account:acct-b", Data: json.RawMessage(strings.Repeat("y", chunk))})
	if len(conn.frames) != 1 {
		t.Fatalf("queued after blocked dequeue = %d, want 1 (dequeued frame still charged)", len(conn.frames))
	}
	// After release-after-write the new frame fits again (2MiB + 2MiB = 4MiB).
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

// TestTradeEventHubRelayFanoutChargesPerConnection verifies relay fan-out
// accounting: every connection that accepts a frame is charged the frame's
// bytes in the per-connection, per-account and process budgets (the SSE writer
// can block while holding the streaming frame reference). A maximum frame
// therefore reaches at most 2 connections (2x process budget) and blocks the
// rest; delivered=true reports partial fan-out (>=1 connection accepted).
func TestTradeEventHubRelayFanoutChargesPerConnection(t *testing.T) {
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
		t.Fatal("first max relay frame should be delivered to at least one connection")
	}
	accepted := 0
	for _, c := range conns {
		if len(c.relayFrames) == 1 {
			accepted++
			if got := c.relayQueuedBytes.Load(); got != size {
				t.Errorf("accepted conn queued bytes = %d, want %d", got, size)
			}
		} else if len(c.relayFrames) != 0 {
			t.Errorf("conn queued frames = %d, want 0 or 1", len(c.relayFrames))
		}
	}
	if accepted != 2 {
		t.Fatalf("first max frame reached %d connections, want 2 (2x process budget, per-delivery charge)", accepted)
	}
	if got := h.relayQueuedTotal.Load(); got != 2*size {
		t.Errorf("global relay queued bytes after fan-out = %d, want %d (charged per delivered connection)", got, 2*size)
	}
	if got := h.relayQueuedByAccount["acct-fan"]; got != 2*size {
		t.Errorf("per-account relay queued bytes after fan-out = %d, want %d", got, 2*size)
	}
	// Process budget is full: a second max frame is DROPPED everywhere.
	frame2 := tradeEventFrame{EventName: dmRelayEventName, Seq: 2, Topic: dmRelayTopic, From: "dm:a", Data: json.RawMessage(strings.Repeat("y", int(size))), CreatedAt: time.Now().UTC()}
	if h.deliverRelay("acct-fan", frame2) {
		t.Fatal("second max relay frame must be DROPPED while the 2x process budget is full")
	}
	// Partial fan-out: release one accepted connection's frame (write finished).
	// The process budget now has room for one connection; frame2 fans out to
	// exactly one connection and reports delivered=true.
	var released *tradeEventConn
	for _, c := range conns {
		if len(c.relayFrames) == 1 {
			f := <-c.relayFrames
			h.releaseRelayQueuedBytes(c, f)
			released = c
			break
		}
	}
	if released == nil {
		t.Fatal("no accepted connection to release")
	}
	if !h.deliverRelay("acct-fan", frame2) {
		t.Fatal("partial fan-out (one connection with budget room) must report delivered=true")
	}
	queuedFrames := 0
	for _, c := range conns {
		queuedFrames += len(c.relayFrames)
	}
	if queuedFrames != 2 {
		t.Errorf("total queued frames after partial fan-out = %d, want 2 (1 original + 1 new on one connection)", queuedFrames)
	}
	if got := h.relayQueuedTotal.Load(); got != 2*size {
		t.Errorf("global relay queued bytes after partial fan-out = %d, want %d", got, 2*size)
	}
	// A third frame is dropped again until budget frees up.
	frame3 := tradeEventFrame{EventName: dmRelayEventName, Seq: 3, Topic: dmRelayTopic, From: "dm:a", Data: json.RawMessage(strings.Repeat("z", int(size))), CreatedAt: time.Now().UTC()}
	if h.deliverRelay("acct-fan", frame3) {
		t.Fatal("third max relay frame must be DROPPED while the process budget is full")
	}
	for _, c := range conns {
		for len(c.relayFrames) > 0 {
			f := <-c.relayFrames
			h.releaseRelayQueuedBytes(c, f)
		}
	}
	if h.relayQueuedTotal.Load() != 0 {
		t.Fatalf("after drain: relayQueuedTotal=%d, want 0", h.relayQueuedTotal.Load())
	}
	if _, ok := h.relayQueuedByAccount["acct-fan"]; ok {
		t.Fatalf("per-account relay accounting not cleared: %v", h.relayQueuedByAccount)
	}
	for _, c := range conns {
		if c.relayQueuedBytes.Load() != 0 {
			t.Fatalf("per-connection relay accounting not cleared: %d", c.relayQueuedBytes.Load())
		}
	}
}

// TestTradeEventHubRelayPartialFanoutQueueFull verifies partial fan-out with
// one disconnected/full connection and one healthy connection: delivered=true
// and the healthy connection receives the frame, while the full connection
// drops it.
func TestTradeEventHubRelayPartialFanoutQueueFull(t *testing.T) {
	h := newTradeEventHub()
	full, ok := h.register("acct-part")
	if !ok {
		t.Fatal("register full conn failed")
	}
	healthy, ok := h.register("acct-part")
	if !ok {
		t.Fatal("register healthy conn failed")
	}
	defer func() {
		h.unregister(full)
		h.unregister(healthy)
	}()
	// Fill `full`'s relay queue with tiny frames; `healthy` stays empty. A full
	// connection's queue rejects the next frame while healthy accepts it.
	for i := 0; i < dmRelayQueueSlots; i++ {
		if !h.deliverRelay("acct-part", tradeEventFrame{EventName: dmRelayEventName, Seq: int64(i + 1), Topic: dmRelayTopic, Data: json.RawMessage(`{"x":1}`)}) {
			t.Fatalf("tiny frame %d should fit", i)
		}
	}
	// Drain healthy's queue so it is empty while `full` stays saturated.
	for len(healthy.relayFrames) > 0 {
		f := <-healthy.relayFrames
		h.releaseRelayQueuedBytes(healthy, f)
	}
	if len(full.relayFrames) != dmRelayQueueSlots || len(healthy.relayFrames) != 0 {
		t.Fatalf("setup: full=%d healthy=%d, want full=%d healthy=0", len(full.relayFrames), len(healthy.relayFrames), dmRelayQueueSlots)
	}
	partial := tradeEventFrame{EventName: dmRelayEventName, Seq: 100, Topic: dmRelayTopic, Data: json.RawMessage(`{"partial":true}`)}
	if !h.deliverRelay("acct-part", partial) {
		t.Fatal("partial fan-out must report delivered=true when the healthy connection accepts")
	}
	if len(full.relayFrames) != dmRelayQueueSlots {
		t.Errorf("full connection frames = %d, want %d (must not accept beyond queue slots)", len(full.relayFrames), dmRelayQueueSlots)
	}
	if len(healthy.relayFrames) != 1 {
		t.Fatalf("healthy connection frames = %d, want 1 (must receive the frame)", len(healthy.relayFrames))
	}
	got := <-healthy.relayFrames
	if string(got.Data) != `{"partial":true}` || got.Seq != 100 {
		t.Errorf("healthy connection frame = seq %d data %s, want seq 100 partial", got.Seq, got.Data)
	}
	h.releaseRelayQueuedBytes(healthy, got)
	// A connection that disconnects before delivery is simply not a candidate.
	h.unregister(full)
	if !h.deliverRelay("acct-part", partial) {
		t.Fatal("delivery to the remaining connected conn must report delivered=true")
	}
	for len(healthy.relayFrames) > 0 {
		f := <-healthy.relayFrames
		h.releaseRelayQueuedBytes(healthy, f)
	}
	if h.relayQueuedTotal.Load() != 0 {
		t.Fatalf("relay queued total after drain = %d, want 0", h.relayQueuedTotal.Load())
	}
}

// TestTradeEventHubRelayPartialFanoutAllFail verifies delivered=false when
// every connection cannot accept the frame: either their queues are full or
// the byte budgets are exhausted.
func TestTradeEventHubRelayPartialFanoutAllFail(t *testing.T) {
	h := newTradeEventHub()
	connA, ok := h.register("acct-fail")
	if !ok {
		t.Fatal("register connA failed")
	}
	connB, ok := h.register("acct-fail")
	if !ok {
		t.Fatal("register connB failed")
	}
	defer func() {
		h.unregister(connA)
		h.unregister(connB)
	}()
	// Fill connA's relay queue slots (8 tiny frames) so it rejects new frames,
	// then saturate connB's per-connection byte budget (2 max frames) so only
	// connB's budget blocks the next max frame -> all connections fail.
	for i := 0; i < dmRelayQueueSlots; i++ {
		if !h.deliverRelay("acct-fail", tradeEventFrame{EventName: dmRelayEventName, Seq: int64(i + 1), Topic: dmRelayTopic, Data: json.RawMessage(`{"x":1}`)}) {
			t.Fatalf("filling tiny frame %d should fit", i)
		}
	}
	// Now both connections are full at the queue-slot level -> delivered=false.
	if h.deliverRelay("acct-fail", tradeEventFrame{EventName: dmRelayEventName, Seq: 50, Topic: dmRelayTopic, Data: json.RawMessage(`{"x":2}`)}) {
		t.Fatal("deliverRelay must report delivered=false when all connection queues are full")
	}
	// Drain and verify queues can accept a frame again.
	for _, c := range []*tradeEventConn{connA, connB} {
		for len(c.relayFrames) > 0 {
			f := <-c.relayFrames
			h.releaseRelayQueuedBytes(c, f)
		}
	}
	if h.relayQueuedTotal.Load() != 0 {
		t.Fatalf("relay queued total after drain = %d, want 0", h.relayQueuedTotal.Load())
	}

	// Budget-only failure: two max frames fill connA's per-connection budget
	// (2x max frame) while connB is disconnected between online() and
	// deliverRelay(). Simulate by registering only connA after unregistering
	// connB: a third max frame is rejected by connA's budget -> delivered=false.
	h.unregister(connB)
	size := int64(dmRelayMaxRelayEnvelopeBytes)
	maxFrame := func(seq int64) tradeEventFrame {
		return tradeEventFrame{EventName: dmRelayEventName, Seq: seq, Topic: dmRelayTopic, Data: json.RawMessage(strings.Repeat("q", int(size)))}
	}
	if !h.deliverRelay("acct-fail", maxFrame(60)) {
		t.Fatal("first max frame should be accepted")
	}
	// Process budget is 2x, connA holds 1x: the second max frame fits on connA
	// but exits connA's per-connection budget once charged? connA = 1x + 1x = 2x
	// allowed; total = 2x allowed.
	if !h.deliverRelay("acct-fail", maxFrame(61)) {
		t.Fatal("second max frame should be accepted (2x per-connection/process budget)")
	}
	if h.deliverRelay("acct-fail", maxFrame(62)) {
		t.Fatal("third max frame must be rejected (per-connection/process budget)")
	}
	// All queued frames dropped by unregister clears all counters.
	h.unregister(connA)
	if h.relayQueuedTotal.Load() != 0 || h.relayQueuedByAccount["acct-fail"] != 0 {
		t.Fatalf("after unregister: total=%d byAccount=%v", h.relayQueuedTotal.Load(), h.relayQueuedByAccount)
	}
}

// TestTradeEventHubTradeEventFairness verifies slow accounts cannot silently
// evict an innocent account's realtime trade-event from the global fair-share
// budget: per-account queued bytes are capped at tradeMaxQueuedBytesPerAccount
// (4MiB = a quarter of the 16MiB process total), so even two slow accounts
// together hold at most 8MiB and a third account always has headroom; shared
// payloads are charged once per account/process.
func TestTradeEventHubTradeEventFairness(t *testing.T) {
	h := newTradeEventHub()
	// Account A: two slow connections, one 4MiB payload fans out to both (shared
	// payload charged once per account/process) and saturates its own 4MiB cap.
	connsA := []*tradeEventConn{}
	for i := 0; i < 2; i++ {
		c, ok := h.register("acct-a")
		if !ok {
			t.Fatalf("register acct-a conn %d failed", i)
		}
		connsA = append(connsA, c)
	}
	const chunk = 4 << 20
	aFrame := tradeEventFrame{Seq: 1, Topic: "account:acct-a", Data: json.RawMessage(strings.Repeat("a", chunk))}
	h.deliver("acct-a", aFrame)
	h.deliver("acct-a", tradeEventFrame{Seq: 2, Topic: "account:acct-a", Data: json.RawMessage(strings.Repeat("b", chunk))})
	if len(connsA[0].frames) != 1 || len(connsA[1].frames) != 1 {
		t.Fatalf("acct-a queued frames = %d/%d, want 1/1 (per-account 4MiB cap)", len(connsA[0].frames), len(connsA[1].frames))
	}
	if got := h.tradeQueuedByAccount["acct-a"]; got != tradeMaxQueuedBytesPerAccount {
		t.Fatalf("acct-a queued bytes = %d, want %d", got, tradeMaxQueuedBytesPerAccount)
	}
	if got := h.tradeQueuedTotal.Load(); got != tradeMaxQueuedBytesPerAccount {
		t.Fatalf("process trade queued bytes after acct-a saturation = %d, want %d", got, tradeMaxQueuedBytesPerAccount)
	}

	// Account C: second slow account also holds its own 4MiB share (total 8MiB).
	connC, ok := h.register("acct-c")
	if !ok {
		t.Fatal("register acct-c failed")
	}
	h.deliver("acct-c", tradeEventFrame{Seq: 100, Topic: "account:acct-c", Data: json.RawMessage(strings.Repeat("c", chunk))})
	if len(connC.frames) != 1 {
		t.Fatalf("acct-c queued frames = %d, want 1", len(connC.frames))
	}
	if got := h.tradeQueuedTotal.Load(); got != 2*tradeMaxQueuedBytesPerAccount {
		t.Fatalf("process trade queued bytes after acct-a+acct-c = %d, want %d", got, 2*tradeMaxQueuedBytesPerAccount)
	}

	// Innocent account D's small realtime trade-event must still be admitted:
	// two slow accounts (2 x 4MiB = 8MiB) leave half of the 16MiB global budget.
	connD, ok := h.register("acct-d")
	if !ok {
		t.Fatal("register acct-d failed")
	}
	h.deliver("acct-d", tradeEventFrame{Seq: 42, Topic: "account:acct-d", Data: json.RawMessage(`{"ok":true}`)})
	if len(connD.frames) != 1 {
		t.Fatalf("acct-d realtime trade-event dropped while acct-a+acct-c saturated their caps (frames=%d)", len(connD.frames))
	}
	if got := h.tradeQueuedTotal.Load(); got > tradeMaxQueuedBytesTotal {
		t.Fatalf("process trade queued bytes = %d exceeds cap %d", got, tradeMaxQueuedBytesTotal)
	}

	// A third slow account E can still use its own 4MiB share; a second 4MiB
	// payload is rejected by E's per-account cap (total stays <= 16MiB).
	connE, ok := h.register("acct-e")
	if !ok {
		t.Fatal("register acct-e failed")
	}
	h.deliver("acct-e", tradeEventFrame{Seq: 300, Topic: "account:acct-e", Data: json.RawMessage(strings.Repeat("e", chunk))})
	h.deliver("acct-e", tradeEventFrame{Seq: 301, Topic: "account:acct-e", Data: json.RawMessage(strings.Repeat("e", chunk))})
	if len(connE.frames) != 1 {
		t.Fatalf("acct-e frames = %d, want 1 (per-account 4MiB cap)", len(connE.frames))
	}
	if got := h.tradeQueuedTotal.Load(); got > tradeMaxQueuedBytesTotal {
		t.Fatalf("process trade queued bytes = %d exceeds cap %d after acct-e fill", got, tradeMaxQueuedBytesTotal)
	}

	// Full drain returns all counters to zero and removes shared entries.
	for _, c := range append(append(connsA, connC, connD), connE) {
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
