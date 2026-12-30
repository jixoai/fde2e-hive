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
	frameBytes      int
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
		responseSnippet: truncateSnippet(w.Body.String(), 200),
	}
	if w.Code == http.StatusOK {
		var out struct {
			Delivered bool `json:"delivered"`
		}
		_ = json.Unmarshal(w.Body.Bytes(), &out)
		sample.delivered = out.Delivered
	}
	if w.Code == http.StatusOK && sample.delivered {
		var frameLen int
		// The queued relay frame was drained above; capture its payload size via
		// the second pass is unnecessary — frameBytes is filled by callers when
		// needed from the request factory.
		frameLen = len(body)
		sample.frameBytes = frameLen
	}
	_ = drained
	return sample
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
		t.Logf("%s: body=%d frame=%d status=%d delivered=%v TotalAlloc delta=%.2f MiB, peak heap growth=%.2f MiB",
			tc.name, sample.bodyBytes, tc.frameBytes, sample.status, sample.delivered, sample.totalAllocMiB, sample.peakGrowthMiB)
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
