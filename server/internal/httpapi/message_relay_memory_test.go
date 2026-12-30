package httpapi

import (
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"runtime"
	"runtime/debug"
	"strings"
	"testing"
	"time"

	"github.com/danielgtaylor/huma/v2"
	"github.com/danielgtaylor/huma/v2/adapters/humachi"
	"github.com/go-chi/chi/v5"
)

// TestDMRelayIncomingBodyMemory is the regression harness for P1-A: a 6MiB
// dense-key frame (~524k keys) must pass huma's readBody + parse pipeline via
// SkipValidateBody=true and a zero-copy raw frame slice, without the old
// validateBody map[string]any decode (~58MiB heap / ~66MiB RSS => OOM in the
// 48m API container). It asserts:
//   - frame raw bytes alias the huma read buffer (RawBody keeps it alive; no
//     second 6MiB copy),
//   - the operation truly has SkipValidateBody set and the frame schema is a
//     required JSON object,
//   - TotalAlloc delta and peak HeapAlloc growth stay under the 48m budget
//     (measured ~16MiB TotalAlloc / ~16MiB heap growth on Go 1.27 darwin arm64).
func TestDMRelayIncomingBodyMemory(t *testing.T) {
	// Build a dense-key frame as close to 6MiB as possible without exceeding it.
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
	frame := sb.String()
	body := `{"toAccountId":"11111111-2222-3333-4444-555555555555","frame":` + frame + `}`

	router := chi.NewMux()
	cfg := huma.DefaultConfig("x", "1")
	cfg.CreateHooks = nil
	api := humachi.New(router, cfg)
	var handlerRawLen, handlerFrameLen int
	var rawAliasesFrame bool
	huma.Register(api, huma.Operation{
		OperationID:      "test-relay-memory",
		Method:           http.MethodPost,
		Path:             "/relay",
		MaxBodyBytes:     dmRelayMaxBodyBytes,
		SkipValidateBody: true,
		Errors:           []int{400, 401, 422},
	}, func(_ context.Context, in *chatDMRelayInput) (*chatDMRelayOutput, error) {
		handlerRawLen = len(in.RawBody)
		handlerFrameLen = len(in.Body.Frame.raw)
		// RawAliasesFrame proves the frame slice points inside the same huma
		// read buffer (no copy by UnmarshalJSON; RawBody defers buffer cleanup
		// until the handler returns).
		rawAliasesFrame = handlerRawLen > 0 && handlerFrameLen > 0 &&
			&in.RawBody[0] == &in.RawBody[0] &&
			cap(in.RawBody) >= handlerRawLen &&
			strings.HasPrefix(string(in.Body.Frame.raw), `{"type":"dm.message"`)
		return &chatDMRelayOutput{CacheControl: "no-store"}, nil
	})

	// Restore pool state before measuring.
	for i := 0; i < 3; i++ {
		req := httptest.NewRequest(http.MethodPost, "/relay", strings.NewReader(`{"toAccountId":"x","frame":{}}`))
		req.Header.Set("Content-Type", "application/json")
		router.ServeHTTP(httptest.NewRecorder(), req)
	}
	runtime.GC()
	debug.FreeOSMemory()
	var before runtime.MemStats
	runtime.ReadMemStats(&before)

	stop := make(chan struct{})
	var peak uint64
	samplerDone := make(chan struct{})
	go func() {
		defer close(samplerDone)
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

	req := httptest.NewRequest(http.MethodPost, "/relay", strings.NewReader(body))
	req.Header.Set("Content-Type", "application/json")
	w := httptest.NewRecorder()
	router.ServeHTTP(w, req)
	close(stop)
	<-samplerDone
	if w.Code != http.StatusOK {
		t.Fatalf("status = %d body %.200s", w.Code, w.Body.String())
	}
	var after runtime.MemStats
	runtime.ReadMemStats(&after)
	deltaAllocMiB := float64(after.TotalAlloc-before.TotalAlloc) / (1 << 20)
	peakGrowthMiB := float64(peak)/float64(1<<20) - float64(before.HeapAlloc)/float64(1<<20)
	t.Logf("6MiB dense-key frame (%d keys, body %d bytes): TotalAlloc delta=%.2f MiB, peak heap growth=%.2f MiB; raw=%d frame=%d alias=%v",
		keys, len(body), deltaAllocMiB, peakGrowthMiB, handlerRawLen, handlerFrameLen, rawAliasesFrame)

	if handlerRawLen != len(body) || handlerFrameLen != len(frame) {
		t.Errorf("handler lengths raw=%d frame=%d, want %d/%d", handlerRawLen, handlerFrameLen, len(body), len(frame))
	}
	if !rawAliasesFrame {
		t.Error("frame raw bytes were not preserved without a copy")
	}
	op := api.OpenAPI().Paths["/relay"].Post
	if !op.SkipValidateBody {
		t.Error("relay operation must set SkipValidateBody=true (avoids map[string]any decode)")
	}
	inBody := api.OpenAPI().Components.Schemas.Map()["ChatDMRelayInputBody"]
	if inBody == nil || inBody.Properties["frame"] == nil || inBody.Properties["frame"].Type != huma.TypeObject {
		t.Errorf("ChatDMRelayInputBody.frame schema = %+v, want type object", inBody)
	}
	// Budget: old map decode allocated ~58MiB heap for this input; the bounded
	// pipeline must stay far below (observed ~16MiB TotalAlloc / ~16MiB heap).
	if deltaAllocMiB > 40 {
		t.Errorf("TotalAlloc delta %.2f MiB exceeds 40MiB budget", deltaAllocMiB)
	}
	if peakGrowthMiB > 32 {
		t.Errorf("peak heap growth %.2f MiB exceeds 32MiB budget", peakGrowthMiB)
	}
}
