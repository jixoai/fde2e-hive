package httpapi

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"
	"unsafe"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgconn"
	"github.com/jackc/pgx/v5/pgtype"

	"github.com/jixoai/fde2e-hive/server/internal/db/sqlcgen"
	"github.com/jixoai/fde2e-hive/server/internal/session"
)

// relayMemoryDB is a tiny fake DBTX for the production DM relay handler: the
// handler only looks up the target account (active) via GetAccountByID.
type relayMemoryDB struct{}

func (relayMemoryDB) Exec(context.Context, string, ...interface{}) (pgconn.CommandTag, error) {
	return pgconn.CommandTag{}, errors.New("relay memory test: unexpected Exec")
}

func (relayMemoryDB) Query(context.Context, string, ...interface{}) (pgx.Rows, error) {
	return nil, errors.New("relay memory test: unexpected Query")
}

func (relayMemoryDB) QueryRow(_ context.Context, _ string, args ...interface{}) pgx.Row {
	id, _ := args[0].(string)
	return relayMemoryRow{id: id}
}

type relayMemoryRow struct{ id string }

func (r relayMemoryRow) Scan(dest ...any) error {
	if len(dest) != 15 {
		return fmt.Errorf("unexpected scan destinations: %d", len(dest))
	}
	*dest[0].(*string) = r.id
	*dest[1].(*string) = "relay-memory-target"
	*dest[2].(*string) = "Relay Memory Target"
	*dest[3].(*string) = "external"
	*dest[4].(*string) = "human"
	*dest[5].(**string) = nil
	*dest[6].(**string) = nil
	*dest[7].(**string) = nil
	*dest[8].(*string) = "user"
	*dest[9].(*string) = "active"
	*dest[10].(*bool) = false
	*dest[11].(*pgtype.Timestamptz) = pgtype.Timestamptz{}
	*dest[12].(*string) = "internal"
	*dest[13].(*pgtype.Timestamptz) = pgtype.Timestamptz{}
	*dest[14].(*pgtype.Timestamptz) = pgtype.Timestamptz{}
	return nil
}

// newProductionRelayTestServer registers the REAL production relay operations
// (registerDMRelayOperations) and invokes the real chatDMRelay handler with a
// fake account lookup, a session snapshot attached to the request context and
// one online SSE connection for the target account. No test-only /relay
// operation exists, so the memory assertions protect the production wiring
// (SkipValidateBody, RawBody, schema, no-copy frame slice).
func newProductionRelayTestServer(t *testing.T) (*chi.Mux, huma.API, string, string, *tradeEventHub, *tradeEventConn) {
	t.Helper()
	const (
		senderID = "11111111-2222-3333-4444-555555555555"
		targetID = "66666666-7777-8888-9999-aaaaaaaaaaaa"
	)
	hub := newTradeEventHub()
	conn, ok := hub.register(targetID)
	if !ok {
		t.Fatal("register target relay connection")
	}
	t.Cleanup(func() { hub.unregister(conn) })
	deps := &api{
		queries:     sqlcgen.New(relayMemoryDB{}),
		logger:      slog.New(slog.NewTextHandler(io.Discard, nil)),
		tradeEvents: hub,
	}
	router := chi.NewMux()
	router.Use(func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			snap := session.Snapshot{
				SessionID: "relay-memory-session",
				AccountID: senderID,
				Account: session.Account{
					ID:       senderID,
					Username: "relay-memory-sender",
					Realm:    "internal", // internal skips the external-app capability gate
					Status:   "active",
				},
			}
			next.ServeHTTP(w, r.WithContext(withSession(r.Context(), snap)))
		})
	})
	cfg := huma.DefaultConfig("relay-memory", "1")
	cfg.CreateHooks = nil
	humaAPI := humachi.New(router, cfg)
	registerDMRelayOperations(humaAPI, deps)
	return router, humaAPI, senderID, targetID, hub, conn
}

func drainRelayConn(conn *tradeEventConn, hub *tradeEventHub) int {
	n := 0
	for {
		select {
		case f := <-conn.relayFrames:
			hub.releaseRelayQueuedBytes(conn, f)
			n++
		default:
			return n
		}
	}
}

type relayMemSample struct {
	totalAllocMiB   float64
	peakGrowthMiB   float64
	status          int
	delivered       bool
	bodyBytes       int
	responseBytes   int
	responseSnippet string
}

type relayMemBodyFactory func() []byte

// measureRelayRequest runs one relay request through the production handler
// and returns allocation deltas and the peak heap growth sampled concurrently.
func measureRelayRequest(t *testing.T, router http.Handler, conn *tradeEventConn, hub *tradeEventHub, factory relayMemBodyFactory) relayMemSample {
	t.Helper()
	body := factory()
	drainRelayConn(conn, hub)
	runtime.GC()
	debug.FreeOSMemory()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	stop := make(chan struct{})
	var peak uint64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > peak {
				peak = m.HeapAlloc
			}
			time.Sleep(500 * time.Microsecond)
		}
	}()

	req := httptest.NewRequest(http.MethodPost, "/api/chat/dm/relay", bytes.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	close(stop)
	wg.Wait()

	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	drained := drainRelayConn(conn, hub)
	sample := relayMemSample{
		totalAllocMiB:   float64(after.TotalAlloc-before.TotalAlloc) / (1 << 20),
		peakGrowthMiB:   float64(peak)/float64(1<<20) - float64(before.HeapAlloc)/float64(1<<20),
		status:          w.Code,
		bodyBytes:       len(body),
		responseBytes:   w.Body.Len(),
		responseSnippet: truncateSnippet(w.Body.String(), 200),
	}
	if w.Code == http.StatusOK {
		var out struct {
			Delivered bool `json:"delivered"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		sample.delivered = out.Delivered
	}
	_ = drained
	return sample
}

func decodeTestJSON(t *testing.T, body []byte) map[string]any {
	t.Helper()
	var out map[string]any
	if err := json.Unmarshal(body, &out); err != nil {
		t.Fatalf("decode JSON: %v (body %.200s)", err, body)
	}
	return out
}

func truncateSnippet(s string, n int) string {
	if len(s) <= n {
		return s
	}
	return s[:n] + "…"
}

// denseKeyFrame builds a compact JSON frame with ~524k keys as close to
// dmRelayMaxFrameBytes as possible (the old map[string]any decode bomb).
func denseKeyFrame() string {
	const target = dmRelayMaxFrameBytes
	var sb strings.Builder
	sb.WriteString(`{"type":"dm.message","data":{`)
	keys := 0
	for {
		entry := fmt.Sprintf(`"k%06d":0`, keys)
		if sb.Len()+len(entry)+len(`}}`) > target-1 {
			break
		}
		if keys > 0 {
			sb.WriteByte(',')
		}
		sb.WriteString(entry)
		keys++
	}
	sb.WriteString(`}}`)
	return sb.String()
}

// whitespaceFrame builds a valid frame whose RAW bytes fill dmRelayMaxFrameBytes
// by adding JSON whitespace outside the dense payload (the input class that
// previously entered the json.Compact branch and allocated a second 6MB copy).
func whitespaceFrame() string {
	const target = dmRelayMaxFrameBytes
	// Dense payload ~3MiB, no keys explosion (fast to build and validate).
	head := `{"type":"dm.message","messageId":"ws-1","data":{"pad":"` + strings.Repeat("a", 3<<20) + `"}`
	if len(head) > target {
		panic("head over target")
	}
	tail := `}` // close object
	spaces := target - len(head) - len(tail)
	if spaces < 0 {
		panic("no room for whitespace")
	}
	return head + strings.Repeat(" ", spaces) + tail
}

// TestDMRelayFrameAliasNoCopy proves the production input struct parses the
// frame without copying: Frame.raw points inside the RawBody backing array and
// mutating RawBody mutates Frame.raw (fails if UnmarshalJSON copies data).
func TestDMRelayFrameAliasNoCopy(t *testing.T) {
	body := []byte(`{"toAccountId":"66666666-7777-8888-9999-aaaaaaaaaaaa","frame":{"type":"dm.message","data":{"x":1}}}`)
	frameOffset := bytes.Index(body, []byte(`{"type"`))
	if frameOffset < 0 {
		t.Fatal("frame offset not found")
	}
	var in chatDMRelayInput
	in.RawBody = body
	if err := json.Unmarshal(body, &in.Body); err != nil {
		t.Fatalf("unmarshal relay body: %v", err)
	}
	if len(in.Body.Frame.raw) == 0 || len(in.RawBody) == 0 {
		t.Fatalf("empty raw slices: frame=%d raw=%d", len(in.Body.Frame.raw), len(in.RawBody))
	}
	if &in.RawBody[0] != &body[0] {
		t.Fatalf("RawBody does not alias the request buffer")
	}
	gotOffset := int(uintptr(unsafe.Pointer(&in.Body.Frame.raw[0])) - uintptr(unsafe.Pointer(&in.RawBody[0])))
	if gotOffset != frameOffset {
		t.Fatalf("frame slice offset = %d, want %d (frame.raw must point inside RawBody; copy detected)", gotOffset, frameOffset)
	}
	// Mutate the backing array: a copied frame slice would not observe this.
	in.RawBody[frameOffset+2] = 'T' // "type" -> "Type" inside the raw bytes
	if in.Body.Frame.raw[2] != 'T' {
		t.Fatalf("mutating RawBody did not mutate frame.raw: %q (UnmarshalJSON copied the frame)", string(in.Body.Frame.raw[:12]))
	}
}

// TestDMRelayIncomingBodyMemory is the regression harness for P1-A and the
// no-copy production path. It runs the REAL production registerDMRelayOperations
// operation + chatDMRelay handler (fake DB row, real huma read/parse,
// buildDMRelayData and hub delivery) for:
//   - a 6MiB dense-key compact frame (old map[string]any decode bomb),
//   - a 6MiB raw frame padded with JSON whitespace (old json.Compact branch),
//   - an oversized raw frame (>6MiB but body within the 6MiB+64KiB cap) -> 400,
//   - an oversized body (>6MiB+64KiB) -> 413,
//
// and asserts the production operation is SkipValidateBody=true with the
// OpenAPI ChatDMRelayInputBody required object schema, and that TotalAlloc /
// peak heap growth stay bounded. Under non-race builds the Go memory limit and
// GOGC are set to the API container's GOMEMLIMIT=24MiB / GOGC=50.
func TestDMRelayIncomingBodyMemory(t *testing.T) {
	router, humaAPI, _, _, hub, conn := newProductionRelayTestServer(t)

	// Production OpenAPI assertions (registered by registerDMRelayOperations,
	// not a test-only operation).
	op := humaAPI.OpenAPI().Paths["/api/chat/dm/relay"]
	if op == nil || op.Post == nil {
		t.Fatal("production /api/chat/dm/relay operation is not registered")
	}
	if !op.Post.SkipValidateBody {
		t.Error("production relay operation must set SkipValidateBody=true (avoids map[string]any decode)")
	}
	if op.Post.MaxBodyBytes != dmRelayMaxBodyBytes {
		t.Errorf("production relay MaxBodyBytes = %d, want %d", op.Post.MaxBodyBytes, dmRelayMaxBodyBytes)
	}
	if op.Post.Responses["429"] == nil || op.Post.Responses["429"].Headers["Retry-After"] == nil {
		t.Errorf("production relay 429 response must declare the Retry-After header schema: %+v", op.Post.Responses["429"])
	}
	inBody := humaAPI.OpenAPI().Components.Schemas.Map()["ChatDMRelayInputBody"]
	if inBody == nil {
		t.Fatal("ChatDMRelayInputBody schema missing")
	}
	if inBody.Properties["frame"] == nil || inBody.Properties["frame"].Type != huma.TypeObject {
		t.Errorf("ChatDMRelayInputBody.frame schema = %+v, want type object", inBody.Properties["frame"])
	}
	req := inBody.Required
	if len(req) != 2 || !(req[0] == "toAccountId" || req[0] == "frame") || !(req[1] == "toAccountId" || req[1] == "frame") || req[0] == req[1] {
		t.Errorf("ChatDMRelayInputBody.required = %v, want [toAccountId frame]", req)
	}
	if _, leaked := inBody.Properties["rawBody"]; leaked {
		t.Error("RawBody leaked into the OpenAPI request schema")
	}

	// Warm up the huma buffer pool with small requests through the same route.
	for i := 0; i < 3; i++ {
		body := []byte(`{"toAccountId":"66666666-7777-8888-9999-aaaaaaaaaaaa","frame":{}}`)
		req := httptest.NewRequest(http.MethodPost, "/api/chat/dm/relay", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
		drainRelayConn(conn, hub)
	}

	// Simulate the API container's memory settings (non-race only: the race
	// runtime's own heap overhead makes a 24MiB limit thrash the test binary).
	if !testBuildRace {
		oldLimit := debug.SetMemoryLimit(24 << 20)
		oldGC := debug.SetGCPercent(50)
		defer func() {
			debug.SetMemoryLimit(oldLimit)
			debug.SetGCPercent(oldGC)
		}()
	}

	dense := denseKeyFrame()
	white := whitespaceFrame()
	makeBody := func(frame string) []byte {
		return []byte(`{"toAccountId":"66666666-7777-8888-9999-aaaaaaaaaaaa","frame":` + frame + `}`)
	}
	denseBodyLen := len(makeBody(dense))
	whiteBodyLen := len(makeBody(white))
	if denseBodyLen > dmRelayMaxBodyBytes {
		t.Fatalf("dense body %d exceeds body cap %d", denseBodyLen, dmRelayMaxBodyBytes)
	}
	if whiteBodyLen > dmRelayMaxBodyBytes {
		t.Fatalf("whitespace body %d exceeds body cap %d", whiteBodyLen, dmRelayMaxBodyBytes)
	}

	cases := []struct {
		name          string
		factory       relayMemBodyFactory
		wantStatus    int
		wantDelivered bool
		frameBytes    int
		maxTotalAlloc float64
		maxPeakGrowth float64
	}{
		{
			name:          "dense 6MiB compact frame",
			factory:       func() []byte { return makeBody(dense) },
			wantStatus:    http.StatusOK,
			wantDelivered: true,
			frameBytes:    len(dense),
			maxTotalAlloc: 32,
			maxPeakGrowth: 24,
		},
		{
			name:          "6MiB raw frame with whitespace tail (no compact copy)",
			factory:       func() []byte { return makeBody(white) },
			wantStatus:    http.StatusOK,
			wantDelivered: true,
			frameBytes:    len(white),
			maxTotalAlloc: 32,
			maxPeakGrowth: 24,
		},
	}

	var denseSample, whiteSample relayMemSample
	for i := range cases {
		tc := cases[i]
		sample := measureRelayRequest(t, router, conn, hub, tc.factory)
		if tc.name == "dense 6MiB compact frame" {
			denseSample = sample
		} else {
			whiteSample = sample
		}
		t.Logf("%s: body=%d status=%d delivered=%v TotalAlloc delta=%.2f MiB, peak heap growth=%.2f MiB",
			tc.name, sample.bodyBytes, sample.status, sample.delivered, sample.totalAllocMiB, sample.peakGrowthMiB)
		if sample.status != tc.wantStatus || sample.delivered != tc.wantDelivered {
			t.Fatalf("%s: status=%d delivered=%v, want %d/%v (body %.200s)", tc.name, sample.status, sample.delivered, tc.wantStatus, tc.wantDelivered, sample.responseSnippet)
		}
		// Race builds roughly double the allocation counters; use the same
		// placeholder budgets for visibility but only enforce strict bounds in
		// non-race measurement (the production numbers are non-race).
		if !testBuildRace {
			if sample.totalAllocMiB > tc.maxTotalAlloc {
				t.Errorf("%s: TotalAlloc delta %.2f MiB exceeds %.0f MiB budget", tc.name, sample.totalAllocMiB, tc.maxTotalAlloc)
			}
			if sample.peakGrowthMiB > tc.maxPeakGrowth {
				t.Errorf("%s: peak heap growth %.2f MiB exceeds %.0f MiB budget", tc.name, sample.peakGrowthMiB, tc.maxPeakGrowth)
			}
		}
	}
	if testBuildRace {
		t.Logf("race build: allocation counters skipped (dense TotalAlloc %.2f MiB / peak %.2f MiB; whitespace TotalAlloc %.2f MiB / peak %.2f MiB)",
			denseSample.totalAllocMiB, denseSample.peakGrowthMiB, whiteSample.totalAllocMiB, whiteSample.peakGrowthMiB)
	}

	// An oversized RAW frame (whitespace-heavy; >6MiB raw but compact <6MiB,
	// the exact round-3 P1-A input class) is rejected 400 by the handler's raw
	// size check before any copy/compaction; a body still within the read cap.
	overFrame := `{"type":"dm.message","messageId":"over","data":{"pad":"` + strings.Repeat("a", 3<<20) + `"}`
	overFrame += strings.Repeat(" ", dmRelayMaxFrameBytes-len(overFrame)+1-len(`}`)) + `}`
	if len(overFrame) <= dmRelayMaxFrameBytes {
		t.Fatalf("oversized raw frame len = %d, want > %d", len(overFrame), dmRelayMaxFrameBytes)
	}
	if len(makeBody(overFrame)) > dmRelayMaxBodyBytes {
		t.Fatalf("oversized raw frame body %d exceeds read cap %d", len(makeBody(overFrame)), dmRelayMaxBodyBytes)
	}
	if compacted, err := json.Marshal(json.RawMessage(overFrame)); err != nil || len(compacted) >= dmRelayMaxFrameBytes {
		// json.Marshal compacts RawMessage; sanity check the compact form fits
		// under 6MiB (so the old json.Compact branch would have accepted it).
		t.Fatalf("oversized raw frame unexpectedly not compactable: len=%d err=%v", len(compacted), err)
	}
	overSample := measureRelayRequest(t, router, conn, hub, func() []byte { return makeBody(overFrame) })
	t.Logf("oversized raw whitespace frame (compact <6MiB): body=%d frame=%d status=%d TotalAlloc delta=%.2f MiB, peak heap growth=%.2f MiB",
		overSample.bodyBytes, len(overFrame), overSample.status, overSample.totalAllocMiB, overSample.peakGrowthMiB)
	if overSample.status != http.StatusBadRequest {
		t.Errorf("oversized raw frame status = %d, want 400 (body %.200s)", overSample.status, overSample.responseSnippet)
	}

	// A body beyond the 6MiB+64KiB read cap is rejected 413 by huma readBody
	// before parsing.
	overBody := []byte(`{"toAccountId":"66666666-7777-8888-9999-aaaaaaaaaaaa","frame":{"pad":"` + strings.Repeat("x", dmRelayMaxBodyBytes) + `"}}`)
	overBodySample := measureRelayRequest(t, router, conn, hub, func() []byte { return overBody })
	t.Logf("oversized body: body=%d status=%d TotalAlloc delta=%.2f MiB, peak heap growth=%.2f MiB",
		overBodySample.bodyBytes, overBodySample.status, overBodySample.totalAllocMiB, overBodySample.peakGrowthMiB)
	if overBodySample.status != http.StatusRequestEntityTooLarge {
		t.Errorf("oversized body status = %d, want 413 (body %.200s)", overBodySample.status, overBodySample.responseSnippet)
	}
}

// relayBlockingWriter is a fake SSE response body for a blocked connection:
// it accepts the first Write and then blocks until release is closed, holding
// the caller's frame reference (and any per-connection buffer) while blocked.
type relayBlockingWriter struct {
	started chan<- struct{}
	release <-chan struct{}
	once    sync.Once
}

func (w *relayBlockingWriter) Write(p []byte) (int, error) {
	w.once.Do(func() { w.started <- struct{}{} })
	<-w.release
	return len(p), nil
}

// maxRawRelayFrame returns a valid JSON frame of exactly dmRelayMaxFrameBytes.
func maxRawRelayFrame(messageID string) string {
	head := `{"type":"dm.message","messageId":"` + messageID + `","data":{"x":"`
	tail := `"}}`
	pad := dmRelayMaxFrameBytes - len(head) - len(tail)
	if pad <= 0 {
		panic("max relay frame head too large")
	}
	return head + strings.Repeat("a", pad) + tail
}

// TestDMRelayUnknownKeyMemory is the P1-NEW-2 regression: a maximum-size body
// whose top-level object has a multi-MB unknown key must be rejected 422 with
// a tiny fixed error response (never echoing the key) and bounded memory.
func TestDMRelayUnknownKeyMemory(t *testing.T) {
	router, _, _, _, hub, conn := newProductionRelayTestServer(t)
	// Warm up the huma buffer pool.
	for i := 0; i < 3; i++ {
		body := []byte(`{"toAccountId":"66666666-7777-8888-9999-aaaaaaaaaaaa","frame":{}}`)
		req := httptest.NewRequest(http.MethodPost, "/api/chat/dm/relay", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
		drainRelayConn(conn, hub)
	}
	if !testBuildRace {
		oldLimit := debug.SetMemoryLimit(24 << 20)
		oldGC := debug.SetGCPercent(50)
		defer func() {
			debug.SetMemoryLimit(oldLimit)
			debug.SetGCPercent(oldGC)
		}()
	}
	// 6MiB unknown key: body stays under dmRelayMaxBodyBytes.
	unknownKey := strings.Repeat("k", 6*1024*1024)
	body := []byte(`{"` + unknownKey + `":1,"toAccountId":"66666666-7777-8888-9999-aaaaaaaaaaaa","frame":{}}`)
	if len(body) > dmRelayMaxBodyBytes {
		t.Fatalf("unknown-key body %d exceeds cap %d", len(body), dmRelayMaxBodyBytes)
	}
	sample := measureRelayRequest(t, router, conn, hub, func() []byte { return body })
	t.Logf("6MiB unknown top-level key: body=%d status=%d responseBytes=%d TotalAlloc delta=%.2f MiB, peak heap growth=%.2f MiB",
		sample.bodyBytes, sample.status, sample.responseBytes, sample.totalAllocMiB, sample.peakGrowthMiB)
	if sample.status != http.StatusUnprocessableEntity {
		t.Errorf("unknown huge key status = %d, want 422 (body %.200s)", sample.status, sample.responseSnippet)
	}
	if sample.responseBytes > 4096 {
		t.Errorf("unknown huge key response = %d bytes, want <= 4096 (must not echo the key)", sample.responseBytes)
	}
	if strings.Contains(sample.responseSnippet, strings.Repeat("k", 32)) {
		t.Errorf("unknown huge key response echoed the key: %.200s", sample.responseSnippet)
	}
	if !testBuildRace {
		// Baseline (~47.8 MiB TotalAlloc / ~23.7 MiB peak, matching the old
		// 7aba4e4 scale) comes from huma reading the 6MiB body; the old buggy
		// key-echo path reached ~86.6 MiB TotalAlloc / ~40.7 MiB peak.
		if sample.totalAllocMiB > 60 {
			t.Errorf("unknown huge key TotalAlloc delta %.2f MiB exceeds 60 MiB budget", sample.totalAllocMiB)
		}
		if sample.peakGrowthMiB > 30 {
			t.Errorf("unknown huge key peak heap growth %.2f MiB exceeds 30 MiB budget", sample.peakGrowthMiB)
		}
	}
}

// TestDMRelayFanoutBlockedConnectionsMemory is the P1-NEW-3 regression: one
// target account with 4 blocked SSE connections receiving maximum frames. The
// streaming SSE writer must not build a per-connection ~6MiB copy, and the
// per-delivery relay byte budgets limit how many blocked connections can hold
// the frame at once (2x max frame process-wide -> 2 connections for frame 1,
// frame 2 DROPPED), so live heap stays well below the 48m container budget.
func TestDMRelayFanoutBlockedConnectionsMemory(t *testing.T) {
	router, _, _, targetID, hub, first := newProductionRelayTestServer(t)
	conns := []*tradeEventConn{first}
	for i := 1; i < tradeEventMaxConnsPerAccount; i++ {
		c, ok := hub.register(targetID)
		if !ok {
			t.Fatalf("register extra fan-out conn %d failed", i)
		}
		conns = append(conns, c)
	}
	defer func() {
		for _, c := range conns {
			hub.unregister(c)
		}
	}()
	// Warm up.
	smallBody := []byte(`{"toAccountId":"` + targetID + `","frame":{"type":"dm.ping"}}`)
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/api/chat/dm/relay", bytes.NewReader(smallBody))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
		for _, c := range conns {
			drainRelayConn(c, hub)
		}
	}
	if !testBuildRace {
		oldLimit := debug.SetMemoryLimit(24 << 20)
		oldGC := debug.SetGCPercent(50)
		defer func() {
			debug.SetMemoryLimit(oldLimit)
			debug.SetGCPercent(oldGC)
		}()
	}
	frameRaw := maxRawRelayFrame("max")
	if len(frameRaw) != dmRelayMaxFrameBytes {
		t.Fatalf("max raw frame = %d, want %d", len(frameRaw), dmRelayMaxFrameBytes)
	}
	makeBody := func() []byte {
		return []byte(`{"toAccountId":"` + targetID + `","frame":` + frameRaw + `}`)
	}
	if body := makeBody(); len(body) > dmRelayMaxBodyBytes {
		t.Fatalf("max relay body %d exceeds cap %d", len(body), dmRelayMaxBodyBytes)
	}
	// Start 4 blocked writers consuming the target's relay queues, mimicking 4
	// stalled SSE connections (each writer blocks on its first Write until
	// release is closed, holding the dequeued frame reference; release happens
	// only after the write returns, like the real SSE loop).
	release := make(chan struct{})
	started := make(chan struct{}, len(conns))
	var accepted atomic.Int32
	var writers sync.WaitGroup
	for _, c := range conns {
		writers.Add(1)
		go func(c *tradeEventConn) {
			defer writers.Done()
			select {
			case f := <-c.relayFrames:
				accepted.Add(1)
				w := &relayBlockingWriter{started: started, release: release}
				_ = writeRelaySSEEvent(w, dmRelayEventName, f)
				hub.releaseRelayQueuedBytes(c, f)
			case <-time.After(300 * time.Millisecond):
			}
		}(c)
	}

	body1 := makeBody()
	runtime.GC()
	debug.FreeOSMemory()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)
	stop := make(chan struct{})
	var peak uint64
	var wg sync.WaitGroup
	wg.Add(1)
	go func() {
		defer wg.Done()
		for {
			select {
			case <-stop:
				return
			default:
			}
			var m runtime.MemStats
			runtime.ReadMemStats(&m)
			if m.HeapAlloc > peak {
				peak = m.HeapAlloc
			}
			time.Sleep(500 * time.Microsecond)
		}
	}()
	send := func(body []byte) (int, []byte) {
		req := httptest.NewRequest(http.MethodPost, "/api/chat/dm/relay", bytes.NewReader(body))
		req.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		router.ServeHTTP(w, req)
		return w.Code, w.Body.Bytes()
	}
	// Frame 1: fanned out to at most 2 blocked connections (2x process budget),
	// delivered=true.
	status1, resp1 := send(body1)
	if status1 != http.StatusOK {
		t.Fatalf("frame1 status = %d (body %.200s)", status1, resp1)
	}
	if got := decodeTestJSON(t, resp1)["delivered"]; got != true {
		t.Fatalf("frame1 delivered = %v, want true (partial fan-out)", got)
	}
	// Frame 2: process budget is full (2 blocked connections still hold frame1)
	// -> DROPPED.
	status2, resp2 := send(makeBody())
	if status2 != http.StatusOK {
		t.Fatalf("frame2 status = %d (body %.200s)", status2, resp2)
	}
	body2 := decodeTestJSON(t, resp2)
	if body2["delivered"] != false || body2["online"] != true || body2["reason"] != "DROPPED" {
		t.Fatalf("frame2 body = %v, want delivered=false online=true reason=DROPPED", body2)
	}
	// Wait until both accepted writers are blocked holding their frames.
	for i := 0; i < 2; i++ {
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatalf("blocked writer %d never started", i)
		}
	}
	if got := accepted.Load(); got != 2 {
		t.Errorf("accepted blocked connections = %d, want 2 (2x process relay budget)", got)
	}
	close(stop)
	wg.Wait()
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	totalAllocMiB := float64(after.TotalAlloc-before.TotalAlloc) / (1 << 20)
	peakGrowthMiB := float64(peak)/float64(1<<20) - float64(before.HeapAlloc)/float64(1<<20)
	// Live heap while 2 blocked connections still hold frame1 (GC + OS release).
	runtime.GC()
	debug.FreeOSMemory()
	var live runtime.MemStats
	runtime.ReadMemStats(&live)
	liveGrowthMiB := float64(live.HeapAlloc)/float64(1<<20) - float64(before.HeapAlloc)/float64(1<<20)
	t.Logf("4 blocked SSE conns + 2 max frames: live heap growth=%.2f MiB, peak heap growth=%.2f MiB, TotalAlloc delta=%.2f MiB",
		liveGrowthMiB, peakGrowthMiB, totalAllocMiB)
	if !testBuildRace {
		// 2 blocked connections hold the shared 6MiB wrapped frame (plus the
		// handler's 6MiB read buffer ended closer to GC); the old buggy
		// per-connection bytes.Buffer path held 4 x 6MiB copies and measured
		// live heap ~67MiB (~50MiB growth).
		if liveGrowthMiB > 20 {
			t.Errorf("blocked fan-out live heap growth = %.2f MiB, want <= 20 MiB (no per-connection 6MiB write copies)", liveGrowthMiB)
		}
		if peakGrowthMiB > 40 {
			t.Errorf("blocked fan-out peak heap growth = %.2f MiB, want <= 40 MiB", peakGrowthMiB)
		}
		if totalAllocMiB > 64 {
			t.Errorf("blocked fan-out TotalAlloc delta = %.2f MiB, want <= 64 MiB", totalAllocMiB)
		}
	}
	close(release)
	writers.Wait()
	for _, c := range conns {
		for len(c.relayFrames) > 0 {
			f := <-c.relayFrames
			hub.releaseRelayQueuedBytes(c, f)
		}
	}
	if hub.relayQueuedTotal.Load() != 0 {
		t.Fatalf("relay queued total after blocked writers released = %d, want 0", hub.relayQueuedTotal.Load())
	}
}
